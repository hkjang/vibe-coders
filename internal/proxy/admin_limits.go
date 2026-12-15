package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"vibe-coders/internal/store"
)

// Limit administration: spend limits and rate limits per user and per API key
// (docs/ADMIN_GUIDE.md, "한도 관리").
//
//	GET  /admin/limits/users        page of users with their effective limits and usage
//	GET  /admin/limits/keys         page of keys, the same per key
//	GET  /admin/limits/users/{id}   one user, with the editable state and its revision
//	PUT  /admin/limits/users/{id}   change one user's quotas and rate override
//	GET  /admin/limits/keys/{id}    one key
//	PUT  /admin/limits/keys/{id}    change one key's quotas, rate override and per-request ceiling
//	POST /admin/limits/bulk         preview (dry_run) or apply one change to many users or keys
//	GET  /admin/limits/defaults     the global defaults every user and key inherits
//	PUT  /admin/limits/defaults     change them
//	GET  /admin/limits/live         who is using the gateway right now (admin_limits_live.go)
//
// Spend limits are quota rows of scope user/api_key (one per period), so checkQuotas
// enforces them and quotaUsage measures them; rate overrides are rate_limit_overrides
// rows (rate_limit_overrides.go). A team admin sees and changes only the users and keys
// of its own team: anything else is 404, as if it did not exist.

const (
	limitsAdminPrefix = "/admin/limits/"
	// limitsBulkMax is the most targets one bulk change may name.
	limitsBulkMax = 500
	// Upper bounds of the values an administrator may set. They are far above any real
	// limit and exist so that a typo cannot store a number that overflows later sums.
	limitsMaxTokens = int64(1_000_000_000_000_000)
	limitsMaxKRW    = 1_000_000_000_000.0
	limitsMaxRPM    = 10_000_000
	limitsMaxTPM    = 10_000_000_000
	limitsPageMax   = 100
)

// teamAdminLimitsPath reports whether a team admin may write to a limits path: the user
// and key changes and the bulk change, which the handlers narrow to its own team. The
// global defaults stay with full administrators.
func teamAdminLimitsPath(path string) bool {
	return strings.HasPrefix(path, limitsAdminPrefix+"users") || strings.HasPrefix(path, limitsAdminPrefix+"keys") ||
		path == limitsAdminPrefix+"bulk"
}

func (s *Server) handleAdminLimits(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.authorizeAdmin(r) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && s.adminCanRead(r) {
			writeOpenAIError(w, http.StatusForbidden, "this administrator may read limits but not change them", "permission_error", "admin_write_required")
			return
		}
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, limitsAdminPrefix)
	parts := strings.Split(rest, "/")
	switch {
	case rest == "users" || rest == "keys":
		if !limitsMethod(w, r, http.MethodGet) {
			return
		}
		if rest == "users" {
			s.handleLimitUsersPage(w, r)
		} else {
			s.handleLimitKeysPage(w, r)
		}
	case len(parts) == 2 && (parts[0] == "users" || parts[0] == "keys") && parts[1] != "":
		if !limitsMethod(w, r, http.MethodGet, http.MethodPut) {
			return
		}
		scope := "user"
		if parts[0] == "keys" {
			scope = "api_key"
		}
		s.handleLimitTarget(w, r, scope, parts[1])
	case rest == "bulk":
		if !limitsMethod(w, r, http.MethodPost) {
			return
		}
		s.handleLimitBulk(w, r)
	case rest == "live":
		if !limitsMethod(w, r, http.MethodGet) {
			return
		}
		s.handleLimitLive(w, r)
	case rest == "defaults":
		if !limitsMethod(w, r, http.MethodGet, http.MethodPut) {
			return
		}
		s.handleLimitDefaults(w, r)
	default:
		writeOpenAIError(w, http.StatusNotFound, "not found", "invalid_request_error", "not_found")
	}
}

func limitsMethod(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	for _, m := range methods {
		if r.Method == m {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
	return false
}

// adminCanRead reports whether the caller is an administrator who may read but was
// refused a write, which is a 403 rather than the 401 of an unknown caller.
func (s *Server) adminCanRead(r *http.Request) bool {
	if s.cfg.Auth.Enabled {
		claims, ok := s.verifyAccessToken(r.Context(), bearerToken(r.Header.Get("Authorization")))
		return ok && hasScope(claims.Scopes, "admin:read")
	}
	token := bearerToken(r.Header.Get("Authorization"))
	return token != "" && s.cfg.Auth.AdminReadonlyToken != "" && secureTokenEqual(token, s.cfg.Auth.AdminReadonlyToken)
}

// limitsTeamScope is the caller's team authority: nil for an unrestricted administrator,
// otherwise the team id and the identities (id and name) keys of that team are stored
// under. A team admin whose team cannot be resolved sees nothing.
type limitsTeamScope struct {
	teamID     string
	identities []string
	// none is a team admin whose team cannot be resolved: it sees nothing.
	none bool
}

func (s *Server) limitsScope(r *http.Request) (*limitsTeamScope, error) {
	identities, scoped, err := requestTeamScopeForCallerChecked(s, r)
	if err != nil {
		return nil, err
	}
	if !scoped {
		return nil, nil
	}
	claims, _ := s.currentAccessClaims(r)
	if len(identities) == 0 || strings.TrimSpace(claims.TeamID) == "" {
		// A team admin without a resolvable team sees nothing. An empty team id must
		// not match the users that belong to no team.
		return &limitsTeamScope{none: true, identities: []string{}}, nil
	}
	return &limitsTeamScope{teamID: claims.TeamID, identities: identities}, nil
}

// applyToUsers narrows a user page query to the caller's team.
func (sc *limitsTeamScope) applyToUsers(q *store.LimitUserQuery) {
	if sc == nil {
		return
	}
	q.ScopeTeam, q.ScopeNone = &sc.teamID, sc.none
}

func (sc *limitsTeamScope) allowsKeyTeam(team string) bool {
	return sc == nil || (team != "" && containsString(sc.identities, team))
}

// visibleKeys narrows a user's keys to those of the caller's team.
func (sc *limitsTeamScope) visibleKeys(keys []store.LimitUserKey) []store.LimitUserKey {
	if sc == nil {
		return keys
	}
	out := []store.LimitUserKey{}
	for _, k := range keys {
		if sc.allowsKeyTeam(k.Team) {
			out = append(out, k)
		}
	}
	return out
}

// ── Views ───────────────────────────────────────────────────────────────────

// limitQuotaView is one quota that applies to a row, measured as enforcement measures it.
type limitQuotaView struct {
	ID          string  `json:"id"`
	Scope       string  `json:"scope"`
	ScopeValue  string  `json:"scope_value"`
	ScopeLabel  string  `json:"scope_label"`
	Period      string  `json:"period"`
	LimitTokens int64   `json:"limit_tokens"`
	LimitKRW    float64 `json:"limit_krw"`
	UsedTokens  int64   `json:"used_tokens"`
	UsedKRW     float64 `json:"used_krw"`
	Ratio       float64 `json:"ratio"`
	ResetsAt    string  `json:"resets_at"`
	// Own is true for the row's own quota (the one its form edits) and false for one it
	// inherits: the global quotas, its team's, and for a key its user's.
	Own bool `json:"own"`
}

type limitRateOverrideView struct {
	RPM       *int   `json:"rpm"`
	TPM       *int   `json:"tpm"`
	Note      string `json:"note"`
	UpdatedBy string `json:"updated_by"`
	UpdatedAt string `json:"updated_at"`
}

// limitRateView is a row's rate limit. RPM/TPM are what one key is limited to (0 =
// unlimited) and where that comes from; UserRPM/UserTPM cap all the user's keys together.
type limitRateView struct {
	RPM       int    `json:"rpm"`
	TPM       int    `json:"tpm"`
	RPMSource string `json:"rpm_source"`
	TPMSource string `json:"tpm_source"`
	UserRPM   int    `json:"user_rpm"`
	UserTPM   int    `json:"user_tpm"`
	// InheritedRPM/TPM are what the row would be limited to without its own override:
	// the global default for a user, the user's override or the default for a key.
	InheritedRPM int                    `json:"inherited_rpm"`
	InheritedTPM int                    `json:"inherited_tpm"`
	Override     *limitRateOverrideView `json:"override"`
	CurrentRPM   int64                  `json:"current_rpm"`
	CurrentTPM   int64                  `json:"current_tpm"`
	Throttled24h int64                  `json:"throttled_24h"`
}

type limitUserInfo struct {
	ID       string `json:"id"`
	Email    string `json:"email"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	Status   string `json:"status"`
	TeamID   string `json:"team_id"`
	TeamName string `json:"team_name"`
}

type limitKeyInfo struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Prefix         string   `json:"prefix"`
	Status         string   `json:"status"`
	Owner          string   `json:"owner"`
	Team           string   `json:"team"`
	TeamName       string   `json:"team_name"`
	UserID         string   `json:"user_id"`
	UserEmail      string   `json:"user_email"`
	UserName       string   `json:"user_name"`
	BudgetLimitKRW float64  `json:"budget_limit_krw"`
	AllowedModels  []string `json:"allowed_models"`
	DeniedModels   []string `json:"denied_models"`
	ExpiresAt      string   `json:"expires_at"`
	CreatedAt      string   `json:"created_at"`
}

type limitUserRowView struct {
	User          limitUserInfo    `json:"user"`
	KeyCount      int64            `json:"key_count"`
	MonthSpendKRW float64          `json:"month_spend_krw"`
	Quotas        []limitQuotaView `json:"quotas"`
	// SpendRatio is the highest ratio of the quotas above; null when none applies.
	SpendRatio *float64      `json:"spend_ratio"`
	RateLimit  limitRateView `json:"rate_limit"`
}

type limitKeyRowView struct {
	Key           limitKeyInfo     `json:"key"`
	MonthSpendKRW float64          `json:"month_spend_krw"`
	Quotas        []limitQuotaView `json:"quotas"`
	SpendRatio    *float64         `json:"spend_ratio"`
	RateLimit     limitRateView    `json:"rate_limit"`
}

// limitQuotaValueView is one period of the editable state; null means no quota.
type limitQuotaValueView struct {
	LimitTokens int64   `json:"limit_tokens"`
	LimitKRW    float64 `json:"limit_krw"`
	Enabled     bool    `json:"enabled"`
}

// limitOwnView is what the edit form shows and sends back: the target's own settings.
type limitOwnView struct {
	Daily          *limitQuotaValueView   `json:"daily"`
	Monthly        *limitQuotaValueView   `json:"monthly"`
	RateOverride   *limitRateOverrideView `json:"rate_override"`
	BudgetLimitKRW *float64               `json:"budget_limit_krw,omitempty"`
}

func limitOwn(state store.LimitTargetState) limitOwnView {
	own := limitOwnView{BudgetLimitKRW: state.BudgetLimitKRW}
	for _, q := range state.Quotas {
		v := &limitQuotaValueView{LimitTokens: q.TokenLimit, LimitKRW: q.KRWLimit, Enabled: q.Enabled}
		switch {
		case q.Period == "daily" && own.Daily == nil:
			own.Daily = v
		case q.Period == "monthly" && own.Monthly == nil:
			own.Monthly = v
		}
	}
	own.RateOverride = limitOverrideView(state.RateOverride)
	return own
}

func limitOverrideView(o *store.RateLimitOverride) *limitRateOverrideView {
	if o == nil {
		return nil
	}
	updated := ""
	if !o.UpdatedAt.IsZero() {
		updated = o.UpdatedAt.UTC().Format(time.RFC3339)
	}
	return &limitRateOverrideView{RPM: o.RPM, TPM: o.TPM, Note: o.Note, UpdatedBy: o.UpdatedBy, UpdatedAt: updated}
}

func limitOverrideFromSet(v rateOverrideValues, ok bool) *limitRateOverrideView {
	if !ok {
		return nil
	}
	return &limitRateOverrideView{RPM: v.rpm, TPM: v.tpm}
}

// limitMeasure measures quotas for one response, measuring each quota once even when it
// applies to several rows (the global quotas apply to all of them).
type limitMeasure struct {
	s        *Server
	ctx      context.Context
	now      time.Time
	reserved map[string]map[string]store.ReservedTotals
	usage    map[string]quotaUsageSnapshot
	labels   map[string]string
	// team is the caller's team authority; inherited team quotas of other teams are
	// left out of what a team admin is shown.
	team *limitsTeamScope
}

func (s *Server) newLimitMeasure(ctx context.Context, r *http.Request) *limitMeasure {
	now := time.Now()
	return &limitMeasure{s: s, ctx: ctx, now: now, reserved: s.liveQuotaReservations(ctx, now),
		usage: map[string]quotaUsageSnapshot{}, labels: s.teamNameByID(r)}
}

func (m *limitMeasure) quotas(scope, value, label string, own bool) ([]limitQuotaView, error) {
	if value == "" {
		return nil, nil
	}
	quotas, err := m.s.db.ActiveQuotasFor(m.ctx, scope, value)
	if err != nil {
		return nil, err
	}
	out := make([]limitQuotaView, 0, len(quotas))
	for _, q := range quotas {
		usage, ok := m.usage[q.ID]
		if !ok {
			usage, err = m.s.quotaUsage(m.ctx, q, m.now, m.reserved)
			if err != nil {
				return nil, err
			}
			m.usage[q.ID] = usage
		}
		ratio := 0.0
		if q.TokenLimit > 0 {
			ratio = float64(usage.Tokens) / float64(q.TokenLimit)
		}
		if q.KRWLimit > 0 {
			ratio = math.Max(ratio, usage.CostKRW/q.KRWLimit)
		}
		out = append(out, limitQuotaView{
			ID: q.ID, Scope: q.Scope, ScopeValue: q.ScopeValue, ScopeLabel: label, Period: q.Period,
			LimitTokens: q.TokenLimit, LimitKRW: q.KRWLimit, UsedTokens: usage.Tokens, UsedKRW: consoleKRW(usage.CostKRW),
			Ratio: consoleRatio(ratio), ResetsAt: usage.PeriodEnd.Format(time.RFC3339), Own: own,
		})
	}
	return out, nil
}

func (m *limitMeasure) teamLabel(team string) string {
	if name := m.labels[team]; name != "" {
		return name
	}
	return team
}

func (m *limitMeasure) monthSpend(scope, value string) (float64, error) {
	start, _ := periodBounds("monthly", m.now)
	_, cost, _, err := m.s.db.UsageForPeriod(m.ctx, store.UsageFilter{Scope: scope, ScopeValue: value, Since: start})
	return consoleKRW(cost), err
}

func spendRatio(quotas []limitQuotaView) *float64 {
	if len(quotas) == 0 {
		return nil
	}
	best := 0.0
	for _, q := range quotas {
		best = math.Max(best, q.Ratio)
	}
	return &best
}

// userRow builds one user's row. keys are the user's keys (revoked ones left out).
func (m *limitMeasure) userRow(u store.AuthAccount, keys []store.LimitUserKey, throttled int64) (limitUserRowView, error) {
	row := limitUserRowView{
		User:     limitUserInfo{ID: u.ID, Email: u.Email, Name: u.Name, Role: u.Role, Status: u.Status, TeamID: u.TeamID, TeamName: u.TeamName},
		KeyCount: int64(len(keys)), Quotas: []limitQuotaView{},
	}
	own, err := m.quotas("user", u.ID, firstNonEmpty(u.Email, u.ID), true)
	if err != nil {
		return row, err
	}
	row.Quotas = append(row.Quotas, own...)
	teams := []string{}
	for _, k := range keys {
		if k.Team != "" && !containsString(teams, k.Team) {
			teams = append(teams, k.Team)
		}
	}
	for _, team := range teams {
		if !m.team.allowsKeyTeam(team) {
			continue
		}
		inherited, err := m.quotas("team", team, m.teamLabel(team), false)
		if err != nil {
			return row, err
		}
		row.Quotas = append(row.Quotas, inherited...)
	}
	global, err := m.quotas("global", "*", "global", false)
	if err != nil {
		return row, err
	}
	row.Quotas = append(row.Quotas, global...)
	row.SpendRatio = spendRatio(row.Quotas)
	if row.MonthSpendKRW, err = m.monthSpend("user", u.ID); err != nil {
		return row, err
	}
	eff := m.s.effectiveRateLimit("", u.ID)
	override, ok := m.s.userRateOverride(u.ID)
	lim := m.s.limitsConf()
	row.RateLimit = limitRateView{
		RPM: eff.KeyRPM, TPM: eff.KeyTPM, RPMSource: eff.KeyRPMSource, TPMSource: eff.KeyTPMSource,
		UserRPM: eff.UserRPM, UserTPM: eff.UserTPM, InheritedRPM: max(lim.KeyRPM, 0), InheritedTPM: max(lim.KeyTPM, 0),
		Override: limitOverrideFromSet(override, ok), Throttled24h: throttled,
	}
	// What this instance counts right now: the user's shared bucket when an override caps
	// it, otherwise the sum of the user's keys.
	nowSec := m.now.Unix()
	if eff.userOn() {
		row.RateLimit.CurrentRPM, row.RateLimit.CurrentTPM = m.s.keyLimiter.current(userRateBucket(u.ID), nowSec)
	} else if m.s.rateLimiterInUse() {
		for _, k := range keys {
			reqs, toks := m.s.keyLimiter.current(k.ID, nowSec)
			row.RateLimit.CurrentRPM += reqs
			row.RateLimit.CurrentTPM += toks
		}
	}
	return row, nil
}

// keyRow builds one key's row.
func (m *limitMeasure) keyRow(k store.LimitKeyRow) (limitKeyRowView, error) {
	row := limitKeyRowView{
		Key: limitKeyInfo{
			ID: k.ID, Name: k.Name, Prefix: consoleKeyPrefix(k.ID), Status: k.Status, Owner: k.Owner, Team: k.Team,
			TeamName: m.teamLabel(k.Team), UserID: k.UserID, UserEmail: k.UserEmail, UserName: k.UserName,
			BudgetLimitKRW: k.BudgetLimitKRW, AllowedModels: nonNilStrings(k.AllowedModels), DeniedModels: nonNilStrings(k.DeniedModels),
			ExpiresAt: k.ExpiresAt, CreatedAt: k.CreatedAt,
		},
		Quotas: []limitQuotaView{},
	}
	if k.Team == "" {
		row.Key.TeamName = ""
	}
	own, err := m.quotas("api_key", k.ID, firstNonEmpty(k.Name, k.ID), true)
	if err != nil {
		return row, err
	}
	row.Quotas = append(row.Quotas, own...)
	for _, scope := range []struct{ scope, value, label string }{
		{"user", k.UserID, firstNonEmpty(k.UserEmail, k.UserID)},
		{"team", k.Team, m.teamLabel(k.Team)},
		{"global", "*", "global"},
	} {
		inherited, err := m.quotas(scope.scope, scope.value, scope.label, false)
		if err != nil {
			return row, err
		}
		row.Quotas = append(row.Quotas, inherited...)
	}
	row.SpendRatio = spendRatio(row.Quotas)
	if row.MonthSpendKRW, err = m.monthSpend("api_key", k.ID); err != nil {
		return row, err
	}
	eff := m.s.effectiveRateLimit(k.ID, k.UserID)
	var override *limitRateOverrideView
	if set := m.s.rateOverrides.Load(); set != nil {
		v, ok := set.byKey[k.ID]
		override = limitOverrideFromSet(v, ok)
	}
	inherited := m.s.effectiveRateLimit("", k.UserID)
	row.RateLimit = limitRateView{
		RPM: eff.KeyRPM, TPM: eff.KeyTPM, RPMSource: eff.KeyRPMSource, TPMSource: eff.KeyTPMSource,
		UserRPM: eff.UserRPM, UserTPM: eff.UserTPM, InheritedRPM: inherited.KeyRPM, InheritedTPM: inherited.KeyTPM,
		Override: override, Throttled24h: k.Throttled,
	}
	if m.s.rateLimiterInUse() {
		row.RateLimit.CurrentRPM, row.RateLimit.CurrentTPM = m.s.keyLimiter.current(k.ID, m.now.Unix())
	}
	return row, nil
}

// ── Pages ───────────────────────────────────────────────────────────────────

func limitPageParams(w http.ResponseWriter, r *http.Request, allowedSorts map[string]bool) (store.LimitPageSort, int, int, bool) {
	query := r.URL.Query()
	limit, offset := 25, 0
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > limitsPageMax {
			writeOpenAIError(w, http.StatusBadRequest, "limit must be 1-100", "invalid_request_error", "invalid_limit")
			return store.LimitPageSort{}, 0, 0, false
		}
		limit = n
	}
	if raw := query.Get("offset"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 1_000_000 {
			writeOpenAIError(w, http.StatusBadRequest, "offset must be 0-1000000", "invalid_request_error", "invalid_offset")
			return store.LimitPageSort{}, 0, 0, false
		}
		offset = n
	}
	sortField := strings.TrimSpace(query.Get("sort"))
	desc := false
	if strings.HasPrefix(sortField, "-") {
		desc, sortField = true, sortField[1:]
	}
	if sortField != "" && !allowedSorts[sortField] {
		writeOpenAIError(w, http.StatusBadRequest, "unsupported sort", "invalid_request_error", "invalid_sort")
		return store.LimitPageSort{}, 0, 0, false
	}
	return store.LimitPageSort{Field: sortField, Desc: desc}, limit, offset, true
}

func limitWindowBounds(now time.Time) (string, time.Time) {
	start, _ := periodBounds("monthly", now)
	return start.Format("2006-01-02"), now.Add(-24 * time.Hour)
}

func (s *Server) handleLimitUsersPage(w http.ResponseWriter, r *http.Request) {
	sortBy, limit, offset, ok := limitPageParams(w, r, map[string]bool{
		"email": true, "name": true, "team": true, "keys": true, "spend": true, "throttled": true, "spend_ratio": true,
	})
	if !ok {
		return
	}
	scope, err := s.limitsScope(r)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "team scope unavailable", "server_error", "team_scope_failed")
		return
	}
	query := r.URL.Query()
	monthDay, since := limitWindowBounds(time.Now())
	q := store.LimitUserQuery{Search: strings.TrimSpace(query.Get("q")), Sort: sortBy, Limit: limit, Offset: offset,
		MonthStartDay: monthDay, ThrottledSince: since}
	scope.applyToUsers(&q)
	if team := strings.TrimSpace(query.Get("team")); team != "" {
		q.Team = &team
	}
	page, err := s.db.ListLimitUsers(r.Context(), q)
	if err != nil {
		if errors.Is(err, store.ErrInvalidLimitQuery) {
			writeOpenAIError(w, http.StatusBadRequest, "invalid query", "invalid_request_error", "invalid_query")
			return
		}
		writeOpenAIError(w, http.StatusInternalServerError, "limits failed", "server_error", "limits_failed")
		return
	}
	rows, err := s.limitUserRows(r, page.Rows)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "limits failed", "server_error", "limits_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rows": rows, "total": page.Total, "limit": page.Limit, "offset": page.Offset, "defaults": s.limitRateDefaults(),
	})
}

func (s *Server) limitUserRows(r *http.Request, users []store.LimitUserRow) ([]limitUserRowView, error) {
	ids := make([]string, 0, len(users))
	for _, u := range users {
		ids = append(ids, u.ID)
	}
	keys, err := s.db.LimitKeysOfUsers(r.Context(), ids)
	if err != nil {
		return nil, err
	}
	m := s.newLimitMeasure(r.Context(), r)
	if m.team, err = s.limitsScope(r); err != nil {
		return nil, err
	}
	rows := make([]limitUserRowView, 0, len(users))
	for _, u := range users {
		row, err := m.userRow(u.AuthAccount, m.team.visibleKeys(keys[u.ID]), u.Throttled)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (s *Server) handleLimitKeysPage(w http.ResponseWriter, r *http.Request) {
	sortBy, limit, offset, ok := limitPageParams(w, r, map[string]bool{
		"name": true, "owner": true, "team": true, "created_at": true, "spend": true, "throttled": true, "spend_ratio": true, "budget": true,
	})
	if !ok {
		return
	}
	scope, err := s.limitsScope(r)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "team scope unavailable", "server_error", "team_scope_failed")
		return
	}
	query := r.URL.Query()
	monthDay, since := limitWindowBounds(time.Now())
	q := store.LimitKeyQuery{Search: strings.TrimSpace(query.Get("q")), UserID: strings.TrimSpace(query.Get("user")),
		Sort: sortBy, Limit: limit, Offset: offset, MonthStartDay: monthDay, ThrottledSince: since}
	if scope != nil {
		q.ScopeTeams = scope.identities
	}
	if team := strings.TrimSpace(query.Get("team")); team != "" {
		q.Team = &team
	}
	page, err := s.db.ListLimitKeys(r.Context(), q)
	if err != nil {
		if errors.Is(err, store.ErrInvalidLimitQuery) {
			writeOpenAIError(w, http.StatusBadRequest, "invalid query", "invalid_request_error", "invalid_query")
			return
		}
		writeOpenAIError(w, http.StatusInternalServerError, "limits failed", "server_error", "limits_failed")
		return
	}
	m := s.newLimitMeasure(r.Context(), r)
	rows := make([]limitKeyRowView, 0, len(page.Rows))
	for _, k := range page.Rows {
		row, err := m.keyRow(k)
		if err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "limits failed", "server_error", "limits_failed")
			return
		}
		rows = append(rows, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rows": rows, "total": page.Total, "limit": page.Limit, "offset": page.Offset, "defaults": s.limitRateDefaults(),
	})
}

func (s *Server) limitRateDefaults() map[string]any {
	lim := s.limitsConf()
	return map[string]any{"key_rpm": max(lim.KeyRPM, 0), "key_tpm": max(lim.KeyTPM, 0)}
}

// ── One target ──────────────────────────────────────────────────────────────

// limitTargetVisible loads one target's row, or reports it absent: missing, revoked, or
// outside a team admin's team.
func (s *Server) limitTargetRow(r *http.Request, scope, id string, team *limitsTeamScope) (any, string, bool, error) {
	monthDay, since := limitWindowBounds(time.Now())
	if scope == "user" {
		q := store.LimitUserQuery{IDs: []string{id}, Limit: 1, MonthStartDay: monthDay, ThrottledSince: since}
		team.applyToUsers(&q)
		page, err := s.db.ListLimitUsers(r.Context(), q)
		if err != nil || len(page.Rows) == 0 {
			return nil, "", false, err
		}
		rows, err := s.limitUserRows(r, page.Rows)
		if err != nil || len(rows) == 0 {
			return nil, "", false, err
		}
		return rows[0], page.Rows[0].Email, true, nil
	}
	q := store.LimitKeyQuery{IDs: []string{id}, Limit: 1, MonthStartDay: monthDay, ThrottledSince: since}
	if team != nil {
		q.ScopeTeams = team.identities
	}
	page, err := s.db.ListLimitKeys(r.Context(), q)
	if err != nil || len(page.Rows) == 0 {
		return nil, "", false, err
	}
	row, err := s.newLimitMeasure(r.Context(), r).keyRow(page.Rows[0])
	if err != nil {
		return nil, "", false, err
	}
	return row, firstNonEmpty(page.Rows[0].Name, id), true, nil
}

func (s *Server) handleLimitTarget(w http.ResponseWriter, r *http.Request, scope, id string) {
	team, err := s.limitsScope(r)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "team scope unavailable", "server_error", "team_scope_failed")
		return
	}
	if r.Method == http.MethodPut {
		row, _, found, err := s.limitTargetRow(r, scope, id, team)
		if err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "limits failed", "server_error", "limits_failed")
			return
		}
		if !found || row == nil {
			writeOpenAIError(w, http.StatusNotFound, "not found", "invalid_request_error", "limit_target_not_found")
			return
		}
		change, ok := decodeLimitChange(w, r, scope, true)
		if !ok {
			return
		}
		change.ScopeValue = id
		action := "limits." + scope + ".update"
		results, err := s.db.ApplyLimitChanges(r.Context(), []store.LimitTargetChange{change}, adminID(r), false,
			func() string { return newID("quota") },
			func(results []store.LimitChangeResult) store.AdminAuditLog {
				return store.AdminAuditLog{ID: newID("audit"), AdminID: adminID(r), Action: action,
					BeforeValue: auditJSON(results[0].Before), AfterValue: auditJSON(results[0].After)}
			}, s.limitGuardFor(team))
		if !s.limitWriteFailed(w, err) {
			return
		}
		s.limitsChanged(r, results)
		s.runAdminPostChange(r, action, auditJSON(results[0].Before), auditJSON(results[0].After), "")
	}
	row, label, found, err := s.limitTargetRow(r, scope, id, team)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "limits failed", "server_error", "limits_failed")
		return
	}
	if !found {
		writeOpenAIError(w, http.StatusNotFound, "not found", "invalid_request_error", "limit_target_not_found")
		return
	}
	state, err := s.db.LimitTargetState(r.Context(), scope, id)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "limits failed", "server_error", "limits_failed")
		return
	}
	body := map[string]any{"scope": scope, "id": id, "label": label, "row": row, "own": limitOwn(state),
		"revision": state.Revision, "defaults": s.limitRateDefaults()}
	if scope == "user" {
		keys, err := s.db.LimitKeysOfUsers(r.Context(), []string{id})
		if err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "limits failed", "server_error", "limits_failed")
			return
		}
		list := team.visibleKeys(keys[id])
		if list == nil {
			list = []store.LimitUserKey{}
		}
		body["keys"] = list
	}
	writeJSON(w, http.StatusOK, body)
}

// limitWriteFailed writes the response of a failed change and reports whether the
// change succeeded.
func (s *Server) limitWriteFailed(w http.ResponseWriter, err error) bool {
	var loosen *limitLoosenError
	switch {
	case err == nil:
		return true
	case errors.Is(err, store.ErrLimitConflict), errors.Is(err, store.ErrAdminSettingConflict):
		writeOpenAIError(w, http.StatusConflict, "limits changed since they were read; reload and review the latest values", "conflict_error", "limit_conflict")
	case errors.Is(err, store.ErrLimitTargetNotFound):
		writeOpenAIError(w, http.StatusNotFound, "not found", "invalid_request_error", "limit_target_not_found")
	case errors.As(err, &loosen):
		writeLimitLoosenError(w, loosen)
	default:
		writeOpenAIError(w, http.StatusInternalServerError, "limits could not be saved", "server_error", "limit_save_failed")
	}
	return false
}

// limitsChanged applies a committed change to this instance at once: rate overrides
// are re-read so the next request sees them (other instances follow on their next
// reload), and quotas were already invalidated by the store.
func (s *Server) limitsChanged(r *http.Request, results []store.LimitChangeResult) {
	for _, res := range results {
		if !sameOverride(res.Before.RateOverride, res.After.RateOverride) {
			if err := s.reloadRateOverrides(r.Context()); err != nil {
				// The periodic reload retries; the write itself is committed.
				slog.Warn("reload rate limit overrides after a change failed", "error", err)
			}
			return
		}
	}
}

func sameOverride(a, b *store.RateLimitOverride) bool {
	if a == nil || b == nil {
		return a == b
	}
	eq := func(x, y *int) bool { return (x == nil && y == nil) || (x != nil && y != nil && *x == *y) }
	return eq(a.RPM, b.RPM) && eq(a.TPM, b.TPM) && a.Note == b.Note && a.UpdatedAt.Equal(b.UpdatedAt)
}

// ── Change payloads ─────────────────────────────────────────────────────────

// decodeLimitChange reads a change: a JSON object whose present fields are changed and
// whose absent fields are left as they are.
//
//	{"revision": "…",                              (required on PUT of one target)
//	 "daily":   {"limit_tokens": 0, "limit_krw": 0} | null,   null or both 0 removes it
//	 "monthly": {…} | null,
//	 "rpm": {"mode": "inherit"|"unlimited"|"value", "value": 60},
//	 "tpm": {…},
//	 "budget_limit_krw": 500,                     (keys only; 0 removes the ceiling)
//	 "note": "…"}
func decodeLimitChange(w http.ResponseWriter, r *http.Request, scope string, needRevision bool) (store.LimitTargetChange, bool) {
	var raw map[string]json.RawMessage
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if err := dec.Decode(&raw); err != nil || raw == nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return store.LimitTargetChange{}, false
	}
	return parseLimitChange(w, raw, scope, needRevision)
}

func parseLimitChange(w http.ResponseWriter, raw map[string]json.RawMessage, scope string, needRevision bool) (store.LimitTargetChange, bool) {
	change := store.LimitTargetChange{Scope: scope}
	bad := func(msg, code string) (store.LimitTargetChange, bool) {
		writeOpenAIError(w, http.StatusBadRequest, msg, "invalid_request_error", code)
		return store.LimitTargetChange{}, false
	}
	allowed := map[string]bool{"revision": true, "daily": true, "monthly": true, "rpm": true, "tpm": true, "note": true, "budget_limit_krw": scope == "api_key"}
	for key := range raw {
		if !allowed[key] {
			return bad("unknown field "+strconv.Quote(key), "invalid_field")
		}
	}
	if v, ok := raw["revision"]; ok {
		if json.Unmarshal(v, &change.ExpectedRevision) != nil {
			return bad("revision must be a string", "invalid_revision")
		}
	}
	if needRevision && change.ExpectedRevision == "" {
		return bad("revision is required: read the target first and send its revision", "revision_required")
	}
	for _, period := range []struct {
		name string
		dst  **store.LimitQuotaValue
	}{{"daily", &change.Daily}, {"monthly", &change.Monthly}} {
		v, ok := raw[period.name]
		if !ok {
			continue
		}
		value := &store.LimitQuotaValue{}
		if !bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			var q struct {
				LimitTokens *float64 `json:"limit_tokens"`
				LimitKRW    *float64 `json:"limit_krw"`
			}
			d := json.NewDecoder(bytes.NewReader(v))
			d.DisallowUnknownFields()
			if d.Decode(&q) != nil {
				return bad(period.name+" must be {limit_tokens, limit_krw} or null", "invalid_quota")
			}
			if q.LimitTokens != nil {
				t := *q.LimitTokens
				if t < 0 || t != math.Trunc(t) || t > float64(limitsMaxTokens) {
					return bad(period.name+".limit_tokens must be a whole number between 0 and 10^15", "invalid_quota")
				}
				value.TokenLimit = int64(t)
			}
			if q.LimitKRW != nil {
				k := *q.LimitKRW
				if k < 0 || math.IsNaN(k) || math.IsInf(k, 0) || k > limitsMaxKRW {
					return bad(period.name+".limit_krw must be between 0 and 10^12", "invalid_quota")
				}
				value.KRWLimit = k
			}
		}
		*period.dst = value
	}
	for _, dim := range []struct {
		name    string
		maximum int64
		dst     **store.LimitRateValue
	}{{"rpm", limitsMaxRPM, &change.RPM}, {"tpm", limitsMaxTPM, &change.TPM}} {
		v, ok := raw[dim.name]
		if !ok {
			continue
		}
		var rv struct {
			Mode  string   `json:"mode"`
			Value *float64 `json:"value"`
		}
		d := json.NewDecoder(bytes.NewReader(v))
		d.DisallowUnknownFields()
		if d.Decode(&rv) != nil {
			return bad(dim.name+" must be {mode, value}", "invalid_rate")
		}
		switch rv.Mode {
		case "inherit":
			*dim.dst = &store.LimitRateValue{Inherit: true}
		case "unlimited":
			*dim.dst = &store.LimitRateValue{Value: 0}
		case "value":
			if rv.Value == nil || *rv.Value < 1 || *rv.Value != math.Trunc(*rv.Value) || *rv.Value > float64(dim.maximum) {
				return bad(dim.name+".value must be a whole number from 1 to "+strconv.FormatInt(dim.maximum, 10), "invalid_rate")
			}
			*dim.dst = &store.LimitRateValue{Value: int(*rv.Value)}
		default:
			return bad(dim.name+".mode must be inherit, unlimited or value", "invalid_rate")
		}
	}
	if v, ok := raw["budget_limit_krw"]; ok {
		var b float64
		if json.Unmarshal(v, &b) != nil || b < 0 || math.IsNaN(b) || math.IsInf(b, 0) || b > limitsMaxKRW {
			return bad("budget_limit_krw must be between 0 and 10^12", "invalid_budget")
		}
		change.BudgetLimitKRW = &b
	}
	if v, ok := raw["note"]; ok {
		var note string
		if json.Unmarshal(v, &note) != nil || len(note) > 500 {
			return bad("note must be a string of at most 500 bytes", "invalid_note")
		}
		note = strings.TrimSpace(note)
		change.Note = &note
	}
	if change.Daily == nil && change.Monthly == nil && change.RPM == nil && change.TPM == nil && change.BudgetLimitKRW == nil && change.Note == nil {
		return bad("nothing to change", "empty_change")
	}
	return change, true
}

// ── Bulk ────────────────────────────────────────────────────────────────────

func (s *Server) handleLimitBulk(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Scope  string                     `json:"scope"`
		IDs    []string                   `json:"ids"`
		Change map[string]json.RawMessage `json:"change"`
		DryRun *bool                      `json:"dry_run"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return
	}
	if payload.Scope != "user" && payload.Scope != "api_key" {
		writeOpenAIError(w, http.StatusBadRequest, "scope must be user or api_key", "invalid_request_error", "invalid_scope")
		return
	}
	ids := uniqueNonEmpty(payload.IDs...)
	if len(ids) == 0 || len(ids) > limitsBulkMax || len(payload.IDs) > limitsBulkMax {
		writeOpenAIError(w, http.StatusBadRequest, "ids must name 1-500 targets", "invalid_request_error", "invalid_ids")
		return
	}
	if payload.DryRun == nil {
		writeOpenAIError(w, http.StatusBadRequest, "dry_run is required: preview with true, then apply with false", "invalid_request_error", "dry_run_required")
		return
	}
	if payload.Change == nil {
		writeOpenAIError(w, http.StatusBadRequest, "change is required", "invalid_request_error", "invalid_change")
		return
	}
	if _, ok := payload.Change["revision"]; ok {
		writeOpenAIError(w, http.StatusBadRequest, "a bulk change has no revision", "invalid_request_error", "invalid_field")
		return
	}
	template, ok := parseLimitChange(w, payload.Change, payload.Scope, false)
	if !ok {
		return
	}
	team, err := s.limitsScope(r)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "team scope unavailable", "server_error", "team_scope_failed")
		return
	}
	labels, err := s.limitBulkVisible(r, payload.Scope, ids, team)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "limits failed", "server_error", "limits_failed")
		return
	}
	if len(labels) != len(ids) {
		writeOpenAIError(w, http.StatusNotFound, "one or more targets were not found", "invalid_request_error", "limit_target_not_found")
		return
	}
	changes := make([]store.LimitTargetChange, 0, len(ids))
	for _, id := range ids {
		c := template
		c.ScopeValue = id
		changes = append(changes, c)
	}
	dryRun := *payload.DryRun
	results, err := s.db.ApplyLimitChanges(r.Context(), changes, adminID(r), dryRun,
		func() string { return newID("quota") },
		func(results []store.LimitChangeResult) store.AdminAuditLog {
			before, after := make([]store.LimitTargetState, 0, len(results)), make([]store.LimitTargetState, 0, len(results))
			for _, res := range results {
				before, after = append(before, res.Before), append(after, res.After)
			}
			return store.AdminAuditLog{ID: newID("audit"), AdminID: adminID(r), Action: "limits.bulk",
				BeforeValue: auditJSON(map[string]any{"scope": payload.Scope, "ids": ids, "targets": before}),
				AfterValue:  auditJSON(map[string]any{"scope": payload.Scope, "ids": ids, "change": payload.Change, "targets": after})}
		}, s.limitGuardFor(team))
	if !s.limitWriteFailed(w, err) {
		return
	}
	if !dryRun {
		s.limitsChanged(r, results)
	}
	targets := make([]map[string]any, 0, len(results))
	changed, refused := 0, 0
	for _, res := range results {
		differs := res.Before.Revision != res.After.Revision
		if differs {
			changed++
		}
		// A preview names each target a team admin may not change, and why.
		var refusal map[string]any
		var loosen *limitLoosenError
		if errors.As(res.Refusal, &loosen) {
			refused++
			refusal = map[string]any{"code": "limit_loosen_forbidden", "field": loosen.field, "message": loosen.Error()}
		}
		targets = append(targets, map[string]any{
			"id": res.Before.ScopeValue, "label": labels[res.Before.ScopeValue], "changed": differs,
			"before": limitOwn(res.Before), "after": limitOwn(res.After), "refusal": refusal,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"dry_run": dryRun, "scope": payload.Scope, "affected": len(results), "changed": changed, "refused": refused, "targets": targets,
	})
}

// limitBulkVisible returns a label for each target the caller may change.
func (s *Server) limitBulkVisible(r *http.Request, scope string, ids []string, team *limitsTeamScope) (map[string]string, error) {
	labels := map[string]string{}
	monthDay, since := limitWindowBounds(time.Now())
	if scope == "user" {
		q := store.LimitUserQuery{IDs: ids, Limit: limitsPageMax, MonthStartDay: monthDay, ThrottledSince: since}
		team.applyToUsers(&q)
		for offset := 0; offset < len(ids); offset += limitsPageMax {
			q.Offset = offset
			page, err := s.db.ListLimitUsers(r.Context(), q)
			if err != nil {
				return nil, err
			}
			for _, u := range page.Rows {
				labels[u.ID] = firstNonEmpty(u.Email, u.ID)
			}
		}
		return labels, nil
	}
	q := store.LimitKeyQuery{IDs: ids, Limit: limitsPageMax, MonthStartDay: monthDay, ThrottledSince: since}
	if team != nil {
		q.ScopeTeams = team.identities
	}
	for offset := 0; offset < len(ids); offset += limitsPageMax {
		q.Offset = offset
		page, err := s.db.ListLimitKeys(r.Context(), q)
		if err != nil {
			return nil, err
		}
		for _, k := range page.Rows {
			labels[k.ID] = firstNonEmpty(k.Name, k.ID)
		}
	}
	return labels, nil
}

// ── Defaults ────────────────────────────────────────────────────────────────

func (s *Server) limitDefaultsView(r *http.Request) (map[string]any, error) {
	ctx := r.Context()
	state, err := s.db.LimitTargetState(ctx, "global", "*")
	if err != nil {
		return nil, err
	}
	stored, err := s.loadStoredSettings(r)
	if err != nil {
		return nil, err
	}
	revision, rate, err := s.limitDefaultsRevision(state, stored)
	if err != nil {
		return nil, err
	}
	m := s.newLimitMeasure(ctx, r)
	quotas, err := m.quotas("global", "*", "global", true)
	if err != nil {
		return nil, err
	}
	without, err := s.db.CountUsersWithoutRateOverride(ctx)
	if err != nil {
		return nil, err
	}
	overrides := map[string]int{"users": 0, "keys": 0}
	if set := s.rateOverrides.Load(); set != nil {
		overrides["users"], overrides["keys"] = len(set.byUser), len(set.byKey)
	}
	return map[string]any{
		"rate": rate, "own": limitOwn(state), "quotas": quotas, "revision": revision,
		"users_without_override": without, "overrides": overrides,
		"reload_interval_seconds": int(s.cfg.RuntimeReloadInterval.Seconds()),
	}, nil
}

// limitDefaultSettingKeys are the runtime settings that hold the default rate limit.
var limitDefaultSettingKeys = []string{"limits.key_rpm", "limits.key_tpm"}

// limitDefaultsRevision is the revision of the defaults (the global quotas and the
// effective default rate limit) and the rate part of their view.
func (s *Server) limitDefaultsRevision(state store.LimitTargetState, stored map[string]store.AdminSetting) (string, map[string]any, error) {
	rate := map[string]any{}
	revision := state.Revision
	for _, key := range limitDefaultSettingKeys {
		d, ok := settingDefByKey(key)
		if !ok {
			continue
		}
		value, source, err := s.effectiveSettingValue(stored, d)
		if err != nil {
			return "", nil, err
		}
		n, _ := strconv.Atoi(strings.TrimSpace(value))
		name := strings.TrimPrefix(key, "limits.")
		rate[name] = max(n, 0)
		rate[name+"_source"] = source
		revision += ":" + strconv.Itoa(max(n, 0))
	}
	return revision, rate, nil
}

func (s *Server) handleLimitDefaults(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		// The defaults apply to every user and key, so a team admin may read them but
		// never change them.
		if team, err := s.limitsScope(r); err != nil || team != nil {
			writeOpenAIError(w, http.StatusForbidden, "only a full administrator may change the defaults", "permission_error", "team_scope_denied")
			return
		}
		var raw map[string]json.RawMessage
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&raw); err != nil || raw == nil {
			writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
			return
		}
		rates := map[string]int{}
		for _, key := range []string{"key_rpm", "key_tpm"} {
			v, ok := raw[key]
			if !ok {
				continue
			}
			delete(raw, key)
			var n float64
			maximum := float64(limitsMaxRPM)
			if key == "key_tpm" {
				maximum = float64(limitsMaxTPM)
			}
			if json.Unmarshal(v, &n) != nil || n < 0 || n != math.Trunc(n) || n > maximum {
				writeOpenAIError(w, http.StatusBadRequest, key+" must be a whole number, 0 for off", "invalid_request_error", "invalid_rate")
				return
			}
			rates[key] = int(n)
		}
		var revision string
		if v, ok := raw["revision"]; !ok || json.Unmarshal(v, &revision) != nil || revision == "" {
			writeOpenAIError(w, http.StatusBadRequest, "revision is required: read the defaults first and send their revision", "invalid_request_error", "revision_required")
			return
		}
		delete(raw, "revision")
		var change *store.LimitTargetChange
		if len(raw) > 0 {
			parsed, ok := parseLimitChange(w, raw, "global", false)
			if !ok {
				return
			}
			if parsed.RPM != nil || parsed.TPM != nil || parsed.Note != nil {
				writeOpenAIError(w, http.StatusBadRequest, "the default rate limit is key_rpm and key_tpm", "invalid_request_error", "invalid_field")
				return
			}
			parsed.ScopeValue = "*"
			change = &parsed
		} else if len(rates) == 0 {
			writeOpenAIError(w, http.StatusBadRequest, "nothing to change", "invalid_request_error", "empty_change")
			return
		}
		// The default rate limit is the runtime setting: written as a setting, with its
		// version check and history, but in the same transaction as the global quotas and
		// after the revision check under the defaults lock, so a save applies whole or
		// not at all and of two saves of one revision exactly one succeeds.
		keys := make([]string, 0, len(rates))
		for key := range rates {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		settings := make([]store.AdminSetting, 0, len(keys))
		written := make([]settingDef, 0, len(keys))
		for _, key := range keys {
			d, ok := settingDefByKey("limits." + key)
			if !ok {
				continue
			}
			record, err := s.prepareSettingValue(d, strconv.Itoa(rates[key]))
			if err != nil {
				writeOpenAIError(w, http.StatusBadRequest, "setting could not be saved", "invalid_request_error", "setting_invalid")
				return
			}
			settings, written = append(settings, record), append(written, d)
		}
		check := func(global store.LimitTargetState, stored map[string]store.AdminSetting) error {
			current, _, err := s.limitDefaultsRevision(global, stored)
			if err != nil {
				return err
			}
			if current != revision {
				return store.ErrLimitConflict
			}
			return nil
		}
		_, err := s.db.ApplyLimitDefaults(r.Context(), change, settings, limitDefaultSettingKeys, adminID(r), "limits admin defaults", check,
			func() string { return newID("quota") },
			func(result store.LimitChangeResult) store.AdminAuditLog {
				return store.AdminAuditLog{ID: newID("audit"), AdminID: adminID(r), Action: "limits.defaults.update",
					BeforeValue: auditJSON(result.Before), AfterValue: auditJSON(result.After)}
			})
		if !s.limitWriteFailed(w, err) {
			return
		}
		if len(settings) > 0 {
			reloadErr := s.reloadRuntimeConfig(r.Context())
			for _, d := range written {
				detail := map[string]any{"key": d.Key, "value": strconv.Itoa(rates[strings.TrimPrefix(d.Key, "limits.")]), "reason": "limits admin defaults"}
				if reloadErr != nil {
					detail["reload_pending"] = true
				}
				s.auditCommittedSetting(r, "setting.update", d.Key, auditJSON(detail))
			}
			if reloadErr != nil {
				writeOpenAIError(w, http.StatusServiceUnavailable, "setting was stored but runtime reload is pending", "server_error", "setting_reload_pending")
				return
			}
		}
	}
	view, err := s.limitDefaultsView(r)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "limits failed", "server_error", "limits_failed")
		return
	}
	writeJSON(w, http.StatusOK, view)
}
