package proxy

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"vibe-coders/internal/store"
)

// Live usage (live_usage.go, admin_limits_live.go). The console fixture runs alice (two
// keys, team-red) and bob (one key, team-blue); every test-model call reports 15 tokens.

type liveAnswer struct {
	WindowSeconds int `json:"window_seconds"`
	Instances     int `json:"instances"`
	Totals        struct {
		RPM          float64 `json:"rpm"`
		TPM          float64 `json:"tpm"`
		Requests     int64   `json:"requests"`
		Tokens       int64   `json:"tokens"`
		ActiveGroups int     `json:"active_groups"`
		ActiveKeys   int     `json:"active_keys"`
	} `json:"totals"`
	Groups []struct {
		ID         string  `json:"id"`
		UserID     string  `json:"user_id"`
		Label      string  `json:"label"`
		Team       string  `json:"team"`
		RPM        float64 `json:"rpm"`
		TPM        float64 `json:"tpm"`
		Requests   int64   `json:"requests"`
		Tokens     int64   `json:"tokens"`
		Throttled  int64   `json:"throttled"`
		TokenShare float64 `json:"token_share"`
		Keys       []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			Status     string `json:"status"`
			Revision   string `json:"revision"`
			Registered bool   `json:"registered"`
			Requests   int64  `json:"requests"`
			Tokens     int64  `json:"tokens"`
			LimitRPM   int    `json:"limit_rpm"`
		} `json:"keys"`
	} `json:"groups"`
	Collector struct {
		Enabled       bool   `json:"enabled"`
		DroppedEvents uint64 `json:"dropped_events"`
	} `json:"collector"`
}

// startLiveUsage starts a worker whose clock runs one bucket behind, so that what it
// writes on Stop is a bucket the live answer already treats as closed.
func startLiveUsage(t *testing.T, s *Server) *LiveUsageWorker {
	t.Helper()
	w := NewLiveUsageWorker(s)
	w.now = func() time.Time { return time.Now().Add(-store.LiveUsageBucketSeconds * time.Second) }
	w.Start()
	t.Cleanup(func() { w.Stop(context.Background()) })
	return w
}

func (e *consoleEnv) live(t *testing.T, token, query string) liveAnswer {
	t.Helper()
	var a liveAnswer
	e.getJSON(t, token, "/admin/limits/live"+query, &a)
	return a
}

func TestLiveUsageRanksUsersMasksAndSuspendsAKey(t *testing.T) {
	env := newConsoleEnv(t, nil)
	w := startLiveUsage(t, env.server)
	for _, secret := range []string{env.aliceKey1, env.aliceKey1, env.aliceKey2, env.bobKey} {
		if resp, body := env.chat(t, secret, "test-model", false); resp.StatusCode != http.StatusOK {
			t.Fatalf("chat: %d %s", resp.StatusCode, body)
		}
	}
	env.waitLogged(t, aliceUser, 3)
	env.waitLogged(t, bobUser, 1)
	w.Stop(context.Background())

	resp, raw := env.call(t, http.MethodGet, env.admin, "/admin/limits/live", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("live: %d %s", resp.StatusCode, raw)
	}
	for _, secret := range []string{"alice@example.test", "bob@example.test", "Alice", env.aliceKey1} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("live answer exposes %q unmasked: %s", secret, raw)
		}
	}
	a := env.live(t, env.admin, "")
	if a.WindowSeconds != 60 || a.Instances != 1 || a.Totals.Requests != 4 || a.Totals.Tokens != 60 || a.Totals.ActiveGroups != 2 || a.Totals.ActiveKeys != 3 {
		t.Fatalf("totals = %+v (instances %d)", a.Totals, a.Instances)
	}
	if len(a.Groups) != 2 || a.Groups[0].ID != "user:"+aliceUser || a.Groups[1].ID != "user:"+bobUser {
		t.Fatalf("ranking = %+v", a.Groups)
	}
	alice := a.Groups[0]
	if alice.Requests != 3 || alice.Tokens != 45 || alice.RPM != 3 || alice.TPM != 45 || alice.TokenShare != 0.75 || alice.Team != aliceTeam {
		t.Fatalf("alice = %+v", alice)
	}
	if alice.Label != "A***e (al***@example.test)" {
		t.Fatalf("alice label = %q", alice.Label)
	}
	if len(alice.Keys) != 2 || alice.Keys[0].ID != aliceKeyID1 || alice.Keys[0].Requests != 2 || alice.Keys[0].Status != "active" ||
		!alice.Keys[0].Registered || len(alice.Keys[0].Revision) != 64 {
		t.Fatalf("alice keys = %+v", alice.Keys)
	}

	// Suspend the busiest key with the revision the live answer carried.
	patch := func(status, revision string) {
		t.Helper()
		resp, body := env.call(t, http.MethodPatch, env.admin, "/admin/api-keys/"+aliceKeyID1, map[string]any{
			"status": status, "review": map[string]any{"reason": "실시간 사용량 과다", "expected_revision": revision},
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PATCH %s: %d %s", status, resp.StatusCode, body)
		}
	}
	patch("disabled", alice.Keys[0].Revision)
	if resp, body := env.chat(t, env.aliceKey1, "test-model", false); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a suspended key must be refused at once: %d %s", resp.StatusCode, body)
	}
	if resp, body := env.chat(t, env.aliceKey2, "test-model", false); resp.StatusCode != http.StatusOK {
		t.Fatalf("the user's other key keeps working: %d %s", resp.StatusCode, body)
	}
	// A stale revision is refused: the suspension above changed the key.
	resp, body := env.call(t, http.MethodPatch, env.admin, "/admin/api-keys/"+aliceKeyID1, map[string]any{
		"status": "active", "review": map[string]any{"reason": "재개", "expected_revision": alice.Keys[0].Revision},
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale revision: %d %s", resp.StatusCode, body)
	}
	// Another window is another cache entry, so it reads the new status and revision.
	again := env.live(t, env.admin, "?window=300")
	var revision string
	for _, k := range again.Groups[0].Keys {
		if k.ID == aliceKeyID1 {
			if k.Status != "disabled" {
				t.Fatalf("suspended key status = %q", k.Status)
			}
			revision = k.Revision
		}
	}
	patch("active", revision)
	if resp, body := env.chat(t, env.aliceKey1, "test-model", false); resp.StatusCode != http.StatusOK {
		t.Fatalf("a resumed key works again: %d %s", resp.StatusCode, body)
	}
}

func TestLiveUsageSumsInstancesAndKeepsTeamAdminsInTheirTeam(t *testing.T) {
	env := newConsoleEnv(t, nil)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, team := range []store.AuthTeam{{ID: aliceTeam, Name: "Red"}, {ID: bobTeam, Name: "Blue"}} {
		team.CreatedAt, team.UpdatedAt = now, now
		if err := env.db.UpsertAuthTeam(ctx, team); err != nil {
			t.Fatal(err)
		}
	}
	closed := liveUsageBucketOf(now.Unix()) - store.LiveUsageBucketSeconds
	write := func(instance string, bucket int64, rows ...store.LiveUsageBucket) {
		t.Helper()
		if err := env.db.InsertLiveUsageBuckets(ctx, instance, bucket, rows); err != nil {
			t.Fatal(err)
		}
	}
	write("pod-a", closed, store.LiveUsageBucket{APIKeyID: bobKeyID, Requests: 10, Tokens: 1000, Throttled: 2},
		store.LiveUsageBucket{APIKeyID: "anonymous", Requests: 1, Tokens: 5})
	write("pod-b", closed, store.LiveUsageBucket{APIKeyID: bobKeyID, Requests: 5, Tokens: 500})
	write("pod-b", closed-store.LiveUsageBucketSeconds, store.LiveUsageBucket{APIKeyID: aliceKeyID2, Requests: 2, Tokens: 20})
	// The open bucket and a bucket before the window are left out.
	write("pod-a", liveUsageBucketOf(now.Unix()), store.LiveUsageBucket{APIKeyID: aliceKeyID1, Requests: 99, Tokens: 99})
	write("pod-a", closed-120, store.LiveUsageBucket{APIKeyID: aliceKeyID1, Requests: 77, Tokens: 77})

	a := env.live(t, env.admin, "?sort=requests")
	if a.Instances != 2 || a.Totals.Requests != 18 || len(a.Groups) != 3 {
		t.Fatalf("admin view = %+v", a)
	}
	bob := a.Groups[0]
	if bob.ID != "user:"+bobUser || bob.Requests != 15 || bob.Tokens != 1500 || bob.Throttled != 2 {
		t.Fatalf("bob summed across instances = %+v", bob)
	}
	anon := a.Groups[2]
	if anon.ID != "key:anonymous" || len(anon.Keys) != 1 || anon.Keys[0].Registered || anon.Keys[0].Revision != "" {
		t.Fatalf("an unregistered identity is its own group and cannot be suspended: %+v", anon)
	}

	red := issueLLMScopedTestToken(t, env.db, env.server, "usr_red_admin", "team_admin", aliceTeam, []string{"admin:read"}, now)
	r := env.live(t, red, "")
	if len(r.Groups) != 1 || r.Groups[0].ID != "user:"+aliceUser || r.Totals.Requests != 2 {
		t.Fatalf("team admin view = %+v", r)
	}
	if reader := env.live(t, env.reader, "?window=900"); len(reader.Groups) != 3 {
		t.Fatalf("admin:read may read live usage: %+v", reader)
	}
	for _, q := range []string{"?window=61", "?limit=0", "?limit=101", "?sort=cost"} {
		if resp, body := env.call(t, http.MethodGet, env.admin, "/admin/limits/live"+q, nil); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", q, resp.StatusCode, body)
		}
	}
	if resp, _ := env.call(t, http.MethodGet, "", "/admin/limits/live", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous live read: %d", resp.StatusCode)
	}
	if resp, _ := env.call(t, http.MethodPost, env.admin, "/admin/limits/live", nil); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST live: %d", resp.StatusCode)
	}
}

// The request path must never wait on live usage: a full queue drops and counts.
func TestLiveUsageRecordNeverBlocks(t *testing.T) {
	env := newConsoleEnv(t, nil)
	w := NewLiveUsageWorker(env.server)
	w.events = make(chan liveUsageEvent, 1) // nothing drains it: the worker is not started
	rec := store.LogRecord{Request: store.RequestLog{APIKeyID: aliceKeyID1, StatusCode: 200}}
	done := make(chan struct{})
	go func() {
		for range 1000 {
			w.record(rec)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("record blocked on a full queue")
	}
	if got := w.droppedEvents.Load(); got != 999 {
		t.Fatalf("dropped = %d, want 999", got)
	}
	w.record(store.LogRecord{}) // no key: not counted, not dropped
	if got := w.droppedEvents.Load(); got != 999 {
		t.Fatalf("a request without a key must be ignored, dropped = %d", got)
	}
}

// A database that refuses the write costs the bucket, never the request path.
func TestLiveUsageCountsAFailedWriteAndKeepsServing(t *testing.T) {
	env := newConsoleEnv(t, nil)
	w := NewLiveUsageWorker(env.server)
	w.instance = "" // the store refuses a bucket without an instance, as it would a failing database
	w.Start()
	t.Cleanup(func() { w.Stop(context.Background()) })
	if resp, body := env.chat(t, env.bobKey, "test-model", false); resp.StatusCode != http.StatusOK {
		t.Fatalf("chat with live usage failing: %d %s", resp.StatusCode, body)
	}
	env.waitLogged(t, bobUser, 1)
	w.Stop(context.Background())
	if w.failedRows.Load() != 1 {
		t.Fatalf("failed rows = %d, want 1", w.failedRows.Load())
	}
	if h := env.server.liveUsageHealth(); h.Enabled {
		t.Fatalf("a stopped worker is detached: %+v", h)
	}
}

func TestLiveUsageCountsErrorsAndThrottlesSeparately(t *testing.T) {
	env := newConsoleEnv(t, nil)
	w := NewLiveUsageWorker(env.server)
	for _, rec := range []store.RequestLog{
		{APIKeyID: "k", StatusCode: 200},
		{APIKeyID: "k", StatusCode: 429, Error: rateLimitErrorCode},
		{APIKeyID: "k", StatusCode: 502, Error: "upstream_error"},
	} {
		w.record(store.LogRecord{Request: rec, Usage: &store.TokenUsage{TotalTokens: 7, PromptTokens: 5, CompletionTokens: 2}})
	}
	var throttled, failed int
	for range 3 {
		ev := <-w.events
		if ev.throttled {
			throttled++
		}
		if ev.failed {
			failed++
		}
		if ev.tokens != 7 || ev.prompt != 5 || ev.completion != 2 {
			t.Fatalf("event tokens = %+v", ev)
		}
	}
	if throttled != 1 || failed != 1 {
		t.Fatalf("throttled %d failed %d, want 1 and 1", throttled, failed)
	}
}

func TestMaskPersonLabel(t *testing.T) {
	for _, c := range []struct{ name, email, want string }{
		{"홍길동", "hong@example.com", "홍*동 (ho***@example.com)"},
		{"김철", "", "김*"},
		{"", "ab@x.io", "a***@x.io"},
		{"owner@corp.example", "", "ow***@corp.example"},
		{"A", "", "A"},
		{"", "", ""},
	} {
		if got := maskPersonLabel(c.name, c.email); got != c.want {
			t.Errorf("maskPersonLabel(%q, %q) = %q, want %q", c.name, c.email, got, c.want)
		}
	}
}

func BenchmarkLiveUsageRecord(b *testing.B) {
	w := &LiveUsageWorker{events: make(chan liveUsageEvent, liveUsageEventQueue), now: time.Now}
	go func() {
		for range w.events {
		}
	}()
	rec := store.LogRecord{Request: store.RequestLog{APIKeyID: "key_bench", StatusCode: 200}, Usage: &store.TokenUsage{TotalTokens: 1200}}
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			w.record(rec)
		}
	})
}
