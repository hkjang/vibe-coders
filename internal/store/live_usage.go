package store

import (
	"context"
	"errors"
	"strings"
)

// Live usage: requests and tokens per API key in ten-second buckets, written by each
// gateway instance in the background (proxy/live_usage.go) so that an administrator can
// see who is using the gateway right now.
//
// The table is a short-lived buffer, not a ledger: request_logs and usage_rollup stay
// the record of what was used. A bucket a slow database could not take is dropped and
// counted, never retried into the request path.
//
// Every row belongs to one instance (instance_id leads the primary key), and only that
// instance's single flusher writes it. Writers of different instances therefore never
// touch the same row, so they cannot block or deadlock one another; readers sum across
// instances.

// LiveUsageBucketSeconds is the width of one bucket.
const LiveUsageBucketSeconds = 10

// LiveUsageRetentionSeconds is how long buckets are kept. The longest window the
// screen offers is one hour; the margin covers clock skew between instances.
const LiveUsageRetentionSeconds = 2 * 60 * 60

// LiveUsageBucket is one key's traffic on one instance in one bucket.
type LiveUsageBucket struct {
	APIKeyID         string
	Requests         int64
	Tokens           int64
	PromptTokens     int64
	CompletionTokens int64
	Errors           int64
	Throttled        int64
}

// LiveUsageKeyTotal is one key's traffic over a window, summed across instances.
type LiveUsageKeyTotal struct {
	APIKeyID         string
	Requests         int64
	Tokens           int64
	PromptTokens     int64
	CompletionTokens int64
	Errors           int64
	Throttled        int64
	// LastBucket is the start (Unix seconds) of the key's latest bucket in the window.
	LastBucket int64
}

// LiveUsageWindow is what the live screen reads for one window.
type LiveUsageWindow struct {
	Keys []LiveUsageKeyTotal
	// Instances is how many instances wrote a bucket in the window, and LatestBucket the
	// start of the newest bucket any of them wrote (0 when none did).
	Instances    int
	LatestBucket int64
}

// liveUsageRowArgs is the number of values one bucket row binds.
const liveUsageRowArgs = 9

// InsertLiveUsageBuckets writes one instance's buckets. A bucket written twice (an
// instance restarted inside one bucket under the same identity) adds to the first.
func (s *SQLStore) InsertLiveUsageBuckets(ctx context.Context, instanceID string, bucketStart int64, rows []LiveUsageBucket) error {
	if len(rows) == 0 {
		return nil
	}
	if instanceID == "" {
		return errors.New("live usage: instance id required")
	}
	perStatement := batchParamLimit / liveUsageRowArgs
	for start := 0; start < len(rows); start += perStatement {
		end := min(start+perStatement, len(rows))
		values := make([]string, 0, end-start)
		args := make([]any, 0, (end-start)*liveUsageRowArgs)
		for _, row := range rows[start:end] {
			values = append(values, "(?, ?, ?, ?, ?, ?, ?, ?, ?)")
			args = append(args, instanceID, bucketStart, row.APIKeyID, row.Requests, row.Tokens,
				row.PromptTokens, row.CompletionTokens, row.Errors, row.Throttled)
		}
		query := `INSERT INTO live_usage_buckets
			(instance_id, bucket_start, api_key_id, requests, tokens, prompt_tokens, completion_tokens, errors, throttled)
			VALUES ` + strings.Join(values, ", ") + `
			ON CONFLICT(instance_id, bucket_start, api_key_id) DO UPDATE SET
				requests = live_usage_buckets.requests + excluded.requests,
				tokens = live_usage_buckets.tokens + excluded.tokens,
				prompt_tokens = live_usage_buckets.prompt_tokens + excluded.prompt_tokens,
				completion_tokens = live_usage_buckets.completion_tokens + excluded.completion_tokens,
				errors = live_usage_buckets.errors + excluded.errors,
				throttled = live_usage_buckets.throttled + excluded.throttled`
		if _, err := s.db.ExecContext(ctx, s.bind(query), args...); err != nil {
			return err
		}
	}
	return nil
}

// PruneLiveUsageBuckets deletes one instance's buckets older than before (Unix seconds).
// Each instance prunes only its own rows, so pruning never waits on another instance's
// writes; the rows of an instance that is gone are pruned by whichever instance sees
// them next, through the second, all-instance statement run less often.
func (s *SQLStore) PruneLiveUsageBuckets(ctx context.Context, instanceID string, before int64, allInstances bool) (int64, error) {
	query := `DELETE FROM live_usage_buckets WHERE instance_id = ? AND bucket_start < ?`
	args := []any{instanceID, before}
	if allInstances {
		query = `DELETE FROM live_usage_buckets WHERE bucket_start < ?`
		args = []any{before}
	}
	result, err := s.db.ExecContext(ctx, s.bind(query), args...)
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	return n, nil
}

// LiveUsage sums every instance's buckets in [since, until) per key. scopeTeams, when
// not nil, keeps only keys whose team is one of them (a team admin's view); a key the
// gateway does not know (anonymous, passthrough) has no team and is then left out.
func (s *SQLStore) LiveUsage(ctx context.Context, since, until int64, scopeTeams []string) (LiveUsageWindow, error) {
	out := LiveUsageWindow{Keys: []LiveUsageKeyTotal{}}
	if scopeTeams != nil && len(scopeTeams) == 0 {
		return out, nil
	}
	from := ` FROM live_usage_buckets b`
	where := ` WHERE b.bucket_start >= ? AND b.bucket_start < ?`
	args := []any{since, until}
	if scopeTeams != nil {
		from += ` JOIN api_keys k ON k.id = b.api_key_id`
		where += ` AND COALESCE(k.team, '') IN (` + placeholders(len(scopeTeams)) + `)`
		for _, team := range scopeTeams {
			args = append(args, team)
		}
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT b.api_key_id,
			SUM(b.requests), SUM(b.tokens), SUM(b.prompt_tokens), SUM(b.completion_tokens),
			SUM(b.errors), SUM(b.throttled), MAX(b.bucket_start)`+from+where+`
		GROUP BY b.api_key_id`), args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var k LiveUsageKeyTotal
		if err := rows.Scan(&k.APIKeyID, &k.Requests, &k.Tokens, &k.PromptTokens, &k.CompletionTokens,
			&k.Errors, &k.Throttled, &k.LastBucket); err != nil {
			return out, err
		}
		out.Keys = append(out.Keys, k)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	// Instances are counted over all keys, team scope or not: it describes the gateway,
	// not the caller's slice of it.
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(DISTINCT instance_id), COALESCE(MAX(bucket_start), 0)
		FROM live_usage_buckets WHERE bucket_start >= ? AND bucket_start < ?`), since, until).Scan(&out.Instances, &out.LatestBucket); err != nil {
		return out, err
	}
	return out, nil
}

// LiveUsageKeys loads the public catalog rows (with revision) of the given keys, inside
// the team boundary when scopeTeams is not nil. Unknown ids are left out.
func (s *SQLStore) LiveUsageKeys(ctx context.Context, ids []string, scopeTeams []string) ([]APIKeyPublic, error) {
	if len(ids) == 0 || (scopeTeams != nil && len(scopeTeams) == 0) {
		return []APIKeyPublic{}, nil
	}
	where := " WHERE id IN (" + placeholders(len(ids)) + ")"
	args := make([]any, 0, len(ids)+len(scopeTeams))
	for _, id := range ids {
		args = append(args, id)
	}
	if scopeTeams != nil {
		where += " AND COALESCE(team, '') IN (" + placeholders(len(scopeTeams)) + ")"
		for _, team := range scopeTeams {
			args = append(args, team)
		}
	}
	return s.listAPIKeys(ctx, where, args)
}

// LiveUsageUser is the name and email of a user, for the live screen to mask.
type LiveUsageUser struct {
	ID    string
	Email string
	Name  string
}

// LiveUsageUsers loads the given users' name and email.
func (s *SQLStore) LiveUsageUsers(ctx context.Context, ids []string) (map[string]LiveUsageUser, error) {
	out := make(map[string]LiveUsageUser, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT id, email, COALESCE(name, '') FROM users WHERE id IN (`+placeholders(len(ids))+`)`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var u LiveUsageUser
		if err := rows.Scan(&u.ID, &u.Email, &u.Name); err != nil {
			return nil, err
		}
		out[u.ID] = u
	}
	return out, rows.Err()
}

// LiveUsageKeyOwner is the little the live screen needs to group a key under its user.
type LiveUsageKeyOwner struct {
	ID     string
	Name   string
	Owner  string
	Team   string
	UserID string
	Status string
}

// liveUsageInChunk bounds the ids one IN list binds, well under both drivers' limits.
const liveUsageInChunk = 500

// LiveUsageKeyOwners loads the owner of each given key, in chunks. Unknown ids are left
// out, so a key that is not registered (anonymous, passthrough) has no entry.
func (s *SQLStore) LiveUsageKeyOwners(ctx context.Context, ids []string) (map[string]LiveUsageKeyOwner, error) {
	out := make(map[string]LiveUsageKeyOwner, len(ids))
	for start := 0; start < len(ids); start += liveUsageInChunk {
		chunk := ids[start:min(start+liveUsageInChunk, len(ids))]
		args := make([]any, 0, len(chunk))
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := s.db.QueryContext(ctx, s.bind(`SELECT id, name, COALESCE(owner, ''), COALESCE(team, ''),
				COALESCE(user_id, ''), status
			FROM api_keys WHERE id IN (`+placeholders(len(chunk))+`)`), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var k LiveUsageKeyOwner
			if err := rows.Scan(&k.ID, &k.Name, &k.Owner, &k.Team, &k.UserID, &k.Status); err != nil {
				rows.Close()
				return nil, err
			}
			out[k.ID] = k
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
