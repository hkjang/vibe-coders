package store

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// An agent request longer than 46,341 ms used to overflow PostgreSQL's 32-bit INTEGER
// when the anomaly sweep squared latency_ms, failing the whole sweep with SQLSTATE 22003.
func TestModelAnomaliesSurvivesLongLatencies(t *testing.T) {
	db := openStoreForTest(t)
	defer db.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	seed := func(id string, latency, firstChunk int64, when time.Time) {
		t.Helper()
		rec := fallbackRecord(id)
		rec.Request.Model = "long-agent"
		rec.Request.LatencyMS = latency
		rec.Request.FirstChunkMS = firstChunk
		rec.Request.CreatedAt = when
		if err := db.InsertLogRecord(ctx, rec); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	for i := range 30 {
		seed(fmt.Sprintf("lat-base-%d", i), 60_000+int64(i%2)*1_000, 50_000, now.Add(-time.Duration(48+i)*time.Hour))
	}
	for i := range 6 {
		seed(fmt.Sprintf("lat-rec-%d", i), 600_000, 300_000, now.Add(-time.Duration(i)*time.Minute))
	}

	findings, err := db.ModelAnomalies(ctx, 7*24*time.Hour, time.Hour, 3)
	if err != nil {
		t.Fatalf("anomaly sweep failed on long latencies: %v", err)
	}
	var latency *AnomalyFinding
	for i := range findings {
		if findings[i].Model == "long-agent" && findings[i].Metric == "latency_ms" {
			latency = &findings[i]
		}
	}
	if latency == nil || latency.Direction != "up" || latency.RecentMean < 590_000 || latency.BaselineMean > 62_000 {
		t.Fatalf("expected a latency spike from about 60s to 600s, got %#v", findings)
	}
}

// Clients declare their tools in different orders. Writers that upserted the catalog in
// declaration order could lock the same rows in opposite orders and deadlock (40P01).
func TestInsertLogRecordConcurrentOppositeToolOrders(t *testing.T) {
	db := openStoreForTest(t)
	defer db.Close()
	ctx := context.Background()
	tools := []string{"read_file", "write_to_file", "execute_command", "search_files", "list_files", "apply_diff"}
	const writers, perWriter = 8, 12
	var wg sync.WaitGroup
	errs := make(chan error, writers*perWriter)
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			order := slices.Clone(tools)
			if w%2 == 1 {
				slices.Reverse(order)
			}
			for n := range perWriter {
				rec := fallbackRecord(fmt.Sprintf("tools-%d-%d", w, n))
				for i, name := range order {
					rec.Tools = append(rec.Tools, ToolInvocation{
						ID: fmt.Sprintf("%s-t%d", rec.Request.ID, i), RequestID: rec.Request.ID, TraceID: rec.Request.TraceID,
						ServerLabel: "agent", ToolName: name, Source: "definition", CreatedAt: rec.Request.CreatedAt,
					})
				}
				if err := db.InsertLogRecord(ctx, rec); err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent log write failed: %v", err)
	}
	var catalog int
	if err := db.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mcp_tool_catalog WHERE server_label = 'agent'`).Scan(&catalog); err != nil {
		t.Fatal(err)
	}
	if catalog != len(tools) {
		t.Fatalf("catalog rows = %d, want %d", catalog, len(tools))
	}
}

func TestSortedCatalogArgsOrdersAndCollapses(t *testing.T) {
	in := []any{
		"srv", "b", 0, "t1", "t1",
		"srv", "a", 0, "t1", "t1",
		"alpha", "z", 1, "t1", "t1",
		"srv", "b", 1, "t2", "t2", // a later declaration of srv/b wins
	}
	want := []any{
		"alpha", "z", 1, "t1", "t1",
		"srv", "a", 0, "t1", "t1",
		"srv", "b", 1, "t2", "t2",
	}
	if got := sortedCatalogArgs(in); !slices.Equal(got, want) {
		t.Fatalf("sortedCatalogArgs = %v, want %v", got, want)
	}
}

func TestRetryableLogWriteError(t *testing.T) {
	for code, want := range map[string]bool{"40P01": true, "40001": true, "23505": false, "22003": false} {
		err := fmt.Errorf("insert: %w", &pgconn.PgError{Code: code})
		if got := retryableLogWriteError(err); got != want {
			t.Errorf("code %s: retryable = %v, want %v", code, got, want)
		}
	}
	if retryableLogWriteError(fmt.Errorf("database is locked")) {
		t.Error("a non-PostgreSQL error must not be retried")
	}
}
