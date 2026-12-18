package proxy

import (
	"context"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// retryGate makes /v1 callers back off exponentially after the gateway refuses them with
// 429 or 503, instead of trusting every client to do so.
//
// A refusal starts a cooldown for the caller (the presented API key, or the client IP
// when there is none): base, then 2×, 4×… up to max. A request that arrives before the
// cooldown ends is refused at the door with 429 retry_too_soon — no database read, no
// upstream call — so a fleet of agents retrying in a tight loop during an outage cannot
// pile onto the store or the providers. Only a refusal that happens after the caller
// waited the cooldown out raises the next one; refusals of requests that were already in
// flight together count once. Any successful response clears the caller.
//
// The cooldown is the enforced minimum. Retry-After advertises the larger of it and the
// refusal's own hint (the rate limiter's window, the kill switch's 60 seconds, the
// provider's header), and every 429/503 on /v1 carries one.
//
// State is per gateway instance and in memory, bounded by retryGateMaxEntries.
type retryGate struct {
	base, max time.Duration
	entries   sync.Map // identity -> *retryGateEntry
	size      atomic.Int64
	lastSweep atomic.Int64
	now       func() time.Time
	jitter    func(time.Duration) time.Duration
}

type retryGateEntry struct {
	mu      sync.Mutex
	strikes int
	until   time.Time
	last    time.Time
}

const (
	retryGateMaxEntries = 100_000
	retryGateMaxStrikes = 16
	retryGateErrorCode  = "retry_too_soon"
)

func newRetryGate(base, max time.Duration) *retryGate {
	if base <= 0 {
		base = time.Second
	}
	if max < base {
		max = base
	}
	return &retryGate{
		base: base, max: max, now: time.Now,
		// Up to a quarter more, so callers refused together do not come back together.
		jitter: func(d time.Duration) time.Duration { return time.Duration(rand.Int64N(int64(d)/4 + 1)) },
	}
}

// retryGateIdentity names the caller a refusal is charged to. The key is hashed the way
// authentication hashes it; the plaintext is never kept.
func retryGateIdentity(r *http.Request) string {
	if token := bearerToken(r.Header.Get("Authorization")); token != "" {
		return "k:" + hashProxyKey(token)
	}
	return "ip:" + clientIP(r)
}

// cooling reports how long the caller still has to wait, or 0 when it may proceed.
func (g *retryGate) cooling(id string) time.Duration {
	v, ok := g.entries.Load(id)
	if !ok {
		return 0
	}
	e := v.(*retryGateEntry)
	e.mu.Lock()
	defer e.mu.Unlock()
	if left := e.until.Sub(g.now()); left > 0 {
		return left
	}
	return 0
}

// refused records a 429/503 for the caller and returns the Retry-After to advertise.
func (g *retryGate) refused(id string, hint time.Duration) time.Duration {
	now := g.now()
	e := g.entry(id, now)
	if e == nil {
		// Over the entry bound: advertise without remembering.
		return max(hint, g.base)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.last.IsZero() && now.Sub(e.last) > 2*g.max {
		e.strikes = 0
	}
	e.last = now
	if !now.Before(e.until) {
		e.strikes = min(e.strikes+1, retryGateMaxStrikes)
		cooldown := g.base << (e.strikes - 1)
		if cooldown <= 0 || cooldown > g.max {
			cooldown = g.max
		}
		cooldown = min(cooldown+g.jitter(cooldown), g.max)
		e.until = now.Add(cooldown)
	}
	return max(e.until.Sub(now), hint)
}

// succeeded forgets the caller after a response that was not refused.
func (g *retryGate) succeeded(id string) {
	if _, ok := g.entries.LoadAndDelete(id); ok {
		g.size.Add(-1)
	}
}

// reset forgets every caller, e.g. when an operator lifts the kill switch.
func (g *retryGate) reset() {
	g.entries.Range(func(k, _ any) bool {
		if _, ok := g.entries.LoadAndDelete(k); ok {
			g.size.Add(-1)
		}
		return true
	})
}

func (g *retryGate) entry(id string, now time.Time) *retryGateEntry {
	if v, ok := g.entries.Load(id); ok {
		return v.(*retryGateEntry)
	}
	if g.size.Load() >= retryGateMaxEntries {
		g.sweep(now)
		if g.size.Load() >= retryGateMaxEntries {
			return nil
		}
	}
	v, loaded := g.entries.LoadOrStore(id, &retryGateEntry{})
	if !loaded {
		g.size.Add(1)
	}
	return v.(*retryGateEntry)
}

// sweep drops callers whose strikes have lapsed. It runs at most once a second, and only
// when the bound is reached, so it never sits on the request path in normal operation.
func (g *retryGate) sweep(now time.Time) {
	last := g.lastSweep.Load()
	if now.UnixNano()-last < int64(time.Second) || !g.lastSweep.CompareAndSwap(last, now.UnixNano()) {
		return
	}
	g.entries.Range(func(k, v any) bool {
		e := v.(*retryGateEntry)
		e.mu.Lock()
		stale := now.After(e.until) && now.Sub(e.last) > 2*g.max
		e.mu.Unlock()
		if stale {
			if _, ok := g.entries.LoadAndDelete(k); ok {
				g.size.Add(-1)
			}
		}
		return true
	})
}

// parseRetryAfter reads a Retry-After value in seconds or as an HTTP date.
func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if secs, err := strconv.ParseInt(value, 10, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(min(secs, 365*24*3600)) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil && at.After(now) {
		return at.Sub(now)
	}
	return 0
}

// retryAfterSeconds rounds up, so a caller never comes back a fraction early.
func retryAfterSeconds(d time.Duration) string {
	secs := int64((d + time.Second - 1) / time.Second)
	return strconv.FormatInt(max(secs, 1), 10)
}

// applyRetryGate runs as the response status is written: a 429/503 gets its Retry-After
// and starts or extends the caller's cooldown; anything below 400 clears it.
func (w *statusResponseWriter) applyRetryGate(code int) {
	if w.gate == nil || w.gateID == "" {
		return
	}
	switch {
	case code == http.StatusTooManyRequests || code == http.StatusServiceUnavailable:
		h := w.Header()
		wait := w.gate.refused(w.gateID, parseRetryAfter(h.Get("Retry-After"), w.gate.now()))
		h.Set("Retry-After", retryAfterSeconds(wait))
	case code < 400:
		w.gate.succeeded(w.gateID)
	}
}

// refuseTooSoon answers a caller that came back before its cooldown ended.
func (s *Server) refuseTooSoon(rc *requestPipeline, wait time.Duration) {
	if s.metrics != nil {
		s.metrics.IncRetryGated()
	}
	rc.blockError = retryGateErrorCode
	rc.w.Header().Set("Retry-After", retryAfterSeconds(wait))
	rc.w.Header().Set("X-Retry-Gate", "cooldown")
	writeOpenAIError(rc.w, http.StatusTooManyRequests,
		"retried before the previous refusal's backoff ended; wait "+retryAfterSeconds(wait)+"s (Retry-After) and back off exponentially on repeated 429/503",
		"rate_limit_error", retryGateErrorCode)
}

func (s *Server) retryGateRef() *retryGate { return s.retryGate.Load() }

// presentedKeyCache remembers which API key id a presented key hash belongs to, filled
// by every authentication lookup. Refusals that happen before or instead of
// authentication — the kill switch, the retry gate, a database outage, a disabled key —
// use it to record the caller's key id instead of an empty one.
type presentedKeyCache struct {
	ids     sync.Map // key hash -> key id
	size    atomic.Int64
	lookups chan struct{} // bounds database fallbacks during a refusal storm
}

const presentedKeyCacheMax = 50_000

func newPresentedKeyCache() *presentedKeyCache {
	return &presentedKeyCache{lookups: make(chan struct{}, 4)}
}

func (c *presentedKeyCache) remember(hash, id string) {
	if hash == "" || id == "" {
		return
	}
	if _, loaded := c.ids.Load(hash); loaded {
		c.ids.Store(hash, id)
		return
	}
	if c.size.Load() >= presentedKeyCacheMax {
		return
	}
	if _, loaded := c.ids.LoadOrStore(hash, id); !loaded {
		c.size.Add(1)
	}
}

func (c *presentedKeyCache) lookup(hash string) string {
	if v, ok := c.ids.Load(hash); ok {
		return v.(string)
	}
	return ""
}

// presentedKeyID resolves the key id of a refused request for its log row. It never
// authenticates anything: the id only says which key was presented.
//
// The cache answers almost every case. On a miss for a gateway-issued key it reads the
// store once, with a short timeout and at most four reads at a time; when the store
// itself is what failed, or the bound is reached, the row keeps an empty id rather than
// adding load during the incident.
func (s *Server) presentedKeyID(r *http.Request, storeDown bool) string {
	token := bearerToken(r.Header.Get("Authorization"))
	if token == "" || s.presentedKeys == nil {
		return ""
	}
	hash := hashProxyKey(token)
	if id := s.presentedKeys.lookup(hash); id != "" {
		return id
	}
	if !strings.HasPrefix(token, "pcg_") {
		if !s.cfg.Auth.Enabled && s.cfg.Auth.AttributeExternalKeys {
			return "key_" + hash[:16]
		}
		return ""
	}
	if storeDown || s.db == nil {
		return ""
	}
	select {
	case s.presentedKeys.lookups <- struct{}{}:
	default:
		return ""
	}
	defer func() { <-s.presentedKeys.lookups }()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 300*time.Millisecond)
	defer cancel()
	key, found, err := s.db.FindActiveAPIKeyByHash(ctx, hash)
	if err != nil || !found {
		return ""
	}
	s.presentedKeys.remember(hash, key.ID)
	return key.ID
}
