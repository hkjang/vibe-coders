package store

import (
	"context"
	"testing"
	"time"
)

func issuerByID(t *testing.T, db *SQLStore) map[string]APIKeyPublic {
	t.Helper()
	keys, err := db.ListAPIKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]APIKeyPublic{}
	for _, key := range keys {
		out[key.ID] = key
	}
	return out
}

func wantIssuer(t *testing.T, key APIKeyPublic, by, label, via string) {
	t.Helper()
	if key.CreatedBy != by || key.CreatedByLabel != label || key.CreatedVia != via {
		t.Fatalf("key %s issuer = (%q, %q, %q), want (%q, %q, %q)", key.ID, key.CreatedBy, key.CreatedByLabel, key.CreatedVia, by, label, via)
	}
}

// Keys written by an older version are classified once from retained records;
// what cannot be attributed reads as unknown, and a second run changes nothing.
func TestAPIKeyIssuerBackfill(t *testing.T) {
	db := openStoreForTest(t)
	defer db.Close()
	ctx := context.Background()
	now := formatTime(time.Now().UTC())
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.db.ExecContext(ctx, db.bind(query), args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT INTO users (id, email, password_hash, name, role, status, created_at, updated_at) VALUES (?, ?, '', ?, 'developer', 'active', ?, ?)`, "u_kim", "kim@example.com", "김철수", now, now)
	legacy := func(id, userID, serviceAccountID, status string) {
		exec(`INSERT INTO api_keys (id, name, key_hash, owner, team, status, created_at, user_id, service_account_id) VALUES (?, ?, ?, '', '', ?, ?, ?, ?)`,
			id, id, "hash-"+id, status, now, userID, serviceAccountID)
	}
	event := func(keyID, actor, detail string) {
		exec(`INSERT INTO audit_events (id, event_type, actor_user_id, api_key_id, team_id, ip, user_agent, detail, created_at) VALUES (?, 'api_key_created', ?, ?, '', '', '', ?, ?)`,
			"ae_"+keyID, actor, keyID, detail, now)
	}
	legacy("k_self", "u_kim", "", "active")
	event("k_self", "u_kim", "self-service: laptop")
	legacy("k_rot", "u_kim", "", "active")
	exec(`INSERT INTO api_key_rotations (old_key_id, old_key_hash, new_key_id, grace_ends_at, created_at) VALUES ('k_self', 'hash-k_self', 'k_rot', ?, ?)`, now, now)
	legacy("k_admin", "u_kim", "", "active")
	event("k_admin", "", "admin made")
	legacy("k_admin_sa", "", "sa_batch", "active")
	exec(`INSERT INTO admin_audit_logs (id, admin_id, action, before_value, after_value, created_at) VALUES ('audit_1', 'admin_abc', 'api_key.upsert', '', ?, ?)`, `{"id":"k_admin_sa","name":"svc"}`, now)
	legacy("k_ext", "", "", "external")
	legacy("k_none", "", "", "active")

	if err := db.backfillAPIKeyIssuers(ctx); err != nil {
		t.Fatal(err)
	}
	keys := issuerByID(t, db)
	wantIssuer(t, keys["k_self"], "u_kim", "김철수 (kim@example.com)", APIKeyIssuedSelfService)
	wantIssuer(t, keys["k_rot"], "u_kim", "김철수 (kim@example.com)", APIKeyIssuedRotation)
	if keys["k_rot"].RotatedFrom != "k_self" {
		t.Fatal("rotated_from not derived from rotation lineage")
	}
	wantIssuer(t, keys["k_admin"], "", APIKeyIssuerAdminUnknownLabel, APIKeyIssuedAdminConsole)
	wantIssuer(t, keys["k_admin_sa"], "", APIKeyIssuerAdminUnknownLabel, APIKeyIssuedServiceAcct)
	wantIssuer(t, keys["k_ext"], "", "", APIKeyIssuedExternal)
	wantIssuer(t, keys["k_none"], "", "", APIKeyIssuedUnknown)

	// Idempotent: classified rows are never revisited, even if evidence changes.
	exec(`UPDATE users SET name = 'renamed' WHERE id = 'u_kim'`)
	event("k_none", "u_kim", "self-service: late")
	if err := db.backfillAPIKeyIssuers(ctx); err != nil {
		t.Fatal(err)
	}
	again := issuerByID(t, db)
	wantIssuer(t, again["k_self"], "u_kim", "김철수 (kim@example.com)", APIKeyIssuedSelfService)
	wantIssuer(t, again["k_none"], "", "", APIKeyIssuedUnknown)

	// Migrate runs the same pass and leaves the classification in place.
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	wantIssuer(t, issuerByID(t, db)["k_admin"], "", APIKeyIssuerAdminUnknownLabel, APIKeyIssuedAdminConsole)
}

// The issuer is written on insert only: a later upsert of the same ID, an
// administrative patch or a claim cannot rewrite a recorded issuer.
func TestAPIKeyIssuerIsInsertOnly(t *testing.T) {
	db := openStoreForTest(t)
	defer db.Close()
	ctx := context.Background()
	key := APIKeyRecord{ID: "k1", Name: "first", KeyHash: "hash-k1", UserID: "u1", Status: "active",
		Issuer: APIKeyIssuer{By: "u_admin", Label: "Admin (admin@example.com)", Via: APIKeyIssuedAdminConsole}}
	if err := db.UpsertAPIKey(ctx, key); err != nil {
		t.Fatal(err)
	}
	key.Name, key.Issuer = "second", APIKeyIssuer{By: "spoof", Label: "spoof", Via: APIKeyIssuedEnvironment}
	if err := db.UpsertAPIKey(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := db.ClaimAPIKeyIssuer(ctx, "k1", APIKeyIssuer{By: "environment", Via: APIKeyIssuedEnvironment}); err != nil {
		t.Fatal(err)
	}
	keys := issuerByID(t, db)
	if keys["k1"].Name != "second" {
		t.Fatal("upsert did not update metadata")
	}
	wantIssuer(t, keys["k1"], "u_admin", "Admin (admin@example.com)", APIKeyIssuedAdminConsole)

	// Unknown routes and oversized labels are normalized, never stored verbatim.
	long := make([]rune, 400)
	for i := range long {
		long[i] = '가'
	}
	if err := db.UpsertAPIKey(ctx, APIKeyRecord{ID: "k2", Name: "n", KeyHash: "hash-k2", Status: "active", Issuer: APIKeyIssuer{By: "x", Label: string(long), Via: "made_up"}}); err != nil {
		t.Fatal(err)
	}
	k2 := issuerByID(t, db)["k2"]
	if k2.CreatedVia != APIKeyIssuedUnknown || len([]rune(k2.CreatedByLabel)) != apiKeyIssuerFieldMaxRunes {
		t.Fatalf("issuer not normalized: via %q label runes %d", k2.CreatedVia, len([]rune(k2.CreatedByLabel)))
	}
}

// Rotation records the rotating user as issuer and keeps lineage.
func TestAPIKeyIssuerRotation(t *testing.T) {
	db := openStoreForTest(t)
	defer db.Close()
	ctx := context.Background()
	now := formatTime(time.Now().UTC())
	if _, err := db.db.ExecContext(ctx, db.bind(`INSERT INTO users (id, email, password_hash, name, role, status, created_at, updated_at) VALUES ('u1', 'one@example.com', '', '', 'developer', 'active', ?, ?)`), now, now); err != nil {
		t.Fatal(err)
	}
	old := APIKeyRecord{ID: "k_old", Name: "old", KeyHash: "hash-old", UserID: "u1", Role: "developer", Status: "active", Scopes: []string{"models:read"},
		CreatedAt: time.Now().UTC().Add(-time.Hour).Truncate(time.Second), Issuer: APIKeyIssuer{By: "u_admin", Label: "Admin", Via: APIKeyIssuedAdminConsole}}
	if err := db.UpsertAPIKey(ctx, old); err != nil {
		t.Fatal(err)
	}
	created := AuthEvent{ID: "ae1", EventType: "api_key_created", APIKeyID: "k_new", ActorUserID: "u1"}
	rotated := AuthEvent{ID: "ae2", EventType: "api_key_rotated", APIKeyID: "k_old", ActorUserID: "u1"}
	if _, err := db.RotateAPIKey(ctx, old, "k_new", "hash-new", 0, created, rotated); err != nil {
		t.Fatal(err)
	}
	keys := issuerByID(t, db)
	wantIssuer(t, keys["k_new"], "u1", "one@example.com", APIKeyIssuedRotation)
	wantIssuer(t, keys["k_old"], "u_admin", "Admin", APIKeyIssuedAdminConsole)
	if keys["k_new"].RotatedFrom != "k_old" {
		t.Fatal("rotated_from missing")
	}
}
