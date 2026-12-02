package proxy

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

type consoleLimitsJSONBody struct {
	Timezone string `json:"timezone"`
	Month    struct {
		SpentKRW     float64 `json:"spent_krw"`
		ProjectedKRW float64 `json:"projected_krw"`
		Requests     int64   `json:"requests"`
		DayOfMonth   int     `json:"day_of_month"`
		DaysInMonth  int     `json:"days_in_month"`
	} `json:"month"`
	Quotas []struct {
		ID          string  `json:"id"`
		Scope       string  `json:"scope"`
		ScopeLabel  string  `json:"scope_label"`
		Period      string  `json:"period"`
		LimitTokens int64   `json:"limit_tokens"`
		LimitKRW    float64 `json:"limit_krw"`
		UsedTokens  int64   `json:"used_tokens"`
		UsedKRW     float64 `json:"used_krw"`
		Ratio       float64 `json:"ratio"`
		ResetsAt    string  `json:"resets_at"`
		Enforced    bool    `json:"enforced"`
	} `json:"quotas"`
	Keys []struct {
		KeyID          string   `json:"key_id"`
		Name           string   `json:"name"`
		Prefix         string   `json:"prefix"`
		BudgetLimitKRW float64  `json:"budget_limit_krw"`
		AllowedModels  []string `json:"allowed_models"`
		DeniedModels   []string `json:"denied_models"`
		ExpiresAt      string   `json:"expires_at"`
	} `json:"keys"`
	TeamBudgets []struct {
		Team         string  `json:"team"`
		MonthlyKRW   float64 `json:"monthly_krw"`
		SpentKRW     float64 `json:"spent_krw"`
		BurnRatio    float64 `json:"burn_ratio"`
		ProjectedKRW float64 `json:"projected_krw"`
	} `json:"team_budgets"`
	Blocked struct {
		Last30d int64 `json:"last_30d"`
		Recent  []struct {
			CreatedAt string `json:"created_at"`
			Model     string `json:"model"`
			Reason    string `json:"reason"`
		} `json:"recent"`
	} `json:"blocked"`
}

func TestUserConsoleLimitsShowWhatEnforcementMeasures(t *testing.T) {
	env := newConsoleEnv(t, nil)
	ctx := context.Background()
	for _, q := range []store.QuotaRecord{
		{ID: "q_global", Scope: "global", ScopeValue: "*", Period: "daily", TokenLimit: 1000},
		{ID: "q_team_red", Scope: "team", ScopeValue: aliceTeam, Period: "daily", KRWLimit: 500},
		{ID: "q_key_one", Scope: "api_key", ScopeValue: aliceKeyID1, Period: "monthly", TokenLimit: 100, KRWLimit: 60},
		{ID: "q_key_two_off", Scope: "api_key", ScopeValue: aliceKeyID2, Period: "daily", TokenLimit: 1},
		{ID: "q_team_blue", Scope: "team", ScopeValue: bobTeam, Period: "daily", KRWLimit: 9000},
		{ID: "q_key_bob", Scope: "api_key", ScopeValue: bobKeyID, Period: "daily", TokenLimit: 7000},
		{ID: "q_ip", Scope: "ip", ScopeValue: "203.0.113.9", Period: "daily", TokenLimit: 5},
	} {
		q.Enabled = q.ID != "q_key_two_off"
		if err := env.db.UpsertQuota(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	for _, b := range []store.Budget{
		{ID: "b_red", Scope: "team", ScopeValue: aliceTeam, MonthlyKRW: 1000},
		{ID: "b_blue", Scope: "team", ScopeValue: bobTeam, MonthlyKRW: 5000},
		{ID: "b_global", Scope: "global", ScopeValue: "*", MonthlyKRW: 99999},
	} {
		if err := env.db.UpsertBudget(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	// Model restrictions and a per-request budget on her first key; her third key is revoked.
	key, _, err := env.db.GetAPIKey(ctx, aliceKeyID1)
	if err != nil {
		t.Fatal(err)
	}
	key.BudgetLimitKRW, key.AllowedModels, key.DeniedModels = 5000, []string{"test-*", "other-model"}, []string{"secret-*"}
	if err := env.db.UpsertAPIKey(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := env.db.UpsertAPIKey(ctx, store.APIKeyRecord{ID: "key_alice_revoked", Name: "old", KeyHash: "revoked-hash", UserID: aliceUser, Team: "team-gone", Status: "revoked", RevokedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}

	// Alice: two test-model calls on her first key (30 tokens, 36 KRW) and one
	// other-model call on her second (15 tokens, 40 KRW). Bob: one test-model call.
	before := time.Now()
	for _, c := range [][2]string{{env.aliceKey1, "test-model"}, {env.aliceKey1, "test-model"}, {env.aliceKey2, "other-model"}, {env.bobKey, "test-model"}} {
		if resp, body := env.chat(t, c[0], c[1], false); resp.StatusCode != 200 {
			t.Fatalf("chat: %d %s", resp.StatusCode, body)
		}
	}
	env.waitLogged(t, aliceUser, 3)
	env.waitLogged(t, bobUser, 1)

	var limits consoleLimitsJSONBody
	env.getJSON(t, env.alice, "/me/limits", &limits)
	after := time.Now()

	// Month to date: her three calls, 76 KRW. The projection is linear over the month.
	local := after.In(seoulZone)
	monthStart := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, seoulZone)
	daysInMonth := monthStart.AddDate(0, 1, 0).Sub(monthStart).Hours() / 24
	if limits.Timezone != "Asia/Seoul" || limits.Month.SpentKRW != 76 || limits.Month.Requests != 3 || limits.Month.DayOfMonth != local.Day() || limits.Month.DaysInMonth != int(daysInMonth) {
		t.Fatalf("month = %+v", limits.Month)
	}
	elapsed := func(at time.Time) float64 { return math.Max(at.Sub(monthStart).Hours()/24, 0.02) }
	low, high := 76/elapsed(after)*daysInMonth, 76/elapsed(before)*daysInMonth
	if limits.Month.ProjectedKRW < low-0.01 || limits.Month.ProjectedKRW > high+0.01 || limits.Month.ProjectedKRW < 76 {
		t.Fatalf("projected %v, want between %v and %v", limits.Month.ProjectedKRW, low, high)
	}

	// Quotas: the global one, her team's, her key's. Not bob's, not the disabled one,
	// not the one of an address, not anything of her revoked key's team.
	byID := map[string]int{}
	for i, q := range limits.Quotas {
		byID[q.ID] = i
	}
	if len(limits.Quotas) != 3 || len(byID) != 3 {
		t.Fatalf("quotas = %+v", limits.Quotas)
	}
	_, dailyEnd := periodBounds("daily", after)
	_, monthlyEnd := periodBounds("monthly", after)
	// Global: everything the gateway served today, which is what the global quota is
	// enforced on: 4 calls, 60 tokens.
	if q := limits.Quotas[byID["q_global"]]; q.Scope != "global" || q.Period != "daily" || q.LimitTokens != 1000 || q.UsedTokens != 60 || q.UsedKRW != 94 ||
		q.Ratio != 0.06 || !q.Enforced || q.ResetsAt != dailyEnd.Format(time.RFC3339) {
		t.Fatalf("global quota = %+v", q)
	}
	// Team red: her three calls, 76 of 500 KRW.
	if q := limits.Quotas[byID["q_team_red"]]; q.Scope != "team" || q.ScopeLabel != aliceTeam || q.LimitKRW != 500 || q.UsedKRW != 76 || q.UsedTokens != 45 || q.Ratio != 0.152 {
		t.Fatalf("team quota = %+v", q)
	}
	// Her first key: 30 of 100 tokens and 36 of 60 KRW; the ratio is the larger one.
	if q := limits.Quotas[byID["q_key_one"]]; q.Scope != "api_key" || q.ScopeLabel != "alice-main" || q.Period != "monthly" || q.UsedTokens != 30 || q.UsedKRW != 36 ||
		q.Ratio != 0.6 || q.ResetsAt != monthlyEnd.Format(time.RFC3339) {
		t.Fatalf("key quota = %+v", q)
	}
	// The numbers shown are the ones enforcement compares: ask checkQuotas' own measure.
	for _, q := range limits.Quotas {
		records, err := env.db.ActiveQuotasFor(ctx, q.Scope, map[string]string{"global": "*", "team": aliceTeam, "api_key": aliceKeyID1}[q.Scope])
		if err != nil || len(records) != 1 {
			t.Fatalf("quota %s: %d records (err %v)", q.ID, len(records), err)
		}
		measured, err := env.server.quotaUsage(ctx, records[0], after, nil)
		if err != nil || measured.Tokens != q.UsedTokens || measured.CostKRW != q.UsedKRW {
			t.Fatalf("quota %s: shown %d tokens / %v KRW, enforced on %d / %v (err %v)", q.ID, q.UsedTokens, q.UsedKRW, measured.Tokens, measured.CostKRW, err)
		}
	}

	if len(limits.Keys) != 2 || limits.Keys[0].KeyID != aliceKeyID2 || limits.Keys[1].KeyID != aliceKeyID1 {
		t.Fatalf("keys = %+v", limits.Keys)
	}
	if k := limits.Keys[1]; k.BudgetLimitKRW != 5000 || strings.Join(k.AllowedModels, ",") != "test-*,other-model" || strings.Join(k.DeniedModels, ",") != "secret-*" || k.Prefix != "key_alice_on" {
		t.Fatalf("first key = %+v", k)
	}
	if k := limits.Keys[0]; k.AllowedModels == nil || len(k.AllowedModels) != 0 || k.BudgetLimitKRW != 0 {
		t.Fatalf("second key = %+v", k)
	}

	// Her team's budget only.
	if len(limits.TeamBudgets) != 1 || limits.TeamBudgets[0].Team != aliceTeam || limits.TeamBudgets[0].MonthlyKRW != 1000 || limits.TeamBudgets[0].SpentKRW != 76 || limits.TeamBudgets[0].BurnRatio != 0.076 {
		t.Fatalf("team budgets = %+v", limits.TeamBudgets)
	}
	if limits.Blocked.Last30d != 0 || limits.Blocked.Recent == nil || len(limits.Blocked.Recent) != 0 {
		t.Fatalf("blocked = %+v", limits.Blocked)
	}

	// Tighten her key's quota below what it already used: the next call is refused by
	// the quota step, logged under her key, and counted here.
	if err := env.db.UpsertQuota(ctx, store.QuotaRecord{ID: "q_key_one", Scope: "api_key", ScopeValue: aliceKeyID1, Period: "monthly", TokenLimit: 30, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	resp, body := env.chat(t, env.aliceKey1, "test-model", false)
	wantConsoleError(t, resp, body, http.StatusTooManyRequests, "token_limit_exceeded")
	env.waitLogged(t, aliceUser, 4)
	env.getJSON(t, env.alice, "/me/limits", &limits)
	if limits.Blocked.Last30d != 1 || len(limits.Blocked.Recent) != 1 || limits.Blocked.Recent[0].Reason != "token_limit_exceeded" || limits.Blocked.Recent[0].CreatedAt == "" {
		t.Fatalf("blocked after a refusal = %+v", limits.Blocked)
	}
	exhausted := false
	for _, q := range limits.Quotas {
		exhausted = exhausted || (q.ID == "q_key_one" && q.LimitTokens == 30 && q.UsedTokens == 30 && q.Ratio == 1)
	}
	if !exhausted {
		t.Fatalf("exhausted key quota is not shown at its limit: %+v", limits.Quotas)
	}
	var logs consoleLogsJSONBody
	env.getJSON(t, env.alice, "/me/logs?status=blocked", &logs)
	if len(logs.Rows) != 1 || logs.Rows[0].StatusCode != 429 || logs.Rows[0].ErrorCode != "token_limit_exceeded" || logs.Rows[0].KeyID != aliceKeyID1 {
		t.Fatalf("blocked log rows = %+v", logs.Rows)
	}

	// Bob sees his own team and key, and nothing of alice's block.
	var bob consoleLimitsJSONBody
	env.getJSON(t, env.bob, "/me/limits", &bob)
	bobQuotas := []string{}
	for _, q := range bob.Quotas {
		bobQuotas = append(bobQuotas, q.ID)
	}
	if strings.Join(bobQuotas, ",") != "q_global,q_team_blue,q_key_bob" || bob.Month.SpentKRW != 18 || bob.Blocked.Last30d != 0 ||
		len(bob.TeamBudgets) != 1 || bob.TeamBudgets[0].Team != bobTeam || bob.TeamBudgets[0].SpentKRW != 18 || len(bob.Keys) != 1 {
		t.Fatalf("bob: quotas %v month %+v budgets %+v blocked %+v", bobQuotas, bob.Month, bob.TeamBudgets, bob.Blocked)
	}
}

type consoleRateLimitsJSONBody struct {
	Limits struct {
		RPM     int  `json:"rpm"`
		TPM     int  `json:"tpm"`
		Enabled bool `json:"enabled"`
	} `json:"limits"`
	Request struct {
		MaxRequestBytes int `json:"max_request_bytes"`
		MaxMessages     int `json:"max_messages"`
		MaxOutputTokens int `json:"max_output_tokens"`
	} `json:"request"`
	Keys []struct {
		KeyID      string `json:"key_id"`
		Name       string `json:"name"`
		CurrentRPM int64  `json:"current_rpm"`
		CurrentTPM int64  `json:"current_tpm"`
	} `json:"keys"`
	Observed struct {
		WindowHours int    `json:"window_hours"`
		PeakRPM     int64  `json:"peak_rpm"`
		PeakTPM     int64  `json:"peak_tpm"`
		PeakAt      string `json:"peak_at"`
		ByHour      []struct {
			Hour     string `json:"hour"`
			Requests int64  `json:"requests"`
			Tokens   int64  `json:"tokens"`
			PeakRPM  int64  `json:"peak_rpm"`
			PeakTPM  int64  `json:"peak_tpm"`
		} `json:"by_hour"`
	} `json:"observed"`
	Throttled struct {
		Last24h int64 `json:"last_24h"`
		Last7d  int64 `json:"last_7d"`
	} `json:"throttled"`
}

func (b consoleRateLimitsJSONBody) key(id string) (rpm, tpm int64) {
	for _, k := range b.Keys {
		if k.KeyID == id {
			return k.CurrentRPM, k.CurrentTPM
		}
	}
	return -1, -1
}

func TestKeyRateLimitThroughTheGateway(t *testing.T) {
	env := newConsoleEnv(t, func(cfg *config.Config) {
		cfg.Limits.MaxRequestBytes, cfg.Limits.MaxMessages, cfg.Limits.MaxOutputTokens = 1<<20, 50, 4096
	})
	rateHeaders := func(h http.Header) []string {
		var out []string
		for name := range h {
			if strings.HasPrefix(strings.ToLower(name), "x-ratelimit-") {
				out = append(out, name)
			}
		}
		return out
	}
	setting := func(key string, value int) {
		t.Helper()
		resp, body := env.call(t, http.MethodPut, env.admin, "/admin/settings/by-key/"+key, map[string]string{"value": strconv.Itoa(value)})
		if resp.StatusCode != 200 {
			t.Fatalf("set %s: %d %s", key, resp.StatusCode, body)
		}
	}

	// Off (the default): requests pass, no header is added, and nothing is counted.
	for i := 0; i < 3; i++ {
		resp, body := env.chat(t, env.aliceKey1, "test-model", false)
		if resp.StatusCode != 200 || len(rateHeaders(resp.Header)) != 0 {
			t.Fatalf("limiter off: %d headers=%v %s", resp.StatusCode, rateHeaders(resp.Header), body)
		}
	}
	if env.server.keyLimiter.size() != 0 {
		t.Fatalf("limiter off tracks %d keys", env.server.keyLimiter.size())
	}
	var off consoleRateLimitsJSONBody
	env.getJSON(t, env.alice, "/me/rate-limits", &off)
	if off.Limits.Enabled || off.Limits.RPM != 0 || off.Limits.TPM != 0 || off.Request.MaxRequestBytes != 1<<20 || off.Request.MaxMessages != 50 || off.Request.MaxOutputTokens != 4096 {
		t.Fatalf("limiter off: %+v %+v", off.Limits, off.Request)
	}
	if rpm, tpm := off.key(aliceKeyID1); rpm != 0 || tpm != 0 || len(off.Keys) != 2 {
		t.Fatalf("limiter off: keys %+v", off.Keys)
	}

	// Two requests a minute per key, set the way an operator sets it.
	setting("limits.key_rpm", 2)
	resetRe := regexp.MustCompile(`^\d+s$`)
	for i, remaining := range []string{"1", "0"} {
		resp, body := env.chat(t, env.aliceKey1, "test-model", i == 1)
		if resp.StatusCode != 200 || resp.Header.Get("x-ratelimit-limit-requests") != "2" || resp.Header.Get("x-ratelimit-remaining-requests") != remaining ||
			!resetRe.MatchString(resp.Header.Get("x-ratelimit-reset-requests")) || resp.Header.Get("x-ratelimit-limit-tokens") != "" {
			t.Fatalf("request %d: %d %v %s", i, resp.StatusCode, resp.Header, body)
		}
	}
	resp, body := env.chat(t, env.aliceKey1, "test-model", false)
	wantConsoleError(t, resp, body, http.StatusTooManyRequests, "rate_limit_exceeded")
	retry, err := strconv.Atoi(resp.Header.Get("Retry-After"))
	if err != nil || retry < 1 || retry > 60 || resp.Header.Get("x-ratelimit-remaining-requests") != "0" || resp.Header.Get("x-ratelimit-reset-requests") != strconv.Itoa(retry)+"s" {
		t.Fatalf("refusal headers: %v", resp.Header)
	}
	// The limit is per key: her other key and bob's are untouched by it.
	for _, secret := range []string{env.aliceKey2, env.bobKey} {
		if resp, body := env.chat(t, secret, "test-model", false); resp.StatusCode != 200 || resp.Header.Get("x-ratelimit-remaining-requests") != "1" {
			t.Fatalf("another key: %d %v %s", resp.StatusCode, resp.Header, body)
		}
	}

	// The refusal is logged under her key with its code, so it can be counted for her.
	env.waitLogged(t, aliceUser, 7)
	var on consoleRateLimitsJSONBody
	env.getJSON(t, env.alice, "/me/rate-limits", &on)
	if !on.Limits.Enabled || on.Limits.RPM != 2 || on.Throttled.Last24h != 1 || on.Throttled.Last7d != 1 {
		t.Fatalf("limits %+v throttled %+v", on.Limits, on.Throttled)
	}
	if rpm, _ := on.key(aliceKeyID1); rpm != 2 {
		t.Fatalf("current_rpm of the throttled key = %d", rpm)
	}
	if rpm, _ := on.key(aliceKeyID2); rpm != 1 {
		t.Fatalf("current_rpm of her other key = %d", rpm)
	}
	var observed, tokens int64
	for _, h := range on.Observed.ByHour {
		observed += h.Requests
		tokens += h.Tokens
	}
	// Seven requests of hers in the last day: five answered (75 tokens), one answered
	// as a stream (15), one refused (0).
	if on.Observed.WindowHours != 24 || len(on.Observed.ByHour) != 24 || observed != 7 || tokens != 6*consoleTotal || on.Observed.PeakRPM < 4 || on.Observed.PeakRPM > 7 || on.Observed.PeakAt == "" {
		t.Fatalf("observed = %+v (requests %d, tokens %d)", on.Observed, observed, tokens)
	}
	var blocked consoleLogsJSONBody
	env.getJSON(t, env.alice, "/me/logs?status=blocked", &blocked)
	if len(blocked.Rows) != 1 || blocked.Rows[0].StatusCode != 429 || blocked.Rows[0].ErrorCode != "rate_limit_exceeded" || blocked.Rows[0].KeyID != aliceKeyID1 {
		t.Fatalf("throttled log row = %+v", blocked.Rows)
	}
	var bob consoleRateLimitsJSONBody
	env.getJSON(t, env.bob, "/me/rate-limits", &bob)
	if bob.Throttled.Last7d != 0 || len(bob.Keys) != 1 || bob.Keys[0].KeyID != bobKeyID {
		t.Fatalf("bob: %+v %+v", bob.Throttled, bob.Keys)
	}
	if _, metrics := env.call(t, http.MethodGet, env.admin, "/metrics", nil); !strings.Contains(string(metrics), "\nproxy_rate_limited_total 1\n") {
		t.Fatal("proxy_rate_limited_total is not 1")
	}
	var capacity struct {
		Limits   struct{ RPM, TPM int }
		Headroom struct {
			RPMRatio *float64 `json:"rpm_ratio"`
			TPMRatio *float64 `json:"tpm_ratio"`
		} `json:"headroom"`
	}
	env.getJSON(t, env.alice, "/me/capacity", &capacity)
	if capacity.Limits.RPM != 2 || capacity.Headroom.RPMRatio == nil || *capacity.Headroom.RPMRatio != float64(on.Observed.PeakRPM)/2 || capacity.Headroom.TPMRatio != nil {
		t.Fatalf("capacity limits %+v headroom %+v", capacity.Limits, capacity.Headroom)
	}

	// Switched off again: counters are dropped and requests pass without headers.
	setting("limits.key_rpm", 0)
	if env.server.keyLimiter.size() != 0 {
		t.Fatalf("switching the limiter off left %d keys", env.server.keyLimiter.size())
	}
	if resp, _ := env.chat(t, env.aliceKey1, "test-model", false); resp.StatusCode != 200 || len(rateHeaders(resp.Header)) != 0 {
		t.Fatalf("after switching off: %d %v", resp.StatusCode, rateHeaders(resp.Header))
	}

	// Tokens per minute. A request is admitted on its estimate (the prompt, 5 tokens)
	// and corrected to what it really used (15) once the response has been read, for
	// a plain response and for a stream alike.
	setting("limits.key_tpm", 40)
	estimate := int64(promptTokenEstimate([]store.PromptLog{{RedactedText: "hello from main.go"}}))
	currentTokens := func() int64 {
		_, tokens := env.server.keyLimiter.current(aliceKeyID1, time.Now().Unix())
		return tokens
	}
	for i, stream := range []bool{false, true} {
		resp, body := env.chat(t, env.aliceKey1, "test-model", stream)
		used := int64(i) * consoleTotal
		if resp.StatusCode != 200 || resp.Header.Get("x-ratelimit-limit-tokens") != "40" || resp.Header.Get("x-ratelimit-remaining-tokens") != strconv.FormatInt(40-used-estimate, 10) ||
			!resetRe.MatchString(resp.Header.Get("x-ratelimit-reset-tokens")) || resp.Header.Get("x-ratelimit-limit-requests") != "" {
			t.Fatalf("tpm request %d: %d %v %s", i, resp.StatusCode, resp.Header, body)
		}
		// The correction runs right after the response body is written.
		waitFor(t, 5*time.Second, func() bool { return currentTokens() == used+consoleTotal })
	}
	// 30 used; the next request is estimated at 5 and admitted (35), then corrected to 45.
	if resp, _ := env.chat(t, env.aliceKey1, "test-model", false); resp.StatusCode != 200 {
		t.Fatalf("third tpm request: %d", resp.StatusCode)
	}
	waitFor(t, 5*time.Second, func() bool { return currentTokens() == 3*consoleTotal })
	// 45 used of 40: refused on tokens until enough of them leave the window.
	resp, body = env.chat(t, env.aliceKey1, "test-model", false)
	wantConsoleError(t, resp, body, http.StatusTooManyRequests, "rate_limit_exceeded")
	if !strings.Contains(string(body), "40 tokens per minute") || resp.Header.Get("x-ratelimit-remaining-tokens") != "0" || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("tpm refusal: %v %s", resp.Header, body)
	}
	var tpm consoleRateLimitsJSONBody
	env.getJSON(t, env.alice, "/me/rate-limits", &tpm)
	if _, used := tpm.key(aliceKeyID1); used != 3*consoleTotal || tpm.Limits.TPM != 40 || tpm.Limits.RPM != 0 || !tpm.Limits.Enabled {
		t.Fatalf("current_tpm = %d, limits %+v", used, tpm.Limits)
	}
}

// The handler folds per-minute rows into Seoul hours; this pins the folding with a fixed
// clock: which hour a minute lands in, the busiest minute of each hour, and the window.
func TestConsoleHourlyTrafficFoldsMinutesIntoSeoulHours(t *testing.T) {
	db := openTestStore(t)
	server := &Server{db: db}
	ctx := context.Background()
	if err := db.UpsertAPIKey(ctx, store.APIKeyRecord{ID: "key_h", Name: "h", KeyHash: "hash-h", UserID: "usr_h", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	// "Now" is 2026-11-11 10:20 in Seoul (01:20 UTC).
	now := time.Date(2026, 11, 11, 1, 20, 0, 0, time.UTC)
	seed := func(id, at string, tokens int, status int) {
		t.Helper()
		when, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		record := store.LogRecord{Request: store.RequestLog{ID: id, TraceID: id, APIKeyID: "key_h", Model: "m", Provider: "p", Endpoint: "/v1/chat/completions", StatusCode: status, CreatedAt: when}}
		if tokens > 0 {
			record.Usage = &store.TokenUsage{ID: "u" + id, RequestID: id, PromptTokens: tokens, TotalTokens: tokens, Currency: "KRW", Source: "provider", CreatedAt: when}
		}
		if err := db.InsertLogRecord(ctx, record); err != nil {
			t.Fatal(err)
		}
	}
	// 09:xx Seoul (00:xx UTC): three requests in minute 09:05 and one in 09:40.
	seed("h1", "2026-11-11T00:05:01Z", 100, 200)
	seed("h2", "2026-11-11T00:05:30Z", 200, 200)
	seed("h3", "2026-11-11T00:05:59Z", 0, 500)
	seed("h4", "2026-11-11T00:40:00Z", 1000, 200)
	// 10:xx Seoul: one request, in the hour "now" is in.
	seed("h5", "2026-11-11T01:10:00Z", 50, 200)
	// 08:59:59 Seoul: just before a three-hour window ending in the 10 o'clock hour...
	seed("h6", "2026-11-10T22:59:59Z", 7, 200)
	// ...which starts at 08:00 Seoul, where this one is.
	seed("h7", "2026-11-10T23:00:00Z", 9, 200)

	scope := store.ConsoleScope{UserID: "usr_h", KeyIDs: []string{"key_h"}}
	got, err := server.consoleHourlyTraffic(ctx, scope, now, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"hour": "2026-11-11T08:00:00+09:00", "requests": int64(1), "tokens": int64(9), "errors": int64(0), "peak_rpm": int64(1), "peak_tpm": int64(9)},
		{"hour": "2026-11-11T09:00:00+09:00", "requests": int64(4), "tokens": int64(1300), "errors": int64(1), "peak_rpm": int64(3), "peak_tpm": int64(1000)},
		{"hour": "2026-11-11T10:00:00+09:00", "requests": int64(1), "tokens": int64(50), "errors": int64(0), "peak_rpm": int64(1), "peak_tpm": int64(50)},
	}
	if len(got.rows) != len(want) {
		t.Fatalf("%d hours, want %d", len(got.rows), len(want))
	}
	for i := range want {
		for field, value := range want[i] {
			if got.rows[i][field] != value {
				t.Fatalf("hour %d: %s = %v, want %v (row %v)", i, field, got.rows[i][field], value, got.rows[i])
			}
		}
	}
	// The busiest minute by requests is 09:05 (three); by tokens it is 09:40 (1000).
	if got.peakRPM != 3 || got.peakTPM != 1000 || got.peakAt != "2026-11-11T09:05:00+09:00" {
		t.Fatalf("peaks: rpm %d tpm %d at %s", got.peakRPM, got.peakTPM, got.peakAt)
	}
	// A one-hour window is the current hour only, and has no errors field unless asked.
	one, err := server.consoleHourlyTraffic(ctx, scope, now, 1, false)
	if err != nil || len(one.rows) != 1 || one.rows[0]["requests"] != int64(1) || one.rows[0]["hour"] != "2026-11-11T10:00:00+09:00" {
		t.Fatalf("one hour = %v (err %v)", one.rows, err)
	}
	if _, has := one.rows[0]["errors"]; has {
		t.Fatal("errors present without being asked for")
	}
	// The longest window has one row per hour, empty hours included.
	week, err := server.consoleHourlyTraffic(ctx, scope, now, consoleMaxHours, true)
	if err != nil || len(week.rows) != 168 || week.rows[0]["hour"] != "2026-11-04T11:00:00+09:00" || week.rows[0]["requests"] != int64(0) || week.rows[166]["requests"] != int64(4) {
		t.Fatalf("week: %d rows, first %v (err %v)", len(week.rows), week.rows[0], err)
	}
}

// Agent routes and MCP discovery models answer the request themselves, before the
// upstream step. The per-key limit has to be admitted before them, or a key throttled
// on ordinary models could keep calling these at any rate.
func TestKeyRateLimitCountsAgentRouteAndMCPDiscovery(t *testing.T) {
	env := newConsoleEnv(t, func(cfg *config.Config) {
		cfg.Limits.KeyRPM, cfg.Limits.KeyTPM = 1, 1_000_000
	})
	ctx := context.Background()
	if err := env.db.UpsertAgentRoute(ctx, store.AgentRoute{
		ID: "ar_console", VirtualModel: "vibe/agent-console", Name: "console", Enabled: true,
		BackingModel: "test-model", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}
	// MCP discovery models need mcp:use on the key.
	bob, _, err := env.db.GetAPIKey(ctx, bobKeyID)
	if err != nil {
		t.Fatal(err)
	}
	bob.Scopes = append(bob.Scopes, "mcp:use")
	if err := env.db.UpsertAPIKey(ctx, bob); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, secret, keyID, user, model string
	}{
		{"agent route", env.aliceKey1, aliceKeyID1, aliceUser, "vibe/agent-console"},
		{"mcp discovery", env.bobKey, bobKeyID, bobUser, "vibe/grounded"},
	} {
		resp, body := env.chat(t, tc.secret, tc.model, false)
		if resp.StatusCode == http.StatusTooManyRequests || resp.Header.Get("x-ratelimit-remaining-requests") != "0" {
			t.Fatalf("%s: first request %d %v %s", tc.name, resp.StatusCode, resp.Header, body)
		}
		resp, body = env.chat(t, tc.secret, tc.model, false)
		wantConsoleError(t, resp, body, http.StatusTooManyRequests, "rate_limit_exceeded")
		// The served request is settled with the usage it was logged with, not left at
		// its admission estimate.
		env.waitLogged(t, tc.user, 2)
		from, to := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
		total, err := env.db.ConsoleUsageTotals(ctx, store.ConsoleScope{UserID: tc.user, KeyIDs: []string{tc.keyID}}, from, to, "")
		if err != nil || total.TotalTokens <= 0 {
			t.Fatalf("%s: logged usage %+v (err %v)", tc.name, total, err)
		}
		waitFor(t, 5*time.Second, func() bool {
			_, tokens := env.server.keyLimiter.current(tc.keyID, time.Now().Unix())
			return tokens == total.TotalTokens
		})
	}
}

// The gateway's own x-ratelimit-* headers describe its per-key limit. When it sets them,
// the upstream's headers of the same family (which describe the gateway's provider
// account) are dropped rather than appended as second values; with the limiter off the
// upstream's pass through untouched, as they always did.
func TestUpstreamRateLimitHeadersYieldToTheGateways(t *testing.T) {
	upstream := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-ratelimit-limit-requests", "10000")
		w.Header().Set("x-ratelimit-remaining-requests", "9999")
		w.Header().Set("x-ratelimit-limit-tokens", "2000000")
		consoleUpstream(w, r)
	}
	env := &consoleEnv{captureEnv: newCaptureEnv(t, upstream, func(cfg *config.Config) {
		cfg.Auth.Enabled, cfg.Auth.JWTSecret, cfg.Auth.AccessTokenTTL = true, consoleSessionSecret, time.Hour
	})}
	secret := "pcg" + "_ratelimit-headers"
	if err := env.db.UpsertAPIKey(context.Background(), store.APIKeyRecord{ID: "key_headers", Name: "h", KeyHash: hashProxyKey(secret), UserID: "usr_headers", Status: "active", Role: "developer", Scopes: []string{"chat:completion"}, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	for _, stream := range []bool{false, true} {
		env.server.limitsRuntime.Store(&config.LimitsConfig{})
		resp, body := env.chat(t, secret, "test-model", stream)
		if resp.StatusCode != 200 || fmt.Sprint(resp.Header.Values("X-Ratelimit-Remaining-Requests")) != "[9999]" ||
			fmt.Sprint(resp.Header.Values("X-Ratelimit-Limit-Requests")) != "[10000]" || fmt.Sprint(resp.Header.Values("X-Ratelimit-Limit-Tokens")) != "[2000000]" {
			t.Fatalf("limiter off, stream=%v: %d %v %s", stream, resp.StatusCode, resp.Header, body)
		}

		env.server.limitsRuntime.Store(&config.LimitsConfig{KeyRPM: 50})
		resp, body = env.chat(t, secret, "test-model", stream)
		if resp.StatusCode != 200 || len(resp.Header.Values("X-Ratelimit-Remaining-Requests")) != 1 || resp.Header.Get("X-Ratelimit-Limit-Requests") != "50" ||
			len(resp.Header.Values("X-Ratelimit-Limit-Requests")) != 1 || resp.Header.Get("X-Ratelimit-Remaining-Requests") == "9999" ||
			len(resp.Header.Values("X-Ratelimit-Limit-Tokens")) != 0 {
			t.Fatalf("limiter on, stream=%v: %d %v %s", stream, resp.StatusCode, resp.Header, body)
		}
		env.server.keyLimiter.reset()
	}
}

// IP quotas are enforced on the address a request comes from, which the console cannot
// know for a request not yet sent. It shows those of the address the caller's keys last
// sent from, which is what their next request from the same place is measured against.
func TestUserConsoleLimitsShowTheQuotaOfTheLastRequestAddress(t *testing.T) {
	env := newConsoleEnv(t, nil)
	ctx := context.Background()
	for _, q := range []store.QuotaRecord{
		{ID: "q_ip_mine", Scope: "ip", ScopeValue: "127.0.0.1", Period: "daily", TokenLimit: 1000, Enabled: true},
		{ID: "q_ip_other", Scope: "ip", ScopeValue: "203.0.113.9", Period: "daily", TokenLimit: 5, Enabled: true},
	} {
		if err := env.db.UpsertQuota(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	ipQuotas := func(token string) map[string]int64 {
		t.Helper()
		var limits consoleLimitsJSONBody
		env.getJSON(t, token, "/me/limits", &limits)
		out := map[string]int64{}
		for _, q := range limits.Quotas {
			if q.Scope == "ip" {
				if q.ScopeLabel != "127.0.0.1" {
					t.Fatalf("ip quota label %q", q.ScopeLabel)
				}
				out[q.ID] = q.UsedTokens
			}
		}
		return out
	}
	if got := ipQuotas(env.alice); len(got) != 0 {
		t.Fatalf("before any request: %v", got)
	}
	if resp, body := env.chat(t, env.aliceKey1, "test-model", false); resp.StatusCode != 200 {
		t.Fatalf("chat: %d %s", resp.StatusCode, body)
	}
	env.waitLogged(t, aliceUser, 1)
	if got := ipQuotas(env.alice); len(got) != 1 || got["q_ip_mine"] != consoleTotal {
		t.Fatalf("after a request from 127.0.0.1: %v", got)
	}
	// Bob has sent nothing, so no address is known for him.
	if got := ipQuotas(env.bob); len(got) != 0 {
		t.Fatalf("bob: %v", got)
	}
}
