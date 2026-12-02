package proxy

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"vibe-coders/internal/store"
)

// Opt-in synthetic scale measurement of the console reads, not a latency guarantee.
// Reproduce with VIBE_CONSOLE_SCALE_TEST=1 on SQLite, or with TEST_POSTGRES_DSN as well.
//
// One user owns 50,000 requests over 89 days on two keys and three models (some failed,
// some throttled); another user owns 10,000 more in the same table. Each console read is
// timed through the gateway over HTTP, and the counts it returns are checked so that the
// timing is of a correct answer.
func TestUserConsoleReadsAtScale(t *testing.T) {
	if os.Getenv("VIBE_CONSOLE_SCALE_TEST") != "1" {
		t.Skip("opt-in synthetic user console scale measurement")
	}
	const aliceRows, bobRows = 50_000, 10_000
	env := newConsoleEnv(t, nil)
	now := time.Now().UTC()
	span := 89 * 24 * time.Hour
	models := []string{"test-model", "other-model", "free-model"}

	type job struct {
		id, key, model string
		at             time.Time
		status         int
		errText        string
	}
	jobs := make(chan job, 256)
	var failed atomic.Value
	var wg sync.WaitGroup
	seedStart := time.Now()
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				record := store.LogRecord{Request: store.RequestLog{
					ID: j.id, TraceID: j.id, APIKeyID: j.key, Model: j.model, Provider: "test", Endpoint: "/v1/chat/completions",
					StatusCode: j.status, Error: j.errText, LatencyMS: int64(100 + len(j.id)%400), CreatedAt: j.at,
				}}
				if j.status == http.StatusOK {
					record.Usage = &store.TokenUsage{ID: "u_" + j.id, RequestID: j.id, PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15,
						CachedTokens: 4, EstimatedCost: 18, Currency: "KRW", Source: "provider", CreatedAt: j.at}
				}
				if err := env.db.InsertLogRecord(context.Background(), record); err != nil {
					failed.Store(err)
				}
			}
		}()
	}
	var aliceOK, aliceErrors, aliceThrottled int64
	for i := 0; i < aliceRows; i++ {
		j := job{
			id: fmt.Sprintf("req_scale_alice_%05d", i), key: []string{aliceKeyID1, aliceKeyID2}[i%2], model: models[i%3],
			at: now.Add(-time.Duration(int64(span) / aliceRows * int64(i))), status: http.StatusOK,
		}
		switch {
		case i%50 == 7:
			j.status, j.errText = http.StatusInternalServerError, "upstream_500: synthetic"
			aliceErrors++
		case i%97 == 5:
			j.status, j.errText = http.StatusTooManyRequests, rateLimitErrorCode
			aliceThrottled++
		default:
			aliceOK++
		}
		jobs <- j
	}
	for i := 0; i < bobRows; i++ {
		jobs <- job{id: fmt.Sprintf("req_scale_bob_%05d", i), key: bobKeyID, model: "test-model",
			at: now.Add(-time.Duration(int64(span) / bobRows * int64(i))), status: http.StatusOK}
	}
	close(jobs)
	wg.Wait()
	if err, _ := failed.Load().(error); err != nil {
		t.Fatal(err)
	}
	t.Logf("seeded %d requests in %s", aliceRows+bobRows, time.Since(seedStart).Round(time.Millisecond))

	// timed reads one endpoint several times and reports the best and the median.
	timed := func(path string, out any) {
		t.Helper()
		const runs = 5
		durations := make([]time.Duration, 0, runs)
		for i := 0; i < runs; i++ {
			start := time.Now()
			if out != nil {
				env.getJSON(t, env.alice, path, out)
			} else if resp, body := env.call(t, http.MethodGet, env.alice, path, nil); resp.StatusCode != http.StatusOK {
				t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
			}
			durations = append(durations, time.Since(start))
		}
		for i := range durations {
			for j := i + 1; j < len(durations); j++ {
				if durations[j] < durations[i] {
					durations[i], durations[j] = durations[j], durations[i]
				}
			}
		}
		label := path
		if len(label) > 72 {
			label = label[:72] + "…"
		}
		t.Logf("%-73s best %8s  median %8s", label, durations[0].Round(100*time.Microsecond), durations[runs/2].Round(100*time.Microsecond))
	}

	var usage90 consoleUsageJSONBody
	timed("/me/usage?days=90", &usage90)
	if got, want := usage90.Totals.Requests, int64(aliceRows); got != want {
		t.Fatalf("days=90 requests = %d, want %d", got, want)
	}
	// errors of /me/usage is every request that did not succeed, failed and refused alike.
	if got := usage90.Totals.Errors; got != aliceErrors+aliceThrottled {
		t.Fatalf("days=90 errors = %d, want %d", got, aliceErrors+aliceThrottled)
	}
	if got := usage90.Totals.InputTokens; got != aliceOK*10 {
		t.Fatalf("days=90 input tokens = %d, want %d", got, aliceOK*10)
	}
	var usage30 consoleUsageJSONBody
	timed("/me/usage?days=30", &usage30)
	timed("/me/usage?days=30&key_id="+aliceKeyID1+"&model=test-model", &consoleUsageJSONBody{})

	var page struct {
		Rows []struct {
			ID string `json:"id"`
		} `json:"rows"`
		NextCursor string `json:"next_cursor"`
	}
	timed("/me/logs?from="+now.Add(-span).In(seoulZone).Format(consoleDayLayout)+"&limit=200", &page)
	if len(page.Rows) != 200 || page.NextCursor == "" {
		t.Fatalf("first page: %d rows, cursor %q", len(page.Rows), page.NextCursor)
	}
	// A page deep into the period: walk 50 pages, then time the next one.
	cursor := page.NextCursor
	for i := 0; i < 50 && cursor != ""; i++ {
		env.getJSON(t, env.alice, "/me/logs?limit=200&from="+now.Add(-span).In(seoulZone).Format(consoleDayLayout)+"&cursor="+cursor, &page)
		cursor = page.NextCursor
	}
	timed("/me/logs?limit=200&from="+now.Add(-span).In(seoulZone).Format(consoleDayLayout)+"&cursor="+cursor, &page)
	timed("/me/logs?status=error&limit=50&from="+now.Add(-span).In(seoulZone).Format(consoleDayLayout), &page)
	timed("/me/logs?q=req_scale_alice_4&limit=50&from="+now.Add(-span).In(seoulZone).Format(consoleDayLayout), &page)
	timed("/me/logs.csv?from="+now.Add(-span).In(seoulZone).Format(consoleDayLayout), nil)
	timed("/me/capacity?hours=168", &struct{}{})
	timed("/me/rate-limits", &struct{}{})
	timed("/me/limits", &struct{}{})
	if aliceThrottled == 0 {
		t.Fatal("no throttled rows were seeded")
	}
}

// The heavy console reads (usage, capacity, the CSV export) scan up to 90 days of a
// user's requests. One user may run two at a time; a third is told to retry instead of
// queueing more scans, and other users are not affected.
func TestUserConsoleHeavyReadsAreCappedPerUser(t *testing.T) {
	env := newConsoleEnv(t, nil)
	heavy := []string{"/me/usage", "/me/capacity", "/me/logs.csv"}
	for i := 0; i < consoleHeavyPerUser; i++ {
		if !env.server.consoleHeavy.acquire(aliceUser) {
			t.Fatalf("slot %d refused", i)
		}
	}
	for _, path := range heavy {
		for _, token := range []string{env.alice, env.aliceKey1} {
			resp, body := env.call(t, http.MethodGet, token, path, nil)
			wantConsoleError(t, resp, body, http.StatusTooManyRequests, "console_busy")
			if resp.Header.Get("Retry-After") != "1" {
				t.Fatalf("%s: Retry-After %q", path, resp.Header.Get("Retry-After"))
			}
		}
		if resp, body := env.call(t, http.MethodGet, env.bob, path, nil); resp.StatusCode != 200 {
			t.Fatalf("bob %s while alice is busy: %d %s", path, resp.StatusCode, body)
		}
	}
	// Light reads are not capped.
	if resp, body := env.call(t, http.MethodGet, env.alice, "/me/limits", nil); resp.StatusCode != 200 {
		t.Fatalf("/me/limits: %d %s", resp.StatusCode, body)
	}
	env.server.consoleHeavy.release(aliceUser)
	for _, path := range heavy {
		if resp, body := env.call(t, http.MethodGet, env.alice, path, nil); resp.StatusCode != 200 {
			t.Fatalf("%s after a slot freed: %d %s", path, resp.StatusCode, body)
		}
	}
	env.server.consoleHeavy.release(aliceUser)
	// Finished reads leave nothing behind: the tracker holds only users with a read in flight.
	if n := env.server.consoleHeavy.size(); n != 0 {
		t.Fatalf("%d users tracked with nothing in flight", n)
	}
}

func TestConsoleInflightCapUnderConcurrency(t *testing.T) {
	var c consoleInflight
	var wg sync.WaitGroup
	var admitted, peak atomic.Int64
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if !c.acquire("u") {
					continue
				}
				n := admitted.Add(1)
				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}
				admitted.Add(-1)
				c.release("u")
			}
		}()
	}
	wg.Wait()
	if peak.Load() > consoleHeavyPerUser || c.size() != 0 {
		t.Fatalf("peak %d in flight, %d users left tracked", peak.Load(), c.size())
	}
	if allocs := testing.AllocsPerRun(1000, func() {
		if c.acquire("usr_alloc") {
			c.release("usr_alloc")
		}
	}); allocs != 0 {
		t.Fatalf("acquire/release allocates %v times", allocs)
	}
}
