package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

// srTestEnv is a gateway with authentication, self-service keys and two users.
type srTestEnv struct {
	db        *store.SQLStore
	ts        *httptest.Server
	rootToken string
	devToken  string
	devID     string
	leadToken string
}

func newSRTestEnv(t *testing.T, mutate func(*config.Config)) srTestEnv {
	t.Helper()
	db, ts := issuerTestServer(t, func(cfg *config.Config) {
		cfg.Auth.Enabled = true
		cfg.Auth.JWTSecret = "test-jwt-secret"
		cfg.Auth.AccessTokenTTL = 15 * time.Minute
		cfg.Auth.RefreshTokenTTL = time.Hour
		cfg.Auth.BootstrapEmail = "root@example.com"
		cfg.Auth.BootstrapPassword = "correct-password"
		cfg.ITSM.SRRequired = true
		if mutate != nil {
			mutate(cfg)
		}
	})
	env := srTestEnv{db: db, ts: ts}
	env.rootToken = issuerLogin(t, ts.URL, "root@example.com", "correct-password")
	resp := postJSON(t, ts.URL+"/admin/teams", env.rootToken, map[string]string{"id": "team_alpha", "name": "team_alpha"})
	resp.Body.Close()
	createUser := func(email, role string) string {
		resp := postJSON(t, ts.URL+"/admin/users", env.rootToken, map[string]string{"email": email, "password": "pw-" + role, "name": role, "role": role, "team_id": "team_alpha"})
		defer resp.Body.Close()
		var out struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusCreated {
			t.Fatalf("create user %s failed: %d", email, resp.StatusCode)
		}
		return out.User.ID
	}
	env.devID = createUser("dev@example.com", "developer")
	createUser("lead@example.com", "team_admin")
	env.devToken = issuerLogin(t, ts.URL, "dev@example.com", "pw-developer")
	env.leadToken = issuerLogin(t, ts.URL, "lead@example.com", "pw-team_admin")
	return env
}

func srDo(t *testing.T, method, url, token string, body any) (int, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, _ := json.Marshal(body)
		reader = strings.NewReader(string(encoded))
	}
	req, _ := http.NewRequest(method, url, reader)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func srErrorCode(body map[string]any) string {
	if e, ok := body["error"].(map[string]any); ok {
		code, _ := e["code"].(string)
		return code
	}
	return ""
}

// srSaveConfig writes a policy through the API and returns the new version.
func (e srTestEnv) saveConfig(t *testing.T, cfg itsmSRConfig, authKey *string) int {
	t.Helper()
	status, current := srDo(t, http.MethodGet, e.ts.URL+"/admin/itsm-sr/config", e.rootToken, nil)
	if status != http.StatusOK {
		t.Fatalf("get config: %d %v", status, current)
	}
	version := int(current["version"].(float64))
	body := map[string]any{"config": cfg, "expected_version": version}
	if authKey != nil {
		body["auth_key"] = *authKey
	}
	status, saved := srDo(t, http.MethodPut, e.ts.URL+"/admin/itsm-sr/config", e.rootToken, body)
	if status != http.StatusOK {
		t.Fatalf("save config: %d %v", status, saved)
	}
	return int(saved["version"].(float64))
}

func (e srTestEnv) keyByID(t *testing.T, id string) store.APIKeyPublic {
	t.Helper()
	keys := issuerKeyList(t, e.ts.URL+"/admin/api-keys?id="+id, e.rootToken)
	key, ok := keys[id]
	if !ok {
		t.Fatalf("key %s not listed", id)
	}
	return key
}

func createdKeyID(t *testing.T, body map[string]any) string {
	t.Helper()
	key, _ := body["api_key"].(map[string]any)
	id, _ := key["id"].(string)
	if id == "" {
		t.Fatalf("no key in %v", body)
	}
	return id
}

// The default policy makes an SR mandatory on every issue route, records it on the
// key, and tells both issue forms so.
func TestSRRequiredByDefaultOnEveryIssueRoute(t *testing.T) {
	e := newSRTestEnv(t, nil)
	for _, tc := range []struct {
		name, url, token string
		body             map[string]any
	}{
		{"admin console", "/admin/api-keys", e.rootToken, map[string]any{"name": "a", "user_id": e.devID}},
		{"service account", "/admin/api-keys", e.rootToken, map[string]any{"name": "s", "role": "service_account", "service_account_id": "sa_x"}},
		{"team admin", "/admin/api-keys", e.leadToken, map[string]any{"name": "t"}},
		{"self service", "/me/keys", e.devToken, map[string]any{"name": "m"}},
	} {
		status, body := srDo(t, http.MethodPost, e.ts.URL+tc.url, tc.token, tc.body)
		if status != http.StatusBadRequest || srErrorCode(body) != "sr_required" {
			t.Fatalf("%s without SR: %d %v", tc.name, status, body)
		}
		tc.body["sr_number"] = "  SR-2026-0001 "
		status, body = srDo(t, http.MethodPost, e.ts.URL+tc.url, tc.token, tc.body)
		if status != http.StatusCreated {
			t.Fatalf("%s with SR: %d %v", tc.name, status, body)
		}
		sr, _ := body["sr"].(map[string]any)
		if sr["number"] != "SR-2026-0001" || sr["status"] != store.APIKeySRNotVerified {
			t.Fatalf("%s sr member = %v", tc.name, sr)
		}
		key := e.keyByID(t, createdKeyID(t, body))
		if key.SRNumber != "SR-2026-0001" || key.SRStatus != store.APIKeySRNotVerified || key.SRCheckedAt == "" {
			t.Fatalf("%s key SR = %q %q %q", tc.name, key.SRNumber, key.SRStatus, key.SRCheckedAt)
		}
	}
	for _, bad := range []string{"SR 1", "SR&x=1", strings.Repeat("9", 65)} {
		status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "bad", "sr_number": bad})
		if status != http.StatusBadRequest || srErrorCode(body) != "sr_invalid_format" {
			t.Fatalf("SR %q: %d %v", bad, status, body)
		}
	}
	_, me := srDo(t, http.MethodGet, e.ts.URL+"/me/keys", e.devToken, nil)
	policy, _ := me["sr_policy"].(map[string]any)
	if policy["required"] != true || policy["label"] != "ITSM SR 번호" || policy["verify_enabled"] != false {
		t.Fatalf("me policy = %v", policy)
	}
	_, admin := srDo(t, http.MethodGet, e.ts.URL+"/admin/api-keys", e.leadToken, nil)
	if p, _ := admin["sr_policy"].(map[string]any); p["required"] != true || len(p["required_routes"].([]any)) != 4 {
		t.Fatalf("admin policy = %v", admin["sr_policy"])
	}
}

// Turning the requirement off, or off for one route, lets keys be issued without an SR.
func TestSRRequirementFollowsPolicyRoutes(t *testing.T) {
	e := newSRTestEnv(t, nil)
	cfg := defaultITSMSRConfig(true)
	cfg.Routes = []string{srRouteSelfService}
	e.saveConfig(t, cfg, nil)
	if status, body := srDo(t, http.MethodPost, e.ts.URL+"/admin/api-keys", e.rootToken, map[string]any{"name": "a"}); status != http.StatusCreated {
		t.Fatalf("admin route no longer requires SR: %d %v", status, body)
	}
	if status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "m"}); srErrorCode(body) != "sr_required" {
		t.Fatalf("self-service still requires SR: %d %v", status, body)
	}
	cfg.Required = false
	e.saveConfig(t, cfg, nil)
	status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "m"})
	if status != http.StatusCreated || body["sr"] != nil {
		t.Fatalf("not required: %d %v", status, body)
	}
	if key := e.keyByID(t, createdKeyID(t, body)); key.SRNumber != "" || key.SRStatus != "" {
		t.Fatalf("key without SR carries %q %q", key.SRNumber, key.SRStatus)
	}
}

type fakeITSM struct {
	mu       sync.Mutex
	requests []*http.Request
	bodies   []string
	handler  func(w http.ResponseWriter, r *http.Request, body string)
}

func newFakeITSM(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, body string)) (*fakeITSM, *httptest.Server) {
	f := &fakeITSM{handler: handler}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.requests = append(f.requests, r.Clone(context.Background()))
		f.bodies = append(f.bodies, string(raw))
		h := f.handler
		f.mu.Unlock()
		h(w, r, string(raw))
	}))
	t.Cleanup(ts.Close)
	return f, ts
}

func (f *fakeITSM) last() (*http.Request, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return nil, ""
	}
	return f.requests[len(f.requests)-1], f.bodies[len(f.bodies)-1]
}

func (f *fakeITSM) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeITSM) respond(handler func(w http.ResponseWriter, r *http.Request, body string)) {
	f.mu.Lock()
	f.handler = handler
	f.mu.Unlock()
}

func jsonAnswer(status int, body string) func(http.ResponseWriter, *http.Request, string) {
	return func(w http.ResponseWriter, _ *http.Request, _ string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func verifyingConfig(url string) itsmSRConfig {
	cfg := defaultITSMSRConfig(true)
	cfg.Verify.Enabled = true
	cfg.Verify.URL = url
	cfg.Verify.Auth.Enabled = true
	cfg.Fields = []itsmSRField{
		{Key: "purpose", Label: "활용 목적", Path: "data.purpose", Type: "string", Required: true, Apply: srApplyNone},
		{Key: "rpm", Label: "호출 요청 한도", Path: "data.rpm", Type: "number", Apply: srApplyRPM},
		{Key: "tokens", Label: "토큰 한도", Path: "data.monthly_tokens", Type: "number", Apply: srApplyMonthlyTokens},
		{Key: "apis", Label: "활용 API 종류", Path: "data.apis", Type: "list", Apply: srApplyScopes, ValueMap: map[string]string{"chat": "chat:completion", "embedding": "embeddings:create"}},
		{Key: "models", Label: "모델", Path: "data.models", Type: "list", Apply: srApplyModels},
		{Key: "until", Label: "사용 기간", Path: "data.until", Type: "string", Apply: srApplyExpiresAt},
	}
	return cfg
}

// An approved SR issues the key; the ITSM sees the SR under sr_id with the
// credential, and the configured return values are recorded and narrow the key.
func TestSRVerifiedAppliesReturnValues(t *testing.T) {
	e := newSRTestEnv(t, func(cfg *config.Config) { cfg.Limits.KeyRPM = 100 })
	until := time.Now().In(kstLocation).AddDate(0, 3, 0).Format("2006-01-02")
	f, itsm := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": true, "message": "승인됨", "data": {"purpose": "고객 상담 요약",
		"rpm": "1,000", "monthly_tokens": 5000000, "apis": ["chat", "images"], "models": "gpt-4.1-mini, gpt-4.1", "until": "`+until+`"}}`))
	cfg := verifyingConfig(itsm.URL + "/api/sr/check")
	cfg.Fields[3].ValueMap["images"] = "models:read"
	key := "itsm-secret-123"
	e.saveConfig(t, cfg, &key)

	status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "상담봇", "sr_number": "SR-77"})
	if status != http.StatusCreated {
		t.Fatalf("issue: %d %v", status, body)
	}
	req, _ := f.last()
	if req.Method != http.MethodGet || req.URL.Query().Get("sr_id") != "SR-77" || req.Header.Get("Authorization") != "Bearer itsm-secret-123" {
		t.Fatalf("ITSM request = %s %s auth=%q", req.Method, req.URL, req.Header.Get("Authorization"))
	}
	if req.URL.Query().Get("requester_email") != "" {
		t.Fatal("requester fields must be sent only when the policy says so")
	}
	id := createdKeyID(t, body)
	k := e.keyByID(t, id)
	if k.SRStatus != store.APIKeySRVerified || len(k.SRFields) != 6 || k.SRFields[0].Value != "고객 상담 요약" {
		t.Fatalf("recorded SR = %q %+v", k.SRStatus, k.SRFields)
	}
	// RPM 1000 is looser than the inherited default 100, so the key keeps inheriting:
	// values only narrow, and nothing pins today's default onto the key.
	if k.SRApplied == nil || k.SRApplied.RPM != nil || *k.SRApplied.MonthlyTokens != 5000000 {
		t.Fatalf("applied = %+v", k.SRApplied)
	}
	// Developer scopes ∩ {chat:completion, models:read}.
	if strings.Join(k.Scopes, ",") != "chat:completion,models:read" || strings.Join(k.AllowedModels, ",") != "gpt-4.1-mini,gpt-4.1" {
		t.Fatalf("scopes %v models %v", k.Scopes, k.AllowedModels)
	}
	if exp := parseAPITime(k.ExpiresAt); exp.IsZero() || exp.In(kstLocation).Format("2006-01-02") != until {
		t.Fatalf("expiry %q, want end of %s KST", k.ExpiresAt, until)
	}
	state, err := e.db.LimitTargetState(context.Background(), "api_key", id)
	if err != nil {
		t.Fatal(err)
	}
	if state.RateOverride != nil || len(state.Quotas) != 1 || state.Quotas[0].TokenLimit != 5000000 || state.Quotas[0].Period != "monthly" {
		t.Fatalf("limits on key = %+v %+v", state.RateOverride, state.Quotas)
	}
	// The owner sees the same SR record.
	mine := issuerKeyList(t, e.ts.URL+"/me/keys", e.devToken)
	if mine[id].SRNumber != "SR-77" || len(mine[id].SRFields) != 6 || mine[id].SRApplied == nil {
		t.Fatalf("owner view = %+v", mine[id])
	}
	// Rotation keeps the SR without asking the ITSM again.
	before := f.count()
	status, rotated := srDo(t, http.MethodPost, e.ts.URL+"/me/keys/"+id+"/rotate", e.devToken, map[string]any{})
	if status != http.StatusOK || f.count() != before {
		t.Fatalf("rotate: %d calls %d→%d", status, before, f.count())
	}
	if nk := e.keyByID(t, createdKeyID(t, rotated)); nk.SRNumber != "SR-77" || nk.SRStatus != store.APIKeySRVerified || len(nk.SRFields) != 6 {
		t.Fatalf("rotated key SR = %+v", nk)
	}
}

func TestSRCheckOutcomesBlockOrAllowIssue(t *testing.T) {
	e := newSRTestEnv(t, nil)
	f, itsm := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": false, "message": "승인 대기 중인 SR입니다"}`))
	cfg := verifyingConfig(itsm.URL)
	cfg.Verify.Auth.Enabled = false
	cfg.Fields = []itsmSRField{{Key: "purpose", Label: "활용 목적", Path: "purpose", Type: "string", Required: true, Apply: srApplyNone}}
	cfg.Verify.TimeoutMS = 500
	e.saveConfig(t, cfg, nil)
	issue := func() (int, map[string]any) {
		return srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "k", "sr_number": "SR-1"})
	}
	countKeys := func() int { return len(issuerKeyList(t, e.ts.URL+"/me/keys", e.devToken)) }
	for _, tc := range []struct {
		name   string
		answer func(http.ResponseWriter, *http.Request, string)
		status int
		code   string
	}{
		{"rejected", jsonAnswer(http.StatusOK, `{"result": false, "message": "승인 대기 중인 SR입니다"}`), http.StatusForbidden, "sr_rejected"},
		{"rejected with 404", jsonAnswer(http.StatusNotFound, `{"result": false}`), http.StatusForbidden, "sr_rejected"},
		{"string true", jsonAnswer(http.StatusOK, `{"result": "true", "purpose": "x"}`), http.StatusBadGateway, "sr_check_invalid_response"},
		{"no result", jsonAnswer(http.StatusOK, `{"ok": true}`), http.StatusBadGateway, "sr_check_invalid_response"},
		{"not json", func(w http.ResponseWriter, _ *http.Request, _ string) { _, _ = io.WriteString(w, "<html>") }, http.StatusBadGateway, "sr_check_invalid_response"},
		{"redirect", func(w http.ResponseWriter, r *http.Request, _ string) {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		}, http.StatusBadGateway, "sr_check_invalid_response"},
		{"server error", jsonAnswer(http.StatusInternalServerError, `{"error": "down"}`), http.StatusServiceUnavailable, "sr_check_unavailable"},
		{"timeout", func(w http.ResponseWriter, _ *http.Request, _ string) { time.Sleep(900 * time.Millisecond) }, http.StatusServiceUnavailable, "sr_check_unavailable"},
		{"true but required field missing", jsonAnswer(http.StatusOK, `{"result": true}`), http.StatusUnprocessableEntity, "sr_field_missing"},
	} {
		f.respond(tc.answer)
		before := countKeys()
		status, body := issue()
		if status != tc.status || srErrorCode(body) != tc.code {
			t.Fatalf("%s: %d %v", tc.name, status, body)
		}
		if countKeys() != before {
			t.Fatalf("%s issued a key", tc.name)
		}
		if tc.code == "sr_rejected" && tc.status == http.StatusForbidden && tc.name == "rejected" {
			if msg := body["error"].(map[string]any)["message"].(string); !strings.Contains(msg, "승인 대기 중인 SR입니다") {
				t.Fatalf("rejection message = %q", msg)
			}
		}
	}
	// An unknown permission name is refused rather than ignored.
	cfg.Fields = []itsmSRField{{Key: "apis", Label: "활용 API 종류", Path: "apis", Type: "list", Apply: srApplyScopes}}
	e.saveConfig(t, cfg, nil)
	f.respond(jsonAnswer(http.StatusOK, `{"result": true, "apis": ["chat"]}`))
	if status, body := issue(); status != http.StatusUnprocessableEntity || srErrorCode(body) != "sr_field_invalid" {
		t.Fatalf("unknown scope: %d %v", status, body)
	}
	// on_error=allow issues without a check when the ITSM is unreachable, and says so.
	cfg.Fields = nil
	cfg.Verify.OnError = "allow"
	e.saveConfig(t, cfg, nil)
	f.respond(jsonAnswer(http.StatusBadGateway, `bad gateway`))
	status, body := issue()
	if status != http.StatusCreated {
		t.Fatalf("allow on error: %d %v", status, body)
	}
	if k := e.keyByID(t, createdKeyID(t, body)); k.SRStatus != store.APIKeySRCheckUnavailable {
		t.Fatalf("status = %q", k.SRStatus)
	}
	// A rejection is never overridden by on_error=allow.
	f.respond(jsonAnswer(http.StatusOK, `{"result": false}`))
	if status, body := issue(); srErrorCode(body) != "sr_rejected" {
		t.Fatalf("allow must not override a rejection: %d %v", status, body)
	}
}

func TestSRCheckRequestShapes(t *testing.T) {
	e := newSRTestEnv(t, nil)
	f, itsm := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"data": {"approved": true}}`))
	cfg := verifyingConfig(itsm.URL + "/sr/{sr}/status")
	cfg.Fields = nil
	cfg.Verify.ResultPath = "data.approved"
	cfg.Verify.Auth = itsmSRAuth{Enabled: true, Header: "X-API-Key", Scheme: ""}
	key := "raw-key"
	e.saveConfig(t, cfg, &key)
	if status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "k", "sr_number": "REQ/0012"}); status != http.StatusCreated {
		t.Fatalf("path placeholder: %d %v", status, body)
	}
	req, _ := f.last()
	if req.URL.EscapedPath() != "/sr/REQ%2F0012/status" || req.URL.RawQuery != "" || req.Header.Get("X-API-Key") != "raw-key" {
		t.Fatalf("request = %s ?%s key=%q", req.URL.EscapedPath(), req.URL.RawQuery, req.Header.Get("X-API-Key"))
	}
	cfg.Verify.URL = itsm.URL + "/check"
	cfg.Verify.Method = http.MethodPost
	cfg.Verify.SendRequester = true
	e.saveConfig(t, cfg, nil)
	if status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "두번째", "sr_number": "SR-9"}); status != http.StatusCreated {
		t.Fatalf("post: %d %v", status, body)
	}
	req, raw := f.last()
	var sent map[string]string
	if err := json.Unmarshal([]byte(raw), &sent); err != nil || req.Method != http.MethodPost || req.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("post body %q", raw)
	}
	if sent["sr_id"] != "SR-9" || sent["requester_email"] != "dev@example.com" || sent["requester_id"] != e.devID || sent["key_name"] != "두번째" || sent["route"] != srRouteSelfService {
		t.Fatalf("post fields = %v", sent)
	}
}

func TestSRConfigAdministration(t *testing.T) {
	e := newSRTestEnv(t, nil)
	_, itsm := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": true}`))
	status, got := srDo(t, http.MethodGet, e.ts.URL+"/admin/itsm-sr/config", e.leadToken, nil)
	if status != http.StatusOK || got["source"] != "default" || got["version"].(float64) != 0 {
		t.Fatalf("default config: %d %v", status, got)
	}
	put := func(token string, cfg any, version int, authKey any) (int, map[string]any) {
		body := map[string]any{"config": cfg, "expected_version": version}
		if authKey != nil {
			body["auth_key"] = authKey
		}
		return srDo(t, http.MethodPut, e.ts.URL+"/admin/itsm-sr/config", token, body)
	}
	cfg := verifyingConfig(itsm.URL)
	if status, body := put(e.leadToken, cfg, 0, "k"); status != http.StatusUnauthorized && status != http.StatusForbidden {
		t.Fatalf("team admin write: %d %v", status, body)
	}
	for name, mutate := range map[string]func(*itsmSRConfig){
		"no url":           func(c *itsmSRConfig) { c.Verify.URL = "" },
		"ftp url":          func(c *itsmSRConfig) { c.Verify.URL = "ftp://itsm/x" },
		"credentials":      func(c *itsmSRConfig) { c.Verify.URL = "https://u:p@itsm/x" },
		"bad pattern":      func(c *itsmSRConfig) { c.Pattern = "([" },
		"type mismatch":    func(c *itsmSRConfig) { c.Fields[1].Type = "string" },
		"duplicate target": func(c *itsmSRConfig) { c.Fields[2].Apply = srApplyRPM },
		"duplicate key":    func(c *itsmSRConfig) { c.Fields[2].Key = "rpm" },
		"bad header":       func(c *itsmSRConfig) { c.Verify.Auth.Header = "Host" },
		"unknown route":    func(c *itsmSRConfig) { c.Routes = []string{"elsewhere"} },
	} {
		c := verifyingConfig(itsm.URL)
		mutate(&c)
		if status, body := put(e.rootToken, c, 0, "k"); status != http.StatusBadRequest || srErrorCode(body) != "invalid_itsm_sr_config" {
			t.Fatalf("%s: %d %v", name, status, body)
		}
	}
	if status, body := put(e.rootToken, cfg, 0, nil); status != http.StatusBadRequest {
		t.Fatalf("auth without a key must be refused: %d %v", status, body)
	}
	status, saved := put(e.rootToken, cfg, 0, "top-secret-key")
	if status != http.StatusOK || saved["version"].(float64) != 1 {
		t.Fatalf("save: %d %v", status, saved)
	}
	if status, body := put(e.rootToken, cfg, 0, nil); status != http.StatusConflict || srErrorCode(body) != "itsm_sr_config_conflict" {
		t.Fatalf("stale version: %d %v", status, body)
	}
	_, read := srDo(t, http.MethodGet, e.ts.URL+"/admin/itsm-sr/config", e.rootToken, nil)
	encoded, _ := json.Marshal(read)
	if strings.Contains(string(encoded), "top-secret-key") || !strings.Contains(string(encoded), `"key_set":true`) || read["source"] != "db" {
		t.Fatalf("read back = %s", encoded)
	}
	rec, _, _ := e.db.GetITSMSRConfig(context.Background())
	if rec.AuthKeyEnc == "" || strings.Contains(rec.AuthKeyEnc, "top-secret-key") {
		t.Fatal("credential must be stored sealed")
	}
	logs, err := e.db.ListAdminAudit(context.Background(), 20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range logs {
		if l.Action == "itsm_sr.config.update" {
			found = true
			if strings.Contains(l.AfterValue+l.BeforeValue, "top-secret-key") || strings.Contains(l.AfterValue, rec.AuthKeyEnc) {
				t.Fatal("audit must not carry the credential")
			}
		}
	}
	if !found {
		t.Fatal("config change not audited")
	}
	// Moving the URL to another host keeps no credential silently.
	moved := verifyingConfig("https://other-itsm.example/check")
	if status, body := put(e.rootToken, moved, 1, nil); status != http.StatusBadRequest || !strings.Contains(body["error"].(map[string]any)["message"].(string), "인증 키를 다시") {
		t.Fatalf("host move without key: %d %v", status, body)
	}
	if status, body := put(e.rootToken, moved, 1, "new-key"); status != http.StatusOK {
		t.Fatalf("host move with key: %d %v", status, body)
	}
}

// The admin test endpoint reports what the ITSM answered and never hands the stored
// credential to a draft URL on another host.
func TestSRTestEndpoint(t *testing.T) {
	e := newSRTestEnv(t, nil)
	f, itsm := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": true, "data": {"purpose": "요약", "rpm": 30, "monthly_tokens": "abc", "apis": ["chat"], "models": ["m1"], "until": "2099-12-31"}}`))
	key := "stored-key"
	e.saveConfig(t, verifyingConfig(itsm.URL), &key)
	status, out := srDo(t, http.MethodPost, e.ts.URL+"/admin/itsm-sr/test", e.rootToken, map[string]any{"sr_number": "SR-5"})
	if status != http.StatusOK || out["outcome"] != srOutcomeFieldError || out["http_status"].(float64) != 200 || !strings.Contains(out["response_preview"].(string), "요약") {
		t.Fatalf("test: %d %v", status, out)
	}
	if req, _ := f.last(); req.Header.Get("Authorization") != "Bearer stored-key" {
		t.Fatal("test must use the stored credential for the saved host")
	}
	other, otherSrv := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": true}`))
	draft := verifyingConfig(otherSrv.URL)
	draft.Fields = nil
	draft.Verify.Auth.Enabled = false
	status, out = srDo(t, http.MethodPost, e.ts.URL+"/admin/itsm-sr/test", e.rootToken, map[string]any{"sr_number": "SR-5", "config": draft})
	if status != http.StatusOK || out["outcome"] != srOutcomeVerified {
		t.Fatalf("draft test: %d %v", status, out)
	}
	draft.Verify.Auth.Enabled = true
	if status, body := srDo(t, http.MethodPost, e.ts.URL+"/admin/itsm-sr/test", e.rootToken, map[string]any{"sr_number": "SR-5", "config": draft}); status != http.StatusBadRequest {
		t.Fatalf("draft on another host must bring its own key: %d %v", status, body)
	}
	if req, _ := other.last(); req.Header.Get("Authorization") != "" {
		t.Fatal("stored credential leaked to another host")
	}
	if status, _ := srDo(t, http.MethodPost, e.ts.URL+"/admin/itsm-sr/test", e.leadToken, map[string]any{"sr_number": "SR-5"}); status != http.StatusUnauthorized && status != http.StatusForbidden {
		t.Fatalf("team admin test: %d", status)
	}
}

func TestSRPrecheckAndSingleUse(t *testing.T) {
	e := newSRTestEnv(t, nil)
	f, itsm := newFakeITSM(t, jsonAnswer(http.StatusOK, `{"result": true, "data": {"purpose": "배치", "rpm": 20}}`))
	cfg := verifyingConfig(itsm.URL)
	cfg.Verify.Auth.Enabled = false
	cfg.Fields = cfg.Fields[:2]
	cfg.UniqueActive = true
	e.saveConfig(t, cfg, nil)
	status, out := srDo(t, http.MethodPost, e.ts.URL+"/me/keys/sr-check", e.devToken, map[string]any{"sr_number": "SR-3", "name": "x"})
	applied, _ := out["applied"].(map[string]any)
	if status != http.StatusOK || out["outcome"] != srOutcomeVerified || out["issuable"] != true || applied["rpm"].(float64) != 20 {
		t.Fatalf("precheck: %d %v", status, out)
	}
	if n := len(issuerKeyList(t, e.ts.URL+"/me/keys", e.devToken)); n != 0 {
		t.Fatalf("precheck issued %d keys", n)
	}
	f.respond(jsonAnswer(http.StatusOK, `{"result": false, "message": "반려"}`))
	status, out = srDo(t, http.MethodPost, e.ts.URL+"/admin/api-keys/sr-check", e.leadToken, map[string]any{"sr_number": "SR-3", "user_id": e.devID})
	if status != http.StatusOK || out["outcome"] != srOutcomeRejected || out["issuable"] != false || out["message"] != "반려" {
		t.Fatalf("admin precheck rejected: %d %v", status, out)
	}
	f.respond(jsonAnswer(http.StatusOK, `{"result": true, "data": {"purpose": "배치"}}`))
	status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "first", "sr_number": "SR-3"})
	if status != http.StatusCreated {
		t.Fatalf("first: %d %v", status, body)
	}
	first := createdKeyID(t, body)
	calls := f.count()
	if status, body := srDo(t, http.MethodPost, e.ts.URL+"/admin/api-keys", e.rootToken, map[string]any{"name": "second", "sr_number": "SR-3"}); status != http.StatusConflict || srErrorCode(body) != "sr_in_use" {
		t.Fatalf("second key on one SR: %d %v", status, body)
	}
	if f.count() != calls {
		t.Fatal("an SR in use must be refused before asking the ITSM")
	}
	if status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys/sr-check", e.devToken, map[string]any{"sr_number": "SR-3"}); status != http.StatusConflict || srErrorCode(body) != "sr_in_use" {
		t.Fatalf("precheck of SR in use: %d %v", status, body)
	}
	if status, _ := srDo(t, http.MethodDelete, e.ts.URL+"/me/keys/"+first, e.devToken, nil); status != http.StatusOK {
		t.Fatalf("revoke: %d", status)
	}
	if status, body := srDo(t, http.MethodPost, e.ts.URL+"/me/keys", e.devToken, map[string]any{"name": "again", "sr_number": "SR-3"}); status != http.StatusCreated {
		t.Fatalf("after revoke: %d %v", status, body)
	}
	limited := 0
	for i := 0; i < itsmSRPrecheckPerMin+2; i++ {
		if status, _ := srDo(t, http.MethodPost, e.ts.URL+"/me/keys/sr-check", e.devToken, map[string]any{"sr_number": "SR-other"}); status == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("prechecks must be rate limited")
	}
}

// The store refuses a second active key for one SR even when both issues passed the
// precheck concurrently.
func TestIssueAPIKeyUniqueSRIsAtomic(t *testing.T) {
	db := openTestStore(t)
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			rec := store.APIKeyRecord{ID: "key_sr_" + string(rune('a'+i)), Name: "k", KeyHash: "h" + string(rune('a'+i)), Status: "active",
				SR: store.APIKeySR{Number: "SR-RACE", Status: store.APIKeySRNotVerified, CheckedAt: time.Now()}}
			errs[i] = db.IssueAPIKey(ctx, rec, store.IssueAPIKeyOptions{UniqueActiveSR: true})
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if err != store.ErrSRInUse && !strings.Contains(err.Error(), "locked") && !strings.Contains(err.Error(), "busy") {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d keys issued on one SR, want 1", ok)
	}
}

func TestReadSRFieldsCoercion(t *testing.T) {
	body := map[string]any{}
	dec := json.NewDecoder(strings.NewReader(`{"a": "1,500", "b": [1, "x", true], "c": "Y", "d": {"e": [{"f": "deep"}]}, "g": "1e3"}`))
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		t.Fatal(err)
	}
	values, missing, invalid := readSRFields([]itsmSRField{
		{Key: "a", Label: "A", Path: "a", Type: "number", Apply: srApplyRPM},
		{Key: "b", Label: "B", Path: "b", Type: "list", Apply: srApplyNone, ValueMap: map[string]string{"x": "mapped"}},
		{Key: "c", Label: "C", Path: "c", Type: "boolean", Apply: srApplyNone},
		{Key: "f", Label: "F", Path: "d.e.0.f", Type: "string", Apply: srApplyNone},
		{Key: "g", Label: "G", Path: "g", Type: "number", Apply: srApplyNone},
		{Key: "h", Label: "H", Path: "nope", Type: "string", Apply: srApplyNone},
	}, body)
	if missing != "" || invalid != "" {
		t.Fatalf("missing %q invalid %q", missing, invalid)
	}
	got := []string{}
	for _, v := range values {
		got = append(got, v.Value+"|"+v.Error)
	}
	want := "1500|,1, mapped, true|,true|,deep|,1e3|숫자가 아닙니다,|"
	if strings.Join(got, ",") != want {
		t.Fatalf("values = %q, want %q", strings.Join(got, ","), want)
	}
}
