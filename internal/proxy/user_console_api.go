package proxy

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"vibe-coders/internal/audit"
	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

// User console API (docs/USER_CONSOLE_DESIGN.md section 3).
//
// Routes() in server.go binds one handler per endpoint. This file holds what the
// handlers share; the handlers themselves are in
//
//	user_console_usage.go       /me/usage, /me/logs, /me/logs.csv
//	user_console_limits.go      /me/limits, /me/rate-limits, /me/capacity
//	user_console_playground.go  /me/playground/models, /me/playground/stream
//	user_console_support.go     /me/notices, /me/feedback, /admin/notices, /admin/feedback
//
// The one rule every /me handler follows: the caller is whoever meKeyContext resolves
// (a session token, or a proxy key that has an owner), and a query reads only rows of
// that caller's own API keys. No parameter widens that; a key_id that is not the
// caller's answers 404 exactly as an unknown one does.
//
// Accepting an owned proxy key on the read-only screens is deliberate: they show the
// owner's own metadata (usage, logs without content, limits, notices), which is what
// a script holding one of the owner's keys may already learn about that owner. It is
// the same rule the existing /me endpoints follow, and an active key of a disabled
// account keeps this read access exactly as it keeps /v1 access. Anything that acts
// with another of the owner's keys requires a session instead (playgroundCaller).

const (
	consoleTimezone      = "Asia/Seoul"
	consoleMaxDays       = 90
	consoleDefaultDays   = 30
	consoleLogsDefault   = 50
	consoleLogsMax       = 200
	consoleLogsCSVMax    = 10000
	consoleMaxHours      = 168
	consoleDefaultHours  = 24
	consoleDayLayout     = "2006-01-02"
	consoleOtherModels   = "기타"
	consoleTopDayModels  = 8
	consoleBlockedWindow = 30 * 24 * time.Hour
	// consoleScopeKeyMax mirrors the store's IN-list bound (consoleKeyInListMax).
	consoleScopeKeyMax = 200
)

// consoleCaller is the authenticated user of one console request with the keys they own.
type consoleCaller struct {
	meIdentity
	keys []store.APIKeyPublic
}

// consoleCaller authenticates a /me console request, enforces its method, and loads the
// caller's keys. On failure it has written the response.
func (s *Server) consoleCaller(w http.ResponseWriter, r *http.Request, methods ...string) (consoleCaller, bool) {
	w.Header().Set("Cache-Control", "no-store")
	me, ok := s.meKeyContext(r)
	if !ok {
		writeOpenAIError(w, http.StatusUnauthorized, "could not identify caller", "invalid_request_error", "invalid_api_key")
		return consoleCaller{}, false
	}
	allowed := false
	for _, m := range methods {
		allowed = allowed || r.Method == m
	}
	if !allowed {
		w.Header().Set("Allow", strings.Join(methods, ", "))
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return consoleCaller{}, false
	}
	keys, err := s.db.ListAPIKeysByUser(r.Context(), me.UserID)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "keys_failed")
		return consoleCaller{}, false
	}
	return consoleCaller{meIdentity: me, keys: keys}, true
}

// consoleHeavyPerUser is how many heavy console reads (/me/usage, /me/capacity,
// /me/logs.csv) one user may have running at once. Each scans up to 90 days of the
// user's requests; a dashboard issues one or two, and a script looping on them should
// queue in its own process, not as parallel scans on the database.
const consoleHeavyPerUser = 2

// consoleInflight counts the heavy reads each user has running. A user is in the map
// only while one of their reads runs, so it holds at most as many entries as there are
// requests in flight, and acquire and release allocate nothing once the map has room.
type consoleInflight struct {
	mu      sync.Mutex
	running map[string]uint8
}

func (c *consoleInflight) acquire(userID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running[userID] >= consoleHeavyPerUser {
		return false
	}
	if c.running == nil {
		c.running = map[string]uint8{}
	}
	c.running[userID]++
	return true
}

func (c *consoleInflight) release(userID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := c.running[userID]; n > 1 {
		c.running[userID] = n - 1
	} else {
		delete(c.running, userID)
	}
}

func (c *consoleInflight) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.running)
}

// consoleHeavyCaller is consoleCaller for a heavy read: it also takes one of the
// caller's slots, which the handler gives back with releaseHeavy when it is done.
// Over the cap it answers 429 console_busy with Retry-After: 1 itself.
func (s *Server) consoleHeavyCaller(w http.ResponseWriter, r *http.Request) (consoleCaller, bool) {
	caller, ok := s.consoleCaller(w, r, http.MethodGet)
	if !ok {
		return consoleCaller{}, false
	}
	if !s.consoleHeavy.acquire(caller.UserID) {
		w.Header().Set("Retry-After", "1")
		writeOpenAIError(w, http.StatusTooManyRequests, "another console report of yours is still running; retry in a moment", "rate_limit_error", "console_busy")
		return consoleCaller{}, false
	}
	return caller, true
}

func (s *Server) releaseHeavy(caller consoleCaller) { s.consoleHeavy.release(caller.UserID) }

// key returns one of the caller's keys.
func (c consoleCaller) key(id string) (store.APIKeyPublic, bool) {
	for _, k := range c.keys {
		if k.ID == id {
			return k, true
		}
	}
	return store.APIKeyPublic{}, false
}

// scope returns the request-log scope of the caller: the one key they asked for, which
// must be theirs, or all of their keys. A caller with no key gets a scope that matches
// nothing.
func (c consoleCaller) scope(keyID string) (store.ConsoleScope, bool) {
	if keyID != "" {
		if _, ok := c.key(keyID); !ok {
			return store.ConsoleScope{}, false
		}
		return store.ConsoleScope{UserID: c.UserID, KeyIDs: []string{keyID}}, true
	}
	scope := store.ConsoleScope{UserID: c.UserID}
	// Past the bound the scope is the user id alone, which the store turns into a
	// subquery over the caller's keys instead of an ever longer IN list.
	if len(c.keys) > 0 && len(c.keys) <= consoleScopeKeyMax {
		scope.KeyIDs = make([]string, len(c.keys))
		for i, k := range c.keys {
			scope.KeyIDs[i] = k.ID
		}
	}
	return scope, true
}

// scopeFromQuery is scope for the key_id query parameter, answering 404 itself.
func (c consoleCaller) scopeFromQuery(w http.ResponseWriter, r *http.Request) (store.ConsoleScope, bool) {
	scope, ok := c.scope(strings.TrimSpace(r.URL.Query().Get("key_id")))
	if !ok {
		writeOpenAIError(w, http.StatusNotFound, "api key not found", "invalid_request_error", "key_not_found")
	}
	return scope, ok
}

// consoleKeyUsable reports whether a key can still send requests.
func consoleKeyUsable(k store.APIKeyPublic, now time.Time) bool {
	if k.Status != "active" || strings.TrimSpace(k.RevokedAt) != "" {
		return false
	}
	if expires := parseAPITime(k.ExpiresAt); !expires.IsZero() && expires.Before(now) {
		return false
	}
	return true
}

// consoleKeyPrefix is the short handle a key is shown by. The gateway stores only the
// hash of a key's secret, so there is no secret prefix to show; the id is the public
// name of the key and its start is enough to tell two keys apart.
func consoleKeyPrefix(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// consoleIntParam reads an integer query parameter in [min, max]. An absent parameter is
// the fallback; a malformed or out-of-range one is refused rather than guessed at.
func consoleIntParam(w http.ResponseWriter, r *http.Request, name string, fallback, min, max int) (int, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return fallback, true
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < min || v > max {
		writeOpenAIError(w, http.StatusBadRequest, name+" must be an integer between "+strconv.Itoa(min)+" and "+strconv.Itoa(max), "invalid_request_error", "invalid_"+name)
		return 0, false
	}
	return v, true
}

// seoulMidnight returns 00:00 Asia/Seoul of the day t falls on.
func seoulMidnight(t time.Time) time.Time {
	t = t.In(seoulZone)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, seoulZone)
}

// consoleKRW trims the float noise of summed costs without rounding away the fractions
// of a won that small requests cost.
func consoleKRW(v float64) float64 {
	return math.Round(v*10000) / 10000
}

func consoleRatio(v float64) float64 {
	return math.Round(v*10000) / 10000
}

// consoleModelText and consoleProviderLabel are the boundary every stored model and
// provider name crosses on its way to a non-administrator: a legacy provider name or
// model alias that embeds a credential is replaced, as on the other personal endpoints.
func (s *Server) consoleModelText(value, rawProvider string) string {
	if value == "" {
		return ""
	}
	return boundedExternalProviderText(value, s.externalCredentialProjectionArgs(rawProvider)...)
}

func (s *Server) consoleProviderLabel(rawProvider string) string {
	return boundedExternalProviderLabelOrEmpty(rawProvider, s.externalCredentialProjectionArgs(rawProvider)...)
}

// consolePrice is the unit price of a model as the console shows it, or nil when the
// gateway has no price for it. A model without its own cached-input price is charged
// the input price for cached tokens, and that is what is shown.
func consolePrice(model string, prices map[string]config.ModelPrice) any {
	price, ok := audit.PriceFor(model, prices)
	if !ok {
		return nil
	}
	cached := price.CachedInputKRWPer1M
	if cached <= 0 {
		cached = price.InputKRWPer1M
	}
	return map[string]any{
		"input_krw_per_1m":        price.InputKRWPer1M,
		"output_krw_per_1m":       price.OutputKRWPer1M,
		"cached_input_krw_per_1m": cached,
	}
}

// consoleErrorCode reduces request_logs.error to a short code. An upstream failure is
// stored as "upstream_502: <redacted message>"; the message is the upstream's text and
// stays in the receipt an owner can open, not in a list.
func consoleErrorCode(raw string) string {
	code, _, _ := strings.Cut(raw, ":")
	code = strings.TrimSpace(code)
	if len(code) > 64 {
		return "error"
	}
	for _, c := range code {
		if !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') && c != '_' && c != '-' && c != '.' {
			return "error"
		}
	}
	return code
}

// consoleRateLimits is the {rpm, tpm, enabled} object of the rate limit screens.
func (s *Server) consoleRateLimits(userID string) map[string]any {
	// What a key of this user that has no override of its own is limited to: the user's
	// override where there is one, else the global default (rate_limit_overrides.go).
	eff := s.effectiveRateLimit("", userID)
	rpm, tpm := eff.KeyRPM, eff.KeyTPM
	return map[string]any{
		"rpm": rpm, "tpm": tpm, "enabled": rpm > 0 || tpm > 0,
		"rpm_source": eff.KeyRPMSource, "tpm_source": eff.KeyTPMSource,
		// The cap on all of the user's keys together; 0 when there is none.
		"user_rpm": eff.UserRPM, "user_tpm": eff.UserTPM,
	}
}
