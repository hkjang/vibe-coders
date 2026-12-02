package proxy

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"vibe-coders/internal/config"
)

func TestKeyRateLimiterRequestsSlideOverSixtySeconds(t *testing.T) {
	var l keyRateLimiter
	const now = int64(1_000_000)
	// Three requests a minute: one at t, two at t+10.
	for i, at := range []int64{now, now + 10, now + 10} {
		d := l.admit("k", at, 3, 0, 0)
		if !d.Allowed || d.RequestsRemaining != int64(2-i) {
			t.Fatalf("request %d: %+v", i, d)
		}
	}
	// The fourth is refused until the first leaves the window, 60 seconds after it.
	d := l.admit("k", now+20, 3, 0, 0)
	if d.Allowed || d.Reason != "requests" || d.RetryAfter != 40 || d.RequestsRemaining != 0 || d.RequestsReset != 40 {
		t.Fatalf("refusal: %+v", d)
	}
	// A refused request is not counted: the window still holds three.
	if requests, _ := l.current("k", now+20); requests != 3 {
		t.Fatalf("window holds %d requests after a refusal", requests)
	}
	if d := l.admit("k", now+59, 3, 0, 0); d.Allowed || d.RetryAfter != 1 {
		t.Fatalf("one second early: %+v", d)
	}
	// At t+60 the first request has left; at t+70 the other two have.
	if d := l.admit("k", now+60, 3, 0, 0); !d.Allowed || d.RequestsRemaining != 0 || d.RequestsReset != 10 {
		t.Fatalf("after the first left: %+v", d)
	}
	if d := l.admit("k", now+60, 3, 0, 0); d.Allowed || d.RetryAfter != 10 {
		t.Fatalf("window is full again: %+v", d)
	}
	if d := l.admit("k", now+70, 3, 0, 0); !d.Allowed || d.RequestsRemaining != 1 {
		t.Fatalf("after the next two left: %+v", d)
	}
	// Another key has its own window.
	if d := l.admit("other", now+20, 3, 0, 0); !d.Allowed || d.RequestsRemaining != 2 {
		t.Fatalf("another key: %+v", d)
	}
	// A long silence empties the window in one step.
	if d := l.admit("k", now+10_000, 3, 0, 0); !d.Allowed || d.RequestsRemaining != 2 {
		t.Fatalf("after a long silence: %+v", d)
	}
	// A clock that steps back does not lose or resurrect counts.
	if d := l.admit("k", now+9_990, 3, 0, 0); !d.Allowed || d.RequestsRemaining != 1 {
		t.Fatalf("after a clock step back: %+v", d)
	}
}

func TestKeyRateLimiterTokensEstimateThenCorrection(t *testing.T) {
	var l keyRateLimiter
	const now = int64(2_000_000)
	// 100 tokens a minute. The first request is estimated at 40.
	first := l.admit("k", now, 0, 100, 40)
	if !first.Allowed || first.TokensRemaining != 60 || first.Second != now {
		t.Fatalf("first: %+v", first)
	}
	// It really used 90: the correction replaces the estimate in the second it was counted.
	l.settle("k", first.Second, 90-40)
	if _, tokens := l.current("k", now+5); tokens != 90 {
		t.Fatalf("after correction the window holds %d tokens", tokens)
	}
	// 90 + 20 would pass 100: refused until the 90 leave, 60 seconds after they were counted.
	d := l.admit("k", now+5, 0, 100, 20)
	if d.Allowed || d.Reason != "tokens" || d.RetryAfter != 55 || d.TokensRemaining != 10 || d.TokensReset != 55 {
		t.Fatalf("refusal: %+v", d)
	}
	// 90 + 10 is exactly the limit: admitted.
	second := l.admit("k", now+5, 0, 100, 10)
	if !second.Allowed || second.TokensRemaining != 0 {
		t.Fatalf("up to the limit: %+v", second)
	}
	// It used less than estimated: the correction gives the difference back.
	l.settle("k", second.Second, 4-10)
	if _, tokens := l.current("k", now+6); tokens != 94 {
		t.Fatalf("after a downward correction the window holds %d tokens", tokens)
	}
	// A correction can never take a second below zero, and one for a second that
	// already left the window changes nothing.
	l.settle("k", second.Second, -1_000)
	if _, tokens := l.current("k", now+6); tokens != 90 {
		t.Fatalf("an oversized downward correction left %d tokens", tokens)
	}
	l.settle("k", first.Second, 500)
	if _, tokens := l.current("k", now+6); tokens != 590 {
		t.Fatalf("a correction inside the window was not applied: %d", tokens)
	}
	l.settle("k", first.Second, 500)
	if _, tokens := l.current("k", now+61); tokens != 0 {
		t.Fatalf("tokens that left the window are still counted: %d", tokens)
	}
	l.settle("k", first.Second, 500) // the second has left: no effect
	l.settle("unknown", now, 500)    // a key with no window: no effect, no state
	if _, tokens := l.current("k", now+61); tokens != 0 || l.size() != 1 {
		t.Fatalf("a late correction was applied: %d tokens, %d keys", tokens, l.size())
	}

	// A request larger than the whole limit is admitted into an empty window (it could
	// never run otherwise) and blocks the key until it leaves.
	big := l.admit("big", now, 0, 100, 5_000)
	if !big.Allowed || big.TokensRemaining != 0 {
		t.Fatalf("oversized request into an empty window: %+v", big)
	}
	if d := l.admit("big", now+1, 0, 100, 1); d.Allowed || d.RetryAfter != 59 {
		t.Fatalf("after an oversized request: %+v", d)
	}
	// Both limits at once: whichever is hit first refuses.
	for i := 0; i < 2; i++ {
		if d := l.admit("both", now, 2, 1_000, 10); !d.Allowed {
			t.Fatalf("both limits, request %d: %+v", i, d)
		}
	}
	if d := l.admit("both", now, 2, 1_000, 10); d.Allowed || d.Reason != "requests" || d.TokensRemaining != 980 {
		t.Fatalf("both limits: %+v", d)
	}
}

func TestKeyRateLimiterEvictsIdleKeysAndStaysBounded(t *testing.T) {
	var l keyRateLimiter
	const now = int64(3_000_000)
	for i := 0; i < 5_000; i++ {
		l.admit(fmt.Sprintf("key-%d", i), now, 10, 0, 0)
	}
	if l.size() != 5_000 {
		t.Fatalf("tracking %d keys", l.size())
	}
	// A minute later their windows are empty. Traffic of other keys sweeps the shards
	// it lands on, and enough of it sweeps them all.
	for i := 0; i < 2_000; i++ {
		l.admit(fmt.Sprintf("fresh-%d", i), now+61, 10, 0, 0)
	}
	if got := l.size(); got != 2_000 {
		t.Fatalf("idle keys were not evicted: tracking %d keys", got)
	}
	// More keys than the cap, all active in the same minute: the limiter stops growing.
	for i := 0; i < rateLimiterShards*rateLimiterShardCap+3_000; i++ {
		l.admit(fmt.Sprintf("flood-%d", i), now+62, 10, 0, 0)
	}
	if got := l.size(); got > rateLimiterShards*rateLimiterShardCap {
		t.Fatalf("limiter grew to %d keys, past its cap of %d", got, rateLimiterShards*rateLimiterShardCap)
	}
	l.reset()
	if l.size() != 0 {
		t.Fatalf("reset left %d keys", l.size())
	}
	if requests, tokens := l.current("key-1", now+62); requests != 0 || tokens != 0 || l.size() != 0 {
		t.Fatal("reading a key created state for it")
	}
}

// Run with -race. Exactly the limit is admitted however the callers interleave, and
// concurrent corrections net out.
func TestKeyRateLimiterConcurrentAdmission(t *testing.T) {
	var l keyRateLimiter
	const (
		now     = int64(4_000_000)
		limit   = 500
		workers = 32
		each    = 100
	)
	var admitted atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				if d := l.admit("shared", now+int64(i%3), limit, 0, 7); d.Allowed {
					admitted.Add(1)
					l.settle("shared", d.Second, 3) // each really used 10
				}
				l.admit(fmt.Sprintf("own-%d", w), now, limit, 0, 1)
				l.current("shared", now+2)
			}
		}(w)
	}
	wg.Wait()
	requests, tokens := l.current("shared", now+2)
	if admitted.Load() != limit || requests != limit || tokens != limit*10 {
		t.Fatalf("admitted %d, window holds %d requests and %d tokens; want %d, %d, %d", admitted.Load(), requests, tokens, limit, limit, limit*10)
	}
	if l.size() != workers+1 {
		t.Fatalf("tracking %d keys", l.size())
	}
}

// rateLimitPipeline builds the pipeline state the rate limit step sees for one request.
// The step runs before routing, so what it has is the body, not the audit record.
func rateLimitPipeline(s *Server, apiKeyID string) *requestPipeline {
	return &requestPipeline{
		s: s, w: httptest.NewRecorder(), r: httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil), apiKeyID: apiKeyID,
		body: []byte(`{"model":"test-model","messages":[{"role":"user","content":"hello from main.go"}]}`),
	}
}

func TestRateLimitStepIsInertWhenBothLimitsAreZero(t *testing.T) {
	s := &Server{metrics: &Metrics{}}
	rc := rateLimitPipeline(s, "key_a")
	for i := 0; i < 1_000; i++ {
		if !rc.stepRateLimit() {
			t.Fatal("refused with the limiter off")
		}
	}
	if s.keyLimiter.size() != 0 || rc.rateAdmitted || len(rc.w.Header()) != 0 {
		t.Fatalf("the disabled step touched state: %d keys, admitted=%v, headers=%v", s.keyLimiter.size(), rc.rateAdmitted, rc.w.Header())
	}
	// "No map or lock access" is not observable from outside, but allocation is, and
	// so is the shard state: every shard is still its zero value.
	if allocs := testing.AllocsPerRun(1_000, func() { rc.stepRateLimit() }); allocs != 0 {
		t.Fatalf("the disabled step allocates %v times per request", allocs)
	}
	for i := range s.keyLimiter.shards {
		if s.keyLimiter.shards[i].keys != nil || s.keyLimiter.shards[i].lastSweep != 0 {
			t.Fatalf("shard %d was touched", i)
		}
	}

	// Identities that are not one key are never limited, even with the limiter on:
	// admin_chat_test is shared by every administrator's chat test without a key.
	s.limitsRuntime.Store(&config.LimitsConfig{KeyRPM: 1})
	for _, identity := range []string{"anonymous", "passthrough", "admin_chat_test", ""} {
		rc := rateLimitPipeline(s, identity)
		for i := 0; i < 3; i++ {
			if !rc.stepRateLimit() {
				t.Fatalf("identity %q was rate limited", identity)
			}
		}
	}
	if s.keyLimiter.size() != 0 {
		t.Fatal("a shared identity got a window")
	}
	// GET requests (the model list) are not counted either.
	get := rateLimitPipeline(s, "key_a")
	get.r = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	for i := 0; i < 3; i++ {
		if !get.stepRateLimit() {
			t.Fatal("a GET was rate limited")
		}
	}
	// A real key is: one request a minute.
	limited := rateLimitPipeline(s, "key_a")
	if !limited.stepRateLimit() || !limited.rateAdmitted {
		t.Fatal("first request refused")
	}
	limited.w = httptest.NewRecorder()
	if limited.stepRateLimit() {
		t.Fatal("second request inside the minute was admitted")
	}
	rec := limited.w.(*httptest.ResponseRecorder)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || limited.blockError != rateLimitErrorCode {
		t.Fatalf("refusal: %d %v error=%q", rec.Code, rec.Header(), limited.blockError)
	}
}

// BenchmarkRateLimitStepDisabled is the cost the limiter adds to every request of a
// deployment that does not use it (the default).
func BenchmarkRateLimitStepDisabled(b *testing.B) {
	s := &Server{metrics: &Metrics{}}
	rc := rateLimitPipeline(s, "key_bench")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !rc.stepRateLimit() {
			b.Fatal("refused")
		}
	}
}

// BenchmarkRateLimiterAdmit is the limiter itself with both limits on: one admission
// and the correction that follows it, for a key that is already tracked.
func BenchmarkRateLimiterAdmit(b *testing.B) {
	var l keyRateLimiter
	const now = int64(5_000_000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Advance a second every thousand requests so the window keeps sliding.
		d := l.admit("key_bench", now+int64(i/1000), 1<<30, 1<<40, 120)
		l.settle("key_bench", d.Second, 35)
	}
}

// BenchmarkRateLimiterAdmitParallel is the same under contention, across 1,000 keys.
func BenchmarkRateLimiterAdmitParallel(b *testing.B) {
	var l keyRateLimiter
	const now = int64(6_000_000)
	keys := make([]string, 1000)
	for i := range keys {
		keys[i] = fmt.Sprintf("key_bench_%d", i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			d := l.admit(keys[i%len(keys)], now, 1<<30, 1<<40, 120)
			l.settle(keys[i%len(keys)], d.Second, 35)
			i++
		}
	})
}

// BenchmarkRateLimitStepEnabled is the whole pipeline step with both limits on: the
// token estimate of the prompt, the admission, and the response headers.
func BenchmarkRateLimitStepEnabled(b *testing.B) {
	s := &Server{metrics: &Metrics{}}
	s.limitsRuntime.Store(&config.LimitsConfig{KeyRPM: 1 << 30, KeyTPM: 1 << 40})
	rc := rateLimitPipeline(s, "key_bench")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !rc.stepRateLimit() {
			b.Fatal("refused")
		}
	}
}
