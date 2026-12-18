package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"vibe-coders/internal/store"
)

type playgroundModelsJSONBody struct {
	CanChat bool   `json:"can_chat"`
	Reason  string `json:"reason"`
	Models  []struct {
		ID       string   `json:"id"`
		Provider string   `json:"provider"`
		Tags     []string `json:"tags"`
		Price    *struct {
			Input float64 `json:"input_krw_per_1m"`
		} `json:"price"`
	} `json:"models"`
	DefaultModel string `json:"default_model"`
	Keys         []struct {
		KeyID  string `json:"key_id"`
		Name   string `json:"name"`
		Prefix string `json:"prefix"`
	} `json:"keys"`
}

func playgroundBody(model, keyID string) map[string]any {
	body := map[string]any{"model": model, "messages": []map[string]string{{"role": "user", "content": "hello from main.go"}}}
	if keyID != "" {
		body["key_id"] = keyID
	}
	return body
}

func TestUserConsolePlaygroundStreamsUnderTheCallersOwnKey(t *testing.T) {
	env := newConsoleEnv(t, nil)
	ctx := context.Background()
	// Her first key may only call test-model and other-model; her second has no list.
	key, _, err := env.db.GetAPIKey(ctx, aliceKeyID1)
	if err != nil {
		t.Fatal(err)
	}
	key.AllowedModels = []string{"test-model", "other-model"}
	if err := env.db.UpsertAPIKey(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := env.db.UpsertModelUsageTag(ctx, &store.ModelUsageTag{Model: "test-model", GoodFor: "refactor, debug"}); err != nil {
		t.Fatal(err)
	}
	// One earlier call with the first key makes it the most recently used one.
	if resp, body := env.chat(t, env.aliceKey1, "other-model", false); resp.StatusCode != 200 {
		t.Fatalf("warm-up: %d %s", resp.StatusCode, body)
	}
	env.waitLogged(t, aliceUser, 1)

	var models playgroundModelsJSONBody
	env.getJSON(t, env.alice, "/me/playground/models", &models)
	if !models.CanChat || models.Reason != "" || len(models.Keys) != 2 || models.Keys[0].KeyID != aliceKeyID1 || models.Keys[0].Name != "alice-main" || models.Keys[0].Prefix != "key_alice_on" {
		t.Fatalf("models: can_chat=%v reason=%q keys=%+v", models.CanChat, models.Reason, models.Keys)
	}
	// The gateway's catalogue, limited to what at least one of her keys may call (the
	// second key has no restriction, so all three), with prices where known.
	ids := []string{}
	for _, m := range models.Models {
		ids = append(ids, m.ID)
		switch m.ID {
		case "test-model":
			if m.Price == nil || m.Price.Input != 1_000_000 || strings.Join(m.Tags, ",") != "refactor,debug" || m.Provider == "" {
				t.Fatalf("test-model = %+v", m)
			}
		case "free-model":
			if m.Price != nil || m.Tags == nil {
				t.Fatalf("free-model = %+v", m)
			}
		}
	}
	if strings.Join(ids, ",") != "test-model,other-model,free-model" || models.DefaultModel != "other-model" {
		t.Fatalf("models = %v, default %q", ids, models.DefaultModel)
	}
	// With the unrestricted key denying one model and the other key not allowing it,
	// no key of hers may call it, and it is not offered.
	second, _, _ := env.db.GetAPIKey(ctx, aliceKeyID2)
	second.DeniedModels = []string{"free-*"}
	if err := env.db.UpsertAPIKey(ctx, second); err != nil {
		t.Fatal(err)
	}
	env.getJSON(t, env.alice, "/me/playground/models", &models)
	if len(models.Models) != 2 || models.Models[0].ID != "test-model" || models.Models[1].ID != "other-model" {
		t.Fatalf("after denying free-*: %+v", models.Models)
	}
	// No secret and no hash of a key ever appears in the answer.
	if _, raw := env.call(t, http.MethodGet, env.alice, "/me/playground/models", nil); strings.Contains(string(raw), env.aliceKey1) || strings.Contains(string(raw), hashProxyKey(env.aliceKey1)) {
		t.Fatal("the model list exposes key material")
	}

	// The stream: server-sent events relayed as the upstream sent them, under the most
	// recently used key since none was named.
	resp, body := env.call(t, http.MethodPost, env.alice, "/me/playground/stream", map[string]any{
		"model": "test-model", "system": "be brief", "temperature": 0.2, "top_p": 0.9, "max_tokens": 64,
		"messages": []map[string]string{{"role": "user", "content": "hello from main.go"}},
	})
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream: %d %q %s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	if string(body) != consoleStreamFirstChunk+consoleStreamSecondChunk+consoleStreamUsageChunk+consoleStreamDone {
		t.Fatalf("stream body was not relayed verbatim:\n%s", body)
	}
	if resp.Header.Get("X-Api-Key-Id") != aliceKeyID1 {
		t.Fatalf("stream ran as %q", resp.Header.Get("X-Api-Key-Id"))
	}
	// It is an ordinary request of hers: logged under her key, priced, and counted.
	env.waitLogged(t, aliceUser, 2)
	var logs consoleLogsJSONBody
	env.getJSON(t, env.alice, "/me/logs?model=test-model", &logs)
	if len(logs.Rows) != 1 || logs.Rows[0].KeyID != aliceKeyID1 || !logs.Rows[0].Stream || logs.Rows[0].StatusCode != 200 ||
		logs.Rows[0].InputTokens != consolePrompt || logs.Rows[0].OutputTokens != consoleCompletion || logs.Rows[0].CostKRW != costTestModel || logs.Rows[0].Endpoint != "/v1/chat/completions" {
		t.Fatalf("playground log row = %+v", logs.Rows)
	}
	var usage consoleUsageJSONBody
	env.getJSON(t, env.alice, "/me/usage?days=1", &usage)
	if usage.Totals.Requests != 2 || usage.Totals.CostKRW != costTestModel+costOtherModel || usage.Totals.TotalTokens != 2*consoleTotal {
		t.Fatalf("usage after the playground call = %+v", usage.Totals)
	}
	// The request ran with the key's identity, not an administrator's: the log row's
	// key is hers, and bob sees nothing of it.
	var bobUsage consoleUsageJSONBody
	env.getJSON(t, env.bob, "/me/usage?days=1", &bobUsage)
	if bobUsage.Totals.Requests != 0 {
		t.Fatalf("bob's usage after alice's playground call = %+v", bobUsage.Totals)
	}

	// A named key of her own is used; someone else's, or an unknown one, is not found.
	resp, _ = env.call(t, http.MethodPost, env.alice, "/me/playground/stream", playgroundBody("test-model", aliceKeyID2))
	if resp.StatusCode != 200 || resp.Header.Get("X-Api-Key-Id") != aliceKeyID2 {
		t.Fatalf("named key: %d as %q", resp.StatusCode, resp.Header.Get("X-Api-Key-Id"))
	}
	for _, foreign := range []string{bobKeyID, "key_nobody"} {
		resp, body = env.call(t, http.MethodPost, env.alice, "/me/playground/stream", playgroundBody("test-model", foreign))
		wantConsoleError(t, resp, body, http.StatusNotFound, "key_not_found")
	}
	env.waitLogged(t, aliceUser, 3)
	env.waitLogged(t, bobUser, 0)
	if total, _ := env.db.ConsoleUsageTotals(ctx, store.ConsoleScope{UserID: bobUser}, time.Now().Add(-time.Hour), time.Now().Add(time.Hour), ""); total.Requests != 0 {
		t.Fatalf("a request was logged under bob's key: %+v", total)
	}

	// What the pipeline refuses is relayed with its own status and JSON body: the
	// first key's model list, and the upstream's own failure.
	resp, body = env.call(t, http.MethodPost, env.alice, "/me/playground/stream", playgroundBody("free-model", aliceKeyID1))
	wantConsoleError(t, resp, body, http.StatusForbidden, "model_denied")
	resp, body = env.call(t, http.MethodPost, env.alice, "/me/playground/stream", playgroundBody("fail-model", aliceKeyID2))
	// (The pipeline relays an upstream error with the upstream's status and JSON body,
	// as it does for a client calling /v1 directly.)
	var upstreamError struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if resp.StatusCode != http.StatusInternalServerError || json.Unmarshal(body, &upstreamError) != nil || upstreamError.Error.Message != "boom" {
		t.Fatalf("upstream failure: %d %q %s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	// The rate limit of the key applies to the playground like to any client.
	env.server.keyLimiter.reset()
	limits := env.server.limitsConf()
	limits.KeyRPM = 1
	env.server.limitsRuntime.Store(&limits)
	if resp, body := env.call(t, http.MethodPost, env.alice, "/me/playground/stream", playgroundBody("test-model", aliceKeyID2)); resp.StatusCode != 200 {
		t.Fatalf("first call under the limit: %d %s", resp.StatusCode, body)
	}
	resp, body = env.call(t, http.MethodPost, env.alice, "/me/playground/stream", playgroundBody("test-model", aliceKeyID2))
	wantConsoleError(t, resp, body, http.StatusTooManyRequests, "rate_limit_exceeded")
	limits.KeyRPM = 0
	env.server.limitsRuntime.Store(&limits)
	// And so does a quota.
	if err := env.db.UpsertQuota(ctx, store.QuotaRecord{ID: "q_two", Scope: "api_key", ScopeValue: aliceKeyID2, Period: "daily", TokenLimit: 1, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	env.waitLogged(t, aliceUser, 7)
	resp, body = env.call(t, http.MethodPost, env.alice, "/me/playground/stream", playgroundBody("test-model", aliceKeyID2))
	wantConsoleError(t, resp, body, http.StatusTooManyRequests, "token_limit_exceeded")

	// Request shape.
	tooMany := make([]map[string]string, 101)
	for i := range tooMany {
		tooMany[i] = map[string]string{"role": "user", "content": "x"}
	}
	for name, tc := range map[string]struct {
		body   any
		status int
		code   string
	}{
		"101 messages": {map[string]any{"model": "test-model", "messages": tooMany}, 400, "too_many_messages"},
		"over 1 MiB":   {map[string]any{"model": "test-model", "messages": []map[string]string{{"role": "user", "content": strings.Repeat("a", 1<<20)}}}, 413, "payload_too_large"},
		"no model":     {map[string]any{"messages": tooMany[:1]}, 400, "missing_model"},
		"no messages":  {map[string]any{"model": "test-model"}, 400, "missing_messages"},
		"bad role":     {map[string]any{"model": "test-model", "messages": []map[string]string{{"role": "tool", "content": "x"}}}, 400, "invalid_role"},
		"temperature":  {map[string]any{"model": "test-model", "messages": tooMany[:1], "temperature": 2.5}, 400, "invalid_temperature"},
		"top_p":        {map[string]any{"model": "test-model", "messages": tooMany[:1], "top_p": -0.1}, 400, "invalid_top_p"},
		"max_tokens":   {map[string]any{"model": "test-model", "messages": tooMany[:1], "max_tokens": 0}, 400, "invalid_max_tokens"},
		"not JSON":     {"{", 400, "invalid_body"},
	} {
		resp, body := env.call(t, http.MethodPost, env.alice, "/me/playground/stream", tc.body)
		if resp.StatusCode != tc.status {
			t.Fatalf("%s: status %d: %s", name, resp.StatusCode, body)
		}
		wantConsoleError(t, resp, body, tc.status, tc.code)
	}
	resp, body = env.call(t, http.MethodGet, env.alice, "/me/playground/stream", nil)
	wantConsoleError(t, resp, body, http.StatusMethodNotAllowed, "method_not_allowed")
	resp, body = env.call(t, http.MethodPost, "", "/me/playground/stream", playgroundBody("test-model", ""))
	wantConsoleError(t, resp, body, http.StatusUnauthorized, "invalid_api_key")
}

func TestUserConsolePlaygroundWithoutAUsableKey(t *testing.T) {
	env := newConsoleEnv(t, nil)
	ctx := context.Background()
	now := time.Now().UTC()
	// carol has a session and no key at all.
	carol := issueLLMScopedTestToken(t, env.db, env.server, "usr_carol", "developer", "", []string{consoleChatScope}, now)
	var models playgroundModelsJSONBody
	env.getJSON(t, carol, "/me/playground/models", &models)
	if models.CanChat || models.Reason != "no_key" || models.Models == nil || len(models.Models) != 0 || models.Keys == nil || len(models.Keys) != 0 {
		t.Fatalf("no key: %+v", models)
	}
	resp, body := env.call(t, http.MethodPost, carol, "/me/playground/stream", playgroundBody("test-model", ""))
	wantConsoleError(t, resp, body, http.StatusConflict, "playground_no_key")

	// dave's only key is revoked, erin's expired: neither is a usable key.
	for user, key := range map[string]store.APIKeyRecord{
		"usr_dave": {ID: "key_dave", Status: "revoked", RevokedAt: now.Add(-time.Hour)},
		"usr_erin": {ID: "key_erin", Status: "active", ExpiresAt: now.Add(-time.Minute)},
	} {
		key.Name, key.KeyHash, key.UserID, key.Scopes = key.ID, hashProxyKey("pcg"+"_"+key.ID), user, []string{consoleChatScope}
		if err := env.db.UpsertAPIKey(ctx, key); err != nil {
			t.Fatal(err)
		}
		token := issueLLMScopedTestToken(t, env.db, env.server, user, "developer", "", []string{consoleChatScope}, now)
		env.getJSON(t, token, "/me/playground/models", &models)
		if models.CanChat || models.Reason != "no_key" {
			t.Fatalf("%s: %+v", user, models)
		}
		for _, keyID := range []string{"", key.ID} {
			resp, body := env.call(t, http.MethodPost, token, "/me/playground/stream", playgroundBody("test-model", keyID))
			wantConsoleError(t, resp, body, http.StatusConflict, "playground_no_key")
		}
	}

	// frank's key is active but may not chat: the scope is missing, which is a 403.
	if err := env.db.UpsertAPIKey(ctx, store.APIKeyRecord{ID: "key_frank", Name: "embeddings only", KeyHash: hashProxyKey("pcg" + "_frank"), UserID: "usr_frank", Status: "active", Scopes: []string{"embeddings:create"}}); err != nil {
		t.Fatal(err)
	}
	frank := issueLLMScopedTestToken(t, env.db, env.server, "usr_frank", "developer", "", []string{consoleChatScope}, now)
	env.getJSON(t, frank, "/me/playground/models", &models)
	if models.CanChat || models.Reason != "scope_missing" {
		t.Fatalf("scope missing: %+v", models)
	}
	for _, keyID := range []string{"", "key_frank"} {
		resp, body := env.call(t, http.MethodPost, frank, "/me/playground/stream", playgroundBody("test-model", keyID))
		wantConsoleError(t, resp, body, http.StatusForbidden, "scope_missing")
	}

	// grace's key is restricted to an address the browser is not at.
	if err := env.db.UpsertAPIKey(ctx, store.APIKeyRecord{ID: "key_grace", Name: "office only", KeyHash: hashProxyKey("pcg" + "_grace"), UserID: "usr_grace", Status: "active", Scopes: []string{consoleChatScope}, AllowedIPs: []string{"203.0.113.7"}}); err != nil {
		t.Fatal(err)
	}
	grace := issueLLMScopedTestToken(t, env.db, env.server, "usr_grace", "developer", "", []string{consoleChatScope}, now)
	env.getJSON(t, grace, "/me/playground/models", &models)
	if models.CanChat || models.Reason != "no_key" {
		t.Fatalf("address not allowed: %+v", models)
	}
	resp, body = env.call(t, http.MethodPost, grace, "/me/playground/stream", playgroundBody("test-model", "key_grace"))
	wantConsoleError(t, resp, body, http.StatusForbidden, "ip_denied")
	resp, body = env.call(t, http.MethodPost, grace, "/me/playground/stream", playgroundBody("test-model", ""))
	wantConsoleError(t, resp, body, http.StatusConflict, "playground_no_key")

	// None of these attempts reached the upstream or was logged as a request of theirs.
	for _, user := range []string{"usr_carol", "usr_dave", "usr_erin", "usr_frank", "usr_grace"} {
		if total, err := env.db.ConsoleUsageTotals(ctx, store.ConsoleScope{UserID: user}, now.Add(-time.Hour), now.Add(time.Hour), ""); err != nil || total.Requests != 0 {
			t.Fatalf("%s has %d logged requests (err %v)", user, total.Requests, err)
		}
	}
}

// A proxy key identifies its owner for the read-only /me screens, but it must not drive
// the playground: the playground picks one of the owner's keys server side, so a narrow
// key (models:read only, one model) could otherwise chat through the owner's broader key.
func TestUserConsolePlaygroundRequiresASession(t *testing.T) {
	env := newConsoleEnv(t, nil)
	ctx := context.Background()
	narrow, _, err := env.db.GetAPIKey(ctx, aliceKeyID1)
	if err != nil {
		t.Fatal(err)
	}
	narrow.Scopes, narrow.AllowedModels = []string{"models:read"}, []string{"other-model"}
	if err := env.db.UpsertAPIKey(ctx, narrow); err != nil {
		t.Fatal(err)
	}
	if resp, body := env.chat(t, env.aliceKey1, "test-model", false); resp.StatusCode < 400 {
		t.Fatalf("the narrow key calls test-model directly: %d %s", resp.StatusCode, body)
	}
	for _, secret := range []string{env.aliceKey1, env.aliceKey2} {
		for _, keyID := range []string{"", aliceKeyID1, aliceKeyID2} {
			resp, body := env.call(t, http.MethodPost, secret, "/me/playground/stream", playgroundBody("test-model", keyID))
			wantConsoleError(t, resp, body, http.StatusForbidden, "playground_session_required")
			if resp.Header.Get("X-Api-Key-Id") != "" {
				t.Fatalf("the refused playground call ran under %s", resp.Header.Get("X-Api-Key-Id"))
			}
		}
		resp, body := env.call(t, http.MethodGet, secret, "/me/playground/models", nil)
		wantConsoleError(t, resp, body, http.StatusForbidden, "playground_session_required")
	}
	// Nothing ran under her keys: the direct call was refused at authentication. The
	// refusal itself is on record under the key that was presented, with no tokens.
	time.Sleep(100 * time.Millisecond)
	if total, err := env.db.ConsoleUsageTotals(ctx, store.ConsoleScope{UserID: aliceUser}, time.Now().Add(-time.Hour), time.Now().Add(time.Hour), ""); err != nil || total.Requests != 1 || total.Errors != 1 || total.TotalTokens != 0 {
		t.Fatalf("alice's record: %+v (err %v), want the one refused call with no tokens", total, err)
	}
	// The read-only screens still accept an owned key, and her session still chats.
	if resp, body := env.call(t, http.MethodGet, env.aliceKey1, "/me/usage", nil); resp.StatusCode != 200 {
		t.Fatalf("/me/usage via key: %d %s", resp.StatusCode, body)
	}
	if resp, body := env.call(t, http.MethodPost, env.alice, "/me/playground/stream", playgroundBody("test-model", aliceKeyID2)); resp.StatusCode != 200 || resp.Header.Get("X-Api-Key-Id") != aliceKeyID2 {
		t.Fatalf("session playground: %d %s", resp.StatusCode, body)
	}
}
