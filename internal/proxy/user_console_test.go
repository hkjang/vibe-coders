package proxy

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"vibe-coders/internal/audit"
	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

// The user console tests run two users against one gateway: alice (two keys, team red)
// and bob (one key, team blue). Traffic is sent through the gateway with their keys and
// answered by a fake upstream whose usage is fixed, so every number an endpoint returns
// can be worked out by hand:
//
//	every successful call: 10 prompt tokens (4 of them cached), 5 completion, 15 total
//	test-model   1 KRW per input token, 0.5 per cached, 2 per output  -> 6 + 2 + 10 = 18 KRW
//	other-model  2 KRW per input token (cached the same), 4 per output -> 12 + 8 + 20 = 40 KRW
//	free-model   no price                                              -> 0 KRW, price null
//	fail-model   the upstream answers 500; no price
const (
	consolePrompt, consoleCached, consoleCompletion = 10, 4, 5
	consoleTotal                                    = consolePrompt + consoleCompletion
	costTestModel, costOtherModel                   = 18.0, 40.0
)

type consoleEnv struct {
	*captureEnv
	alice, bob, admin, reader string // session tokens
	aliceKey1, aliceKey2      string // key secrets
	bobKey                    string
}

const (
	aliceUser, bobUser         = "usr_alice", "usr_bob"
	aliceKeyID1, aliceKeyID2   = "key_alice_one", "key_alice_two"
	bobKeyID                   = "key_bob_one"
	aliceTeam, bobTeam         = "team-red", "team-blue"
	formulaKeyName             = "=SUM(1+1)"
	consoleSessionSecret       = "console-session-fixture"
	consoleUsageJSON           = `"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"prompt_tokens_details":{"cached_tokens":4}}`
	consoleCompletionJSON      = `{"id":"chatcmpl-console","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],` + consoleUsageJSON + `}`
	consoleModelsJSON          = `{"object":"list","data":[{"id":"test-model","object":"model"},{"id":"other-model","object":"model"},{"id":"free-model","object":"model"}]}`
	consoleStreamFirstChunk    = `data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"po"}}]}` + "\n\n"
	consoleStreamSecondChunk   = `data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"ng"},"finish_reason":"stop"}]}` + "\n\n"
	consoleStreamUsageChunk    = `data: {"id":"c1","object":"chat.completion.chunk","choices":[],` + consoleUsageJSON + `}` + "\n\n"
	consoleStreamDone          = "data: [DONE]\n\n"
	consoleChatScope           = "chat:completion"
	consoleDeveloperScopesList = "chat:completion,embeddings:create,models:read"
)

// consoleUpstream is the fake provider: a fixed model list, a fixed completion with
// fixed usage (streamed or not), and a 500 for fail-model.
func consoleUpstream(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSONBody(w, http.StatusOK, consoleModelsJSON)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	_ = json.Unmarshal(raw, &req)
	switch {
	case req.Model == "fail-model":
		writeJSONBody(w, http.StatusInternalServerError, `{"error":{"message":"boom","type":"server_error"}}`)
	case req.Stream:
		writeEvents(w, consoleStreamFirstChunk, consoleStreamSecondChunk, consoleStreamUsageChunk, consoleStreamDone)
	default:
		writeJSONBody(w, http.StatusOK, consoleCompletionJSON)
	}
}

func newConsoleEnv(t *testing.T, mutate func(*config.Config)) *consoleEnv {
	t.Helper()
	env := &consoleEnv{captureEnv: newCaptureEnv(t, consoleUpstream, func(cfg *config.Config) {
		cfg.Auth.Enabled, cfg.Auth.JWTSecret, cfg.Auth.AccessTokenTTL = true, consoleSessionSecret, time.Hour
		cfg.Pricing = map[string]config.ModelPrice{
			"test-model":  {InputKRWPer1M: 1_000_000, OutputKRWPer1M: 2_000_000, CachedInputKRWPer1M: 500_000},
			"other-model": {InputKRWPer1M: 2_000_000, OutputKRWPer1M: 4_000_000},
		}
		// The catalogue seeded into a new database prices unknown models at a fallback
		// model's rate. Naming a fallback that has no price leaves free-model and
		// fail-model unpriced, which is the case the console shows as "price unknown".
		cfg.PricingConf.FallbackModel = "console-no-fallback-price"
		if mutate != nil {
			mutate(cfg)
		}
	})}
	t.Cleanup(func() { audit.SetFallbackPriceModel("") })
	ctx := context.Background()
	for _, u := range []store.AuthUser{
		{ID: aliceUser, Email: "alice@example.test", Name: "Alice", Role: "developer"},
		{ID: bobUser, Email: "bob@example.test", Name: "Bob", Role: "developer"},
		{ID: "usr_admin", Email: "admin@example.test", Name: "Admin", Role: "super_admin"},
	} {
		u.PasswordHash = "not-a-login"
		if err := env.db.CreateAuthUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	// Key secrets are assembled so that no token-shaped literal sits in the source.
	env.aliceKey1, env.aliceKey2, env.bobKey = "pcg"+"_console-alice-one", "pcg"+"_console-alice-two", "pcg"+"_console-bob-one"
	scopes := strings.Split(consoleDeveloperScopesList, ",")
	created := time.Now().UTC().Add(-time.Hour)
	for i, k := range []store.APIKeyRecord{
		{ID: aliceKeyID1, Name: "alice-main", KeyHash: hashProxyKey(env.aliceKey1), UserID: aliceUser, Team: aliceTeam},
		{ID: aliceKeyID2, Name: formulaKeyName, KeyHash: hashProxyKey(env.aliceKey2), UserID: aliceUser, Team: aliceTeam},
		{ID: bobKeyID, Name: "bob-main", KeyHash: hashProxyKey(env.bobKey), UserID: bobUser, Team: bobTeam},
	} {
		k.Status, k.Scopes, k.Role, k.CreatedAt = "active", scopes, "developer", created.Add(time.Duration(i)*time.Minute)
		if err := env.db.UpsertAPIKey(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	env.alice = issueLLMScopedTestToken(t, env.db, env.server, aliceUser, "developer", aliceTeam, scopes, now)
	env.bob = issueLLMScopedTestToken(t, env.db, env.server, bobUser, "developer", bobTeam, scopes, now)
	env.admin = issueLLMScopedTestToken(t, env.db, env.server, "usr_admin", "super_admin", "", []string{"admin:read", "admin:write", consoleChatScope}, now)
	env.reader = issueLLMScopedTestToken(t, env.db, env.server, "usr_reader", "auditor", "", []string{"admin:read"}, now)
	return env
}

// call sends one request to the gateway and returns the response with its body.
func (e *consoleEnv) call(t *testing.T, method, token, path string, body any) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if raw, ok := body.(string); ok {
		reader = strings.NewReader(raw)
	} else if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, e.url+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

// getJSON reads a console endpoint that must answer 200 into out.
func (e *consoleEnv) getJSON(t *testing.T, token, path string, out any) {
	t.Helper()
	resp, body := e.call(t, http.MethodGet, token, path, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status %d: %s", path, resp.StatusCode, body)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("GET %s: Cache-Control = %q", path, resp.Header.Get("Cache-Control"))
	}
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatalf("GET %s: %v: %s", path, err, body)
	}
}

// wantError asserts an OpenAI-style error with that status and code.
func wantConsoleError(t *testing.T, resp *http.Response, body []byte, status int, code string) {
	t.Helper()
	var parsed struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)
	if resp.StatusCode != status || parsed.Error.Code != code {
		t.Fatalf("%s %s: status %d code %q, want %d %q: %s", resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, parsed.Error.Code, status, code, body)
	}
}

// chat sends one chat completion through the gateway with a key secret.
func (e *consoleEnv) chat(t *testing.T, secret, model string, stream bool) (*http.Response, []byte) {
	t.Helper()
	return e.post(t, "/v1/chat/completions", chatBody(model, stream), "Authorization", "Bearer "+secret)
}

// waitLogged blocks until the user's keys have that many logged requests.
func (e *consoleEnv) waitLogged(t *testing.T, userID string, requests int64) {
	t.Helper()
	from, to := time.Now().Add(-100*24*time.Hour), time.Now().Add(time.Hour)
	waitFor(t, 5*time.Second, func() bool {
		total, err := e.db.ConsoleUsageTotals(context.Background(), store.ConsoleScope{UserID: userID}, from, to, "")
		return err == nil && total.Requests >= requests
	})
}

// seedPast inserts one finished request with a chosen time, for what cannot be sent
// through the gateway: yesterday, and the period before.
func (e *consoleEnv) seedPast(t *testing.T, id, keyID, model string, at time.Time, prompt, completion int, cost float64) {
	t.Helper()
	if err := e.db.InsertLogRecord(context.Background(), store.LogRecord{
		Request: store.RequestLog{ID: id, TraceID: "trace-" + id, APIKeyID: keyID, Model: model, Provider: "test", Endpoint: "/v1/chat/completions",
			StatusCode: 200, LatencyMS: 400, CreatedAt: at.UTC()},
		Usage: &store.TokenUsage{ID: "usage-" + id, RequestID: id, PromptTokens: prompt, CompletionTokens: completion, TotalTokens: prompt + completion,
			EstimatedCost: cost, Currency: "KRW", Source: "provider", CreatedAt: at.UTC()},
	}); err != nil {
		t.Fatal(err)
	}
}

type consoleTotalsJSON struct {
	Requests        int64    `json:"requests"`
	Errors          int64    `json:"errors"`
	InputTokens     int64    `json:"input_tokens"`
	OutputTokens    int64    `json:"output_tokens"`
	CachedTokens    int64    `json:"cached_tokens"`
	ReasoningTokens int64    `json:"reasoning_tokens"`
	TotalTokens     int64    `json:"total_tokens"`
	CostKRW         float64  `json:"cost_krw"`
	CacheHitRate    *float64 `json:"cache_hit_rate"`
	AvgLatencyMS    int64    `json:"avg_latency_ms"`
}

type consoleUsageJSONBody struct {
	Period struct {
		From, To, Timezone string
		Days               int
		PrevFrom           string `json:"prev_from"`
		PrevTo             string `json:"prev_to"`
	} `json:"period"`
	HasKeys  bool              `json:"has_keys"`
	Totals   consoleTotalsJSON `json:"totals"`
	Previous consoleTotalsJSON `json:"previous"`
	ByDay    []struct {
		Day          string  `json:"day"`
		Requests     int64   `json:"requests"`
		Errors       int64   `json:"errors"`
		InputTokens  int64   `json:"input_tokens"`
		OutputTokens int64   `json:"output_tokens"`
		CachedTokens int64   `json:"cached_tokens"`
		CostKRW      float64 `json:"cost_krw"`
	} `json:"by_day"`
	ByModel []struct {
		Model        string  `json:"model"`
		Provider     string  `json:"provider"`
		Requests     int64   `json:"requests"`
		Errors       int64   `json:"errors"`
		InputTokens  int64   `json:"input_tokens"`
		OutputTokens int64   `json:"output_tokens"`
		CachedTokens int64   `json:"cached_tokens"`
		TotalTokens  int64   `json:"total_tokens"`
		CostKRW      float64 `json:"cost_krw"`
		FirstUsedAt  string  `json:"first_used_at"`
		LastUsedAt   string  `json:"last_used_at"`
		Price        *struct {
			Input  float64 `json:"input_krw_per_1m"`
			Output float64 `json:"output_krw_per_1m"`
			Cached float64 `json:"cached_input_krw_per_1m"`
		} `json:"price"`
	} `json:"by_model"`
	ByKey []struct {
		KeyID       string  `json:"key_id"`
		Name        string  `json:"name"`
		Prefix      string  `json:"prefix"`
		Requests    int64   `json:"requests"`
		TotalTokens int64   `json:"total_tokens"`
		CostKRW     float64 `json:"cost_krw"`
		LastUsedAt  string  `json:"last_used_at"`
	} `json:"by_key"`
	ByDayModel []struct {
		Day         string  `json:"day"`
		Model       string  `json:"model"`
		Requests    int64   `json:"requests"`
		TotalTokens int64   `json:"total_tokens"`
		CostKRW     float64 `json:"cost_krw"`
	} `json:"by_day_model"`
}

type consoleLogsJSONBody struct {
	Rows []struct {
		ID           string  `json:"id"`
		CreatedAt    string  `json:"created_at"`
		Model        string  `json:"model"`
		Provider     string  `json:"provider"`
		Endpoint     string  `json:"endpoint"`
		StatusCode   int     `json:"status_code"`
		Stream       bool    `json:"stream"`
		InputTokens  int64   `json:"input_tokens"`
		OutputTokens int64   `json:"output_tokens"`
		CachedTokens int64   `json:"cached_tokens"`
		CostKRW      float64 `json:"cost_krw"`
		KeyID        string  `json:"key_id"`
		KeyName      string  `json:"key_name"`
		ErrorCode    string  `json:"error_code"`
	} `json:"rows"`
	Limit      int    `json:"limit"`
	NextCursor string `json:"next_cursor"`
	Period     struct{ From, To, Timezone string }
}

// consoleTraffic sends the traffic the usage tests assert on and seeds the two past
// requests. Alice: three test-model and one other-model call with her first key, one
// free-model call and one failing call with her second. Bob: two test-model calls.
func consoleTraffic(t *testing.T, env *consoleEnv) (today time.Time) {
	t.Helper()
	for _, c := range []struct {
		secret, model string
		status        int
	}{
		{env.aliceKey1, "test-model", 200}, {env.aliceKey1, "test-model", 200}, {env.aliceKey1, "test-model", 200},
		{env.aliceKey1, "other-model", 200}, {env.aliceKey2, "free-model", 200}, {env.aliceKey2, "fail-model", 500},
		{env.bobKey, "test-model", 200}, {env.bobKey, "test-model", 200},
	} {
		if resp, body := env.chat(t, c.secret, c.model, false); resp.StatusCode != c.status {
			t.Fatalf("chat %s: status %d, want %d: %s", c.model, resp.StatusCode, c.status, body)
		}
	}
	today = seoulMidnight(time.Now())
	// 23:30 UTC two days ago is 08:30 in Seoul yesterday: it must count for yesterday.
	yesterdayMorning := today.Add(-24*time.Hour + 8*time.Hour + 30*time.Minute)
	if yesterdayMorning.UTC().Format("15:04") != "23:30" {
		t.Fatalf("fixture time is %s UTC", yesterdayMorning.UTC().Format(time.RFC3339))
	}
	env.seedPast(t, "req_past_yesterday", aliceKeyID1, "test-model", yesterdayMorning, 100, 50, 7)
	// Noon in Seoul three days ago: outside a two-day period, inside the one before it.
	env.seedPast(t, "req_past_previous", aliceKeyID1, "test-model", today.Add(-3*24*time.Hour+12*time.Hour), 1000, 500, 70)
	env.seedPast(t, "req_past_bob", bobKeyID, "test-model", yesterdayMorning, 9000, 9000, 900)
	env.waitLogged(t, aliceUser, 8)
	env.waitLogged(t, bobUser, 3)
	return today
}

func TestUserConsoleUsageMatchesHandComputedNumbers(t *testing.T) {
	env := newConsoleEnv(t, nil)
	today := consoleTraffic(t, env)
	day := func(offset int) string { return today.AddDate(0, 0, offset).Format("2006-01-02") }
	// The failing call has no reported usage; the gateway records its prompt estimate.
	failed := int64(promptTokenEstimate([]store.PromptLog{{RedactedText: "hello from main.go"}}))

	var usage consoleUsageJSONBody
	env.getJSON(t, env.alice, "/me/usage?days=2", &usage)
	if p := usage.Period; p.From != day(-1) || p.To != day(0) || p.Days != 2 || p.Timezone != "Asia/Seoul" || p.PrevFrom != day(-3) || p.PrevTo != day(-2) {
		t.Fatalf("period = %+v", p)
	}
	if !usage.HasKeys {
		t.Fatal("has_keys is false for a user with keys")
	}
	// Today: 5 successful calls and 1 failed. Yesterday: the seeded 100 + 50 tokens for 7 KRW.
	wantTotals := consoleTotalsJSON{
		Requests: 7, Errors: 1,
		InputTokens:  5*consolePrompt + failed + 100,
		OutputTokens: 5*consoleCompletion + 50,
		CachedTokens: 5 * consoleCached,
		TotalTokens:  5*consoleTotal + failed + 150,
		CostKRW:      3*costTestModel + costOtherModel + 7,
	}
	got := usage.Totals
	if got.CacheHitRate == nil {
		t.Fatal("cache_hit_rate is null with input tokens")
	}
	wantRate := float64(wantTotals.CachedTokens) / float64(wantTotals.InputTokens)
	if diff := *got.CacheHitRate - wantRate; diff > 0.0001 || diff < -0.0001 {
		t.Fatalf("cache_hit_rate = %v, want %v", *got.CacheHitRate, wantRate)
	}
	got.CacheHitRate, got.AvgLatencyMS = nil, 0
	if got != wantTotals {
		t.Fatalf("totals\n got %+v\nwant %+v", got, wantTotals)
	}
	// The previous period is the two days before it, which holds the request seeded
	// three days ago: 1000 + 500 tokens for 70 KRW, nothing cached.
	previous := usage.Previous
	if previous.CacheHitRate == nil || *previous.CacheHitRate != 0 {
		t.Fatalf("previous cache_hit_rate = %v", previous.CacheHitRate)
	}
	previous.CacheHitRate = nil
	if previous != (consoleTotalsJSON{Requests: 1, InputTokens: 1000, OutputTokens: 500, TotalTokens: 1500, CostKRW: 70, AvgLatencyMS: 400}) {
		t.Fatalf("previous = %+v", previous)
	}

	// by_day: yesterday (the 23:30 UTC request) and today.
	if len(usage.ByDay) != 2 || usage.ByDay[0].Day != day(-1) || usage.ByDay[1].Day != day(0) {
		t.Fatalf("by_day = %+v", usage.ByDay)
	}
	if y := usage.ByDay[0]; y.Requests != 1 || y.InputTokens != 100 || y.OutputTokens != 50 || y.CostKRW != 7 || y.Errors != 0 {
		t.Fatalf("yesterday = %+v", y)
	}
	if d := usage.ByDay[1]; d.Requests != 6 || d.Errors != 1 || d.InputTokens != 5*consolePrompt+failed || d.OutputTokens != 25 || d.CachedTokens != 20 || d.CostKRW != 94 {
		t.Fatalf("today = %+v", d)
	}

	// by_model, most expensive first.
	models := map[string]int{}
	for i, m := range usage.ByModel {
		models[m.Model] = i
	}
	if len(usage.ByModel) != 4 || usage.ByModel[0].Model != "test-model" || usage.ByModel[1].Model != "other-model" {
		t.Fatalf("by_model order = %+v", usage.ByModel)
	}
	if m := usage.ByModel[0]; m.Requests != 4 || m.InputTokens != 130 || m.OutputTokens != 65 || m.CachedTokens != 12 || m.TotalTokens != 195 ||
		m.CostKRW != 61 || m.Provider != "test" || m.Price == nil || m.Price.Input != 1_000_000 || m.Price.Output != 2_000_000 || m.Price.Cached != 500_000 ||
		m.FirstUsedAt == "" || m.LastUsedAt < m.FirstUsedAt {
		t.Fatalf("test-model = %+v price=%+v", m, m.Price)
	}
	// A model without a cached-input price is charged, and shown, at its input price.
	if m := usage.ByModel[1]; m.Requests != 1 || m.CostKRW != 40 || m.Price == nil || m.Price.Cached != 2_000_000 {
		t.Fatalf("other-model = %+v price=%+v", m, m.Price)
	}
	if m := usage.ByModel[models["free-model"]]; m.Requests != 1 || m.CostKRW != 0 || m.Price != nil || m.TotalTokens != 15 {
		t.Fatalf("free-model = %+v", m)
	}
	if m := usage.ByModel[models["fail-model"]]; m.Requests != 1 || m.Errors != 1 || m.InputTokens != failed {
		t.Fatalf("fail-model = %+v", m)
	}

	// by_key: her two keys and nobody else's.
	if len(usage.ByKey) != 2 || usage.ByKey[0].KeyID != aliceKeyID1 || usage.ByKey[1].KeyID != aliceKeyID2 {
		t.Fatalf("by_key = %+v", usage.ByKey)
	}
	if k := usage.ByKey[0]; k.Requests != 5 || k.CostKRW != 101 || k.TotalTokens != 4*consoleTotal+150 || k.Name != "alice-main" || k.Prefix != "key_alice_on" || k.LastUsedAt == "" {
		t.Fatalf("first key = %+v", k)
	}
	if k := usage.ByKey[1]; k.Requests != 2 || k.CostKRW != 0 || k.Name != formulaKeyName {
		t.Fatalf("second key = %+v", k)
	}

	// by_day_model: one row per day and model.
	dayModels := map[string]float64{}
	for _, r := range usage.ByDayModel {
		dayModels[r.Day+" "+r.Model] = r.CostKRW
	}
	if len(usage.ByDayModel) != 5 || dayModels[day(-1)+" test-model"] != 7 || dayModels[day(0)+" test-model"] != 54 || dayModels[day(0)+" other-model"] != 40 {
		t.Fatalf("by_day_model = %+v", usage.ByDayModel)
	}

	// Five days: the two empty days are present as zeroes, and the previous-period
	// request is now inside the period.
	var five consoleUsageJSONBody
	env.getJSON(t, env.alice, "/me/usage?days=5", &five)
	if len(five.ByDay) != 5 || five.Totals.Requests != 8 || five.Totals.CostKRW != 171 {
		t.Fatalf("five days: %d rows, totals %+v", len(five.ByDay), five.Totals)
	}
	for i, wantRequests := range []int64{0, 1, 0, 1, 6} {
		if d := five.ByDay[i]; d.Day != day(i-4) || d.Requests != wantRequests {
			t.Fatalf("five days, row %d = %+v, want %s with %d requests", i, d, day(i-4), wantRequests)
		}
	}
	if zero := five.ByDay[0]; zero.CostKRW != 0 || zero.InputTokens != 0 || zero.Errors != 0 {
		t.Fatalf("empty day is not zero: %+v", zero)
	}

	// One day: yesterday's request moves to the previous period.
	var one consoleUsageJSONBody
	env.getJSON(t, env.alice, "/me/usage?days=1", &one)
	if one.Totals.Requests != 6 || one.Previous.Requests != 1 || one.Previous.CostKRW != 7 || one.Previous.InputTokens != 100 ||
		one.Previous.CacheHitRate == nil || *one.Previous.CacheHitRate != 0 {
		t.Fatalf("one day: totals %+v previous %+v", one.Totals, one.Previous)
	}

	// Filters.
	var byModel, byKey consoleUsageJSONBody
	env.getJSON(t, env.alice, "/me/usage?days=2&model=other-model", &byModel)
	env.getJSON(t, env.alice, "/me/usage?days=2&key_id="+aliceKeyID2, &byKey)
	if byModel.Totals.Requests != 1 || byModel.Totals.CostKRW != 40 || len(byModel.ByModel) != 1 {
		t.Fatalf("model filter = %+v", byModel.Totals)
	}
	if byKey.Totals.Requests != 2 || len(byKey.ByKey) != 1 || byKey.ByKey[0].KeyID != aliceKeyID2 {
		t.Fatalf("key filter = %+v", byKey.Totals)
	}

	// Bob sees his own numbers and none of alice's.
	var bob consoleUsageJSONBody
	env.getJSON(t, env.bob, "/me/usage?days=2", &bob)
	if bob.Totals.Requests != 3 || bob.Totals.CostKRW != 2*costTestModel+900 || len(bob.ByKey) != 1 || bob.ByKey[0].KeyID != bobKeyID || len(bob.ByModel) != 1 {
		t.Fatalf("bob = %+v keys=%+v", bob.Totals, bob.ByKey)
	}

	// A key that is not the caller's is not found, whether it exists or not; nothing
	// about it is read.
	for _, path := range []string{"/me/usage?key_id=" + bobKeyID, "/me/usage?key_id=key_nobody", "/me/logs?key_id=" + bobKeyID, "/me/logs.csv?key_id=" + bobKeyID} {
		resp, body := env.call(t, http.MethodGet, env.alice, path, nil)
		wantConsoleError(t, resp, body, http.StatusNotFound, "key_not_found")
	}
	for path, code := range map[string]string{
		"/me/usage?days=0": "invalid_days", "/me/usage?days=91": "invalid_days", "/me/usage?days=abc": "invalid_days",
		"/me/logs?limit=201": "invalid_limit", "/me/logs?status=weird": "invalid_status", "/me/logs?from=2026-13-01": "invalid_from",
		"/me/logs?cursor=!!": "invalid_cursor", "/me/logs?from=2026-01-02&to=2026-01-01": "invalid_range", "/me/capacity?hours=169": "invalid_hours",
	} {
		resp, body := env.call(t, http.MethodGet, env.alice, path, nil)
		wantConsoleError(t, resp, body, http.StatusBadRequest, code)
	}
	// No session and no key: nobody to scope to.
	for _, path := range []string{"/me/usage", "/me/logs", "/me/logs.csv", "/me/limits", "/me/rate-limits", "/me/capacity", "/me/playground/models", "/me/notices", "/me/feedback"} {
		resp, body := env.call(t, http.MethodGet, "", path, nil)
		wantConsoleError(t, resp, body, http.StatusUnauthorized, "invalid_api_key")
		resp, body = env.call(t, http.MethodDelete, env.alice, path, nil)
		wantConsoleError(t, resp, body, http.StatusMethodNotAllowed, "method_not_allowed")
	}
	// An owned proxy key identifies its owner too, and scopes to the same rows.
	var viaKey consoleUsageJSONBody
	env.getJSON(t, env.aliceKey2, "/me/usage?days=2", &viaKey)
	if viaKey.Totals.Requests != 7 {
		t.Fatalf("via key: %+v", viaKey.Totals)
	}
}

func TestUserConsoleLogsFiltersCursorAndCSV(t *testing.T) {
	env := newConsoleEnv(t, nil)
	today := consoleTraffic(t, env)
	day := func(offset int) string { return today.AddDate(0, 0, offset).Format("2006-01-02") }

	var all consoleLogsJSONBody
	env.getJSON(t, env.alice, "/me/logs", &all)
	if len(all.Rows) != 8 || all.Limit != 50 || all.NextCursor != "" || all.Period.From != day(-6) || all.Period.To != day(0) || all.Period.Timezone != "Asia/Seoul" {
		t.Fatalf("default list: %d rows limit=%d next=%q period=%+v", len(all.Rows), all.Limit, all.NextCursor, all.Period)
	}
	for i, row := range all.Rows {
		if row.KeyID != aliceKeyID1 && row.KeyID != aliceKeyID2 {
			t.Fatalf("row %d belongs to %s", i, row.KeyID)
		}
		if i > 0 && row.CreatedAt > all.Rows[i-1].CreatedAt {
			t.Fatalf("rows are not newest first at %d", i)
		}
	}
	// The two oldest rows are the seeded ones.
	if all.Rows[7].ID != "req_past_previous" || all.Rows[6].ID != "req_past_yesterday" || all.Rows[6].InputTokens != 100 || all.Rows[6].CostKRW != 7 || all.Rows[6].KeyName != "alice-main" {
		t.Fatalf("oldest rows = %+v", all.Rows[6:])
	}

	count := func(query string) (n int, rows consoleLogsJSONBody) {
		t.Helper()
		env.getJSON(t, env.alice, "/me/logs?"+query, &rows)
		return len(rows.Rows), rows
	}
	if n, rows := count("status=ok"); n != 7 {
		t.Fatalf("ok = %d", n)
	} else {
		for _, r := range rows.Rows {
			if r.StatusCode != 200 || r.ErrorCode != "" {
				t.Fatalf("ok row = %+v", r)
			}
		}
	}
	// The failed call: the upstream's 500, relayed, with the code and not its message.
	if n, rows := count("status=error"); n != 1 || rows.Rows[0].Model != "fail-model" || rows.Rows[0].StatusCode != 500 || rows.Rows[0].ErrorCode != "upstream_500" || rows.Rows[0].KeyName != formulaKeyName {
		t.Fatalf("error rows = %+v", rows.Rows)
	}
	if n, _ := count("status=blocked"); n != 0 {
		t.Fatalf("blocked = %d", n)
	}
	if n, _ := count("model=test-model"); n != 5 {
		t.Fatalf("test-model = %d", n)
	}
	if n, rows := count("key_id=" + aliceKeyID2); n != 2 || rows.Rows[0].KeyID != aliceKeyID2 {
		t.Fatalf("second key = %d", n)
	}
	if n, rows := count("q=req_past_y"); n != 1 || rows.Rows[0].ID != "req_past_yesterday" {
		t.Fatalf("id prefix = %+v", rows.Rows)
	}
	if n, _ := count("q=" + url.QueryEscape("%")); n != 0 {
		t.Fatalf("a percent sign matched %d rows", n)
	}
	if n, rows := count("from=" + day(-1) + "&to=" + day(-1)); n != 1 || rows.Rows[0].ID != "req_past_yesterday" || rows.Period.From != day(-1) {
		t.Fatalf("yesterday only = %+v", rows.Rows)
	}
	// A period longer than 90 days is cut at its start, and the response says so.
	if _, rows := count("from=2020-01-01"); rows.Period.From != day(-89) {
		t.Fatalf("long period starts %s, want %s", rows.Period.From, day(-89))
	}

	// Walk the list three rows at a time: every row once, in the order of the full list.
	var walked []string
	cursor := ""
	for page := 0; ; page++ {
		var rows consoleLogsJSONBody
		env.getJSON(t, env.alice, "/me/logs?limit=3&cursor="+url.QueryEscape(cursor), &rows)
		for _, r := range rows.Rows {
			walked = append(walked, r.ID)
		}
		if rows.NextCursor == "" {
			if page != 2 || len(rows.Rows) != 2 {
				t.Fatalf("last page is page %d with %d rows", page, len(rows.Rows))
			}
			break
		}
		if len(rows.Rows) != 3 || page > 5 {
			t.Fatalf("page %d has %d rows", page, len(rows.Rows))
		}
		cursor = rows.NextCursor
	}
	for i, row := range all.Rows {
		if i >= len(walked) || walked[i] != row.ID {
			t.Fatalf("cursor walk %v differs from the list at %d", walked, i)
		}
	}
	if len(walked) != 8 {
		t.Fatalf("cursor walk served %d rows", len(walked))
	}
	// A cursor taken from alice's list gives bob nothing of hers.
	var bobPage consoleLogsJSONBody
	env.getJSON(t, env.bob, "/me/logs?cursor="+url.QueryEscape(cursor), &bobPage)
	for _, r := range bobPage.Rows {
		if r.KeyID != bobKeyID {
			t.Fatalf("bob read %+v through alice's cursor", r)
		}
	}
	var bobAll consoleLogsJSONBody
	env.getJSON(t, env.bob, "/me/logs", &bobAll)
	if len(bobAll.Rows) != 3 {
		t.Fatalf("bob lists %d rows", len(bobAll.Rows))
	}

	// CSV: the same rows, with a byte order mark, as an attachment, never cached.
	resp, body := env.call(t, http.MethodGet, env.alice, "/me/logs.csv", nil)
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Content-Type") != "text/csv; charset=utf-8" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment; filename=my-requests-") || !strings.HasSuffix(resp.Header.Get("Content-Disposition"), ".csv") {
		t.Fatalf("csv headers: %d %v", resp.StatusCode, resp.Header)
	}
	if !bytes.HasPrefix(body, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("csv has no byte order mark")
	}
	records, err := csv.NewReader(bytes.NewReader(body[3:])).ReadAll()
	if err != nil || len(records) != 9 {
		t.Fatalf("csv: %d records (err %v)", len(records), err)
	}
	header := strings.Join(records[0], ",")
	if header != "created_at,request_id,model,provider,endpoint,status_code,stream,latency_ms,first_chunk_ms,input_tokens,output_tokens,cached_tokens,cost_krw,key_id,key_name,error_code,route_reason" {
		t.Fatalf("csv header = %s", header)
	}
	formulaCells := 0
	for i, record := range records[1:] {
		if record[1] != all.Rows[i].ID || record[13] != all.Rows[i].KeyID {
			t.Fatalf("csv row %d = %v, list row = %+v", i, record, all.Rows[i])
		}
		// A key named like a formula is text in the file, not a formula.
		if record[13] == aliceKeyID2 {
			if record[14] != "'"+formulaKeyName {
				t.Fatalf("formula key name was exported as %q", record[14])
			}
			formulaCells++
		}
	}
	if formulaCells != 2 || records[8][12] != "70.0000" || records[8][9] != "1000" {
		t.Fatalf("csv cells: %d guarded, oldest row %v", formulaCells, records[8])
	}
	if strings.Contains(string(body), bobKeyID) || strings.Contains(string(body), "req_past_bob") {
		t.Fatal("alice's export contains bob's requests")
	}
	if resp, body := env.call(t, http.MethodGet, env.bob, "/me/logs.csv?status=ok", nil); resp.StatusCode != 200 || strings.Count(string(body), "\n") != 4 || strings.Contains(string(body), "alice") {
		t.Fatalf("bob's export: %d\n%s", resp.StatusCode, body)
	}
}

// consoleSeedMany inserts n finished requests for one key, one per second going back
// from `newest`, so a test can ask for more rows than a page or an export holds.
func consoleSeedMany(t *testing.T, db *store.SQLStore, keyID string, newest time.Time, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("req_bulk_%s_%05d", keyID, i)
		at := newest.Add(-time.Duration(i) * time.Second).UTC()
		if err := db.InsertLogRecord(context.Background(), store.LogRecord{
			Request: store.RequestLog{ID: id, TraceID: id, APIKeyID: keyID, Model: "test-model", Provider: "test", Endpoint: "/v1/chat/completions", StatusCode: 200, LatencyMS: int64(100 + i%400), CreatedAt: at},
			Usage:   &store.TokenUsage{ID: "u_" + id, RequestID: id, PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, EstimatedCost: 18, Currency: "KRW", Source: "provider", CreatedAt: at},
		}); err != nil {
			t.Fatal(err)
		}
	}
}
