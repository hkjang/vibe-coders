package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// Issue routes recorded in api_keys.created_via. Values are part of the public
// API contract; add new ones only together with the console labels.
const (
	APIKeyIssuedAdminConsole  = "admin_console"
	APIKeyIssuedSelfService   = "self_service"
	APIKeyIssuedRotation      = "rotation"
	APIKeyIssuedServiceAcct   = "service_account"
	APIKeyIssuedEnvironment   = "environment"
	APIKeyIssuedAPI           = "api"
	APIKeyIssuedExternal      = "external"
	APIKeyIssuedUnknown       = "unknown"
	apiKeyIssuerFieldMaxRunes = 256
	// apiKeyIssuerBackfillChunk is how many pending key ids one evidence query names.
	apiKeyIssuerBackfillChunk = 500
	// APIKeyIssuerAdminUnknownLabel names an administrator whose account was not
	// recorded, which is all an upgraded database can say about earlier admin keys.
	APIKeyIssuerAdminUnknownLabel = "관리자 (발급 계정 기록 없음)"
)

// APIKeyIssuer is who issued a key and through which route. By is a user ID when
// a person issued it, otherwise a fixed marker (for example "environment").
// Label is the display name captured at issue time, kept after renames.
type APIKeyIssuer struct {
	By    string
	Label string
	Via   string
}

// apiKeyIssuerUserLabelSQL renders a users row as "name (email)", or the email
// alone, matching APIKeyIssuerUserLabel. Both dialects support ||.
const apiKeyIssuerUserLabelSQL = `CASE WHEN COALESCE(users.name, '') <> '' AND users.name <> users.email THEN users.name || ' (' || users.email || ')' ELSE users.email END`

// APIKeyIssuerUserLabel is the issuer label for a gateway user account.
func APIKeyIssuerUserLabel(user AuthUser) string {
	name, email := strings.TrimSpace(user.Name), strings.TrimSpace(user.Email)
	if name != "" && name != email {
		if email == "" {
			return name
		}
		return name + " (" + email + ")"
	}
	return email
}

func validAPIKeyIssueRoute(via string) bool {
	switch via {
	case APIKeyIssuedAdminConsole, APIKeyIssuedSelfService, APIKeyIssuedRotation, APIKeyIssuedServiceAcct,
		APIKeyIssuedEnvironment, APIKeyIssuedAPI, APIKeyIssuedExternal, APIKeyIssuedUnknown:
		return true
	}
	return false
}

func boundIssuerField(value string) string {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) <= apiKeyIssuerFieldMaxRunes {
		return value
	}
	return string([]rune(value)[:apiKeyIssuerFieldMaxRunes])
}

func normalizeAPIKeyIssuer(issuer APIKeyIssuer) APIKeyIssuer {
	issuer.By = boundIssuerField(issuer.By)
	issuer.Label = boundIssuerField(issuer.Label)
	if !validAPIKeyIssueRoute(issuer.Via) {
		issuer.Via = APIKeyIssuedUnknown
	}
	return issuer
}

// ClaimAPIKeyIssuer records the issuer of an existing key only while it has none
// (NULL, empty or unknown). Used for configuration keys inserted by older
// versions, which the audit-based backfill cannot attribute.
func (s *SQLStore) ClaimAPIKeyIssuer(ctx context.Context, id string, issuer APIKeyIssuer) error {
	issuer = normalizeAPIKeyIssuer(issuer)
	_, err := s.db.ExecContext(ctx, s.bind(`UPDATE api_keys SET created_by = ?, created_by_label = ?, created_via = ?
		WHERE id = ? AND COALESCE(created_via, '') IN ('', ?)`), issuer.By, issuer.Label, issuer.Via, id, APIKeyIssuedUnknown)
	return err
}

type apiKeyIssuerCandidate struct {
	id, userID, serviceAccountID, role, status string
}

type apiKeyCreatedEvidence struct {
	actor, detail string
}

// backfillAPIKeyIssuers classifies keys written before issuer columns existed.
// It runs once: every pending row (created_via IS NULL) receives a value, at
// worst "unknown", and later inserts always set one. Evidence, strongest first:
// rotation lineage (the store only lets the owning user rotate), the
// api_key_created auth event actor, then any admin create record. Audit rows
// removed by retention cannot be recovered, so such keys read as unknown.
func (s *SQLStore) backfillAPIKeyIssuers(ctx context.Context) error {
	var pending int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_keys WHERE created_via IS NULL`).Scan(&pending); err != nil {
		return err
	}
	if pending == 0 {
		return nil
	}
	candidates, err := s.apiKeyIssuerCandidates(ctx)
	if err != nil {
		return err
	}
	// Evidence is looked up by the ids of the pending keys, a bounded chunk at a time,
	// so it is found however many audit rows of other keys a large database holds.
	rotated := map[string]bool{}
	created := map[string]apiKeyCreatedEvidence{}
	pendingIDs := make(map[string]bool, len(candidates))
	for start := 0; start < len(candidates); start += apiKeyIssuerBackfillChunk {
		chunk := candidates[start:min(start+apiKeyIssuerBackfillChunk, len(candidates))]
		ids := make([]any, 0, len(chunk))
		for _, candidate := range chunk {
			pendingIDs[candidate.id] = true
			ids = append(ids, candidate.id)
		}
		in := placeholders(len(ids))
		if err := s.scanStrings(ctx, `SELECT new_key_id FROM api_key_rotations WHERE new_key_id IN (`+in+`)`, ids, func(values []string) {
			rotated[values[0]] = true
		}, 1); err != nil {
			return err
		}
		// The earliest api_key_created event of a key is its creation.
		if err := s.scanStrings(ctx, `SELECT COALESCE(api_key_id, ''), COALESCE(actor_user_id, ''), COALESCE(detail, '')
			FROM audit_events WHERE event_type = ? AND api_key_id IN (`+in+`) ORDER BY created_at, id`, append([]any{"api_key_created"}, ids...), func(values []string) {
			if _, seen := created[values[0]]; !seen {
				created[values[0]] = apiKeyCreatedEvidence{actor: values[1], detail: values[2]}
			}
		}, 3); err != nil {
			return err
		}
	}
	// An admin create record names its key only inside after_value (JSON), which no
	// index reaches, so those rows are read in one complete pass, matched against the
	// pending ids.
	adminCreated := map[string]bool{}
	if err := s.scanStrings(ctx, `SELECT COALESCE(after_value, '') FROM admin_audit_logs WHERE action = ?`,
		[]any{"api_key.upsert"}, func(values []string) {
			var after struct {
				ID string `json:"id"`
			}
			if json.Unmarshal([]byte(values[0]), &after) == nil && pendingIDs[after.ID] {
				adminCreated[after.ID] = true
			}
		}, 1); err != nil {
		return err
	}
	labels := map[string]string{}
	userLabel := func(id string) (string, error) {
		if id == "" {
			return "", nil
		}
		if label, ok := labels[id]; ok {
			return label, nil
		}
		user, found, err := s.AuthUserByID(ctx, id)
		if err != nil {
			return "", err
		}
		label := ""
		if found {
			label = APIKeyIssuerUserLabel(user)
		}
		labels[id] = label
		return label, nil
	}
	// Resolve every label before opening the write transaction: SQLite pools may
	// hold a single connection, which the transaction would already occupy.
	issuers := make([]APIKeyIssuer, len(candidates))
	for i, candidate := range candidates {
		issuer := APIKeyIssuer{Via: APIKeyIssuedUnknown}
		evidence, hasEvent := created[candidate.id]
		serviceAccount := candidate.serviceAccountID != "" || candidate.role == "service_account"
		switch {
		case rotated[candidate.id]:
			issuer.Via, issuer.By = APIKeyIssuedRotation, candidate.userID
			if issuer.By == "" {
				issuer.By = evidence.actor
			}
		case hasEvent && evidence.actor != "":
			issuer.By = evidence.actor
			switch {
			case strings.HasPrefix(evidence.detail, "{"):
				issuer.Via = APIKeyIssuedRotation
			case strings.HasPrefix(evidence.detail, "self-service:") || evidence.actor == candidate.userID:
				issuer.Via = APIKeyIssuedSelfService
			default:
				issuer.Via = APIKeyIssuedAdminConsole
			}
		case hasEvent || adminCreated[candidate.id]:
			// Earlier versions recorded admin creations without the acting account.
			issuer.Via, issuer.Label = APIKeyIssuedAdminConsole, APIKeyIssuerAdminUnknownLabel
			if serviceAccount {
				issuer.Via = APIKeyIssuedServiceAcct
			}
		case candidate.status == "external":
			issuer.Via = APIKeyIssuedExternal
		}
		if issuer.Label == "" && issuer.By != "" {
			if issuer.Label, err = userLabel(issuer.By); err != nil {
				return err
			}
		}
		issuers[i] = normalizeAPIKeyIssuer(issuer)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, candidate := range candidates {
		issuer := issuers[i]
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE api_keys SET created_by = ?, created_by_label = ?, created_via = ?
			WHERE id = ? AND created_via IS NULL`), issuer.By, issuer.Label, issuer.Via, candidate.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLStore) apiKeyIssuerCandidates(ctx context.Context) ([]apiKeyIssuerCandidate, error) {
	var candidates []apiKeyIssuerCandidate
	err := s.scanStrings(ctx, `SELECT id, COALESCE(user_id, ''), COALESCE(service_account_id, ''), COALESCE(role, ''), COALESCE(status, '')
		FROM api_keys WHERE created_via IS NULL ORDER BY id`, nil, func(values []string) {
		candidates = append(candidates, apiKeyIssuerCandidate{id: values[0], userID: values[1], serviceAccountID: values[2], role: values[3], status: values[4]})
	}, 5)
	return candidates, err
}

// scanStrings reads rows of n text columns and hands each row to visit.
func (s *SQLStore) scanStrings(ctx context.Context, query string, args []any, visit func([]string), n int) error {
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	values := make([]sql.NullString, n)
	targets := make([]any, n)
	for i := range values {
		targets[i] = &values[i]
	}
	out := make([]string, n)
	for rows.Next() {
		if err := rows.Scan(targets...); err != nil {
			return err
		}
		for i, value := range values {
			out[i] = value.String
		}
		visit(out)
	}
	return rows.Err()
}
