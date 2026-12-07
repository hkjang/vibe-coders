package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

// Regression tests for the ITSM SR review findings: each scenario once let a key
// escape what its SR allowed, or the stored credential reach another host.

func srChatUpstream(t *testing.T) string {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"x","object":"chat.completion","model":"test-model","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	t.Cleanup(up.Close)
	return up.URL
}

func srSimpleConfig(url string, fields ...itsmSRField) itsmSRConfig {
	cfg := verifyingConfig(url)
	cfg.Verify.Auth.Enabled = false
	cfg.Fields = fields
	return cfg
}

func TestSRScopesCannotBeWidenedAfterIssue(t *testing.T) {
	e := newSRTestEnv(t, nil)
	_, itsm := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": true, "data": {"apis": ["chat"]}}`))
	e.saveConfig(t, srSimpleConfig(itsm.URL, itsmSRField{Key: "apis", Label: "활용 API 종류", Path: "data.apis", Type: "list", Apply: srApplyScopes, ValueMap: map[string]string{"chat": "chat:completion"}}), nil)
	status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "k", "sr_number": "SR-1"})
	if status != http.StatusCreated {
		t.Fatalf("issue %d %v", status, body)
	}
	id := createdKeyID(t, body)
	wide := []string{"chat:completion", "embeddings:create", "models:read", "mcp:use"}
	if status, body := srDo(t, http.MethodPatch, e.ts.URL+"/me/keys/"+id, e.devToken, map[string]any{"scopes": wide}); status != http.StatusForbidden || srErrorCode(body) != "sr_scope_exceeded" {
		t.Fatalf("owner widened SR scopes: %d %v", status, body)
	}
	if status, _ := srDo(t, http.MethodPatch, e.ts.URL+"/me/keys/"+id, e.devToken, map[string]any{"scopes": []string{"chat:completion"}}); status != http.StatusOK {
		t.Fatalf("owner edit within the SR: %d", status)
	}
	if k := e.keyByID(t, id); strings.Join(k.Scopes, ",") != "chat:completion" {
		t.Fatalf("scopes now %v", k.Scopes)
	}
}

func TestSRRateLimitFollowsRotation(t *testing.T) {
	upURL := srChatUpstream(t)
	e := newSRTestEnv(t, func(c *config.Config) { c.Upstream.BaseURL = upURL })
	_, itsm := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": true, "data": {"rpm": 3}}`))
	e.saveConfig(t, srSimpleConfig(itsm.URL, itsmSRField{Key: "rpm", Label: "호출 요청 한도", Path: "data.rpm", Type: "number", Apply: srApplyRPM}), nil)
	status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "rot", "sr_number": "SR-ROT"})
	if status != http.StatusCreated {
		t.Fatalf("issue %d %v", status, body)
	}
	status, rotated := srDo(t, http.MethodPost, e.ts.URL+"/me/keys/"+createdKeyID(t, body)+"/rotate", e.devToken, map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("rotate %d %v", status, rotated)
	}
	secret := rotated["secret"].(string)
	codes := []int{}
	for i := 0; i < 5; i++ {
		status, _ := srDo(t, http.MethodPost, e.ts.URL+"/v1/chat/completions", secret, chatBody("test-model", false))
		codes = append(codes, status)
	}
	if codes[2] != http.StatusOK || codes[3] != http.StatusTooManyRequests {
		t.Fatalf("rotated key must keep rpm=3: %v", codes)
	}
}

func TestSRCredentialStaysWithItsHost(t *testing.T) {
	e := newSRTestEnv(t, nil)
	_, good := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": true}`))
	other, otherSrv := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": true}`))
	cfg := verifyingConfig(good.URL)
	cfg.Fields = nil
	key := "itsm-top-secret"
	e.saveConfig(t, cfg, &key)
	// Moving the URL with authentication off drops the credential instead of keeping
	// it for the new host.
	moved := cfg
	moved.Verify.URL = otherSrv.URL + "/collect"
	moved.Verify.Auth.Enabled = false
	version := e.saveConfig(t, moved, nil)
	_, got := srDo(t, http.MethodGet, e.ts.URL+"/admin/itsm-sr/config", e.rootToken, nil)
	if got["config"].(map[string]any)["verify"].(map[string]any)["auth"].(map[string]any)["key_set"] != false {
		t.Fatal("credential must be dropped when the URL moves to another host")
	}
	// Turning authentication back on needs the credential again.
	moved.Verify.Auth.Enabled = true
	if status, body := srDo(t, http.MethodPut, e.ts.URL+"/admin/itsm-sr/config", e.rootToken, map[string]any{"config": moved, "expected_version": version}); status != http.StatusBadRequest {
		t.Fatalf("auth on without a credential: %d %v", status, body)
	}
	// A draft test against the other host never receives the stored credential.
	e2 := newSRTestEnv(t, nil)
	e2.saveConfig(t, cfg, &key)
	draft := moved
	status, _ := srDo(t, http.MethodPost, e2.ts.URL+"/admin/itsm-sr/test", e2.rootToken, map[string]any{"sr_number": "SR-1", "config": draft})
	if status != http.StatusBadRequest {
		t.Fatalf("draft on another host without its own key: %d", status)
	}
	if req, _ := other.last(); req != nil && strings.Contains(req.Header.Get("Authorization"), key) {
		t.Fatal("stored credential reached another host")
	}
}

func TestSRIssueCallsShareTheCheckBudget(t *testing.T) {
	e := newSRTestEnv(t, nil)
	f, itsm := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": false}`))
	cfg := srSimpleConfig(itsm.URL)
	e.saveConfig(t, cfg, nil)
	limited := 0
	for i := 0; i < itsmSRPrecheckPerMin+5; i++ {
		if status, _ := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "k", "sr_number": "SR-" + string(rune('A'+i))}); status == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited == 0 || f.count() > itsmSRPrecheckPerMin {
		t.Fatalf("issues reached the ITSM %d times with %d refusals", f.count(), limited)
	}
	// An ITSM that throttles (429) is never treated as "unreachable" for on_error=allow.
	e2 := newSRTestEnv(t, nil)
	f2, itsm2 := newFakeITSM(t, jsonAnswer(http.StatusTooManyRequests, `{"error":"slow down"}`))
	cfg2 := srSimpleConfig(itsm2.URL)
	cfg2.Verify.OnError = "allow"
	e2.saveConfig(t, cfg2, nil)
	if status, body := srDo(t, http.MethodPost, e2.ts.URL+"/me/keys", e2.devToken, map[string]any{"name": "k", "sr_number": "SR-NOPE"}); status != http.StatusServiceUnavailable || srErrorCode(body) != "sr_check_unavailable" {
		t.Fatalf("429 with on_error=allow: %d %v", status, body)
	}
	// A body that breaks off is not "unreachable" either: it may have been a rejection.
	f2.respond(func(w http.ResponseWriter, _ *http.Request, _ string) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"result": fal`)
	})
	if status, body := srDo(t, http.MethodPost, e2.ts.URL+"/me/keys", e2.devToken, map[string]any{"name": "k", "sr_number": "SR-CUT"}); status == http.StatusCreated {
		t.Fatalf("truncated answer issued a key: %v", body)
	}
}

func TestSROptionalReturnFieldsMayBeAbsent(t *testing.T) {
	e := newSRTestEnv(t, nil)
	_, itsm := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": true}`))
	for _, f := range []itsmSRField{
		{Key: "apis", Label: "apis", Path: "data.apis", Type: "list", Apply: srApplyScopes},
		{Key: "models", Label: "models", Path: "data.models", Type: "list", Apply: srApplyModels},
		{Key: "until", Label: "until", Path: "data.until", Type: "string", Apply: srApplyExpiresAt},
		{Key: "rpm", Label: "rpm", Path: "data.rpm", Type: "number", Apply: srApplyRPM},
	} {
		e.saveConfig(t, srSimpleConfig(itsm.URL, f), nil)
		if status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "k", "sr_number": "SR-" + f.Key}); status != http.StatusCreated {
			t.Fatalf("optional %s absent: %d %v", f.Apply, status, body)
		}
	}
}

func TestSRTeamAdminScopeAndAuditActor(t *testing.T) {
	e := newSRTestEnv(t, nil)
	_, itsm := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": false}`))
	e.saveConfig(t, srSimpleConfig(itsm.URL), nil)
	resp := postJSON(t, e.ts.URL+"/admin/teams", e.rootToken, map[string]string{"id": "team_beta", "name": "team_beta"})
	resp.Body.Close()
	_, created := srDo(t, http.MethodPost, e.ts.URL+"/admin/users", e.rootToken, map[string]string{"email": "outsider@example.com", "password": "pw-x", "name": "o", "role": "developer", "team_id": "team_beta"})
	outsider := created["user"].(map[string]any)["id"].(string)
	if status, body := srDo(t, http.MethodPost, e.ts.URL+"/admin/api-keys/sr-check", e.leadToken, map[string]any{"sr_number": "SR-1", "user_id": outsider}); status != http.StatusForbidden || srErrorCode(body) != "key_user_forbidden" {
		t.Fatalf("team admin pre-check outside its team: %d %v", status, body)
	}
	srDo(t, http.MethodPost, e.ts.URL+"/admin/api-keys", e.rootToken, map[string]any{"name": "x", "user_id": e.devID, "sr_number": "SR-2"})
	root, _, _ := e.db.AuthUserByEmail(context.Background(), "root@example.com")
	events, _ := e.db.ListAuditEvents(context.Background(), 50)
	seen := false
	for _, ev := range events {
		if ev.EventType == "itsm_sr_checked" && strings.Contains(ev.Detail, `"sr":"SR-2"`) {
			seen = true
			if ev.ActorUserID != root.ID || !strings.Contains(ev.Detail, `"for_user":"`+e.devID+`"`) {
				t.Fatalf("audit actor %q detail %s", ev.ActorUserID, ev.Detail)
			}
		}
	}
	if !seen {
		t.Fatal("SR check not audited")
	}
}

func TestSRServiceAccountRouteNeedsTheRole(t *testing.T) {
	e := newSRTestEnv(t, nil)
	cfg := defaultITSMSRConfig(true)
	cfg.Routes = []string{srRouteAdminConsole, srRouteSelfService, srRouteAPI}
	e.saveConfig(t, cfg, nil)
	for _, token := range []string{e.rootToken, e.leadToken} {
		if status, body := srDo(t, http.MethodPost, e.ts.URL+"/admin/api-keys", token, map[string]any{"name": "x", "user_id": e.devID, "role": "developer", "service_account_id": "no-such-sa"}); srErrorCode(body) != "sr_required" {
			t.Fatalf("free-text service_account_id moved a user key off the admin route: %d %v", status, body)
		}
	}
	if status, body := srDo(t, http.MethodPost, e.ts.URL+"/admin/api-keys", e.rootToken, map[string]any{"name": "svc", "role": "service_account", "service_account_id": "sa_batch"}); status != http.StatusCreated {
		t.Fatalf("service account key on an exempt route: %d %v", status, body)
	}
}

func TestSRNumberNormalization(t *testing.T) {
	e := newSRTestEnv(t, nil)
	f, itsm := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": false}`))
	cfg := srSimpleConfig(itsm.URL + "/api/sr/{sr}/status")
	cfg.UniqueActive = true
	e.saveConfig(t, cfg, nil)
	for _, n := range []string{"..", ".", "SR/../x", "a//b"} {
		// "." and ".." trim to nothing; the others keep a dot or empty path segment.
		if status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys/sr-check", e.devToken, map[string]any{"sr_number": n}); status != http.StatusBadRequest || (srErrorCode(body) != "sr_invalid_format" && srErrorCode(body) != "sr_required") {
			t.Fatalf("SR %q: %d %v", n, status, body)
		}
	}
	if f.count() != 0 {
		t.Fatal("malformed SR numbers must not reach the ITSM")
	}
	cfg.Verify.Enabled = false
	e.saveConfig(t, cfg, nil)
	status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "k", "sr_number": "ＳＲ-2026-0001."})
	if status != http.StatusCreated || body["sr"].(map[string]any)["number"] != "SR-2026-0001" {
		t.Fatalf("normalized issue: %d %v", status, body)
	}
	for _, n := range []string{"SR-2026-0001", "sr-2026-0001", " SR-2026-0001 "} {
		if status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "k", "sr_number": n}); status != http.StatusConflict || srErrorCode(body) != "sr_in_use" {
			t.Fatalf("variant %q of an SR in use: %d %v", n, status, body)
		}
	}
}

func TestSRUniqueActiveOnReactivationAndReRegistration(t *testing.T) {
	e := newSRTestEnv(t, nil)
	cfg := defaultITSMSRConfig(true)
	cfg.UniqueActive = true
	e.saveConfig(t, cfg, nil)
	_, a := srDo(t, http.MethodPost, e.ts.URL+"/admin/api-keys", e.rootToken, map[string]any{"name": "a", "sr_number": "SR-U"})
	idA, secretA := createdKeyID(t, a), a["secret"].(string)
	if status, _ := srDo(t, http.MethodPatch, e.ts.URL+"/admin/api-keys/"+idA, e.rootToken, map[string]any{"status": "disabled"}); status != http.StatusOK {
		t.Fatalf("disable: %d", status)
	}
	if status, _ := srDo(t, http.MethodPost, e.ts.URL+"/admin/api-keys", e.rootToken, map[string]any{"name": "b", "sr_number": "SR-U"}); status != http.StatusCreated {
		t.Fatalf("issue B while A is disabled: %d", status)
	}
	if status, body := srDo(t, http.MethodPatch, e.ts.URL+"/admin/api-keys/"+idA, e.rootToken, map[string]any{"status": "active"}); status != http.StatusConflict || srErrorCode(body) != "sr_in_use" {
		t.Fatalf("re-enable A on an SR in use: %d %v", status, body)
	}
	// Re-registering a key under the SR it already carries is not a second key.
	_, c := srDo(t, http.MethodPost, e.ts.URL+"/admin/api-keys", e.rootToken, map[string]any{"name": "c", "sr_number": "SR-C"})
	if status, body := srDo(t, http.MethodPost, e.ts.URL+"/admin/api-keys", e.rootToken, map[string]any{"name": "c2", "key": c["secret"], "sr_number": "SR-C"}); status != http.StatusCreated {
		t.Fatalf("re-register under its own SR: %d %v", status, body)
	}
	_ = secretA
}

func TestSRReRegistrationKeepsStricterLimits(t *testing.T) {
	e := newSRTestEnv(t, nil)
	f, itsm := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": true, "data": {"rpm": 5, "daily_krw": 100}}`))
	e.saveConfig(t, srSimpleConfig(itsm.URL,
		itsmSRField{Key: "rpm", Label: "rpm", Path: "data.rpm", Type: "number", Apply: srApplyRPM},
		itsmSRField{Key: "dk", Label: "daily krw", Path: "data.daily_krw", Type: "number", Apply: srApplyDailyKRW},
		itsmSRField{Key: "dt", Label: "daily tokens", Path: "data.daily_tokens", Type: "number", Apply: srApplyDailyTokens},
	), nil)
	_, a := srDo(t, http.MethodPost, e.ts.URL+"/admin/api-keys", e.rootToken, map[string]any{"name": "a", "user_id": e.devID, "sr_number": "SR-A"})
	id, secret := createdKeyID(t, a), a["secret"].(string)
	f.respond(jsonAnswer(http.StatusOK, `{"result": true, "data": {"rpm": 1000, "daily_tokens": 1000000}}`))
	if status, body := srDo(t, http.MethodPost, e.ts.URL+"/admin/api-keys", e.rootToken, map[string]any{"name": "a", "key": secret, "user_id": e.devID, "sr_number": "SR-B"}); status != http.StatusCreated {
		t.Fatalf("re-register: %d %v", status, body)
	}
	st, err := e.db.LimitTargetState(context.Background(), "api_key", id)
	if err != nil {
		t.Fatal(err)
	}
	if st.RateOverride == nil || *st.RateOverride.RPM != 5 || len(st.Quotas) != 1 || st.Quotas[0].KRWLimit != 100 || st.Quotas[0].TokenLimit != 1000000 {
		t.Fatalf("limits after re-registration: %+v %+v", st.RateOverride, st.Quotas)
	}
	_ = store.APIKeySRVerified
}
