package proxy

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"vibe-coders/internal/store"
)

type viewAsBootstrap struct {
	User            appUIBootstrapUser `json:"user"`
	Permissions     []string           `json:"permissions"`
	AllowedFeatures []string           `json:"allowed_features"`
	Registry        []appUIFeature     `json:"migration_registry"`
	Preview         *appUIViewPreview  `json:"preview"`
}

func newViewAsTestServer(t *testing.T) *Server {
	t.Helper()
	s := newAppUITelemetryTestServer(t)
	s.cfg.Auth.Enabled = true
	return s
}

func viewAsBootstrapRequest(t *testing.T, s *Server, token, query string) (int, viewAsBootstrap, string) {
	t.Helper()
	w := appUITelemetryRequest(t, s, http.MethodGet, "/admin/ui-bootstrap"+query, token, "")
	var body viewAsBootstrap
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode bootstrap: %v %s", err, w.Body.String())
		}
	}
	return w.Code, body, w.Body.String()
}

func viewAsErrorCode(t *testing.T, raw string) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatalf("decode error: %v %s", err, raw)
	}
	return body.Error.Code
}

func TestViewAsRolePreviewMatchesARealDeveloperBootstrap(t *testing.T) {
	s := newViewAsTestServer(t)
	now := time.Now()
	admin := issueLLMScopedTestToken(t, s.db, s, "view-as-admin", "admin", "ops", scopesForRole("admin"), now)
	developer := issueLLMScopedTestToken(t, s.db, s, "view-as-developer", "developer", "ops", scopesForRole("developer"), now)

	status, own, raw := viewAsBootstrapRequest(t, s, admin, "")
	if status != http.StatusOK || own.Preview != nil {
		t.Fatalf("plain bootstrap status=%d preview=%v body=%s", status, own.Preview, raw)
	}
	status, viewed, raw := viewAsBootstrapRequest(t, s, admin, "?view_as_role=developer")
	if status != http.StatusOK || viewed.Preview == nil {
		t.Fatalf("view_as bootstrap status=%d body=%s", status, raw)
	}
	status, real, raw := viewAsBootstrapRequest(t, s, developer, "")
	if status != http.StatusOK {
		t.Fatalf("developer bootstrap status=%d body=%s", status, raw)
	}

	preview := viewed.Preview
	if preview.Role != "developer" || preview.RoleLabel != "개발자" {
		t.Fatalf("preview role=%q label=%q", preview.Role, preview.RoleLabel)
	}
	if !reflect.DeepEqual(preview.AllowedFeatures, real.AllowedFeatures) {
		t.Fatalf("preview allowed_features=%v, a real developer gets %v", preview.AllowedFeatures, real.AllowedFeatures)
	}
	if !reflect.DeepEqual(preview.Scopes, real.Permissions) {
		t.Fatalf("preview scopes=%v, a real developer has %v", preview.Scopes, real.Permissions)
	}
	if !reflect.DeepEqual(preview.MigrationRegistry, real.Registry) {
		t.Fatal("preview registry differs from a real developer's registry")
	}
	if preview.DefaultEntry != "/app/console" {
		t.Fatalf("preview default entry=%q, want the user console", preview.DefaultEntry)
	}
	for _, feature := range preview.AllowedFeatures {
		if feature == "overview" || feature == "system.settings" {
			t.Fatalf("developer preview offers the admin screen %q", feature)
		}
	}
	ids := make([]string, 0, len(preview.Roles))
	for _, role := range preview.Roles {
		ids = append(ids, role.ID)
	}
	if !reflect.DeepEqual(ids, []string{"developer", "team_manager", "service_account"}) {
		t.Fatalf("previewable roles=%v", ids)
	}

	// The caller's own identity and authority are reported unchanged.
	if !reflect.DeepEqual(viewed.User, own.User) || viewed.User.Role != "admin" {
		t.Fatalf("view_as changed the caller: %+v vs %+v", viewed.User, own.User)
	}
	if !reflect.DeepEqual(viewed.Permissions, own.Permissions) || !reflect.DeepEqual(viewed.AllowedFeatures, own.AllowedFeatures) {
		t.Fatal("view_as changed the caller's permissions or features")
	}
	if !reflect.DeepEqual(viewed.Registry, own.Registry) {
		t.Fatal("view_as changed the caller's registry")
	}
	events, err := s.db.ListAdminAudit(t.Context(), 10)
	if err != nil || len(events) != 0 {
		t.Fatalf("a view must not write audit events: %+v err=%v", events, err)
	}
}

func TestViewAsRoleIsRefusedWithoutAdminRead(t *testing.T) {
	s := newViewAsTestServer(t)
	now := time.Now()
	for _, role := range []string{"developer", "team_manager"} {
		token := issueLLMScopedTestToken(t, s.db, s, "view-as-"+role, role, "ops", scopesForRole(role), now)
		for _, query := range []string{"?view_as_role=developer", "?view_as_role=no_such_role", "?view_as_role="} {
			status, _, raw := viewAsBootstrapRequest(t, s, token, query)
			if status != http.StatusForbidden || viewAsErrorCode(t, raw) != "view_as_forbidden" {
				t.Fatalf("%s %s: status=%d body=%s", role, query, status, raw)
			}
		}
	}
	status, _, raw := viewAsBootstrapRequest(t, s, "", "?view_as_role=developer")
	if status != http.StatusForbidden || viewAsErrorCode(t, raw) != "view_as_forbidden" {
		t.Fatalf("anonymous: status=%d body=%s", status, raw)
	}
}

func TestViewAsRoleRejectsUnknownAndAdministratorRoles(t *testing.T) {
	s := newViewAsTestServer(t)
	token := issueLLMScopedTestToken(t, s.db, s, "view-as-readonly", "readonly_admin", "ops", scopesForRole("readonly_admin"), time.Now())
	for _, role := range []string{"no_such_role", "admin", "viewer", "readonly_admin", "", "Developer", "developer,viewer"} {
		status, _, raw := viewAsBootstrapRequest(t, s, token, "?view_as_role="+role)
		if status != http.StatusBadRequest || viewAsErrorCode(t, raw) != "invalid_view_as_role" {
			t.Fatalf("%q: status=%d body=%s", role, status, raw)
		}
	}
	// A read-only administrator may preview: admin:read is the only requirement.
	status, body, raw := viewAsBootstrapRequest(t, s, token, "?view_as_role=team_manager")
	if status != http.StatusOK || body.Preview == nil || body.Preview.Role != "team_manager" {
		t.Fatalf("readonly_admin preview: status=%d body=%s", status, raw)
	}
	if body.User.Role != "readonly_admin" {
		t.Fatalf("caller role changed to %q", body.User.Role)
	}
}

func TestViewAsRolePreviewsCustomRolesWithoutAdminRead(t *testing.T) {
	s := newViewAsTestServer(t)
	for _, role := range []store.CustomRole{
		{Role: "auditor", Description: "감사 담당 — 사용량만 봅니다", Scopes: []string{"models:read", "costs:read"}},
		{Role: "ops_reader", Description: "운영 조회", Scopes: []string{"admin:read", "observability:read"}},
	} {
		if err := s.db.UpsertCustomRole(t.Context(), role); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	admin := issueLLMScopedTestToken(t, s.db, s, "view-as-admin", "super_admin", "ops", scopesForRole("super_admin"), now)
	status, body, raw := viewAsBootstrapRequest(t, s, admin, "?view_as_role=auditor")
	if status != http.StatusOK || body.Preview == nil {
		t.Fatalf("custom role preview: status=%d body=%s", status, raw)
	}
	if body.Preview.RoleLabel != "감사 담당" || !reflect.DeepEqual(body.Preview.Scopes, []string{"models:read", "costs:read"}) {
		t.Fatalf("custom preview label=%q scopes=%v", body.Preview.RoleLabel, body.Preview.Scopes)
	}
	var ids []string
	for _, role := range body.Preview.Roles {
		ids = append(ids, role.ID)
	}
	if !reflect.DeepEqual(ids, []string{"developer", "team_manager", "service_account", "auditor"}) {
		t.Fatalf("previewable roles=%v, want the custom role without admin:read only", ids)
	}
	// A real user of the custom role gets the same features.
	auditor := issueLLMScopedTestToken(t, s.db, s, "view-as-auditor", "auditor", "ops", []string{"models:read", "costs:read"}, now)
	status, real, raw := viewAsBootstrapRequest(t, s, auditor, "")
	if status != http.StatusOK || !reflect.DeepEqual(real.AllowedFeatures, body.Preview.AllowedFeatures) {
		t.Fatalf("auditor features=%v preview=%v (%d %s)", real.AllowedFeatures, body.Preview.AllowedFeatures, status, raw)
	}
	status, _, raw = viewAsBootstrapRequest(t, s, admin, "?view_as_role=ops_reader")
	if status != http.StatusBadRequest || viewAsErrorCode(t, raw) != "invalid_view_as_role" {
		t.Fatalf("custom admin role: status=%d body=%s", status, raw)
	}
}

func TestViewAsRoleFollowsRuntimeFeatureRules(t *testing.T) {
	s := newViewAsTestServer(t)
	// A preview restricted to other roles is not offered to the previewed role.
	setAppUITelemetryTestSetting(t, s, "ui.app.feature.my.usage.roles", "team_manager")
	setAppUITelemetryTestSetting(t, s, "ui.app.feature.my.cost.status", "hidden")
	admin := issueLLMScopedTestToken(t, s.db, s, "view-as-admin", "admin", "ops", scopesForRole("admin"), time.Now())
	status, body, raw := viewAsBootstrapRequest(t, s, admin, "?view_as_role=developer")
	if status != http.StatusOK || body.Preview == nil {
		t.Fatalf("status=%d body=%s", status, raw)
	}
	for _, id := range body.Preview.AllowedFeatures {
		if id == "my.usage" || id == "my.cost" {
			t.Fatalf("preview offers %q despite runtime rules: %v", id, body.Preview.AllowedFeatures)
		}
	}
	status, body, raw = viewAsBootstrapRequest(t, s, admin, "?view_as_role=team_manager")
	if status != http.StatusOK || !hasScope(body.Preview.AllowedFeatures, "my.usage") {
		t.Fatalf("team_manager preview lacks my.usage: %d %s", status, raw)
	}
}
