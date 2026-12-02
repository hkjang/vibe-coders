package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"vibe-coders/internal/store"
)

type noticeJSON struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Body          string   `json:"body"`
	Level         string   `json:"level"`
	Pinned        bool     `json:"pinned"`
	LinkURL       string   `json:"link_url"`
	LinkLabel     string   `json:"link_label"`
	PublishedAt   string   `json:"published_at"`
	StartsAt      string   `json:"starts_at"`
	EndsAt        string   `json:"ends_at"`
	Read          bool     `json:"read"`
	AudienceRoles []string `json:"audience_roles"`
	Enabled       bool     `json:"enabled"`
	CreatedBy     string   `json:"created_by"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
}

type noticesJSONBody struct {
	Rows   []noticeJSON `json:"rows"`
	Unread int          `json:"unread"`
	Count  int          `json:"count"`
}

type feedbackJSONRow struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Category  string `json:"category"`
	Subject   string `json:"subject"`
	Message   string `json:"message"`
	Rating    int    `json:"rating"`
	Page      string `json:"page"`
	Status    string `json:"status"`
	Reply     string `json:"reply"`
	RepliedAt string `json:"replied_at"`
	CreatedAt string `json:"created_at"`
	UserID    string `json:"user_id"`
	UserEmail string `json:"user_email"`
	RepliedBy string `json:"replied_by"`
}

type feedbackListJSONBody struct {
	Rows  []feedbackJSONRow `json:"rows"`
	Count int               `json:"count"`
}

func noticeTitles(rows []noticeJSON) string {
	titles := make([]string, len(rows))
	for i, r := range rows {
		titles[i] = r.Title
	}
	return strings.Join(titles, ",")
}

func (e *consoleEnv) adminAuditActions(t *testing.T) []string {
	t.Helper()
	logs, err := e.db.ListAdminAudit(context.Background(), 200)
	if err != nil {
		t.Fatal(err)
	}
	actions := []string{}
	for _, l := range logs {
		actions = append(actions, l.Action)
	}
	return actions
}

func TestUserConsoleNoticesLifecycle(t *testing.T) {
	env := newConsoleEnv(t, nil)
	create := func(body map[string]any) noticeJSON {
		t.Helper()
		resp, raw := env.call(t, http.MethodPost, env.admin, "/admin/notices", body)
		var n noticeJSON
		if resp.StatusCode != 200 || json.Unmarshal(raw, &n) != nil || n.ID == "" {
			t.Fatalf("create notice: %d %s", resp.StatusCode, raw)
		}
		return n
	}
	now := time.Now().UTC()
	rfc := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }

	general := create(map[string]any{"title": "Maintenance tonight", "body": "The gateway restarts at 23:00.", "level": "warning", "link_url": "/app/console/docs", "link_label": "Details", "starts_at": rfc(-2 * time.Hour)})
	if !general.Enabled || general.Level != "warning" || general.AudienceRoles == nil || len(general.AudienceRoles) != 0 || general.CreatedBy == "" || general.CreatedAt == "" || general.StartsAt != rfc(-2*time.Hour) || general.EndsAt != "" {
		t.Fatalf("created notice = %+v", general)
	}
	pinned := create(map[string]any{"title": "New models", "body": "Three models were added.", "level": "info", "pinned": true, "link_url": "https://example.test/models"})
	create(map[string]any{"title": "Next month", "body": "Scheduled.", "level": "info", "starts_at": rfc(time.Hour)})
	create(map[string]any{"title": "Last week", "body": "Over.", "level": "info", "starts_at": rfc(-48 * time.Hour), "ends_at": rfc(-time.Hour)})
	create(map[string]any{"title": "Draft", "body": "Not published.", "level": "info", "enabled": false})
	create(map[string]any{"title": "Admins only", "body": "Rotate the gateway secret.", "level": "critical", "audience_roles": []string{"super_admin", " Team_Admin ", "super_admin"}})
	forDevelopers := create(map[string]any{"title": "For developers", "body": "SDK update.", "level": "success", "audience_roles": []string{"developer"}, "starts_at": rfc(-time.Minute), "ends_at": rfc(time.Hour)})

	// A developer sees what is published now and addressed to them: pinned first, then
	// newest publication first. Scheduled, expired, disabled and admin-only are absent.
	var mine noticesJSONBody
	env.getJSON(t, env.alice, "/me/notices", &mine)
	if noticeTitles(mine.Rows) != "New models,For developers,Maintenance tonight" || mine.Unread != 3 {
		t.Fatalf("developer sees %q, unread %d", noticeTitles(mine.Rows), mine.Unread)
	}
	if n := mine.Rows[2]; n.LinkURL != "/app/console/docs" || n.LinkLabel != "Details" || n.Level != "warning" || n.Read || n.PublishedAt != rfc(-2*time.Hour) || n.EndsAt != "" || n.Body != "The gateway restarts at 23:00." {
		t.Fatalf("notice row = %+v", n)
	}
	if n := mine.Rows[1]; n.PublishedAt != rfc(-time.Minute) || n.EndsAt != rfc(time.Hour) {
		t.Fatalf("scheduled row = %+v", n)
	}
	// The administrator, by role, sees the admin notice and not the developers' one.
	var admins noticesJSONBody
	env.getJSON(t, env.admin, "/me/notices", &admins)
	if noticeTitles(admins.Rows) != "New models,Admins only,Maintenance tonight" {
		t.Fatalf("administrator sees %q", noticeTitles(admins.Rows))
	}
	// limit pages the list; unread still counts everything visible.
	var page noticesJSONBody
	env.getJSON(t, env.alice, "/me/notices?limit=1", &page)
	if len(page.Rows) != 1 || page.Rows[0].ID != pinned.ID || page.Unread != 3 {
		t.Fatalf("limit=1: %+v", page)
	}

	// Reading is per user and idempotent.
	for range 2 {
		resp, body := env.call(t, http.MethodPost, env.alice, "/me/notices/"+general.ID+"/read", nil)
		if resp.StatusCode != 200 || strings.TrimSpace(string(body)) != `{"read":true}` {
			t.Fatalf("mark read: %d %s", resp.StatusCode, body)
		}
	}
	env.getJSON(t, env.alice, "/me/notices", &mine)
	if mine.Unread != 2 || !mine.Rows[2].Read || mine.Rows[0].Read {
		t.Fatalf("after reading: unread %d rows %+v", mine.Unread, mine.Rows)
	}
	var bobs noticesJSONBody
	env.getJSON(t, env.bob, "/me/notices", &bobs)
	if bobs.Unread != 3 || bobs.Rows[2].Read {
		t.Fatalf("bob's read state changed: %+v", bobs)
	}
	// A notice the caller cannot see cannot be marked: unknown, scheduled, other role.
	var all noticesJSONBody
	env.getJSON(t, env.admin, "/admin/notices", &all)
	if all.Count != 7 || len(all.Rows) != 7 {
		t.Fatalf("admin list: %d rows, count %d", len(all.Rows), all.Count)
	}
	hidden := map[string]string{}
	for _, n := range all.Rows {
		hidden[n.Title] = n.ID
	}
	for _, id := range []string{"ntc_unknown", hidden["Next month"], hidden["Admins only"], hidden["Draft"], hidden["Last week"]} {
		resp, body := env.call(t, http.MethodPost, env.alice, "/me/notices/"+id+"/read", nil)
		wantConsoleError(t, resp, body, http.StatusNotFound, "notice_not_found")
	}
	resp, body := env.call(t, http.MethodPost, env.alice, "/me/notices/"+general.ID, nil)
	wantConsoleError(t, resp, body, http.StatusBadRequest, "bad_request")
	// The audience was normalized when it was stored.
	for _, n := range all.Rows {
		if n.Title == "Admins only" && strings.Join(n.AudienceRoles, ",") != "super_admin,team_admin" {
			t.Fatalf("audience = %v", n.AudienceRoles)
		}
	}

	// Replace: the developers' notice becomes everyone's, pinned, and ends later.
	resp, body = env.call(t, http.MethodPut, env.admin, "/admin/notices/"+forDevelopers.ID,
		map[string]any{"title": "For everyone", "body": "SDK update.", "level": "success", "pinned": true, "ends_at": rfc(2 * time.Hour)})
	var replaced noticeJSON
	if resp.StatusCode != 200 || json.Unmarshal(body, &replaced) != nil || replaced.Title != "For everyone" || len(replaced.AudienceRoles) != 0 || !replaced.Enabled ||
		replaced.StartsAt != "" || replaced.CreatedAt != forDevelopers.CreatedAt || replaced.CreatedBy != forDevelopers.CreatedBy {
		t.Fatalf("replace: %d %s", resp.StatusCode, body)
	}
	env.getJSON(t, env.admin, "/me/notices", &admins)
	if !strings.Contains(noticeTitles(admins.Rows), "For everyone") {
		t.Fatalf("after replace the administrator sees %q", noticeTitles(admins.Rows))
	}
	// Delete: gone for readers, with its read marks.
	resp, body = env.call(t, http.MethodDelete, env.admin, "/admin/notices/"+general.ID, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"status":"deleted"`) {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	env.getJSON(t, env.alice, "/me/notices", &mine)
	if noticeTitles(mine.Rows) != "New models,For everyone" && noticeTitles(mine.Rows) != "For everyone,New models" || mine.Unread != 2 {
		t.Fatalf("after delete: %q unread %d", noticeTitles(mine.Rows), mine.Unread)
	}
	for _, c := range []struct{ method, path string }{{http.MethodDelete, "/admin/notices/" + general.ID}, {http.MethodPut, "/admin/notices/ntc_unknown"}} {
		resp, body := env.call(t, c.method, env.admin, c.path, map[string]any{"title": "x", "body": "", "level": "info"})
		wantConsoleError(t, resp, body, http.StatusNotFound, "notice_not_found")
	}

	// Validation of what an administrator may write.
	valid := func() map[string]any { return map[string]any{"title": "ok", "body": "ok", "level": "info"} }
	for name, tc := range map[string]struct {
		mutate func(map[string]any)
		code   string
	}{
		"no title":            {func(m map[string]any) { m["title"] = "  " }, "missing_title"},
		"long title":          {func(m map[string]any) { m["title"] = strings.Repeat("가", 121) }, "title_too_long"},
		"long body":           {func(m map[string]any) { m["body"] = strings.Repeat("b", 4001) }, "body_too_long"},
		"unknown level":       {func(m map[string]any) { m["level"] = "urgent" }, "invalid_level"},
		"script link":         {func(m map[string]any) { m["link_url"] = "javascript:alert(1)" }, "invalid_link_url"},
		"data link":           {func(m map[string]any) { m["link_url"] = "data:text/html,x" }, "invalid_link_url"},
		"scheme-relative":     {func(m map[string]any) { m["link_url"] = "//evil.example/x" }, "invalid_link_url"},
		"other path":          {func(m map[string]any) { m["link_url"] = "/admin/users" }, "invalid_link_url"},
		"upper-case scheme":   {func(m map[string]any) { m["link_url"] = "JAVASCRIPT:alert(1)" }, "invalid_link_url"},
		"link with a newline": {func(m map[string]any) { m["link_url"] = "https://example.test/\nx" }, "invalid_link_url"},
		"bad start":           {func(m map[string]any) { m["starts_at"] = "tomorrow" }, "invalid_starts_at"},
		"bad end":             {func(m map[string]any) { m["ends_at"] = "2026-13-40" }, "invalid_ends_at"},
		"window backwards":    {func(m map[string]any) { m["starts_at"], m["ends_at"] = rfc(time.Hour), rfc(time.Minute) }, "invalid_window"},
	} {
		body := valid()
		tc.mutate(body)
		for _, c := range []struct{ method, path string }{{http.MethodPost, "/admin/notices"}, {http.MethodPut, "/admin/notices/" + pinned.ID}} {
			resp, raw := env.call(t, c.method, env.admin, c.path, body)
			if resp.StatusCode != 400 {
				t.Fatalf("%s (%s): status %d: %s", name, c.method, resp.StatusCode, raw)
			}
			wantConsoleError(t, resp, raw, http.StatusBadRequest, tc.code)
		}
	}
	// A title of exactly 120 characters and a body of exactly 4000 are accepted, counted
	// in characters and not bytes; an http link is too.
	edge := valid()
	edge["title"], edge["body"], edge["link_url"] = strings.Repeat("가", 120), strings.Repeat("나", 4000), "http://intranet.example.test/notice"
	if resp, raw := env.call(t, http.MethodPost, env.admin, "/admin/notices", edge); resp.StatusCode != 200 {
		t.Fatalf("longest valid notice: %d %s", resp.StatusCode, raw)
	}
	resp, body = env.call(t, http.MethodPost, env.admin, "/admin/notices", "{")
	wantConsoleError(t, resp, body, http.StatusBadRequest, "invalid_body")

	// Every mutation was recorded, and nothing that was refused.
	actions := strings.Join(env.adminAuditActions(t), ",")
	if strings.Count(actions, "notice.create") != 8 || strings.Count(actions, "notice.update") != 1 || strings.Count(actions, "notice.delete") != 1 {
		t.Fatalf("audit actions = %s", actions)
	}
}

// The administration endpoints answer only to an administrator: reading needs admin:read
// and every change admin:write. Like every other /admin route of the gateway, a caller
// without the scope is refused with 401 invalid_api_key.
func TestUserConsoleAdminEndpointsRequireAdminScopes(t *testing.T) {
	env := newConsoleEnv(t, nil)
	resp, raw := env.call(t, http.MethodPost, env.admin, "/admin/notices", map[string]any{"title": "seed", "body": "", "level": "info"})
	var notice noticeJSON
	if resp.StatusCode != 200 || json.Unmarshal(raw, &notice) != nil {
		t.Fatalf("seed notice: %d %s", resp.StatusCode, raw)
	}
	resp, raw = env.call(t, http.MethodPost, env.alice, "/me/feedback", map[string]any{"kind": "inquiry", "category": "key", "message": "How do I rotate my key?"})
	var feedback feedbackJSONRow
	if resp.StatusCode != 201 || json.Unmarshal(raw, &feedback) != nil {
		t.Fatalf("seed feedback: %d %s", resp.StatusCode, raw)
	}
	auditBefore := len(env.adminAuditActions(t))

	type request struct {
		method, path string
		body         any
	}
	reads := []request{
		{http.MethodGet, "/admin/notices", nil}, {http.MethodGet, "/admin/feedback", nil}, {http.MethodGet, "/admin/feedback/summary", nil},
	}
	writes := []request{
		{http.MethodPost, "/admin/notices", map[string]any{"title": "x", "body": "", "level": "info"}},
		{http.MethodPut, "/admin/notices/" + notice.ID, map[string]any{"title": "changed", "body": "", "level": "info"}},
		{http.MethodDelete, "/admin/notices/" + notice.ID, nil},
		{http.MethodPatch, "/admin/feedback/" + feedback.ID, map[string]any{"status": "closed"}},
	}
	// A developer session, a developer's proxy key and no credential at all: refused
	// everywhere, before anything is read or changed. The session is signed in and only
	// lacks the scope, so it is told 403; the others are not an admin credential at all.
	for _, token := range []string{env.alice, env.aliceKey1, ""} {
		status, code := http.StatusUnauthorized, "invalid_api_key"
		if token == env.alice {
			status, code = http.StatusForbidden, "forbidden"
		}
		for _, r := range append(append([]request{}, reads...), writes...) {
			resp, body := env.call(t, r.method, token, r.path, r.body)
			wantConsoleError(t, resp, body, status, code)
			if strings.Contains(string(body), "seed") || strings.Contains(string(body), "rotate") {
				t.Fatalf("%s %s leaked content to a non-administrator: %s", r.method, r.path, body)
			}
		}
	}
	// admin:read alone reads and cannot change.
	for _, r := range reads {
		if resp, body := env.call(t, r.method, env.reader, r.path, nil); resp.StatusCode != 200 {
			t.Fatalf("admin:read %s %s: %d %s", r.method, r.path, resp.StatusCode, body)
		}
	}
	for _, r := range writes {
		resp, body := env.call(t, r.method, env.reader, r.path, r.body)
		wantConsoleError(t, resp, body, http.StatusForbidden, "forbidden")
	}
	// Nothing changed and nothing was audited by the refused calls.
	var notices noticesJSONBody
	env.getJSON(t, env.admin, "/admin/notices", &notices)
	var list feedbackListJSONBody
	env.getJSON(t, env.admin, "/admin/feedback", &list)
	if notices.Count != 1 || notices.Rows[0].Title != "seed" || list.Count != 1 || list.Rows[0].Status != "open" || len(env.adminAuditActions(t)) != auditBefore {
		t.Fatalf("refused calls changed state: notices %+v feedback %+v", notices.Rows, list.Rows)
	}
	// admin:write changes, and each change is audited.
	for _, r := range []request{writes[1], writes[3], writes[2]} {
		if resp, body := env.call(t, r.method, env.admin, r.path, r.body); resp.StatusCode != 200 {
			t.Fatalf("admin:write %s %s: %d %s", r.method, r.path, resp.StatusCode, body)
		}
	}
	actions := env.adminAuditActions(t)
	if len(actions) != auditBefore+3 {
		t.Fatalf("audit actions = %v", actions)
	}
	// Methods the routes do not serve.
	for _, r := range []request{{http.MethodDelete, "/admin/notices", nil}, {http.MethodPost, "/admin/feedback", nil}, {http.MethodPost, "/admin/feedback/summary", nil}, {http.MethodDelete, "/admin/feedback/" + feedback.ID, nil}} {
		resp, body := env.call(t, r.method, env.admin, r.path, nil)
		wantConsoleError(t, resp, body, http.StatusMethodNotAllowed, "method_not_allowed")
	}
}

func TestUserConsoleFeedbackAndInquiries(t *testing.T) {
	env := newConsoleEnv(t, nil)
	// A Mattermost webhook that records what it is sent.
	var hookMu sync.Mutex
	var hookBodies []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		hookMu.Lock()
		hookBodies = append(hookBodies, string(raw))
		hookMu.Unlock()
	}))
	defer hook.Close()
	resp, body := env.call(t, http.MethodPost, env.admin, "/admin/notifications/mattermost", map[string]any{"enabled": true, "webhook_url": hook.URL + "/hooks/abc", "events": []string{"inquiry"}})
	if resp.StatusCode != 200 {
		t.Fatalf("configure mattermost: %d %s", resp.StatusCode, body)
	}

	// A secret pasted into the text. Assembled so the source holds no token-shaped literal.
	secret := "sk" + "-" + strings.Repeat("a1B2c3D4", 5)
	post := func(token string, payload map[string]any) (*http.Response, []byte) {
		t.Helper()
		return env.call(t, http.MethodPost, token, "/me/feedback", payload)
	}
	resp, body = post(env.alice, map[string]any{"kind": "feedback", "category": "ui", "subject": "  Usage table  ", "message": " The table is cramped on small screens. ", "rating": 4, "page": "/app/console/usage"})
	var first feedbackJSONRow
	if resp.StatusCode != 201 || json.Unmarshal(body, &first) != nil {
		t.Fatalf("create feedback: %d %s", resp.StatusCode, body)
	}
	if first.ID == "" || first.Kind != "feedback" || first.Category != "ui" || first.Subject != "Usage table" || first.Message != "The table is cramped on small screens." ||
		first.Rating != 4 || first.Page != "/app/console/usage" || first.Status != "open" || first.Reply != "" || first.RepliedAt != "" || first.CreatedAt == "" || first.UserID != "" {
		t.Fatalf("created feedback = %+v", first)
	}
	resp, body = post(env.alice, map[string]any{"kind": "inquiry", "category": "key", "subject": "Key " + secret + " stopped working", "message": "My key " + secret + " returns 401 since this morning."})
	var inquiry feedbackJSONRow
	if resp.StatusCode != 201 || json.Unmarshal(body, &inquiry) != nil {
		t.Fatalf("create inquiry: %d %s", resp.StatusCode, body)
	}
	// The pasted secret is masked in what is returned, in what is stored, and in what
	// an administrator reads; the words around it survive.
	if strings.Contains(string(body), secret) || !strings.Contains(inquiry.Message, "returns 401 since this morning.") || !strings.Contains(inquiry.Subject, "stopped working") || inquiry.Rating != 0 {
		t.Fatalf("inquiry was not redacted: %s", body)
	}
	stored, _, err := env.db.GetUserFeedback(context.Background(), inquiry.ID)
	if err != nil || strings.Contains(stored.Message+stored.Subject, secret) || stored.UserID != aliceUser {
		t.Fatalf("stored inquiry = %+v (err %v)", stored, err)
	}
	// The notification names the category and the redacted subject, never the message.
	waitFor(t, 5*time.Second, func() bool { hookMu.Lock(); defer hookMu.Unlock(); return len(hookBodies) == 1 })
	hookMu.Lock()
	sent := hookBodies[0]
	hookMu.Unlock()
	if !strings.Contains(sent, "[key]") || !strings.Contains(sent, "stopped working") || !strings.Contains(sent, inquiry.ID) || strings.Contains(sent, secret) || strings.Contains(sent, "returns 401") {
		t.Fatalf("mattermost payload = %s", sent)
	}

	// Validation.
	for name, tc := range map[string]struct {
		payload map[string]any
		code    string
	}{
		"unknown kind":            {map[string]any{"kind": "complaint", "category": "ui", "message": "x"}, "invalid_kind"},
		"category of other kind":  {map[string]any{"kind": "feedback", "category": "billing", "message": "x"}, "invalid_category"},
		"inquiry with ui":         {map[string]any{"kind": "inquiry", "category": "ui", "message": "x"}, "invalid_category"},
		"empty message":           {map[string]any{"kind": "feedback", "category": "ui", "message": "   "}, "missing_message"},
		"message of 4001":         {map[string]any{"kind": "feedback", "category": "ui", "message": strings.Repeat("가", 4001)}, "message_too_long"},
		"subject of 161":          {map[string]any{"kind": "feedback", "category": "ui", "message": "x", "subject": strings.Repeat("s", 161)}, "subject_too_long"},
		"rating 0":                {map[string]any{"kind": "feedback", "category": "ui", "message": "x", "rating": 0}, "invalid_rating"},
		"rating 6":                {map[string]any{"kind": "feedback", "category": "ui", "message": "x", "rating": 6}, "invalid_rating"},
		"rating on an inquiry":    {map[string]any{"kind": "inquiry", "category": "key", "message": "x", "rating": 3}, "invalid_rating"},
		"long page":               {map[string]any{"kind": "feedback", "category": "ui", "message": "x", "page": strings.Repeat("p", 201)}, "page_too_long"},
		"message is not a string": {map[string]any{"kind": "feedback", "category": "ui", "message": 5}, "invalid_body"},
	} {
		resp, body := post(env.alice, tc.payload)
		if resp.StatusCode != 400 {
			t.Fatalf("%s: status %d: %s", name, resp.StatusCode, body)
		}
		wantConsoleError(t, resp, body, http.StatusBadRequest, tc.code)
	}
	// Refused submissions did not notify and do not count against the hourly limit.
	// The longest valid message is accepted, counted in characters.
	if resp, body := post(env.alice, map[string]any{"kind": "feedback", "category": "other", "message": strings.Repeat("가", 4000), "subject": strings.Repeat("s", 160)}); resp.StatusCode != 201 {
		t.Fatalf("longest valid feedback: %d %s", resp.StatusCode, body)
	}
	// Bob writes one, so there is something of someone else's to not see.
	if resp, body := post(env.bob, map[string]any{"kind": "inquiry", "category": "billing", "subject": "Invoice", "message": "Where is my invoice?"}); resp.StatusCode != 201 {
		t.Fatalf("bob's inquiry: %d %s", resp.StatusCode, body)
	}

	// Her list: her three, newest first, and none of bob's. Parameters cannot widen it.
	var mine feedbackListJSONBody
	env.getJSON(t, env.alice, "/me/feedback", &mine)
	if mine.Count != 3 || len(mine.Rows) != 3 || mine.Rows[2].ID != first.ID || mine.Rows[1].ID != inquiry.ID {
		t.Fatalf("own list = %+v", mine)
	}
	for _, query := range []string{"?user_id=" + bobUser, "?kind=inquiry&user_id=" + bobUser} {
		var widened feedbackListJSONBody
		env.getJSON(t, env.alice, "/me/feedback"+query, &widened)
		for _, r := range widened.Rows {
			if r.Subject == "Invoice" {
				t.Fatalf("%s returned bob's inquiry", query)
			}
		}
	}
	var inquiries, paged feedbackListJSONBody
	env.getJSON(t, env.alice, "/me/feedback?kind=inquiry", &inquiries)
	env.getJSON(t, env.alice, "/me/feedback?limit=1&offset=2", &paged)
	if inquiries.Count != 1 || inquiries.Rows[0].ID != inquiry.ID || paged.Count != 3 || len(paged.Rows) != 1 || paged.Rows[0].ID != first.ID {
		t.Fatalf("filters: inquiries %+v paged %+v", inquiries, paged)
	}
	resp, body = env.call(t, http.MethodGet, env.alice, "/me/feedback?kind=other", nil)
	wantConsoleError(t, resp, body, http.StatusBadRequest, "invalid_kind")

	// Administration: everyone's, with the author's email, filterable.
	var all, byStatus, search, byKind feedbackListJSONBody
	env.getJSON(t, env.admin, "/admin/feedback", &all)
	env.getJSON(t, env.admin, "/admin/feedback?status=answered", &byStatus)
	env.getJSON(t, env.admin, "/admin/feedback?q=BOB@example", &search)
	env.getJSON(t, env.admin, "/admin/feedback?kind=inquiry&limit=1&offset=1", &byKind)
	if all.Count != 4 || all.Rows[0].UserEmail != "bob@example.test" || all.Rows[0].UserID != bobUser || byStatus.Count != 0 ||
		search.Count != 1 || search.Rows[0].Subject != "Invoice" || byKind.Count != 2 || len(byKind.Rows) != 1 || byKind.Rows[0].ID != inquiry.ID {
		t.Fatalf("admin lists: all %d, answered %d, search %+v, inquiries %+v", all.Count, byStatus.Count, search.Rows, byKind.Rows)
	}
	for path, code := range map[string]string{"/admin/feedback?kind=x": "invalid_kind", "/admin/feedback?status=done": "invalid_status", "/admin/feedback?limit=500": "invalid_limit"} {
		resp, body := env.call(t, http.MethodGet, env.admin, path, nil)
		wantConsoleError(t, resp, body, http.StatusBadRequest, code)
	}

	// The administrator takes the inquiry, then answers it; the reply is redacted too.
	resp, body = env.call(t, http.MethodPatch, env.admin, "/admin/feedback/"+inquiry.ID, map[string]any{"status": "in_progress"})
	var taken feedbackJSONRow
	if resp.StatusCode != 200 || json.Unmarshal(body, &taken) != nil || taken.Status != "in_progress" || taken.Reply != "" || taken.RepliedAt != "" || taken.UserEmail != "alice@example.test" {
		t.Fatalf("take: %d %s", resp.StatusCode, body)
	}
	resp, body = env.call(t, http.MethodPatch, env.admin, "/admin/feedback/"+inquiry.ID, map[string]any{"reply": "The key was rotated; use the new one, not " + secret + "."})
	var answered feedbackJSONRow
	if resp.StatusCode != 200 || json.Unmarshal(body, &answered) != nil || answered.Status != "answered" || answered.RepliedAt == "" || answered.RepliedBy == "" ||
		!strings.HasPrefix(answered.Reply, "The key was rotated; use the new one, not ") || strings.Contains(string(body), secret) {
		t.Fatalf("answer: %d %s", resp.StatusCode, body)
	}
	// She sees the reply and the status; bob does not see her inquiry at all.
	env.getJSON(t, env.alice, "/me/feedback?kind=inquiry", &inquiries)
	if r := inquiries.Rows[0]; r.Status != "answered" || r.Reply != answered.Reply || r.RepliedAt != answered.RepliedAt || r.RepliedBy != "" || r.UserEmail != "" {
		t.Fatalf("the author sees %+v", r)
	}
	var bobs feedbackListJSONBody
	env.getJSON(t, env.bob, "/me/feedback", &bobs)
	if bobs.Count != 1 || bobs.Rows[0].Subject != "Invoice" || bobs.Rows[0].Reply != "" {
		t.Fatalf("bob sees %+v", bobs)
	}
	// A status and a reply together keep the status that was asked for.
	resp, body = env.call(t, http.MethodPatch, env.admin, "/admin/feedback/"+first.ID, map[string]any{"status": "closed", "reply": "Thanks, fixed in the next release."})
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"status":"closed"`) {
		t.Fatalf("close with a reply: %d %s", resp.StatusCode, body)
	}
	for name, tc := range map[string]struct {
		id     string
		body   any
		status int
		code   string
	}{
		"unknown status": {inquiry.ID, map[string]any{"status": "done"}, 400, "invalid_status"},
		"long reply":     {inquiry.ID, map[string]any{"reply": strings.Repeat("가", 4001)}, 400, "reply_too_long"},
		"nothing":        {inquiry.ID, map[string]any{}, 400, "empty_update"},
		"not JSON":       {inquiry.ID, "[", 400, "invalid_body"},
		"unknown id":     {"fb_unknown", map[string]any{"status": "closed"}, 404, "feedback_not_found"},
	} {
		resp, body := env.call(t, http.MethodPatch, env.admin, "/admin/feedback/"+tc.id, tc.body)
		if resp.StatusCode != tc.status {
			t.Fatalf("%s: status %d: %s", name, resp.StatusCode, body)
		}
		wantConsoleError(t, resp, body, tc.status, tc.code)
	}

	var summary struct {
		Rows []struct {
			Kind   string `json:"kind"`
			Status string `json:"status"`
			Count  int    `json:"count"`
		} `json:"rows"`
		Total int `json:"total"`
	}
	env.getJSON(t, env.admin, "/admin/feedback/summary", &summary)
	got := map[string]int{}
	for _, r := range summary.Rows {
		got[r.Kind+"/"+r.Status] = r.Count
	}
	if summary.Total != 4 || len(got) != 4 || got["feedback/closed"] != 1 || got["feedback/open"] != 1 || got["inquiry/answered"] != 1 || got["inquiry/open"] != 1 {
		t.Fatalf("summary = %+v", summary)
	}
	// The audit trail records that the submissions changed, not what was written.
	audits, err := env.db.ListAdminAudit(context.Background(), 50)
	if err != nil {
		t.Fatal(err)
	}
	updates := 0
	for _, a := range audits {
		if a.Action == "feedback.update" {
			updates++
			if strings.Contains(a.AfterValue, "rotated") || strings.Contains(a.AfterValue, secret) {
				t.Fatalf("audit holds the reply text: %s", a.AfterValue)
			}
		}
	}
	if updates != 3 {
		t.Fatalf("%d feedback updates audited", updates)
	}

	// The hourly limit: ten an hour per user. She has sent three; seven more pass and
	// the next is refused, while bob is unaffected. The refused one is not stored.
	for i := 0; i < 7; i++ {
		if resp, body := post(env.alice, map[string]any{"kind": "feedback", "category": "other", "message": "more"}); resp.StatusCode != 201 {
			t.Fatalf("submission %d: %d %s", i+4, resp.StatusCode, body)
		}
	}
	resp, body = post(env.alice, map[string]any{"kind": "inquiry", "category": "error", "message": "one too many"})
	wantConsoleError(t, resp, body, http.StatusTooManyRequests, "feedback_rate_limited")
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("429 without Retry-After")
	}
	if resp, body := post(env.bob, map[string]any{"kind": "feedback", "category": "ui", "message": "bob can still write"}); resp.StatusCode != 201 {
		t.Fatalf("bob after alice's limit: %d %s", resp.StatusCode, body)
	}
	env.getJSON(t, env.alice, "/me/feedback?limit=200", &mine)
	if mine.Count != 10 {
		t.Fatalf("stored %d of alice's submissions", mine.Count)
	}
	// Only the two inquiries that were stored notified; the refused one did not.
	waitFor(t, 5*time.Second, func() bool { hookMu.Lock(); defer hookMu.Unlock(); return len(hookBodies) == 2 })
	time.Sleep(100 * time.Millisecond)
	hookMu.Lock()
	defer hookMu.Unlock()
	if len(hookBodies) != 2 || !strings.Contains(hookBodies[1], "[billing] `Invoice`") || strings.Contains(strings.Join(hookBodies, ""), "Where is my invoice") {
		t.Fatalf("mattermost payloads = %v", hookBodies)
	}
}

// With the inquiry category muted, or notifications off, nothing is sent.
func TestUserConsoleInquiryNotificationIsGatedLikeOtherCategories(t *testing.T) {
	env := newConsoleEnv(t, nil)
	var mu sync.Mutex
	calls := 0
	hook := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { mu.Lock(); calls++; mu.Unlock() }))
	defer hook.Close()
	inquire := func() {
		t.Helper()
		if resp, body := env.call(t, http.MethodPost, env.alice, "/me/feedback", map[string]any{"kind": "inquiry", "category": "other", "message": "hello"}); resp.StatusCode != 201 {
			t.Fatalf("inquiry: %d %s", resp.StatusCode, body)
		}
	}
	configure := func(enabled bool, events []string) {
		t.Helper()
		if resp, body := env.call(t, http.MethodPost, env.admin, "/admin/notifications/mattermost", map[string]any{"enabled": enabled, "webhook_url": hook.URL + "/hooks/abc", "events": events}); resp.StatusCode != 200 {
			t.Fatalf("configure mattermost: %d %s", resp.StatusCode, body)
		}
	}
	inquire() // not configured at all
	configure(true, []string{"cost", "provider"})
	inquire() // enabled, but this category is muted
	configure(false, []string{"inquiry"})
	inquire() // category on, notifications off
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	muted := calls
	mu.Unlock()
	if muted != 0 {
		t.Fatalf("%d notifications sent while muted", muted)
	}
	configure(true, []string{"inquiry"})
	inquire()
	waitFor(t, 5*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return calls == 1 })
}

// A team_admin administers its own team: it reads and answers only the feedback and
// inquiries of users in that team, and the summary counts only those. Roles without a
// team scope keep the full view. Notices are global, so a team-scoped administrator may
// read them but not create, change or delete them, even when it holds admin:write.
func TestUserConsoleSupportAdminIsTeamScopedForTeamAdmins(t *testing.T) {
	env := newConsoleEnv(t, nil)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, team := range []string{aliceTeam, bobTeam} {
		if err := env.db.UpsertAuthTeam(ctx, store.AuthTeam{ID: team, Name: team, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	for user, team := range map[string]string{aliceUser: aliceTeam, bobUser: bobTeam} {
		if err := env.db.SetUserTeam(ctx, user, team, "member"); err != nil {
			t.Fatal(err)
		}
	}
	submit := func(token string, payload map[string]any) feedbackJSONRow {
		t.Helper()
		resp, body := env.call(t, http.MethodPost, token, "/me/feedback", payload)
		var row feedbackJSONRow
		if resp.StatusCode != 201 || json.Unmarshal(body, &row) != nil {
			t.Fatalf("submit: %d %s", resp.StatusCode, body)
		}
		return row
	}
	aliceInquiry := submit(env.alice, map[string]any{"kind": "inquiry", "category": "key", "subject": "alice key", "message": "my key"})
	submit(env.alice, map[string]any{"kind": "feedback", "category": "ui", "message": "nice"})
	bobInquiry := submit(env.bob, map[string]any{"kind": "inquiry", "category": "billing", "subject": "bob private", "message": "my invoice"})

	teamAdmin := func(subject, team string, extra ...string) string {
		t.Helper()
		if err := env.db.CreateAuthUser(ctx, store.AuthUser{ID: subject, Email: subject + "@example.test", Name: subject, Role: "team_admin", PasswordHash: "x"}); err != nil {
			t.Fatal(err)
		}
		scopes := append(append([]string{}, roleScopes["team_admin"]...), extra...)
		return issueLLMScopedTestToken(t, env.db, env.server, subject, "team_admin", team, scopes, now)
	}
	red := teamAdmin("usr_ta_red", aliceTeam)
	redWriter := teamAdmin("usr_ta_red_writer", aliceTeam, "admin:write")
	teamless := teamAdmin("usr_ta_none", "")

	var list feedbackListJSONBody
	for _, token := range []string{red, redWriter} {
		resp, body := env.call(t, http.MethodGet, token, "/admin/feedback", nil)
		if resp.StatusCode != 200 || json.Unmarshal(body, &list) != nil {
			t.Fatalf("team_admin list: %d %s", resp.StatusCode, body)
		}
		if list.Count != 2 || len(list.Rows) != 2 || strings.Contains(string(body), "bob@example.test") || strings.Contains(string(body), "bob private") {
			t.Fatalf("team_admin of %s lists %s", aliceTeam, body)
		}
		for _, r := range list.Rows {
			if r.UserID != aliceUser {
				t.Fatalf("team_admin sees a row of %s", r.UserID)
			}
		}
	}
	env.getJSON(t, red, "/admin/feedback?q=bob", &list)
	if list.Count != 0 {
		t.Fatalf("a search reaches outside the team: %+v", list)
	}
	env.getJSON(t, teamless, "/admin/feedback", &list)
	if list.Count != 0 || len(list.Rows) != 0 {
		t.Fatalf("a team_admin without a team sees %+v", list)
	}
	var summary struct {
		Total int `json:"total"`
	}
	env.getJSON(t, red, "/admin/feedback/summary", &summary)
	if summary.Total != 2 {
		t.Fatalf("team summary total = %d", summary.Total)
	}
	env.getJSON(t, teamless, "/admin/feedback/summary", &summary)
	if summary.Total != 0 {
		t.Fatalf("teamless summary total = %d", summary.Total)
	}

	// Answering: its own team's inquiry, yes; another team's is not found, and unchanged.
	resp, body := env.call(t, http.MethodPatch, red, "/admin/feedback/"+bobInquiry.ID, map[string]any{"reply": "not yours"})
	wantConsoleError(t, resp, body, http.StatusNotFound, "feedback_not_found")
	if stored, _, err := env.db.GetUserFeedback(ctx, bobInquiry.ID); err != nil || stored.Reply != "" || stored.Status != "open" {
		t.Fatalf("bob's inquiry after a foreign team_admin's reply: %+v (err %v)", stored, err)
	}
	resp, body = env.call(t, http.MethodPatch, red, "/admin/feedback/"+aliceInquiry.ID, map[string]any{"reply": "rotated"})
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"status":"answered"`) {
		t.Fatalf("team_admin answering its own team: %d %s", resp.StatusCode, body)
	}
	resp, body = env.call(t, http.MethodPatch, teamless, "/admin/feedback/"+aliceInquiry.ID, map[string]any{"status": "closed"})
	wantConsoleError(t, resp, body, http.StatusNotFound, "feedback_not_found")

	// Roles without a team scope keep everything.
	for _, token := range []string{env.admin, env.reader} {
		env.getJSON(t, token, "/admin/feedback", &list)
		env.getJSON(t, token, "/admin/feedback/summary", &summary)
		if list.Count != 3 || summary.Total != 3 {
			t.Fatalf("unscoped admin sees %d rows, summary %d", list.Count, summary.Total)
		}
	}

	// Notices: readable, never writable by a team-scoped administrator.
	notice := map[string]any{"title": "Maintenance", "body": "tonight", "level": "info"}
	resp, body = env.call(t, http.MethodPost, env.admin, "/admin/notices", notice)
	var created noticeJSON
	if resp.StatusCode != 200 || json.Unmarshal(body, &created) != nil {
		t.Fatalf("admin creates a notice: %d %s", resp.StatusCode, body)
	}
	// Without admin:write the scope check refuses first; with it, the team scope does.
	for token, code := range map[string]string{red: "forbidden", redWriter: "notice_scope_denied"} {
		if resp, body := env.call(t, http.MethodGet, token, "/admin/notices", nil); resp.StatusCode != 200 {
			t.Fatalf("team_admin reads notices: %d %s", resp.StatusCode, body)
		}
		resp, body := env.call(t, http.MethodPost, token, "/admin/notices", notice)
		wantConsoleError(t, resp, body, http.StatusForbidden, code)
		resp, body = env.call(t, http.MethodPut, token, "/admin/notices/"+created.ID, map[string]any{"title": "Hijacked", "level": "critical"})
		wantConsoleError(t, resp, body, http.StatusForbidden, code)
		resp, body = env.call(t, http.MethodDelete, token, "/admin/notices/"+created.ID, nil)
		wantConsoleError(t, resp, body, http.StatusForbidden, code)
	}
	all, err := env.db.ListNotices(ctx)
	if err != nil || len(all) != 1 || all[0].Title != "Maintenance" {
		t.Fatalf("notices after team_admin attempts: %+v (err %v)", all, err)
	}
}

// The subject of an inquiry is user text posted to a shared channel. It is shown inside
// an inline code span, where Mattermost renders no mention, link, image or emphasis, and
// it cannot leave that span: backticks and line breaks are removed and it is shortened.
func TestMattermostInquiryTextNeutralisesTheSubject(t *testing.T) {
	hostile := "@channel @all hi [click](https://evil.example/x) ![p](https://evil.example/p.png) `code` **bold**\nsecond line\r\n<!here> " + strings.Repeat("가", 200)
	text := mattermostInquiryText("key", hostile, "fb_1")
	if strings.Count(text, "`") != 2 || strings.ContainsAny(text, "\r\n") {
		t.Fatalf("subject escapes its code span: %q", text)
	}
	start, end := strings.Index(text, "`"), strings.LastIndex(text, "`")
	span := text[start+1 : end]
	if outside := text[:start] + text[end+1:]; strings.Contains(outside, "@") || strings.Contains(outside, "](") || strings.Contains(outside, "<!") {
		t.Fatalf("user text outside the code span: %q", text)
	}
	if n := utf8.RuneCountInString(span); n > mattermostSubjectMaxRunes+1 || !strings.HasSuffix(span, "…") {
		t.Fatalf("span of %d runes: %q", n, span)
	}
	if !strings.HasPrefix(text, "새 문의 접수 [key] ") || !strings.HasSuffix(text, " (id fb_1)") || !strings.Contains(span, "@channel") {
		t.Fatalf("text = %q", text)
	}
	// A subject that is only backticks and spaces, or none at all, gets the placeholder.
	for _, subject := range []string{"", "  ``` \n "} {
		if got := mattermostInquiryText("other", subject, "fb_2"); got != "새 문의 접수 [other] (제목 없음) (id fb_2)" {
			t.Fatalf("empty subject %q: %q", subject, got)
		}
	}
}

// Inquiry notices are new. A deployment that never saved its event selection has every
// older category on by default; inquiries must not join them silently on upgrade.
func TestMattermostInquiryCategoryIsOptIn(t *testing.T) {
	unsaved := mattermostSnapshotFromFlags(map[string]store.RuntimeFlag{})
	for _, category := range []string{"cost", "secret", "approval", "provider"} {
		if !unsaved.events[category] {
			t.Fatalf("default %s is off", category)
		}
	}
	if unsaved.events["inquiry"] {
		t.Fatal("inquiry notices are on without being chosen")
	}
	saved := mattermostSnapshotFromFlags(map[string]store.RuntimeFlag{"mattermost_events": {Key: "mattermost_events", Value: "cost,inquiry"}})
	if !saved.events["inquiry"] || !saved.events["cost"] || saved.events["secret"] {
		t.Fatalf("saved selection = %v", saved.events)
	}
	if view := mattermostConfigView(unsaved); !containsString(view["available_events"].([]string), "inquiry") || containsString(view["events"].([]string), "inquiry") {
		t.Fatalf("view = %v", view)
	}
}
