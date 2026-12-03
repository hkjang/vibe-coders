package proxy

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

// Keycloak department attribute → team.
//
// Keycloak puts a user attribute into tokens only through a "User Attribute" protocol
// mapper. When SSO_KEYCLOAK_DEPARTMENT_CLAIM names a claim that is present, its value is
// matched to a team and that team overrides both the groups-claim team and a locally
// assigned team on every login. The team is recorded as IdP-granted, so removing the
// attribute later withdraws it exactly like a withdrawn group.

const (
	keycloakTeamSourceDepartment = "department"
	keycloakTeamSourceGroups     = "groups"

	// maxKeycloakDepartmentBytes matches the team identity limit in the store.
	maxKeycloakDepartmentBytes = 256
)

// keycloakDepartmentClaim reads the department from claims. path is either a top-level
// claim name or a dotted path into nested objects (attributes.department). A string or an
// array of strings is accepted; for an array the first non-empty element is used. present
// is false when the claim is missing or carries only empty values.
func keycloakDepartmentClaim(claims map[string]any, path string) (value string, present bool) {
	if claims == nil || path == "" {
		return "", false
	}
	raw, found := claims[path]
	if !found && strings.Contains(path, ".") {
		cur := any(claims)
		for _, segment := range strings.Split(path, ".") {
			object, ok := cur.(map[string]any)
			if !ok {
				return "", false
			}
			cur = object[segment]
		}
		raw = cur
	}
	switch v := raw.(type) {
	case string:
		if strings.TrimSpace(v) != "" {
			return v, true
		}
	case []any:
		for _, element := range v {
			if text, ok := element.(string); ok && strings.TrimSpace(text) != "" {
				return text, true
			}
		}
	case []string:
		for _, text := range v {
			if strings.TrimSpace(text) != "" {
				return text, true
			}
		}
	}
	return "", false
}

// keycloakDepartmentValid applies the claim-value rules used for other identity material:
// valid UTF-8, bounded, and no control characters anywhere. Unicode format characters
// (category Cf: zero-width characters, bidi controls, the BOM, soft hyphens) are refused
// too: they render as nothing or reorder text, so they could make a department create or
// select a team that looks like another. Surrounding whitespace is tolerated because it is
// trimmed before matching and before a team is created.
func keycloakDepartmentValid(value string) bool {
	trimmed := strings.TrimSpace(value)
	return trimmed != "" && utf8.ValidString(value) && len(trimmed) <= maxKeycloakDepartmentBytes &&
		strings.IndexFunc(value, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}

// keycloakDepartmentFallbackClaims returns the verified access-token claims of the same
// login when the ID token carries no department claim. The access token came from the token
// endpoint together with the ID token, so it is verified (signature, issuer, expiry, same
// subject) with the already cached signing keys and no additional request to Keycloak.
func (s *Server) keycloakDepartmentFallbackClaims(ctx context.Context, disc oidcDiscovery, idClaims map[string]any, accessToken string) map[string]any {
	path := s.keycloakConfig().DepartmentClaim
	if path == "" || accessToken == "" {
		return nil
	}
	if _, present := keycloakDepartmentClaim(idClaims, path); present {
		return nil
	}
	claims, err := s.keycloakVerifyJWT(ctx, disc, accessToken)
	if err != nil || strClaim(claims, "sub") == "" || strClaim(claims, "sub") != strClaim(idClaims, "sub") {
		return nil
	}
	return claims
}

// resolveKeycloakDepartment returns the team a department claim selects. hold reports a
// department that was present but rejected, ambiguous or unmatched (with team creation off):
// the caller then keeps the current team rather than withdrawing it. Every such outcome is
// audited. An empty team with hold=false means no usable department claim.
func (s *Server) resolveKeycloakDepartment(ctx context.Context, kc config.KeycloakConfig, userID, sub string, claims, fallback map[string]any) (team string, hold bool, err error) {
	if kc.DepartmentClaim == "" {
		return "", false, nil
	}
	value, present := keycloakDepartmentClaim(claims, kc.DepartmentClaim)
	if !present {
		value, present = keycloakDepartmentClaim(fallback, kc.DepartmentClaim)
	}
	if !present {
		return "", false, nil
	}
	if !keycloakDepartmentValid(value) {
		s.auditAuthEvent(ctx, "sso_department_invalid", userID, "", "",
			"keycloak sub="+sub+" reason=department_invalid bytes="+strconv.Itoa(len(value)))
		return "", true, nil
	}
	value = strings.TrimSpace(value)
	matched, result, err := s.db.MatchDepartmentTeam(ctx, value, true)
	if err != nil {
		return "", false, err
	}
	switch result {
	case store.DepartmentTeamMatched:
		return matched.ID, false, nil
	case store.DepartmentTeamAmbiguous:
		s.auditKeycloakDepartmentSkipped(ctx, userID, sub, "department_ambiguous", value)
		return "", true, nil
	}
	if !kc.DepartmentCreateTeams {
		s.auditKeycloakDepartmentSkipped(ctx, userID, sub, "department_unmatched", value)
		return "", true, nil
	}
	created, err := s.db.ResolveOrCreateAuthTeam(ctx, value)
	if errors.Is(err, store.ErrAuthTeamIdentityAmbiguous) {
		s.auditKeycloakDepartmentSkipped(ctx, userID, sub, "department_ambiguous", value)
		return "", true, nil
	}
	if err != nil {
		return "", false, err
	}
	return created.ID, false, nil
}

func (s *Server) auditKeycloakDepartmentSkipped(ctx context.Context, userID, sub, reason, value string) {
	s.auditAuthEvent(ctx, "sso_"+reason, userID, "", "",
		"keycloak sub="+sub+" reason="+reason+" department="+strconv.Quote(truncateRunes(value, 64)))
}

// keycloakAccessTokenDepartmentTeam is the bearer-token counterpart: no write happens on the
// request path, so an unmatched department is used as the team identity as given (the same
// way a groups-claim team name is) only when team creation is on; otherwise, and for an
// ambiguous or invalid value, ok is false and the groups claim applies.
func (s *Server) keycloakAccessTokenDepartmentTeam(ctx context.Context, kc config.KeycloakConfig, claims map[string]any) (team string, ok bool) {
	if kc.DepartmentClaim == "" {
		return "", false
	}
	value, present := keycloakDepartmentClaim(claims, kc.DepartmentClaim)
	if !present || !keycloakDepartmentValid(value) {
		return "", false
	}
	value = strings.TrimSpace(value)
	matched, result, err := s.db.MatchDepartmentTeam(ctx, value, false)
	if err != nil {
		return "", false
	}
	switch result {
	case store.DepartmentTeamMatched:
		return matched.ID, true
	case store.DepartmentTeamUnmatched:
		if kc.DepartmentCreateTeams {
			return value, true
		}
	}
	return "", false
}

// teamSyncSource names what decided the team for the sso_team_synced audit, or "" when the
// team was held and nothing changed.
func (g keycloakGrant) teamSyncSource() string {
	switch {
	case g.teamHold:
		return ""
	case g.teamClaimed:
		return g.teamSource
	default:
		return "withdrawn"
	}
}

// auditKeycloakTeamSync records a team change made by SSO provisioning. The detail names
// the teams as people know them; the event's team id field keeps the canonical id.
func (s *Server) auditKeycloakTeamSync(ctx context.Context, userID, oldTeam, newTeam, source string) {
	if source == "" || oldTeam == newTeam {
		return
	}
	s.auditAuthEvent(ctx, "sso_team_synced", userID, "", newTeam,
		"keycloak team "+strconv.Quote(s.auditTeamName(ctx, oldTeam))+" → "+strconv.Quote(s.auditTeamName(ctx, newTeam))+" source="+source)
}

// auditTeamName is a team's name for an audit detail, or its id when it has no row or no
// name (or the lookup fails).
func (s *Server) auditTeamName(ctx context.Context, id string) string {
	if id == "" {
		return ""
	}
	if team, found, err := s.db.AuthTeamByIDOrName(ctx, id); err == nil && found && team.ID == id && team.Name != "" {
		return team.Name
	}
	return id
}

// validKeycloakClaimPath accepts "" (feature off) or a claim name / dotted path of at most
// 256 bytes with no empty segment, whitespace or control character.
func validKeycloakClaimPath(path string) bool {
	if path == "" {
		return true
	}
	if len(path) > 256 || !utf8.ValidString(path) || strings.IndexFunc(path, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return false
	}
	for _, segment := range strings.Split(path, ".") {
		if segment == "" {
			return false
		}
	}
	return true
}

// annotateAccountTeamSources fills AuthAccount.TeamSource: a primary team equal to the team
// the IdP granted at the last SSO login came from that claim; any other team was assigned
// by an administrator (and, if the IdP sends a department later, will be overwritten).
func (s *Server) annotateAccountTeamSources(ctx context.Context, accounts []store.AuthAccount) error {
	ids := make([]string, 0, len(accounts))
	for _, account := range accounts {
		if account.TeamID != "" {
			ids = append(ids, account.ID)
		}
	}
	sources, err := s.db.AuthTeamSources(ctx, ids)
	if err != nil {
		return err
	}
	for i := range accounts {
		account := &accounts[i]
		if account.TeamID == "" {
			continue
		}
		account.TeamSource = "manual"
		if source, ok := sources[account.ID]; ok && source.IdPTeam == account.TeamID {
			if source.IdPTeamSource == keycloakTeamSourceDepartment {
				account.TeamSource = "sso_department"
			} else {
				account.TeamSource = "sso_groups"
			}
		}
	}
	return nil
}
