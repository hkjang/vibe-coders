package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"time"

	"vibe-coders/internal/store"
)

// User console playground (docs/USER_CONSOLE_DESIGN.md section 3.6).
//
// The playground is the caller chatting through one of their own API keys without
// pasting its secret: the session identifies the user, the server picks (or is told)
// one of the user's keys, and the request then runs through the ordinary pipeline as
// that key. Quota, DLP, policy, the rate limit, the model list of the key and request
// logging all apply because nothing is bypassed, and the request shows up in the
// caller's own usage. No administrator scope is involved and the synthetic super_admin
// context of the admin chat console is never used here.

const (
	playgroundMaxMessages  = 100
	playgroundMaxBodyBytes = 1 << 20
	playgroundCatalogTTL   = time.Minute
	playgroundRecentWindow = 30 * 24 * time.Hour
	playgroundChatScope    = "chat:completion"
	playgroundNoKey        = "no_key"
	playgroundScopeMissing = "scope_missing"
)

type consoleCatalogModel struct {
	ID       string
	Provider string
}

// consoleModelCatalog is the gateway's model list as the playground last read it.
type consoleModelCatalog struct {
	fetchedAt time.Time
	models    []consoleCatalogModel
}

// playgroundCatalog returns the models the gateway advertises on GET /v1/models, read
// through that very handler so the playground offers what a client would discover:
// every provider's catalogue and the operator's virtual models. The answer is cached
// briefly because producing it asks each upstream; a failed read keeps the last good one.
func (s *Server) playgroundCatalog(r *http.Request) []consoleCatalogModel {
	previous := s.consoleCatalog.Load()
	if previous != nil && time.Since(previous.fetchedAt) < playgroundCatalogTTL {
		return previous.models
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil).WithContext(r.Context())
	req.RemoteAddr = r.RemoteAddr
	req.Header.Set("User-Agent", "vibe-console-playground")
	rec := httptest.NewRecorder()
	s.handleOpenAI(rec, req)
	var parsed struct {
		Data []struct {
			ID       string `json:"id"`
			Provider string `json:"provider"`
			OwnedBy  string `json:"owned_by"`
		} `json:"data"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &parsed) != nil || len(parsed.Data) == 0 {
		if previous != nil {
			return previous.models
		}
		return nil
	}
	models := make([]consoleCatalogModel, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			models = append(models, consoleCatalogModel{ID: id, Provider: firstNonEmpty(m.Provider, m.OwnedBy)})
		}
	}
	s.consoleCatalog.Store(&consoleModelCatalog{fetchedAt: time.Now(), models: models})
	return models
}

// playgroundKeys splits the caller's keys into those the playground may chat with from
// this client, newest use first, and reports why there are none when there are none.
//
// A key qualifies under the checks real authentication applies to it: active and not
// expired, allowed from the caller's address, and holding chat:completion when scopes
// are enforced. Running the pipeline with an injected identity skips those checks, so
// they are made here; otherwise the playground would be a way around a key's own limits.
func (s *Server) playgroundKeys(r *http.Request, caller consoleCaller, now time.Time) (usable []store.APIKeyPublic, reason string) {
	active, scoped := 0, 0
	address := clientIP(r)
	for _, k := range caller.keys {
		if !consoleKeyUsable(k, now) {
			continue
		}
		active++
		if s.cfg.Auth.Enabled && !hasScope(k.Scopes, playgroundChatScope) {
			continue
		}
		scoped++
		if !ipAllowed(address, k.AllowedIPs) {
			continue
		}
		usable = append(usable, k)
	}
	switch {
	case len(usable) > 0:
		return usable, ""
	case active > 0 && scoped == 0:
		return nil, playgroundScopeMissing
	default:
		return nil, playgroundNoKey
	}
}

// sortKeysByLastUse orders keys by their newest request, then by creation, newest first.
func sortKeysByLastUse(keys []store.APIKeyPublic, lastUsed map[string]string) {
	sort.SliceStable(keys, func(i, j int) bool {
		a, b := lastUsed[keys[i].ID], lastUsed[keys[j].ID]
		if a != b {
			return a > b
		}
		return keys[i].CreatedAt > keys[j].CreatedAt
	})
}

// playgroundCaller is consoleCaller for the playground, which only a signed-in session
// may use. A proxy key identifies its owner, but the playground chooses which of the
// owner's keys a chat runs under (key_id, or the most recently used one). Accepting a
// key here would let a narrow key — one scope, one model — chat through the owner's
// broader keys. The playground is a browser feature; an API client calls /v1 directly
// with the key it holds, under that key's own limits.
func (s *Server) playgroundCaller(w http.ResponseWriter, r *http.Request, method string) (consoleCaller, bool) {
	caller, ok := s.consoleCaller(w, r, method)
	if !ok {
		return consoleCaller{}, false
	}
	if claims, session := s.currentAccessClaims(r); !session || claims.Subject != caller.UserID {
		writeOpenAIError(w, http.StatusForbidden, "the playground requires a signed-in session; API keys call /v1 directly", "permission_error", "playground_session_required")
		return consoleCaller{}, false
	}
	return caller, true
}

// GET /me/playground/models
func (s *Server) handleMePlaygroundModels(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.playgroundCaller(w, r, http.MethodGet)
	if !ok {
		return
	}
	ctx := r.Context()
	now := time.Now()
	usable, reason := s.playgroundKeys(r, caller, now)
	if len(usable) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"can_chat": false, "reason": reason, "models": []any{}, "default_model": "", "keys": []any{}})
		return
	}
	scope, _ := caller.scope("")
	recent, err := s.db.ConsoleUsageGroups(ctx, scope, now.Add(-playgroundRecentWindow), now.Add(time.Second), "")
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "playground_failed")
		return
	}
	lastUsed := map[string]string{}
	requestsByModel := map[string]int64{}
	providerByModel := map[string]string{}
	for _, g := range recent {
		if g.LastAt > lastUsed[g.KeyID] {
			lastUsed[g.KeyID] = g.LastAt
		}
		requestsByModel[g.Model] += g.Requests
		if providerByModel[g.Model] == "" {
			providerByModel[g.Model] = g.Provider
		}
	}
	sortKeysByLastUse(usable, lastUsed)

	catalog := s.playgroundCatalog(r)
	if len(catalog) == 0 {
		// No catalogue to offer (every upstream failed to list): fall back to the
		// models the caller demonstrably reached lately rather than an empty picker.
		for model := range requestsByModel {
			if model != "(unknown)" {
				catalog = append(catalog, consoleCatalogModel{ID: model, Provider: providerByModel[model]})
			}
		}
		sort.Slice(catalog, func(i, j int) bool { return catalog[i].ID < catalog[j].ID })
	}
	tags := map[string][]string{}
	if rows, err := s.db.ListModelUsageTags(ctx); err == nil {
		for _, t := range rows {
			for _, tag := range strings.Split(t.GoodFor, ",") {
				if tag = strings.TrimSpace(tag); tag != "" {
					tags[t.Model] = append(tags[t.Model], tag)
				}
			}
		}
	}
	prices := s.pricingMap(ctx)
	models := []map[string]any{}
	defaultModel, mostUsed := "", int64(0)
	for _, m := range catalog {
		// A model is offered when at least one usable key may call it. Which key a
		// chat runs under is chosen per request, and that key's list decides there.
		allowed := false
		for _, k := range usable {
			if listAllows(m.ID, k.AllowedModels, k.DeniedModels) {
				allowed = true
				break
			}
		}
		if !allowed {
			continue
		}
		id := s.consoleModelText(m.ID, m.Provider)
		models = append(models, map[string]any{
			"id": id, "provider": s.consoleProviderLabel(m.Provider), "price": consolePrice(m.ID, prices), "tags": nonNilStrings(tags[m.ID]),
		})
		if defaultModel == "" || requestsByModel[m.ID] > mostUsed {
			defaultModel, mostUsed = id, requestsByModel[m.ID]
		}
	}
	keyRows := make([]map[string]any, 0, len(usable))
	for _, k := range usable {
		keyRows = append(keyRows, map[string]any{"key_id": k.ID, "name": k.Name, "prefix": consoleKeyPrefix(k.ID)})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"can_chat": true, "reason": "", "models": models, "default_model": defaultModel, "keys": keyRows,
	})
}

type playgroundRequest struct {
	Model    string `json:"model"`
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
	System      string   `json:"system"`
	Temperature *float64 `json:"temperature"`
	TopP        *float64 `json:"top_p"`
	MaxTokens   *int     `json:"max_tokens"`
	KeyID       string   `json:"key_id"`
}

// POST /me/playground/stream
func (s *Server) handleMePlaygroundStream(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.playgroundCaller(w, r, http.MethodPost)
	if !ok {
		return
	}
	bad := func(message, code string) {
		writeOpenAIError(w, http.StatusBadRequest, message, "invalid_request_error", code)
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, playgroundMaxBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeOpenAIError(w, http.StatusRequestEntityTooLarge, "request body exceeds 1 MiB", "invalid_request_error", "payload_too_large")
			return
		}
		bad("failed to read request body", "invalid_body")
		return
	}
	var input playgroundRequest
	if err := json.Unmarshal(raw, &input); err != nil {
		bad("invalid JSON body", "invalid_body")
		return
	}
	input.Model = strings.TrimSpace(input.Model)
	switch {
	case input.Model == "":
		bad("model is required", "missing_model")
		return
	case len(input.Messages) == 0:
		bad("messages must not be empty", "missing_messages")
		return
	case len(input.Messages) > playgroundMaxMessages:
		bad("too many messages (at most 100)", "too_many_messages")
		return
	case input.Temperature != nil && (*input.Temperature < 0 || *input.Temperature > 2):
		bad("temperature must be between 0 and 2", "invalid_temperature")
		return
	case input.TopP != nil && (*input.TopP < 0 || *input.TopP > 1):
		bad("top_p must be between 0 and 1", "invalid_top_p")
		return
	case input.MaxTokens != nil && *input.MaxTokens < 1:
		bad("max_tokens must be at least 1", "invalid_max_tokens")
		return
	}
	messages := make([]map[string]string, 0, len(input.Messages)+1)
	if system := strings.TrimSpace(input.System); system != "" {
		messages = append(messages, map[string]string{"role": "system", "content": input.System})
	}
	for _, m := range input.Messages {
		switch m.Role {
		case "system", "user", "assistant":
		default:
			bad("message role must be system, user or assistant", "invalid_role")
			return
		}
		messages = append(messages, map[string]string{"role": m.Role, "content": m.Content})
	}

	authCtx, status, code, message := s.playgroundAuthContext(r, caller, strings.TrimSpace(input.KeyID))
	if authCtx == nil {
		typ := "invalid_request_error"
		switch {
		case status == http.StatusForbidden:
			typ = "permission_error"
		case status >= http.StatusInternalServerError:
			typ = "server_error"
		}
		writeOpenAIError(w, status, message, typ, code)
		return
	}

	body := map[string]any{
		"model": input.Model, "messages": messages, "stream": true,
		// Ask for the closing usage chunk: it is what prices the request exactly and
		// what the rate limiter corrects its estimate with.
		"stream_options": map[string]any{"include_usage": true},
	}
	if input.Temperature != nil {
		body["temperature"] = *input.Temperature
	}
	if input.TopP != nil {
		body["top_p"] = *input.TopP
	}
	if input.MaxTokens != nil {
		body["max_tokens"] = *input.MaxTokens
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		bad("invalid chat body", "invalid_body")
		return
	}

	// The request's own context is the parent: it carries the caller's client address
	// (quota by IP, the request log) and ends the upstream call when the browser leaves.
	ctx := context.WithValue(r.Context(), chatTestAuthContextKey{}, chatTestInjectedAuth{APIKeyID: authCtx.APIKeyID, AuthCtx: authCtx})
	internal := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(encoded)).WithContext(ctx)
	internal.RemoteAddr = r.RemoteAddr
	internal.Header.Set("Content-Type", "application/json")
	internal.Header.Set("Accept", "text/event-stream")
	internal.Header.Set("User-Agent", "vibe-console-playground")
	internal.Header.Set("X-Request-ID", newID("trace_playground"))
	// The pipeline writes straight to the caller: server-sent events when the upstream
	// answers, or its own JSON error with its own status when a step refuses first.
	s.handleOpenAI(w, internal)
}

// playgroundAuthContext resolves the key a playground chat runs under and returns its
// auth context, or nil with the refusal to send.
func (s *Server) playgroundAuthContext(r *http.Request, caller consoleCaller, keyID string) (*store.AuthContext, int, string, string) {
	now := time.Now()
	usable, reason := s.playgroundKeys(r, caller, now)
	noKey := func() (*store.AuthContext, int, string, string) {
		return nil, http.StatusConflict, "playground_no_key", "you have no usable API key; issue one first"
	}
	noScope := func() (*store.AuthContext, int, string, string) {
		return nil, http.StatusForbidden, playgroundScopeMissing, "the API key lacks the chat:completion scope"
	}
	chosen := ""
	if keyID != "" {
		key, owned := caller.key(keyID)
		if !owned {
			return nil, http.StatusNotFound, "key_not_found", "api key not found"
		}
		switch {
		case !consoleKeyUsable(key, now):
			return noKey()
		case s.cfg.Auth.Enabled && !hasScope(key.Scopes, playgroundChatScope):
			return noScope()
		case !ipAllowed(clientIP(r), key.AllowedIPs):
			return nil, http.StatusForbidden, "ip_denied", "the API key is not allowed from this address"
		}
		chosen = keyID
	} else {
		if len(usable) == 0 {
			if reason == playgroundScopeMissing {
				return noScope()
			}
			return noKey()
		}
		// The most recently used key, so the playground behaves like the client the
		// caller was just using; a caller with no traffic yet gets their newest key.
		scope, _ := caller.scope("")
		lastUsed, err := s.db.ConsoleKeyLastUsed(r.Context(), scope, now.Add(-playgroundRecentWindow))
		if err != nil {
			return nil, http.StatusInternalServerError, "playground_failed", "personal operation failed"
		}
		sortKeysByLastUse(usable, lastUsed)
		chosen = usable[0].ID
	}

	// Read the key as authentication does. FindActiveAPIKeyByHash applies the rotation
	// retirement deadline, which the public listing above does not know about.
	key, found, err := s.db.GetAPIKey(r.Context(), chosen)
	if err == nil && found {
		key, found, err = s.db.FindActiveAPIKeyByHash(r.Context(), key.KeyHash)
	}
	if err != nil {
		return nil, http.StatusServiceUnavailable, "api_key_lookup_failed", "could not verify the API key"
	}
	// Ownership is re-checked on the row that will be used, not only on the listing.
	if !found || key.UserID != caller.UserID || key.Status != "active" || !key.RevokedAt.IsZero() ||
		(!key.ExpiresAt.IsZero() && key.ExpiresAt.Before(now.UTC())) {
		return noKey()
	}
	authCtx := authContextFromAPIKey(key)
	s.enrichAuthContextTeam(r.Context(), &authCtx)
	return &authCtx, 0, "", ""
}
