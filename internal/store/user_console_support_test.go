package store

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNoticesWindowAudienceReadMarksAndDelete(t *testing.T) {
	db := openStoreForTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	add := func(n Notice) {
		t.Helper()
		if n.CreatedAt.IsZero() {
			n.CreatedAt = now.Add(-48 * time.Hour)
		}
		n.UpdatedAt = n.CreatedAt
		if n.Level == "" {
			n.Level = "info"
		}
		if err := db.InsertNotice(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	add(Notice{ID: "open", Title: "everyone", Enabled: true})
	add(Notice{ID: "pinned", Title: "pinned", Enabled: true, Pinned: true, CreatedAt: now.Add(-72 * time.Hour)})
	add(Notice{ID: "newer", Title: "started an hour ago", Enabled: true, StartsAt: now.Add(-time.Hour)})
	add(Notice{ID: "future", Title: "not yet", Enabled: true, StartsAt: now.Add(time.Hour)})
	add(Notice{ID: "expired", Title: "over", Enabled: true, EndsAt: now.Add(-time.Minute)})
	add(Notice{ID: "ends-now", Title: "ends this instant", Enabled: true, EndsAt: now})
	add(Notice{ID: "disabled", Title: "off", Enabled: false})
	add(Notice{ID: "admins", Title: "admins only", Enabled: true, AudienceRoles: []string{"super_admin", "Team_Admin"}, LinkURL: "/app/system/support", LinkLabel: "open"})

	ids := func(rows []VisibleNotice) string {
		out := make([]string, len(rows))
		for i, r := range rows {
			out[i] = r.ID
		}
		return strings.Join(out, ",")
	}
	// Pinned first, then by publication time (the start, or the creation), newest first.
	developer, err := db.VisibleNotices(ctx, "user-a", "developer", now)
	if err != nil || ids(developer) != "pinned,newer,open" {
		t.Fatalf("developer sees %q (err %v)", ids(developer), err)
	}
	admin, err := db.VisibleNotices(ctx, "user-z", "team_admin", now)
	if err != nil || ids(admin) != "pinned,newer,open,admins" && ids(admin) != "pinned,newer,admins,open" {
		t.Fatalf("team_admin sees %q (err %v)", ids(admin), err)
	}
	if later, _ := db.VisibleNotices(ctx, "user-a", "developer", now.Add(2*time.Hour)); ids(later) != "pinned,future,newer,open" {
		t.Fatalf("two hours later the developer sees %q", ids(later))
	}

	// Read marks are per user, idempotent, and removed with the notice.
	for range 2 {
		if err := db.MarkNoticeRead(ctx, "open", "user-a", now); err != nil {
			t.Fatal(err)
		}
	}
	mine, _ := db.VisibleNotices(ctx, "user-a", "developer", now)
	theirs, _ := db.VisibleNotices(ctx, "user-b", "developer", now)
	if !mine[2].Read || mine[0].Read || theirs[2].Read {
		t.Fatalf("read marks: mine=%v theirs=%v", mine[2].Read, theirs[2].Read)
	}

	got, found, err := db.GetNotice(ctx, "admins")
	if err != nil || !found || got.LinkURL != "/app/system/support" || len(got.AudienceRoles) != 2 || !got.CreatedAt.Equal(now.Add(-48*time.Hour)) {
		t.Fatalf("get = %+v found=%v err=%v", got, found, err)
	}
	got.Title, got.AudienceRoles, got.EndsAt, got.UpdatedAt = "renamed", nil, now.Add(time.Hour), now
	if updated, err := db.UpdateNotice(ctx, got); err != nil || !updated {
		t.Fatalf("update: %v %v", updated, err)
	}
	if again, _, _ := db.GetNotice(ctx, "admins"); again.Title != "renamed" || len(again.AudienceRoles) != 0 || !again.EndsAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("after update = %+v", again)
	}
	if updated, err := db.UpdateNotice(ctx, Notice{ID: "absent", UpdatedAt: now}); err != nil || updated {
		t.Fatalf("update of a missing notice: %v %v", updated, err)
	}
	if all, err := db.ListNotices(ctx); err != nil || len(all) != 8 {
		t.Fatalf("list = %d (err %v)", len(all), err)
	}
	if deleted, err := db.DeleteNotice(ctx, "open"); err != nil || !deleted {
		t.Fatalf("delete: %v %v", deleted, err)
	}
	if deleted, err := db.DeleteNotice(ctx, "open"); err != nil || deleted {
		t.Fatalf("second delete: %v %v", deleted, err)
	}
	var marks int
	if err := db.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notice_reads`).Scan(&marks); err != nil || marks != 0 {
		t.Fatalf("read marks left behind: %d (err %v)", marks, err)
	}
}

func TestUserFeedbackLimitOwnershipAdminAndErasure(t *testing.T) {
	db := openStoreForTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	for _, u := range []AuthUser{{ID: "user-a", Email: "alice@example.test"}, {ID: "user-b", Email: "bob@example.test"}} {
		u.PasswordHash = "x"
		if err := db.CreateAuthUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	insert := func(f UserFeedback, limit int) bool {
		t.Helper()
		f.UpdatedAt = f.CreatedAt
		if f.Status == "" {
			f.Status = "open"
		}
		stored, err := db.InsertUserFeedbackLimited(ctx, f, now.Add(-time.Hour), limit)
		if err != nil {
			t.Fatal(err)
		}
		return stored
	}
	// An old submission does not count against the hour; the limit is per user.
	if !insert(UserFeedback{ID: "old", UserID: "user-a", Kind: "feedback", Category: "ui", Message: "from yesterday", CreatedAt: now.Add(-25 * time.Hour)}, 3) {
		t.Fatal("old row refused")
	}
	for i := range 3 {
		f := UserFeedback{ID: fmt.Sprintf("a%d", i), UserID: "user-a", Kind: "feedback", Category: "ui", Subject: "Layout", Message: "the table is cramped", Rating: 4, Page: "/app/console", CreatedAt: now.Add(time.Duration(i-10) * time.Minute)}
		if i == 2 {
			f.Kind, f.Category, f.Subject, f.Rating = "inquiry", "billing", "Invoice question", 0
		}
		if !insert(f, 3) {
			t.Fatalf("submission %d refused inside the limit", i)
		}
	}
	if insert(UserFeedback{ID: "a-over", UserID: "user-a", Kind: "feedback", Category: "ui", Message: "one too many", CreatedAt: now}, 3) {
		t.Fatal("fourth submission inside one hour was stored")
	}
	if !insert(UserFeedback{ID: "b0", UserID: "user-b", Kind: "inquiry", Category: "key", Subject: "Key rotation", Message: "how do I rotate", CreatedAt: now}, 3) {
		t.Fatal("another user's submission was refused by user A's limit")
	}

	mine, total, err := db.ListUserFeedback(ctx, "user-a", "", 2, 0)
	if err != nil || total != 4 || len(mine) != 2 || mine[0].ID != "a2" || mine[1].ID != "a1" {
		t.Fatalf("own page = %+v total=%d err=%v", mine, total, err)
	}
	if mine[1].Rating != 4 || mine[1].Page != "/app/console" || !mine[1].CreatedAt.Equal(now.Add(-9*time.Minute)) || mine[1].Status != "open" {
		t.Fatalf("row a1 = %+v", mine[1])
	}
	if rest, _, _ := db.ListUserFeedback(ctx, "user-a", "", 2, 2); len(rest) != 2 || rest[0].ID != "a0" || rest[1].ID != "old" {
		t.Fatalf("second page = %+v", rest)
	}
	if inquiries, n, _ := db.ListUserFeedback(ctx, "user-a", "inquiry", 50, 0); n != 1 || inquiries[0].ID != "a2" {
		t.Fatalf("own inquiries = %+v", inquiries)
	}
	if theirs, n, _ := db.ListUserFeedback(ctx, "user-b", "", 50, 0); n != 1 || theirs[0].ID != "b0" {
		t.Fatalf("user B lists %+v", theirs)
	}

	for name, tc := range map[string]struct {
		filter AdminFeedbackFilter
		want   string
	}{
		"all":            {AdminFeedbackFilter{Limit: 50}, "b0,a2,a1,a0,old"},
		"inquiries":      {AdminFeedbackFilter{Kind: "inquiry", Limit: 50}, "b0,a2"},
		"by email":       {AdminFeedbackFilter{Query: "ALICE@", Limit: 50}, "a2,a1,a0,old"},
		"by subject":     {AdminFeedbackFilter{Query: "invoice", Limit: 50}, "a2"},
		"by message":     {AdminFeedbackFilter{Query: "rotate", Limit: 50}, "b0"},
		"not a wildcard": {AdminFeedbackFilter{Query: "%", Limit: 50}, ""},
		"page":           {AdminFeedbackFilter{Limit: 2, Offset: 1}, "a2,a1"},
	} {
		rows, _, err := db.ListAllUserFeedback(ctx, tc.filter)
		ids := make([]string, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		if err != nil || strings.Join(ids, ",") != tc.want {
			t.Fatalf("%s: %q (err %v), want %q", name, strings.Join(ids, ","), err, tc.want)
		}
	}
	if rows, total, _ := db.ListAllUserFeedback(ctx, AdminFeedbackFilter{Limit: 1}); total != 5 || rows[0].UserEmail != "bob@example.test" {
		t.Fatalf("admin total=%d first=%+v", total, rows[0])
	}

	status, reply := "in_progress", "we are looking into it"
	if updated, err := db.UpdateUserFeedback(ctx, "a2", UserFeedbackUpdate{Status: &status, Now: now}); err != nil || !updated {
		t.Fatalf("status update: %v %v", updated, err)
	}
	if f, _, _ := db.GetUserFeedback(ctx, "a2"); f.Status != "in_progress" || f.Reply != "" || !f.RepliedAt.IsZero() || f.UserEmail != "alice@example.test" {
		t.Fatalf("after status update = %+v", f)
	}
	answered := "answered"
	if _, err := db.UpdateUserFeedback(ctx, "a2", UserFeedbackUpdate{Status: &answered, Reply: &reply, RepliedBy: "admin-1", Now: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if f, _, _ := db.GetUserFeedback(ctx, "a2"); f.Status != "answered" || f.Reply != reply || f.RepliedBy != "admin-1" || !f.RepliedAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("after reply = %+v", f)
	}
	if updated, err := db.UpdateUserFeedback(ctx, "absent", UserFeedbackUpdate{Status: &status, Now: now}); err != nil || updated {
		t.Fatalf("update of a missing row: %v %v", updated, err)
	}
	if _, found, err := db.GetUserFeedback(ctx, "absent"); err != nil || found {
		t.Fatalf("get of a missing row: found=%v err=%v", found, err)
	}

	summary, err := db.UserFeedbackSummary(ctx, FeedbackTeams{})
	if err != nil || fmt.Sprint(summary) != "[{feedback open 3} {inquiry answered 1} {inquiry open 1}]" {
		t.Fatalf("summary = %v (err %v)", summary, err)
	}

	// Erasing one user's console data takes their submissions and read marks and
	// leaves everyone else's.
	if err := db.MarkNoticeRead(ctx, "n1", "user-a", now); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkNoticeRead(ctx, "n1", "user-b", now); err != nil {
		t.Fatal(err)
	}
	if deleted, err := db.DeleteUserConsoleData(ctx, "user-a"); err != nil || deleted != 4 {
		t.Fatalf("erased %d (err %v)", deleted, err)
	}
	if deleted, err := db.DeleteUserConsoleData(ctx, ""); err != nil || deleted != 0 {
		t.Fatalf("erasing nobody deleted %d (err %v)", deleted, err)
	}
	var feedback, marks int
	_ = db.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_feedback`).Scan(&feedback)
	_ = db.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notice_reads`).Scan(&marks)
	if feedback != 1 || marks != 1 {
		t.Fatalf("left after erasure: %d submissions, %d read marks", feedback, marks)
	}
}

// The hourly limit is a count and an insert. Two submissions of one user arriving
// together must not both read "9 so far" and both insert: on PostgreSQL the insert
// transaction takes a per-user lock first (SQLite serialises writers by itself).
func TestUserFeedbackHourlyLimitHoldsUnderConcurrency(t *testing.T) {
	db := openStoreForTest(t)
	ctx := context.Background()
	now := time.Now().UTC()
	const attempts, limit = 20, 10
	var wg sync.WaitGroup
	results := make(chan error, attempts)
	stored := make(chan bool, attempts)
	start := make(chan struct{})
	for i := range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ok, err := db.InsertUserFeedbackLimited(ctx, UserFeedback{
				ID: fmt.Sprintf("race-%02d", i), UserID: "user-race", Kind: "feedback", Category: "ui",
				Message: "same moment", Status: "open", CreatedAt: now, UpdatedAt: now,
			}, now.Add(-time.Hour), limit)
			results <- err
			stored <- ok
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	close(stored)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	accepted := 0
	for ok := range stored {
		if ok {
			accepted++
		}
	}
	var rows int
	if err := db.db.QueryRowContext(ctx, db.bind(`SELECT COUNT(*) FROM user_feedback WHERE user_id = ?`), "user-race").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if accepted != limit || rows != limit {
		t.Fatalf("%d of %d concurrent submissions accepted, %d stored; want exactly %d", accepted, attempts, rows, limit)
	}
}

// A team-scoped administrator's view: the authors who are members of its team, matched
// by team id or name; nothing when its team could not be resolved.
func TestUserFeedbackTeamScope(t *testing.T) {
	db := openStoreForTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	for user, team := range map[string]string{"user-a": "team-red", "user-b": "team-blue"} {
		if err := db.CreateAuthUser(ctx, AuthUser{ID: user, Email: user + "@example.test", PasswordHash: "x"}); err != nil {
			t.Fatal(err)
		}
		if err := db.SetUserTeam(ctx, user, team, "member"); err != nil {
			t.Fatal(err)
		}
	}
	for i, user := range []string{"user-a", "user-a", "user-b", "user-none"} {
		f := UserFeedback{ID: fmt.Sprintf("f%d", i), UserID: user, Kind: "inquiry", Category: "key", Message: "m", Status: "open", CreatedAt: now.Add(time.Duration(i) * time.Minute)}
		f.UpdatedAt = f.CreatedAt
		if ok, err := db.InsertUserFeedbackLimited(ctx, f, now.Add(-time.Hour), 10); err != nil || !ok {
			t.Fatalf("insert %s: %v %v", f.ID, ok, err)
		}
	}
	for name, tc := range map[string]struct {
		teams FeedbackTeams
		want  string
		total int
	}{
		"unscoped":     {FeedbackTeams{}, "f3,f2,f1,f0", 4},
		"red":          {FeedbackTeams{Teams: []string{"team-red", " ", "team-red"}, Scoped: true}, "f1,f0", 2},
		"red or blue":  {FeedbackTeams{Teams: []string{"team-red", "team-blue"}, Scoped: true}, "f2,f1,f0", 3},
		"unresolved":   {FeedbackTeams{Scoped: true}, "", 0},
		"unknown team": {FeedbackTeams{Teams: []string{"team-gone"}, Scoped: true}, "", 0},
	} {
		rows, total, err := db.ListAllUserFeedback(ctx, AdminFeedbackFilter{Limit: 50, FeedbackTeams: tc.teams})
		ids := make([]string, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		if err != nil || strings.Join(ids, ",") != tc.want || total != tc.total {
			t.Fatalf("%s: %q total %d (err %v)", name, strings.Join(ids, ","), total, err)
		}
		summary, err := db.UserFeedbackSummary(ctx, tc.teams)
		count := 0
		for _, c := range summary {
			count += c.Count
		}
		if err != nil || count != tc.total {
			t.Fatalf("%s: summary %v (err %v)", name, summary, err)
		}
	}
	for _, tc := range []struct {
		user  string
		teams FeedbackTeams
		want  bool
	}{
		{"user-a", FeedbackTeams{}, true},
		{"user-a", FeedbackTeams{Teams: []string{"team-red"}, Scoped: true}, true},
		{"user-b", FeedbackTeams{Teams: []string{"team-red"}, Scoped: true}, false},
		{"user-none", FeedbackTeams{Teams: []string{"team-red"}, Scoped: true}, false},
		{"user-a", FeedbackTeams{Scoped: true}, false},
	} {
		if got, err := db.UserInFeedbackTeams(ctx, tc.user, tc.teams); err != nil || got != tc.want {
			t.Fatalf("%s in %+v = %v (err %v)", tc.user, tc.teams, got, err)
		}
	}
}
