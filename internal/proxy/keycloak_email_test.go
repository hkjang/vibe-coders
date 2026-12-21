package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

// newKeycloakEmailServer starts with TrustEmail on, the in-house directory setup these
// tests exercise; tests of the default flip it off.
func newKeycloakEmailServer(t *testing.T) (*Server, *store.SQLStore) {
	t.Helper()
	db := openTestStore(t)
	t.Cleanup(func() { db.Close() })
	return &Server{cfg: config.Config{Keycloak: config.KeycloakConfig{
		IssuerURL: "https://kc.example/realms/vibe", DefaultRole: "developer", TrustEmail: true,
	}}, db: db}, db
}

// Without TrustEmail an unverified address is ignored, as before: a new account gets the
// internal address and an existing placeholder stays.
func TestProvisionKeycloakUserIgnoresUnverifiedEmailByDefault(t *testing.T) {
	s, _ := newKeycloakEmailServer(t)
	s.cfg.Keycloak.TrustEmail = false
	user, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "default-user", "email": "person@corp.example", "email_verified": false})
	if err != nil || !strings.HasSuffix(user.Email, "@sso.local") {
		t.Fatalf("default unverified = %+v err=%v", user, err)
	}
	again, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "default-user", "email": "person@corp.example"})
	if err != nil || again.Email != user.Email {
		t.Fatalf("default unverified relogin = %+v err=%v", again, err)
	}
	// A verified address still repairs the placeholder without the setting.
	verified, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "default-user", "email": "person@corp.example", "email_verified": true})
	if err != nil || verified.Email != "person@corp.example" {
		t.Fatalf("default verified relogin = %+v err=%v", verified, err)
	}
}

func keycloakEmailAudits(t *testing.T, db *store.SQLStore, eventType string) []store.AuthEvent {
	t.Helper()
	events, err := db.ListAuditEvents(t.Context(), 200)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.AuthEvent
	for _, e := range events {
		if e.EventType == eventType {
			out = append(out, e)
		}
	}
	return out
}

// A realm that federates users from a directory often leaves email_verified false. With
// TrustEmail the account carries the real address.
func TestProvisionKeycloakUserTrustEmailStoresUnverifiedAddress(t *testing.T) {
	s, db := newKeycloakEmailServer(t)
	user, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{
		"sub": "directory-user", "email": "Hong.GilDong@Corp.Example", "email_verified": false, "name": "홍길동",
	})
	if err != nil {
		t.Fatal(err)
	}
	if user.Email != "hong.gildong@corp.example" {
		t.Fatalf("email = %q, want the claimed address lowercased", user.Email)
	}
	persisted, found, err := db.AuthUserByID(t.Context(), user.ID)
	if err != nil || !found || persisted.Email != "hong.gildong@corp.example" {
		t.Fatalf("persisted = %+v found=%v err=%v", persisted, found, err)
	}
	if user.Name != "홍길동" {
		t.Fatalf("name = %q", user.Name)
	}
}

func TestProvisionKeycloakUserNeverTakesAnAddressAnotherAccountHolds(t *testing.T) {
	s, db := newKeycloakEmailServer(t)
	local := store.AuthUser{ID: "local-person", Email: "person@example.com", PasswordHash: "local-hash", Role: "developer", Status: "active"}
	if err := db.CreateAuthUser(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	for _, claims := range []map[string]any{
		{"sub": "unverified-twin", "email": "person@example.com"},
		{"sub": "case-twin", "email": "Person@Example.com", "email_verified": false},
	} {
		user, _, err := s.provisionKeycloakUser(t.Context(), claims)
		if err != nil {
			t.Fatal(err)
		}
		if user.ID == local.ID || !strings.HasSuffix(user.Email, "@sso.local") {
			t.Fatalf("%v: SSO account = %+v, want a separate account with an internal address", claims["sub"], user)
		}
	}
	persisted, _, _ := db.AuthUserByID(t.Context(), local.ID)
	if persisted.Email != local.Email || persisted.PasswordHash != local.PasswordHash {
		t.Fatalf("local account changed: %+v", persisted)
	}
}

// Accounts created since v0.82.1 received sso-…@sso.local whenever email_verified was not
// true. Their next login must repair the address.
func TestProvisionKeycloakUserRepairsPlaceholderEmailOnNextLogin(t *testing.T) {
	s, db := newKeycloakEmailServer(t)
	// Simulate the account an earlier release created: the claim had no usable email.
	first, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "placeholder-user"})
	if err != nil || !strings.HasSuffix(first.Email, "@sso.local") {
		t.Fatalf("setup = %+v err=%v", first, err)
	}
	second, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{
		"sub": "placeholder-user", "email": "real.person@corp.example", "email_verified": false,
	})
	if err != nil || second.ID != first.ID || second.Email != "real.person@corp.example" {
		t.Fatalf("repaired login = %+v err=%v", second, err)
	}
	persisted, _, _ := db.AuthUserByID(t.Context(), first.ID)
	if persisted.Email != "real.person@corp.example" {
		t.Fatalf("persisted email = %q", persisted.Email)
	}
	synced := keycloakEmailAudits(t, db, "sso_email_synced")
	if len(synced) != 1 || synced[0].ActorUserID != first.ID || strings.Contains(synced[0].Detail, "real.person@") || !strings.Contains(synced[0].Detail, "re***@corp.example") {
		t.Fatalf("sync audit = %+v, want one masked event", synced)
	}
	// A later login with the same address changes nothing and writes no further event.
	if _, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "placeholder-user", "email": "real.person@corp.example"}); err != nil {
		t.Fatal(err)
	}
	if got := len(keycloakEmailAudits(t, db, "sso_email_synced")); got != 1 {
		t.Fatalf("sync audits after an unchanged login = %d", got)
	}
}

func TestProvisionKeycloakUserEmailSyncRules(t *testing.T) {
	s, db := newKeycloakEmailServer(t)
	first, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{
		"sub": "verified-user", "email": "first@corp.example", "email_verified": true,
	})
	if err != nil || first.Email != "first@corp.example" {
		t.Fatalf("setup = %+v err=%v", first, err)
	}
	// A changed address follows the IdP: verified, or unverified under TrustEmail.
	user, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "verified-user", "email": "moved@corp.example"})
	if err != nil || user.Email != "moved@corp.example" {
		t.Fatalf("trusted change = %+v err=%v", user, err)
	}
	user, _, err = s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "verified-user", "email": "renamed@corp.example", "email_verified": true})
	if err != nil || user.Email != "renamed@corp.example" {
		t.Fatalf("verified change = %+v err=%v", user, err)
	}
	// Without TrustEmail an unverified change is ignored.
	s.cfg.Keycloak.TrustEmail = false
	user, _, err = s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "verified-user", "email": "untrusted@corp.example"})
	if err != nil || user.Email != "renamed@corp.example" {
		t.Fatalf("untrusted change = %+v err=%v", user, err)
	}
	s.cfg.Keycloak.TrustEmail = true
	// A verified address another account holds is left alone, and the login still works.
	if err := db.CreateAuthUser(t.Context(), store.AuthUser{ID: "holder", Email: "taken@corp.example", PasswordHash: "hash", Role: "developer", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	user, _, err = s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "verified-user", "email": "taken@corp.example", "email_verified": true})
	if err != nil || user.ID != first.ID || user.Email != "renamed@corp.example" {
		t.Fatalf("held address = %+v err=%v", user, err)
	}
	if got := keycloakEmailAudits(t, db, "sso_email_conflict"); len(got) != 1 || strings.Contains(got[0].Detail, "taken@") {
		t.Fatalf("conflict audit = %+v, want one masked event", got)
	}
	// Placeholder-domain claims are never adopted.
	user, _, err = s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "verified-user", "email": "someone@sso.local", "email_verified": true})
	if err != nil || user.Email != "renamed@corp.example" {
		t.Fatalf("placeholder claim = %+v err=%v", user, err)
	}
}

// A linked account with a local password signs in locally with its email, so SSO never
// rewrites it.
func TestProvisionKeycloakUserKeepsEmailOfAccountsWithLocalPassword(t *testing.T) {
	s, db := newKeycloakEmailServer(t)
	local := store.AuthUser{ID: "linked-local", Email: "local@corp.example", PasswordHash: "hash", Role: "developer", Status: "active"}
	if err := db.CreateAuthUser(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertAuthIdentity(t.Context(), store.AuthIdentity{
		ID: "authid_linked", UserID: local.ID, Provider: "keycloak", Issuer: s.cfg.Keycloak.IssuerURL, Subject: "linked-local-sub",
		CreatedAt: "2026-01-01T00:00:00Z", LastLoginAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	user, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "linked-local-sub", "email": "other@corp.example", "email_verified": true})
	if err != nil || user.ID != local.ID || user.Email != local.Email {
		t.Fatalf("linked local login = %+v err=%v", user, err)
	}
	persisted, _, _ := db.AuthUserByID(t.Context(), local.ID)
	if persisted.Email != local.Email {
		t.Fatalf("local sign-in email changed to %q", persisted.Email)
	}
}

func TestKeycloakTrustEmailSettingPersists(t *testing.T) {
	_, s, db := atomicSettingsServer(t)
	if err := db.SaveSSOProviderConfig(t.Context(), store.SSOProviderConfig{Provider: "keycloak", ClientID: "client", IssuerURL: "https://kc.example/realms/vibe"}); err != nil {
		t.Fatal(err)
	}
	save := func(body string) {
		t.Helper()
		w := httptest.NewRecorder()
		s.handleKeycloakConfigSave(w, httptest.NewRequest(http.MethodPut, "/admin/sso/keycloak/config", strings.NewReader(body)))
		if w.Code != http.StatusNoContent {
			t.Fatalf("save %s = %d %s", body, w.Code, w.Body.String())
		}
	}
	read := func() map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		s.handleKeycloakConfig(w, httptest.NewRequest(http.MethodGet, "/admin/sso/keycloak/config", nil))
		var body map[string]any
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil {
			t.Fatalf("config = %d %s", w.Code, w.Body.String())
		}
		return body
	}
	if read()["trust_email"] != false {
		t.Fatal("trust_email must default to off")
	}
	save(`{"enabled":false,"client_id":"client","issuer_url":"https://kc.example/realms/vibe","trust_email":true,"expected_version":1}`)
	if read()["trust_email"] != true || !s.keycloakConfig().TrustEmail {
		t.Fatalf("trust_email not applied: %v runtime=%v", read()["trust_email"], s.keycloakConfig().TrustEmail)
	}
	audits, err := db.ListAuditEvents(t.Context(), 20)
	if err != nil || len(audits) == 0 || !strings.Contains(audits[0].Detail, "trust_email=true") {
		t.Fatalf("config audit = %+v err=%v", audits, err)
	}
	// Omitting the field keeps the stored value; false turns it off.
	save(`{"enabled":false,"client_id":"client","issuer_url":"https://kc.example/realms/vibe","expected_version":2}`)
	if read()["trust_email"] != true {
		t.Fatal("omitted trust_email reset the stored value")
	}
	save(`{"enabled":false,"client_id":"client","issuer_url":"https://kc.example/realms/vibe","trust_email":false,"expected_version":3}`)
	if stored, _, _ := db.GetSSOProviderConfig(t.Context(), "keycloak"); stored.TrustEmail || s.keycloakConfig().TrustEmail {
		t.Fatalf("trust_email not turned off: stored=%v runtime=%v", stored.TrustEmail, s.keycloakConfig().TrustEmail)
	}
}
