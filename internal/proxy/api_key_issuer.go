package proxy

import (
	"context"
	"net/http"
	"strings"

	"vibe-coders/internal/store"
)

var (
	environmentAPIKeyIssuer = store.APIKeyIssuer{By: "environment", Label: "환경 변수(PROXY_API_KEYS)", Via: store.APIKeyIssuedEnvironment}
	externalAPIKeyIssuer    = store.APIKeyIssuer{Label: "외부 키(트래픽에서 관측)", Via: store.APIKeyIssuedExternal}
)

// apiKeyIssuerUserLabel captures a user's display label at issue time. A failed
// or missing lookup falls back to the token email, then the bare user ID.
func (s *Server) apiKeyIssuerUserLabel(ctx context.Context, userID, email string) string {
	if user, found, err := s.db.AuthUserByID(ctx, userID); err == nil && found {
		if label := store.APIKeyIssuerUserLabel(user); label != "" {
			return label
		}
	}
	if email = strings.TrimSpace(email); email != "" {
		return email
	}
	return userID
}

// adminAPIKeyIssuer derives the issuer of a key created through /admin/api-keys
// from the authenticated caller only; nothing in the request body is consulted.
// A user session (gateway or Keycloak token) is the admin console route; the
// legacy ADMIN_TOKEN or an unauthenticated admin API is the "api" route.
func (s *Server) adminAPIKeyIssuer(r *http.Request, serviceAccount bool) store.APIKeyIssuer {
	var issuer store.APIKeyIssuer
	if claims, ok := s.currentAccessClaims(r); ok && strings.TrimSpace(claims.Subject) != "" {
		issuer = store.APIKeyIssuer{By: claims.Subject, Label: s.apiKeyIssuerUserLabel(r.Context(), claims.Subject, claims.Email), Via: store.APIKeyIssuedAdminConsole}
	} else if s.cfg.Auth.AdminToken == "" && s.cfg.Auth.AdminReadonlyToken == "" {
		issuer = store.APIKeyIssuer{By: "anonymous", Label: "인증 없는 관리 API", Via: store.APIKeyIssuedAPI}
	} else {
		// Markers other than user IDs contain no account; "admin_token:" names
		// which configured token without revealing it (same hash as the audit log).
		issuer = store.APIKeyIssuer{By: "admin_token:" + strings.TrimPrefix(adminID(r), "admin_"), Label: "관리자 토큰", Via: store.APIKeyIssuedAPI}
	}
	if serviceAccount {
		issuer.Via = store.APIKeyIssuedServiceAcct
	}
	return issuer
}
