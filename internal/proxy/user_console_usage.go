package proxy

import (
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"vibe-coders/internal/store"
)

// consoleTotals accumulates usage rows into the totals object of /me/usage.
type consoleTotals struct {
	requests, errors                                 int64
	input, output, cached, reasoning, total, latency int64
	cost                                             float64
	first, last                                      string
}

func (t *consoleTotals) add(u store.ConsoleUsageRow) {
	t.requests += u.Requests
	t.errors += u.Errors
	t.input += u.InputTokens
	t.output += u.OutputTokens
	t.cached += u.CachedTokens
	t.reasoning += u.ReasoningTokens
	t.total += u.TotalTokens
	t.latency += u.LatencyMS
	t.cost += u.CostKRW
	if u.FirstAt != "" && (t.first == "" || u.FirstAt < t.first) {
		t.first = u.FirstAt
	}
	if u.LastAt > t.last {
		t.last = u.LastAt
	}
}

func (t consoleTotals) avgLatency() int64 {
	if t.requests == 0 {
		return 0
	}
	return int64(math.Round(float64(t.latency) / float64(t.requests)))
}

func (t consoleTotals) json() map[string]any {
	var cacheHitRate any
	if t.input > 0 {
		cacheHitRate = consoleRatio(float64(t.cached) / float64(t.input))
	}
	return map[string]any{
		"requests": t.requests, "errors": t.errors,
		"input_tokens": t.input, "output_tokens": t.output, "cached_tokens": t.cached,
		"reasoning_tokens": t.reasoning, "total_tokens": t.total,
		"cost_krw": consoleKRW(t.cost), "cache_hit_rate": cacheHitRate, "avg_latency_ms": t.avgLatency(),
	}
}

// GET /me/usage?days=&model=&key_id=
func (s *Server) handleMeConsoleUsage(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.consoleHeavyCaller(w, r)
	if !ok {
		return
	}
	defer s.releaseHeavy(caller)
	days, ok := consoleIntParam(w, r, "days", consoleDefaultDays, 1, consoleMaxDays)
	if !ok {
		return
	}
	scope, ok := caller.scopeFromQuery(w, r)
	if !ok {
		return
	}
	model := strings.TrimSpace(r.URL.Query().Get("model"))
	if len(model) > 160 {
		writeOpenAIError(w, http.StatusBadRequest, "model is too long", "invalid_request_error", "invalid_model")
		return
	}

	// The period is whole Seoul days ending today, and the previous period is the same
	// number of days right before it.
	today := seoulMidnight(time.Now())
	from := today.AddDate(0, 0, -(days - 1))
	end := today.AddDate(0, 0, 1)
	prevFrom := from.AddDate(0, 0, -days)

	ctx := r.Context()
	groups, err := s.db.ConsoleUsageGroups(ctx, scope, from, end, model)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "usage_failed")
		return
	}
	previous, err := s.db.ConsoleUsageTotals(ctx, scope, prevFrom, from, model)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "usage_failed")
		return
	}

	type modelAgg struct {
		consoleTotals
		providers map[string]int64
	}
	var totals consoleTotals
	byDay := map[string]*consoleTotals{}
	byModel := map[string]*modelAgg{}
	byKey := map[string]*consoleTotals{}
	byDayModel := map[[2]string]*consoleTotals{}
	for _, g := range groups {
		totals.add(g)
		if byDay[g.Day] == nil {
			byDay[g.Day] = &consoleTotals{}
		}
		byDay[g.Day].add(g)
		m := byModel[g.Model]
		if m == nil {
			m = &modelAgg{providers: map[string]int64{}}
			byModel[g.Model] = m
		}
		m.add(g)
		m.providers[g.Provider] += g.Requests
		if byKey[g.KeyID] == nil {
			byKey[g.KeyID] = &consoleTotals{}
		}
		byKey[g.KeyID].add(g)
		dm := [2]string{g.Day, g.Model}
		if byDayModel[dm] == nil {
			byDayModel[dm] = &consoleTotals{}
		}
		byDayModel[dm].add(g)
	}

	// by_day: every day of the period, with zeroes where nothing was sent.
	dayRows := make([]map[string]any, 0, days)
	for d := from; d.Before(end); d = d.AddDate(0, 0, 1) {
		day := d.Format(consoleDayLayout)
		t := byDay[day]
		if t == nil {
			t = &consoleTotals{}
		}
		dayRows = append(dayRows, map[string]any{
			"day": day, "requests": t.requests, "errors": t.errors,
			"input_tokens": t.input, "output_tokens": t.output, "cached_tokens": t.cached, "cost_krw": consoleKRW(t.cost),
		})
	}

	// by_model: most expensive first; the provider shown is the one that served most.
	modelNames := make([]string, 0, len(byModel))
	for name := range byModel {
		modelNames = append(modelNames, name)
	}
	sort.Slice(modelNames, func(i, j int) bool {
		a, b := byModel[modelNames[i]], byModel[modelNames[j]]
		if a.cost != b.cost {
			return a.cost > b.cost
		}
		if a.total != b.total {
			return a.total > b.total
		}
		if a.requests != b.requests {
			return a.requests > b.requests
		}
		return modelNames[i] < modelNames[j]
	})
	prices := s.pricingMap(ctx)
	modelRows := make([]map[string]any, 0, len(modelNames))
	shown := map[string]string{}
	for _, name := range modelNames {
		m := byModel[name]
		provider, most := "", int64(-1)
		for p, n := range m.providers {
			if n > most || (n == most && p < provider) {
				provider, most = p, n
			}
		}
		shown[name] = s.consoleModelText(name, provider)
		modelRows = append(modelRows, map[string]any{
			"model": shown[name], "provider": s.consoleProviderLabel(provider),
			"requests": m.requests, "errors": m.errors,
			"input_tokens": m.input, "output_tokens": m.output, "cached_tokens": m.cached, "total_tokens": m.total,
			"cost_krw": consoleKRW(m.cost), "avg_latency_ms": m.avgLatency(),
			"first_used_at": m.first, "last_used_at": m.last,
			"price": consolePrice(name, prices),
		})
	}

	// by_key: the keys that sent something in the period.
	keyRows := make([]map[string]any, 0, len(byKey))
	keyIDs := make([]string, 0, len(byKey))
	for id := range byKey {
		keyIDs = append(keyIDs, id)
	}
	sort.Slice(keyIDs, func(i, j int) bool {
		a, b := byKey[keyIDs[i]], byKey[keyIDs[j]]
		if a.cost != b.cost {
			return a.cost > b.cost
		}
		if a.requests != b.requests {
			return a.requests > b.requests
		}
		return keyIDs[i] < keyIDs[j]
	})
	for _, id := range keyIDs {
		t := byKey[id]
		key, _ := caller.key(id)
		keyRows = append(keyRows, map[string]any{
			"key_id": id, "name": key.Name, "prefix": consoleKeyPrefix(id),
			"requests": t.requests, "total_tokens": t.total, "cost_krw": consoleKRW(t.cost), "last_used_at": t.last,
		})
	}

	// by_day_model: the eight most expensive models by day, everything else as one row.
	top := map[string]bool{}
	for i, name := range modelNames {
		if i < consoleTopDayModels {
			top[name] = true
		}
	}
	folded := map[[2]string]*consoleTotals{}
	for dm, t := range byDayModel {
		label := consoleOtherModels
		if top[dm[1]] {
			label = shown[dm[1]]
		}
		key := [2]string{dm[0], label}
		if folded[key] == nil {
			folded[key] = &consoleTotals{}
		}
		f := folded[key]
		f.requests += t.requests
		f.total += t.total
		f.cost += t.cost
	}
	dayModelKeys := make([][2]string, 0, len(folded))
	for k := range folded {
		dayModelKeys = append(dayModelKeys, k)
	}
	sort.Slice(dayModelKeys, func(i, j int) bool {
		a, b := dayModelKeys[i], dayModelKeys[j]
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		// The catch-all row closes each day.
		if (a[1] == consoleOtherModels) != (b[1] == consoleOtherModels) {
			return b[1] == consoleOtherModels
		}
		return a[1] < b[1]
	})
	dayModelRows := make([]map[string]any, 0, len(dayModelKeys))
	for _, k := range dayModelKeys {
		t := folded[k]
		dayModelRows = append(dayModelRows, map[string]any{
			"day": k[0], "model": k[1], "requests": t.requests, "total_tokens": t.total, "cost_krw": consoleKRW(t.cost),
		})
	}

	var prev consoleTotals
	prev.add(previous)
	writeJSON(w, http.StatusOK, map[string]any{
		"period": map[string]any{
			"from": from.Format(consoleDayLayout), "to": today.Format(consoleDayLayout), "days": days, "timezone": consoleTimezone,
			"prev_from": prevFrom.Format(consoleDayLayout), "prev_to": from.AddDate(0, 0, -1).Format(consoleDayLayout),
		},
		"has_keys":     len(caller.keys) > 0,
		"totals":       totals.json(),
		"previous":     prev.json(),
		"by_day":       dayRows,
		"by_model":     modelRows,
		"by_key":       keyRows,
		"by_day_model": dayModelRows,
	})
}

// consoleLogQuery is the validated filter of /me/logs and /me/logs.csv.
type consoleLogQuery struct {
	filter   store.ConsoleLogFilter
	from, to time.Time // first and last Seoul day of the period
}

// parseConsoleLogQuery validates the filters the list and the export share. It writes
// the error response itself.
func (s *Server) parseConsoleLogQuery(w http.ResponseWriter, r *http.Request, caller consoleCaller) (consoleLogQuery, bool) {
	q := r.URL.Query()
	bad := func(message, code string) (consoleLogQuery, bool) {
		writeOpenAIError(w, http.StatusBadRequest, message, "invalid_request_error", code)
		return consoleLogQuery{}, false
	}
	scope, ok := caller.scopeFromQuery(w, r)
	if !ok {
		return consoleLogQuery{}, false
	}
	today := seoulMidnight(time.Now())
	parseDay := func(name string) (time.Time, bool, bool) {
		raw := strings.TrimSpace(q.Get(name))
		if raw == "" {
			return time.Time{}, false, true
		}
		day, err := time.ParseInLocation(consoleDayLayout, raw, seoulZone)
		return day, true, err == nil
	}
	to, hasTo, valid := parseDay("to")
	if !valid {
		return bad("to must be a date (YYYY-MM-DD)", "invalid_to")
	}
	if !hasTo || to.After(today) {
		to = today
	}
	from, hasFrom, valid := parseDay("from")
	if !valid {
		return bad("from must be a date (YYYY-MM-DD)", "invalid_from")
	}
	if !hasFrom {
		from = to.AddDate(0, 0, -6)
	}
	if from.After(to) {
		return bad("from must not be after to", "invalid_range")
	}
	// The longest period is 90 days. A longer one is cut at its start rather than
	// refused; the period in the response says what was actually read.
	if earliest := to.AddDate(0, 0, -(consoleMaxDays - 1)); from.Before(earliest) {
		from = earliest
	}
	status := strings.TrimSpace(q.Get("status"))
	switch status {
	case "", "ok", "error", "blocked":
	default:
		return bad("status must be ok, error or blocked", "invalid_status")
	}
	model, prefix := strings.TrimSpace(q.Get("model")), strings.TrimSpace(q.Get("q"))
	if len(model) > 160 || len(prefix) > 128 {
		return bad("model or q is too long", "invalid_filter")
	}
	return consoleLogQuery{
		filter: store.ConsoleLogFilter{Scope: scope, From: from, To: to.AddDate(0, 0, 1), Model: model, Status: status, IDPrefix: prefix},
		from:   from, to: to,
	}, true
}

func encodeConsoleCursor(row store.ConsoleLogRow) string {
	raw, _ := json.Marshal(store.ConsoleLogCursor{CreatedAt: row.CreatedAt, IngestedAt: row.IngestedAt, ID: row.ID})
	return base64.RawURLEncoding.EncodeToString(raw)
}

// decodeConsoleCursor reads a cursor a client handed back. The cursor only says where
// in the caller's own rows the next page starts: the key scope and the period are
// applied to every page regardless, so a forged cursor cannot reach anyone else's rows.
func decodeConsoleCursor(raw string) (*store.ConsoleLogCursor, bool) {
	if len(raw) > 512 {
		return nil, false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, false
	}
	var c store.ConsoleLogCursor
	if json.Unmarshal(decoded, &c) != nil || c.CreatedAt == "" || c.ID == "" {
		return nil, false
	}
	return &c, true
}

func (s *Server) consoleLogJSON(caller consoleCaller, row store.ConsoleLogRow) map[string]any {
	key, _ := caller.key(row.KeyID)
	return map[string]any{
		"id":          s.consoleModelText(row.ID, row.Provider),
		"created_at":  row.CreatedAt,
		"model":       s.consoleModelText(row.Model, row.Provider),
		"provider":    s.consoleProviderLabel(row.Provider),
		"endpoint":    s.consoleModelText(row.Endpoint, row.Provider),
		"status_code": row.StatusCode, "stream": row.Stream,
		"latency_ms": row.LatencyMS, "first_chunk_ms": row.FirstChunkMS,
		"input_tokens": row.InputTokens, "output_tokens": row.OutputTokens, "cached_tokens": row.CachedTokens,
		"cost_krw": consoleKRW(row.CostKRW),
		"key_id":   row.KeyID, "key_name": key.Name,
		"error_code":   consoleErrorCode(row.Error),
		"route_reason": s.consoleModelText(row.RouteReason, row.Provider),
	}
}

// GET /me/logs?from=&to=&model=&status=&key_id=&q=&limit=&cursor=
func (s *Server) handleMeConsoleLogs(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.consoleCaller(w, r, http.MethodGet)
	if !ok {
		return
	}
	query, ok := s.parseConsoleLogQuery(w, r, caller)
	if !ok {
		return
	}
	limit, ok := consoleIntParam(w, r, "limit", consoleLogsDefault, 1, consoleLogsMax)
	if !ok {
		return
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("cursor")); raw != "" {
		cursor, valid := decodeConsoleCursor(raw)
		if !valid {
			writeOpenAIError(w, http.StatusBadRequest, "cursor is not a next_cursor of this list", "invalid_request_error", "invalid_cursor")
			return
		}
		query.filter.Cursor = cursor
	}
	// One row past the page tells whether another page exists without a count query.
	query.filter.Limit = limit + 1
	rows, err := s.db.ConsoleLogs(r.Context(), query.filter)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "logs_failed")
		return
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = encodeConsoleCursor(rows[limit-1])
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, s.consoleLogJSON(caller, row))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rows": out, "limit": limit, "next_cursor": next,
		"period": map[string]any{"from": query.from.Format(consoleDayLayout), "to": query.to.Format(consoleDayLayout), "timezone": consoleTimezone},
	})
}

// GET /me/logs.csv (same filters as /me/logs)
func (s *Server) handleMeConsoleLogsCSV(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.consoleHeavyCaller(w, r)
	if !ok {
		return
	}
	defer s.releaseHeavy(caller)
	query, ok := s.parseConsoleLogQuery(w, r, caller)
	if !ok {
		return
	}
	query.filter.Limit = consoleLogsCSVMax
	rows, err := s.db.ConsoleLogs(r.Context(), query.filter)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "logs_failed")
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=my-requests-%s.csv", time.Now().In(seoulZone).Format("20060102-150405")))
	// BOM so a spreadsheet opens the UTF-8 file with Korean key names intact.
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	out := csv.NewWriter(w)
	_ = out.Write([]string{
		"created_at", "request_id", "model", "provider", "endpoint", "status_code", "stream", "latency_ms", "first_chunk_ms",
		"input_tokens", "output_tokens", "cached_tokens", "cost_krw", "key_id", "key_name", "error_code", "route_reason",
	})
	for _, row := range rows {
		key, _ := caller.key(row.KeyID)
		// Text cells go through csvTextCell: a key name or a model alias is user-chosen
		// text, and a cell that starts with "=" is a formula to a spreadsheet.
		_ = out.Write([]string{
			csvTextCell(row.CreatedAt),
			csvTextCell(s.consoleModelText(row.ID, row.Provider)),
			csvTextCell(s.consoleModelText(row.Model, row.Provider)),
			csvTextCell(s.consoleProviderLabel(row.Provider)),
			csvTextCell(s.consoleModelText(row.Endpoint, row.Provider)),
			strconv.Itoa(row.StatusCode),
			strconv.FormatBool(row.Stream),
			strconv.FormatInt(row.LatencyMS, 10),
			strconv.FormatInt(row.FirstChunkMS, 10),
			strconv.FormatInt(row.InputTokens, 10),
			strconv.FormatInt(row.OutputTokens, 10),
			strconv.FormatInt(row.CachedTokens, 10),
			strconv.FormatFloat(row.CostKRW, 'f', 4, 64),
			csvTextCell(row.KeyID),
			csvTextCell(key.Name),
			csvTextCell(consoleErrorCode(row.Error)),
			csvTextCell(s.consoleModelText(row.RouteReason, row.Provider)),
		})
	}
	out.Flush()
}
