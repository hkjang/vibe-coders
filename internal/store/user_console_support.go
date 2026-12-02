package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"
)

// User console notices, feedback and inquiries (docs/USER_CONSOLE_DESIGN.md sections 3.7
// and 3.8). The callers validate and redact; this file only stores and scopes.

// consoleTimeLayout is fixed-width UTC, so the TEXT columns of these tables compare and
// sort chronologically (RFC3339Nano drops trailing zeroes and does not).
const consoleTimeLayout = "2006-01-02T15:04:05.000000000Z"

func consoleTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(consoleTimeLayout)
}

// Notice is an operator announcement. StartsAt and EndsAt bound when it is visible; a
// zero value means "from the start" and "never ends". An empty AudienceRoles addresses
// every role.
type Notice struct {
	ID            string
	Title         string
	Body          string
	Level         string
	Pinned        bool
	LinkURL       string
	LinkLabel     string
	StartsAt      time.Time
	EndsAt        time.Time
	AudienceRoles []string
	Enabled       bool
	CreatedBy     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// PublishedAt is when readers first saw the notice: its start, or its creation when it
// was published immediately.
func (n Notice) PublishedAt() time.Time {
	if !n.StartsAt.IsZero() {
		return n.StartsAt
	}
	return n.CreatedAt
}

// VisibleTo reports whether the notice is published at now and addressed to role.
func (n Notice) VisibleTo(role string, now time.Time) bool {
	if !n.Enabled {
		return false
	}
	if !n.StartsAt.IsZero() && now.Before(n.StartsAt) {
		return false
	}
	if !n.EndsAt.IsZero() && !now.Before(n.EndsAt) {
		return false
	}
	if len(n.AudienceRoles) == 0 {
		return true
	}
	for _, r := range n.AudienceRoles {
		if strings.EqualFold(strings.TrimSpace(r), role) {
			return true
		}
	}
	return false
}

const noticeColumns = `id, title, body, level, pinned, link_url, link_label, starts_at, ends_at, audience_roles, enabled, created_by, created_at, updated_at`

// maxNotices bounds every notice listing. Notices are written by operators one at a
// time, so the cap is a guard against a runaway script and not a page size.
const maxNotices = 500

func scanNotice(scan func(...any) error) (Notice, error) {
	var n Notice
	var pinned, enabled int
	var startsAt, endsAt, roles, createdAt, updatedAt string
	if err := scan(&n.ID, &n.Title, &n.Body, &n.Level, &pinned, &n.LinkURL, &n.LinkLabel, &startsAt, &endsAt, &roles, &enabled, &n.CreatedBy, &createdAt, &updatedAt); err != nil {
		return Notice{}, err
	}
	n.Pinned, n.Enabled = pinned != 0, enabled != 0
	n.StartsAt, n.EndsAt = parseOptionalTime(startsAt), parseOptionalTime(endsAt)
	n.CreatedAt, n.UpdatedAt = parseOptionalTime(createdAt), parseOptionalTime(updatedAt)
	n.AudienceRoles = decodeStringList(roles)
	if n.AudienceRoles == nil {
		n.AudienceRoles = []string{}
	}
	return n, nil
}

// ListNotices returns every notice, newest first, for the administration screen.
func (s *SQLStore) ListNotices(ctx context.Context) ([]Notice, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT `+noticeColumns+` FROM notices ORDER BY created_at DESC, id DESC LIMIT ?`), maxNotices)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Notice{}
	for rows.Next() {
		n, err := scanNotice(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// GetNotice returns one notice.
func (s *SQLStore) GetNotice(ctx context.Context, id string) (Notice, bool, error) {
	n, err := scanNotice(s.db.QueryRowContext(ctx, s.bind(`SELECT `+noticeColumns+` FROM notices WHERE id = ?`), id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Notice{}, false, nil
	}
	return n, err == nil, err
}

// InsertNotice stores a new notice.
func (s *SQLStore) InsertNotice(ctx context.Context, n Notice) error {
	_, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO notices (`+noticeColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		n.ID, n.Title, n.Body, n.Level, boolInt(n.Pinned), n.LinkURL, n.LinkLabel, consoleTime(n.StartsAt), consoleTime(n.EndsAt),
		encodeStringList(n.AudienceRoles), boolInt(n.Enabled), n.CreatedBy, consoleTime(n.CreatedAt), consoleTime(n.UpdatedAt))
	return err
}

// UpdateNotice replaces the editable fields of a notice and reports whether it existed.
func (s *SQLStore) UpdateNotice(ctx context.Context, n Notice) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.bind(`UPDATE notices SET title = ?, body = ?, level = ?, pinned = ?, link_url = ?, link_label = ?,
			starts_at = ?, ends_at = ?, audience_roles = ?, enabled = ?, updated_at = ? WHERE id = ?`),
		n.Title, n.Body, n.Level, boolInt(n.Pinned), n.LinkURL, n.LinkLabel, consoleTime(n.StartsAt), consoleTime(n.EndsAt),
		encodeStringList(n.AudienceRoles), boolInt(n.Enabled), consoleTime(n.UpdatedAt), n.ID)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	return affected > 0, err
}

// DeleteNotice removes a notice together with its read marks and reports whether it existed.
func (s *SQLStore) DeleteNotice(ctx context.Context, id string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM notice_reads WHERE notice_id = ?`), id); err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, s.bind(`DELETE FROM notices WHERE id = ?`), id)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, tx.Commit()
}

// VisibleNotice is a notice a user may read, with whether they have.
type VisibleNotice struct {
	Notice
	Read bool
}

// VisibleNotices returns the notices published at now and addressed to role, pinned
// first and then newest first, with the user's read marks. Enabled notices are few, so
// the window and the audience are applied here rather than in SQL, where the audience
// is a JSON list.
func (s *SQLStore) VisibleNotices(ctx context.Context, userID, role string, now time.Time) ([]VisibleNotice, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT `+noticeColumns+` FROM notices WHERE enabled = 1 ORDER BY created_at DESC, id DESC LIMIT ?`), maxNotices)
	if err != nil {
		return nil, err
	}
	out := []VisibleNotice{}
	for rows.Next() {
		n, err := scanNotice(rows.Scan)
		if err != nil {
			rows.Close()
			return nil, err
		}
		if n.VisibleTo(role, now) {
			out = append(out, VisibleNotice{Notice: n})
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	read := map[string]bool{}
	readRows, err := s.db.QueryContext(ctx, s.bind(`SELECT notice_id FROM notice_reads WHERE user_id = ?`), userID)
	if err != nil {
		return nil, err
	}
	defer readRows.Close()
	for readRows.Next() {
		var id string
		if err := readRows.Scan(&id); err != nil {
			return nil, err
		}
		read[id] = true
	}
	if err := readRows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Read = read[out[i].ID]
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		a, b := out[i].PublishedAt(), out[j].PublishedAt()
		if !a.Equal(b) {
			return a.After(b)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// MarkNoticeRead records that the user read the notice. Marking twice is not an error.
func (s *SQLStore) MarkNoticeRead(ctx context.Context, noticeID, userID string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO notice_reads (notice_id, user_id, read_at) VALUES (?, ?, ?)
		ON CONFLICT(notice_id, user_id) DO NOTHING`), noticeID, userID, consoleTime(now))
	return err
}

// UserFeedback is one feedback or inquiry a user submitted. UserEmail is filled only by
// the administration listing.
type UserFeedback struct {
	ID        string
	UserID    string
	UserEmail string
	Kind      string
	Category  string
	Subject   string
	Message   string
	Rating    int
	Page      string
	Status    string
	Reply     string
	RepliedBy string
	RepliedAt time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

const feedbackColumns = `f.id, f.user_id, f.kind, f.category, f.subject, f.message, f.rating, f.page, f.status, f.reply, f.replied_by, f.replied_at, f.created_at, f.updated_at`

func scanFeedback(scan func(...any) error, withEmail bool) (UserFeedback, error) {
	var f UserFeedback
	var repliedAt, createdAt, updatedAt string
	dest := []any{&f.ID, &f.UserID, &f.Kind, &f.Category, &f.Subject, &f.Message, &f.Rating, &f.Page, &f.Status, &f.Reply, &f.RepliedBy, &repliedAt, &createdAt, &updatedAt}
	if withEmail {
		dest = append(dest, &f.UserEmail)
	}
	if err := scan(dest...); err != nil {
		return UserFeedback{}, err
	}
	f.RepliedAt, f.CreatedAt, f.UpdatedAt = parseOptionalTime(repliedAt), parseOptionalTime(createdAt), parseOptionalTime(updatedAt)
	return f, nil
}

// InsertUserFeedbackLimited stores f unless the user already submitted maxPerWindow rows
// since windowStart, and reports whether it was stored. The count and the insert are one
// statement against the database, so the limit holds across gateway instances, which an
// in-memory counter would not.
//
// One statement is not enough on PostgreSQL: under READ COMMITTED two concurrent inserts
// of the same user each count the rows committed before they started, and both pass at
// 9 of 10. The transaction therefore first takes a transaction-scoped advisory lock on
// the user, so submissions of one user run one after another while other users are not
// held up. SQLite runs one writer at a time already and needs no lock.
// feedbackLockNamespace is the first key of the per-user advisory lock above.
const feedbackLockNamespace = "1430672"

func (s *SQLStore) InsertUserFeedbackLimited(ctx context.Context, f UserFeedback, windowStart time.Time, maxPerWindow int) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if s.dialect == "postgres" {
		// The two-key form keeps these locks apart from the single-key locks elsewhere
		// (the migration lock). hashtext is 32 bits, so two users can share a lock; that
		// only serialises them.
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(`+feedbackLockNamespace+`, hashtext($1))`, f.UserID); err != nil {
			return false, err
		}
	}
	res, err := tx.ExecContext(ctx, s.bind(`INSERT INTO user_feedback (id, user_id, kind, category, subject, message, rating, page, status, reply, replied_by, replied_at, created_at, updated_at)
		SELECT ?, ?, ?, ?, ?, ?, CAST(? AS INTEGER), ?, ?, '', '', '', ?, ?
		WHERE (SELECT COUNT(*) FROM user_feedback WHERE user_id = ? AND created_at >= ?) < ?`),
		f.ID, f.UserID, f.Kind, f.Category, f.Subject, f.Message, f.Rating, f.Page, f.Status, consoleTime(f.CreatedAt), consoleTime(f.UpdatedAt),
		f.UserID, consoleTime(windowStart), maxPerWindow)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, tx.Commit()
}

// ListUserFeedback returns one page of the user's own submissions, newest first, and how
// many match in total.
func (s *SQLStore) ListUserFeedback(ctx context.Context, userID, kind string, limit, offset int) ([]UserFeedback, int, error) {
	where, args := `f.user_id = ?`, []any{userID}
	if kind != "" {
		where += ` AND f.kind = ?`
		args = append(args, kind)
	}
	return s.pageUserFeedback(ctx, ``, where, args, limit, offset, false)
}

// AdminFeedbackFilter selects submissions for the administration listing.
type AdminFeedbackFilter struct {
	Kind, Status, Query string
	Limit, Offset       int
	// FeedbackTeams narrows the listing for a team-scoped administrator.
	FeedbackTeams
}

// FeedbackTeams narrows feedback to authors who are members of one of Teams (team ids
// or names, as requestTeamScopeForCallerChecked resolves them). With Scoped false there
// is no narrowing; Scoped with no team matches nothing, which is how a team-scoped
// administrator whose team cannot be resolved stays closed.
type FeedbackTeams struct {
	Teams  []string
	Scoped bool
}

// condition renders the narrowing as a predicate on the author column, or "" for none.
func (t FeedbackTeams) condition(userColumn string) (string, []any) {
	if !t.Scoped {
		return "", nil
	}
	teams := uniqueNonEmptyStrings(t.Teams)
	if len(teams) == 0 {
		return "1 = 0", nil
	}
	args := make([]any, len(teams))
	for i, team := range teams {
		args[i] = team
	}
	return userColumn + " IN (SELECT m.user_id FROM user_team_memberships m WHERE m.team_id IN (" + placeholders(len(teams)) + "))", args
}

func uniqueNonEmptyStrings(values []string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// UserInFeedbackTeams reports whether the user may be seen through t: always when t does
// not narrow, otherwise when the user is a member of one of its teams.
func (s *SQLStore) UserInFeedbackTeams(ctx context.Context, userID string, t FeedbackTeams) (bool, error) {
	if !t.Scoped {
		return true, nil
	}
	teams := uniqueNonEmptyStrings(t.Teams)
	if len(teams) == 0 || userID == "" {
		return false, nil
	}
	args := []any{userID}
	for _, team := range teams {
		args = append(args, team)
	}
	var n int
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM user_team_memberships WHERE user_id = ? AND team_id IN (`+placeholders(len(teams))+`)`), args...).Scan(&n)
	return n > 0, err
}

// ListAllUserFeedback returns one page of every user's submissions with the author's
// email, newest first, and how many match in total.
func (s *SQLStore) ListAllUserFeedback(ctx context.Context, filter AdminFeedbackFilter) ([]UserFeedback, int, error) {
	where, args := `1 = 1`, []any{}
	if filter.Kind != "" {
		where += ` AND f.kind = ?`
		args = append(args, filter.Kind)
	}
	if filter.Status != "" {
		where += ` AND f.status = ?`
		args = append(args, filter.Status)
	}
	if q := strings.ToLower(strings.TrimSpace(filter.Query)); q != "" {
		like := "%" + strings.TrimSuffix(escapeLikePrefix(q), "%") + "%"
		where += ` AND (LOWER(f.subject) LIKE ? ESCAPE '\' OR LOWER(f.message) LIKE ? ESCAPE '\' OR LOWER(COALESCE(u.email, '')) LIKE ? ESCAPE '\')`
		args = append(args, like, like, like)
	}
	if cond, teamArgs := filter.FeedbackTeams.condition("f.user_id"); cond != "" {
		where += ` AND ` + cond
		args = append(args, teamArgs...)
	}
	return s.pageUserFeedback(ctx, ` LEFT JOIN users u ON u.id = f.user_id`, where, args, filter.Limit, filter.Offset, true)
}

func (s *SQLStore) pageUserFeedback(ctx context.Context, join, where string, args []any, limit, offset int, withEmail bool) ([]UserFeedback, int, error) {
	var total int
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM user_feedback f`+join+` WHERE `+where), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	columns := feedbackColumns
	if withEmail {
		columns += `, COALESCE(u.email, '')`
	}
	pageArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT `+columns+` FROM user_feedback f`+join+` WHERE `+where+` ORDER BY f.created_at DESC, f.id DESC LIMIT ? OFFSET ?`), pageArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []UserFeedback{}
	for rows.Next() {
		f, err := scanFeedback(rows.Scan, withEmail)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, f)
	}
	return out, total, rows.Err()
}

// GetUserFeedback returns one submission with its author's email.
func (s *SQLStore) GetUserFeedback(ctx context.Context, id string) (UserFeedback, bool, error) {
	f, err := scanFeedback(s.db.QueryRowContext(ctx, s.bind(`SELECT `+feedbackColumns+`, COALESCE(u.email, '')
		FROM user_feedback f LEFT JOIN users u ON u.id = f.user_id WHERE f.id = ?`), id).Scan, true)
	if errors.Is(err, sql.ErrNoRows) {
		return UserFeedback{}, false, nil
	}
	return f, err == nil, err
}

// UserFeedbackUpdate is an administrator's change to one submission. A nil field is left
// as it is.
type UserFeedbackUpdate struct {
	Status    *string
	Reply     *string
	RepliedBy string
	Now       time.Time
}

// UpdateUserFeedback applies the change and reports whether the submission existed.
func (s *SQLStore) UpdateUserFeedback(ctx context.Context, id string, u UserFeedbackUpdate) (bool, error) {
	sets, args := []string{`updated_at = ?`}, []any{consoleTime(u.Now)}
	if u.Status != nil {
		sets = append(sets, `status = ?`)
		args = append(args, *u.Status)
	}
	if u.Reply != nil {
		sets = append(sets, `reply = ?`, `replied_by = ?`, `replied_at = ?`)
		args = append(args, *u.Reply, u.RepliedBy, consoleTime(u.Now))
	}
	args = append(args, id)
	res, err := s.db.ExecContext(ctx, s.bind(`UPDATE user_feedback SET `+strings.Join(sets, ", ")+` WHERE id = ?`), args...)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	return affected > 0, err
}

// FeedbackCount is how many submissions have one kind and status.
type FeedbackCount struct {
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Count  int    `json:"count"`
}

// UserFeedbackSummary counts submissions by kind and status, of the authors t admits.
func (s *SQLStore) UserFeedbackSummary(ctx context.Context, t FeedbackTeams) ([]FeedbackCount, error) {
	where, args := "", []any(nil)
	if cond, teamArgs := t.condition("user_id"); cond != "" {
		where, args = ` WHERE `+cond, teamArgs
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT kind, status, COUNT(*) FROM user_feedback`+where+` GROUP BY kind, status ORDER BY kind, status`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FeedbackCount{}
	for rows.Next() {
		var c FeedbackCount
		if err := rows.Scan(&c.Kind, &c.Status, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteUserConsoleData removes what a user wrote and marked in the console: their
// feedback and inquiries (with the operator replies to them) and their notice read
// marks. It returns the number of submissions deleted.
//
// The gateway has no account deletion today: an account is disabled, never removed, and
// nothing else it owns is erased either. This is the erasure the console's tables need
// when that path, or an operator handling a deletion request, arrives.
func (s *SQLStore) DeleteUserConsoleData(ctx context.Context, userID string) (int64, error) {
	if strings.TrimSpace(userID) == "" {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM notice_reads WHERE user_id = ?`), userID); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, s.bind(`DELETE FROM user_feedback WHERE user_id = ?`), userID)
	if err != nil {
		return 0, err
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return deleted, tx.Commit()
}
