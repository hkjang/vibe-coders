package proxy

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

// Regression tests for the v0.86.188 review of limit administration: a team admin may
// only tighten limits, may attribute keys only to its own team's users, the defaults
// save is one revision-checked operation, and overlapping bulk changes never deadlock.

// limitsTeams makes alice's team "Red" and bob's team "Blue" and returns a Red team
// admin's token.
func limitsTeams(t *testing.T, env *consoleEnv) string {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	for _, team := range []store.AuthTeam{{ID: aliceTeam, Name: "Red"}, {ID: bobTeam, Name: "Blue"}} {
		team.CreatedAt, team.UpdatedAt = now, now
		if err := env.db.UpsertAuthTeam(ctx, team); err != nil {
			t.Fatal(err)
		}
	}
	for user, team := range map[string]string{aliceUser: aliceTeam, bobUser: bobTeam} {
		if err := env.db.UpsertMembership(ctx, store.UserTeamMembership{UserID: user, TeamID: team, Role: "developer", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	return issueLLMScopedTestToken(t, env.db, env.server, "usr_red_admin", "team_admin", aliceTeam, []string{"admin:read", consoleChatScope}, now)
}

// limitsPut reads a target's revision and sends one change with it.
func (e *consoleEnv) limitsPut(t *testing.T, token, path string, body map[string]any) (*http.Response, []byte) {
	t.Helper()
	d := e.limitsDetail(t, e.admin, path)
	body["revision"] = d.Revision
	return e.call(t, http.MethodPut, token, path, body)
}

func TestLimitsTeamAdminMayOnlyTighten(t *testing.T) {
	env := newConsoleEnv(t, nil)
	red := limitsTeams(t, env)
	env.server.limitsRuntime.Store(&config.LimitsConfig{KeyRPM: 30})
	userPath := "/admin/limits/users/" + aliceUser
	key1Path, key2Path := "/admin/limits/keys/"+aliceKeyID1, "/admin/limits/keys/"+aliceKeyID2

	// A full administrator sets the starting point.
	for path, body := range map[string]map[string]any{
		userPath: {"rpm": map[string]any{"mode": "value", "value": 10}, "monthly": map[string]any{"limit_krw": 100, "limit_tokens": 1000}},
		key1Path: {"budget_limit_krw": 50},
	} {
		if resp, raw := env.limitsPut(t, env.admin, path, body); resp.StatusCode != http.StatusOK {
			t.Fatalf("admin PUT %s: %d %s", path, resp.StatusCode, raw)
		}
	}

	refused := func(name, path string, body map[string]any, field string) {
		t.Helper()
		resp, raw := env.limitsPut(t, red, path, body)
		if resp.StatusCode != http.StatusForbidden || errorCode(t, raw) != "limit_loosen_forbidden" {
			t.Fatalf("%s: %d %s; want 403 limit_loosen_forbidden", name, resp.StatusCode, raw)
		}
		var payload struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &payload)
		if !strings.Contains(payload.Error.Message, "팀 관리자는 한도를 낮추기만 할 수 있습니다") || !strings.Contains(payload.Error.Message, field) {
			t.Fatalf("%s: message %q does not name %q", name, payload.Error.Message, field)
		}
	}
	allowed := func(name, path string, body map[string]any) {
		t.Helper()
		if resp, raw := env.limitsPut(t, red, path, body); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s; want 200", name, resp.StatusCode, raw)
		}
	}

	// Rate limits: no unlimited, no raise, no inherit that raises; lowering is fine, and
	// any value tightens a dimension that is unlimited now.
	refused("rpm unlimited", userPath, map[string]any{"rpm": map[string]any{"mode": "unlimited"}}, "분당 요청 수")
	refused("rpm raised", userPath, map[string]any{"rpm": map[string]any{"mode": "value", "value": 20}}, "분당 요청 수")
	refused("rpm inherit raises to the default", userPath, map[string]any{"rpm": map[string]any{"mode": "inherit"}}, "분당 요청 수")
	allowed("tpm set where unlimited", userPath, map[string]any{"tpm": map[string]any{"mode": "value", "value": 1000}})
	refused("tpm unlimited", userPath, map[string]any{"tpm": map[string]any{"mode": "unlimited"}}, "분당 토큰 수")
	allowed("rpm lowered", userPath, map[string]any{"rpm": map[string]any{"mode": "value", "value": 5}})
	allowed("key rpm below the user's", key1Path, map[string]any{"rpm": map[string]any{"mode": "value", "value": 3}})
	refused("key rpm inherit raises to the user's", key1Path, map[string]any{"rpm": map[string]any{"mode": "inherit"}}, "분당 요청 수")

	// Spend quotas: add or lower only.
	refused("monthly raised", userPath, map[string]any{"monthly": map[string]any{"limit_krw": 200, "limit_tokens": 1000}}, "월 금액 한도")
	refused("monthly removed", userPath, map[string]any{"monthly": nil}, "월")
	refused("monthly token limit dropped", userPath, map[string]any{"monthly": map[string]any{"limit_krw": 50}}, "월 토큰 한도")
	allowed("monthly lowered", userPath, map[string]any{"monthly": map[string]any{"limit_krw": 50, "limit_tokens": 1000}})
	allowed("daily added", userPath, map[string]any{"daily": map[string]any{"limit_krw": 10}})
	refused("daily zeroed", userPath, map[string]any{"daily": map[string]any{"limit_krw": 0, "limit_tokens": 0}}, "일")

	// The per-request ceiling: lower a set one or set one where there is none.
	refused("budget raised", key1Path, map[string]any{"budget_limit_krw": 100}, "요청당 예산 한도")
	refused("budget cleared", key1Path, map[string]any{"budget_limit_krw": 0}, "요청당 예산 한도")
	allowed("budget lowered", key1Path, map[string]any{"budget_limit_krw": 20})
	allowed("budget set where none", key2Path, map[string]any{"budget_limit_krw": 30})

	// Bulk: the preview reports the refusal per target, the apply is refused whole.
	bulk := map[string]any{"scope": "api_key", "ids": []string{aliceKeyID1, aliceKeyID2},
		"change": map[string]any{"budget_limit_krw": 25}, "dry_run": true}
	resp, raw := env.call(t, http.MethodPost, red, "/admin/limits/bulk", bulk)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bulk preview: %d %s", resp.StatusCode, raw)
	}
	var preview struct {
		Refused int `json:"refused"`
		Targets []struct {
			ID      string `json:"id"`
			Refusal *struct {
				Code    string `json:"code"`
				Field   string `json:"field"`
				Message string `json:"message"`
			} `json:"refusal"`
		} `json:"targets"`
	}
	if err := json.Unmarshal(raw, &preview); err != nil {
		t.Fatal(err)
	}
	refusals := map[string]string{}
	for _, target := range preview.Targets {
		if target.Refusal != nil {
			refusals[target.ID] = target.Refusal.Code + ":" + target.Refusal.Field
		}
	}
	// key1 is at 20 (25 raises it), key2 at 30 (25 lowers it).
	if preview.Refused != 1 || len(refusals) != 1 || refusals[aliceKeyID1] != "limit_loosen_forbidden:budget_limit_krw" {
		t.Fatalf("bulk preview refusals = %d %+v: %s", preview.Refused, refusals, raw)
	}
	bulk["dry_run"] = false
	resp, raw = env.call(t, http.MethodPost, red, "/admin/limits/bulk", bulk)
	if resp.StatusCode != http.StatusForbidden || errorCode(t, raw) != "limit_loosen_forbidden" {
		t.Fatalf("bulk apply: %d %s", resp.StatusCode, raw)
	}
	if key, _, _ := env.db.GetAPIKey(context.Background(), aliceKeyID2); key.BudgetLimitKRW != 30 {
		t.Fatalf("a refused bulk change was partly written: key2 budget %v", key.BudgetLimitKRW)
	}
	bulk["change"], bulk["ids"] = map[string]any{"rpm": map[string]any{"mode": "unlimited"}}, []string{aliceUser}
	bulk["scope"] = "user"
	if resp, raw := env.call(t, http.MethodPost, red, "/admin/limits/bulk", bulk); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bulk rpm unlimited: %d %s", resp.StatusCode, raw)
	}
	if e := env.server.effectiveRateLimit("", aliceUser); e.KeyRPM != 5 {
		t.Fatalf("alice rpm = %+v after refused changes", e)
	}

	// A full administrator may still loosen anything.
	if resp, raw := env.limitsPut(t, env.admin, userPath, map[string]any{"rpm": map[string]any{"mode": "unlimited"}, "monthly": nil}); resp.StatusCode != http.StatusOK {
		t.Fatalf("admin loosen: %d %s", resp.StatusCode, raw)
	}
}

func TestTeamAdminCannotAttributeKeyToAnotherTeamsUser(t *testing.T) {
	env := newConsoleEnv(t, nil)
	red := limitsTeams(t, env)
	ctx := context.Background()
	// Bob (Blue) has a daily quota of 30 KRW across his keys.
	if err := env.db.UpsertQuota(ctx, store.QuotaRecord{ID: "q_bob_daily", Scope: "user", ScopeValue: bobUser, Period: "daily", KRWLimit: 30, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	create := map[string]any{"name": "drain", "user_id": bobUser, "scopes": []string{"chat:completion"}}
	resp, raw := env.call(t, http.MethodPost, red, "/admin/api-keys", create)
	if resp.StatusCode != http.StatusForbidden || errorCode(t, raw) != "key_user_forbidden" {
		t.Fatalf("Red key for a Blue user: %d %s", resp.StatusCode, raw)
	}
	for _, user := range []string{"usr_missing", "usr_admin"} {
		create["user_id"] = user
		if resp, raw := env.call(t, http.MethodPost, red, "/admin/api-keys", create); resp.StatusCode != http.StatusForbidden || errorCode(t, raw) != "key_user_forbidden" {
			t.Fatalf("Red key for %s: %d %s", user, resp.StatusCode, raw)
		}
	}
	keys, err := env.db.LimitKeysOfUsers(ctx, []string{bobUser})
	if err != nil || len(keys[bobUser]) != 1 {
		t.Fatalf("bob's keys = %+v err=%v; a Red key was attributed to him", keys[bobUser], err)
	}
	// Bob's allowance is still his own: one call (18 KRW) goes through.
	if resp, raw := env.chat(t, env.bobKey, "test-model", false); resp.StatusCode != http.StatusOK {
		t.Fatalf("bob: %d %s", resp.StatusCode, raw)
	}
	// Its own team's user, and no user at all, remain allowed.
	for _, user := range []string{aliceUser, ""} {
		create["user_id"], create["name"] = user, "red-"+user
		if resp, raw := env.call(t, http.MethodPost, red, "/admin/api-keys", create); resp.StatusCode != http.StatusCreated {
			t.Fatalf("Red key for %q: %d %s", user, resp.StatusCode, raw)
		}
	}
	// A full administrator is unchanged.
	create["user_id"], create["name"] = bobUser, "admin-for-bob"
	if resp, raw := env.call(t, http.MethodPost, env.admin, "/admin/api-keys", create); resp.StatusCode != http.StatusCreated {
		t.Fatalf("admin key for bob: %d %s", resp.StatusCode, raw)
	}
}

func TestLimitsDefaultsConcurrentSavesOneWins(t *testing.T) {
	env := newConsoleEnv(t, nil)
	for round := 1; round <= 6; round++ {
		var defaults struct {
			Revision string `json:"revision"`
		}
		env.getJSON(t, env.admin, "/admin/limits/defaults", &defaults)
		body := map[string]any{"revision": defaults.Revision, "monthly": map[string]any{"limit_krw": 1000 * round}}
		codes := make([]int, 2)
		var wg sync.WaitGroup
		for i := range codes {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				resp, _ := env.call(t, http.MethodPut, env.admin, "/admin/limits/defaults", body)
				codes[i] = resp.StatusCode
			}(i)
		}
		wg.Wait()
		if !(codes[0] == http.StatusOK && codes[1] == http.StatusConflict) && !(codes[0] == http.StatusConflict && codes[1] == http.StatusOK) {
			t.Fatalf("round %d: statuses %v; want one 200 and one 409", round, codes)
		}
		state, err := env.db.LimitTargetState(context.Background(), "global", "*")
		if err != nil || len(state.Quotas) != 1 {
			t.Fatalf("round %d: global quotas = %+v err=%v; want exactly one", round, state.Quotas, err)
		}
	}
}

// rawConsoleDB opens a second connection to the database of a console fixture, for
// injecting a failure the API cannot produce.
func rawConsoleDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	if dsn := os.Getenv("TEST_POSTGRES_DSN"); dsn != "" {
		schema := "t" + strings.ToLower(regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(t.Name(), "_"))
		if len(schema) > 55 {
			schema = schema[:55]
		}
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		db, err := sql.Open("pgx", dsn+sep+"search_path="+schema)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db, "postgres"
	}
	// openTestStore placed the SQLite file in an earlier t.TempDir of this test.
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(t.TempDir()), "*", "gateway.db"))
	if len(matches) != 1 {
		t.Fatalf("gateway.db candidates = %v", matches)
	}
	db, err := sql.Open("sqlite", matches[0]+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, "sqlite"
}

func TestLimitsDefaultsFailureLeavesNothingApplied(t *testing.T) {
	env := newConsoleEnv(t, nil)
	raw, dialect := rawConsoleDB(t)
	// The second setting of the save fails inside the database.
	statements := []string{`CREATE TRIGGER fail_key_tpm BEFORE INSERT ON admin_setting_history
		FOR EACH ROW WHEN (NEW.key = 'limits.key_tpm') BEGIN SELECT RAISE(ABORT, 'injected failure'); END`}
	if dialect == "postgres" {
		statements = []string{
			`CREATE FUNCTION fail_key_tpm() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'injected failure'; END $$ LANGUAGE plpgsql`,
			`CREATE TRIGGER fail_key_tpm BEFORE INSERT ON admin_setting_history FOR EACH ROW WHEN (NEW.key = 'limits.key_tpm') EXECUTE FUNCTION fail_key_tpm()`,
		}
	}
	for _, statement := range statements {
		if _, err := raw.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	var defaults struct {
		Revision string `json:"revision"`
		Rate     struct {
			KeyRPM int `json:"key_rpm"`
			KeyTPM int `json:"key_tpm"`
		} `json:"rate"`
	}
	env.getJSON(t, env.admin, "/admin/limits/defaults", &defaults)
	resp, body := env.call(t, http.MethodPut, env.admin, "/admin/limits/defaults", map[string]any{
		"revision": defaults.Revision, "monthly": map[string]any{"limit_krw": 5000}, "key_rpm": 7, "key_tpm": 9,
	})
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("the injected failure was not reported: %s", body)
	}
	state, err := env.db.LimitTargetState(context.Background(), "global", "*")
	if err != nil || len(state.Quotas) != 0 {
		t.Fatalf("global quotas after a failed save = %+v err=%v", state.Quotas, err)
	}
	env.getJSON(t, env.admin, "/admin/limits/defaults", &defaults)
	if defaults.Rate.KeyRPM != 0 || defaults.Rate.KeyTPM != 0 || env.server.limitsConf().KeyRPM != 0 {
		t.Fatalf("a setting of the failed save was applied: %+v runtime %+v", defaults.Rate, env.server.limitsConf())
	}
	if _, found, _ := env.db.GetAdminSetting(context.Background(), "limits.key_rpm"); found {
		t.Fatal("limits.key_rpm was stored by a failed save")
	}
	// The same save without the failure goes through as one change.
	if _, err := raw.Exec(`DROP TRIGGER fail_key_tpm` + map[bool]string{true: ` ON admin_setting_history`}[dialect == "postgres"]); err != nil {
		t.Fatal(err)
	}
	resp, body = env.call(t, http.MethodPut, env.admin, "/admin/limits/defaults", map[string]any{
		"revision": defaults.Revision, "monthly": map[string]any{"limit_krw": 5000}, "key_rpm": 7, "key_tpm": 9,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save after the failure: %d %s", resp.StatusCode, body)
	}
	if lim := env.server.limitsConf(); lim.KeyRPM != 7 || lim.KeyTPM != 9 {
		t.Fatalf("runtime limits = %+v", lim)
	}
}

func TestLimitsOverlappingBulkChangesDoNotDeadlock(t *testing.T) {
	env := newConsoleEnv(t, nil)
	ids := []string{aliceUser, bobUser, "usr_admin"}
	reversed := []string{"usr_admin", bobUser, aliceUser}
	for round := 1; round <= 8; round++ {
		var wg sync.WaitGroup
		results := make([]string, 4)
		for i := range results {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				order := ids
				if i%2 == 1 {
					order = reversed
				}
				resp, raw := env.call(t, http.MethodPost, env.admin, "/admin/limits/bulk", map[string]any{
					"scope": "user", "ids": order, "dry_run": false,
					"change": map[string]any{"rpm": map[string]any{"mode": "value", "value": round*10 + i}, "monthly": map[string]any{"limit_krw": round*100 + i}},
				})
				if resp.StatusCode != http.StatusOK {
					results[i] = resp.Status + " " + string(raw)
				}
			}(i)
		}
		wg.Wait()
		for i, failure := range results {
			if failure != "" {
				t.Fatalf("round %d request %d: %s", round, i, failure)
			}
		}
	}
	for _, id := range ids {
		state, err := env.db.LimitTargetState(context.Background(), "user", id)
		if err != nil || len(state.Quotas) != 1 {
			t.Fatalf("%s quotas = %+v err=%v", id, state.Quotas, err)
		}
	}
}
