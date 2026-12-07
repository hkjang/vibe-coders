package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ITSM SR (service request) records (docs/ADMIN_GUIDE.md, "ITSM SR 연동").
//
// An API key may be issued under an ITSM service request. The proxy decides whether
// one is required and checks it against the ITSM; the store keeps what was decided
// on the key row (sr_number, sr_status, sr_checked_at, sr_detail) and the
// administrator's policy in the single-row itsm_sr_config table.

// SR statuses recorded on a key. Values are part of the public API.
const (
	APIKeySRVerified         = "verified"
	APIKeySRNotVerified      = "not_verified"
	APIKeySRCheckUnavailable = "check_unavailable"
)

var (
	// ErrSRInUse means another active key already carries the SR and the policy
	// allows one active key per SR.
	ErrSRInUse = errors.New("ITSM SR already backs an active key")
	// ErrITSMSRConfigConflict means the policy changed after the caller read it.
	ErrITSMSRConfigConflict = errors.New("ITSM SR config changed concurrently")
)

// APIKeySRField is one ITSM return value recorded on a key.
type APIKeySRField struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// APIKeySRApplied is what an SR's return values changed on the key. A nil or empty
// member was not set by the SR.
type APIKeySRApplied struct {
	RPM           *int     `json:"rpm,omitempty"`
	TPM           *int     `json:"tpm,omitempty"`
	DailyTokens   *int64   `json:"daily_tokens,omitempty"`
	MonthlyTokens *int64   `json:"monthly_tokens,omitempty"`
	DailyKRW      *float64 `json:"daily_krw,omitempty"`
	MonthlyKRW    *float64 `json:"monthly_krw,omitempty"`
	BudgetKRW     *float64 `json:"budget_krw,omitempty"`
	Scopes        []string `json:"scopes,omitempty"`
	AllowedModels []string `json:"allowed_models,omitempty"`
	ExpiresAt     string   `json:"expires_at,omitempty"`
}

// Empty reports whether the SR applied nothing.
func (a APIKeySRApplied) Empty() bool {
	return a.RPM == nil && a.TPM == nil && a.DailyTokens == nil && a.MonthlyTokens == nil && a.DailyKRW == nil &&
		a.MonthlyKRW == nil && a.BudgetKRW == nil && len(a.Scopes) == 0 && len(a.AllowedModels) == 0 && a.ExpiresAt == ""
}

// APIKeySR is the SR a key was issued under. A zero value means none.
type APIKeySR struct {
	Number    string
	Status    string
	CheckedAt time.Time
	Fields    []APIKeySRField
	Applied   APIKeySRApplied
}

type apiKeySRDetail struct {
	Fields  []APIKeySRField  `json:"fields,omitempty"`
	Applied *APIKeySRApplied `json:"applied,omitempty"`
}

const (
	apiKeySRNumberMaxRunes = 64
	apiKeySRFieldMaxRunes  = 512
	apiKeySRMaxFields      = 20
)

func encodeAPIKeySR(sr APIKeySR) (number, status, checkedAt, detail string) {
	number = clipRunes(strings.TrimSpace(sr.Number), apiKeySRNumberMaxRunes)
	if number == "" {
		return "", "", "", ""
	}
	d := apiKeySRDetail{}
	for i, f := range sr.Fields {
		if i == apiKeySRMaxFields {
			break
		}
		d.Fields = append(d.Fields, APIKeySRField{Key: clipRunes(f.Key, 64), Label: clipRunes(f.Label, 64), Value: clipRunes(f.Value, apiKeySRFieldMaxRunes)})
	}
	if !sr.Applied.Empty() {
		applied := sr.Applied
		d.Applied = &applied
	}
	if len(d.Fields) > 0 || d.Applied != nil {
		if b, err := json.Marshal(d); err == nil {
			detail = string(b)
		}
	}
	return number, sr.Status, formatOptionalTime(sr.CheckedAt), detail
}

func decodeAPIKeySRDetail(raw string) ([]APIKeySRField, *APIKeySRApplied) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var d apiKeySRDetail
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return nil, nil
	}
	if d.Applied != nil && d.Applied.Empty() {
		d.Applied = nil
	}
	return d.Fields, d.Applied
}

func clipRunes(value string, max int) string {
	if r := []rune(value); len(r) > max {
		return string(r[:max])
	}
	return value
}

// IssueAPIKeyOptions is what IssueAPIKey does besides writing the key row.
type IssueAPIKeyOptions struct {
	// UniqueActiveSR refuses the key with ErrSRInUse when another active, unexpired
	// key already carries key.SR.Number.
	UniqueActiveSR bool
	// Limits, when set, is applied to the new key (scope api_key) in the same
	// transaction, so a key never exists without the limits its SR asked for.
	Limits *LimitTargetChange
	// Actor names who applied Limits in the rate override row.
	Actor string
	// NewQuotaID names quota rows Limits creates.
	NewQuotaID func() string
}

// IssueAPIKey writes a newly issued key together with the limits its ITSM SR asked
// for, in one transaction. Without options it is UpsertAPIKey.
func (s *SQLStore) IssueAPIKey(ctx context.Context, key APIKeyRecord, opts IssueAPIKeyOptions) error {
	number := strings.TrimSpace(key.SR.Number)
	if (!opts.UniqueActiveSR || number == "") && opts.Limits == nil {
		return s.UpsertAPIKey(ctx, key)
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s.dialect == "postgres" {
		// Serialise issues of one SR across instances so two concurrent requests
		// cannot both see it unused.
		_, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "vibe.itsm_sr:"+number)
	} else {
		// Take SQLite's write lock before reading, for the same reason.
		_, err = tx.ExecContext(ctx, `UPDATE api_keys SET id = id WHERE 0 = 1`)
	}
	if err != nil {
		return err
	}
	if opts.UniqueActiveSR && number != "" {
		inUse, err := s.activeKeyCarriesSR(ctx, tx, number, key.ID, time.Now().UTC())
		if err != nil {
			return err
		}
		if inUse {
			return ErrSRInUse
		}
	}
	if err := s.upsertAPIKey(ctx, tx, key); err != nil {
		return err
	}
	touchedQuotas := false
	if change := opts.Limits; change != nil {
		change.Scope, change.ScopeValue = "api_key", key.ID
		before, err := s.readLimitTarget(ctx, tx, change.Scope, change.ScopeValue)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		newQuotaID := opts.NewQuotaID
		if newQuotaID == nil {
			newQuotaID = func() string { return fmt.Sprintf("quota_sr_%d", now.UnixNano()) }
		}
		// A key that already exists (a re-registration) keeps whatever is stricter:
		// the SR's value or the key's own limit, per dimension.
		for _, period := range []struct {
			name  string
			value *LimitQuotaValue
		}{{"daily", change.Daily}, {"monthly", change.Monthly}} {
			if period.value == nil {
				continue
			}
			merged := tighterQuota(before.Quotas, period.name, *period.value)
			touchedQuotas = true
			if err := s.writeLimitQuota(ctx, tx, before, period.name, merged, now, newQuotaID); err != nil {
				return err
			}
		}
		if o := before.RateOverride; o != nil {
			change.RPM = tighterRate(o.RPM, change.RPM)
			change.TPM = tighterRate(o.TPM, change.TPM)
		}
		if change.RPM != nil || change.TPM != nil || change.Note != nil {
			if err := s.writeRateOverride(ctx, tx, before, *change, opts.Actor, now); err != nil {
				return err
			}
		}
	}
	if err := commitAPIKeyTransaction(ctx, conn, tx); err != nil {
		return err
	}
	if touchedQuotas {
		s.quotas.invalidate()
	}
	return nil
}

// ActiveKeyCarriesSR reports whether an active, unexpired key other than exceptID
// carries the SR number.
func (s *SQLStore) ActiveKeyCarriesSR(ctx context.Context, number, exceptID string) (bool, error) {
	return s.activeKeyCarriesSR(ctx, s.db, strings.TrimSpace(number), exceptID, time.Now().UTC())
}

func (s *SQLStore) activeKeyCarriesSR(ctx context.Context, q limitQueryer, number, exceptID string, now time.Time) (bool, error) {
	if number == "" {
		return false, nil
	}
	rows, err := q.QueryContext(ctx, s.bind(`SELECT COALESCE(expires_at, '') FROM api_keys
		WHERE UPPER(sr_number) = UPPER(?) AND id <> ? AND status = 'active' AND COALESCE(revoked_at, '') = ''`), number, exceptID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var expires string
		if err := rows.Scan(&expires); err != nil {
			return false, err
		}
		if at := parseOptionalTime(expires); at.IsZero() || at.After(now) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// ITSMSRConfigRecord is the stored ITSM SR policy. ConfigJSON is owned by the proxy;
// AuthKeyEnc is the check URL credential sealed with the gateway cipher.
type ITSMSRConfigRecord struct {
	ConfigJSON string
	AuthKeyEnc string
	// AuthKeyHost is the scheme://host the credential was entered for; the proxy
	// sends the credential nowhere else.
	AuthKeyHost string
	Version     int
	UpdatedBy   string
	UpdatedAt   string
}

// GetITSMSRConfig reads the policy; found is false until an administrator saves one.
func (s *SQLStore) GetITSMSRConfig(ctx context.Context) (ITSMSRConfigRecord, bool, error) {
	var rec ITSMSRConfigRecord
	err := s.db.QueryRowContext(ctx, `SELECT config_json, auth_key_enc, auth_key_host, version, updated_by, updated_at FROM itsm_sr_config WHERE id = 1`).
		Scan(&rec.ConfigJSON, &rec.AuthKeyEnc, &rec.AuthKeyHost, &rec.Version, &rec.UpdatedBy, &rec.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ITSMSRConfigRecord{}, false, nil
	}
	if err != nil {
		return ITSMSRConfigRecord{}, false, err
	}
	return rec, true, nil
}

// SaveITSMSRConfig replaces the policy when the stored version still equals
// expectedVersion (0 before the first save) and records audit with it. It returns the
// saved record with its new version.
func (s *SQLStore) SaveITSMSRConfig(ctx context.Context, rec ITSMSRConfigRecord, expectedVersion int, audit *AdminAuditLog) (ITSMSRConfigRecord, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ITSMSRConfigRecord{}, err
	}
	defer tx.Rollback()
	current := 0
	if s.dialect == "postgres" {
		_, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "vibe.itsm_sr.config")
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE itsm_sr_config SET version = version WHERE 0 = 1`)
	}
	if err != nil {
		return ITSMSRConfigRecord{}, err
	}
	err = tx.QueryRowContext(ctx, `SELECT version FROM itsm_sr_config WHERE id = 1`).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ITSMSRConfigRecord{}, err
	}
	if current != expectedVersion {
		return ITSMSRConfigRecord{}, ErrITSMSRConfigConflict
	}
	rec.Version = current + 1
	rec.UpdatedAt = formatTime(time.Now().UTC())
	if current == 0 {
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO itsm_sr_config (id, config_json, auth_key_enc, auth_key_host, version, updated_by, updated_at)
			VALUES (1, ?, ?, ?, ?, ?, ?)`), rec.ConfigJSON, rec.AuthKeyEnc, rec.AuthKeyHost, rec.Version, rec.UpdatedBy, rec.UpdatedAt)
	} else {
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE itsm_sr_config SET config_json = ?, auth_key_enc = ?, auth_key_host = ?, version = ?, updated_by = ?, updated_at = ?
			WHERE id = 1`), rec.ConfigJSON, rec.AuthKeyEnc, rec.AuthKeyHost, rec.Version, rec.UpdatedBy, rec.UpdatedAt)
	}
	if err != nil {
		return ITSMSRConfigRecord{}, err
	}
	if audit != nil {
		if err := s.insertAdminAudit(ctx, tx, *audit); err != nil {
			return ITSMSRConfigRecord{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ITSMSRConfigRecord{}, err
	}
	return rec, nil
}

// tighterQuota merges an SR quota with the key's existing one for the period: each
// dimension keeps the smaller positive limit, and a dimension the SR does not set
// keeps the existing limit.
func tighterQuota(existing []QuotaPublic, period string, sr LimitQuotaValue) LimitQuotaValue {
	for _, q := range existing {
		if q.Period != period || !q.Enabled {
			continue
		}
		if q.TokenLimit > 0 && (sr.TokenLimit <= 0 || q.TokenLimit < sr.TokenLimit) {
			sr.TokenLimit = q.TokenLimit
		}
		if q.KRWLimit > 0 && (sr.KRWLimit <= 0 || q.KRWLimit < sr.KRWLimit) {
			sr.KRWLimit = q.KRWLimit
		}
		break
	}
	return sr
}

// tighterRate keeps the key's own limit when it is stricter than the SR's. A nil SR
// value leaves the dimension as it is; an existing 0 means unlimited.
func tighterRate(existing *int, sr *LimitRateValue) *LimitRateValue {
	if sr == nil || sr.Inherit || existing == nil || *existing <= 0 {
		return sr
	}
	if *existing < sr.Value {
		return &LimitRateValue{Value: *existing}
	}
	return sr
}

// APIKeySRSummary is the SR a stored key carries.
type APIKeySRSummary struct {
	Number  string
	Status  string
	Applied *APIKeySRApplied
}

// GetAPIKeySR reads the SR of one key; found is false when the key does not exist.
func (s *SQLStore) GetAPIKeySR(ctx context.Context, id string) (APIKeySRSummary, bool, error) {
	var number, status, detail string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT COALESCE(sr_number, ''), COALESCE(sr_status, ''), COALESCE(sr_detail, '') FROM api_keys WHERE id = ?`), id).
		Scan(&number, &status, &detail)
	if errors.Is(err, sql.ErrNoRows) {
		return APIKeySRSummary{}, false, nil
	}
	if err != nil {
		return APIKeySRSummary{}, false, err
	}
	_, applied := decodeAPIKeySRDetail(detail)
	return APIKeySRSummary{Number: number, Status: status, Applied: applied}, true, nil
}
