package proxy

import (
	"context"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"vibe-coders/internal/store"
)

// quotaBlockCodes are what request_logs.error records for a request a quota refused
// (stepQuota sets the decision's reason as the block error).
var quotaBlockCodes = []string{"token_limit_exceeded", "krw_limit_exceeded"}

// GET /me/limits
func (s *Server) handleMeConsoleLimits(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.consoleCaller(w, r, http.MethodGet)
	if !ok {
		return
	}
	ctx := r.Context()
	now := time.Now()
	scope, _ := caller.scope("")
	fail := func(code string) {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", code)
	}

	// Month to date in Seoul time, and where the month ends if spending keeps its pace:
	// the same linear projection the budget forecast uses.
	local := now.In(seoulZone)
	monthStart := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, seoulZone)
	daysInMonth := monthStart.AddDate(0, 1, 0).Sub(monthStart).Hours() / 24
	month, err := s.db.ConsoleUsageTotals(ctx, scope, monthStart, now.Add(time.Second), "")
	if err != nil {
		fail("limits_failed")
		return
	}
	elapsedDays := math.Max(now.Sub(monthStart).Hours()/24, 0.02)
	projected := month.CostKRW / elapsedDays * daysInMonth

	// The quotas enforcement would check for a request of this caller: the global ones,
	// those of each team their usable keys belong to, those of each usable key, and those
	// of the address their keys last sent a request from. Each is measured by quotaUsage,
	// the function stepQuota refuses on.
	//
	// An IP quota applies to the address a request comes from, which is not known before
	// the request is sent; the last address is what the next request from the same place
	// is measured against. Its usage is everyone's from that address, as enforced.
	usable := []store.APIKeyPublic{}
	teams := []string{}
	for _, k := range caller.keys {
		if !consoleKeyUsable(k, now) {
			continue
		}
		usable = append(usable, k)
		if k.Team != "" && !containsString(teams, k.Team) {
			teams = append(teams, k.Team)
		}
	}
	type quotaTarget struct{ scope, value, label string }
	targets := []quotaTarget{{"global", "*", "global"}}
	for _, team := range teams {
		targets = append(targets, quotaTarget{"team", team, s.consoleTeamLabel(ctx, team)})
	}
	for _, k := range usable {
		targets = append(targets, quotaTarget{"api_key", k.ID, firstNonEmpty(k.Name, k.ID)})
	}
	lastIP, err := s.db.ConsoleLastClientIP(ctx, scope, now.Add(-consoleBlockedWindow))
	if err != nil {
		fail("limits_failed")
		return
	}
	if lastIP != "" {
		targets = append(targets, quotaTarget{"ip", lastIP, lastIP})
	}
	// A user quota counts all of the caller's keys together.
	if caller.UserID != "" {
		targets = append(targets, quotaTarget{"user", caller.UserID, s.consoleUserLabel(ctx, caller.UserID)})
	}
	reserved := s.liveQuotaReservations(ctx, now)
	quotaRows := []map[string]any{}
	seen := map[string]bool{}
	for _, target := range targets {
		quotas, err := s.db.ActiveQuotasFor(ctx, target.scope, target.value)
		if err != nil {
			fail("limits_failed")
			return
		}
		for _, q := range quotas {
			if seen[q.ID] {
				continue
			}
			seen[q.ID] = true
			usage, err := s.quotaUsage(ctx, q, now, reserved)
			if err != nil {
				fail("limits_failed")
				return
			}
			ratio := 0.0
			if q.TokenLimit > 0 {
				ratio = float64(usage.Tokens) / float64(q.TokenLimit)
			}
			if q.KRWLimit > 0 {
				ratio = math.Max(ratio, usage.CostKRW/q.KRWLimit)
			}
			quotaRows = append(quotaRows, map[string]any{
				"id": q.ID, "scope": q.Scope, "scope_label": target.label, "period": q.Period,
				"limit_tokens": q.TokenLimit, "limit_krw": q.KRWLimit,
				"used_tokens": usage.Tokens, "used_krw": consoleKRW(usage.CostKRW),
				"ratio": consoleRatio(ratio), "resets_at": usage.PeriodEnd.Format(time.RFC3339), "enforced": q.Enabled,
			})
		}
	}

	keyRows := make([]map[string]any, 0, len(usable))
	for _, k := range usable {
		keyRows = append(keyRows, map[string]any{
			"key_id": k.ID, "name": k.Name, "prefix": consoleKeyPrefix(k.ID), "budget_limit_krw": k.BudgetLimitKRW,
			"allowed_models": nonNilStrings(k.AllowedModels), "denied_models": nonNilStrings(k.DeniedModels), "expires_at": k.ExpiresAt,
		})
	}

	// Budgets of the caller's own team only: the team of their session and of their keys,
	// under each name a budget may have been filed with (team id or team name).
	teamNames := append([]string{}, teams...)
	for _, team := range append([]string{caller.TeamID}, teams...) {
		if team == "" {
			continue
		}
		teamNames = append(teamNames, team)
		if record, found, err := s.db.AuthTeamByIDOrName(ctx, team); err == nil && found {
			teamNames = append(teamNames, record.ID, record.Name)
		}
	}
	budgets, err := s.db.BudgetStatusesFor(ctx, now.UTC(), "team", uniqueNonEmpty(teamNames...))
	if err != nil {
		fail("limits_failed")
		return
	}
	budgetRows := make([]map[string]any, 0, len(budgets))
	for _, b := range budgets {
		budgetRows = append(budgetRows, map[string]any{
			"team": b.Budget.ScopeValue, "monthly_krw": b.Budget.MonthlyKRW, "spent_krw": consoleKRW(b.SpentKRW),
			"burn_ratio": consoleRatio(b.BurnRatio), "projected_krw": consoleKRW(b.ProjectedKRW), "exhaustion_date": b.ExhaustionDate,
		})
	}

	// Requests a quota refused. The pipeline logs them under the key with status 429 and
	// the quota decision as the error, so they are attributable to the caller.
	since := now.Add(-consoleBlockedWindow)
	blocked, _, err := s.db.ConsoleRefusalCounts(ctx, scope, http.StatusTooManyRequests, quotaBlockCodes, since, since)
	if err != nil {
		fail("limits_failed")
		return
	}
	recent, err := s.db.ConsoleRecentRefusals(ctx, scope, http.StatusTooManyRequests, quotaBlockCodes, since, 10)
	if err != nil {
		fail("limits_failed")
		return
	}
	recentRows := make([]map[string]any, 0, len(recent))
	for _, b := range recent {
		recentRows = append(recentRows, map[string]any{"created_at": b.CreatedAt, "model": s.consoleModelText(b.Model, ""), "reason": consoleErrorCode(b.Reason)})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"timezone": consoleTimezone,
		"month": map[string]any{
			"spent_krw": consoleKRW(month.CostKRW), "projected_krw": consoleKRW(projected), "requests": month.Requests,
			"day_of_month": local.Day(), "days_in_month": int(daysInMonth + 0.5),
		},
		"quotas":       quotaRows,
		"keys":         keyRows,
		"team_budgets": budgetRows,
		"blocked":      map[string]any{"last_30d": blocked, "recent": recentRows},
	})
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// consoleUserLabel names the caller in their own user quota row: their email.
func (s *Server) consoleUserLabel(ctx context.Context, userID string) string {
	if user, found, err := s.db.AuthUserByID(ctx, userID); err == nil && found && user.Email != "" {
		return user.Email
	}
	return userID
}

// consoleTeamLabel names a key's team for display: the team's name when the key stores
// its id, otherwise the stored value.
func (s *Server) consoleTeamLabel(ctx context.Context, team string) string {
	if record, found, err := s.db.AuthTeamByIDOrName(ctx, team); err == nil && found && record.Name != "" {
		return record.Name
	}
	return team
}

// consoleHourly is the caller's traffic bucketed by Seoul hour with the peaks of the window.
type consoleHourly struct {
	rows             []map[string]any
	peakRPM, peakTPM int64
	peakAt           string
}

// consoleWindowStart returns the first whole Seoul hour of a window of that many hours
// ending with the hour now is in.
func consoleWindowStart(now time.Time, hours int) time.Time {
	return now.In(seoulZone).Truncate(time.Hour).Add(-time.Duration(hours-1) * time.Hour)
}

// consoleHourlyTraffic reads the caller's traffic per Seoul minute and folds it into one
// row per hour of the window, every hour present. peak_rpm and peak_tpm of an hour are
// the busiest single minute inside it, which is the number a per-minute limit is
// compared with; an hourly average would hide exactly the bursts that get throttled.
func (s *Server) consoleHourlyTraffic(ctx context.Context, scope store.ConsoleScope, now time.Time, hours int, withErrors bool) (consoleHourly, error) {
	start := consoleWindowStart(now, hours)
	minutes, err := s.db.ConsoleUsageByMinute(ctx, scope, start, now.Add(time.Second))
	if err != nil {
		return consoleHourly{}, err
	}
	type bucket struct{ requests, tokens, errors, peakRPM, peakTPM int64 }
	buckets := make([]bucket, hours)
	out := consoleHourly{}
	for _, m := range minutes {
		at, err := time.ParseInLocation("2006-01-02T15:04", m.Minute, seoulZone)
		if err != nil {
			continue
		}
		i := int(at.Sub(start) / time.Hour)
		if i < 0 || i >= hours {
			continue
		}
		b := &buckets[i]
		b.requests += m.Requests
		b.tokens += m.Tokens
		b.errors += m.Errors
		b.peakRPM = max(b.peakRPM, m.Requests)
		b.peakTPM = max(b.peakTPM, m.Tokens)
		if m.Requests > out.peakRPM {
			out.peakRPM, out.peakAt = m.Requests, at.Format(time.RFC3339)
		}
		out.peakTPM = max(out.peakTPM, m.Tokens)
	}
	out.rows = make([]map[string]any, 0, hours)
	for i, b := range buckets {
		row := map[string]any{
			"hour":     start.Add(time.Duration(i) * time.Hour).Format(time.RFC3339),
			"requests": b.requests, "tokens": b.tokens, "peak_rpm": b.peakRPM, "peak_tpm": b.peakTPM,
		}
		if withErrors {
			row["errors"] = b.errors
		}
		out.rows = append(out.rows, row)
	}
	return out, nil
}

// GET /me/rate-limits
func (s *Server) handleMeConsoleRateLimits(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.consoleCaller(w, r, http.MethodGet)
	if !ok {
		return
	}
	ctx := r.Context()
	now := time.Now()
	scope, _ := caller.scope("")
	lim := s.limitsConf()
	enabled := s.rateLimiterInUse()

	keyRows := []map[string]any{}
	for _, k := range caller.keys {
		if !consoleKeyUsable(k, now) {
			continue
		}
		// What this instance's limiter currently counts for the key. With the limiter
		// off nothing is counted, so both are zero.
		var requests, tokens int64
		if enabled {
			requests, tokens = s.keyLimiter.current(k.ID, now.Unix())
		}
		// The key's effective limit: its own override, else the user's, else the default.
		eff := s.effectiveRateLimit(k.ID, caller.UserID)
		keyRows = append(keyRows, map[string]any{
			"key_id": k.ID, "name": k.Name, "prefix": consoleKeyPrefix(k.ID), "current_rpm": requests, "current_tpm": tokens,
			"rpm": eff.KeyRPM, "tpm": eff.KeyTPM, "rpm_source": eff.KeyRPMSource, "tpm_source": eff.KeyTPMSource,
		})
	}
	// The cap on all of the caller's keys together, when an administrator set one.
	var userCap map[string]any
	if eff := s.effectiveRateLimit("", caller.UserID); eff.userOn() {
		requests, tokens := s.keyLimiter.current(userRateBucket(caller.UserID), now.Unix())
		userCap = map[string]any{"rpm": eff.UserRPM, "tpm": eff.UserTPM, "current_rpm": requests, "current_tpm": tokens}
	}

	hourly, err := s.consoleHourlyTraffic(ctx, scope, now, consoleDefaultHours, false)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "rate_limits_failed")
		return
	}
	// A throttled request is logged under its key with status 429 and this error code.
	last7d, last24h, err := s.db.ConsoleRefusalCounts(ctx, scope, http.StatusTooManyRequests, []string{rateLimitErrorCode},
		now.Add(-7*24*time.Hour), now.Add(-24*time.Hour))
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "rate_limits_failed")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"limits":   s.consoleRateLimits(caller.UserID),
		"user_cap": userCap,
		"request": map[string]any{
			"max_request_bytes": max(lim.MaxRequestBytes, 0), "max_messages": max(lim.MaxMessages, 0), "max_output_tokens": max(lim.MaxOutputTokens, 0),
		},
		"keys": keyRows,
		"observed": map[string]any{
			"window_hours": consoleDefaultHours, "peak_rpm": hourly.peakRPM, "peak_tpm": hourly.peakTPM, "peak_at": hourly.peakAt,
			"by_hour": hourly.rows,
		},
		"throttled": map[string]any{"last_24h": last24h, "last_7d": last7d},
	})
}

// consoleProviderStatus is how a provider is doing right now, from what the gateway
// already tracks about it: an open circuit breaker is "down"; a health score under the
// demotion threshold is "degraded"; a provider with recent traffic and neither is
// "healthy"; one the gateway has no recent observation of is "unknown".
func (s *Server) consoleProviderStatus(ctx context.Context, provider string, health map[string]store.ProviderHealthScore, now time.Time) string {
	if strings.TrimSpace(provider) == "" {
		return "unknown"
	}
	if enabled, threshold, cooldown := s.breakerConfig(); enabled && !s.breakers.peek(provider, threshold, cooldown, now) {
		return "down"
	}
	score, ok := health[provider]
	if !ok {
		return "unknown"
	}
	threshold := s.healthDemoteThreshold()
	if threshold <= 0 {
		threshold = consoleDegradedScore
	}
	if score.Score < threshold {
		return "degraded"
	}
	return "healthy"
}

// consoleDegradedScore is the health score below which a provider reads as degraded
// when the operator has not configured a demotion threshold of their own.
const consoleDegradedScore = 70

// GET /me/capacity?hours=
func (s *Server) handleMeConsoleCapacity(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.consoleHeavyCaller(w, r)
	if !ok {
		return
	}
	defer s.releaseHeavy(caller)
	hours, ok := consoleIntParam(w, r, "hours", consoleDefaultHours, 1, consoleMaxHours)
	if !ok {
		return
	}
	ctx := r.Context()
	now := time.Now()
	scope, _ := caller.scope("")
	fail := func() {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "capacity_failed")
	}

	hourly, err := s.consoleHourlyTraffic(ctx, scope, now, hours, true)
	if err != nil {
		fail()
		return
	}
	models, err := s.db.ConsoleModelCapacity(ctx, scope, consoleWindowStart(now, hours), now.Add(time.Second))
	if err != nil {
		fail()
		return
	}
	sort.Slice(models, func(i, j int) bool {
		if models[i].Requests != models[j].Requests {
			return models[i].Requests > models[j].Requests
		}
		if models[i].Model != models[j].Model {
			return models[i].Model < models[j].Model
		}
		return models[i].Provider < models[j].Provider
	})
	health := s.providerHealthMap(ctx)
	modelRows := make([]map[string]any, 0, len(models))
	for _, m := range models {
		var speed any
		if m.OutputTokens > 0 && m.GenerationMS > 0 {
			speed = math.Round(float64(m.OutputTokens)/(float64(m.GenerationMS)/1000)*100) / 100
		}
		errorRate := 0.0
		if m.Requests > 0 {
			errorRate = float64(m.Errors) / float64(m.Requests)
		}
		modelRows = append(modelRows, map[string]any{
			"model": s.consoleModelText(m.Model, m.Provider), "provider": s.consoleProviderLabel(m.Provider),
			"status":   s.consoleProviderStatus(ctx, m.Provider, health, now),
			"requests": m.Requests, "error_rate": consoleRatio(errorRate),
			"p50_latency_ms": m.P50LatencyMS, "p95_latency_ms": m.P95LatencyMS, "p50_first_chunk_ms": m.P50FirstChunkMS,
			"output_tokens_per_sec": speed,
		})
	}

	// Headroom is the busiest observed minute over the limit; unknown while a limit is off.
	lim := s.effectiveRateLimit("", caller.UserID)
	var rpmRatio, tpmRatio any
	if lim.KeyRPM > 0 {
		rpmRatio = consoleRatio(float64(hourly.peakRPM) / float64(lim.KeyRPM))
	}
	if lim.KeyTPM > 0 {
		tpmRatio = consoleRatio(float64(hourly.peakTPM) / float64(lim.KeyTPM))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"window_hours": hours,
		"models":       modelRows,
		"by_hour":      hourly.rows,
		"limits":       s.consoleRateLimits(caller.UserID),
		"headroom":     map[string]any{"rpm_ratio": rpmRatio, "tpm_ratio": tpmRatio},
	})
}
