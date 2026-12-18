package proxy

import (
	"context"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"vibe-coders/internal/store"
)

// Live usage: who is using the gateway right now (docs/ADMIN_GUIDE.md "실시간 사용량").
//
// The request path only hands a small event to a buffered channel and never waits: when
// the channel is full the event is dropped and counted. One goroutine owns the counters
// (no lock is shared with requests) and closes a ten-second bucket of per-key totals at
// each boundary. A second goroutine writes closed buckets to live_usage_buckets, one
// statement per bucket, so a slow or unavailable database delays only this screen:
// buckets queue for a few minutes and are then dropped and counted, and the request path
// is never involved. Every instance writes only its own rows (store/live_usage.go).
//
// Tokens are counted when a request completes, with the usage it reported; a request
// still streaming is not in the totals yet. The rate limiter admits on an estimate at the
// start instead, so the two can differ for a long request.

const (
	// liveUsageEventQueue holds about ten seconds of a very busy gateway's completions.
	liveUsageEventQueue = 65536
	// liveUsageBatchQueue holds five minutes of closed buckets while the database is slow.
	liveUsageBatchQueue = 30
	// liveUsageMaxKeys bounds the keys one bucket tracks; past it, new keys are dropped.
	liveUsageMaxKeys = 50000
	// liveUsageWriteTimeout bounds one bucket's write.
	liveUsageWriteTimeout = 5 * time.Second
	// liveUsagePruneEvery is how often an instance deletes its own expired buckets, and
	// liveUsagePruneAllEvery how often it also deletes those of instances that are gone.
	liveUsagePruneEvery    = 5 * time.Minute
	liveUsagePruneAllEvery = 30 * time.Minute
)

type liveUsageEvent struct {
	key        string
	at         int64
	tokens     int64
	prompt     int64
	completion int64
	failed     bool
	throttled  bool
}

type liveUsageBatch struct {
	bucket int64
	rows   []store.LiveUsageBucket
}

// LiveUsageWorker collects live usage for one gateway instance.
type LiveUsageWorker struct {
	server   *Server
	instance string
	events   chan liveUsageEvent
	batches  chan liveUsageBatch
	done     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
	now      func() time.Time

	// Health of this instance's collection, shown on the live screen.
	droppedEvents atomic.Uint64
	droppedRows   atomic.Uint64
	failedRows    atomic.Uint64
	lastFlush     atomic.Int64
	lastWarn      atomic.Int64
}

func NewLiveUsageWorker(server *Server) *LiveUsageWorker {
	return &LiveUsageWorker{
		server:   server,
		instance: server.instanceID,
		events:   make(chan liveUsageEvent, liveUsageEventQueue),
		batches:  make(chan liveUsageBatch, liveUsageBatchQueue),
		done:     make(chan struct{}),
		now:      time.Now,
	}
}

// Start attaches the worker to its server, after which completed requests are counted.
func (w *LiveUsageWorker) Start() {
	w.wg.Add(2)
	go w.aggregate()
	go w.flush()
	w.server.liveUsage.Store(w)
}

// Stop detaches the worker, closes the open bucket and writes what is queued, waiting
// at most until ctx ends.
func (w *LiveUsageWorker) Stop(ctx context.Context) {
	w.stopOnce.Do(func() {
		w.server.liveUsage.CompareAndSwap(w, nil)
		close(w.done)
	})
	finished := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-ctx.Done():
		slog.Warn("live usage: shutdown timed out", "error", ctx.Err())
	}
}

// record counts one completed request. It never blocks; the events channel is never
// closed, so a request finishing during shutdown cannot panic here.
func (w *LiveUsageWorker) record(rec store.LogRecord) {
	key := rec.Request.APIKeyID
	if key == "" {
		return
	}
	ev := liveUsageEvent{key: key, at: w.now().Unix()}
	if u := rec.Usage; u != nil {
		ev.tokens, ev.prompt, ev.completion = int64(max(u.TotalTokens, 0)), int64(max(u.PromptTokens, 0)), int64(max(u.CompletionTokens, 0))
	}
	ev.throttled = rec.Request.Error == rateLimitErrorCode || rec.Request.Error == retryGateErrorCode
	ev.failed = !ev.throttled && (rec.Request.StatusCode >= 400 || rec.Request.StatusCode == 0 && rec.Request.Error != "")
	select {
	case w.events <- ev:
	default:
		w.droppedEvents.Add(1)
	}
}

func liveUsageBucketOf(unix int64) int64 {
	return unix - unix%store.LiveUsageBucketSeconds
}

func (w *LiveUsageWorker) aggregate() {
	defer w.wg.Done()
	defer close(w.batches)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	current := map[string]*store.LiveUsageBucket{}
	var bucket int64
	closeBucket := func() {
		if len(current) == 0 {
			return
		}
		rows := make([]store.LiveUsageBucket, 0, len(current))
		for _, row := range current {
			rows = append(rows, *row)
		}
		// One order for every write, so that the statement's row locks are always taken
		// in the same sequence.
		sort.Slice(rows, func(i, j int) bool { return rows[i].APIKeyID < rows[j].APIKeyID })
		select {
		case w.batches <- liveUsageBatch{bucket: bucket, rows: rows}:
		default:
			w.droppedRows.Add(uint64(len(rows)))
			w.warn("live usage: write queue full; dropped a bucket", "rows", len(rows))
		}
		current = map[string]*store.LiveUsageBucket{}
	}
	add := func(ev liveUsageEvent) {
		b := liveUsageBucketOf(ev.at)
		switch {
		case bucket == 0:
			bucket = b
		case b > bucket:
			closeBucket()
			bucket = b
		}
		// An event older than the open bucket (a request that finished just before the
		// boundary but arrived after it) counts in the open bucket.
		row := current[ev.key]
		if row == nil {
			if len(current) >= liveUsageMaxKeys {
				w.droppedEvents.Add(1)
				return
			}
			row = &store.LiveUsageBucket{APIKeyID: ev.key}
			current[ev.key] = row
		}
		row.Requests++
		row.Tokens += ev.tokens
		row.PromptTokens += ev.prompt
		row.CompletionTokens += ev.completion
		if ev.failed {
			row.Errors++
		}
		if ev.throttled {
			row.Throttled++
		}
	}
	for {
		select {
		case ev := <-w.events:
			add(ev)
		case <-ticker.C:
			if b := liveUsageBucketOf(w.now().Unix()); bucket != 0 && b > bucket {
				closeBucket()
				bucket = b
			}
		case <-w.done:
			for {
				select {
				case ev := <-w.events:
					add(ev)
				default:
					closeBucket()
					return
				}
			}
		}
	}
}

func (w *LiveUsageWorker) flush() {
	defer w.wg.Done()
	var lastPrune, lastPruneAll time.Time
	for batch := range w.batches {
		ctx, cancel := context.WithTimeout(context.Background(), liveUsageWriteTimeout)
		err := w.server.db.InsertLiveUsageBuckets(ctx, w.instance, batch.bucket, batch.rows)
		cancel()
		if err != nil {
			w.failedRows.Add(uint64(len(batch.rows)))
			w.warn("live usage: write failed; dropped a bucket", "rows", len(batch.rows), "error", err)
		} else {
			w.lastFlush.Store(w.now().Unix())
		}
		now := w.now()
		if now.Sub(lastPrune) < liveUsagePruneEvery {
			continue
		}
		all := now.Sub(lastPruneAll) >= liveUsagePruneAllEvery
		ctx, cancel = context.WithTimeout(context.Background(), liveUsageWriteTimeout)
		_, err = w.server.db.PruneLiveUsageBuckets(ctx, w.instance, now.Unix()-store.LiveUsageRetentionSeconds, all)
		cancel()
		if err != nil {
			w.warn("live usage: prune failed", "error", err)
			continue
		}
		lastPrune = now
		if all {
			lastPruneAll = now
		}
	}
}

// warn logs at most once a minute, so that a database outage does not flood the log.
// It deliberately does not write the system error log: that would be one more database
// write for every bucket while the database is the problem.
func (w *LiveUsageWorker) warn(msg string, args ...any) {
	now := w.now().Unix()
	last := w.lastWarn.Load()
	if now-last < 60 || !w.lastWarn.CompareAndSwap(last, now) {
		return
	}
	slog.Warn(msg, args...)
}

// liveUsageHealth describes this instance's collection for the live screen.
type liveUsageHealth struct {
	Enabled       bool   `json:"enabled"`
	Instance      string `json:"instance"`
	DroppedEvents uint64 `json:"dropped_events"`
	DroppedRows   uint64 `json:"dropped_rows"`
	FailedRows    uint64 `json:"failed_rows"`
	LastFlushAt   string `json:"last_flush_at"`
}

func (s *Server) liveUsageHealth() liveUsageHealth {
	w := s.liveUsage.Load()
	if w == nil {
		return liveUsageHealth{Instance: s.instanceID}
	}
	h := liveUsageHealth{Enabled: true, Instance: w.instance, DroppedEvents: w.droppedEvents.Load(),
		DroppedRows: w.droppedRows.Load(), FailedRows: w.failedRows.Load()}
	if at := w.lastFlush.Load(); at > 0 {
		h.LastFlushAt = time.Unix(at, 0).UTC().Format(time.RFC3339)
	}
	return h
}
