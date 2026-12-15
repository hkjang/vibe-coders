package proxy

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"vibe-coders/internal/store"
)

// GET /admin/limits/live — who is using the gateway right now (live_usage.go).
//
// The answer sums every instance's ten-second buckets over the window, leaving out the
// bucket still open, groups keys under their user (a key without a user is its own
// group), and ranks the groups. Only the ranked page reads key details and users, so the
// cost of a poll does not grow with the number of keys in the catalog. Names and emails
// are masked here: the screen never receives them in full.

const (
	liveDefaultWindow = 60
	liveDefaultLimit  = 20
	liveMaxLimit      = 100
	// liveMaxGroupedKeys bounds the keys one answer groups: the busiest ones by tokens.
	liveMaxGroupedKeys = 5000
	// liveCacheTTL lets several administrators polling at once share one database read.
	liveCacheTTL = 2 * time.Second
	// liveReadTimeout bounds that shared read, so that a stalled database cannot keep
	// the pollers queued behind it waiting indefinitely.
	liveReadTimeout = 10 * time.Second
)

var liveWindows = map[int]bool{60: true, 300: true, 900: true, 3600: true}

var liveSorts = map[string]bool{"tokens": true, "requests": true, "throttled": true, "errors": true}

type liveKeyView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Revision string `json:"revision"`
	// Registered is false for an identity the gateway does not manage as a key
	// (anonymous, passthrough): it cannot be suspended.
	Registered       bool    `json:"registered"`
	RPM              float64 `json:"rpm"`
	TPM              float64 `json:"tpm"`
	Requests         int64   `json:"requests"`
	Tokens           int64   `json:"tokens"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	Errors           int64   `json:"errors"`
	Throttled        int64   `json:"throttled"`
	LastSeenAt       string  `json:"last_seen_at"`
	// The key's effective per-minute limits (0 = unlimited).
	LimitRPM int `json:"limit_rpm"`
	LimitTPM int `json:"limit_tpm"`
}

type liveGroupView struct {
	// ID is "user:<id>" or, for a key without a user, "key:<id>".
	ID     string `json:"id"`
	UserID string `json:"user_id"`
	// Label is the masked name and email of the user, or the masked owner of the key.
	Label            string        `json:"label"`
	Team             string        `json:"team"`
	RPM              float64       `json:"rpm"`
	TPM              float64       `json:"tpm"`
	Requests         int64         `json:"requests"`
	Tokens           int64         `json:"tokens"`
	Errors           int64         `json:"errors"`
	Throttled        int64         `json:"throttled"`
	TokenShare       float64       `json:"token_share"`
	LimitUserRPM     int           `json:"limit_user_rpm"`
	LimitUserTPM     int           `json:"limit_user_tpm"`
	Keys             []liveKeyView `json:"keys"`
	promptTokens     int64
	completionTokens int64
}

type liveTotalsView struct {
	RPM         float64 `json:"rpm"`
	TPM         float64 `json:"tpm"`
	Requests    int64   `json:"requests"`
	Tokens      int64   `json:"tokens"`
	Errors      int64   `json:"errors"`
	Throttled   int64   `json:"throttled"`
	ActiveUsers int     `json:"active_groups"`
	ActiveKeys  int     `json:"active_keys"`
}

// liveCache keeps the last database read per window and team scope.
type liveCache struct {
	mu      sync.Mutex
	entries map[string]liveCacheEntry
}

type liveCacheEntry struct {
	at     time.Time
	until  int64
	window store.LiveUsageWindow
	owners map[string]store.LiveUsageKeyOwner
}

func (s *Server) handleLimitLive(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	window := liveDefaultWindow
	if raw := query.Get("window"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || !liveWindows[n] {
			writeOpenAIError(w, http.StatusBadRequest, "window must be 60, 300, 900 or 3600", "invalid_request_error", "invalid_query")
			return
		}
		window = n
	}
	limit := liveDefaultLimit
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > liveMaxLimit {
			writeOpenAIError(w, http.StatusBadRequest, "limit must be between 1 and 100", "invalid_request_error", "invalid_query")
			return
		}
		limit = n
	}
	sortBy := "tokens"
	if raw := query.Get("sort"); raw != "" {
		if !liveSorts[raw] {
			writeOpenAIError(w, http.StatusBadRequest, "sort must be tokens, requests, throttled or errors", "invalid_request_error", "invalid_query")
			return
		}
		sortBy = raw
	}
	scope, err := s.limitsScope(r)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "team scope unavailable", "server_error", "team_scope_failed")
		return
	}
	var teams []string
	cacheKey := strconv.Itoa(window) + "|*"
	if scope != nil {
		teams = []string{}
		if !scope.none {
			teams = scope.identities
		}
		cacheKey = strconv.Itoa(window) + "|" + strings.Join(teams, "\x00")
	}

	now := time.Now()
	entry, err := s.liveUsageRead(r, cacheKey, now, int64(window), teams)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "live usage unavailable", "server_error", "live_usage_failed")
		return
	}

	minutes := float64(window) / 60
	perMinute := func(n int64) float64 { return float64(int64(float64(n)/minutes*10+0.5)) / 10 }
	groups := map[string]*liveGroupView{}
	totals := liveTotalsView{}
	for _, k := range entry.window.Keys {
		owner, registered := entry.owners[k.APIKeyID]
		id := "key:" + k.APIKeyID
		if registered && owner.UserID != "" {
			id = "user:" + owner.UserID
		}
		g := groups[id]
		if g == nil {
			g = &liveGroupView{ID: id, UserID: owner.UserID, Team: owner.Team, Keys: []liveKeyView{}}
			if owner.UserID == "" {
				g.Label = maskPersonLabel(owner.Owner, "")
			}
			groups[id] = g
		}
		g.Requests += k.Requests
		g.Tokens += k.Tokens
		g.Errors += k.Errors
		g.Throttled += k.Throttled
		g.promptTokens += k.PromptTokens
		g.completionTokens += k.CompletionTokens
		g.Keys = append(g.Keys, liveKeyView{
			ID: k.APIKeyID, Name: owner.Name, Status: owner.Status, Registered: registered,
			RPM: perMinute(k.Requests), TPM: perMinute(k.Tokens), Requests: k.Requests, Tokens: k.Tokens,
			PromptTokens: k.PromptTokens, CompletionTokens: k.CompletionTokens, Errors: k.Errors, Throttled: k.Throttled,
			LastSeenAt: time.Unix(k.LastBucket+store.LiveUsageBucketSeconds, 0).UTC().Format(time.RFC3339),
		})
		totals.Requests += k.Requests
		totals.Tokens += k.Tokens
		totals.Errors += k.Errors
		totals.Throttled += k.Throttled
	}
	totals.ActiveKeys = len(entry.window.Keys)
	totals.ActiveUsers = len(groups)
	totals.RPM, totals.TPM = perMinute(totals.Requests), perMinute(totals.Tokens)

	metric := func(g *liveGroupView) int64 {
		switch sortBy {
		case "requests":
			return g.Requests
		case "throttled":
			return g.Throttled
		case "errors":
			return g.Errors
		}
		return g.Tokens
	}
	ranked := make([]*liveGroupView, 0, len(groups))
	for _, g := range groups {
		ranked = append(ranked, g)
	}
	sort.Slice(ranked, func(i, j int) bool {
		if a, b := metric(ranked[i]), metric(ranked[j]); a != b {
			return a > b
		}
		if ranked[i].Tokens != ranked[j].Tokens {
			return ranked[i].Tokens > ranked[j].Tokens
		}
		return ranked[i].ID < ranked[j].ID
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}

	// Details for the ranked page only: users to label, and key rows to carry the
	// revision a suspension must send back.
	userIDs := []string{}
	keyIDs := []string{}
	for _, g := range ranked {
		if g.UserID != "" {
			userIDs = append(userIDs, g.UserID)
		}
		for _, k := range g.Keys {
			if k.Registered {
				keyIDs = append(keyIDs, k.ID)
			}
		}
	}
	users, err := s.db.LiveUsageUsers(r.Context(), userIDs)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "live usage unavailable", "server_error", "live_usage_failed")
		return
	}
	catalog, err := s.db.LiveUsageKeys(r.Context(), keyIDs, teams)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "live usage unavailable", "server_error", "live_usage_failed")
		return
	}
	byID := make(map[string]store.APIKeyPublic, len(catalog))
	for _, k := range catalog {
		byID[k.ID] = k
	}
	lim := s.limitsConf()
	overrides := s.rateOverrides.Load()
	for _, g := range ranked {
		if g.UserID != "" {
			u := users[g.UserID]
			g.Label = maskPersonLabel(u.Name, u.Email)
		}
		if totals.Tokens > 0 {
			g.TokenShare = float64(int64(float64(g.Tokens)/float64(totals.Tokens)*1000+0.5)) / 1000
		}
		g.RPM, g.TPM = perMinute(g.Requests), perMinute(g.Tokens)
		for i := range g.Keys {
			k := &g.Keys[i]
			if row, ok := byID[k.ID]; ok {
				k.Name, k.Status, k.Revision = row.Name, row.Status, row.Revision
			}
			eff := resolveRateLimit(lim, overrides, k.ID, g.UserID)
			k.LimitRPM, k.LimitTPM = eff.KeyRPM, eff.KeyTPM
			g.LimitUserRPM, g.LimitUserTPM = eff.UserRPM, eff.UserTPM
		}
		sort.Slice(g.Keys, func(i, j int) bool {
			if g.Keys[i].Tokens != g.Keys[j].Tokens {
				return g.Keys[i].Tokens > g.Keys[j].Tokens
			}
			return g.Keys[i].ID < g.Keys[j].ID
		})
	}

	views := make([]liveGroupView, 0, len(ranked))
	for _, g := range ranked {
		views = append(views, *g)
	}
	var latest string
	if entry.window.LatestBucket > 0 {
		latest = time.Unix(entry.window.LatestBucket+store.LiveUsageBucketSeconds, 0).UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at":   now.UTC().Format(time.RFC3339),
		"window_seconds": window,
		"bucket_seconds": store.LiveUsageBucketSeconds,
		"until":          time.Unix(entry.until, 0).UTC().Format(time.RFC3339),
		"latest_at":      latest,
		"instances":      entry.window.Instances,
		"sort":           sortBy,
		"totals":         totals,
		"groups":         views,
		"collector":      s.liveUsageHealth(),
	})
}

// liveUsageRead sums the window's buckets and loads their keys' owners, sharing one read
// among callers with the same window and team scope for liveCacheTTL.
func (s *Server) liveUsageRead(r *http.Request, cacheKey string, now time.Time, window int64, teams []string) (liveCacheEntry, error) {
	s.liveCache.mu.Lock()
	defer s.liveCache.mu.Unlock()
	if e, ok := s.liveCache.entries[cacheKey]; ok && now.Sub(e.at) < liveCacheTTL {
		return e, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), liveReadTimeout)
	defer cancel()
	// The open bucket is still being counted (and not yet written), so it is left out.
	until := liveUsageBucketOf(now.Unix())
	win, err := s.db.LiveUsage(ctx, until-window, until, teams)
	if err != nil {
		return liveCacheEntry{}, err
	}
	if len(win.Keys) > liveMaxGroupedKeys {
		sort.Slice(win.Keys, func(i, j int) bool { return win.Keys[i].Tokens > win.Keys[j].Tokens })
		win.Keys = win.Keys[:liveMaxGroupedKeys]
	}
	ids := make([]string, 0, len(win.Keys))
	for _, k := range win.Keys {
		ids = append(ids, k.APIKeyID)
	}
	owners, err := s.db.LiveUsageKeyOwners(ctx, ids)
	if err != nil {
		return liveCacheEntry{}, err
	}
	e := liveCacheEntry{at: now, until: until, window: win, owners: owners}
	if s.liveCache.entries == nil || len(s.liveCache.entries) > 64 {
		s.liveCache.entries = map[string]liveCacheEntry{}
	}
	s.liveCache.entries[cacheKey] = e
	return e, nil
}

// maskPersonLabel masks a name and an email for display: "홍*동 (ho***@example.com)".
// Either may be empty. A value that looks like an email is masked as one.
func maskPersonLabel(name, email string) string {
	name, email = strings.TrimSpace(name), strings.TrimSpace(email)
	if email == "" && strings.Contains(name, "@") {
		name, email = "", name
	}
	parts := []string{}
	if name != "" {
		parts = append(parts, maskName(name))
	}
	if email != "" {
		masked := maskEmail(email)
		if len(parts) > 0 {
			masked = "(" + masked + ")"
		}
		parts = append(parts, masked)
	}
	return strings.Join(parts, " ")
}

// maskName keeps the first and (from three characters) the last character.
func maskName(name string) string {
	runes := []rune(name)
	switch n := len(runes); {
	case n <= 1:
		return name
	case n == 2:
		return string(runes[0]) + "*"
	default:
		return string(runes[0]) + strings.Repeat("*", n-2) + string(runes[n-1])
	}
}

// maskEmail keeps the first two characters of the local part and the domain.
func maskEmail(email string) string {
	local, domain, ok := strings.Cut(email, "@")
	if !ok {
		return maskName(email)
	}
	keep := 2
	if utf8.RuneCountInString(local) <= 2 {
		keep = 1
	}
	runes := []rune(local)
	if len(runes) < keep {
		keep = len(runes)
	}
	return string(runes[:keep]) + "***@" + domain
}
