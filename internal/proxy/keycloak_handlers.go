package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode"

	"vibe-coders/internal/audit"
	"vibe-coders/internal/store"
)

const (
	oidcStateCookieName      = "vibe_oidc_state"
	ssoExchangeCookieName    = "vibe_sso_exchange"
	maxKeycloakJSONBodyBytes = int64(64 << 10)

	keycloakCallbackErrorBrowserBinding  = "browser_binding_failed"
	keycloakCallbackErrorState           = "invalid_or_expired_state"
	keycloakCallbackErrorProvider        = "identity_provider_error"
	keycloakCallbackErrorMissingCode     = "missing_authorization_code"
	keycloakCallbackErrorDiscovery       = "discovery_failed"
	keycloakCallbackErrorTokenExchange   = "token_exchange_failed"
	keycloakCallbackErrorIDToken         = "id_token_verification_failed"
	keycloakCallbackErrorProvisioning    = "user_provisioning_failed"
	keycloakCallbackErrorExchangeEntropy = "session_exchange_generation_failed"
	keycloakCallbackErrorExchangePersist = "session_exchange_initialization_failed"
	keycloakCallbackErrorUnexpected      = "sso_callback_failed"

	keycloakProvisioningStageClaimValidation    = "claim_validation"
	keycloakProvisioningStageRoleMapping        = "role_mapping"
	keycloakProvisioningStageTeamResolution     = "team_resolution"
	keycloakProvisioningStageIdentityLookup     = "identity_lookup"
	keycloakProvisioningStageAccountLookup      = "account_lookup"
	keycloakProvisioningStageAccountPersistence = "account_provisioning"
)

// stableKeycloakCallbackErrorCode is an exhaustive boundary between internal/IdP
// failures and browser-visible redirects/audit records. In particular, callers must
// never put an error's text in kc_error: HTTP client errors can contain configured
// endpoint queries and token/provisioning errors can contain credentials or PII.
func stableKeycloakCallbackErrorCode(code string) string {
	switch code {
	case keycloakCallbackErrorBrowserBinding,
		keycloakCallbackErrorState,
		keycloakCallbackErrorProvider,
		keycloakCallbackErrorMissingCode,
		keycloakCallbackErrorDiscovery,
		keycloakCallbackErrorTokenExchange,
		keycloakCallbackErrorIDToken,
		keycloakCallbackErrorProvisioning,
		keycloakCallbackErrorExchangeEntropy,
		keycloakCallbackErrorExchangePersist,
		"access_denied",
		"interaction_required",
		"login_required",
		"temporarily_unavailable":
		return code
	default:
		return keycloakCallbackErrorUnexpected
	}
}

func decodeKeycloakJSONBody(w http.ResponseWriter, r *http.Request, out any, allowEmpty bool) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxKeycloakJSONBodyBytes)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(out); err != nil {
		if allowEmpty && errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	// Consume through EOF so the byte ceiling also covers trailing data, and reject a
	// second JSON value instead of silently accepting an ambiguous request.
	var extra any
	if err := decoder.Decode(&extra); errors.Is(err, io.EOF) {
		return nil
	} else if err != nil {
		return err
	}
	return errors.New("multiple JSON values")
}

func writeKeycloakJSONBodyError(w http.ResponseWriter, err error, subject string) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeOpenAIError(w, http.StatusRequestEntityTooLarge, subject+" body is too large", "invalid_request_error", "body_too_large")
		return
	}
	writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "bad_request")
}

func (s *Server) authCookieSecure() bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s.keycloakConfig().RedirectURI)), "https://")
}

func (s *Server) setTransientAuthCookie(w http.ResponseWriter, name, value, cookiePath string, maxAge int, sameSite http.SameSite) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: cookiePath, MaxAge: maxAge,
		HttpOnly: true, Secure: s.authCookieSecure(), SameSite: sameSite,
	})
}

func safeAuthReturnTo(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "/admin", true
	}
	lower := strings.ToLower(raw)
	if strings.Contains(raw, "\\") || strings.ContainsAny(raw, "\r\n\x00") || strings.Contains(lower, "%5c") || strings.Contains(lower, "%00") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Fragment != "" || strings.HasPrefix(raw, "//") {
		return "", false
	}
	// Reject encoded path separators without treating an encoded slash in a
	// query identifier as a redirect path. Keep RawQuery unchanged so policy,
	// model and other selected resource identities survive the OIDC round trip.
	if strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") {
		return "", false
	}
	cleanPath := path.Clean(u.Path)
	if strings.HasSuffix(u.Path, "/") && cleanPath != "/" {
		cleanPath += "/"
	}
	if cleanPath != u.Path {
		return "", false
	}
	if u.Path == "/admin" && u.RawQuery == "" {
		return "/admin", true
	}
	if u.Path == "/app" {
		u.Path = "/app/"
	}
	if !strings.HasPrefix(u.Path, "/app/") {
		return "", false
	}
	return u.RequestURI(), true
}

// handleSSOStatus is a public endpoint telling the login screen whether SSO is available.
// GET /auth/sso/status
func (s *Server) handleSSOStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	kc := s.keycloakConfig()
	writeJSON(w, http.StatusOK, map[string]any{
		"keycloak_enabled":  kc.Enabled,
		"allow_local_login": !kc.Enabled || kc.AllowLocalLogin,
		"login_url":         "/auth/keycloak/login",
		// Published so the console knows whether to try a silent sign-in before it
		// renders the login screen.
		"auto_login": kc.Enabled && kc.AutoLogin,
	})
}

// silentSsoParam is the query marker the callback leaves on the login URL when a
// prompt=none attempt came back without a session. The console never retries while it
// is present, so a visitor whose browser storage was wiped still cannot be bounced in a loop.
const silentSsoParam = "sso"

// silentSsoLoginRedirect is where a silent attempt lands when the provider declines it:
// the console login screen, carrying the refusal marker and the original destination so a
// deep link survives the detour. A non-console return path (the legacy /admin UI) gets the
// marker appended directly because it has no separate login route.
func silentSsoLoginRedirect(returnTo, outcome string) string {
	q := url.Values{}
	q.Set(silentSsoParam, outcome)
	if !strings.HasPrefix(returnTo, "/app/") {
		return returnTo + "?" + q.Encode()
	}
	if returnTo != "/app/" && returnTo != "/app/login" && !strings.HasPrefix(returnTo, "/app/login?") {
		q.Set("return_to", returnTo)
	}
	return "/app/login?" + q.Encode()
}

// handleKeycloakLogin starts the Authorization Code + PKCE flow and redirects to Keycloak.
// GET /auth/keycloak/login
func (s *Server) handleKeycloakLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	kc := s.keycloakConfig()
	if !kc.Enabled {
		writeOpenAIError(w, http.StatusNotFound, "SSO is not enabled", "invalid_request_error", "sso_disabled")
		return
	}
	returnTo, ok := safeAuthReturnTo(r.URL.Query().Get("return_to"))
	if !ok {
		writeOpenAIError(w, http.StatusBadRequest, "return_to must be an internal /app path", "invalid_request_error", "invalid_return_to")
		return
	}
	disc, err := keycloakDiscover(r.Context(), kc.IssuerURL)
	if err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "OIDC discovery failed: "+err.Error(), "server_error", "discovery_failed")
		return
	}
	state, err := randomURLSafe(24)
	if err != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "secure login state generation failed", "server_error", "entropy_unavailable")
		return
	}
	nonce, err := randomURLSafe(24)
	if err != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "secure login nonce generation failed", "server_error", "entropy_unavailable")
		return
	}
	verifier, err := randomURLSafe(48)
	if err != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "secure PKCE generation failed", "server_error", "entropy_unavailable")
		return
	}
	// prompt=none asks Keycloak to answer from an existing session only and never renders a
	// screen: either a code comes straight back or error=login_required does. It is honoured
	// only while the administrator has enabled auto_login, so a URL alone cannot switch the
	// flow; otherwise the request quietly proceeds as an ordinary login.
	silent := r.URL.Query().Get("prompt") == "none" && kc.AutoLogin
	s.saveOIDCFlow(r.Context(), state, nonce, verifier, returnTo, silent)
	s.setTransientAuthCookie(w, oidcStateCookieName, state, "/auth/keycloak/callback", 600, http.SameSiteLaxMode)

	q := url.Values{}
	q.Set("client_id", kc.ClientID)
	q.Set("response_type", "code")
	q.Set("scope", strings.Join(kc.Scopes, " "))
	q.Set("redirect_uri", kc.RedirectURI)
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", pkceChallenge(verifier))
	q.Set("code_challenge_method", "S256")
	if silent {
		q.Set("prompt", "none")
	}
	http.Redirect(w, r, disc.AuthorizationEndpoint+"?"+q.Encode(), http.StatusFound)
}

// handleKeycloakCallback handles the Authorization Code redirect: validates state, exchanges
// the code (with PKCE verifier), verifies the ID token, maps the user, issues an internal
// short-lived one-time exchange code, and redirects back to the UI. Access and refresh
// tokens are never placed in a redirect header, body, browser history, or URL fragment.
// GET /auth/keycloak/callback
func (s *Server) handleKeycloakCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	kc := s.keycloakConfig()
	if !kc.Enabled {
		writeOpenAIError(w, http.StatusNotFound, "SSO is not enabled", "invalid_request_error", "sso_disabled")
		return
	}
	returnTo := "/admin"
	provisioningStage := ""
	fail := func(code string) {
		code = stableKeycloakCallbackErrorCode(code)
		detail := "keycloak code=" + code
		if code == keycloakCallbackErrorProvisioning && provisioningStage != "" {
			detail += " stage=" + provisioningStage
		}
		s.auditAuthEvent(r.Context(), "sso_login_failed", "", "", "", detail)
		fragment := url.Values{}
		fragment.Set("kc_error", code)
		http.Redirect(w, r, returnTo+"#"+fragment.Encode(), http.StatusFound)
	}
	state := r.URL.Query().Get("state")
	stateCookie, cookieErr := r.Cookie(oidcStateCookieName)
	// Clear the short-lived browser binding on every callback outcome, including an
	// identity-provider error or malformed callback.
	s.setTransientAuthCookie(w, oidcStateCookieName, "", "/auth/keycloak/callback", -1, http.SameSiteLaxMode)
	if state == "" || cookieErr != nil || !secureTokenEqual(stateCookie.Value, state) {
		fail(keycloakCallbackErrorBrowserBinding)
		return
	}
	fs, ok := s.takeOIDCFlow(r.Context(), state)
	if !ok {
		fail(keycloakCallbackErrorState)
		return
	}
	if target, valid := safeAuthReturnTo(fs.returnTo); valid {
		returnTo = target
	}
	if providerError := r.URL.Query().Get("error"); providerError != "" {
		if fs.silent {
			// A prompt=none attempt that found no provider session is the ordinary "not
			// signed in" answer, not a failure: show the login screen and leave the marker
			// that stops the console from trying again. Any other refusal of a silent
			// attempt lands on the same screen with the sanitized code visible, so the
			// visitor sees what happened and the console still does not retry.
			switch providerError {
			case "login_required", "interaction_required", "consent_required":
				http.Redirect(w, r, silentSsoLoginRedirect(returnTo, "none"), http.StatusFound)
			default:
				// Same allowlist as the ordinary path below: never reflect a provider-chosen
				// string, and never let it impersonate one of our internal codes.
				code := keycloakCallbackErrorProvider
				if providerError == "access_denied" || providerError == "temporarily_unavailable" {
					code = providerError
				}
				s.auditAuthEvent(r.Context(), "sso_login_failed", "", "", "", "keycloak code="+code+" silent=true")
				fragment := url.Values{}
				fragment.Set("kc_error", code)
				http.Redirect(w, r, silentSsoLoginRedirect(returnTo, "error")+"#"+fragment.Encode(), http.StatusFound)
			}
			return
		}
		// Never reflect the provider-controlled error_description into a redirect URL.
		// A small allowlist preserves actionable cancellation/availability outcomes.
		switch providerError {
		case "access_denied", "interaction_required", "login_required", "temporarily_unavailable":
			fail(providerError)
		default:
			fail(keycloakCallbackErrorProvider)
		}
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		fail(keycloakCallbackErrorMissingCode)
		return
	}
	disc, err := keycloakDiscover(r.Context(), kc.IssuerURL)
	if err != nil {
		fail(keycloakCallbackErrorDiscovery)
		return
	}
	tok, err := s.keycloakExchangeCode(r.Context(), disc, code, fs.verifier)
	if err != nil {
		fail(keycloakCallbackErrorTokenExchange)
		return
	}
	claims, err := s.verifyKeycloakIDToken(r.Context(), disc, tok.IDToken, fs.nonce)
	if err != nil {
		fail(keycloakCallbackErrorIDToken)
		return
	}
	user, team, err := s.provisionKeycloakUserWith(r.Context(), claims, s.keycloakDepartmentFallbackClaims(r.Context(), disc, claims, tok.AccessToken))
	if err != nil {
		provisioningStage = stableKeycloakProvisioningStage(err)
		// The cause can include SQL driver text or claim-derived PII, so only the bounded
		// stage is emitted. Browser and audit error codes remain stable and non-sensitive.
		slog.Warn("Keycloak user provisioning failed", "stage", provisioningStage)
		fail(keycloakCallbackErrorProvisioning)
		return
	}
	exchangeCode, err := randomURLSafe(32)
	if err != nil {
		fail(keycloakCallbackErrorExchangeEntropy)
		return
	}
	if err := s.db.SaveOIDCLoginExchange(r.Context(), store.OIDCLoginExchange{
		CodeHash: hashProxyKey(exchangeCode), UserID: user.ID, TeamID: team,
		KeycloakSID: strClaim(claims, "sid"), CreatedAt: time.Now().UTC(),
	}); err != nil {
		fail(keycloakCallbackErrorExchangePersist)
		return
	}
	s.setTransientAuthCookie(w, ssoExchangeCookieName, exchangeCode, "/auth/sso/exchange", 120, http.SameSiteStrictMode)
	s.auditAuthEvent(r.Context(), "sso_authorized", user.ID, "", team, "keycloak sub="+strClaim(claims, "sub")+" role="+user.Role)
	frag := url.Values{}
	frag.Set("kc_code", exchangeCode)
	http.Redirect(w, r, returnTo+"#"+frag.Encode(), http.StatusFound)
}

// handleSSOExchange consumes the one-time, browser-bound code returned by the OIDC callback
// and only then creates the internal session/token pair. POST /auth/sso/exchange {code}.
func (s *Server) handleSSOExchange(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var payload struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return
	}
	payload.Code = strings.TrimSpace(payload.Code)
	cookie, err := r.Cookie(ssoExchangeCookieName)
	s.setTransientAuthCookie(w, ssoExchangeCookieName, "", "/auth/sso/exchange", -1, http.SameSiteStrictMode)
	if err != nil || payload.Code == "" || len(payload.Code) > 128 || !secureTokenEqual(cookie.Value, payload.Code) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid or expired SSO exchange", "invalid_request_error", "invalid_sso_exchange")
		return
	}
	exchange, found, err := s.db.TakeOIDCLoginExchange(r.Context(), hashProxyKey(payload.Code))
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "failed to consume SSO exchange", "server_error", "sso_exchange_failed")
		return
	}
	if !found {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid or expired SSO exchange", "invalid_request_error", "invalid_sso_exchange")
		return
	}
	user, found, err := s.db.AuthUserByID(r.Context(), exchange.UserID)
	if err != nil || !found || user.Status != "active" {
		writeOpenAIError(w, http.StatusUnauthorized, "SSO user is unavailable", "invalid_request_error", "sso_user_unavailable")
		return
	}
	pair, sessionID, err := s.issueTokenPairWithSession(r.Context(), user, exchange.TeamID, clientIP(r), r.UserAgent())
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "failed to issue SSO session", "server_error", "sso_session_failed")
		return
	}
	if exchange.KeycloakSID != "" {
		if err := s.db.LinkAuthSessionKeycloakSID(r.Context(), sessionID, exchange.KeycloakSID); err != nil {
			_ = s.db.RevokeAuthSession(r.Context(), sessionID)
			writeOpenAIError(w, http.StatusInternalServerError, "failed to bind SSO session", "server_error", "sso_session_link_failed")
			return
		}
	}
	s.auditAuthEvent(r.Context(), "sso_login", user.ID, "", exchange.TeamID, "keycloak one-time exchange")
	writeJSON(w, http.StatusOK, pair)
}

type keycloakTokenResponse struct {
	AccessToken  string `json:"access_token"`
	IDToken      string `json:"id_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

// keycloakExchangeCode swaps an authorization code (+ PKCE verifier) for tokens.
func (s *Server) keycloakExchangeCode(ctx context.Context, disc oidcDiscovery, code, verifier string) (keycloakTokenResponse, error) {
	kc := s.keycloakConfig()
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", kc.RedirectURI)
	form.Set("client_id", kc.ClientID)
	if kc.ClientSecret != "" {
		form.Set("client_secret", kc.ClientSecret)
	}
	form.Set("code_verifier", verifier)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, disc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return keycloakTokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := oidcHTTP.Do(req)
	if err != nil {
		return keycloakTokenResponse{}, err
	}
	defer resp.Body.Close()
	var tr keycloakTokenResponse
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxOIDCJSONBytes+1))
	if err != nil {
		return keycloakTokenResponse{}, err
	}
	if len(data) > maxOIDCJSONBytes {
		return keycloakTokenResponse{}, fmt.Errorf("OIDC token response exceeds %d bytes", maxOIDCJSONBytes)
	}
	if err := json.Unmarshal(data, &tr); err != nil {
		return keycloakTokenResponse{}, err
	}
	if tr.Error != "" {
		return keycloakTokenResponse{}, &keycloakError{tr.Error + ": " + tr.ErrorDesc}
	}
	if tr.IDToken == "" {
		return keycloakTokenResponse{}, &keycloakError{"no id_token in token response"}
	}
	return tr, nil
}

type keycloakError struct{ msg string }

func (e *keycloakError) Error() string { return e.msg }

type keycloakProvisioningError struct {
	stage string
	cause error
}

func (e *keycloakProvisioningError) Error() string { return e.cause.Error() }
func (e *keycloakProvisioningError) Unwrap() error { return e.cause }

func keycloakProvisioningFailure(stage string, cause error) error {
	return &keycloakProvisioningError{stage: stage, cause: cause}
}

func stableKeycloakProvisioningStage(err error) string {
	var provisioningErr *keycloakProvisioningError
	if !errors.As(err, &provisioningErr) {
		return keycloakProvisioningStageAccountPersistence
	}
	switch provisioningErr.stage {
	case keycloakProvisioningStageClaimValidation,
		keycloakProvisioningStageRoleMapping,
		keycloakProvisioningStageTeamResolution,
		keycloakProvisioningStageIdentityLookup,
		keycloakProvisioningStageAccountLookup,
		keycloakProvisioningStageAccountPersistence:
		return provisioningErr.stage
	default:
		return keycloakProvisioningStageAccountPersistence
	}
}

// provisionKeycloakUser resolves (or creates) the internal user for a verified ID token,
// syncing role and team from claims. Returns the user and resolved team id.
func (s *Server) provisionKeycloakUser(ctx context.Context, claims map[string]any) (store.AuthUser, string, error) {
	return s.provisionKeycloakUserWith(ctx, claims, nil)
}

// provisionKeycloakUserWith is provisionKeycloakUser with a second, already verified claim
// set (the access token of the same login) consulted only for a department claim the ID
// token does not carry.
func (s *Server) provisionKeycloakUserWith(ctx context.Context, claims, departmentFallback map[string]any) (store.AuthUser, string, error) {
	kc := s.keycloakConfig()
	sub := strClaim(claims, "sub")
	claimedEmail := strClaim(claims, "email")
	username := strings.TrimSpace(strClaim(claims, "preferred_username"))
	// OIDC subject identifiers are exact and case-sensitive. Normalizing one here could
	// merge two identities (for example "user" and "user ") into the same account.
	if !keycloakExactClaimValue(sub, 255) {
		return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageClaimValidation, &keycloakError{"id_token missing sub"})
	}
	// An email is trusted only when the IdP explicitly marks it verified, or when the
	// administrator declared the realm's addresses managed (TrustEmail, for an in-house
	// directory that does not set email_verified). Missing/false email_verified must not
	// block subject-based SSO; it simply disables the email-link shortcut and gives a new
	// SSO-only user an opaque internal address.
	verifiedEmail := ""
	if verified, _ := claims["email_verified"].(bool); (verified || kc.TrustEmail) && keycloakEmailSafeForLinking(claimedEmail) {
		verifiedEmail = claimedEmail
	}
	// The address stored on the account: the trusted email lowercased like local accounts,
	// used when no other account holds it.
	profileEmail := keycloakProfileEmail(verifiedEmail)
	role, roleExplicit := resolveKeycloakRoleExplicit(s.effectiveKeycloakRoleMap(), s.keycloakRolesFromClaims(claims), kc.DefaultRole)
	if role == "" {
		return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageRoleMapping, &keycloakError{"no role mapping matched and no default role — login blocked"})
	}

	// 1) Existing linked identity → load + sync what the IdP owns. An explicit claim
	// mapping is authoritative in both directions, and a claim the IdP granted last time
	// and now omits is withdrawn, so revoking in Keycloak takes effect at the next login.
	// A role or team the IdP never granted was assigned locally by an administrator and
	// is kept: applying the default role there silently demoted every super_admin whose
	// realm carries no mapped role, which emptied the console menu after login.
	id, linked, err := s.db.AuthIdentityBySubject(ctx, "keycloak", kc.IssuerURL, sub)
	if err != nil {
		return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageIdentityLookup, err)
	}
	userID := "usr_" + audit.HashText("keycloak|" + kc.IssuerURL + "|" + sub)[:16]
	auditUserID := userID
	if linked {
		auditUserID = id.UserID
	}
	// A department claim that resolves to a team outranks the groups claim and any local
	// assignment. One that is present but cannot be resolved holds the current team.
	departmentTeam, departmentHold, err := s.resolveKeycloakDepartment(ctx, kc, auditUserID, sub, claims, departmentFallback)
	if err != nil {
		return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageTeamResolution, err)
	}
	grant := keycloakGrant{role: role, roleExplicit: roleExplicit, team: departmentTeam, teamClaimed: departmentTeam != "", teamSource: keycloakTeamSourceDepartment}
	if departmentTeam == "" {
		claimedTeam := keycloakTeamFromGroups(claimStrings(claims, kc.GroupClaim))
		team, err := s.resolveKeycloakTeam(ctx, claimedTeam)
		if err != nil {
			return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageTeamResolution, err)
		}
		grant.team, grant.teamClaimed, grant.teamSource = team, claimedTeam != "", keycloakTeamSourceGroups
		grant.teamHold = departmentHold && !grant.teamClaimed
	}
	team := grant.team
	if linked {
		user, found, err := s.db.AuthUserByID(ctx, id.UserID)
		if err != nil {
			return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageAccountLookup, err)
		}
		if !found {
			return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageAccountLookup, &keycloakError{"linked SSO user no longer exists"})
		}
		currentTeam, err := s.db.PrimaryTeamForUser(ctx, user.ID)
		if err != nil {
			return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageAccountLookup, err)
		}
		user.Role, user.Status = grant.roleForLinkedUser(user.Role, id.IdPRole), "active"
		link := grant.link(sub, firstNonEmpty(verifiedEmail, id.Email), username)
		link.team, link.syncTeam = grant.teamForLinkedUser(currentTeam, id.IdPTeam)
		if grant.teamHold {
			// Keep what the IdP granted before so a later withdrawal still recognises it.
			link.idpTeam, link.idpTeamSource = id.IdPTeam, id.IdPTeamSource
		}
		if user, err = s.finishKeycloakLinkSyncingEmail(ctx, user, link, profileEmail); err != nil {
			return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageAccountPersistence, err)
		}
		if link.syncTeam {
			s.auditKeycloakTeamSync(ctx, user.ID, currentTeam, link.team, grant.teamSyncSource())
		}
		return user, link.team, nil
	}

	// Recover accounts left by older non-atomic provisioning. The deterministic ID proves
	// which issuer+subject attempted the creation; only an active SSO-only account is safe
	// to finish linking automatically.
	if user, found, err := s.db.AuthUserByID(ctx, userID); err != nil {
		return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageAccountLookup, err)
	} else if found {
		if user.PasswordHash != "" || user.Status != "active" {
			return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageAccountPersistence, &keycloakError{"deterministic SSO user id is unavailable"})
		}
		user.Role, user.Status = role, "active"
		previousTeam, _ := s.db.PrimaryTeamForUser(ctx, user.ID)
		if user, err = s.finishKeycloakLinkSyncingEmail(ctx, user, grant.link(sub, verifiedEmail, username), profileEmail); err != nil {
			return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageAccountPersistence, err)
		}
		s.auditKeycloakTeamSync(ctx, user.ID, previousTeam, team, grant.teamSyncSource())
		return user, team, nil
	}

	// 2) Existing SSO-only, non-privileged user with the same verified email may be
	// linked. Local-password and privileged accounts require an explicit administrator
	// linking workflow. Until that workflow exists, provision a separate SSO-only account
	// instead of either taking over the local account or permanently blocking SSO.
	emailConflict := false
	if verifiedEmail != "" {
		user, found, err := s.db.AuthUserByEmail(ctx, verifiedEmail)
		if err != nil {
			return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageAccountLookup, err)
		}
		if found {
			if user.PasswordHash != "" || user.Status != "active" || roleRank(user.Role) >= 3 || user.Role == "readonly_admin" || user.Role == "service_account" {
				emailConflict = true
			} else {
				user.Role, user.Status = role, "active"
				previousTeam, _ := s.db.PrimaryTeamForUser(ctx, user.ID)
				if err := s.finishKeycloakLink(ctx, user, false, grant.link(sub, verifiedEmail, username)); err != nil {
					return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageAccountPersistence, err)
				}
				s.auditKeycloakTeamSync(ctx, user.ID, previousTeam, team, grant.teamSyncSource())
				return user, team, nil
			}
		}
	}
	// 3) New user.
	syntheticEmail := keycloakSyntheticEmail(kc.IssuerURL, sub)
	internalEmail := syntheticEmail
	if !emailConflict && profileEmail != "" {
		available, err := s.keycloakEmailAvailable(ctx, userID, profileEmail)
		if err != nil {
			return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageAccountLookup, err)
		}
		if available {
			internalEmail = profileEmail
		}
	}
	name := firstNonEmpty(strings.TrimSpace(strClaim(claims, "name")), username, profileEmail, "SSO 사용자")
	user := store.AuthUser{
		ID:           userID,
		Email:        internalEmail,
		PasswordHash: "", // SSO-only account (no local password)
		Name:         name,
		Role:         role,
		Status:       "active",
	}
	if err := s.finishKeycloakLink(ctx, user, true, grant.link(sub, verifiedEmail, username)); err != nil {
		// Concurrent callbacks for the same issuer+subject derive the same user ID. If
		// another transaction committed first, reuse that exact SSO-only account instead
		// of turning the harmless uniqueness race into user_provisioning_failed.
		if racedIdentity, found, lookupErr := s.db.AuthIdentityBySubject(ctx, "keycloak", kc.IssuerURL, sub); lookupErr == nil && found && racedIdentity.UserID == userID {
			if persisted, userFound, userErr := s.db.AuthUserByID(ctx, userID); userErr == nil && userFound && persisted.PasswordHash == "" && persisted.Status == "active" {
				persisted.Role = role
				identityEmail := firstNonEmpty(verifiedEmail, racedIdentity.Email)
				if retryErr := s.finishKeycloakLink(ctx, persisted, false, grant.link(sub, identityEmail, username)); retryErr == nil {
					return persisted, team, nil
				}
			}
		} else if lookupErr == nil && !found && user.Email != syntheticEmail {
			// Another account took the address between the availability check and this
			// insert (both columns are UNIQUE). Fall back to the internal address rather
			// than failing the login; the next login retries the real one.
			user.Email = syntheticEmail
			if retryErr := s.finishKeycloakLink(ctx, user, true, grant.link(sub, verifiedEmail, username)); retryErr == nil {
				s.auditAuthEvent(ctx, "sso_email_conflict", user.ID, "", "", "keycloak email "+maskEmail(profileEmail)+" is held by another account")
				s.auditKeycloakTeamSync(ctx, user.ID, "", team, grant.teamSyncSource())
				return user, team, nil
			}
		}
		return store.AuthUser{}, "", keycloakProvisioningFailure(keycloakProvisioningStageAccountPersistence, err)
	}
	s.auditKeycloakTeamSync(ctx, user.ID, "", team, grant.teamSyncSource())
	return user, team, nil
}

func keycloakSyntheticEmail(issuer, sub string) string {
	return "sso-" + audit.HashText("keycloak-email|" + issuer + "|" + sub)[:24] + keycloakSyntheticEmailDomain
}

// keycloakSyntheticEmailDomain marks an internal placeholder address. Both the current
// form and the pre-v0.82 "<sub>@sso.local" form end with it.
const keycloakSyntheticEmailDomain = "@sso.local"

func keycloakSyntheticEmailAddress(email string) bool {
	return strings.HasSuffix(strings.ToLower(email), keycloakSyntheticEmailDomain)
}

// keycloakProfileEmail is the claimed email as the account's contact address: exactly as
// sent (a padded or malformed value is ignored rather than repaired), lowercased like the
// addresses of local accounts, and never one in the placeholder domain.
func keycloakProfileEmail(claimed string) string {
	if !keycloakEmailSafeForLinking(claimed) || keycloakSyntheticEmailAddress(claimed) {
		return ""
	}
	return strings.ToLower(claimed)
}

// keycloakEmailAvailable reports whether email is free or already belongs to userID.
func (s *Server) keycloakEmailAvailable(ctx context.Context, userID, email string) (bool, error) {
	holder, found, err := s.db.AuthUserByEmail(ctx, email)
	if err != nil {
		return false, err
	}
	return !found || holder.ID == userID, nil
}

// finishKeycloakLinkSyncingEmail persists a login for an existing account and, for an
// SSO-only account, adopts the IdP's trusted email (profileEmail, "" when there is none),
// so an internal placeholder is repaired and a changed address follows the IdP. Accounts
// with a local password keep their email: it is their local sign-in name. An address
// another account holds is left alone, and losing a race for it falls back to the current
// email instead of failing the login.
func (s *Server) finishKeycloakLinkSyncingEmail(ctx context.Context, user store.AuthUser, link keycloakLink, profileEmail string) (store.AuthUser, error) {
	previous := user.Email
	if user.PasswordHash == "" && profileEmail != "" && profileEmail != previous {
		available, err := s.keycloakEmailAvailable(ctx, user.ID, profileEmail)
		if err != nil {
			return user, err
		}
		if available {
			user.Email = profileEmail
		} else {
			s.auditAuthEvent(ctx, "sso_email_conflict", user.ID, "", "", "keycloak email "+maskEmail(profileEmail)+" is held by another account")
		}
	}
	err := s.finishKeycloakLink(ctx, user, false, link)
	if err != nil && user.Email != previous {
		user.Email = previous
		err = s.finishKeycloakLink(ctx, user, false, link)
	}
	if err != nil {
		return user, err
	}
	if user.Email != previous {
		s.auditAuthEvent(ctx, "sso_email_synced", user.ID, "", "", "keycloak email "+maskEmail(previous)+" -> "+maskEmail(user.Email))
	}
	return user, nil
}

func keycloakEmailSafeForLinking(email string) bool {
	return email != "" && len(email) <= 320 && strings.TrimSpace(email) == email &&
		strings.Count(email, "@") == 1 && !strings.HasPrefix(email, "@") && !strings.HasSuffix(email, "@") &&
		strings.IndexFunc(email, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) < 0
}

// resolveKeycloakTeam maps the group segment to the canonical team ID. Admin-created teams
// commonly have an opaque ID (team_<hash>) and a human name that matches the Keycloak group;
// inserting name-as-ID in that case violates teams.name UNIQUE on both SQLite and Postgres.
func (s *Server) resolveKeycloakTeam(ctx context.Context, candidate string) (string, error) {
	if candidate == "" {
		return "", nil
	}
	team, err := s.db.ResolveOrCreateAuthTeam(ctx, candidate)
	if err != nil {
		return "", err
	}
	return team.ID, nil
}

// finishKeycloakLink atomically persists the user, external identity, and IdP-owned team
// membership so a constraint failure cannot leave a half-provisioned account behind.
func (s *Server) finishKeycloakLink(ctx context.Context, user store.AuthUser, createUser bool, link keycloakLink) error {
	return s.db.ProvisionAuthIdentity(ctx, user, createUser, store.AuthIdentity{
		ID: newID("authid"), UserID: user.ID, Provider: "keycloak", Issuer: s.keycloakConfig().IssuerURL,
		Subject: link.sub, Email: link.email, PreferredUsername: link.username,
		IdPRole: link.idpRole, IdPTeam: link.idpTeam, IdPTeamSource: link.idpTeamSource,
	}, link.team, link.syncTeam)
}

// keycloakGrant is what this login's claims say about the user: the resolved role and
// whether an explicit mapping produced it, and the resolved team and whether a groups
// claim named one.
type keycloakGrant struct {
	role         string
	roleExplicit bool
	team         string
	teamClaimed  bool
	// teamSource is the claim that named team (department or groups); teamHold means a
	// department claim was present but could not be resolved and no groups claim named a
	// team, so the current team and the recorded IdP grant are both kept as they are.
	teamSource string
	teamHold   bool
}

// keycloakLink is everything finishKeycloakLink persists about one login.
type keycloakLink struct {
	sub, email, username string
	team                 string
	syncTeam             bool
	idpRole, idpTeam     string
	idpTeamSource        string
}

// link records on the identity only what the IdP explicitly granted, so the next login
// can tell a withdrawn grant from a claim that was never there.
func (g keycloakGrant) link(sub, email, username string) keycloakLink {
	l := keycloakLink{sub: sub, email: email, username: username, team: g.team, syncTeam: !g.teamHold}
	if g.roleExplicit {
		l.idpRole = g.role
	}
	if g.teamClaimed {
		l.idpTeam, l.idpTeamSource = g.team, g.teamSource
	}
	return l
}

// roleForLinkedUser decides an already-linked user's role. An explicit mapping wins in
// both directions. Without one, the default role replaces only the role the IdP itself
// granted last time (idpRole) and has now withdrawn; anything else was assigned locally
// and stays.
func (g keycloakGrant) roleForLinkedUser(current, idpRole string) string {
	if g.roleExplicit {
		return g.role
	}
	if idpRole != "" && idpRole == current {
		return g.role
	}
	return current
}

// teamForLinkedUser applies the same rule to the team: a groups claim is authoritative,
// a team the IdP granted last time and no longer names is removed, and a locally
// assigned team is left untouched (syncTeam=false).
func (g keycloakGrant) teamForLinkedUser(currentTeam, idpTeam string) (team string, syncTeam bool) {
	if g.teamClaimed {
		return g.team, true
	}
	if g.teamHold {
		return currentTeam, false
	}
	if idpTeam != "" && idpTeam == currentTeam {
		return "", true
	}
	return currentTeam, false
}

// backchannelLogoutEvent reports whether a logout_token's `events` claim contains the
// OIDC back-channel-logout event (per the spec it must).
func backchannelLogoutEvent(claims map[string]any) bool {
	ev, ok := claims["events"].(map[string]any)
	if !ok {
		return false
	}
	_, ok = ev["http://schemas.openid.net/event/backchannel-logout"]
	return ok
}

// handleKeycloakBackchannelLogout terminates the internal sessions for a user when Keycloak
// ends their SSO session and POSTs a (RS256-signed) logout_token. Verified against JWKS;
// the subject is mapped to an internal user and all their sessions are revoked.
// POST /auth/keycloak/backchannel-logout  (form: logout_token=<jwt>)
func (s *Server) handleKeycloakBackchannelLogout(w http.ResponseWriter, r *http.Request) {
	if !s.keycloakConfig().Enabled {
		writeOpenAIError(w, http.StatusNotFound, "SSO is not enabled", "invalid_request_error", "sso_disabled")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	logoutToken := ""
	var parseErr error
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type"))), "application/json") {
		var body struct {
			LogoutToken string `json:"logout_token"`
		}
		parseErr = json.NewDecoder(r.Body).Decode(&body)
		logoutToken = strings.TrimSpace(body.LogoutToken)
	} else {
		parseErr = r.ParseForm()
		logoutToken = strings.TrimSpace(r.PostForm.Get("logout_token"))
	}
	if parseErr != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(parseErr, &tooLarge) {
			writeOpenAIError(w, http.StatusRequestEntityTooLarge, "logout request body is too large", "invalid_request_error", "body_too_large")
		} else {
			writeOpenAIError(w, http.StatusBadRequest, "invalid logout request body", "invalid_request_error", "invalid_body")
		}
		return
	}
	if logoutToken == "" {
		writeOpenAIError(w, http.StatusBadRequest, "missing logout_token", "invalid_request_error", "missing_token")
		return
	}
	disc, err := keycloakDiscover(r.Context(), s.keycloakConfig().IssuerURL)
	if err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "discovery failed", "server_error", "discovery_failed")
		return
	}
	claims, err := s.keycloakVerifyJWT(r.Context(), disc, logoutToken)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "logout_token verification failed: "+err.Error(), "invalid_request_error", "invalid_token")
		return
	}
	// A logout token is intended for this RP only when its aud explicitly contains
	// our client ID. azp is not an audience grant and must never substitute for it.
	if !audienceMatches(claims["aud"], s.keycloakConfig().ClientID) {
		writeOpenAIError(w, http.StatusBadRequest, "logout_token audience mismatch", "invalid_request_error", "invalid_token")
		return
	}
	if !backchannelLogoutEvent(claims) {
		writeOpenAIError(w, http.StatusBadRequest, "logout_token missing back-channel-logout event", "invalid_request_error", "invalid_token")
		return
	}
	// Per the OIDC back-channel spec the logout_token carries sub and/or sid.
	sub := strClaim(claims, "sub")
	sid := strClaim(claims, "sid")
	if sub == "" && sid == "" {
		writeOpenAIError(w, http.StatusBadRequest, "logout_token missing sub and sid", "invalid_request_error", "invalid_token")
		return
	}
	if sid != "" {
		// Targeted: revoke only the session(s) linked to this Keycloak sid.
		users, err := s.db.RevokeAuthSessionsByKeycloakSID(r.Context(), sid)
		if err != nil {
			writeOpenAIError(w, http.StatusServiceUnavailable, "logout revocation failed", "server_error", "logout_retry")
			return
		}
		if len(users) > 0 {
			s.auditAuthEvent(r.Context(), "sso_backchannel_logout", users[0], "", "", "keycloak sid="+sid+" sub="+sub)
		}
	} else if id, found, err := s.db.AuthIdentityBySubject(r.Context(), "keycloak", s.keycloakConfig().IssuerURL, sub); err != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "logout identity lookup failed", "server_error", "logout_retry")
		return
	} else if found {
		// No sid → log out every session for the subject.
		if err := s.db.RevokeAuthSessionsForUser(r.Context(), id.UserID); err != nil {
			writeOpenAIError(w, http.StatusServiceUnavailable, "logout revocation failed", "server_error", "logout_retry")
			return
		}
		s.auditAuthEvent(r.Context(), "sso_backchannel_logout", id.UserID, "", "", "keycloak sub="+sub)
	}
	w.WriteHeader(http.StatusOK)
}

// handleKeycloakFrontchannelLogout handles OIDC front-channel logout: the OP renders this URL
// in a hidden iframe when the user logs out elsewhere. We validate the issuer and revoke the
// internal session(s) linked to the supplied sid. No body/token is sent, so sid is the only
// reliable handle. GET /auth/keycloak/frontchannel-logout?iss=<issuer>&sid=<session_id>
func (s *Server) handleKeycloakFrontchannelLogout(w http.ResponseWriter, r *http.Request) {
	if !s.keycloakConfig().Enabled {
		writeOpenAIError(w, http.StatusNotFound, "SSO is not enabled", "invalid_request_error", "sso_disabled")
		return
	}
	// Front-channel logout responses must not be cached.
	w.Header().Set("Cache-Control", "no-store")
	iss := r.URL.Query().Get("iss")
	sid := strings.TrimSpace(r.URL.Query().Get("sid"))
	// When iss is provided it must match our configured issuer (spec recommends validating it).
	if iss != "" && iss != s.keycloakConfig().IssuerURL {
		writeOpenAIError(w, http.StatusBadRequest, "issuer mismatch", "invalid_request_error", "bad_issuer")
		return
	}
	if sid != "" {
		users, err := s.db.RevokeAuthSessionsByKeycloakSID(r.Context(), sid)
		if err != nil {
			writeOpenAIError(w, http.StatusServiceUnavailable, "logout revocation failed", "server_error", "logout_retry")
			return
		}
		if len(users) > 0 {
			s.auditAuthEvent(r.Context(), "sso_frontchannel_logout", users[0], "", "", "keycloak sid="+sid)
		}
	}
	// Return a minimal page (the OP loads this in an iframe).
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("<!doctype html><title>logout</title>"))
}

// handleKeycloakLogout clears the internal session and returns the Keycloak end-session URL
// so the SPA can complete RP-initiated logout. POST /auth/keycloak/logout {refresh_token}
func (s *Server) handleKeycloakLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	var p struct {
		RefreshToken string `json:"refresh_token"`
		IDTokenHint  string `json:"id_token_hint"`
		ReturnTo     string `json:"return_to"`
	}
	if err := decodeKeycloakJSONBody(w, r, &p, true); err != nil {
		writeKeycloakJSONBodyError(w, err, "logout request")
		return
	}
	// Local logout: revoke the entire internal session. Either a valid bearer or a
	// refresh token can identify it; session revocation also invalidates every refresh
	// token in the same transaction.
	claims, claimsOK := s.currentAccessClaims(r)
	if claimsOK && claims.SessionID != "" {
		if err := s.db.RevokeAuthSession(r.Context(), claims.SessionID); err != nil {
			writeOpenAIError(w, http.StatusServiceUnavailable, "internal session logout failed", "server_error", "logout_retry")
			return
		}
	}
	if strings.TrimSpace(p.RefreshToken) != "" {
		rec, found, err := s.db.RefreshTokenByHash(r.Context(), hashProxyKey(p.RefreshToken))
		if err != nil {
			writeOpenAIError(w, http.StatusServiceUnavailable, "internal session lookup failed", "server_error", "logout_retry")
			return
		}
		if found && (!claimsOK || rec.SessionID != claims.SessionID) {
			if err := s.db.RevokeAuthSession(r.Context(), rec.SessionID); err != nil {
				writeOpenAIError(w, http.StatusServiceUnavailable, "internal session logout failed", "server_error", "logout_retry")
				return
			}
		}
	}
	if claimsOK {
		s.auditAuthEvent(r.Context(), "sso_logout", claims.Subject, "", claims.TeamID, "keycloak")
	}
	endSession := ""
	if disc, err := keycloakDiscover(r.Context(), s.keycloakConfig().IssuerURL); err == nil && disc.EndSessionEndpoint != "" {
		q := url.Values{}
		q.Set("client_id", s.keycloakConfig().ClientID)
		if p.IDTokenHint != "" {
			q.Set("id_token_hint", p.IDTokenHint)
		}
		if s.keycloakConfig().RedirectURI != "" {
			// post-logout lands back on the admin login.
			base := s.keycloakConfig().RedirectURI
			if i := strings.Index(base, "/auth/keycloak/callback"); i >= 0 {
				returnTo := "/admin"
				if target, ok := safeAuthReturnTo(p.ReturnTo); ok {
					returnTo = target
				}
				base = base[:i] + returnTo
			}
			q.Set("post_logout_redirect_uri", base)
		}
		endSession = disc.EndSessionEndpoint + "?" + q.Encode()
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "logged_out", "end_session_url": endSession})
}

// handleKeycloakConfig returns the (non-secret) Keycloak config for the admin SSO screen.
// GET /admin/sso/keycloak/config
func (s *Server) handleKeycloakConfig(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	rec, dbBacked, err := s.storedKeycloakConfig(r.Context())
	if err != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "failed to load stored SSO config", "server_error", "sso_config_unavailable")
		return
	}
	source := "env"
	kc := s.cfg.Keycloak
	secretSet := kc.ClientSecret != ""
	updatedAt, updatedBy := "", ""
	if dbBacked {
		kc = keycloakStoredFields(rec)
		secretSet = rec.ClientSecretEnc != ""
		source = "db"
		updatedAt, updatedBy = rec.UpdatedAt, rec.UpdatedBy
	}
	if !s.cfg.Auth.Enabled {
		kc.Enabled = false
	}
	roleMap := kc.RoleMap
	if len(roleMap) == 0 {
		roleMap = keycloakRoleMap
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":           kc.Enabled,
		"issuer_url":        kc.IssuerURL,
		"client_id":         kc.ClientID,
		"client_secret_set": secretSet,
		"redirect_uri":      kc.RedirectURI,
		"scopes":            kc.Scopes,
		"default_role":      kc.DefaultRole,
		"role_claim":        kc.RoleClaim,
		"group_claim":       kc.GroupClaim,
		"allow_local_login": kc.AllowLocalLogin,
		"auto_login":        kc.AutoLogin,
		"role_map":          roleMap,
		"role_map_default":  keycloakRoleMap,
		"role_map_custom":   len(kc.RoleMap) > 0,
		"source":            source, // "db" = admin override (secret AES-GCM at rest), "env" = SSO_KEYCLOAK_*
		"db_backed":         dbBacked,
		"updated_at":        updatedAt,
		"updated_by":        updatedBy,
		"version":           rec.Version,
		"note":              "source=db이면 관리자 화면 설정이 우선 적용되며 client secret은 AES-GCM으로 암호화 저장됩니다. db 설정이 없으면 환경변수(SSO_KEYCLOAK_*)가 사용됩니다.",

		// Department attribute → team override ("" = off).
		"department_claim":        kc.DepartmentClaim,
		"department_create_teams": kc.DepartmentCreateTeams,
		// Use the email claim without email_verified=true (in-house directories).
		"trust_email": kc.TrustEmail,
	})
}

// handleKeycloakConfigSave persists a DB-backed Keycloak provider override. The client secret
// is encrypted at rest (AES-GCM) and never echoed back. An omitted client_secret keeps the
// stored one (so admins can edit other fields without re-entering it); an explicit empty string
// clears it. PUT/POST /admin/sso/keycloak/config
func (s *Server) handleKeycloakConfigSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		w.Header().Set("Allow", "PUT, POST")
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	var p struct {
		Enabled         bool              `json:"enabled"`
		IssuerURL       string            `json:"issuer_url"`
		ClientID        string            `json:"client_id"`
		ClientSecret    *string           `json:"client_secret"` // nil/omitted = keep existing; "" = clear
		RedirectURI     string            `json:"redirect_uri"`
		Scopes          []string          `json:"scopes"`
		DefaultRole     string            `json:"default_role"`
		RoleClaim       string            `json:"role_claim"`
		GroupClaim      string            `json:"group_claim"`
		AllowLocalLogin bool              `json:"allow_local_login"`
		AutoLogin       bool              `json:"auto_login"`
		RoleMap         map[string]string `json:"role_map"` // nil/omitted = keep existing; {} = reset to defaults
		ExpectedVersion *int              `json:"expected_version"`
		// nil/omitted = keep the stored value (or the effective one on the first save).
		DepartmentClaim       *string `json:"department_claim"`
		DepartmentCreateTeams *bool   `json:"department_create_teams"`
		TrustEmail            *bool   `json:"trust_email"`
	}
	if err := decodeKeycloakJSONBody(w, r, &p, false); err != nil {
		writeKeycloakJSONBodyError(w, err, "SSO config request")
		return
	}
	p.IssuerURL = strings.TrimSpace(p.IssuerURL)
	p.ClientID = strings.TrimSpace(p.ClientID)
	p.RedirectURI = strings.TrimSpace(p.RedirectURI)
	// Validation: when enabling, issuer must be an absolute URL and client id present.
	if p.Enabled {
		if !s.cfg.Auth.Enabled || strings.TrimSpace(s.cfg.Auth.JWTSecret) == "" {
			writeOpenAIError(w, http.StatusConflict, "AUTH_ENABLED=true and AUTH_JWT_SECRET are required before enabling SSO", "invalid_request_error", "auth_required_for_sso")
			return
		}
		if !strings.HasPrefix(p.IssuerURL, "https://") && !strings.HasPrefix(p.IssuerURL, "http://") {
			writeOpenAIError(w, http.StatusBadRequest, "issuer_url must be an absolute http(s) URL", "invalid_request_error", "bad_issuer")
			return
		}
		if p.ClientID == "" {
			writeOpenAIError(w, http.StatusBadRequest, "client_id is required when enabling SSO", "invalid_request_error", "bad_client_id")
			return
		}
		if !strings.HasPrefix(p.RedirectURI, "http://") && !strings.HasPrefix(p.RedirectURI, "https://") {
			writeOpenAIError(w, http.StatusBadRequest, "redirect_uri must be an absolute http(s) URL", "invalid_request_error", "bad_redirect")
			return
		}
	}

	prev, found, err := s.storedKeycloakConfig(r.Context())
	if err != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "failed to load current SSO config", "server_error", "sso_config_unavailable")
		return
	}
	if p.ExpectedVersion != nil {
		currentVersion := 0
		if found {
			currentVersion = prev.Version
		}
		if *p.ExpectedVersion != currentVersion {
			writeOpenAIError(w, http.StatusConflict, "SSO config changed concurrently; reload before saving", "conflict_error", "sso_config_conflict")
			return
		}
	}
	rec := store.SSOProviderConfig{
		Provider:        "keycloak",
		Enabled:         p.Enabled,
		IssuerURL:       p.IssuerURL,
		ClientID:        p.ClientID,
		RedirectURI:     p.RedirectURI,
		Scopes:          p.Scopes,
		DefaultRole:     strings.TrimSpace(p.DefaultRole),
		RoleClaim:       strings.TrimSpace(p.RoleClaim),
		GroupClaim:      strings.TrimSpace(p.GroupClaim),
		AllowLocalLogin: p.AllowLocalLogin,
		AutoLogin:       p.AutoLogin,
		ClientSecretEnc: prev.ClientSecretEnc, // default: keep the existing encrypted secret
		RoleMap:         prev.RoleMap,         // default: keep existing custom map
		Version:         prev.Version,
	}
	rec.DepartmentClaim, rec.DepartmentCreateTeams, rec.TrustEmail = prev.DepartmentClaim, prev.DepartmentCreateTeams, prev.TrustEmail
	if !found {
		current := s.keycloakConfig()
		rec.DepartmentClaim, rec.DepartmentCreateTeams, rec.TrustEmail = current.DepartmentClaim, current.DepartmentCreateTeams, current.TrustEmail
	}
	if p.DepartmentClaim != nil {
		claim := strings.TrimSpace(*p.DepartmentClaim)
		if !validKeycloakClaimPath(claim) {
			writeOpenAIError(w, http.StatusBadRequest, "department_claim must be a claim name or dotted path without spaces or control characters", "invalid_request_error", "bad_department_claim")
			return
		}
		rec.DepartmentClaim = claim
	}
	if p.DepartmentCreateTeams != nil {
		rec.DepartmentCreateTeams = *p.DepartmentCreateTeams
	}
	if p.TrustEmail != nil {
		rec.TrustEmail = *p.TrustEmail
	}
	// role_map: nil/omitted → keep existing; non-nil (incl. {}) → replace (empty resets to defaults).
	if p.RoleMap != nil {
		cleaned := map[string]string{}
		for k, v := range p.RoleMap {
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if k == "" || v == "" {
				continue
			}
			if !s.effectiveValidRole(r.Context(), v) {
				writeOpenAIError(w, http.StatusBadRequest, "role_map target is not a valid internal role: "+v, "invalid_request_error", "bad_role")
				return
			}
			cleaned[k] = v
		}
		rec.RoleMap = cleaned
	}
	if p.ClientSecret != nil {
		sec := strings.TrimSpace(*p.ClientSecret)
		if sec == "" {
			rec.ClientSecretEnc = "" // explicit clear
		} else {
			enc, err := s.secrets.Load().Encrypt(sec)
			if err != nil {
				writeOpenAIError(w, http.StatusInternalServerError, "failed to encrypt client secret", "server_error", "encrypt_failed")
				return
			}
			rec.ClientSecretEnc = enc
		}
	}
	if claims, ok := s.currentAccessClaims(r); ok {
		rec.UpdatedBy = claims.Email
	}
	if err := s.db.SaveSSOProviderConfig(r.Context(), rec); err != nil {
		if errors.Is(err, store.ErrSSOConfigConflict) {
			writeOpenAIError(w, http.StatusConflict, "SSO config changed concurrently; reload before saving", "conflict_error", "sso_config_conflict")
			return
		}
		writeOpenAIError(w, http.StatusInternalServerError, "failed to save SSO config: "+err.Error(), "server_error", "save_failed")
		return
	}
	if err := s.reloadKeycloakConfig(r.Context()); err != nil {
		s.auditCommittedKeycloakConfig(r, rec, true)
		writeOpenAIError(w, http.StatusInternalServerError, "SSO config was saved but could not be activated", "server_error", "sso_reload_failed")
		return
	}
	s.auditCommittedKeycloakConfig(r, rec, false)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) auditCommittedKeycloakConfig(r *http.Request, rec store.SSOProviderConfig, reloadPending bool) {
	// Keep the existing actor/event policy without retaining issuer URL details or
	// credentials. This best-effort post-commit audit survives a client disconnect.
	auditRequest, cancel := committedSettingAuditRequest(r)
	defer cancel()
	detail := "keycloak enabled=" + boolStr(rec.Enabled) + " trust_email=" + boolStr(rec.TrustEmail)
	if reloadPending {
		detail += " reload_pending=true"
	}
	s.auditAuthEvent(auditRequest.Context(), "sso_config_updated", rec.UpdatedBy, "", "", detail)
}

// handleKeycloakTest diagnoses the Keycloak connection: discovery reachability, endpoints,
// and JWKS key count. Admin-only. POST /admin/sso/keycloak/test
func (s *Server) handleKeycloakTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	if !s.keycloakConfig().Enabled {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "SSO_KEYCLOAK_ENABLED=false"})
		return
	}
	if strings.TrimSpace(s.keycloakConfig().IssuerURL) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "issuer URL is empty"})
		return
	}
	disc, err := keycloakDiscover(r.Context(), s.keycloakConfig().IssuerURL)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "stage": "discovery", "reason": err.Error()})
		return
	}
	var set jwkSet
	keyCount := 0
	if e := oidcGetJSON(r.Context(), disc.JWKSURI, &set); e == nil {
		for _, k := range set.Keys {
			if k.Kty == "RSA" {
				keyCount++
			}
		}
	} else {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "stage": "jwks", "reason": e.Error(), "discovery": disc})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "issuer": disc.Issuer,
		"authorization_endpoint": disc.AuthorizationEndpoint,
		"token_endpoint":         disc.TokenEndpoint,
		"jwks_uri":               disc.JWKSURI,
		"end_session_endpoint":   disc.EndSessionEndpoint,
		"rsa_signing_keys":       keyCount,
	})
}

func strClaim(claims map[string]any, key string) string {
	if v, ok := claims[key].(string); ok {
		return v
	}
	return ""
}
