package proxy

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

// fixedGate is a retry gate on a hand-moved clock and without jitter.
func fixedGate(g *retryGate, clock *time.Time) {
	g.now = func() time.Time { return *clock }
	g.jitter = func(time.Duration) time.Duration { return 0 }
}

func TestRetryGateBacksOffExponentially(t *testing.T) {
	clock := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	g := newRetryGate(time.Second, 8*time.Second)
	fixedGate(g, &clock)
	const id = "k:caller"
	if g.cooling(id) != 0 {
		t.Fatal("an unknown caller is cooling")
	}
	if got := g.refused(id, 0); got != time.Second {
		t.Fatalf("first refusal: %v, want 1s", got)
	}
	// A refusal of a request that was already in flight does not escalate.
	clock = clock.Add(300 * time.Millisecond)
	if got := g.refused(id, 0); got != 700*time.Millisecond || g.cooling(id) != 700*time.Millisecond {
		t.Fatalf("in-flight refusal: %v, cooling %v", got, g.cooling(id))
	}
	// Each refusal after waiting doubles, up to the cap; the hint wins when larger.
	for _, want := range []time.Duration{2, 4, 8, 8} {
		clock = clock.Add(g.cooling(id))
		if g.cooling(id) != 0 {
			t.Fatal("still cooling after the wait")
		}
		if got := g.refused(id, 0); got != want*time.Second {
			t.Fatalf("got %v, want %vs", got, want)
		}
	}
	clock = clock.Add(g.cooling(id))
	if got := g.refused(id, 60*time.Second); got != 60*time.Second || g.cooling(id) != 8*time.Second {
		t.Fatalf("hint: advertised %v, enforced %v", got, g.cooling(id))
	}
	// Success clears the caller; so does a quiet spell.
	g.succeeded(id)
	if g.cooling(id) != 0 || g.size.Load() != 0 {
		t.Fatal("success did not clear the caller")
	}
	g.refused(id, 0)
	clock = clock.Add(time.Second)
	g.refused(id, 0) // strike 2
	clock = clock.Add(time.Minute)
	if got := g.refused(id, 0); got != time.Second {
		t.Fatalf("after a quiet spell: %v, want the base again", got)
	}
	g.reset()
	if g.cooling(id) != 0 || g.size.Load() != 0 {
		t.Fatal("reset left the caller")
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	for value, want := range map[string]time.Duration{
		"":                              0,
		"7":                             7 * time.Second,
		"-3":                            0,
		"soon":                          0,
		"Thu, 17 Dec 2026 09:00:30 GMT": 30 * time.Second,
	} {
		if got := parseRetryAfter(value, now); got != want {
			t.Errorf("%q: %v, want %v", value, got, want)
		}
	}
	if retryAfterSeconds(1500*time.Millisecond) != "2" || retryAfterSeconds(0) != "1" {
		t.Fatal("Retry-After must round up and never say 0")
	}
}

// A provider answering 503 without Retry-After: the caller gets one, an early retry is
// refused at the door without reaching the provider, and success clears the cooldown.
func TestRetryGateRefusesEarlyRetriesWithoutReachingTheProvider(t *testing.T) {
	var hits, busy atomic.Int32
	busy.Store(1)
	env := newCaptureEnv(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if busy.Load() == 1 {
			writeJSONBody(w, http.StatusServiceUnavailable, `{"error":{"message":"overloaded","type":"server_error"}}`)
			return
		}
		writeJSONBody(w, http.StatusOK, consoleCompletionJSON)
	}, func(cfg *config.Config) {
		cfg.Limits.RetryGate, cfg.Limits.RetryGateBaseSeconds, cfg.Limits.RetryGateMaxSeconds = true, 1, 60
	})
	clock := time.Now()
	fixedGate(env.server.retryGateRef(), &clock)
	send := func() *http.Response {
		resp, _ := env.post(t, "/v1/chat/completions", chatBody("test-model", false))
		return resp
	}

	first := send()
	if first.StatusCode != http.StatusServiceUnavailable || first.Header.Get("Retry-After") != "1" {
		t.Fatalf("first: %d Retry-After %q", first.StatusCode, first.Header.Get("Retry-After"))
	}
	upstreamHits := hits.Load()
	early := send()
	if early.StatusCode != http.StatusTooManyRequests || early.Header.Get("X-Retry-Gate") != "cooldown" || early.Header.Get("Retry-After") != "1" {
		t.Fatalf("early retry: %d gate %q Retry-After %q", early.StatusCode, early.Header.Get("X-Retry-Gate"), early.Header.Get("Retry-After"))
	}
	if hits.Load() != upstreamHits {
		t.Fatal("the early retry reached the provider")
	}
	clock = clock.Add(time.Second)
	if again := send(); again.StatusCode != http.StatusServiceUnavailable || again.Header.Get("Retry-After") != "2" {
		t.Fatalf("after waiting: %d Retry-After %q, want 503 and a doubled 2", again.StatusCode, again.Header.Get("Retry-After"))
	}
	busy.Store(0)
	clock = clock.Add(2 * time.Second)
	for i := 0; i < 2; i++ {
		if ok := send(); ok.StatusCode != http.StatusOK {
			t.Fatalf("recovered call %d: %d", i, ok.StatusCode)
		}
	}
	waitFor(t, 5*time.Second, func() bool {
		rows, err := env.db.RecentRequests(context.Background(), store.RequestFilter{Limit: 10})
		for _, row := range rows {
			if row.StatusCode == http.StatusTooManyRequests && row.Error == retryGateErrorCode {
				return err == nil
			}
		}
		return false
	})
}

// The kill switch refuses before authentication. Its log rows, and the retry gate's, carry
// the presented key's id — from the cache for a key seen before, from the store for one
// that was not — and lifting the switch lets cooling callers straight back in.
func TestRefusalsBeforeAuthenticationRecordThePresentedKey(t *testing.T) {
	env := newConsoleEnv(t, func(cfg *config.Config) {
		cfg.Limits.RetryGate, cfg.Limits.RetryGateBaseSeconds, cfg.Limits.RetryGateMaxSeconds = true, 1, 60
	})
	if resp, body := env.chat(t, env.aliceKey1, "test-model", false); resp.StatusCode != http.StatusOK {
		t.Fatalf("chat: %d %s", resp.StatusCode, body)
	}
	flip := func(disabled bool) {
		t.Helper()
		resp, body := env.call(t, http.MethodPost, env.admin, "/admin/kill-switch", map[string]any{"disabled": disabled, "reason": "incident drill"})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("kill switch: %d %s", resp.StatusCode, body)
		}
	}
	flip(true)
	for _, secret := range []string{env.aliceKey1, env.aliceKey2} {
		resp, _ := env.chat(t, secret, "test-model", false)
		if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "60" || resp.Header.Get("X-Kill-Switch") != "global" {
			t.Fatalf("kill switch answer: %d Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
		}
	}
	if resp, _ := env.chat(t, env.aliceKey1, "test-model", false); resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("immediate retry: %d, want 429 retry_too_soon", resp.StatusCode)
	}
	want := map[string]string{"kill_switch_active/" + aliceKeyID1: "", "kill_switch_active/" + aliceKeyID2: "", retryGateErrorCode + "/" + aliceKeyID1: ""}
	waitFor(t, 5*time.Second, func() bool {
		rows, err := env.db.RecentRequests(context.Background(), store.RequestFilter{Limit: 20})
		if err != nil {
			return false
		}
		seen := 0
		for _, row := range rows {
			if _, ok := want[row.Error+"/"+row.APIKeyID]; ok {
				seen++
			}
		}
		return seen == len(want)
	})
	flip(false)
	if resp, body := env.chat(t, env.aliceKey1, "test-model", false); resp.StatusCode != http.StatusOK {
		t.Fatalf("after lifting the kill switch: %d %s", resp.StatusCode, body)
	}
}
