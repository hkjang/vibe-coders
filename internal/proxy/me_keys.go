package proxy

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"vibe-coders/internal/store"
)

// meIdentity is the resolved calling user with the role/scopes that cap what keys they
// may mint for themselves.
type meIdentity struct {
	UserID string
	TeamID string
	Role   string
	Scopes []string
}

// meKeyContext resolves the caller's identity for self-service key management, preferring
// a JWT access token, then a proxy API key. Returns false when no user can be identified.
func (s *Server) meKeyContext(r *http.Request) (meIdentity, bool) {
	if claims, ok := s.currentAccessClaims(r); ok && strings.TrimSpace(claims.Subject) != "" {
		return meIdentity{UserID: claims.Subject, TeamID: claims.TeamID, Role: claims.Role, Scopes: claims.Scopes}, true
	}
	if _, authCtx, ok := s.authenticateProxyContext(r); ok && authCtx != nil && strings.TrimSpace(authCtx.UserID) != "" {
		return meIdentity{UserID: authCtx.UserID, TeamID: authCtx.TeamID, Role: authCtx.Role, Scopes: authCtx.Scopes}, true
	}
	return meIdentity{}, false
}

// scopesWithin reports whether every requested scope is allowed (subset), so a user cannot
// grant a self-issued key more than they themselves hold.
func scopesWithin(requested, allowed []string) bool {
	for _, sc := range requested {
		if !hasScope(allowed, sc) {
			return false
		}
	}
	return true
}

// meKeyPublic is a key as its owner sees it: who issued it is the label captured at issue
// time and the route, never the issuer's account ID or the admin-token marker, which only
// the admin API shows. The shallower CreatedBy shadows the embedded one and, always empty,
// is left out of the JSON.
type meKeyPublic struct {
	store.APIKeyPublic
	CreatedBy string `json:"created_by,omitempty"`
}

// handleMyKeys is self-service API key management for the calling user (opt-in via
// SELF_SERVICE_KEYS_ENABLED). GET lists the caller's own keys; POST issues a new key
// owned by the caller, capped to the caller's scopes.
// GET/POST /me/keys
func (s *Server) handleMyKeys(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Auth.SelfServiceKeys {
		writeOpenAIError(w, http.StatusNotFound, "self-service key management is disabled", "invalid_request_error", "not_found")
		return
	}
	me, ok := s.meKeyContext(r)
	if !ok {
		writeOpenAIError(w, http.StatusUnauthorized, "could not identify caller", "invalid_request_error", "invalid_api_key")
		return
	}
	switch r.Method {
	case http.MethodGet:
		all, err := s.db.ListAPIKeys(r.Context())
		if err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "could not load personal keys", "server_error", "keys_failed")
			return
		}
		mine := []meKeyPublic{}
		for _, k := range all {
			if k.UserID == me.UserID {
				mine = append(mine, meKeyPublic{APIKeyPublic: k})
			}
		}
		// Expose the caller's role and the scopes they may grant (their own scopes, capped by
		// role) so the UI can render a role-appropriate scope picker instead of free-form text.
		grantable, _ := normalizeScopes(me.Scopes)
		writeJSON(w, http.StatusOK, map[string]any{"api_keys": mine, "role": me.Role, "grantable_scopes": grantable,
			"sr_policy": s.srPolicyFor(r.Context(), srRouteSelfService)})
	case http.MethodPost:
		var payload struct {
			Name      string   `json:"name"`
			Scopes    []string `json:"scopes"`
			ExpiresAt string   `json:"expires_at"`
			SRNumber  string   `json:"sr_number"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
			return
		}
		secret, rec, sr, errResp := s.issueSelfServiceKey(r, me, strings.TrimSpace(payload.Name), payload.Scopes, payload.ExpiresAt, payload.SRNumber)
		if errResp != nil {
			writeOpenAIError(w, errResp.status, errResp.msg, errResp.typ, errResp.code)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"api_key": map[string]any{"id": rec.ID, "name": rec.Name, "user_id": rec.UserID, "team": rec.Team, "role": rec.Role, "scopes": rec.Scopes, "status": rec.Status},
			"secret":  secret,
			"sr":      sr.view(),
		})
	default:
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
	}
}

// handleMyKeyByID handles rotate/revoke of one of the caller's own keys.
// POST /me/keys/{id}/rotate ; DELETE /me/keys/{id}
func (s *Server) handleMyKeyByID(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Auth.SelfServiceKeys {
		writeOpenAIError(w, http.StatusNotFound, "self-service key management is disabled", "invalid_request_error", "not_found")
		return
	}
	me, ok := s.meKeyContext(r)
	if !ok {
		writeOpenAIError(w, http.StatusUnauthorized, "could not identify caller", "invalid_request_error", "invalid_api_key")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/me/keys/")
	id, action := rest, ""
	if idx := strings.Index(rest, "/"); idx >= 0 {
		id, action = rest[:idx], rest[idx+1:]
	}
	if id == "" {
		writeOpenAIError(w, http.StatusBadRequest, "key id required", "invalid_request_error", "invalid_id")
		return
	}
	existing, found, err := s.db.GetAPIKey(r.Context(), id)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "could not load personal key", "server_error", "key_lookup_failed")
		return
	}
	// Ownership: only the caller's own keys; respond 404 (not 403) so others' ids aren't probeable.
	if !found || existing.UserID != me.UserID {
		writeOpenAIError(w, http.StatusNotFound, "api key not found", "invalid_request_error", "api_key_not_found")
		return
	}

	switch {
	case action == "rotate" && r.Method == http.MethodPost:
		s.rotateSelfServiceKey(w, r, me, existing)
	case action == "" && r.Method == http.MethodPatch:
		// Update the key's scopes, capped to the caller's own scopes (no escalation).
		var payload struct {
			Scopes []string `json:"scopes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
			return
		}
		scopes := []string{}
		if len(payload.Scopes) > 0 {
			normalized, ok := normalizeScopes(payload.Scopes)
			if !ok {
				writeOpenAIError(w, http.StatusBadRequest, "invalid scope", "invalid_request_error", "invalid_scope")
				return
			}
			if !scopesWithin(normalized, me.Scopes) {
				s.auditAuthEvent(r.Context(), "scope_denied", me.UserID, "", me.TeamID, "self-service key scope edit exceeds caller")
				writeOpenAIError(w, http.StatusForbidden, "cannot grant scopes beyond your own", "permission_error", "scope_denied")
				return
			}
			scopes = normalized
		}
		if errResp := s.srScopeCap(r.Context(), id, scopes); errResp != nil {
			s.auditAuthEvent(r.Context(), "scope_denied", me.UserID, id, me.TeamID, "self-service key scope edit exceeds its ITSM SR")
			writeOpenAIError(w, errResp.status, errResp.msg, errResp.typ, errResp.code)
			return
		}
		audit := store.AuthEvent{ID: newID("ae"), EventType: "api_key_scopes_updated", APIKeyID: id, ActorUserID: me.UserID, TeamID: existing.Team, IP: clientIP(r), UserAgent: r.UserAgent(), Detail: "self-service scope edit", CreatedAt: time.Now().UTC()}
		if err := s.db.UpdateAPIKeyScopes(r.Context(), existing, scopes, audit); err != nil {
			if errors.Is(err, store.ErrAPIKeyConflict) {
				writeOpenAIError(w, http.StatusConflict, "key changed; reload before reviewing scopes", "invalid_request_error", "key_scopes_conflict")
				return
			}
			writeOpenAIError(w, http.StatusInternalServerError, "could not confirm key scope update", "server_error", "key_update_failed")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "scopes": scopes})
	case action == "" && r.Method == http.MethodDelete:
		if err := s.db.RevokeAPIKey(r.Context(), id); err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "key_revoke_failed")
			return
		}
		_ = s.db.InsertAuditEvent(r.Context(), store.AuthEvent{ID: newID("ae"), EventType: "api_key_revoked", APIKeyID: id, ActorUserID: me.UserID, IP: clientIP(r), UserAgent: r.UserAgent(), Detail: "self-service", CreatedAt: time.Now().UTC()})
		writeJSON(w, http.StatusOK, map[string]string{"id": id, "status": "revoked"})
	default:
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
	}
}

// handleKeyHealth returns active keys needing attention (expiring/expired/never-used/
// idle) across all users, for admins. Read-only.
// GET /admin/keys/health?stale_days=30&expiring_days=7
func (s *Server) handleKeyHealth(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	staleDays := intQuery(r, "stale_days", 30)
	expiringDays := intQuery(r, "expiring_days", 7)
	alerts, err := s.db.KeyHealthAlerts(r.Context(), time.Now().UTC(), staleDays, expiringDays, "")
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "key_health_failed")
		return
	}
	high := 0
	for _, a := range alerts {
		if a.Severity == "high" {
			high++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"stale_days": staleDays, "expiring_days": expiringDays,
		"high_severity": high, "alerts": alerts,
	})
}

type meKeyError struct {
	status int
	msg    string
	typ    string
	code   string
}

// issueSelfServiceKey creates a new active key owned by the caller, with the caller's role,
// scopes capped to the caller's own scopes (no escalation). Returns the plaintext secret.
func (s *Server) issueSelfServiceKey(r *http.Request, me meIdentity, name string, requestedScopes []string, expiresAt, srNumber string) (string, store.APIKeyRecord, issuedSR, *meKeyError) {
	if name == "" {
		return "", store.APIKeyRecord{}, issuedSR{}, &meKeyError{http.StatusBadRequest, "name is required", "invalid_request_error", "missing_name"}
	}
	expiry := parseAPITime(expiresAt)
	if strings.TrimSpace(expiresAt) != "" && (expiry.IsZero() || !expiry.After(time.Now())) {
		return "", store.APIKeyRecord{}, issuedSR{}, &meKeyError{http.StatusBadRequest, "expiry must be a future RFC3339 timestamp with a timezone", "invalid_request_error", "invalid_key_expiry"}
	}
	scopes := me.Scopes
	if len(requestedScopes) > 0 {
		normalized, ok := normalizeScopes(requestedScopes)
		if !ok {
			return "", store.APIKeyRecord{}, issuedSR{}, &meKeyError{http.StatusBadRequest, "invalid scope", "invalid_request_error", "invalid_scope"}
		}
		if !scopesWithin(normalized, me.Scopes) {
			s.auditAuthEvent(r.Context(), "scope_denied", me.UserID, "", me.TeamID, "self-service key scopes exceed caller")
			return "", store.APIKeyRecord{}, issuedSR{}, &meKeyError{http.StatusForbidden, "cannot grant scopes beyond your own", "permission_error", "scope_denied"}
		}
		scopes = normalized
	}
	who := itsmSRRequester{UserID: me.UserID, Email: s.meEmail(r, me.UserID), TeamID: me.TeamID, KeyName: name, ActorID: me.UserID}
	sr, errResp := s.issueSR(r.Context(), srRouteSelfService, srNumber, who, srKeyBase{Scopes: scopes, ExpiresAt: expiry, UserID: me.UserID}, "")
	if errResp != nil {
		return "", store.APIKeyRecord{}, issuedSR{}, errResp
	}
	plainKey, err := generateAuthAPIKey(s.cfg.Auth.APIKeyPrefix)
	if err != nil {
		return "", store.APIKeyRecord{}, issuedSR{}, &meKeyError{http.StatusInternalServerError, err.Error(), "server_error", "key_generation_failed"}
	}
	rec := store.APIKeyRecord{
		ID:             "key_" + hashProxyKey(plainKey)[:16],
		Name:           name,
		KeyHash:        hashProxyKey(plainKey),
		Team:           me.TeamID,
		UserID:         me.UserID,
		Role:           me.Role,
		Status:         "active",
		Scopes:         sr.App.Scopes,
		AllowedModels:  sr.App.AllowedModels,
		BudgetLimitKRW: sr.App.BudgetKRW,
		ExpiresAt:      sr.App.ExpiresAt,
		Issuer:         store.APIKeyIssuer{By: me.UserID, Label: s.apiKeyIssuerUserLabel(r.Context(), me.UserID, ""), Via: store.APIKeyIssuedSelfService},
		SR:             sr.Record,
	}
	if errResp := s.storeIssuedKey(r, rec, sr); errResp != nil {
		return "", store.APIKeyRecord{}, issuedSR{}, errResp
	}
	_ = s.db.InsertAuditEvent(r.Context(), store.AuthEvent{ID: newID("ae"), EventType: "api_key_created", APIKeyID: rec.ID, ActorUserID: me.UserID, TeamID: me.TeamID, IP: clientIP(r), UserAgent: r.UserAgent(), Detail: "self-service: " + name, CreatedAt: time.Now().UTC()})
	return plainKey, rec, sr, nil
}
