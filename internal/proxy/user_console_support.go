package proxy

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"vibe-coders/internal/audit"
	"vibe-coders/internal/store"
)

// User console notices, feedback and inquiries (docs/USER_CONSOLE_DESIGN.md sections
// 3.7 and 3.8), and their administration.
//
// Text a user or an operator writes here is free text typed into a form, and people
// paste keys and tokens into forms. Every such field goes through audit.Redact before
// it is stored, so what an administrator later reads, exports or is notified about
// never holds the secret, and neither does the database.

const (
	noticeTitleMax        = 120
	noticeBodyMax         = 4000
	noticeLinkMax         = 500
	feedbackSubjectMax    = 160
	feedbackMessageMax    = 4000
	feedbackReplyMax      = 4000
	feedbackPageMax       = 200
	feedbackPerHour       = 10
	supportBodyBytes      = 64 << 10
	feedbackOpen          = "open"
	feedbackAnswered      = "answered"
	mattermostInquiryKind = "inquiry"
)

var (
	noticeLevels     = []string{"info", "success", "warning", "critical"}
	feedbackStatuses = []string{feedbackOpen, "in_progress", feedbackAnswered, "closed"}
	// feedbackCategories are the categories each kind of submission accepts.
	feedbackCategories = map[string][]string{
		"feedback": {"ui", "quality", "feature", "other"},
		"inquiry":  {"account", "key", "billing", "error", "other"},
	}
)

func consoleTimeText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// readSupportJSON decodes a small JSON body, answering 400 or 413 itself.
func readSupportJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, supportBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeOpenAIError(w, http.StatusRequestEntityTooLarge, "request body is too large", "invalid_request_error", "payload_too_large")
			return false
		}
		writeOpenAIError(w, http.StatusBadRequest, "failed to read request body", "invalid_request_error", "invalid_body")
		return false
	}
	if err := json.Unmarshal(raw, into); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return false
	}
	return true
}

// ── Notices (reader) ────────────────────────────────────────────────────────

// GET /me/notices?limit=
func (s *Server) handleMeNotices(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.consoleCaller(w, r, http.MethodGet)
	if !ok {
		return
	}
	limit, ok := consoleIntParam(w, r, "limit", 20, 1, 100)
	if !ok {
		return
	}
	notices, err := s.db.VisibleNotices(r.Context(), caller.UserID, caller.Role, time.Now())
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "notices_failed")
		return
	}
	// unread counts every notice the caller can see, not only the page returned.
	unread := 0
	for _, n := range notices {
		if !n.Read {
			unread++
		}
	}
	if len(notices) > limit {
		notices = notices[:limit]
	}
	rows := make([]map[string]any, 0, len(notices))
	for _, n := range notices {
		rows = append(rows, map[string]any{
			"id": n.ID, "title": n.Title, "body": n.Body, "level": n.Level, "pinned": n.Pinned,
			"link_url": n.LinkURL, "link_label": n.LinkLabel,
			"published_at": consoleTimeText(n.PublishedAt()), "ends_at": consoleTimeText(n.EndsAt), "read": n.Read,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"rows": rows, "unread": unread})
}

// POST /me/notices/{id}/read (registered as the /me/notices/ prefix)
func (s *Server) handleMeNoticeRead(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.consoleCaller(w, r, http.MethodPost)
	if !ok {
		return
	}
	id, action, found := strings.Cut(strings.TrimPrefix(r.URL.Path, "/me/notices/"), "/")
	if !found || id == "" || action != "read" {
		writeOpenAIError(w, http.StatusBadRequest, "expected POST /me/notices/{id}/read", "invalid_request_error", "bad_request")
		return
	}
	now := time.Now()
	notice, exists, err := s.db.GetNotice(r.Context(), id)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "notices_failed")
		return
	}
	// A notice outside its window or addressed to another role does not exist as far
	// as this caller can tell.
	if !exists || !notice.VisibleTo(caller.Role, now) {
		writeOpenAIError(w, http.StatusNotFound, "notice not found", "invalid_request_error", "notice_not_found")
		return
	}
	if err := s.db.MarkNoticeRead(r.Context(), id, caller.UserID, now); err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "notices_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"read": true})
}

// ── Feedback and inquiries (author) ─────────────────────────────────────────

func feedbackJSON(f store.UserFeedback, admin bool) map[string]any {
	row := map[string]any{
		"id": f.ID, "kind": f.Kind, "category": f.Category, "subject": f.Subject, "message": f.Message,
		"rating": f.Rating, "page": f.Page, "status": f.Status, "reply": f.Reply,
		"replied_at": consoleTimeText(f.RepliedAt), "created_at": consoleTimeText(f.CreatedAt),
	}
	if admin {
		row["user_id"], row["user_email"], row["replied_by"] = f.UserID, f.UserEmail, f.RepliedBy
	}
	return row
}

// GET /me/feedback?kind=&limit=&offset= , POST /me/feedback
func (s *Server) handleMeFeedback(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.consoleCaller(w, r, http.MethodGet, http.MethodPost)
	if !ok {
		return
	}
	if r.Method == http.MethodPost {
		s.createFeedback(w, r, caller)
		return
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if kind != "" && feedbackCategories[kind] == nil {
		writeOpenAIError(w, http.StatusBadRequest, "kind must be feedback or inquiry", "invalid_request_error", "invalid_kind")
		return
	}
	limit, ok := consoleIntParam(w, r, "limit", 50, 1, 200)
	if !ok {
		return
	}
	offset, ok := consoleIntParam(w, r, "offset", 0, 0, 1_000_000)
	if !ok {
		return
	}
	// The user id is the caller's and nothing in the request can replace it.
	rows, total, err := s.db.ListUserFeedback(r.Context(), caller.UserID, kind, limit, offset)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "feedback_failed")
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, f := range rows {
		out = append(out, feedbackJSON(f, false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"rows": out, "count": total})
}

func (s *Server) createFeedback(w http.ResponseWriter, r *http.Request, caller consoleCaller) {
	var input struct {
		Kind     string `json:"kind"`
		Category string `json:"category"`
		Subject  string `json:"subject"`
		Message  string `json:"message"`
		Rating   *int   `json:"rating"`
		Page     string `json:"page"`
	}
	if !readSupportJSON(w, r, &input) {
		return
	}
	bad := func(message, code string) {
		writeOpenAIError(w, http.StatusBadRequest, message, "invalid_request_error", code)
	}
	input.Kind = strings.TrimSpace(input.Kind)
	input.Category = strings.TrimSpace(input.Category)
	input.Subject = strings.TrimSpace(input.Subject)
	input.Message = strings.TrimSpace(input.Message)
	input.Page = strings.TrimSpace(input.Page)
	categories := feedbackCategories[input.Kind]
	switch {
	case categories == nil:
		bad("kind must be feedback or inquiry", "invalid_kind")
		return
	case !containsString(categories, input.Category):
		bad("category must be one of "+strings.Join(categories, ", ")+" for "+input.Kind, "invalid_category")
		return
	case input.Message == "":
		bad("message is required", "missing_message")
		return
	case utf8.RuneCountInString(input.Message) > feedbackMessageMax:
		bad("message must be at most 4000 characters", "message_too_long")
		return
	case utf8.RuneCountInString(input.Subject) > feedbackSubjectMax:
		bad("subject must be at most 160 characters", "subject_too_long")
		return
	case utf8.RuneCountInString(input.Page) > feedbackPageMax:
		bad("page must be at most 200 characters", "page_too_long")
		return
	case input.Rating != nil && input.Kind != "feedback":
		bad("rating applies to feedback only", "invalid_rating")
		return
	case input.Rating != nil && (*input.Rating < 1 || *input.Rating > 5):
		bad("rating must be between 1 and 5", "invalid_rating")
		return
	}
	now := time.Now().UTC()
	record := store.UserFeedback{
		ID: newID("fb"), UserID: caller.UserID, Kind: input.Kind, Category: input.Category,
		Subject: audit.Redact(input.Subject), Message: audit.Redact(input.Message), Page: audit.Redact(input.Page),
		Status: feedbackOpen, CreatedAt: now, UpdatedAt: now,
	}
	if input.Rating != nil {
		record.Rating = *input.Rating
	}
	// The hourly limit is counted in the database together with the insert, so it is
	// one limit for the user and not one per gateway instance.
	stored, err := s.db.InsertUserFeedbackLimited(r.Context(), record, now.Add(-time.Hour), feedbackPerHour)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "personal operation failed", "server_error", "feedback_failed")
		return
	}
	if !stored {
		w.Header().Set("Retry-After", "600")
		writeOpenAIError(w, http.StatusTooManyRequests, "at most 10 submissions per hour; try again later", "rate_limit_error", "feedback_rate_limited")
		return
	}
	if record.Kind == "inquiry" {
		// Only what classifies the inquiry leaves the gateway: its category and its
		// already redacted subject. The message body is never sent to a chat channel.
		s.notifyMattermost(r.Context(), mattermostInquiryKind, mattermostInquiryText(record.Category, record.Subject, record.ID))
	}
	writeJSON(w, http.StatusCreated, feedbackJSON(record, false))
}

// mattermostSubjectMaxRunes is how much of an inquiry subject a notification shows.
const mattermostSubjectMaxRunes = 80

// mattermostInquiryText is the notification of a new inquiry. The subject is text any
// user typed, posted to an operators' channel that renders Markdown: "@channel" would
// page everyone, a link or image would be rendered (an image is fetched by every
// client), and a line break could forge a second, official-looking line. It is put in
// an inline code span, where Mattermost renders none of that, after removing what could
// end the span (backticks) or the line (control characters), and shortened.
func mattermostInquiryText(category, subject, id string) string {
	cleaned := strings.Map(func(r rune) rune {
		switch {
		case r == '`':
			return -1
		case unicode.IsControl(r) || r == '\u2028' || r == '\u2029':
			return ' '
		}
		return r
	}, subject)
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	shown := "(제목 없음)"
	if cleaned != "" {
		if utf8.RuneCountInString(cleaned) > mattermostSubjectMaxRunes {
			cleaned = string([]rune(cleaned)[:mattermostSubjectMaxRunes]) + "…"
		}
		shown = "`" + cleaned + "`"
	}
	// category is one of feedbackCategories and id is generated, so neither needs it.
	return "새 문의 접수 [" + category + "] " + shown + " (id " + id + ")"
}

// ── Administration ──────────────────────────────────────────────────────────

// supportAdmin answers an administration request that authorizeAdmin has judged, and
// enforces its method. The scope follows adminRequiredScope: admin:read to read,
// admin:write for every other method, except that authorizeAdmin lets a team_admin
// PATCH feedback, which handleAdminFeedbackByID then confines to its team.
//
// A valid session without that scope (a developer who opened an admin URL) is answered
// 403, not 401: the console reads 401 as an expired session and would sign the user
// out, where the truth is that they are signed in and not allowed.
func (s *Server) supportAdmin(w http.ResponseWriter, r *http.Request, authorized bool, methods ...string) bool {
	w.Header().Set("Cache-Control", "no-store")
	if !authorized {
		if s.cfg.Auth.Enabled {
			if _, valid := s.verifyAccessToken(r.Context(), bearerToken(r.Header.Get("Authorization"))); valid {
				writeOpenAIError(w, http.StatusForbidden, "this action requires "+adminRequiredScope(r), "permission_error", "forbidden")
				return false
			}
		}
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return false
	}
	for _, m := range methods {
		if r.Method == m {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
	return false
}

// supportTeams is the feedback a caller administers: everyone's, or for a team-scoped
// administrator (team_admin) only that of users in its team, the narrowing the other
// admin screens apply through requestTeamScopeForCallerChecked. It answers 500 itself
// when the scope cannot be resolved.
func (s *Server) supportTeams(w http.ResponseWriter, r *http.Request) (store.FeedbackTeams, bool) {
	teams, scoped, err := requestTeamScopeForCallerChecked(s, r)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "team scope lookup failed", "server_error", "team_scope_failed")
		return store.FeedbackTeams{}, false
	}
	return store.FeedbackTeams{Teams: teams, Scoped: scoped}, true
}

// noticeWriter refuses a notice change by a team-scoped administrator. Notices are shown
// to every user of the gateway, so writing one is not a team's business even when the
// role was granted admin:write.
func (s *Server) noticeWriter(w http.ResponseWriter, r *http.Request) bool {
	teams, ok := s.supportTeams(w, r)
	if !ok {
		return false
	}
	if teams.Scoped {
		writeOpenAIError(w, http.StatusForbidden, "notices are global; a team-scoped administrator cannot change them", "permission_error", "notice_scope_denied")
		return false
	}
	return true
}

func noticeAdminJSON(n store.Notice) map[string]any {
	return map[string]any{
		"id": n.ID, "title": n.Title, "body": n.Body, "level": n.Level, "pinned": n.Pinned,
		"link_url": n.LinkURL, "link_label": n.LinkLabel,
		"starts_at": consoleTimeText(n.StartsAt), "ends_at": consoleTimeText(n.EndsAt),
		"audience_roles": nonNilStrings(n.AudienceRoles), "enabled": n.Enabled,
		"created_at": consoleTimeText(n.CreatedAt), "updated_at": consoleTimeText(n.UpdatedAt), "created_by": n.CreatedBy,
	}
}

// noticeLinkAllowed accepts an absolute web link or a path inside the console. Anything
// else (javascript:, data:, a scheme-relative //host) would be rendered as a link on
// every user's screen, so it is refused when the notice is written.
func noticeLinkAllowed(link string) bool {
	if link == "" {
		return true
	}
	if strings.ContainsAny(link, "\r\n\t ") || strings.ContainsRune(link, 0) {
		return false
	}
	return strings.HasPrefix(link, "https://") || strings.HasPrefix(link, "http://") || strings.HasPrefix(link, "/app/")
}

// readNoticeWrite validates the body of a notice create or replace. It answers 400 itself.
func readNoticeWrite(w http.ResponseWriter, r *http.Request) (store.Notice, bool) {
	var input struct {
		Title         string   `json:"title"`
		Body          string   `json:"body"`
		Level         string   `json:"level"`
		Pinned        bool     `json:"pinned"`
		LinkURL       string   `json:"link_url"`
		LinkLabel     string   `json:"link_label"`
		StartsAt      string   `json:"starts_at"`
		EndsAt        string   `json:"ends_at"`
		AudienceRoles []string `json:"audience_roles"`
		Enabled       *bool    `json:"enabled"`
	}
	if !readSupportJSON(w, r, &input) {
		return store.Notice{}, false
	}
	bad := func(message, code string) (store.Notice, bool) {
		writeOpenAIError(w, http.StatusBadRequest, message, "invalid_request_error", code)
		return store.Notice{}, false
	}
	n := store.Notice{
		Title: strings.TrimSpace(input.Title), Body: strings.TrimSpace(input.Body), Level: strings.TrimSpace(input.Level),
		Pinned: input.Pinned, LinkURL: strings.TrimSpace(input.LinkURL), LinkLabel: strings.TrimSpace(input.LinkLabel),
		// A notice written without the field is published, as the form's default is.
		Enabled: input.Enabled == nil || *input.Enabled, AudienceRoles: []string{},
	}
	switch {
	case n.Title == "":
		return bad("title is required", "missing_title")
	case utf8.RuneCountInString(n.Title) > noticeTitleMax:
		return bad("title must be at most 120 characters", "title_too_long")
	case utf8.RuneCountInString(n.Body) > noticeBodyMax:
		return bad("body must be at most 4000 characters", "body_too_long")
	case !containsString(noticeLevels, n.Level):
		return bad("level must be info, success, warning or critical", "invalid_level")
	case len(n.LinkURL) > noticeLinkMax || !noticeLinkAllowed(n.LinkURL):
		return bad("link_url must start with https://, http:// or /app/", "invalid_link_url")
	case utf8.RuneCountInString(n.LinkLabel) > noticeTitleMax:
		return bad("link_label must be at most 120 characters", "link_label_too_long")
	}
	for name, raw := range map[string]string{"starts_at": input.StartsAt, "ends_at": input.EndsAt} {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return bad(name+" must be an RFC 3339 time", "invalid_"+name)
		}
		if name == "starts_at" {
			n.StartsAt = at.UTC()
		} else {
			n.EndsAt = at.UTC()
		}
	}
	if !n.StartsAt.IsZero() && !n.EndsAt.IsZero() && !n.EndsAt.After(n.StartsAt) {
		return bad("ends_at must be after starts_at", "invalid_window")
	}
	for _, role := range input.AudienceRoles {
		role = strings.ToLower(strings.TrimSpace(role))
		if role == "" || containsString(n.AudienceRoles, role) {
			continue
		}
		if len(role) > 64 || len(n.AudienceRoles) >= 32 {
			return bad("audience_roles is not valid", "invalid_audience_roles")
		}
		n.AudienceRoles = append(n.AudienceRoles, role)
	}
	// Notices are operator text shown to everyone; a pasted credential is masked too.
	n.Title, n.Body, n.LinkLabel = audit.Redact(n.Title), audit.Redact(n.Body), audit.Redact(n.LinkLabel)
	return n, true
}

// noticeAudit is the audit record of a notice: what identifies and schedules it, not
// its whole body.
func noticeAudit(n store.Notice) string {
	return auditJSON(map[string]any{
		"id": n.ID, "title": n.Title, "level": n.Level, "pinned": n.Pinned, "enabled": n.Enabled,
		"starts_at": consoleTimeText(n.StartsAt), "ends_at": consoleTimeText(n.EndsAt),
		"audience_roles": n.AudienceRoles, "link_url": n.LinkURL, "body_chars": utf8.RuneCountInString(n.Body),
	})
}

// GET /admin/notices , POST /admin/notices
func (s *Server) handleAdminNotices(w http.ResponseWriter, r *http.Request) {
	if !s.supportAdmin(w, r, s.authorizeAdmin(r), http.MethodGet, http.MethodPost) {
		return
	}
	if r.Method == http.MethodGet {
		notices, err := s.db.ListNotices(r.Context())
		if err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "notices could not be loaded", "server_error", "notices_failed")
			return
		}
		rows := make([]map[string]any, 0, len(notices))
		for _, n := range notices {
			rows = append(rows, noticeAdminJSON(n))
		}
		writeJSON(w, http.StatusOK, map[string]any{"rows": rows, "count": len(rows)})
		return
	}
	if !s.noticeWriter(w, r) {
		return
	}
	notice, ok := readNoticeWrite(w, r)
	if !ok {
		return
	}
	now := time.Now().UTC()
	notice.ID, notice.CreatedBy, notice.CreatedAt, notice.UpdatedAt = newID("ntc"), adminID(r), now, now
	if err := s.db.InsertNotice(r.Context(), notice); err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "notice could not be saved", "server_error", "notice_save_failed")
		return
	}
	s.auditAdmin(r, "notice.create", "", noticeAudit(notice))
	writeJSON(w, http.StatusOK, noticeAdminJSON(notice))
}

// PUT /admin/notices/{id} , DELETE /admin/notices/{id} (registered as the /admin/notices/ prefix)
func (s *Server) handleAdminNoticeByID(w http.ResponseWriter, r *http.Request) {
	if !s.supportAdmin(w, r, s.authorizeAdmin(r), http.MethodPut, http.MethodDelete) || !s.noticeWriter(w, r) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/admin/notices/")
	if id == "" || strings.Contains(id, "/") {
		writeOpenAIError(w, http.StatusNotFound, "notice not found", "invalid_request_error", "notice_not_found")
		return
	}
	existing, found, err := s.db.GetNotice(r.Context(), id)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "notice could not be loaded", "server_error", "notices_failed")
		return
	}
	if !found {
		writeOpenAIError(w, http.StatusNotFound, "notice not found", "invalid_request_error", "notice_not_found")
		return
	}
	if r.Method == http.MethodDelete {
		if _, err := s.db.DeleteNotice(r.Context(), id); err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "notice could not be deleted", "server_error", "notice_delete_failed")
			return
		}
		s.auditAdmin(r, "notice.delete", noticeAudit(existing), "")
		writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "id": id})
		return
	}
	notice, ok := readNoticeWrite(w, r)
	if !ok {
		return
	}
	notice.ID, notice.CreatedBy, notice.CreatedAt, notice.UpdatedAt = existing.ID, existing.CreatedBy, existing.CreatedAt, time.Now().UTC()
	if _, err := s.db.UpdateNotice(r.Context(), notice); err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "notice could not be saved", "server_error", "notice_save_failed")
		return
	}
	s.auditAdmin(r, "notice.update", noticeAudit(existing), noticeAudit(notice))
	writeJSON(w, http.StatusOK, noticeAdminJSON(notice))
}

// GET /admin/feedback?kind=&status=&q=&limit=&offset=
func (s *Server) handleAdminFeedback(w http.ResponseWriter, r *http.Request) {
	if !s.supportAdmin(w, r, s.authorizeAdmin(r), http.MethodGet) {
		return
	}
	teams, ok := s.supportTeams(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	filter := store.AdminFeedbackFilter{
		Kind: strings.TrimSpace(q.Get("kind")), Status: strings.TrimSpace(q.Get("status")), Query: strings.TrimSpace(q.Get("q")),
		FeedbackTeams: teams,
	}
	switch {
	case filter.Kind != "" && feedbackCategories[filter.Kind] == nil:
		writeOpenAIError(w, http.StatusBadRequest, "kind must be feedback or inquiry", "invalid_request_error", "invalid_kind")
		return
	case filter.Status != "" && !containsString(feedbackStatuses, filter.Status):
		writeOpenAIError(w, http.StatusBadRequest, "status must be open, in_progress, answered or closed", "invalid_request_error", "invalid_status")
		return
	case len(filter.Query) > 200:
		writeOpenAIError(w, http.StatusBadRequest, "q is too long", "invalid_request_error", "invalid_q")
		return
	}
	if filter.Limit, ok = consoleIntParam(w, r, "limit", 50, 1, 200); !ok {
		return
	}
	if filter.Offset, ok = consoleIntParam(w, r, "offset", 0, 0, 1_000_000); !ok {
		return
	}
	rows, total, err := s.db.ListAllUserFeedback(r.Context(), filter)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "feedback could not be loaded", "server_error", "feedback_failed")
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, f := range rows {
		out = append(out, feedbackJSON(f, true))
	}
	writeJSON(w, http.StatusOK, map[string]any{"rows": out, "count": total})
}

// GET /admin/feedback/summary
func (s *Server) handleAdminFeedbackSummary(w http.ResponseWriter, r *http.Request) {
	if !s.supportAdmin(w, r, s.authorizeAdmin(r), http.MethodGet) {
		return
	}
	teams, ok := s.supportTeams(w, r)
	if !ok {
		return
	}
	counts, err := s.db.UserFeedbackSummary(r.Context(), teams)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "feedback could not be loaded", "server_error", "feedback_failed")
		return
	}
	total := 0
	for _, c := range counts {
		total += c.Count
	}
	writeJSON(w, http.StatusOK, map[string]any{"rows": counts, "total": total})
}

// PATCH /admin/feedback/{id} (registered as the /admin/feedback/ prefix)
func (s *Server) handleAdminFeedbackByID(w http.ResponseWriter, r *http.Request) {
	if !s.supportAdmin(w, r, s.authorizeAdmin(r), http.MethodPatch) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/admin/feedback/")
	if id == "" || strings.Contains(id, "/") {
		writeOpenAIError(w, http.StatusNotFound, "feedback not found", "invalid_request_error", "feedback_not_found")
		return
	}
	var input struct {
		Status *string `json:"status"`
		Reply  *string `json:"reply"`
	}
	if !readSupportJSON(w, r, &input) {
		return
	}
	update := store.UserFeedbackUpdate{RepliedBy: adminID(r), Now: time.Now().UTC()}
	if input.Status != nil {
		status := strings.TrimSpace(*input.Status)
		if !containsString(feedbackStatuses, status) {
			writeOpenAIError(w, http.StatusBadRequest, "status must be open, in_progress, answered or closed", "invalid_request_error", "invalid_status")
			return
		}
		update.Status = &status
	}
	if input.Reply != nil {
		reply := strings.TrimSpace(*input.Reply)
		if utf8.RuneCountInString(reply) > feedbackReplyMax {
			writeOpenAIError(w, http.StatusBadRequest, "reply must be at most 4000 characters", "invalid_request_error", "reply_too_long")
			return
		}
		reply = audit.Redact(reply)
		update.Reply = &reply
		// Replying answers the submission unless the administrator set a status too.
		if update.Status == nil && reply != "" {
			answered := feedbackAnswered
			update.Status = &answered
		}
	}
	if update.Status == nil && update.Reply == nil {
		writeOpenAIError(w, http.StatusBadRequest, "status or reply is required", "invalid_request_error", "empty_update")
		return
	}
	teams, ok := s.supportTeams(w, r)
	if !ok {
		return
	}
	before, found, err := s.db.GetUserFeedback(r.Context(), id)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "feedback could not be loaded", "server_error", "feedback_failed")
		return
	}
	if found {
		// Another team's submission is answered as absent, as the listing never shows it.
		if found, err = s.db.UserInFeedbackTeams(r.Context(), before.UserID, teams); err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "feedback could not be loaded", "server_error", "feedback_failed")
			return
		}
	}
	if !found {
		writeOpenAIError(w, http.StatusNotFound, "feedback not found", "invalid_request_error", "feedback_not_found")
		return
	}
	if _, err := s.db.UpdateUserFeedback(r.Context(), id, update); err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "feedback could not be saved", "server_error", "feedback_save_failed")
		return
	}
	after, _, err := s.db.GetUserFeedback(r.Context(), id)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "feedback could not be loaded", "server_error", "feedback_failed")
		return
	}
	// The audit record says what changed about the submission, not what was written
	// in it: the reply is the operator's text to one user.
	s.auditAdmin(r, "feedback.update",
		auditJSON(map[string]any{"id": id, "status": before.Status, "replied": before.Reply != ""}),
		auditJSON(map[string]any{"id": id, "status": after.Status, "replied": after.Reply != "", "reply_chars": utf8.RuneCountInString(after.Reply)}))
	writeJSON(w, http.StatusOK, feedbackJSON(after, true))
}
