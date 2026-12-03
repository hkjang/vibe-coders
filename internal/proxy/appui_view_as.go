package proxy

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"vibe-coders/internal/store"
)

// appUIViewAsRoleParam asks GET /admin/ui-bootstrap what the console looks like to a
// user of another role (docs/USER_CONSOLE_DESIGN.md §6). It is a view for an
// administrator, not impersonation: the caller's own user, permissions, features and
// token are reported unchanged, and the preview grants nothing.
const appUIViewAsRoleParam = "view_as_role"

// appUIPreviewBuiltinRoles are the built-in roles without admin:read, in the order
// the role picker offers them. Custom roles follow, ordered by name.
var appUIPreviewBuiltinRoles = []string{"developer", "team_manager", "service_account"}

type appUIViewAsRole struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type appUIViewPreview struct {
	Role              string            `json:"role"`
	RoleLabel         string            `json:"role_label"`
	Scopes            []string          `json:"scopes"`
	AllowedFeatures   []string          `json:"allowed_features"`
	MigrationRegistry []appUIFeature    `json:"migration_registry"`
	DefaultEntry      string            `json:"default_entry"`
	Roles             []appUIViewAsRole `json:"roles"`
}

type appUIPreviewRoleSet struct {
	options []appUIViewAsRole
	scopes  map[string][]string
}

// appUIPreviewRoles lists the roles a console preview can show: every role, built-in
// or custom, whose effective scopes lack admin:read. Scopes resolve the way a token
// is issued (effectiveScopesForRole): a custom role overlay first, then the built-in map.
func (s *Server) appUIPreviewRoles(ctx context.Context) (appUIPreviewRoleSet, error) {
	custom, err := s.db.ListCustomRoles(ctx)
	if err != nil {
		return appUIPreviewRoleSet{}, err
	}
	overlay := make(map[string]store.CustomRole, len(custom))
	for _, role := range custom {
		overlay[role.Role] = role
	}
	set := appUIPreviewRoleSet{scopes: map[string][]string{}}
	add := func(id, label string, scopes []string) {
		if hasScope(scopes, "admin:read") {
			return
		}
		set.options = append(set.options, appUIViewAsRole{ID: id, Label: label})
		set.scopes[id] = append([]string{}, scopes...)
	}
	for _, role := range appUIPreviewBuiltinRoles {
		scopes := scopesForRole(role)
		if c, ok := overlay[role]; ok {
			scopes = c.Scopes
		}
		add(role, appUIRoleLabel(roleDescriptions[role], role), scopes)
	}
	for _, role := range custom {
		if validRole(role.Role) {
			continue
		}
		add(role.Role, appUIRoleLabel(role.Description, role.Role), role.Scopes)
	}
	return set, nil
}

// appUIRoleLabel is the name before " — " in a role description, or the identifier
// when the description is empty or too long to be a name.
func appUIRoleLabel(description, role string) string {
	label, _, _ := strings.Cut(description, " — ")
	label = strings.TrimSpace(label)
	if label == "" || utf8.RuneCountInString(label) > 40 {
		return role
	}
	return label
}

// appUIPreviewDefaultEntry mirrors the web client's entry choice: the configured
// entry when the role may open it, otherwise the overview, the user console, or the
// first screen the role may open.
func appUIPreviewDefaultEntry(configured string, features []appUIFeature) string {
	for _, feature := range features {
		if feature.Available && feature.AppPath == configured {
			return configured
		}
	}
	for _, id := range []string{"overview", "my.dashboard"} {
		for _, feature := range features {
			if feature.Available && feature.FeatureID == id {
				return feature.AppPath
			}
		}
	}
	for _, feature := range features {
		if feature.Available {
			return feature.AppPath
		}
	}
	return configured
}

// appUIViewPreviewFor answers a view_as_role request. It returns the preview, or the
// HTTP status and error code to refuse it with. Only a caller with admin:read may ask;
// that check comes first, so other callers cannot probe which roles exist.
//
// Availability uses the same rules as a real bootstrap. Rollout buckets are computed
// for the administrator's own id, so a partial rollout shows what this administrator
// would see in that role, not what every user of the role sees.
func (s *Server) appUIViewPreviewFor(r *http.Request, stored map[string]store.AdminSetting, userID string, callerScopes []string, authenticated bool) (*appUIViewPreview, int, string, string) {
	if !authenticated || !hasScope(callerScopes, "admin:read") {
		return nil, http.StatusForbidden, "view_as_forbidden", "viewing the console as another role requires admin:read"
	}
	role := strings.TrimSpace(r.URL.Query().Get(appUIViewAsRoleParam))
	if role == "" || len(role) > 64 || validateAppUIRoles(role) != nil || strings.Contains(role, ",") {
		return nil, http.StatusBadRequest, "invalid_view_as_role", "view_as_role must name a role"
	}
	set, err := s.appUIPreviewRoles(r.Context())
	if err != nil {
		return nil, http.StatusInternalServerError, "ui_bootstrap_failed", "failed to load roles"
	}
	scopes, ok := set.scopes[role]
	if !ok {
		return nil, http.StatusBadRequest, "invalid_view_as_role", "view_as_role must name a role without admin:read"
	}
	features := effectiveAppUIFeatures(stored, s, userID, role, scopes, true)
	allowed := make([]string, 0, len(features))
	for _, feature := range features {
		if feature.Available {
			allowed = append(allowed, feature.FeatureID)
		}
	}
	label := role
	for _, option := range set.options {
		if option.ID == role {
			label = option.Label
		}
	}
	return &appUIViewPreview{
		Role:              role,
		RoleLabel:         label,
		Scopes:            scopes,
		AllowedFeatures:   allowed,
		MigrationRegistry: features,
		DefaultEntry:      appUIPreviewDefaultEntry(s.appUIConf().DefaultEntry, features),
		Roles:             set.options,
	}, http.StatusOK, "", ""
}
