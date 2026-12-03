package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func seedLimitFixture(t *testing.T, db *SQLStore) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	for _, u := range []AuthUser{
		{ID: "u_lim_a", Email: "a@example.test", Name: "A", Role: "developer", Status: "active", PasswordHash: "x"},
		{ID: "u_lim_b", Email: "b@example.test", Name: "B", Role: "developer", Status: "active", PasswordHash: "x"},
	} {
		if err := db.CreateAuthUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []APIKeyRecord{
		{ID: "k_lim_a1", Name: "a1", KeyHash: "h-a1", UserID: "u_lim_a", Team: "red", Status: "active", CreatedAt: now},
		{ID: "k_lim_a2", Name: "a2", KeyHash: "h-a2", UserID: "u_lim_a", Team: "red", Status: "active", CreatedAt: now},
		{ID: "k_lim_b1", Name: "b1", KeyHash: "h-b1", UserID: "u_lim_b", Team: "blue", Status: "active", CreatedAt: now},
	} {
		if err := db.UpsertAPIKey(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
}

func insertLimitRequest(t *testing.T, db *SQLStore, id, keyID string, at time.Time, tokens int, cost float64) {
	t.Helper()
	if err := db.InsertLogRecord(context.Background(), LogRecord{
		Request: RequestLog{ID: id, TraceID: "t-" + id, APIKeyID: keyID, Model: "m", Provider: "p", Endpoint: "/v1/chat/completions",
			StatusCode: 200, CreatedAt: at},
		Usage: &TokenUsage{ID: "u-" + id, RequestID: id, PromptTokens: tokens, TotalTokens: tokens, EstimatedCost: cost, Currency: "KRW", CreatedAt: at},
	}); err != nil {
		t.Fatal(err)
	}
}

// A user's usage is the sum over every key the user owns, from the day totals and from
// the exact aggregate alike, and in-flight reservations are grouped by user too.
func TestUserScopeUsageSumsTheUsersKeys(t *testing.T) {
	db := openStoreForTest(t)
	defer db.Close()
	seedLimitFixture(t, db)
	now := time.Now().UTC()
	insertLimitRequest(t, db, "r1", "k_lim_a1", now, 10, 5)
	insertLimitRequest(t, db, "r2", "k_lim_a2", now, 20, 7)
	insertLimitRequest(t, db, "r3", "k_lim_b1", now, 40, 100)

	ctx := context.Background()
	local := now.In(seoulZone)
	dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, seoulZone)
	for _, since := range []time.Time{dayStart, now.Add(-time.Hour)} { // day totals, then the exact path
		requests, cost, tokens, err := db.UsageForPeriod(ctx, UsageFilter{Scope: "user", ScopeValue: "u_lim_a", Since: since})
		if err != nil {
			t.Fatal(err)
		}
		if requests != 2 || tokens != 30 || cost != 12 {
			t.Fatalf("since %v: user usage = %d requests, %d tokens, %v KRW; want 2, 30, 12", since, requests, tokens, cost)
		}
	}
	if err := db.ReserveQuota(ctx, QuotaReservation{RequestID: "inflight", APIKeyID: "k_lim_a2", Tokens: 3, CostKRW: 1.5, ExpiresAt: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	live, err := db.LiveReservations(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := live["user"]["u_lim_a"]; got.Tokens != 3 || got.CostKRW != 1.5 {
		t.Fatalf("user reservation = %+v", got)
	}
	if _, ok := live["user"]["u_lim_b"]; ok {
		t.Fatal("another user's reservations were counted")
	}
	tokens, cost, err := db.ReservedUsage(ctx, "user", "u_lim_a", now)
	if err != nil || tokens != 3 || cost != 1.5 {
		t.Fatalf("ReservedUsage(user) = %d, %v, %v", tokens, cost, err)
	}
}

func TestApplyLimitChangesIsOneAtomicRevisionCheckedWrite(t *testing.T) {
	db := openStoreForTest(t)
	defer db.Close()
	seedLimitFixture(t, db)
	ctx := context.Background()
	// Two monthly rows from the older quota screen: the change keeps one and drops the other.
	for _, q := range []QuotaRecord{
		{ID: "q_old_1", Scope: "user", ScopeValue: "u_lim_a", Period: "monthly", KRWLimit: 10, Enabled: false, CreatedAt: time.Now().Add(-time.Hour)},
		{ID: "q_old_2", Scope: "user", ScopeValue: "u_lim_a", Period: "monthly", TokenLimit: 99, Enabled: true},
	} {
		if err := db.UpsertQuota(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	before, err := db.LimitTargetState(ctx, "user", "u_lim_a")
	if err != nil {
		t.Fatal(err)
	}
	ids := 0
	newID := func() string { ids++; return "q_new_" + string(rune('0'+ids)) }
	rpm := &LimitRateValue{Value: 30}
	monthly := &LimitQuotaValue{KRWLimit: 5000}
	daily := &LimitQuotaValue{TokenLimit: 1000}
	change := LimitTargetChange{Scope: "user", ScopeValue: "u_lim_a", ExpectedRevision: before.Revision,
		Monthly: monthly, Daily: daily, RPM: rpm, TPM: &LimitRateValue{Inherit: true}}

	// A preview writes nothing.
	preview, err := db.ApplyLimitChanges(ctx, []LimitTargetChange{change}, "admin", true, newID, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview) != 1 || preview[0].After.Revision == before.Revision || preview[0].After.RateOverride == nil {
		t.Fatalf("preview = %+v", preview)
	}
	if state, _ := db.LimitTargetState(ctx, "user", "u_lim_a"); state.Revision != before.Revision {
		t.Fatal("a dry run changed the stored state")
	}

	var audited []LimitChangeResult
	results, err := db.ApplyLimitChanges(ctx, []LimitTargetChange{change}, "admin", false, newID, func(r []LimitChangeResult) AdminAuditLog {
		audited = r
		return AdminAuditLog{ID: "audit_lim_1", AdminID: "admin", Action: "limits.user.update"}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	after := results[0].After
	if len(audited) != 1 || audited[0].After.Revision != after.Revision {
		t.Fatal("the audit did not see the committed result")
	}
	var monthlyRows, dailyRows int
	for _, q := range after.Quotas {
		switch q.Period {
		case "monthly":
			monthlyRows++
			if q.ID != "q_old_1" || q.KRWLimit != 5000 || q.TokenLimit != 0 || !q.Enabled {
				t.Fatalf("monthly row = %+v; want the oldest row kept, updated and enabled", q)
			}
		case "daily":
			dailyRows++
			if q.TokenLimit != 1000 || !strings.HasPrefix(q.ID, "q_new_") {
				t.Fatalf("daily row = %+v", q)
			}
		}
	}
	if monthlyRows != 1 || dailyRows != 1 {
		t.Fatalf("quota rows = %d monthly, %d daily", monthlyRows, dailyRows)
	}
	o := after.RateOverride
	if o == nil || o.RPM == nil || *o.RPM != 30 || o.TPM != nil || o.UpdatedBy != "admin" {
		t.Fatalf("override = %+v", o)
	}
	// The quota cache saw the change at once.
	active, err := db.ActiveQuotasFor(ctx, "user", "u_lim_a")
	if err != nil || len(active) != 2 {
		t.Fatalf("active user quotas = %v, %v", active, err)
	}

	// The old revision is refused, and nothing of the refused change is written.
	stale := change
	stale.Monthly = &LimitQuotaValue{KRWLimit: 1}
	if _, err := db.ApplyLimitChanges(ctx, []LimitTargetChange{stale}, "admin", false, newID, func([]LimitChangeResult) AdminAuditLog {
		return AdminAuditLog{ID: "audit_lim_2", AdminID: "admin", Action: "limits.user.update"}
	}, nil); !errors.Is(err, ErrLimitConflict) {
		t.Fatalf("stale revision: err = %v", err)
	}

	// Removing everything leaves no quota rows and no override row.
	clear := LimitTargetChange{Scope: "user", ScopeValue: "u_lim_a", ExpectedRevision: after.Revision,
		Monthly: &LimitQuotaValue{}, Daily: &LimitQuotaValue{}, RPM: &LimitRateValue{Inherit: true}}
	results, err = db.ApplyLimitChanges(ctx, []LimitTargetChange{clear}, "admin", false, newID, func([]LimitChangeResult) AdminAuditLog {
		return AdminAuditLog{ID: "audit_lim_3", AdminID: "admin", Action: "limits.user.update"}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(results[0].After.Quotas) != 0 || results[0].After.RateOverride != nil {
		t.Fatalf("after clearing = %+v", results[0].After)
	}
	overrides, err := db.ListRateLimitOverrides(ctx)
	if err != nil || len(overrides) != 0 {
		t.Fatalf("overrides = %v, %v", overrides, err)
	}

	// A bulk change naming a missing target writes nothing for the others either.
	budget := 250.0
	_, err = db.ApplyLimitChanges(ctx, []LimitTargetChange{
		{Scope: "api_key", ScopeValue: "k_lim_a1", BudgetLimitKRW: &budget},
		{Scope: "api_key", ScopeValue: "k_missing", BudgetLimitKRW: &budget},
	}, "admin", false, newID, func([]LimitChangeResult) AdminAuditLog {
		return AdminAuditLog{ID: "audit_lim_4", AdminID: "admin", Action: "limits.bulk"}
	}, nil)
	if !errors.Is(err, ErrLimitTargetNotFound) {
		t.Fatalf("missing target: err = %v", err)
	}
	key, _, _ := db.GetAPIKey(ctx, "k_lim_a1")
	if key.BudgetLimitKRW != 0 {
		t.Fatal("a failed bulk change was partly applied")
	}
}

func TestLimitPagesSortAndScope(t *testing.T) {
	db := openStoreForTest(t)
	defer db.Close()
	seedLimitFixture(t, db)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := db.UpsertAuthTeam(ctx, AuthTeam{ID: "red", Name: "Red", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertMembership(ctx, UserTeamMembership{UserID: "u_lim_a", TeamID: "red", Role: "developer", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	insertLimitRequest(t, db, "s1", "k_lim_a1", now, 10, 5)
	insertLimitRequest(t, db, "s2", "k_lim_b1", now, 10, 50)
	if err := db.UpsertQuota(ctx, QuotaRecord{ID: "q_ratio", Scope: "user", ScopeValue: "u_lim_a", Period: "monthly", KRWLimit: 10, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	local := now.In(seoulZone)
	monthDay := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, seoulZone).Format("2006-01-02")
	page, err := db.ListLimitUsers(ctx, LimitUserQuery{Limit: 10, Sort: LimitPageSort{Field: "spend", Desc: true}, MonthStartDay: monthDay, ThrottledSince: now.Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || page.Rows[0].ID != "u_lim_b" || page.Rows[0].MonthCost != 50 || page.Rows[1].KeyCount != 2 {
		t.Fatalf("by spend = %+v", page)
	}
	page, err = db.ListLimitUsers(ctx, LimitUserQuery{Limit: 10, Sort: LimitPageSort{Field: "spend_ratio", Desc: true}, MonthStartDay: monthDay, ThrottledSince: now})
	if err != nil || page.Rows[0].ID != "u_lim_a" {
		t.Fatalf("by spend ratio = %+v, %v", page, err)
	}
	team := "red"
	page, err = db.ListLimitUsers(ctx, LimitUserQuery{Limit: 10, ScopeTeam: &team, MonthStartDay: monthDay, ThrottledSince: now})
	if err != nil || page.Total != 1 || page.Rows[0].ID != "u_lim_a" {
		t.Fatalf("team scope = %+v, %v", page, err)
	}
	keys, err := db.ListLimitKeys(ctx, LimitKeyQuery{Limit: 10, ScopeTeams: []string{"red", "Red"}, MonthStartDay: monthDay, ThrottledSince: now})
	if err != nil || keys.Total != 2 {
		t.Fatalf("keys of red = %+v, %v", keys, err)
	}
	keys, err = db.ListLimitKeys(ctx, LimitKeyQuery{Limit: 10, ScopeTeams: []string{}, MonthStartDay: monthDay, ThrottledSince: now})
	if err != nil || keys.Total != 0 {
		t.Fatalf("an empty team scope must see nothing: %+v, %v", keys, err)
	}
	keys, err = db.ListLimitKeys(ctx, LimitKeyQuery{Limit: 10, Search: "b1", Sort: LimitPageSort{Field: "spend", Desc: true}, MonthStartDay: monthDay, ThrottledSince: now})
	if err != nil || keys.Total != 1 || keys.Rows[0].UserEmail != "b@example.test" || keys.Rows[0].MonthCost != 50 {
		t.Fatalf("key search = %+v, %v", keys, err)
	}
	if _, err := db.ListLimitUsers(ctx, LimitUserQuery{Limit: 10, Sort: LimitPageSort{Field: "password_hash"}}); !errors.Is(err, ErrInvalidLimitQuery) {
		t.Fatalf("unknown sort: %v", err)
	}
}
