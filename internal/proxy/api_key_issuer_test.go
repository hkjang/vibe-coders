package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

func issuerTestServer(t *testing.T, mutate func(*config.Config)) (*store.SQLStore, *httptest.Server) {
	t.Helper()
	db := openTestStore(t)
	t.Cleanup(func() { db.Close() })
	logger := store.NewAsyncLogger(db, 32, filepath.Join(t.TempDir(), "fallback.ndjson"))
	logger.Start()
	t.Cleanup(func() { logger.Stop(context.Background()) })
	cfg := testConfig("http://example.invalid", "secret")
	cfg.Auth.APIKeyPrefix = "vc_sk_"
	cfg.Auth.ServiceKeyPrefix = "vc_sa_"
	cfg.Auth.SelfServiceKeys = true
	if mutate != nil {
		mutate(&cfg)
	}
	server, err := NewServer(cfg, db, logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.Routes())
	t.Cleanup(ts.Close)
	return db, ts
}

func issuerLogin(t *testing.T, baseURL, email, password string) string {
	t.Helper()
	resp := postJSON(t, baseURL+"/auth/login", "", map[string]string{"email": email, "password": password})
	defer resp.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.AccessToken == "" {
		t.Fatalf("login %s failed: status %d", email, resp.StatusCode)
	}
	return out.AccessToken
}

func issuerCreatedID(t *testing.T, resp *http.Response, want int) string {
	t.Helper()
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out struct {
		APIKey struct {
			ID string `json:"id"`
		} `json:"api_key"`
	}
	if resp.StatusCode != want || json.Unmarshal(body, &out) != nil || out.APIKey.ID == "" {
		t.Fatalf("create failed: status %d body %s", resp.StatusCode, body)
	}
	return out.APIKey.ID
}

func issuerKeyList(t *testing.T, url, token string) map[string]store.APIKeyPublic {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		APIKeys []store.APIKeyPublic `json:"api_keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("list %s failed: status %d", url, resp.StatusCode)
	}
	keys := map[string]store.APIKeyPublic{}
	for _, key := range out.APIKeys {
		keys[key.ID] = key
	}
	return keys
}

func assertIssuer(t *testing.T, key store.APIKeyPublic, by, label, via string) {
	t.Helper()
	if key.CreatedBy != by || key.CreatedByLabel != label || key.CreatedVia != via {
		t.Fatalf("key %s issuer = (%q, %q, %q), want (%q, %q, %q)", key.ID, key.CreatedBy, key.CreatedByLabel, key.CreatedVia, by, label, via)
	}
}

// Every issue path takes the issuer from the authenticated caller; spoofed body
// fields are ignored, and the label is captured at issue time.
func TestAPIKeyIssuerRecordedFromAuthenticatedCaller(t *testing.T) {
	db, ts := issuerTestServer(t, func(cfg *config.Config) {
		cfg.Auth.Enabled = true
		cfg.Auth.JWTSecret = "test-jwt-secret"
		cfg.Auth.AccessTokenTTL = 15 * time.Minute
		cfg.Auth.RefreshTokenTTL = time.Hour
		cfg.Auth.BootstrapEmail = "root@example.com"
		cfg.Auth.BootstrapPassword = "correct-password"
	})
	ctx := context.Background()
	rootToken := issuerLogin(t, ts.URL, "root@example.com", "correct-password")
	root, found, err := db.AuthUserByEmail(ctx, "root@example.com")
	if err != nil || !found {
		t.Fatal("bootstrap admin missing")
	}
	rootLabel := store.APIKeyIssuerUserLabel(root)
	for _, team := range []string{"team_alpha", "team_beta"} {
		resp := postJSON(t, ts.URL+"/admin/teams", rootToken, map[string]string{"id": team, "name": team})
		resp.Body.Close()
	}
	createUser := func(email, name, role, team string) string {
		resp := postJSON(t, ts.URL+"/admin/users", rootToken, map[string]string{"email": email, "password": "pw-" + role, "name": name, "role": role, "team_id": team})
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
	devID := createUser("dev@example.com", "홍길동", "developer", "team_alpha")
	createUser("lead@example.com", "", "team_admin", "team_alpha")
	devToken := issuerLogin(t, ts.URL, "dev@example.com", "pw-developer")
	leadToken := issuerLogin(t, ts.URL, "lead@example.com", "pw-team_admin")

	spoof := map[string]any{"created_by": "spoofed", "created_by_label": "spoofed", "created_via": "environment", "rotated_from": "key_x"}
	withSpoof := func(fields map[string]any) map[string]any {
		for k, v := range spoof {
			fields[k] = v
		}
		return fields
	}
	adminKey := issuerCreatedID(t, postJSON(t, ts.URL+"/admin/api-keys", rootToken, withSpoof(map[string]any{"name": "for-dev", "user_id": devID, "team": "team_alpha"})), http.StatusCreated)
	serviceKey := issuerCreatedID(t, postJSON(t, ts.URL+"/admin/api-keys", rootToken, withSpoof(map[string]any{"name": "svc", "role": "service_account", "service_account_id": "sa_batch", "team": "team_beta"})), http.StatusCreated)
	leadKey := issuerCreatedID(t, postJSON(t, ts.URL+"/admin/api-keys", leadToken, withSpoof(map[string]any{"name": "lead-made"})), http.StatusCreated)
	selfKey := issuerCreatedID(t, postJSON(t, ts.URL+"/me/keys", devToken, withSpoof(map[string]any{"name": "mine"})), http.StatusCreated)

	rotate := postJSON(t, ts.URL+"/me/keys/"+selfKey+"/rotate", devToken, map[string]any{})
	var rotated struct {
		APIKey struct {
			ID string `json:"id"`
		} `json:"api_key"`
	}
	if err := json.NewDecoder(rotate.Body).Decode(&rotated); err != nil || rotate.StatusCode != http.StatusOK {
		t.Fatalf("rotation failed: %d", rotate.StatusCode)
	}
	rotate.Body.Close()

	// A later rename must not rewrite the label captured at issue time.
	dev, _, err := db.AuthUserByID(ctx, devID)
	if err != nil {
		t.Fatal(err)
	}
	dev.Name = "개명됨"
	if err := db.CreateAuthUser(ctx, dev); err != nil {
		t.Fatal(err)
	}

	all := issuerKeyList(t, ts.URL+"/admin/api-keys", rootToken)
	assertIssuer(t, all[adminKey], root.ID, rootLabel, store.APIKeyIssuedAdminConsole)
	assertIssuer(t, all[serviceKey], root.ID, rootLabel, store.APIKeyIssuedServiceAcct)
	assertIssuer(t, all[leadKey], all[leadKey].CreatedBy, "lead@example.com", store.APIKeyIssuedAdminConsole)
	assertIssuer(t, all[selfKey], devID, "홍길동 (dev@example.com)", store.APIKeyIssuedSelfService)
	assertIssuer(t, all[rotated.APIKey.ID], devID, "홍길동 (dev@example.com)", store.APIKeyIssuedRotation)
	if all[rotated.APIKey.ID].RotatedFrom != selfKey || all[selfKey].RotatedFrom != "" || all[adminKey].RotatedFrom != "" {
		t.Fatal("rotated_from must name only the predecessor of a replacement")
	}
	if all[leadKey].CreatedBy == "" || all[leadKey].CreatedBy == root.ID {
		t.Fatal("team admin issuer must be the team admin")
	}

	// Exact detail lookup carries the same fields.
	detail := issuerKeyList(t, ts.URL+"/admin/api-keys?id="+adminKey, rootToken)
	assertIssuer(t, detail[adminKey], root.ID, rootLabel, store.APIKeyIssuedAdminConsole)

	// The team admin view keeps its exact team scope.
	teamView := issuerKeyList(t, ts.URL+"/admin/api-keys", leadToken)
	if _, ok := teamView[serviceKey]; ok {
		t.Fatal("team_admin must not see another team's key")
	}
	if key, ok := teamView[adminKey]; !ok || key.CreatedVia != store.APIKeyIssuedAdminConsole {
		t.Fatal("team_admin should see own-team key with its issuer")
	}

	// The owner sees who issued each of their keys by label and route, without the
	// issuer's account ID.
	mine := issuerKeyList(t, ts.URL+"/me/keys", devToken)
	assertIssuer(t, mine[adminKey], "", rootLabel, store.APIKeyIssuedAdminConsole)
	assertIssuer(t, mine[selfKey], "", "홍길동 (dev@example.com)", store.APIKeyIssuedSelfService)
}

// The legacy admin token and the open admin API are recorded as the api route
// with a marker, never as a user.
func TestAPIKeyIssuerLegacyAdminTokenAndOpenAdmin(t *testing.T) {
	db, ts := issuerTestServer(t, func(cfg *config.Config) { cfg.Auth.AdminToken = "legacy-admin-token" })
	keyID := issuerCreatedID(t, postJSON(t, ts.URL+"/admin/api-keys", "legacy-admin-token", map[string]any{"name": "ops", "created_via": "self_service"}), http.StatusCreated)
	serviceID := issuerCreatedID(t, postJSON(t, ts.URL+"/admin/api-keys", "legacy-admin-token", map[string]any{"name": "svc", "role": "service_account"}), http.StatusCreated)
	keys := issuerKeyList(t, ts.URL+"/admin/api-keys", "legacy-admin-token")
	marker := "admin_token:" + hashProxyKey("legacy-admin-token")[:12]
	assertIssuer(t, keys[keyID], marker, "관리자 토큰", store.APIKeyIssuedAPI)
	assertIssuer(t, keys[serviceID], marker, "관리자 토큰", store.APIKeyIssuedServiceAcct)
	events, err := db.ListAuditEvents(context.Background(), 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.EventType == "api_key_created" && event.ActorUserID == "" {
			t.Fatal("admin key creation event must name its actor")
		}
	}

	_, open := issuerTestServer(t, nil)
	openID := issuerCreatedID(t, postJSON(t, open.URL+"/admin/api-keys", "", map[string]any{"name": "open"}), http.StatusCreated)
	assertIssuer(t, issuerKeyList(t, open.URL+"/admin/api-keys", "")[openID], "anonymous", "인증 없는 관리 API", store.APIKeyIssuedAPI)
}

// A key-authenticated user without an account row still issues and rotates under
// their own user ID; the label falls back to that ID.
func TestAPIKeyIssuerSelfServiceWithProxyKey(t *testing.T) {
	ts, db := meKeysServer(t, true)
	keyID := issuerCreatedID(t, postJSON(t, ts.URL+"/me/keys", "usersecret", map[string]any{"name": "cli", "created_by": "root"}), http.StatusCreated)
	rotate := postJSON(t, ts.URL+"/me/keys/"+keyID+"/rotate", "usersecret", map[string]any{})
	rotate.Body.Close()
	if rotate.StatusCode != http.StatusOK {
		t.Fatalf("rotation failed: %d", rotate.StatusCode)
	}
	keys, err := db.ListAPIKeysByUser(context.Background(), "u1")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, key := range keys {
		switch {
		case key.ID == keyID:
			assertIssuer(t, key, "u1", "u1", store.APIKeyIssuedSelfService)
		case key.RotatedFrom == keyID:
			assertIssuer(t, key, "u1", "u1", store.APIKeyIssuedRotation)
		case key.ID == "key_primary_u1":
			assertIssuer(t, key, "", "", store.APIKeyIssuedUnknown)
		}
		seen[key.CreatedVia] = true
	}
	if !seen[store.APIKeyIssuedRotation] || !seen[store.APIKeyIssuedSelfService] {
		t.Fatal("self-service and rotation issuers missing")
	}
}

// Configuration keys are attributed to the environment, including rows an
// older version inserted, without overriding a recorded issuer.
func TestAPIKeyIssuerEnvironmentKeys(t *testing.T) {
	db := openTestStore(t)
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if err := db.UpsertAPIKey(ctx, store.APIKeyRecord{ID: "key_env_old", Name: "old", KeyHash: "hash-old", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertAPIKey(ctx, store.APIKeyRecord{ID: "key_env_admin", Name: "admin", KeyHash: "hash-admin", Status: "active",
		Issuer: store.APIKeyIssuer{By: "u_admin", Label: "Admin", Via: store.APIKeyIssuedAdminConsole}}); err != nil {
		t.Fatal(err)
	}
	logger := store.NewAsyncLogger(db, 32, filepath.Join(t.TempDir(), "fallback.ndjson"))
	logger.Start()
	t.Cleanup(func() { logger.Stop(context.Background()) })
	cfg := testConfig("http://example.invalid", "secret")
	cfg.Auth.ProxyAPIKeys = []config.ProxyAPIKey{
		{ID: "key_env_new", Name: "new", KeyHash: "hash-new"},
		{ID: "key_env_old", Name: "old", KeyHash: "hash-old"},
		{ID: "key_env_admin", Name: "admin", KeyHash: "hash-admin"},
	}
	if _, err := NewServer(cfg, db, logger, nil); err != nil {
		t.Fatal(err)
	}
	keys, err := db.ListAPIKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		switch key.ID {
		case "key_env_new", "key_env_old":
			assertIssuer(t, key, "environment", "환경 변수(PROXY_API_KEYS)", store.APIKeyIssuedEnvironment)
		case "key_env_admin":
			assertIssuer(t, key, "u_admin", "Admin", store.APIKeyIssuedAdminConsole)
		}
	}
}

func TestAPIKeyIssuerExternalKey(t *testing.T) {
	s := buildAuthServer(t, true)
	id, ok := s.authenticateProxy(reqWithAuth("someone-else-upstream-key", nil))
	if !ok {
		t.Fatal("external key should be attributed")
	}
	keys, err := s.db.ListAPIKeysByID(context.Background(), id, nil)
	if err != nil || len(keys) != 1 {
		t.Fatal("external key row missing")
	}
	assertIssuer(t, keys[0], "", "외부 키(트래픽에서 관측)", store.APIKeyIssuedExternal)
}

// /me/keys shows the key owner who issued a key and how, but never the issuer's account
// ID or the admin-token marker; the admin API keeps both.
func TestMeKeysHideIssuerIdentifiers(t *testing.T) {
	env := newConsoleEnv(t, func(cfg *config.Config) { cfg.Auth.SelfServiceKeys = true })
	ctx := context.Background()
	for _, k := range []store.APIKeyRecord{
		{ID: "key_alice_token", Name: "by-token", KeyHash: "hash-alice-token", UserID: aliceUser,
			Issuer: store.APIKeyIssuer{By: "admin_token:0123456789ab", Label: "관리자 토큰", Via: store.APIKeyIssuedAPI}},
		{ID: "key_alice_console", Name: "by-console", KeyHash: "hash-alice-console", UserID: aliceUser,
			Issuer: store.APIKeyIssuer{By: "usr_admin", Label: "Admin (admin@example.test)", Via: store.APIKeyIssuedAdminConsole}},
	} {
		k.Status, k.Role = "active", "developer"
		if err := env.db.UpsertAPIKey(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	resp, raw := env.call(t, http.MethodGet, env.alice, "/me/keys", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/me/keys: %d %s", resp.StatusCode, raw)
	}
	for _, leaked := range []string{`"created_by":`, "admin_token:", `"usr_admin"`} {
		if strings.Contains(string(raw), leaked) {
			t.Fatalf("/me/keys exposes %s: %s", leaked, raw)
		}
	}
	var mine struct {
		APIKeys []map[string]any `json:"api_keys"`
	}
	if err := json.Unmarshal(raw, &mine); err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{}
	for _, k := range mine.APIKeys {
		labels[k["id"].(string)] = k["created_by_label"].(string) + "|" + k["created_via"].(string)
	}
	if labels["key_alice_token"] != "관리자 토큰|api" || labels["key_alice_console"] != "Admin (admin@example.test)|admin_console" {
		t.Fatalf("/me/keys issuer labels = %+v", labels)
	}
	resp, raw = env.call(t, http.MethodGet, env.admin, "/admin/api-keys", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"created_by":"admin_token:0123456789ab"`) || !strings.Contains(string(raw), `"created_by":"usr_admin"`) {
		t.Fatalf("admin API lost the issuer id: %d", resp.StatusCode)
	}
}
