package store

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"
)

// consoleSeed is one request of the user console fixtures.
type consoleSeed struct {
	id, key, model, provider string
	at                       time.Time
	status                   int
	errText                  string
	latency, firstChunk      int64
	// prompt, completion, cached, reasoning tokens; a zero total means no usage row.
	usage [4]int
	cost  float64
}

func seedConsoleKey(t *testing.T, db *SQLStore, id, userID, team string) {
	t.Helper()
	if err := db.UpsertAPIKey(context.Background(), APIKeyRecord{ID: id, Name: "name-" + id, KeyHash: "hash-" + id, UserID: userID, Team: team, Status: "active"}); err != nil {
		t.Fatal(err)
	}
}

func seedConsoleRequest(t *testing.T, db *SQLStore, s consoleSeed) {
	t.Helper()
	record := LogRecord{Request: RequestLog{
		ID: s.id, TraceID: "trace-" + s.id, APIKeyID: s.key, Model: s.model, Provider: s.provider, Endpoint: "/v1/chat/completions",
		StatusCode: s.status, Error: s.errText, LatencyMS: s.latency, FirstChunkMS: s.firstChunk, CreatedAt: s.at,
	}}
	if total := s.usage[0] + s.usage[1]; total > 0 {
		record.Usage = &TokenUsage{
			ID: "usage-" + s.id, RequestID: s.id, PromptTokens: s.usage[0], CompletionTokens: s.usage[1], CachedTokens: s.usage[2],
			ReasoningTokens: s.usage[3], TotalTokens: total, EstimatedCost: s.cost, Currency: "KRW", Source: "provider", CreatedAt: s.at,
		}
	}
	if err := db.InsertLogRecord(context.Background(), record); err != nil {
		t.Fatal(err)
	}
}

func consoleAt(t *testing.T, raw string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// consoleFixture seeds two users. User A owns ka1 and ka2 and sent six requests across
// the Seoul days 2026-11-10 and 2026-11-11; user B owns kb1 and sent one large request.
func consoleFixture(t *testing.T, db *SQLStore) (scopeA, scopeB ConsoleScope) {
	t.Helper()
	seedConsoleKey(t, db, "ka1", "user-a", "team-a")
	seedConsoleKey(t, db, "ka2", "user-a", "team-a")
	seedConsoleKey(t, db, "kb1", "user-b", "team-b")
	for _, s := range []consoleSeed{
		// 10:00 KST on the 10th.
		{id: "a1", key: "ka1", model: "m1", provider: "p1", at: consoleAt(t, "2026-11-10T01:00:00Z"), status: 200, latency: 100, firstChunk: 20, usage: [4]int{100, 50, 40, 5}, cost: 1.5},
		// Half a second before Seoul midnight: still the 10th.
		{id: "a2", key: "ka1", model: "m1", provider: "p1", at: consoleAt(t, "2026-11-10T14:59:59.5Z"), status: 200, latency: 300, usage: [4]int{10, 5, 0, 0}, cost: 0.25},
		// Exactly Seoul midnight, stored without a fraction ("…15:00:00Z"): the 11th.
		{id: "a3", key: "ka2", model: "m2", provider: "p2", at: consoleAt(t, "2026-11-10T15:00:00Z"), status: 200, latency: 200, usage: [4]int{200, 100, 0, 0}, cost: 3},
		// 23:30 UTC on the 10th is 08:30 KST on the 11th.
		{id: "a4", key: "ka1", model: "m1", provider: "p1", at: consoleAt(t, "2026-11-10T23:30:00Z"), status: 500, errText: "upstream_500: boom", latency: 50},
		{id: "a5", key: "ka2", model: "m2", provider: "p2", at: consoleAt(t, "2026-11-11T02:00:00.123Z"), status: 429, errText: "rate_limit_exceeded", latency: 1},
		{id: "a6", key: "ka1", at: consoleAt(t, "2026-11-11T03:00:00Z"), status: 429, errText: "token_limit_exceeded"},
		{id: "b1", key: "kb1", model: "m1", provider: "p1", at: consoleAt(t, "2026-11-10T01:00:00Z"), status: 200, latency: 999, usage: [4]int{1000, 1000, 0, 0}, cost: 99},
	} {
		seedConsoleRequest(t, db, s)
	}
	return ConsoleScope{UserID: "user-a", KeyIDs: []string{"ka1", "ka2"}}, ConsoleScope{UserID: "user-b", KeyIDs: []string{"kb1"}}
}

var (
	seoulDay10 = time.Date(2026, 11, 10, 0, 0, 0, 0, seoulZone)
	seoulDay11 = time.Date(2026, 11, 11, 0, 0, 0, 0, seoulZone)
	seoulDay12 = time.Date(2026, 11, 12, 0, 0, 0, 0, seoulZone)
)

func TestConsoleUsageTotalsGroupsAndSeoulDays(t *testing.T) {
	db := openStoreForTest(t)
	ctx := context.Background()
	scopeA, scopeB := consoleFixture(t, db)

	total, err := db.ConsoleUsageTotals(ctx, scopeA, seoulDay10, seoulDay12, "")
	if err != nil {
		t.Fatal(err)
	}
	want := ConsoleUsageRow{Requests: 6, Errors: 3, InputTokens: 310, OutputTokens: 155, CachedTokens: 40, ReasoningTokens: 5,
		TotalTokens: 465, CostKRW: 4.75, LatencyMS: 651, FirstAt: "2026-11-10T01:00:00Z", LastAt: "2026-11-11T03:00:00Z"}
	if total != want {
		t.Fatalf("user A totals\n got %+v\nwant %+v", total, want)
	}

	// The boundary is Seoul midnight to the second: a request at 14:59:59.5Z belongs to
	// the 10th, one stored as exactly 15:00:00Z to the 11th, and one at 23:30Z to the 11th.
	for _, tc := range []struct {
		from, to time.Time
		requests int64
	}{{seoulDay10, seoulDay11, 2}, {seoulDay11, seoulDay12, 4}} {
		got, err := db.ConsoleUsageTotals(ctx, scopeA, tc.from, tc.to, "")
		if err != nil || got.Requests != tc.requests {
			t.Fatalf("day %s: requests=%d err=%v, want %d", tc.from.Format("2006-01-02"), got.Requests, err, tc.requests)
		}
	}

	groups, err := db.ConsoleUsageGroups(ctx, scopeA, seoulDay10, seoulDay12, "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, g := range groups {
		got[strings.Join([]string{g.Day, g.Model, g.Provider, g.KeyID}, "|")] = fmt.Sprintf("%d/%d/%d/%d/%d/%.2f", g.Requests, g.Errors, g.InputTokens, g.OutputTokens, g.TotalTokens, g.CostKRW)
	}
	wantGroups := map[string]string{
		"2026-11-10|m1|p1|ka1":      "2/0/110/55/165/1.75",
		"2026-11-11|m2|p2|ka2":      "2/1/200/100/300/3.00",
		"2026-11-11|m1|p1|ka1":      "1/1/0/0/0/0.00",
		"2026-11-11|(unknown)||ka1": "1/1/0/0/0/0.00",
	}
	if fmt.Sprint(got) != fmt.Sprint(wantGroups) {
		t.Fatalf("groups\n got %v\nwant %v", got, wantGroups)
	}

	// Model filter, including the label of requests that carried no model.
	for model, requests := range map[string]int64{"m1": 3, "m2": 2, "(unknown)": 1, "absent": 0} {
		got, err := db.ConsoleUsageTotals(ctx, scopeA, seoulDay10, seoulDay12, model)
		if err != nil || got.Requests != requests {
			t.Fatalf("model %q: requests=%d err=%v, want %d", model, got.Requests, err, requests)
		}
	}

	// A single key, the other user, and scopes that must match nothing.
	one, _ := db.ConsoleUsageTotals(ctx, ConsoleScope{UserID: "user-a", KeyIDs: []string{"ka2"}}, seoulDay10, seoulDay12, "")
	other, _ := db.ConsoleUsageTotals(ctx, scopeB, seoulDay10, seoulDay12, "")
	if one.Requests != 2 || one.CostKRW != 3 || other.Requests != 1 || other.CostKRW != 99 {
		t.Fatalf("key scope: ka2=%+v userB=%+v", one, other)
	}
	for name, scope := range map[string]ConsoleScope{"empty": {}, "unknown user": {UserID: "nobody"}} {
		got, err := db.ConsoleUsageTotals(ctx, scope, seoulDay10, seoulDay12, "")
		if err != nil || got.Requests != 0 {
			t.Fatalf("%s scope read %d requests (err %v)", name, got.Requests, err)
		}
	}
	// The user-id form (no explicit keys) reaches the same rows through the subquery.
	bySubquery, err := db.ConsoleUsageTotals(ctx, ConsoleScope{UserID: "user-a"}, seoulDay10, seoulDay12, "")
	if err != nil || bySubquery != want {
		t.Fatalf("subquery scope\n got %+v (err %v)\nwant %+v", bySubquery, err, want)
	}

	last, err := db.ConsoleKeyLastUsed(ctx, scopeA, seoulDay10)
	if err != nil || len(last) != 2 || last["ka1"] != "2026-11-11T03:00:00Z" || last["ka2"] != "2026-11-11T02:00:00.123Z" {
		t.Fatalf("last used = %v (err %v)", last, err)
	}
}

func consoleLogIDs(rows []ConsoleLogRow) string {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return strings.Join(ids, ",")
}

func TestConsoleLogsFiltersOrderAndIsolation(t *testing.T) {
	db := openStoreForTest(t)
	ctx := context.Background()
	scopeA, scopeB := consoleFixture(t, db)
	base := ConsoleLogFilter{Scope: scopeA, From: seoulDay10, To: seoulDay12, Limit: 50}

	all, err := db.ConsoleLogs(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if got := consoleLogIDs(all); got != "a6,a5,a4,a3,a2,a1" {
		t.Fatalf("newest first: %s", got)
	}
	first := all[5]
	if first.Model != "m1" || first.Provider != "p1" || first.StatusCode != 200 || first.LatencyMS != 100 || first.FirstChunkMS != 20 ||
		first.InputTokens != 100 || first.OutputTokens != 50 || first.CachedTokens != 40 || first.CostKRW != 1.5 || first.KeyID != "ka1" {
		t.Fatalf("row a1 = %+v", first)
	}
	if all[2].Error != "upstream_500: boom" || all[2].InputTokens != 0 {
		t.Fatalf("row a4 = %+v", all[2])
	}

	for name, tc := range map[string]struct {
		mutate func(*ConsoleLogFilter)
		want   string
	}{
		"ok":                      {func(f *ConsoleLogFilter) { f.Status = "ok" }, "a3,a2,a1"},
		"error":                   {func(f *ConsoleLogFilter) { f.Status = "error" }, "a4"},
		"blocked":                 {func(f *ConsoleLogFilter) { f.Status = "blocked" }, "a6,a5"},
		"model":                   {func(f *ConsoleLogFilter) { f.Model = "m2" }, "a5,a3"},
		"no model":                {func(f *ConsoleLogFilter) { f.Model = "(unknown)" }, "a6"},
		"id prefix":               {func(f *ConsoleLogFilter) { f.IDPrefix = "a4" }, "a4"},
		"prefix is not a pattern": {func(f *ConsoleLogFilter) { f.IDPrefix = "%" }, ""},
		"one key":                 {func(f *ConsoleLogFilter) { f.Scope = ConsoleScope{UserID: "user-a", KeyIDs: []string{"ka2"}} }, "a5,a3"},
		"one day":                 {func(f *ConsoleLogFilter) { f.To = seoulDay11 }, "a2,a1"},
		"other user":              {func(f *ConsoleLogFilter) { f.Scope = scopeB }, "b1"},
		"empty scope":             {func(f *ConsoleLogFilter) { f.Scope = ConsoleScope{} }, ""},
		"subquery form":           {func(f *ConsoleLogFilter) { f.Scope = ConsoleScope{UserID: "user-a"} }, "a6,a5,a4,a3,a2,a1"},
	} {
		f := base
		tc.mutate(&f)
		rows, err := db.ConsoleLogs(ctx, f)
		if err != nil || consoleLogIDs(rows) != tc.want {
			t.Fatalf("%s: got %q (err %v), want %q", name, consoleLogIDs(rows), err, tc.want)
		}
	}
}

// walkConsoleLogs pages through a filter and returns every id in the order served.
func walkConsoleLogs(t *testing.T, db *SQLStore, f ConsoleLogFilter) []string {
	t.Helper()
	var ids []string
	for pages := 0; pages < 1000; pages++ {
		rows, err := db.ConsoleLogs(context.Background(), f)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		if len(rows) < f.Limit {
			return ids
		}
		last := rows[len(rows)-1]
		f.Cursor = &ConsoleLogCursor{CreatedAt: last.CreatedAt, IngestedAt: last.IngestedAt, ID: last.ID}
	}
	t.Fatal("cursor walk did not end")
	return nil
}

// The cursor must serve every row exactly once in each of the three shapes the page
// query takes: one branch per key, one IN list, and the subquery over the user's keys.
func TestConsoleLogsCursorWalkAcrossQueryShapes(t *testing.T) {
	db := openStoreForTest(t)
	base := consoleAt(t, "2026-11-10T03:00:00Z")
	for _, tc := range []struct {
		user string
		keys int
	}{{"few", 3}, {"many", consoleLogBranchMax + 4}, {"huge", consoleKeyInListMax + 5}} {
		var keyIDs, want []string
		for k := 0; k < tc.keys; k++ {
			key := fmt.Sprintf("%s-key-%03d", tc.user, k)
			seedConsoleKey(t, db, key, "user-"+tc.user, "")
			keyIDs = append(keyIDs, key)
			// Two requests per key; every third pair shares one timestamp, so the walk
			// has to break ties without losing or repeating a row.
			for n := 0; n < 2; n++ {
				id := fmt.Sprintf("%s-req-%03d-%d", tc.user, k, n)
				at := base.Add(time.Duration(k) * time.Second)
				if k%3 != 0 {
					at = at.Add(time.Duration(n) * 250 * time.Millisecond)
				}
				seedConsoleRequest(t, db, consoleSeed{id: id, key: key, model: "m", provider: "p", at: at, status: 200, usage: [4]int{1, 1, 0, 0}})
				want = append(want, id)
			}
		}
		scope := ConsoleScope{UserID: "user-" + tc.user, KeyIDs: keyIDs}
		if tc.keys > consoleKeyInListMax {
			scope.KeyIDs = nil // what the handler passes for a caller with that many keys
		}
		for _, limit := range []int{1, 7, 50} {
			got := walkConsoleLogs(t, db, ConsoleLogFilter{Scope: scope, From: seoulDay10, To: seoulDay12, Limit: limit})
			seen := map[string]int{}
			for _, id := range got {
				seen[id]++
			}
			if len(got) != len(want) || len(seen) != len(want) {
				t.Fatalf("%s keys, limit %d: served %d rows (%d distinct), want %d", tc.user, limit, len(got), len(seen), len(want))
			}
		}
		sort.Strings(want)
		total, err := db.ConsoleUsageTotals(context.Background(), scope, seoulDay10, seoulDay12, "")
		if err != nil || total.Requests != int64(len(want)) {
			t.Fatalf("%s keys: totals %d (err %v), want %d", tc.user, total.Requests, err, len(want))
		}
	}
}

func TestConsoleMinutesCapacityAndRefusals(t *testing.T) {
	db := openStoreForTest(t)
	ctx := context.Background()
	scopeA, scopeB := consoleFixture(t, db)
	seedConsoleKey(t, db, "ke1", "user-e", "")
	scopeE := ConsoleScope{UserID: "user-e", KeyIDs: []string{"ke1"}}
	// Twenty successful requests of one model with latencies 10..200 ms. The first five
	// fall in one Seoul minute (12:00), the rest one per minute; five report a first chunk.
	minute := consoleAt(t, "2026-11-10T03:00:00Z")
	for i := 1; i <= 20; i++ {
		at := minute.Add(time.Duration(i) * time.Second)
		if i > 5 {
			at = minute.Add(time.Duration(i) * time.Minute)
		}
		s := consoleSeed{id: fmt.Sprintf("e%02d", i), key: "ke1", model: "mx", provider: "px", at: at, status: 200,
			latency: int64(i * 10), usage: [4]int{10, 20, 0, 0}}
		if i <= 5 {
			s.firstChunk = int64(i)
		}
		seedConsoleRequest(t, db, s)
	}
	// A refused request must not enter the percentiles.
	seedConsoleRequest(t, db, consoleSeed{id: "e-refused", key: "ke1", model: "mx", provider: "px", at: minute.Add(30 * time.Minute), status: 429, errText: "rate_limit_exceeded"})

	minutes, err := db.ConsoleUsageByMinute(ctx, scopeE, seoulDay10, seoulDay11)
	if err != nil {
		t.Fatal(err)
	}
	if len(minutes) != 17 || minutes[0] != (ConsoleMinuteRow{Minute: "2026-11-10T12:00", Requests: 5, Tokens: 150}) ||
		minutes[1] != (ConsoleMinuteRow{Minute: "2026-11-10T12:06", Requests: 1, Tokens: 30}) {
		t.Fatalf("minutes = %d rows, first %+v, second %+v", len(minutes), minutes[0], minutes[1])
	}
	var refusedMinute ConsoleMinuteRow
	for _, m := range minutes {
		if m.Minute == "2026-11-10T12:30" {
			refusedMinute = m
		}
	}
	if refusedMinute.Requests != 1 || refusedMinute.Errors != 1 {
		t.Fatalf("refused minute = %+v", refusedMinute)
	}

	capacity, err := db.ConsoleModelCapacity(ctx, scopeE, seoulDay10, seoulDay11)
	if err != nil || len(capacity) != 1 {
		t.Fatalf("capacity = %+v (err %v)", capacity, err)
	}
	// Nearest rank over 20 served latencies 10..200: p50 is the 10th (100), p95 the 19th
	// (190). First chunk over 1..5: the 3rd (3). Output: 20 requests x 20 tokens over
	// the sum of (latency - first chunk) = 2100 - 15 ms.
	wantCapacity := ConsoleModelCapacity{Model: "mx", Provider: "px", Requests: 21, Errors: 1, OutputTokens: 400, GenerationMS: 2085,
		P50LatencyMS: 100, P95LatencyMS: 190, P50FirstChunkMS: 3, HasLatency: true, HasFirstChunkTime: true}
	if capacity[0] != wantCapacity {
		t.Fatalf("capacity\n got %+v\nwant %+v", capacity[0], wantCapacity)
	}

	// User A: two models, each measured over its own requests only.
	capacityA, err := db.ConsoleModelCapacity(ctx, scopeA, seoulDay10, seoulDay12)
	if err != nil {
		t.Fatal(err)
	}
	byModel := map[string]ConsoleModelCapacity{}
	for _, c := range capacityA {
		byModel[c.Model] = c
	}
	if m1 := byModel["m1"]; m1.Requests != 3 || m1.Errors != 1 || m1.P50LatencyMS != 100 || m1.P95LatencyMS != 300 || m1.P50FirstChunkMS != 20 {
		t.Fatalf("user A m1 = %+v", m1)
	}
	if m2 := byModel["m2"]; m2.Requests != 2 || m2.P50LatencyMS != 200 || m2.HasFirstChunkTime {
		t.Fatalf("user A m2 = %+v", m2)
	}

	// Refusals by status and error code, in two windows.
	since7, since1 := consoleAt(t, "2026-11-04T00:00:00Z"), consoleAt(t, "2026-11-11T02:30:00Z")
	wide, narrow, err := db.ConsoleRefusalCounts(ctx, scopeA, 429, []string{"rate_limit_exceeded"}, since7, since1)
	if err != nil || wide != 1 || narrow != 0 {
		t.Fatalf("throttled = %d/%d (err %v)", wide, narrow, err)
	}
	quota, quotaNarrow, err := db.ConsoleRefusalCounts(ctx, scopeA, 429, []string{"token_limit_exceeded", "krw_limit_exceeded"}, since7, since1)
	if err != nil || quota != 1 || quotaNarrow != 1 {
		t.Fatalf("quota blocks = %d/%d (err %v)", quota, quotaNarrow, err)
	}
	recent, err := db.ConsoleRecentRefusals(ctx, scopeA, 429, []string{"token_limit_exceeded", "krw_limit_exceeded"}, since7, 10)
	if err != nil || len(recent) != 1 || recent[0] != (ConsoleRefusal{CreatedAt: "2026-11-11T03:00:00Z", Reason: "token_limit_exceeded"}) {
		t.Fatalf("recent refusals = %+v (err %v)", recent, err)
	}
	if none, _, err := db.ConsoleRefusalCounts(ctx, scopeB, 429, []string{"rate_limit_exceeded"}, since7, since1); err != nil || none != 0 {
		t.Fatalf("user B sees %d of user A's refusals (err %v)", none, err)
	}
}

// The console reads must start from the (api_key_id, created_at) index and never scan
// request_logs. SQLite reports its plan in one line per table, which is enough to assert
// that; PostgreSQL chooses by statistics, so there the plan is not a fixed property.
func TestConsoleQueriesUseTheKeyTimeIndex(t *testing.T) {
	db := openStoreForTest(t)
	if db.dialect == "postgres" {
		t.Skip("plan shape depends on table statistics on PostgreSQL")
	}
	scopeA, _ := consoleFixture(t, db)
	plan := func(query string, args []any) string {
		t.Helper()
		rows, err := db.db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+db.bind(query), args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			out = append(out, detail)
		}
		return strings.Join(out, "\n")
	}
	usage, usageArgs := db.consoleUsageGroupsQuery(scopeA, seoulDay10, seoulDay12, "")
	logs, logArgs := consoleLogsQuery(ConsoleLogFilter{Scope: scopeA, From: seoulDay10, To: seoulDay12, Limit: 50,
		Cursor: &ConsoleLogCursor{CreatedAt: "2026-11-11T02:00:00.123Z", ID: "a5"}})
	subquery, subqueryArgs := db.consoleUsageGroupsQuery(ConsoleScope{UserID: "user-a"}, seoulDay10, seoulDay12, "")
	for name, p := range map[string]string{"usage": plan(usage, usageArgs), "logs": plan(logs, logArgs), "usage by user id": plan(subquery, subqueryArgs)} {
		if !strings.Contains(p, "USING INDEX idx_request_logs_xview_team_cursor (api_key_id=? AND created_at>? AND created_at<?)") &&
			!strings.Contains(p, "USING COVERING INDEX idx_request_logs_xview_team_cursor (api_key_id=? AND created_at>? AND created_at<?)") {
			t.Errorf("%s does not range over (api_key_id, created_at):\n%s", name, p)
		}
		if strings.Contains(p, "SCAN r") || strings.Contains(p, "SCAN request_logs") {
			t.Errorf("%s scans request_logs:\n%s", name, p)
		}
	}
	// One branch per key reads the page in index order: no sort of the period.
	if p := plan(logs, logArgs); strings.Count(p, "idx_request_logs_xview_team_cursor") != 2 {
		t.Errorf("log page is not one index-ordered branch per key:\n%s", p)
	}
}
