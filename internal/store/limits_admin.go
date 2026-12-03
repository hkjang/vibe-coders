package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Limit administration (docs/ADMIN_GUIDE.md, "한도 관리").
//
// An administrator manages two kinds of limit per user and per API key:
//
//   - spend limits, which are ordinary quota rows of scope "user" or "api_key" (one per
//     period), enforced by checkQuotas like every other quota;
//   - rate-limit overrides, one row per user or key in rate_limit_overrides, which the
//     gateway holds in memory and consults on the request path.
//
// A change to one target (a user or a key) is one transaction: it locks the target row,
// compares the caller's revision with the state it read, writes the quotas, the override
// and the key's per-request ceiling, and records the audit. A bulk change is the same
// over several targets in one transaction, so it either applies to all of them or none.

var (
	// ErrLimitConflict means the target changed after the caller read it.
	ErrLimitConflict = errors.New("limit target changed concurrently")
	// ErrLimitTargetNotFound means the user or key does not exist.
	ErrLimitTargetNotFound = errors.New("limit target not found")
	// ErrInvalidLimitQuery means a page query was out of range.
	ErrInvalidLimitQuery = errors.New("invalid limit page query")
)

// RateLimitOverride replaces the global per-key rate limit for one user or key. A nil
// dimension inherits (the user's override for a key, then the global default); zero
// means unlimited.
type RateLimitOverride struct {
	Scope      string    `json:"scope"`
	ScopeValue string    `json:"scope_value"`
	RPM        *int      `json:"rpm"`
	TPM        *int      `json:"tpm"`
	Note       string    `json:"note"`
	UpdatedBy  string    `json:"updated_by"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type limitQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// ListRateLimitOverrides reads every override. The table holds one row per user or key
// an administrator has singled out, so it is read whole and cached by the caller.
func (s *SQLStore) ListRateLimitOverrides(ctx context.Context) ([]RateLimitOverride, error) {
	return s.readRateLimitOverrides(ctx, s.db, "", "")
}

func (s *SQLStore) readRateLimitOverrides(ctx context.Context, q limitQueryer, scope, value string) ([]RateLimitOverride, error) {
	query := `SELECT scope, scope_value, rpm, tpm, note, updated_by, updated_at FROM rate_limit_overrides`
	var args []any
	if scope != "" {
		query += ` WHERE scope = ? AND scope_value = ?`
		args = []any{scope, value}
	}
	rows, err := q.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RateLimitOverride{}
	for rows.Next() {
		var o RateLimitOverride
		var rpm, tpm sql.NullInt64
		var updatedAt string
		if err := rows.Scan(&o.Scope, &o.ScopeValue, &rpm, &tpm, &o.Note, &o.UpdatedBy, &updatedAt); err != nil {
			return nil, err
		}
		if rpm.Valid {
			v := int(rpm.Int64)
			o.RPM = &v
		}
		if tpm.Valid {
			v := int(tpm.Int64)
			o.TPM = &v
		}
		o.UpdatedAt = parseOptionalTime(updatedAt)
		out = append(out, o)
	}
	return out, rows.Err()
}

// LimitTargetState is everything limit administration manages for one user or key.
type LimitTargetState struct {
	Scope      string `json:"scope"`
	ScopeValue string `json:"scope_value"`
	// Quotas are the quota rows of this exact scope value, enabled or not, by period.
	Quotas       []QuotaPublic      `json:"quotas"`
	RateOverride *RateLimitOverride `json:"rate_override"`
	// BudgetLimitKRW is the key's per-request ceiling; absent for a user.
	BudgetLimitKRW *float64 `json:"budget_limit_krw,omitempty"`
	// Revision changes whenever any of the above does.
	Revision string `json:"revision"`
}

// LimitTargetState reads one target's managed limits.
func (s *SQLStore) LimitTargetState(ctx context.Context, scope, value string) (LimitTargetState, error) {
	return s.readLimitTarget(ctx, s.db, scope, value)
}

func (s *SQLStore) readLimitTarget(ctx context.Context, q limitQueryer, scope, value string) (LimitTargetState, error) {
	state := LimitTargetState{Scope: scope, ScopeValue: value, Quotas: []QuotaPublic{}}
	switch scope {
	case "user":
		var one int
		if err := q.QueryRowContext(ctx, s.bind(`SELECT 1 FROM users WHERE id = ?`), value).Scan(&one); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return state, ErrLimitTargetNotFound
			}
			return state, err
		}
	case "api_key":
		var budget float64
		if err := q.QueryRowContext(ctx, s.bind(`SELECT COALESCE(budget_limit_krw, 0) FROM api_keys WHERE id = ?`), value).Scan(&budget); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return state, ErrLimitTargetNotFound
			}
			return state, err
		}
		state.BudgetLimitKRW = &budget
	case "global":
		if value != "*" {
			return state, ErrLimitTargetNotFound
		}
	default:
		return state, ErrLimitTargetNotFound
	}
	rows, err := q.QueryContext(ctx, s.bind(`SELECT id, scope, scope_value, period, token_limit, krw_limit, enabled, COALESCE(note, ''), created_at
		FROM quotas WHERE scope = ? AND scope_value = ?`), scope, value)
	if err != nil {
		return state, err
	}
	for rows.Next() {
		var qp QuotaPublic
		var enabled int
		if err := rows.Scan(&qp.ID, &qp.Scope, &qp.ScopeValue, &qp.Period, &qp.TokenLimit, &qp.KRWLimit, &enabled, &qp.Note, &qp.CreatedAt); err != nil {
			rows.Close()
			return state, err
		}
		qp.Enabled = enabled == 1
		state.Quotas = append(state.Quotas, qp)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return state, err
	}
	sort.Slice(state.Quotas, func(i, j int) bool {
		if state.Quotas[i].Period != state.Quotas[j].Period {
			return state.Quotas[i].Period < state.Quotas[j].Period
		}
		if state.Quotas[i].CreatedAt != state.Quotas[j].CreatedAt {
			return state.Quotas[i].CreatedAt < state.Quotas[j].CreatedAt
		}
		return state.Quotas[i].ID < state.Quotas[j].ID
	})
	overrides, err := s.readRateLimitOverrides(ctx, q, scope, value)
	if err != nil {
		return state, err
	}
	if len(overrides) == 1 {
		state.RateOverride = &overrides[0]
	}
	state.Revision = limitRevision(state)
	return state, nil
}

func limitRevision(state LimitTargetState) string {
	type quota struct {
		ID, Period string
		Tokens     int64
		KRW        float64
		Enabled    bool
	}
	snapshot := struct {
		Quotas         []quota
		RPM, TPM       *int
		Note, Updated  string
		BudgetLimitKRW *float64
	}{BudgetLimitKRW: state.BudgetLimitKRW}
	for _, q := range state.Quotas {
		snapshot.Quotas = append(snapshot.Quotas, quota{q.ID, q.Period, q.TokenLimit, q.KRWLimit, q.Enabled})
	}
	if o := state.RateOverride; o != nil {
		snapshot.RPM, snapshot.TPM, snapshot.Note, snapshot.Updated = o.RPM, o.TPM, o.Note, formatTime(o.UpdatedAt)
	}
	encoded, _ := json.Marshal(snapshot)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:12])
}

// LimitQuotaValue is one period's limits; both zero removes the period's quota.
type LimitQuotaValue struct {
	TokenLimit int64
	KRWLimit   float64
}

// LimitRateValue is one dimension of a rate override: Inherit stores NULL, otherwise
// Value is the per-minute limit and 0 means unlimited.
type LimitRateValue struct {
	Inherit bool
	Value   int
}

// LimitTargetChange is what one write changes on one target. A nil field is left as it is.
type LimitTargetChange struct {
	Scope            string
	ScopeValue       string
	ExpectedRevision string
	Daily, Monthly   *LimitQuotaValue
	RPM, TPM         *LimitRateValue
	BudgetLimitKRW   *float64
	Note             *string
}

// LimitChangeResult pairs one target's state before and after a change.
type LimitChangeResult struct {
	Before LimitTargetState `json:"before"`
	After  LimitTargetState `json:"after"`
	// Refusal is the guard's refusal of this target in a dry run, which reports every
	// refusal instead of stopping at the first; the target is then left unchanged.
	Refusal error `json:"-"`
}

// LimitGuardInput is what a write guard decides on: the change and the target's state as
// read under the target's lock, inside the write transaction.
type LimitGuardInput struct {
	Change LimitTargetChange
	Before LimitTargetState
	// UserOverride is, for a key, the rate override of the user that owns it (nil when
	// there is none); a key without its own override inherits it.
	UserOverride *RateLimitOverride
}

// LimitChangeGuard may refuse one target's change. It runs inside the write transaction
// and must not use the store outside it.
type LimitChangeGuard func(LimitGuardInput) error

// ApplyLimitChanges applies every change in one transaction. With dryRun the
// transaction is rolled back after the after-states are read, so a preview reports
// exactly what the write would do. Otherwise audit receives the results and returns the
// audit row committed with them. newQuotaID names quota rows the change creates. guard,
// when set, is consulted for every target before it is written: a refusal aborts the
// write with the guard's error, or in a dry run is recorded on that target's result.
func (s *SQLStore) ApplyLimitChanges(ctx context.Context, changes []LimitTargetChange, actor string, dryRun bool,
	newQuotaID func() string, audit func([]LimitChangeResult) AdminAuditLog, guard LimitChangeGuard) ([]LimitChangeResult, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Take every target's row lock before reading, so two editors of one target are
	// serialized and the second sees the first's write in its revision check. The locks
	// are taken in one order (scope, then id) whatever order the caller named the
	// targets in, so overlapping bulk changes queue behind each other instead of
	// deadlocking. The global target has no row of its own; its quotas are its only state.
	locks := make([]LimitTargetChange, 0, len(changes))
	for _, change := range changes {
		switch change.Scope {
		case "user", "api_key":
			locks = append(locks, change)
		case "global":
			if change.RPM != nil || change.TPM != nil || change.BudgetLimitKRW != nil {
				return nil, ErrLimitTargetNotFound
			}
		default:
			return nil, ErrLimitTargetNotFound
		}
	}
	sort.SliceStable(locks, func(i, j int) bool {
		if locks[i].Scope != locks[j].Scope {
			return locks[i].Scope < locks[j].Scope
		}
		return locks[i].ScopeValue < locks[j].ScopeValue
	})
	for _, change := range locks {
		lock := `UPDATE users SET updated_at = updated_at WHERE id = ?`
		if change.Scope == "api_key" {
			lock = `UPDATE api_keys SET budget_limit_krw = budget_limit_krw WHERE id = ?`
		}
		res, err := tx.ExecContext(ctx, s.bind(lock), change.ScopeValue)
		if err != nil {
			return nil, err
		}
		if n, err := res.RowsAffected(); err != nil {
			return nil, err
		} else if n == 0 {
			return nil, fmt.Errorf("%w: %s %s", ErrLimitTargetNotFound, change.Scope, change.ScopeValue)
		}
	}
	now := time.Now().UTC()
	results := make([]LimitChangeResult, 0, len(changes))
	touchedQuotas := false
	for _, change := range changes {
		before, err := s.readLimitTarget(ctx, tx, change.Scope, change.ScopeValue)
		if err != nil {
			return nil, err
		}
		if change.ExpectedRevision != "" && change.ExpectedRevision != before.Revision {
			return nil, ErrLimitConflict
		}
		if guard != nil {
			input := LimitGuardInput{Change: change, Before: before}
			if change.Scope == "api_key" {
				if input.UserOverride, err = s.keyOwnerRateOverride(ctx, tx, change.ScopeValue); err != nil {
					return nil, err
				}
			}
			if refusal := guard(input); refusal != nil {
				if !dryRun {
					return nil, refusal
				}
				results = append(results, LimitChangeResult{Before: before, After: before, Refusal: refusal})
				continue
			}
		}
		for _, period := range []struct {
			name  string
			value *LimitQuotaValue
		}{{"daily", change.Daily}, {"monthly", change.Monthly}} {
			if period.value == nil {
				continue
			}
			touchedQuotas = true
			if err := s.writeLimitQuota(ctx, tx, before, period.name, *period.value, now, newQuotaID); err != nil {
				return nil, err
			}
		}
		if change.Scope != "global" && (change.RPM != nil || change.TPM != nil || change.Note != nil) {
			if err := s.writeRateOverride(ctx, tx, before, change, actor, now); err != nil {
				return nil, err
			}
		}
		if change.BudgetLimitKRW != nil && change.Scope == "api_key" {
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE api_keys SET budget_limit_krw = ? WHERE id = ?`),
				*change.BudgetLimitKRW, change.ScopeValue); err != nil {
				return nil, err
			}
		}
		after, err := s.readLimitTarget(ctx, tx, change.Scope, change.ScopeValue)
		if err != nil {
			return nil, err
		}
		results = append(results, LimitChangeResult{Before: before, After: after})
	}
	if dryRun {
		return results, nil
	}
	if audit != nil {
		if err := s.insertAdminAudit(ctx, tx, audit(results)); err != nil {
			return nil, err
		}
	}
	if err := commitAPIKeyTransaction(ctx, conn, tx); err != nil {
		return nil, err
	}
	if touchedQuotas {
		s.quotas.invalidate()
	}
	return results, nil
}

// keyOwnerRateOverride reads the rate override of the user that owns a key.
func (s *SQLStore) keyOwnerRateOverride(ctx context.Context, tx *sql.Tx, keyID string) (*RateLimitOverride, error) {
	var userID string
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COALESCE(user_id, '') FROM api_keys WHERE id = ?`), keyID).Scan(&userID); err != nil {
		return nil, err
	}
	if userID == "" {
		return nil, nil
	}
	overrides, err := s.readRateLimitOverrides(ctx, tx, "user", userID)
	if err != nil || len(overrides) != 1 {
		return nil, err
	}
	return &overrides[0], nil
}

// limitDefaultsLockKey names the PostgreSQL advisory lock that serialises saves of the
// global defaults, which have no row of their own to lock.
const limitDefaultsLockKey = "vibe.limits.defaults"

// ApplyLimitDefaults saves the global defaults as one transaction: the global quota
// change (nil for none) and the default rate-limit settings commit together or not at
// all. Under the defaults lock it reads the global state and the stored settings named
// by settingKeys and hands them to check, which returns ErrLimitConflict when they are not
// what the caller reviewed. Each setting is written with the version read here, with its
// history row; audit returns the admin audit row of the quota change.
func (s *SQLStore) ApplyLimitDefaults(ctx context.Context, change *LimitTargetChange, settings []AdminSetting, settingKeys []string,
	actor, reason string, check func(LimitTargetState, map[string]AdminSetting) error, newQuotaID func() string,
	audit func(LimitChangeResult) AdminAuditLog) (LimitChangeResult, error) {
	var result LimitChangeResult
	if change != nil && (change.Scope != "global" || change.ScopeValue != "*" || change.RPM != nil || change.TPM != nil || change.BudgetLimitKRW != nil) {
		return result, ErrLimitTargetNotFound
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return result, err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if s.dialect == "postgres" {
		_, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, limitDefaultsLockKey)
	} else {
		// Begin the SQLite write transaction before reading anything.
		_, err = tx.ExecContext(ctx, `UPDATE quotas SET enabled = enabled WHERE 0 = 1`)
	}
	if err != nil {
		return result, err
	}
	if result.Before, err = s.readLimitTarget(ctx, tx, "global", "*"); err != nil {
		return result, err
	}
	stored := map[string]AdminSetting{}
	if len(settingKeys) > 0 {
		args := make([]any, 0, len(settingKeys))
		for _, key := range settingKeys {
			args = append(args, key)
		}
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT key, category, value_json, value_type, is_secret, source, version, COALESCE(updated_by, ''), updated_at
			FROM admin_settings WHERE key IN (`+placeholders(len(settingKeys))+`)`), args...)
		if err != nil {
			return result, err
		}
		for rows.Next() {
			var a AdminSetting
			var isSecret int
			if err := rows.Scan(&a.Key, &a.Category, &a.ValueJSON, &a.ValueType, &isSecret, &a.Source, &a.Version, &a.UpdatedBy, &a.UpdatedAt); err != nil {
				rows.Close()
				return result, err
			}
			a.IsSecret = isSecret == 1
			stored[a.Key] = a
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return result, err
		}
	}
	if err := check(result.Before, stored); err != nil {
		return result, err
	}
	now := time.Now().UTC()
	nowText := now.Format(time.RFC3339Nano)
	for _, setting := range settings {
		version := stored[setting.Key].Version
		setting.Version, setting.ExpectedVersion = version, &version
		if err := s.upsertAdminSettingTx(ctx, tx, setting, actor, reason, nowText); err != nil {
			return result, err
		}
	}
	result.After = result.Before
	if change != nil {
		for _, period := range []struct {
			name  string
			value *LimitQuotaValue
		}{{"daily", change.Daily}, {"monthly", change.Monthly}} {
			if period.value != nil {
				if err := s.writeLimitQuota(ctx, tx, result.Before, period.name, *period.value, now, newQuotaID); err != nil {
					return result, err
				}
			}
		}
		if result.After, err = s.readLimitTarget(ctx, tx, "global", "*"); err != nil {
			return result, err
		}
		if audit != nil {
			if err := s.insertAdminAudit(ctx, tx, audit(result)); err != nil {
				return result, err
			}
		}
	}
	if err := commitAPIKeyTransaction(ctx, conn, tx); err != nil {
		return result, err
	}
	if change != nil {
		s.quotas.invalidate()
	}
	return result, nil
}

// writeLimitQuota makes the target hold at most one quota row for the period: the
// oldest existing row is updated (keeping its id, which audits and alerts refer to) and
// any others are removed; a zero value removes them all.
func (s *SQLStore) writeLimitQuota(ctx context.Context, tx *sql.Tx, before LimitTargetState, period string, value LimitQuotaValue,
	now time.Time, newQuotaID func() string) error {
	var existing []QuotaPublic
	for _, q := range before.Quotas {
		if q.Period == period {
			existing = append(existing, q)
		}
	}
	keep := ""
	if value.TokenLimit > 0 || value.KRWLimit > 0 {
		if len(existing) > 0 {
			keep = existing[0].ID
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE quotas SET token_limit = ?, krw_limit = ?, enabled = 1 WHERE id = ?`),
				value.TokenLimit, value.KRWLimit, keep); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO quotas (id, scope, scope_value, period, token_limit, krw_limit, enabled, note, created_at)
				VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?)`), newQuotaID(), before.Scope, before.ScopeValue, period,
				value.TokenLimit, value.KRWLimit, "limits admin", formatTime(now)); err != nil {
				return err
			}
		}
	}
	for _, q := range existing {
		if q.ID == keep {
			continue
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM quotas WHERE id = ?`), q.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLStore) writeRateOverride(ctx context.Context, tx *sql.Tx, before LimitTargetState, change LimitTargetChange, actor string, now time.Time) error {
	var rpm, tpm *int
	note := ""
	if o := before.RateOverride; o != nil {
		rpm, tpm, note = o.RPM, o.TPM, o.Note
	}
	apply := func(current *int, v *LimitRateValue) *int {
		if v == nil {
			return current
		}
		if v.Inherit {
			return nil
		}
		value := v.Value
		return &value
	}
	rpm, tpm = apply(rpm, change.RPM), apply(tpm, change.TPM)
	if change.Note != nil {
		note = *change.Note
	}
	if rpm == nil && tpm == nil {
		_, err := tx.ExecContext(ctx, s.bind(`DELETE FROM rate_limit_overrides WHERE scope = ? AND scope_value = ?`), before.Scope, before.ScopeValue)
		return err
	}
	nullable := func(v *int) any {
		if v == nil {
			return nil
		}
		return int64(*v)
	}
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO rate_limit_overrides (scope, scope_value, rpm, tpm, note, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(scope, scope_value) DO UPDATE SET
			rpm = excluded.rpm, tpm = excluded.tpm, note = excluded.note,
			updated_by = excluded.updated_by, updated_at = excluded.updated_at`),
		before.Scope, before.ScopeValue, nullable(rpm), nullable(tpm), note, actor, formatTime(now))
	return err
}

// LimitPageSort names the column a limit page is ordered by.
type LimitPageSort struct {
	Field string
	Desc  bool
}

// LimitUserQuery pages users for limit administration.
type LimitUserQuery struct {
	Search string
	// ScopeTeam is the caller's authority (a team admin's team); Team is a filter on top.
	ScopeTeam *string
	// ScopeNone is a caller whose authority covers no team: the page is empty.
	ScopeNone bool
	Team      *string
	IDs       []string
	Sort      LimitPageSort
	Limit     int
	Offset    int
	// MonthStartDay is the Seoul day the month began on; ThrottledSince bounds the 429 count.
	MonthStartDay  string
	ThrottledSince time.Time
}

// LimitUserRow is one user of a limit page with the totals the page sorts by.
type LimitUserRow struct {
	AuthAccount
	KeyCount  int64
	MonthCost float64
	Throttled int64
}

// LimitUserPage is one page of users.
type LimitUserPage struct {
	Rows   []LimitUserRow
	Total  int64
	Limit  int
	Offset int
}

const limitThrottledCode = "rate_limit_exceeded"

func validLimitText(value string, maximum int) bool {
	return validAuthAccountText(value, maximum) && utf8.RuneCountInString(value) <= 200
}

func limitSearchPattern(search string) string {
	return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(search) + "%"
}

func limitOrder(sort LimitPageSort, allowed map[string]string, fallback string) (string, error) {
	field := sort.Field
	if field == "" {
		field = fallback
	}
	expr, ok := allowed[field]
	if !ok {
		return "", ErrInvalidLimitQuery
	}
	direction := " ASC"
	if sort.Desc {
		direction = " DESC"
	}
	return expr + direction + ", id ASC", nil
}

// ListLimitUsers pages users with their key count, month-to-date spend from the day
// totals, throttled requests and spend ratio against their own monthly KRW quota, all
// computed in one statement so the page can be ordered by any of them. The exact usage
// of each quota is measured by the caller for the page's rows only.
func (s *SQLStore) ListLimitUsers(ctx context.Context, q LimitUserQuery) (LimitUserPage, error) {
	page := LimitUserPage{Rows: []LimitUserRow{}, Limit: q.Limit, Offset: q.Offset}
	if q.Limit < 1 || q.Limit > 100 || q.Offset < 0 || q.Offset > 1_000_000 || !validLimitText(q.Search, 800) || len(q.IDs) > 500 {
		return page, ErrInvalidLimitQuery
	}
	if q.ScopeNone {
		return page, nil
	}
	order, err := limitOrder(q.Sort, map[string]string{
		"email": "email", "name": "name", "team": "team_name", "keys": "key_count",
		"spend": "month_cost", "throttled": "throttled", "spend_ratio": "spend_ratio",
	}, "email")
	if err != nil {
		return page, err
	}
	where := []string{"1 = 1"}
	args := []any{}
	if q.ScopeTeam != nil {
		where = append(where, "team_id = ?")
		args = append(args, *q.ScopeTeam)
	}
	if q.Team != nil {
		if !validLimitText(*q.Team, 256) {
			return page, ErrInvalidLimitQuery
		}
		where = append(where, "team_id = ?")
		args = append(args, *q.Team)
	}
	if len(q.IDs) > 0 {
		where = append(where, "id IN ("+placeholders(len(q.IDs))+")")
		for _, id := range q.IDs {
			args = append(args, id)
		}
	}
	if q.Search != "" {
		pattern := limitSearchPattern(q.Search)
		matches := []string{}
		for _, field := range []string{"id", "email", "name", "team_id", "team_name"} {
			matches = append(matches, s.metadataLowerSQL(field)+" LIKE "+s.metadataLowerSQL("?")+" ESCAPE '!'")
			args = append(args, pattern)
		}
		where = append(where, "("+strings.Join(matches, " OR ")+")")
	}
	args = append(args, q.MonthStartDay, formatTime(q.ThrottledSince), limitThrottledCode, q.Limit, q.Offset)
	statement := `WITH accounts AS (
		SELECT u.id, u.email, COALESCE(u.name, '') AS name, u.role, u.status, u.created_at,
			COALESCE((SELECT m.team_id FROM user_team_memberships m WHERE m.user_id = u.id ORDER BY m.created_at ASC LIMIT 1), '') AS team_id
		FROM users u
	), named AS (
		SELECT a.*, COALESCE(t.name, '') AS team_name FROM accounts a LEFT JOIN teams t ON t.id = a.team_id
	), filtered AS (
		SELECT * FROM named WHERE ` + strings.Join(where, " AND ") + `
	), keyc AS (
		SELECT k.user_id, COUNT(*) AS n FROM api_keys k
		WHERE k.user_id IN (SELECT id FROM filtered) AND k.status <> 'revoked'
		GROUP BY k.user_id
	), spend AS (
		SELECT k.user_id, SUM(r.cost) AS cost FROM usage_rollup r JOIN api_keys k ON k.id = r.scope_value
		WHERE r.scope = 'api_key' AND r.day >= ? AND k.user_id IN (SELECT id FROM filtered)
		GROUP BY k.user_id
	), thr AS (
		SELECT k.user_id, COUNT(*) AS n FROM request_logs l JOIN api_keys k ON k.id = l.api_key_id
		WHERE l.created_at >= ? AND l.status_code = 429 AND l.error = ? AND k.user_id IN (SELECT id FROM filtered)
		GROUP BY k.user_id
	), lim AS (
		SELECT scope_value AS user_id, MIN(krw_limit) AS krw FROM quotas
		WHERE scope = 'user' AND period = 'monthly' AND enabled = 1 AND krw_limit > 0
		GROUP BY scope_value
	), rowsx AS (
		SELECT f.*, COALESCE(keyc.n, 0) AS key_count, COALESCE(spend.cost, 0) AS month_cost, COALESCE(thr.n, 0) AS throttled,
			CASE WHEN lim.krw > 0 THEN COALESCE(spend.cost, 0) / lim.krw ELSE -1.0 END AS spend_ratio
		FROM filtered f
		LEFT JOIN keyc ON keyc.user_id = f.id
		LEFT JOIN spend ON spend.user_id = f.id
		LEFT JOIN thr ON thr.user_id = f.id
		LEFT JOIN lim ON lim.user_id = f.id
	), page AS (
		SELECT * FROM rowsx ORDER BY ` + order + ` LIMIT ? OFFSET ?
	)
	SELECT c.total, p.id, p.email, p.name, p.role, p.status, p.team_id, p.team_name, p.created_at, p.key_count, p.month_cost, p.throttled
	FROM (SELECT COUNT(*) AS total FROM filtered) c LEFT JOIN page p ON 1 = 1
	ORDER BY ` + prefixOrder(order, "p.")
	rows, err := s.db.QueryContext(ctx, s.bind(statement), args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, email, name, role, status, teamID, teamName, createdAt sql.NullString
		var keys, throttled sql.NullInt64
		var cost sql.NullFloat64
		if err := rows.Scan(&page.Total, &id, &email, &name, &role, &status, &teamID, &teamName, &createdAt, &keys, &cost, &throttled); err != nil {
			return page, err
		}
		if !id.Valid {
			continue
		}
		page.Rows = append(page.Rows, LimitUserRow{
			AuthAccount: AuthAccount{ID: id.String, Email: email.String, Name: name.String, Role: role.String, Status: status.String,
				TeamID: teamID.String, TeamName: teamName.String, CreatedAt: parseOptionalTime(createdAt.String)},
			KeyCount: keys.Int64, MonthCost: cost.Float64, Throttled: throttled.Int64,
		})
	}
	return page, rows.Err()
}

// LimitKeyQuery pages API keys for limit administration. Revoked keys are left out:
// they cannot send a request, so they have nothing to limit.
type LimitKeyQuery struct {
	Search string
	// ScopeTeams are the identities of the caller's team (its id and name) when the caller
	// is a team admin; nil means every key.
	ScopeTeams []string
	Team       *string
	UserID     string
	IDs        []string
	Sort       LimitPageSort
	Limit      int
	Offset     int

	MonthStartDay  string
	ThrottledSince time.Time
}

// LimitKeyRow is one key of a limit page.
type LimitKeyRow struct {
	ID             string
	Name           string
	Owner          string
	Team           string
	UserID         string
	UserEmail      string
	UserName       string
	Status         string
	BudgetLimitKRW float64
	AllowedModels  []string
	DeniedModels   []string
	ExpiresAt      string
	CreatedAt      string
	MonthCost      float64
	Throttled      int64
}

// LimitKeyPage is one page of keys.
type LimitKeyPage struct {
	Rows   []LimitKeyRow
	Total  int64
	Limit  int
	Offset int
}

// ListLimitKeys pages keys like ListLimitUsers pages users.
func (s *SQLStore) ListLimitKeys(ctx context.Context, q LimitKeyQuery) (LimitKeyPage, error) {
	page := LimitKeyPage{Rows: []LimitKeyRow{}, Limit: q.Limit, Offset: q.Offset}
	if q.Limit < 1 || q.Limit > 100 || q.Offset < 0 || q.Offset > 1_000_000 || !validLimitText(q.Search, 800) ||
		len(q.IDs) > 500 || !validLimitText(q.UserID, 256) {
		return page, ErrInvalidLimitQuery
	}
	order, err := limitOrder(q.Sort, map[string]string{
		"name": "name", "owner": "user_email", "team": "team", "created_at": "created_at",
		"spend": "month_cost", "throttled": "throttled", "spend_ratio": "spend_ratio", "budget": "budget_limit_krw",
	}, "name")
	if err != nil {
		return page, err
	}
	where := []string{"k.status <> 'revoked'"}
	args := []any{}
	if q.ScopeTeams != nil {
		if len(q.ScopeTeams) == 0 {
			return page, nil
		}
		where = append(where, "k.team IN ("+placeholders(len(q.ScopeTeams))+")")
		for _, team := range q.ScopeTeams {
			args = append(args, team)
		}
	}
	if q.Team != nil {
		if !validLimitText(*q.Team, 256) {
			return page, ErrInvalidLimitQuery
		}
		where = append(where, "(k.team = ? OR k.team IN (SELECT name FROM teams WHERE id = ?) OR k.team IN (SELECT id FROM teams WHERE name = ?))")
		args = append(args, *q.Team, *q.Team, *q.Team)
	}
	if q.UserID != "" {
		where = append(where, "k.user_id = ?")
		args = append(args, q.UserID)
	}
	if len(q.IDs) > 0 {
		where = append(where, "k.id IN ("+placeholders(len(q.IDs))+")")
		for _, id := range q.IDs {
			args = append(args, id)
		}
	}
	if q.Search != "" {
		pattern := limitSearchPattern(q.Search)
		matches := []string{}
		for _, field := range []string{"k.id", "k.name", "COALESCE(k.owner, '')", "COALESCE(k.team, '')", "COALESCE(u.email, '')", "COALESCE(u.name, '')"} {
			matches = append(matches, s.metadataLowerSQL(field)+" LIKE "+s.metadataLowerSQL("?")+" ESCAPE '!'")
			args = append(args, pattern)
		}
		where = append(where, "("+strings.Join(matches, " OR ")+")")
	}
	args = append(args, q.MonthStartDay, formatTime(q.ThrottledSince), limitThrottledCode, q.Limit, q.Offset)
	statement := `WITH filtered AS (
		SELECT k.id, k.name, COALESCE(k.owner, '') AS owner, COALESCE(k.team, '') AS team, COALESCE(k.user_id, '') AS user_id,
			COALESCE(u.email, '') AS user_email, COALESCE(u.name, '') AS user_name, k.status,
			COALESCE(k.budget_limit_krw, 0) AS budget_limit_krw, COALESCE(k.allowed_models, '') AS allowed_models,
			COALESCE(k.denied_models, '') AS denied_models, COALESCE(k.expires_at, '') AS expires_at, k.created_at
		FROM api_keys k LEFT JOIN users u ON u.id = k.user_id
		WHERE ` + strings.Join(where, " AND ") + `
	), spend AS (
		SELECT r.scope_value AS key_id, SUM(r.cost) AS cost FROM usage_rollup r
		WHERE r.scope = 'api_key' AND r.day >= ? AND r.scope_value IN (SELECT id FROM filtered)
		GROUP BY r.scope_value
	), thr AS (
		SELECT l.api_key_id AS key_id, COUNT(*) AS n FROM request_logs l
		WHERE l.created_at >= ? AND l.status_code = 429 AND l.error = ? AND l.api_key_id IN (SELECT id FROM filtered)
		GROUP BY l.api_key_id
	), lim AS (
		SELECT scope_value AS key_id, MIN(krw_limit) AS krw FROM quotas
		WHERE scope = 'api_key' AND period = 'monthly' AND enabled = 1 AND krw_limit > 0
		GROUP BY scope_value
	), rowsx AS (
		SELECT f.*, COALESCE(spend.cost, 0) AS month_cost, COALESCE(thr.n, 0) AS throttled,
			CASE WHEN lim.krw > 0 THEN COALESCE(spend.cost, 0) / lim.krw ELSE -1.0 END AS spend_ratio
		FROM filtered f
		LEFT JOIN spend ON spend.key_id = f.id
		LEFT JOIN thr ON thr.key_id = f.id
		LEFT JOIN lim ON lim.key_id = f.id
	), page AS (
		SELECT * FROM rowsx ORDER BY ` + order + ` LIMIT ? OFFSET ?
	)
	SELECT c.total, p.id, p.name, p.owner, p.team, p.user_id, p.user_email, p.user_name, p.status, p.budget_limit_krw,
		p.allowed_models, p.denied_models, p.expires_at, p.created_at, p.month_cost, p.throttled
	FROM (SELECT COUNT(*) AS total FROM filtered) c LEFT JOIN page p ON 1 = 1
	ORDER BY ` + prefixOrder(order, "p.")
	rows, err := s.db.QueryContext(ctx, s.bind(statement), args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, owner, team, userID, email, userName, status, allowed, denied, expires, created sql.NullString
		var budget, cost sql.NullFloat64
		var throttled sql.NullInt64
		if err := rows.Scan(&page.Total, &id, &name, &owner, &team, &userID, &email, &userName, &status, &budget,
			&allowed, &denied, &expires, &created, &cost, &throttled); err != nil {
			return page, err
		}
		if !id.Valid {
			continue
		}
		page.Rows = append(page.Rows, LimitKeyRow{
			ID: id.String, Name: name.String, Owner: owner.String, Team: team.String, UserID: userID.String,
			UserEmail: email.String, UserName: userName.String, Status: status.String, BudgetLimitKRW: budget.Float64,
			AllowedModels: decodeStringList(allowed.String), DeniedModels: decodeStringList(denied.String),
			ExpiresAt: expires.String, CreatedAt: created.String, MonthCost: cost.Float64, Throttled: throttled.Int64,
		})
	}
	return page, rows.Err()
}

// prefixOrder qualifies the columns of an ORDER BY built by limitOrder.
func prefixOrder(order, prefix string) string {
	parts := strings.Split(order, ", ")
	for i, part := range parts {
		parts[i] = prefix + part
	}
	return strings.Join(parts, ", ")
}

// CountUsersWithoutRateOverride counts users that inherit the global rate limit: those
// with no override row of their own.
func (s *SQLStore) CountUsersWithoutRateOverride(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM users u
		WHERE NOT EXISTS (SELECT 1 FROM rate_limit_overrides o WHERE o.scope = 'user' AND o.scope_value = u.id)`)).Scan(&n)
	return n, err
}

// LimitUserKey is one key of a user, as limit administration lists it.
type LimitUserKey struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Team   string `json:"team"`
	UserID string `json:"user_id"`
	Status string `json:"status"`
}

// LimitKeysOfUsers returns the keys (revoked ones left out) of each of the given users.
func (s *SQLStore) LimitKeysOfUsers(ctx context.Context, userIDs []string) (map[string][]LimitUserKey, error) {
	out := map[string][]LimitUserKey{}
	if len(userIDs) == 0 {
		return out, nil
	}
	if len(userIDs) > 500 {
		return nil, ErrInvalidLimitQuery
	}
	args := make([]any, 0, len(userIDs))
	for _, id := range userIDs {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT id, name, COALESCE(team, ''), COALESCE(user_id, ''), status FROM api_keys
		WHERE user_id IN (`+placeholders(len(userIDs))+`) AND status <> 'revoked' ORDER BY name, id`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k LimitUserKey
		if err := rows.Scan(&k.ID, &k.Name, &k.Team, &k.UserID, &k.Status); err != nil {
			return nil, err
		}
		out[k.UserID] = append(out[k.UserID], k)
	}
	return out, rows.Err()
}
