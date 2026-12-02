package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// User console reads (docs/USER_CONSOLE_DESIGN.md sections 3.1 to 3.5).
//
// Every query here is bounded twice: by the caller's own API keys (ConsoleScope) and by a
// created_at range the handler has already capped. The pair is what the existing
// request_logs(api_key_id, created_at, ...) index (idx_request_logs_xview_team_cursor)
// starts with, so a read costs the caller's rows in the period and never a table scan.

// consoleKeyInListMax is the most key ids written into one IN list. A caller with more
// keys than this is scoped by a subquery over api_keys instead, so the statement and its
// argument list stay bounded however many keys one user accumulates.
const consoleKeyInListMax = 200

// consoleLogBranchMax is the most keys the log page reads as one index-ordered branch
// each. Past it the page falls back to a single IN query that sorts the period.
const consoleLogBranchMax = 16

// ConsoleScope names whose requests a console query may read. KeyIDs is an explicit set
// (one key the caller picked, or all of their keys when there are few); when it is empty
// the scope is every key owned by UserID. A scope with neither matches nothing.
type ConsoleScope struct {
	UserID string
	KeyIDs []string
}

// consoleScopeSQL renders the scope as a predicate on column.
func consoleScopeSQL(column string, scope ConsoleScope) (string, []any) {
	switch {
	case len(scope.KeyIDs) > 0 && len(scope.KeyIDs) <= consoleKeyInListMax:
		args := make([]any, len(scope.KeyIDs))
		for i, id := range scope.KeyIDs {
			args[i] = id
		}
		return column + " IN (" + placeholders(len(scope.KeyIDs)) + ")", args
	case scope.UserID != "":
		return column + " IN (SELECT id FROM api_keys WHERE user_id = ?)", []any{scope.UserID}
	default:
		return "1 = 0", nil
	}
}

// consoleBound renders a range bound for the RFC3339Nano text request_logs.created_at
// holds. formatTime drops trailing fractional zeroes, so "…:05Z" and "…:05.5Z" do not
// compare chronologically against a bound that ends in "Z". A bound cut to whole seconds
// with no suffix sorts before every timestamp of its own second and after every timestamp
// of the second before, which is exact for the whole-second bounds the console uses.
func consoleBound(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05")
}

// consoleErrorExpr is what the console counts as a failed request: a 4xx or 5xx, or an
// error the upstream reported inside a 2xx.
const consoleErrorExpr = `CASE WHEN r.status_code >= 400 OR COALESCE(r.error, '') <> '' THEN 1 ELSE 0 END`

const consoleModelExpr = `COALESCE(NULLIF(r.model, ''), '(unknown)')`

// seoulMinuteExpr buckets a UTC timestamp column into a Seoul minute (YYYY-MM-DDTHH:MM).
// The PostgreSQL form pins the session zone so the result does not depend on it.
func (s *SQLStore) seoulMinuteExpr(column string) string {
	if s.dialect == "postgres" {
		return fmt.Sprintf("to_char(((%s)::timestamptz AT TIME ZONE 'UTC') + interval '9 hours', 'YYYY-MM-DD\"T\"HH24:MI')", column)
	}
	return fmt.Sprintf("replace(substr(datetime(%s, '+9 hours'), 1, 16), ' ', 'T')", column)
}

// ConsoleUsageRow is one group of the caller's usage. Which of Day, Model, Provider and
// KeyID are set depends on the query.
type ConsoleUsageRow struct {
	Day             string
	Model           string
	Provider        string
	KeyID           string
	Requests        int64
	Errors          int64
	InputTokens     int64
	OutputTokens    int64
	CachedTokens    int64
	ReasoningTokens int64
	TotalTokens     int64
	CostKRW         float64
	LatencyMS       int64
	FirstAt         string
	LastAt          string
}

const consoleUsageSums = `COUNT(*),
		COALESCE(SUM(` + consoleErrorExpr + `), 0),
		COALESCE(SUM(t.prompt_tokens), 0), COALESCE(SUM(t.completion_tokens), 0),
		COALESCE(SUM(t.cached_tokens), 0), COALESCE(SUM(t.reasoning_tokens), 0),
		COALESCE(SUM(t.total_tokens), 0), COALESCE(SUM(t.estimated_cost), 0),
		COALESCE(SUM(r.latency_ms), 0), COALESCE(MIN(r.created_at), ''), COALESCE(MAX(r.created_at), '')`

func (s *SQLStore) consoleRangeWhere(scope ConsoleScope, from, to time.Time, model string) (string, []any) {
	where, args := consoleScopeSQL("r.api_key_id", scope)
	where += " AND r.created_at >= ? AND r.created_at < ?"
	args = append(args, consoleBound(from), consoleBound(to))
	if model != "" {
		where += " AND " + consoleModelExpr + " = ?"
		args = append(args, model)
	}
	return where, args
}

// consoleUsageGroupsQuery is the statement of ConsoleUsageGroups, separate so that a test
// can ask the planner how it runs.
func (s *SQLStore) consoleUsageGroupsQuery(scope ConsoleScope, from, to time.Time, model string) (string, []any) {
	where, args := s.consoleRangeWhere(scope, from, to, model)
	return `SELECT ` + s.seoulDayExpr("r.created_at") + `, ` + consoleModelExpr + `, COALESCE(r.provider, ''), COALESCE(r.api_key_id, ''), ` + consoleUsageSums + `
		FROM request_logs r LEFT JOIN token_usage t ON t.request_id = r.id
		WHERE ` + where + ` GROUP BY 1, 2, 3, 4`, args
}

// ConsoleUsageGroups returns the caller's usage in [from, to) grouped by Seoul day, model,
// provider and key. The handler folds the groups into totals, days, models and keys, so
// one pass over the period answers the whole usage screen.
func (s *SQLStore) ConsoleUsageGroups(ctx context.Context, scope ConsoleScope, from, to time.Time, model string) ([]ConsoleUsageRow, error) {
	query, args := s.consoleUsageGroupsQuery(scope, from, to, model)
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ConsoleUsageRow{}
	for rows.Next() {
		var u ConsoleUsageRow
		if err := rows.Scan(&u.Day, &u.Model, &u.Provider, &u.KeyID, &u.Requests, &u.Errors, &u.InputTokens, &u.OutputTokens,
			&u.CachedTokens, &u.ReasoningTokens, &u.TotalTokens, &u.CostKRW, &u.LatencyMS, &u.FirstAt, &u.LastAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ConsoleUsageTotals returns the caller's usage in [from, to) as one row.
func (s *SQLStore) ConsoleUsageTotals(ctx context.Context, scope ConsoleScope, from, to time.Time, model string) (ConsoleUsageRow, error) {
	where, args := s.consoleRangeWhere(scope, from, to, model)
	query := `SELECT ` + consoleUsageSums + `
		FROM request_logs r LEFT JOIN token_usage t ON t.request_id = r.id
		WHERE ` + where
	var u ConsoleUsageRow
	err := s.db.QueryRowContext(ctx, s.bind(query), args...).Scan(&u.Requests, &u.Errors, &u.InputTokens, &u.OutputTokens,
		&u.CachedTokens, &u.ReasoningTokens, &u.TotalTokens, &u.CostKRW, &u.LatencyMS, &u.FirstAt, &u.LastAt)
	return u, err
}

// ConsoleKeyLastUsed returns when each key in scope last sent a request since `since`.
func (s *SQLStore) ConsoleKeyLastUsed(ctx context.Context, scope ConsoleScope, since time.Time) (map[string]string, error) {
	where, args := consoleScopeSQL("r.api_key_id", scope)
	args = append(args, consoleBound(since))
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT r.api_key_id, MAX(r.created_at) FROM request_logs r WHERE `+where+` AND r.created_at >= ? GROUP BY r.api_key_id`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, at string
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

// ConsoleLastClientIP returns the client address of the caller's newest request since
// `since`, or "" when there is none.
func (s *SQLStore) ConsoleLastClientIP(ctx context.Context, scope ConsoleScope, since time.Time) (string, error) {
	where, args := consoleScopeSQL("r.api_key_id", scope)
	args = append(args, consoleBound(since))
	var ip string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT COALESCE(r.client_ip, '') FROM request_logs r WHERE `+where+` AND r.created_at >= ? AND COALESCE(r.client_ip, '') <> ''
		ORDER BY r.created_at DESC LIMIT 1`), args...).Scan(&ip)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return ip, err
}

// ConsoleLogFilter selects one page of the caller's requests.
type ConsoleLogFilter struct {
	Scope    ConsoleScope
	From, To time.Time
	Model    string
	// Status is "", "ok", "error" or "blocked".
	Status   string
	IDPrefix string
	Limit    int
	// Cursor is the last row of the previous page; the page continues strictly after it.
	Cursor *ConsoleLogCursor
}

// ConsoleLogCursor is the keyset position of a log row. The order is the stored text of
// (created_at, ingested_at, id), which is the order the per-key index already keeps.
type ConsoleLogCursor struct {
	CreatedAt  string `json:"c"`
	IngestedAt string `json:"g"`
	ID         string `json:"i"`
}

// ConsoleLogRow is the metadata of one request. It carries no prompt or response text.
type ConsoleLogRow struct {
	ID           string
	CreatedAt    string
	IngestedAt   string
	Model        string
	Provider     string
	Endpoint     string
	StatusCode   int
	Stream       bool
	LatencyMS    int64
	FirstChunkMS int64
	InputTokens  int64
	OutputTokens int64
	CachedTokens int64
	CostKRW      float64
	KeyID        string
	Error        string
	RouteReason  string
}

func consoleLogStatusSQL(status string) string {
	switch status {
	case "ok":
		return " AND r.status_code < 400 AND COALESCE(r.error, '') = ''"
	case "blocked":
		return " AND r.status_code >= 400 AND r.status_code < 500"
	case "error":
		return " AND (r.status_code >= 500 OR (r.status_code < 400 AND COALESCE(r.error, '') <> ''))"
	}
	return ""
}

func escapeLikePrefix(value string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value) + "%"
}

const consoleLogColumns = `r.id, r.created_at, r.ingested_at, COALESCE(r.model, '') AS model, COALESCE(r.provider, '') AS provider, r.endpoint,
		r.status_code, r.stream, r.latency_ms, r.first_chunk_ms, COALESCE(r.api_key_id, '') AS api_key_id,
		COALESCE(r.error, '') AS error, COALESCE(r.route_reason, '') AS route_reason`

const consoleLogOrder = ` ORDER BY created_at DESC, ingested_at DESC, id DESC`

// ConsoleLogs returns up to Limit of the caller's requests, newest first.
//
// With a few keys each key is read as its own branch: the index is ordered by
// (api_key_id, created_at, ingested_at, id), so a branch stops after Limit rows instead
// of sorting the period, and the branches are merged by the outer ORDER BY. Token counts
// are joined only for the rows of the page.
func (s *SQLStore) ConsoleLogs(ctx context.Context, f ConsoleLogFilter) ([]ConsoleLogRow, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	query, args := consoleLogsQuery(f)
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ConsoleLogRow, 0, f.Limit)
	for rows.Next() {
		var row ConsoleLogRow
		var stream int
		if err := rows.Scan(&row.ID, &row.CreatedAt, &row.IngestedAt, &row.Model, &row.Provider, &row.Endpoint, &row.StatusCode, &stream,
			&row.LatencyMS, &row.FirstChunkMS, &row.InputTokens, &row.OutputTokens, &row.CachedTokens, &row.CostKRW,
			&row.KeyID, &row.Error, &row.RouteReason); err != nil {
			return nil, err
		}
		row.Stream = stream != 0
		// A request with two usage rows would repeat; the page keeps the first.
		if n := len(out); n > 0 && out[n-1].ID == row.ID {
			continue
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// consoleLogsQuery is the statement of ConsoleLogs, separate so that a test can ask the
// planner how it runs. f.Limit must be positive.
func consoleLogsQuery(f ConsoleLogFilter) (string, []any) {
	filters := " AND r.created_at >= ? AND r.created_at < ?"
	filterArgs := []any{consoleBound(f.From), consoleBound(f.To)}
	if f.Model != "" {
		filters += " AND " + consoleModelExpr + " = ?"
		filterArgs = append(filterArgs, f.Model)
	}
	filters += consoleLogStatusSQL(f.Status)
	if f.IDPrefix != "" {
		filters += ` AND r.id LIKE ? ESCAPE '\'`
		filterArgs = append(filterArgs, escapeLikePrefix(f.IDPrefix))
	}
	if f.Cursor != nil {
		// The first predicate repeats the leading column on its own so the range is
		// usable even where the planner does not derive it from the row comparison.
		filters += " AND r.created_at <= ? AND (r.created_at, r.ingested_at, r.id) < (?, ?, ?)"
		filterArgs = append(filterArgs, f.Cursor.CreatedAt, f.Cursor.CreatedAt, f.Cursor.IngestedAt, f.Cursor.ID)
	}

	var page string
	var args []any
	if n := len(f.Scope.KeyIDs); n > 0 && n <= consoleLogBranchMax {
		branches := make([]string, 0, n)
		for _, id := range f.Scope.KeyIDs {
			branches = append(branches, `SELECT * FROM (SELECT `+consoleLogColumns+` FROM request_logs r WHERE r.api_key_id = ?`+filters+
				` ORDER BY r.created_at DESC, r.ingested_at DESC, r.id DESC LIMIT ?) b`)
			args = append(args, id)
			args = append(args, filterArgs...)
			args = append(args, f.Limit)
		}
		page = strings.Join(branches, " UNION ALL ")
	} else {
		scopeSQL, scopeArgs := consoleScopeSQL("r.api_key_id", f.Scope)
		page = `SELECT ` + consoleLogColumns + ` FROM request_logs r WHERE ` + scopeSQL + filters
		args = append(args, scopeArgs...)
		args = append(args, filterArgs...)
	}
	query := `SELECT p.id, p.created_at, p.ingested_at, p.model, p.provider, p.endpoint, p.status_code, p.stream, p.latency_ms, p.first_chunk_ms,
			COALESCE(t.prompt_tokens, 0), COALESCE(t.completion_tokens, 0), COALESCE(t.cached_tokens, 0), COALESCE(t.estimated_cost, 0),
			p.api_key_id, p.error, p.route_reason
		FROM (SELECT * FROM (` + page + `) u` + consoleLogOrder + ` LIMIT ?) p
		LEFT JOIN token_usage t ON t.request_id = p.id
		ORDER BY p.created_at DESC, p.ingested_at DESC, p.id DESC`
	args = append(args, f.Limit)
	return query, args
}

// ConsoleMinuteRow is the caller's traffic in one Seoul minute.
type ConsoleMinuteRow struct {
	Minute   string // YYYY-MM-DDTHH:MM, Asia/Seoul
	Requests int64
	Tokens   int64
	Errors   int64
}

// ConsoleUsageByMinute returns the caller's requests, tokens and errors per Seoul minute
// in [from, to). Only minutes with traffic are returned, so the result is bounded by the
// length of the window (at most 10,080 rows for the longest one) and not by the traffic.
func (s *SQLStore) ConsoleUsageByMinute(ctx context.Context, scope ConsoleScope, from, to time.Time) ([]ConsoleMinuteRow, error) {
	where, args := s.consoleRangeWhere(scope, from, to, "")
	query := `SELECT ` + s.seoulMinuteExpr("r.created_at") + `, COUNT(*), COALESCE(SUM(t.total_tokens), 0), COALESCE(SUM(` + consoleErrorExpr + `), 0)
		FROM request_logs r LEFT JOIN token_usage t ON t.request_id = r.id
		WHERE ` + where + ` GROUP BY 1 ORDER BY 1`
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ConsoleMinuteRow{}
	for rows.Next() {
		var m ConsoleMinuteRow
		if err := rows.Scan(&m.Minute, &m.Requests, &m.Tokens, &m.Errors); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ConsoleModelCapacity is how one model on one provider served the caller in a window.
type ConsoleModelCapacity struct {
	Model    string
	Provider string
	Requests int64
	Errors   int64
	// OutputTokens and GenerationMS cover the successful requests that produced output;
	// their ratio is the output speed. Both are zero when nothing qualifies.
	OutputTokens      int64
	GenerationMS      int64
	P50LatencyMS      int64
	P95LatencyMS      int64
	P50FirstChunkMS   int64
	HasLatency        bool
	HasFirstChunkTime bool
}

// ConsoleModelCapacity returns, per model and provider the caller used in [from, to),
// request and error counts, the output-speed inputs and latency percentiles.
//
// Percentiles are nearest-rank and computed inside the database with window functions
// (ROW_NUMBER over the sorted partition, picked at rank ceil(p*n)); the same statement
// runs on SQLite and PostgreSQL, and only the picked ranks come back, never the
// latencies themselves. They are taken over requests that were not refused (status below
// 400), because a refusal returns in a millisecond and would drag every percentile down.
func (s *SQLStore) ConsoleModelCapacity(ctx context.Context, scope ConsoleScope, from, to time.Time) ([]ConsoleModelCapacity, error) {
	where, args := s.consoleRangeWhere(scope, from, to, "")
	const served = `r.status_code < 400 AND COALESCE(t.completion_tokens, 0) > 0 AND r.latency_ms > r.first_chunk_ms`
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT `+consoleModelExpr+`, COALESCE(r.provider, ''), COUNT(*), COALESCE(SUM(`+consoleErrorExpr+`), 0),
			COALESCE(SUM(CASE WHEN `+served+` THEN t.completion_tokens ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN `+served+` THEN r.latency_ms - r.first_chunk_ms ELSE 0 END), 0)
		FROM request_logs r LEFT JOIN token_usage t ON t.request_id = r.id
		WHERE `+where+` GROUP BY 1, 2`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	index := map[[2]string]int{}
	out := []ConsoleModelCapacity{}
	for rows.Next() {
		var m ConsoleModelCapacity
		if err := rows.Scan(&m.Model, &m.Provider, &m.Requests, &m.Errors, &m.OutputTokens, &m.GenerationMS); err != nil {
			return nil, err
		}
		index[[2]string{m.Model, m.Provider}] = len(out)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	latency, err := s.consolePercentiles(ctx, scope, from, to, "r.latency_ms", "")
	if err != nil {
		return nil, err
	}
	for key, p := range latency {
		if i, ok := index[key]; ok {
			out[i].P50LatencyMS, out[i].P95LatencyMS, out[i].HasLatency = p[0], p[1], true
		}
	}
	firstChunk, err := s.consolePercentiles(ctx, scope, from, to, "r.first_chunk_ms", " AND r.first_chunk_ms > 0")
	if err != nil {
		return nil, err
	}
	for key, p := range firstChunk {
		if i, ok := index[key]; ok {
			out[i].P50FirstChunkMS, out[i].HasFirstChunkTime = p[0], true
		}
	}
	return out, nil
}

// consolePercentiles returns the nearest-rank p50 and p95 of column per (model, provider).
func (s *SQLStore) consolePercentiles(ctx context.Context, scope ConsoleScope, from, to time.Time, column, extra string) (map[[2]string][2]int64, error) {
	where, args := s.consoleRangeWhere(scope, from, to, "")
	query := `SELECT x.model, x.provider,
			MAX(CASE WHEN x.rn = (x.n + 1) / 2 THEN x.v END),
			MAX(CASE WHEN x.rn = (x.n * 95 + 99) / 100 THEN x.v END)
		FROM (SELECT ` + consoleModelExpr + ` AS model, COALESCE(r.provider, '') AS provider, ` + column + ` AS v,
				ROW_NUMBER() OVER (PARTITION BY ` + consoleModelExpr + `, COALESCE(r.provider, '') ORDER BY ` + column + `) AS rn,
				COUNT(*) OVER (PARTITION BY ` + consoleModelExpr + `, COALESCE(r.provider, '')) AS n
			FROM request_logs r WHERE ` + where + ` AND r.status_code < 400` + extra + `) x
		WHERE x.rn = (x.n + 1) / 2 OR x.rn = (x.n * 95 + 99) / 100
		GROUP BY x.model, x.provider`
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[[2]string][2]int64{}
	for rows.Next() {
		var model, provider string
		var p50, p95 int64
		if err := rows.Scan(&model, &provider, &p50, &p95); err != nil {
			return nil, err
		}
		out[[2]string{model, provider}] = [2]int64{p50, p95}
	}
	return out, rows.Err()
}

// ConsoleRefusalCounts counts the caller's requests refused with status and one of the
// given error codes: since `sinceA` and since the later `sinceB` (sinceB >= sinceA).
func (s *SQLStore) ConsoleRefusalCounts(ctx context.Context, scope ConsoleScope, status int, codes []string, sinceA, sinceB time.Time) (int64, int64, error) {
	if len(codes) == 0 {
		return 0, 0, nil
	}
	where, args := consoleScopeSQL("r.api_key_id", scope)
	query := `SELECT COUNT(*), COALESCE(SUM(CASE WHEN r.created_at >= ? THEN 1 ELSE 0 END), 0)
		FROM request_logs r WHERE ` + where + ` AND r.created_at >= ? AND r.status_code = ? AND r.error IN (` + placeholders(len(codes)) + `)`
	all := append([]any{consoleBound(sinceB)}, args...)
	all = append(all, consoleBound(sinceA), status)
	for _, code := range codes {
		all = append(all, code)
	}
	var a, b int64
	err := s.db.QueryRowContext(ctx, s.bind(query), all...).Scan(&a, &b)
	return a, b, err
}

// ConsoleRefusal is one refused request of the caller.
type ConsoleRefusal struct {
	CreatedAt string
	Model     string
	Reason    string
}

// ConsoleRecentRefusals lists the caller's newest requests refused with status and one of
// the given error codes since `since`.
func (s *SQLStore) ConsoleRecentRefusals(ctx context.Context, scope ConsoleScope, status int, codes []string, since time.Time, limit int) ([]ConsoleRefusal, error) {
	out := []ConsoleRefusal{}
	if len(codes) == 0 {
		return out, nil
	}
	where, args := consoleScopeSQL("r.api_key_id", scope)
	args = append(args, consoleBound(since), status)
	for _, code := range codes {
		args = append(args, code)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT r.created_at, COALESCE(r.model, ''), COALESCE(r.error, '')
		FROM request_logs r WHERE `+where+` AND r.created_at >= ? AND r.status_code = ? AND r.error IN (`+placeholders(len(codes))+`)
		ORDER BY r.created_at DESC LIMIT ?`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b ConsoleRefusal
		if err := rows.Scan(&b.CreatedAt, &b.Model, &b.Reason); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ListAPIKeysByUser returns the keys one user owns, newest first, in the public
// projection (no secret, no hash).
func (s *SQLStore) ListAPIKeysByUser(ctx context.Context, userID string) ([]APIKeyPublic, error) {
	if strings.TrimSpace(userID) == "" {
		return []APIKeyPublic{}, nil
	}
	keys, err := s.listAPIKeys(ctx, " WHERE user_id = ?", []any{userID})
	if keys == nil {
		keys = []APIKeyPublic{}
	}
	return keys, err
}

// BudgetStatusesFor returns the forecast of the budgets of one scope whose value is one
// of values, so a caller's own team budgets do not cost a forecast of every budget.
func (s *SQLStore) BudgetStatusesFor(ctx context.Context, now time.Time, scope string, values []string) ([]BudgetStatus, error) {
	out := []BudgetStatus{}
	if len(values) == 0 {
		return out, nil
	}
	budgets, err := s.ListBudgets(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range budgets {
		if !strings.EqualFold(b.Scope, scope) {
			continue
		}
		match := false
		for _, v := range values {
			if strings.EqualFold(v, b.ScopeValue) {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		st, err := s.budgetStatus(ctx, b, now)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}
