package proxy

import (
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"vibe-coders/internal/audit"
	"vibe-coders/internal/store"
)

// Per-key rate limiting (docs/USER_CONSOLE_DESIGN.md section 3.4).
//
// limits.key_rpm and limits.key_tpm cap what one API key may send in any 60 seconds, in
// requests and in tokens. The counters live in this process: with several gateway
// instances each one enforces the limit on the traffic it sees. That is the documented
// trade for a check that costs no database round trip on the request path.
//
// The window slides in one-second steps: 60 buckets per key, and a running total that
// drops a bucket as it ages out, so admitting a request is O(1) and never sums the
// window. Both settings default to 0, and then the pipeline step returns before it
// touches this file's state at all (see stepRateLimit).

const (
	rateWindowSeconds = 60
	// rateLimiterShards spreads keys over independent locks so that concurrent
	// requests of different keys do not queue behind one mutex.
	rateLimiterShards = 64
	// rateLimiterShardCap bounds the keys one shard tracks (about 65,000 keys and
	// 50 MB in total at the very worst). Idle keys are evicted long before that; the
	// cap is what holds if more distinct keys than that are active inside one minute.
	rateLimiterShardCap = 1024
	// rateLimiterSweepEvery is how often, in seconds, a shard drops its idle keys.
	rateLimiterSweepEvery = 30
)

// keyWindow is one key's last 60 seconds. Bucket t%60 holds second t, and is valid
// while t > head-60; advance clears the buckets that aged out.
type keyWindow struct {
	head     int64 // the newest second the window has been advanced to
	reqTotal int64
	tokTotal int64
	reqs     [rateWindowSeconds]uint32
	toks     [rateWindowSeconds]int64
}

func (w *keyWindow) advance(now int64) {
	if now <= w.head {
		return // same second, or a clock that stepped back: keep counting in place
	}
	if now-w.head >= rateWindowSeconds {
		*w = keyWindow{head: now}
		return
	}
	for t := w.head + 1; t <= now; t++ {
		i := t % rateWindowSeconds
		w.reqTotal -= int64(w.reqs[i])
		w.tokTotal -= w.toks[i]
		w.reqs[i], w.toks[i] = 0, 0
	}
	w.head = now
}

// oldestRequest returns how many seconds until the oldest counted request leaves the
// window, or 0 when the window holds none.
func (w *keyWindow) oldestRequest() int {
	for t := w.head - rateWindowSeconds + 1; t <= w.head; t++ {
		if w.reqs[t%rateWindowSeconds] > 0 {
			return int(t + rateWindowSeconds - w.head)
		}
	}
	return 0
}

// tokensFreeIn returns how many seconds until at least need tokens have left the
// window. When the window never frees that many (one request larger than the whole
// limit), it returns when the window is empty, which is when such a request is admitted.
func (w *keyWindow) tokensFreeIn(need int64) int {
	var freed int64
	last := 0
	for t := w.head - rateWindowSeconds + 1; t <= w.head; t++ {
		n := w.toks[t%rateWindowSeconds]
		if n <= 0 {
			continue
		}
		freed += n
		last = int(t + rateWindowSeconds - w.head)
		if freed >= need {
			return last
		}
	}
	return last
}

type rateShard struct {
	mu        sync.Mutex
	keys      map[string]*keyWindow
	lastSweep int64
}

// keyRateLimiter is the per-instance limiter. Its zero value is ready to use.
type keyRateLimiter struct {
	shards [rateLimiterShards]rateShard
}

// rateDecision is the outcome of admitting one request.
type rateDecision struct {
	Allowed bool
	// Reason is "requests" or "tokens" when the request was refused.
	Reason     string
	RetryAfter int // seconds, at least 1 when refused
	// The remaining budget and the seconds until it starts to grow back, after this
	// request was counted. Meaningful only for a limit that is on.
	RequestsRemaining int64
	RequestsReset     int
	TokensRemaining   int64
	TokensReset       int
	// Second is the bucket the request was counted in; settle corrects that bucket.
	Second int64
}

func (l *keyRateLimiter) shard(key string) *rateShard {
	// FNV-1a, inline so that hashing a key allocates nothing.
	h := uint32(2166136261)
	for i := 0; i < len(key); i++ {
		h ^= uint32(key[i])
		h *= 16777619
	}
	return &l.shards[h%rateLimiterShards]
}

// sweepLocked drops keys whose window is empty: with no request in the last 60 seconds
// a key has nothing left to count, so forgetting it loses nothing.
func (sh *rateShard) sweepLocked(now int64) {
	for key, w := range sh.keys {
		if now-w.head >= rateWindowSeconds {
			delete(sh.keys, key)
		}
	}
	sh.lastSweep = now
}

func (sh *rateShard) windowLocked(key string, now int64) *keyWindow {
	if sh.keys == nil {
		sh.keys = map[string]*keyWindow{}
	}
	if now-sh.lastSweep >= rateLimiterSweepEvery {
		sh.sweepLocked(now)
	}
	w := sh.keys[key]
	if w == nil {
		if len(sh.keys) >= rateLimiterShardCap {
			sh.sweepLocked(now)
			// Still full: every tracked key was active in the last minute. Drop the
			// one seen longest ago rather than grow without bound.
			if len(sh.keys) >= rateLimiterShardCap {
				oldestKey, oldest := "", now+1
				for k, kw := range sh.keys {
					if kw.head < oldest {
						oldestKey, oldest = k, kw.head
					}
				}
				delete(sh.keys, oldestKey)
			}
		}
		w = &keyWindow{head: now}
		sh.keys[key] = w
	}
	w.advance(now)
	return w
}

// admit counts one request of key at second now against rpm and tpm (0 = that limit is
// off) and reports whether it may proceed. tokens is the request's estimated size.
//
// A request is refused when it would take the window past a limit. One exception keeps
// the token limit from being a size limit in disguise: a request is always admitted into
// an empty window, even if its estimate alone exceeds tpm; otherwise it could never run.
func (l *keyRateLimiter) admit(key string, now int64, rpm, tpm int, tokens int64) rateDecision {
	if tokens < 0 {
		tokens = 0
	}
	sh := l.shard(key)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	w := sh.windowLocked(key, now)

	if rpm > 0 && w.reqTotal+1 > int64(rpm) {
		d := rateDecision{Reason: "requests", RetryAfter: max(w.oldestRequest(), 1)}
		w.fill(&d, rpm, tpm)
		return d
	}
	if tpm > 0 && w.tokTotal > 0 && w.tokTotal+tokens > int64(tpm) {
		d := rateDecision{Reason: "tokens", RetryAfter: max(w.tokensFreeIn(w.tokTotal+tokens-int64(tpm)), 1)}
		w.fill(&d, rpm, tpm)
		return d
	}
	i := w.head % rateWindowSeconds
	w.reqs[i]++
	w.reqTotal++
	w.toks[i] += tokens
	w.tokTotal += tokens
	d := rateDecision{Allowed: true, Second: w.head}
	w.fill(&d, rpm, tpm)
	return d
}

func (w *keyWindow) fill(d *rateDecision, rpm, tpm int) {
	if rpm > 0 {
		d.RequestsRemaining = max(int64(rpm)-w.reqTotal, 0)
		d.RequestsReset = w.oldestRequest()
	}
	if tpm > 0 {
		d.TokensRemaining = max(int64(tpm)-w.tokTotal, 0)
		d.TokensReset = w.tokensFreeIn(1)
	}
}

// settle replaces the estimate a request was admitted with by what it really used:
// delta is actual minus estimate, applied to the second it was counted in. A request
// that outlived the window has already left it, and then there is nothing to correct.
func (l *keyRateLimiter) settle(key string, second, delta int64) {
	if delta == 0 {
		return
	}
	sh := l.shard(key)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	w := sh.keys[key]
	if w == nil || second <= w.head-rateWindowSeconds || second > w.head {
		return
	}
	i := second % rateWindowSeconds
	if w.toks[i]+delta < 0 {
		delta = -w.toks[i]
	}
	w.toks[i] += delta
	w.tokTotal += delta
}

// revert takes back an admission: one request and its tokens counted at second. It is
// used when a request admitted into its key's bucket is then refused by its user's.
func (l *keyRateLimiter) revert(key string, second, tokens int64) {
	sh := l.shard(key)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	w := sh.keys[key]
	if w == nil || second <= w.head-rateWindowSeconds || second > w.head {
		return
	}
	i := second % rateWindowSeconds
	if w.reqs[i] > 0 {
		w.reqs[i]--
		w.reqTotal--
	}
	tokens = min(max(tokens, 0), w.toks[i])
	w.toks[i] -= tokens
	w.tokTotal -= tokens
}

// current returns the requests and tokens key has in the window at second now, without
// creating state for a key that has none.
func (l *keyRateLimiter) current(key string, now int64) (requests, tokens int64) {
	sh := l.shard(key)
	sh.mu.Lock()
	defer sh.mu.Unlock()
	w := sh.keys[key]
	if w == nil {
		return 0, 0
	}
	w.advance(now)
	return w.reqTotal, w.tokTotal
}

// size returns how many keys the limiter tracks.
func (l *keyRateLimiter) size() int {
	n := 0
	for i := range l.shards {
		sh := &l.shards[i]
		sh.mu.Lock()
		n += len(sh.keys)
		sh.mu.Unlock()
	}
	return n
}

// reset forgets every counter. Called when the limiter is switched off.
func (l *keyRateLimiter) reset() {
	for i := range l.shards {
		sh := &l.shards[i]
		sh.mu.Lock()
		sh.keys = nil
		sh.lastSweep = 0
		sh.mu.Unlock()
	}
}

// rateLimitErrorCode is both the error code of the 429 and what request_logs.error
// records for it, which is how the console counts a caller's throttled requests.
const rateLimitErrorCode = "rate_limit_exceeded"

// rateLimitedIdentity reports whether an identity is one API key. Requests without a
// registered key share one synthetic identity, and limiting that would throttle every
// such caller together, which is not what "per key" means. The synthetic identities are
// anonymous (no key needed), passthrough (an unregistered upstream key) and
// admin_chat_test (every administrator's chat test that names no key). An SSO subject
// re-entering through the MCP gateway (sso_…) is one person and is limited like a key.
func rateLimitedIdentity(apiKeyID string) bool {
	switch apiKeyID {
	case "", "anonymous", "passthrough", "admin_chat_test":
		return false
	}
	return true
}

// stepRateLimit enforces the request's effective rate limit: limits.key_rpm and
// limits.key_tpm, or the overrides of its key and user (rate_limit_overrides.go).
//
// It runs right after the quota step, before any step that can answer the request
// itself: agent routes and MCP discovery models run their own loop and return before
// the upstream step, and a limit admitted after them would not apply to them at all.
// For the token estimate it reads the body (every later step reads it anyway); a
// refusal is logged under its key through blockError like the quota's. With both limits
// at 0 (the default) and no override it returns on the first branch: two atomic loads,
// and no lock, map or allocation is involved.
//
// The admitted estimate is corrected with the usage the request reports: by the upstream
// step for a proxied request, and by the agent route and MCP discovery steps with the
// summed usage of their whole loop (all of its model calls together) once it has ended.
// A response served from the cache keeps its estimate.
func (rc *requestPipeline) stepRateLimit() bool {
	lim := rc.s.limitsConf()
	overrides := rc.s.rateOverrides.Load()
	if lim.KeyRPM <= 0 && lim.KeyTPM <= 0 && overrides == nil {
		return true
	}
	userID := ""
	if rc.authCtx != nil && rc.authCtx.APIKeyID == rc.apiKeyID {
		userID = rc.authCtx.UserID
	}
	eff := resolveRateLimit(lim, overrides, rc.apiKeyID, userID)
	if !eff.keyOn() && !eff.userOn() {
		return true
	}
	return rc.enforceKeyRateLimit(eff)
}

// rateHeaderBucket is one bucket's view for the x-ratelimit headers.
type rateHeaderBucket struct {
	limit     int
	remaining int64
	reset     int
}

func (rc *requestPipeline) enforceKeyRateLimit(eff effectiveRateLimit) bool {
	s, r, w := rc.s, rc.r, rc.w
	if r.Method != http.MethodPost || !rateLimitedIdentity(rc.apiKeyID) {
		return true
	}
	// Read the body now rather than leave it to a later step: the estimate needs it,
	// and the log row of a refusal then names the model that was asked for.
	if rc.body == nil {
		body, ok := rc.readRequestBody()
		if !ok {
			return false
		}
		rc.body = body
	}
	var estimate int64
	if eff.KeyTPM > 0 || (eff.userOn() && eff.UserTPM > 0) {
		// The estimate the cost step predicts with, over the same prompts but before
		// redaction (redacting is the expensive half and changes the count only where a
		// secret was masked). The response's real usage replaces it when the request
		// completes (settleRateLimit).
		estimate = requestPromptTokenEstimate(rc.body, r.URL.Path)
	}
	now := time.Now().Unix()

	// The key's bucket first, then the user's: a request refused by its key is not
	// counted against its user, and one refused by its user is taken back from its key.
	d := rateDecision{Allowed: true}
	if eff.keyOn() {
		d = s.keyLimiter.admit(rc.apiKeyID, now, eff.KeyRPM, eff.KeyTPM, estimate)
	}
	var ud rateDecision
	refusedBy := ""
	if !d.Allowed {
		refusedBy = rateSourceKey
	} else if eff.userOn() {
		ud = s.keyLimiter.admit(userRateBucket(eff.UserID), now, eff.UserRPM, eff.UserTPM, estimate)
		if !ud.Allowed {
			refusedBy = rateSourceUser
			if eff.keyOn() {
				s.keyLimiter.revert(rc.apiKeyID, d.Second, estimate)
			}
		}
	}

	// Each dimension reports the bucket closest to refusing: the one with less left.
	userCounted := eff.userOn() && refusedBy != rateSourceKey
	pick := func(keyLimit int, keyRemaining int64, keyReset int, userLimit int, userRemaining int64, userReset int) (rateHeaderBucket, bool) {
		k := rateHeaderBucket{keyLimit, keyRemaining, keyReset}
		u := rateHeaderBucket{userLimit, userRemaining, userReset}
		switch {
		case keyLimit > 0 && userCounted && userLimit > 0:
			if u.remaining < k.remaining {
				return u, true
			}
			return k, true
		case keyLimit > 0:
			return k, true
		case userCounted && userLimit > 0:
			return u, true
		}
		return rateHeaderBucket{}, false
	}
	h := w.Header()
	if b, ok := pick(eff.KeyRPM, d.RequestsRemaining, d.RequestsReset, eff.UserRPM, ud.RequestsRemaining, ud.RequestsReset); ok {
		h.Set("x-ratelimit-limit-requests", strconv.Itoa(b.limit))
		h.Set("x-ratelimit-remaining-requests", strconv.FormatInt(b.remaining, 10))
		h.Set("x-ratelimit-reset-requests", strconv.Itoa(b.reset)+"s")
	}
	if b, ok := pick(eff.KeyTPM, d.TokensRemaining, d.TokensReset, eff.UserTPM, ud.TokensRemaining, ud.TokensReset); ok {
		h.Set("x-ratelimit-limit-tokens", strconv.Itoa(b.limit))
		h.Set("x-ratelimit-remaining-tokens", strconv.FormatInt(b.remaining, 10))
		h.Set("x-ratelimit-reset-tokens", strconv.Itoa(b.reset)+"s")
	}
	if refusedBy == "" {
		second := d.Second
		if !eff.keyOn() {
			second = ud.Second
		}
		rc.rateAdmitted, rc.rateSecond, rc.rateEstimate = true, second, estimate
		rc.rateKeyCounted = eff.keyOn()
		rc.rateUserBucket = ""
		if eff.userOn() {
			rc.rateUserBucket = userRateBucket(eff.UserID)
		}
		return true
	}
	s.metrics.IncRateLimited()
	refusal, rpm, tpm, who := d, eff.KeyRPM, eff.KeyTPM, "this API key"
	if refusedBy == rateSourceUser {
		refusal, rpm, tpm, who = ud, eff.UserRPM, eff.UserTPM, "this user (all of the user's API keys together)"
	}
	h.Set("Retry-After", strconv.Itoa(refusal.RetryAfter))
	// No audit record exists yet; the deferred logger writes the refusal with this
	// error, which is what makes it countable per key afterwards.
	rc.blockError = rateLimitErrorCode
	limit, unit := rpm, "requests"
	if refusal.Reason == "tokens" {
		limit, unit = tpm, "tokens"
	}
	writeOpenAIError(w, http.StatusTooManyRequests,
		"rate limit exceeded for "+who+": "+strconv.Itoa(limit)+" "+unit+" per minute; retry after "+strconv.Itoa(refusal.RetryAfter)+"s",
		"rate_limit_error", rateLimitErrorCode)
	return false
}

// requestPromptTokenEstimate is promptTokenEstimate over the prompts of a request body,
// read without redacting them.
func requestPromptTokenEstimate(body []byte, endpoint string) int64 {
	var root map[string]any
	if len(body) == 0 || json.Unmarshal(body, &root) != nil {
		return 0
	}
	var total int64
	walkRequestPrompts(root, endpoint, func(_ string, content string) {
		total += int64(audit.EstimateTokens(content))
	})
	return total
}

// settleRateLimit corrects the admission estimate with the tokens the request really
// used, once the response (streamed or not) has been read to its end. Without reported
// or estimated usage the admission estimate stands.
func (rc *requestPipeline) settleRateLimit(usage *store.TokenUsage) {
	if !rc.rateAdmitted {
		return
	}
	rc.rateAdmitted = false
	if usage == nil {
		return
	}
	delta := int64(usage.TotalTokens) - rc.rateEstimate
	if rc.rateKeyCounted {
		rc.s.keyLimiter.settle(rc.apiKeyID, rc.rateSecond, delta)
	}
	if rc.rateUserBucket != "" {
		rc.s.keyLimiter.settle(rc.rateUserBucket, rc.rateSecond, delta)
	}
}
