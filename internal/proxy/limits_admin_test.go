package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

// Limit administration (admin_limits.go, rate_limit_overrides.go): a user quota across all
// of a user's keys, per-user and per-key rate overrides, and the admin API that manages
// both. The console fixture runs alice (two keys, team-red) and bob (one key, team-blue);
// every successful test-model call costs 18 KRW and 15 tokens.

func intp(v int) *int { return &v }

func TestResolveRateLimitPrecedence(t *testing.T) {
	lim := config.LimitsConfig{KeyRPM: 10, KeyTPM: 1000}
	set := newRateOverrideSet([]store.RateLimitOverride{
		{Scope: "user", ScopeValue: "u1", RPM: intp(5)},               // tpm inherits
		{Scope: "api_key", ScopeValue: "k1", TPM: intp(0)},            // tpm unlimited, rpm inherits
		{Scope: "api_key", ScopeValue: "k2", RPM: intp(50)},           // a key of a user with no override
		{Scope: "user", ScopeValue: "u2", RPM: intp(0), TPM: intp(0)}, // unlimited, no user cap
	})
	cases := []struct {
		name                 string
		key, user            string
		rpm, tpm             int
		rpmSource, tpmSource string
		userRPM, userTPM     int
	}{
		{"default only", "k9", "u9", 10, 1000, rateSourceDefault, rateSourceDefault, 0, 0},
		{"user override, key inherits it", "k3", "u1", 5, 1000, rateSourceUser, rateSourceDefault, 5, 0},
		{"key override wins per dimension", "k1", "u1", 5, 0, rateSourceUser, rateSourceKey, 5, 0},
		{"key override without a user override", "k2", "", 50, 1000, rateSourceKey, rateSourceDefault, 0, 0},
		{"user unlimited lifts the default and caps nothing", "k4", "u2", 0, 0, rateSourceUser, rateSourceUser, 0, 0},
	}
	for _, c := range cases {
		e := resolveRateLimit(lim, set, c.key, c.user)
		if e.KeyRPM != c.rpm || e.KeyTPM != c.tpm || e.KeyRPMSource != c.rpmSource || e.KeyTPMSource != c.tpmSource ||
			e.UserRPM != c.userRPM || e.UserTPM != c.userTPM {
			t.Errorf("%s: %+v", c.name, e)
		}
	}
	if newRateOverrideSet(nil) != nil {
		t.Fatal("no overrides must be a nil set: the disabled path tests for nil")
	}
}

// limitsDetail is the part of a detail response the tests read.
type limitsDetail struct {
	Revision string `json:"revision"`
	Own      struct {
		Monthly *struct {
			LimitKRW float64 `json:"limit_krw"`
		} `json:"monthly"`
		RateOverride *struct {
			RPM *int `json:"rpm"`
			TPM *int `json:"tpm"`
		} `json:"rate_override"`
		BudgetLimitKRW *float64 `json:"budget_limit_krw"`
	} `json:"own"`
	Row struct {
		Quotas []struct {
			Scope   string  `json:"scope"`
			Own     bool    `json:"own"`
			UsedKRW float64 `json:"used_krw"`
		} `json:"quotas"`
		RateLimit struct {
			RPM          int    `json:"rpm"`
			RPMSource    string `json:"rpm_source"`
			UserRPM      int    `json:"user_rpm"`
			InheritedRPM int    `json:"inherited_rpm"`
			Throttled    int64  `json:"throttled_24h"`
		} `json:"rate_limit"`
	} `json:"row"`
}

func (e *consoleEnv) limitsDetail(t *testing.T, token, path string) limitsDetail {
	t.Helper()
	var d limitsDetail
	e.getJSON(t, token, path, &d)
	return d
}

func errorCode(t *testing.T, body []byte) string {
	t.Helper()
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &payload)
	return payload.Error.Code
}

func TestUserQuotaCountsEveryKeyOfTheUserAndNoOneElse(t *testing.T) {
	env := newConsoleEnv(t, nil)
	d := env.limitsDetail(t, env.admin, "/admin/limits/users/"+aliceUser)
	// 30 KRW a month for alice: one call (18) is under it, the second takes her to 36.
	resp, body := env.call(t, http.MethodPut, env.admin, "/admin/limits/users/"+aliceUser, map[string]any{
		"revision": d.Revision, "monthly": map[string]any{"limit_krw": 30},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT: %d %s", resp.StatusCode, body)
	}
	if resp, body := env.chat(t, env.aliceKey1, "test-model", false); resp.StatusCode != http.StatusOK {
		t.Fatalf("first call: %d %s", resp.StatusCode, body)
	}
	env.waitLogged(t, aliceUser, 1)
	if resp, body := env.chat(t, env.aliceKey2, "test-model", false); resp.StatusCode != http.StatusOK {
		t.Fatalf("second call, other key: %d %s", resp.StatusCode, body)
	}
	env.waitLogged(t, aliceUser, 2)
	for _, secret := range []string{env.aliceKey1, env.aliceKey2} {
		resp, body := env.chat(t, secret, "test-model", false)
		if resp.StatusCode != http.StatusTooManyRequests || errorCode(t, body) != "krw_limit_exceeded" {
			t.Fatalf("over the user quota: %d %s", resp.StatusCode, body)
		}
		if got := resp.Header.Get("X-Quota-Scope"); got != "user:"+aliceUser+":monthly" {
			t.Fatalf("X-Quota-Scope = %q", got)
		}
	}
	if resp, body := env.chat(t, env.bobKey, "test-model", false); resp.StatusCode != http.StatusOK {
		t.Fatalf("bob was limited by alice's quota: %d %s", resp.StatusCode, body)
	}

	// The admin row and alice's own console show the same usage enforcement refused on.
	d = env.limitsDetail(t, env.admin, "/admin/limits/users/"+aliceUser)
	if d.Own.Monthly == nil || d.Own.Monthly.LimitKRW != 30 {
		t.Fatalf("own monthly = %+v", d.Own.Monthly)
	}
	adminUsed := -1.0
	for _, q := range d.Row.Quotas {
		if q.Scope == "user" && q.Own {
			adminUsed = q.UsedKRW
		}
	}
	var me consoleLimitsJSONBody
	env.getJSON(t, env.alice, "/me/limits", &me)
	meUsed := -2.0
	for _, q := range me.Quotas {
		if q.Scope == "user" {
			meUsed = q.UsedKRW
			if q.ScopeLabel != "alice@example.test" || q.LimitKRW != 30 {
				t.Fatalf("/me/limits user quota = %+v", q)
			}
		}
	}
	if adminUsed != 2*costTestModel || meUsed != adminUsed {
		t.Fatalf("used: admin %v, /me %v; want %v", adminUsed, meUsed, 2*costTestModel)
	}
}

func TestUserQuotaCountsInFlightReservations(t *testing.T) {
	env := newConsoleEnv(t, nil)
	ctx := context.Background()
	env.server.quotaRuntime.Store(&config.QuotaConfig{ReservationsEnabled: true})
	if err := env.db.UpsertQuota(ctx, store.QuotaRecord{ID: "q_user_res", Scope: "user", ScopeValue: aliceUser, Period: "daily",
		KRWLimit: 30, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	// Another of alice's keys has a request in flight expected to cost 40.
	if err := env.db.ReserveQuota(ctx, store.QuotaReservation{RequestID: "res-alice", APIKeyID: aliceKeyID2, CostKRW: 40,
		ExpiresAt: time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	d, err := env.server.checkQuotas(ctx, aliceKeyID1, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.Allowed || d.Quota.ID != "q_user_res" || d.ReservedCostKRW != 40 {
		t.Fatalf("alice's other key's reservation was not counted: %+v", d)
	}
	if d, err := env.server.checkQuotas(ctx, bobKeyID, "", nil); err != nil || !d.Allowed {
		t.Fatalf("bob: %+v %v", d, err)
	}
}

func TestRateOverridesKeyBeforeUserBeforeDefaultAndUserCapsAllKeys(t *testing.T) {
	env := newConsoleEnv(t, nil)
	// A default of 1 request a minute per key.
	env.server.limitsRuntime.Store(&config.LimitsConfig{KeyRPM: 1})
	put := func(path string, body map[string]any) {
		t.Helper()
		d := env.limitsDetail(t, env.admin, path)
		body["revision"] = d.Revision
		if resp, raw := env.call(t, http.MethodPut, env.admin, path, body); resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT %s: %d %s", path, resp.StatusCode, raw)
		}
	}
	// Alice may send 2 a minute across her keys; bob's key may send 3.
	put("/admin/limits/users/"+aliceUser, map[string]any{"rpm": map[string]any{"mode": "value", "value": 2}})
	put("/admin/limits/keys/"+bobKeyID, map[string]any{"rpm": map[string]any{"mode": "value", "value": 3}})

	for i, secret := range []string{env.aliceKey1, env.aliceKey2} {
		if resp, body := env.chat(t, secret, "test-model", false); resp.StatusCode != http.StatusOK {
			t.Fatalf("alice call %d: %d %s", i, resp.StatusCode, body)
		}
	}
	// Each key has used 1 of its 2, but together they used the user's 2.
	resp, body := env.chat(t, env.aliceKey1, "test-model", false)
	if resp.StatusCode != http.StatusTooManyRequests || errorCode(t, body) != rateLimitErrorCode ||
		!strings.Contains(string(body), "this user") || resp.Header.Get("Retry-After") == "" ||
		resp.Header.Get("x-ratelimit-limit-requests") != "2" {
		t.Fatalf("user cap: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	// The refusal was taken back from the key's own bucket.
	if requests, _ := env.server.keyLimiter.current(aliceKeyID1, time.Now().Unix()); requests != 1 {
		t.Fatalf("alice key 1 counts %d requests after a user refusal", requests)
	}
	for i := 0; i < 3; i++ {
		if resp, body := env.chat(t, env.bobKey, "test-model", false); resp.StatusCode != http.StatusOK {
			t.Fatalf("bob call %d under his key override: %d %s", i, resp.StatusCode, body)
		}
	}
	resp, body = env.chat(t, env.bobKey, "test-model", false)
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body), "this API key") {
		t.Fatalf("bob's fourth: %d %s", resp.StatusCode, body)
	}

	// The console reports what the caller is limited to.
	var rate struct {
		Limits struct {
			RPM       int    `json:"rpm"`
			RPMSource string `json:"rpm_source"`
			UserRPM   int    `json:"user_rpm"`
		} `json:"limits"`
		UserCap *struct {
			RPM        int   `json:"rpm"`
			CurrentRPM int64 `json:"current_rpm"`
		} `json:"user_cap"`
		Keys []struct {
			KeyID     string `json:"key_id"`
			RPM       int    `json:"rpm"`
			RPMSource string `json:"rpm_source"`
		} `json:"keys"`
	}
	env.getJSON(t, env.alice, "/me/rate-limits", &rate)
	if rate.Limits.RPM != 2 || rate.Limits.RPMSource != "user" || rate.Limits.UserRPM != 2 || rate.UserCap == nil ||
		rate.UserCap.RPM != 2 || rate.UserCap.CurrentRPM != 2 || len(rate.Keys) != 2 || rate.Keys[0].RPM != 2 || rate.Keys[0].RPMSource != "user" {
		t.Fatalf("alice /me/rate-limits = %+v", rate)
	}
	env.getJSON(t, env.bob, "/me/rate-limits", &rate)
	if rate.Limits.RPM != 1 || rate.Limits.RPMSource != "default" || rate.UserCap != nil || rate.Keys[0].RPM != 3 || rate.Keys[0].RPMSource != "api_key" {
		t.Fatalf("bob /me/rate-limits = %+v", rate)
	}
	// The admin row says the same, with the throttled count.
	env.waitLogged(t, bobUser, 4)
	d := env.limitsDetail(t, env.admin, "/admin/limits/keys/"+bobKeyID)
	if d.Row.RateLimit.RPM != 3 || d.Row.RateLimit.RPMSource != "api_key" || d.Row.RateLimit.InheritedRPM != 1 || d.Row.RateLimit.Throttled != 1 {
		t.Fatalf("bob key row = %+v", d.Row.RateLimit)
	}
}

func TestRateOverridesReloadWithoutARequestPathRead(t *testing.T) {
	env := newConsoleEnv(t, func(cfg *config.Config) { cfg.RuntimeReloadInterval = 20 * time.Millisecond })
	if env.server.rateOverrides.Load() != nil {
		t.Fatal("a database without overrides must leave the set nil")
	}
	// Another instance writes an override straight to the database: this instance picks
	// it up from its periodic reload.
	if _, err := env.db.ApplyLimitChanges(context.Background(), []store.LimitTargetChange{{
		Scope: "api_key", ScopeValue: bobKeyID, RPM: &store.LimitRateValue{Value: 7},
	}}, "other-pod", false, func() string { return "unused" }, func([]store.LimitChangeResult) store.AdminAuditLog {
		return store.AdminAuditLog{ID: "audit-other-pod", AdminID: "other-pod", Action: "limits.api_key.update"}
	}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, func() bool {
		return env.server.effectiveRateLimit(bobKeyID, bobUser).KeyRPM == 7
	})
	// Removing it through the API applies at once on this instance and leaves the set nil.
	d := env.limitsDetail(t, env.admin, "/admin/limits/keys/"+bobKeyID)
	resp, body := env.call(t, http.MethodPut, env.admin, "/admin/limits/keys/"+bobKeyID, map[string]any{
		"revision": d.Revision, "rpm": map[string]any{"mode": "inherit"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT: %d %s", resp.StatusCode, body)
	}
	if env.server.rateOverrides.Load() != nil {
		t.Fatal("the override set was not reloaded after the change")
	}
}

func TestLimitsAdminValidationConflictAndAudit(t *testing.T) {
	env := newConsoleEnv(t, nil)
	path := "/admin/limits/keys/" + aliceKeyID1
	d := env.limitsDetail(t, env.admin, path)
	for name, body := range map[string]any{
		"no revision":        map[string]any{"monthly": map[string]any{"limit_krw": 1}},
		"negative":           map[string]any{"revision": d.Revision, "monthly": map[string]any{"limit_krw": -1}},
		"fractional tokens":  map[string]any{"revision": d.Revision, "daily": map[string]any{"limit_tokens": 1.5}},
		"unknown field":      map[string]any{"revision": d.Revision, "monthly_krw": 1},
		"bad mode":           map[string]any{"revision": d.Revision, "rpm": map[string]any{"mode": "lots"}},
		"value without one":  map[string]any{"revision": d.Revision, "rpm": map[string]any{"mode": "value"}},
		"nothing to change":  map[string]any{"revision": d.Revision},
		"budget on a user":   nil,
		"not json":           "{",
		"rpm over the bound": map[string]any{"revision": d.Revision, "rpm": map[string]any{"mode": "value", "value": 1e9}},
	} {
		target := path
		if body == nil {
			target, body = "/admin/limits/users/"+aliceUser, map[string]any{"revision": "x", "budget_limit_krw": 5}
		}
		if resp, raw := env.call(t, http.MethodPut, env.admin, target, body); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, resp.StatusCode, raw)
		}
	}

	resp, raw := env.call(t, http.MethodPut, env.admin, path, map[string]any{
		"revision": d.Revision, "monthly": map[string]any{"limit_krw": 500, "limit_tokens": 100000},
		"tpm": map[string]any{"mode": "unlimited"}, "budget_limit_krw": 25, "note": "pilot",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT: %d %s", resp.StatusCode, raw)
	}
	var saved limitsDetail
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Own.BudgetLimitKRW == nil || *saved.Own.BudgetLimitKRW != 25 || saved.Own.RateOverride == nil ||
		saved.Own.RateOverride.TPM == nil || *saved.Own.RateOverride.TPM != 0 || saved.Own.RateOverride.RPM != nil {
		t.Fatalf("saved = %+v", saved.Own)
	}
	key, _, _ := env.db.GetAPIKey(context.Background(), aliceKeyID1)
	if key.BudgetLimitKRW != 25 {
		t.Fatalf("budget_limit_krw = %v", key.BudgetLimitKRW)
	}
	// The same revision again is stale now: 409, and nothing changes.
	resp, raw = env.call(t, http.MethodPut, env.admin, path, map[string]any{"revision": d.Revision, "budget_limit_krw": 1})
	if resp.StatusCode != http.StatusConflict || errorCode(t, raw) != "limit_conflict" {
		t.Fatalf("stale revision: %d %s", resp.StatusCode, raw)
	}
	if key, _, _ := env.db.GetAPIKey(context.Background(), aliceKeyID1); key.BudgetLimitKRW != 25 {
		t.Fatal("a refused change was written")
	}
	logs, err := env.db.ListAdminAudit(context.Background(), 50)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range logs {
		if l.Action == "limits.api_key.update" {
			found = true
			if !strings.Contains(l.BeforeValue, `"budget_limit_krw":0`) || !strings.Contains(l.AfterValue, `"budget_limit_krw":25`) ||
				!strings.Contains(l.AfterValue, `"krw_limit":500`) {
				t.Fatalf("audit before/after = %s / %s", l.BeforeValue, l.AfterValue)
			}
		}
	}
	if !found {
		t.Fatal("no audit row for the change")
	}
	if resp, raw := env.call(t, http.MethodGet, env.admin, "/admin/limits/keys/key_missing", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing key: %d %s", resp.StatusCode, raw)
	}
}

func TestLimitsBulkPreviewThenApply(t *testing.T) {
	env := newConsoleEnv(t, nil)
	body := map[string]any{
		"scope": "api_key", "ids": []string{aliceKeyID1, aliceKeyID2},
		"change":  map[string]any{"monthly": map[string]any{"limit_krw": 1000}, "rpm": map[string]any{"mode": "value", "value": 60}},
		"dry_run": true,
	}
	var preview struct {
		DryRun   bool `json:"dry_run"`
		Affected int  `json:"affected"`
		Changed  int  `json:"changed"`
		Targets  []struct {
			ID     string `json:"id"`
			Label  string `json:"label"`
			Before struct {
				Monthly *struct{} `json:"monthly"`
			} `json:"before"`
			After struct {
				Monthly *struct {
					LimitKRW float64 `json:"limit_krw"`
				} `json:"monthly"`
			} `json:"after"`
		} `json:"targets"`
	}
	resp, raw := env.call(t, http.MethodPost, env.admin, "/admin/limits/bulk", body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("preview: %d %s", resp.StatusCode, raw)
	}
	if err := json.Unmarshal(raw, &preview); err != nil {
		t.Fatal(err)
	}
	if !preview.DryRun || preview.Affected != 2 || preview.Changed != 2 || preview.Targets[0].Before.Monthly != nil ||
		preview.Targets[0].After.Monthly == nil || preview.Targets[0].After.Monthly.LimitKRW != 1000 || preview.Targets[0].Label == "" {
		t.Fatalf("preview = %+v", preview)
	}
	if quotas, _ := env.db.ActiveQuotasFor(context.Background(), "api_key", aliceKeyID1); len(quotas) != 0 {
		t.Fatal("a preview wrote quotas")
	}
	for _, a := range env.adminAuditActions(t) {
		if a == "limits.bulk" {
			t.Fatal("a preview was audited as a change")
		}
	}
	body["dry_run"] = false
	if resp, raw := env.call(t, http.MethodPost, env.admin, "/admin/limits/bulk", body); resp.StatusCode != http.StatusOK {
		t.Fatalf("apply: %d %s", resp.StatusCode, raw)
	}
	for _, id := range []string{aliceKeyID1, aliceKeyID2} {
		if quotas, _ := env.db.ActiveQuotasFor(context.Background(), "api_key", id); len(quotas) != 1 || quotas[0].KRWLimit != 1000 {
			t.Fatalf("%s quotas = %+v", id, quotas)
		}
		if e := env.server.effectiveRateLimit(id, aliceUser); e.KeyRPM != 60 || e.KeyRPMSource != rateSourceKey {
			t.Fatalf("%s rate = %+v", id, e)
		}
	}
	logs, _ := env.db.ListAdminAudit(context.Background(), 50)
	audited := 0
	for _, l := range logs {
		if l.Action == "limits.bulk" {
			audited++
			if !strings.Contains(l.AfterValue, aliceKeyID1) || !strings.Contains(l.AfterValue, aliceKeyID2) {
				t.Fatalf("bulk audit lacks the targets: %s", l.AfterValue)
			}
		}
	}
	if audited != 1 {
		t.Fatalf("bulk audit rows = %d; want one for the whole change", audited)
	}
	// Validation: no dry_run, too many ids, a missing target.
	for name, bad := range map[string]map[string]any{
		"no dry_run": {"scope": "user", "ids": []string{aliceUser}, "change": map[string]any{"monthly": nil}},
		"too many":   {"scope": "user", "ids": make([]string, 501), "change": map[string]any{"monthly": nil}, "dry_run": true},
	} {
		if resp, raw := env.call(t, http.MethodPost, env.admin, "/admin/limits/bulk", bad); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, resp.StatusCode, raw)
		}
	}
	missing := map[string]any{"scope": "user", "ids": []string{aliceUser, "usr_missing"}, "change": map[string]any{"monthly": nil}, "dry_run": true}
	if resp, raw := env.call(t, http.MethodPost, env.admin, "/admin/limits/bulk", missing); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing target: %d %s", resp.StatusCode, raw)
	}
}

func TestLimitsTeamAdminSeesAndChangesOnlyItsTeam(t *testing.T) {
	env := newConsoleEnv(t, nil)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, team := range []store.AuthTeam{{ID: aliceTeam, Name: "Red"}, {ID: bobTeam, Name: "Blue"}} {
		team.CreatedAt, team.UpdatedAt = now, now
		if err := env.db.UpsertAuthTeam(ctx, team); err != nil {
			t.Fatal(err)
		}
	}
	for user, team := range map[string]string{aliceUser: aliceTeam, bobUser: bobTeam} {
		if err := env.db.UpsertMembership(ctx, store.UserTeamMembership{UserID: user, TeamID: team, Role: "developer", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	red := issueLLMScopedTestToken(t, env.db, env.server, "usr_red_admin", "team_admin", aliceTeam, []string{"admin:read"}, now)

	var users struct {
		Total int `json:"total"`
		Rows  []struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"rows"`
	}
	env.getJSON(t, red, "/admin/limits/users", &users)
	if users.Total != 1 || users.Rows[0].User.ID != aliceUser {
		t.Fatalf("team admin users = %+v", users)
	}
	var keys struct {
		Total int `json:"total"`
	}
	env.getJSON(t, red, "/admin/limits/keys", &keys)
	if keys.Total != 2 {
		t.Fatalf("team admin keys = %+v", keys)
	}
	// Even asking for the other team's filter does not widen the scope.
	env.getJSON(t, red, "/admin/limits/users?team="+bobTeam, &users)
	if users.Total != 0 {
		t.Fatalf("the team filter widened the scope: %+v", users)
	}
	for _, path := range []string{"/admin/limits/users/" + bobUser, "/admin/limits/keys/" + bobKeyID} {
		if resp, raw := env.call(t, http.MethodGet, red, path, nil); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s: %d %s", path, resp.StatusCode, raw)
		}
		if resp, raw := env.call(t, http.MethodPut, red, path, map[string]any{"revision": "x", "rpm": map[string]any{"mode": "unlimited"}}); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("PUT %s: %d %s", path, resp.StatusCode, raw)
		}
	}
	bulk := map[string]any{"scope": "user", "ids": []string{aliceUser, bobUser}, "change": map[string]any{"rpm": map[string]any{"mode": "unlimited"}}, "dry_run": true}
	if resp, raw := env.call(t, http.MethodPost, red, "/admin/limits/bulk", bulk); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("bulk across teams: %d %s", resp.StatusCode, raw)
	}
	// Its own team's user it may change.
	d := env.limitsDetail(t, red, "/admin/limits/users/"+aliceUser)
	if resp, raw := env.call(t, http.MethodPut, red, "/admin/limits/users/"+aliceUser, map[string]any{
		"revision": d.Revision, "rpm": map[string]any{"mode": "value", "value": 9},
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("own team PUT: %d %s", resp.StatusCode, raw)
	}
	// A team admin whose team is unknown sees nobody, not the users without a team.
	if err := env.db.CreateAuthUser(ctx, store.AuthUser{ID: "usr_loner", Email: "loner@example.test", Role: "developer", PasswordHash: "x"}); err != nil {
		t.Fatal(err)
	}
	for _, team := range []string{"", "team-missing"} {
		lost := issueLLMScopedTestToken(t, env.db, env.server, "usr_lost_admin"+team, "team_admin", team, []string{"admin:read"}, now)
		env.getJSON(t, lost, "/admin/limits/users", &users)
		env.getJSON(t, lost, "/admin/limits/keys", &keys)
		if users.Total != 0 || keys.Total != 0 {
			t.Fatalf("team admin of %q sees %d users and %d keys", team, users.Total, keys.Total)
		}
	}
	// The defaults belong to full administrators.
	var defaults struct {
		Revision string `json:"revision"`
	}
	env.getJSON(t, red, "/admin/limits/defaults", &defaults)
	if resp, raw := env.call(t, http.MethodPut, red, "/admin/limits/defaults", map[string]any{"revision": defaults.Revision, "key_rpm": 5}); resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		t.Fatalf("team admin PUT defaults: %d %s", resp.StatusCode, raw)
	}
}

func TestLimitsReadonlyAdminCannotWrite(t *testing.T) {
	env := newConsoleEnv(t, nil)
	d := env.limitsDetail(t, env.reader, "/admin/limits/users/"+aliceUser)
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPut, "/admin/limits/users/" + aliceUser, map[string]any{"revision": d.Revision, "rpm": map[string]any{"mode": "unlimited"}}},
		{http.MethodPost, "/admin/limits/bulk", map[string]any{"scope": "user", "ids": []string{aliceUser}, "change": map[string]any{"monthly": nil}, "dry_run": true}},
		{http.MethodPut, "/admin/limits/defaults", map[string]any{"revision": "x", "key_rpm": 1}},
	} {
		resp, raw := env.call(t, c.method, env.reader, c.path, c.body)
		if resp.StatusCode != http.StatusForbidden || errorCode(t, raw) != "admin_write_required" {
			t.Fatalf("%s %s: %d %s", c.method, c.path, resp.StatusCode, raw)
		}
	}
}

func TestLimitsDefaultsWriteThroughSettings(t *testing.T) {
	env := newConsoleEnv(t, nil)
	var defaults struct {
		Revision string `json:"revision"`
		Rate     struct {
			KeyRPM       int    `json:"key_rpm"`
			KeyRPMSource string `json:"key_rpm_source"`
		} `json:"rate"`
		UsersWithoutOverride int `json:"users_without_override"`
		Quotas               []struct {
			Period   string  `json:"period"`
			LimitKRW float64 `json:"limit_krw"`
		} `json:"quotas"`
	}
	env.getJSON(t, env.admin, "/admin/limits/defaults", &defaults)
	if defaults.Rate.KeyRPM != 0 || defaults.UsersWithoutOverride != 3 {
		t.Fatalf("defaults = %+v", defaults)
	}
	resp, raw := env.call(t, http.MethodPut, env.admin, "/admin/limits/defaults", map[string]any{
		"revision": defaults.Revision, "key_rpm": 120, "monthly": map[string]any{"limit_krw": 1e6},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT defaults: %d %s", resp.StatusCode, raw)
	}
	if err := json.Unmarshal(raw, &defaults); err != nil {
		t.Fatal(err)
	}
	if defaults.Rate.KeyRPM != 120 || defaults.Rate.KeyRPMSource != "admin" || len(defaults.Quotas) != 1 || defaults.Quotas[0].LimitKRW != 1e6 {
		t.Fatalf("after = %+v", defaults)
	}
	if env.server.limitsConf().KeyRPM != 120 {
		t.Fatal("the runtime setting was not reloaded")
	}
	resp, raw = env.call(t, http.MethodPut, env.admin, "/admin/limits/defaults", map[string]any{"revision": "stale", "key_rpm": 1})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale defaults: %d %s", resp.StatusCode, raw)
	}
}
