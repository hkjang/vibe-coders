package proxy

import (
	"crypto/rand"
	"crypto/rsa"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/unicode/norm"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

func newDepartmentTestServer(t *testing.T, mutate func(*config.KeycloakConfig)) (*Server, *store.SQLStore) {
	t.Helper()
	db := openTestStore(t)
	t.Cleanup(func() { _ = db.Close() })
	kc := config.KeycloakConfig{
		Enabled: true, IssuerURL: "https://kc.example/realms/vibe", ClientID: "vibe-coders", DefaultRole: "developer",
		RoleClaim: "realm_access.roles", GroupClaim: "groups",
		DepartmentClaim: "department", DepartmentCreateTeams: true,
	}
	if mutate != nil {
		mutate(&kc)
	}
	return &Server{cfg: config.Config{Keycloak: kc}, db: db}, db
}

func departmentAuditEvents(t *testing.T, db *store.SQLStore, eventType string) []store.AuthEvent {
	t.Helper()
	events, err := db.ListAuditEvents(t.Context(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.AuthEvent
	for _, event := range events {
		if event.EventType == eventType {
			out = append(out, event)
		}
	}
	return out
}

func mustTeamCount(t *testing.T, db *store.SQLStore, want int) []store.AuthTeam {
	t.Helper()
	teams, err := db.ListAuthTeams(t.Context())
	if err != nil || len(teams) != want {
		t.Fatalf("teams = %+v err=%v, want %d teams", teams, err, want)
	}
	return teams
}

func TestKeycloakDepartmentCreatesTeamForNewUserAndAudits(t *testing.T) {
	s, db := newDepartmentTestServer(t, nil)
	user, team, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-new", "department": "AI 플랫폼팀"})
	if err != nil || team == "" {
		t.Fatalf("provision = team=%q err=%v", team, err)
	}
	teams := mustTeamCount(t, db, 1)
	if teams[0].ID != team || teams[0].Name != "AI 플랫폼팀" {
		t.Fatalf("created team = %+v, want the department name as given", teams[0])
	}
	if primary, err := db.PrimaryTeamForUser(t.Context(), user.ID); err != nil || primary != team {
		t.Fatalf("primary team = %q err=%v", primary, err)
	}
	identity, _, err := db.AuthIdentityBySubject(t.Context(), "keycloak", s.keycloakConfig().IssuerURL, "dept-new")
	if err != nil || identity.IdPTeam != team || identity.IdPTeamSource != "department" {
		t.Fatalf("identity grant = %+v err=%v", identity, err)
	}
	synced := departmentAuditEvents(t, db, "sso_team_synced")
	if len(synced) != 1 || synced[0].ActorUserID != user.ID || synced[0].TeamID != team ||
		!strings.Contains(synced[0].Detail, "source=department") || !strings.Contains(synced[0].Detail, `"" → "AI 플랫폼팀"`) {
		t.Fatalf("sso_team_synced = %+v", synced)
	}
	// An unchanged team on the next login writes no further sync event.
	if _, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-new", "department": "AI 플랫폼팀"}); err != nil {
		t.Fatal(err)
	}
	if got := departmentAuditEvents(t, db, "sso_team_synced"); len(got) != 1 {
		t.Fatalf("unchanged team audited again: %+v", got)
	}
}

func TestKeycloakDepartmentMatchesExistingTeamByNormalisedName(t *testing.T) {
	nfc := "개발 1팀"
	nfd := norm.NFD.String(nfc)
	if nfd == nfc {
		t.Fatal("test needs distinct NFC and NFD forms")
	}
	for _, tc := range []struct {
		name, teamName, department string
	}{
		{"exact name", "Platform Engineering", "Platform Engineering"},
		{"case and spacing", "Platform Engineering", "  platform   ENGINEERING "},
		{"Korean NFD claim against NFC name", nfc, nfd},
		{"Korean NFC claim against NFD name", nfd, nfc},
		{"canonical id", "Some Name", "team_fixed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newDepartmentTestServer(t, nil)
			if err := db.UpsertAuthTeam(t.Context(), store.AuthTeam{ID: "team_fixed", Name: tc.teamName}); err != nil {
				t.Fatal(err)
			}
			_, team, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-match", "department": tc.department})
			if err != nil || team != "team_fixed" {
				t.Fatalf("team = %q err=%v", team, err)
			}
			mustTeamCount(t, db, 1)
		})
	}
}

func TestKeycloakDepartmentNeverAliasesAmbiguousTeams(t *testing.T) {
	for _, tc := range []struct {
		name       string
		teams      []store.AuthTeam
		department string
	}{
		{"two names normalise alike", []store.AuthTeam{{ID: "team_a", Name: "Data Team"}, {ID: "team_b", Name: "data  team"}}, "DATA TEAM"},
		{"id of one team is the name of another", []store.AuthTeam{{ID: "ops", Name: "Operations"}, {ID: "team_c", Name: "ops"}}, "ops"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newDepartmentTestServer(t, nil)
			for _, team := range tc.teams {
				if err := db.UpsertAuthTeam(t.Context(), team); err != nil {
					t.Fatal(err)
				}
			}
			user, team, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-ambiguous", "department": tc.department})
			if err != nil || team != "" {
				t.Fatalf("ambiguous department resolved: team=%q err=%v", team, err)
			}
			mustTeamCount(t, db, len(tc.teams))
			events := departmentAuditEvents(t, db, "sso_department_ambiguous")
			if len(events) != 1 || events[0].ActorUserID != user.ID || !strings.Contains(events[0].Detail, "reason=department_ambiguous") {
				t.Fatalf("ambiguous audit = %+v", events)
			}
		})
	}
}

func TestKeycloakDepartmentOverridesGroupsAndLocalTeamThenWithdraws(t *testing.T) {
	s, db := newDepartmentTestServer(t, nil)
	if err := db.UpsertAuthTeam(t.Context(), store.AuthTeam{ID: "team_sales", Name: "Sales"}); err != nil {
		t.Fatal(err)
	}
	user, team, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-precedence"})
	if err != nil || team != "" {
		t.Fatalf("first login team=%q err=%v", team, err)
	}
	if err := db.SetUserTeam(t.Context(), user.ID, "local-team", "developer"); err != nil {
		t.Fatal(err)
	}
	both := map[string]any{"sub": "dept-precedence", "department": "sales", "groups": []any{"/teams/group-team"}}
	if _, team, err = s.provisionKeycloakUser(t.Context(), both); err != nil || team != "team_sales" {
		t.Fatalf("department did not win over groups and local team: team=%q err=%v", team, err)
	}
	if primary, _ := db.PrimaryTeamForUser(t.Context(), user.ID); primary != "team_sales" {
		t.Fatalf("primary team = %q", primary)
	}
	// The groups team was never created: the department decided the team.
	mustTeamCount(t, db, 1)
	synced := departmentAuditEvents(t, db, "sso_team_synced")
	if len(synced) != 1 || !strings.Contains(synced[0].Detail, `"local-team" → "Sales" source=department`) {
		t.Fatalf("sso_team_synced = %+v", synced)
	}

	// The attribute disappears while a groups claim is present: the department grant is
	// withdrawn and the groups claim decides, as without the feature.
	groupsOnly := map[string]any{"sub": "dept-precedence", "groups": []any{"/teams/group-team"}}
	if _, team, err = s.provisionKeycloakUser(t.Context(), groupsOnly); err != nil || team != "group-team" {
		t.Fatalf("withdrawn department did not fall back to groups: team=%q err=%v", team, err)
	}
	identity, _, _ := db.AuthIdentityBySubject(t.Context(), "keycloak", s.keycloakConfig().IssuerURL, "dept-precedence")
	if identity.IdPTeam != "group-team" || identity.IdPTeamSource != "groups" {
		t.Fatalf("identity after fallback = %+v", identity)
	}

	// Department back, then gone with no groups claim: the IdP team is withdrawn to none.
	if _, team, err = s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-precedence", "department": "Sales"}); err != nil || team != "team_sales" {
		t.Fatalf("department not re-applied: team=%q err=%v", team, err)
	}
	if _, team, err = s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-precedence"}); err != nil || team != "" {
		t.Fatalf("withdrawn department kept the team: team=%q err=%v", team, err)
	}
	if primary, _ := db.PrimaryTeamForUser(t.Context(), user.ID); primary != "" {
		t.Fatalf("primary team after withdrawal = %q", primary)
	}
	last := departmentAuditEvents(t, db, "sso_team_synced")
	if len(last) != 4 || !strings.Contains(last[0].Detail+last[1].Detail+last[2].Detail+last[3].Detail, `"Sales" → "" source=withdrawn`) {
		t.Fatalf("withdrawal not audited: %+v", last)
	}
}

func TestKeycloakDepartmentClaimPathsAndArrays(t *testing.T) {
	for _, tc := range []struct {
		name   string
		path   string
		claims map[string]any
	}{
		{"nested path", "attributes.department", map[string]any{"attributes": map[string]any{"department": "Finance"}}},
		{"array takes first non-empty", "department", map[string]any{"department": []any{"", "  ", "Finance", "Other"}}},
		{"nested array", "attributes.department", map[string]any{"attributes": map[string]any{"department": []any{"Finance"}}}},
		{"literal dotted claim name", "org.department", map[string]any{"org.department": "Finance"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newDepartmentTestServer(t, func(kc *config.KeycloakConfig) { kc.DepartmentClaim = tc.path })
			if err := db.UpsertAuthTeam(t.Context(), store.AuthTeam{ID: "team_fin", Name: "Finance"}); err != nil {
				t.Fatal(err)
			}
			tc.claims["sub"] = "dept-path"
			if _, team, err := s.provisionKeycloakUser(t.Context(), tc.claims); err != nil || team != "team_fin" {
				t.Fatalf("team = %q err=%v", team, err)
			}
		})
	}
	if value, present := keycloakDepartmentClaim(map[string]any{"department": []any{"", 3}}, "department"); present || value != "" {
		t.Fatalf("empty or non-string values counted as a department: %q", value)
	}
}

func TestKeycloakDepartmentCreateTeamsOffHoldsTeamAndAudits(t *testing.T) {
	s, db := newDepartmentTestServer(t, func(kc *config.KeycloakConfig) { kc.DepartmentCreateTeams = false })
	user, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-nocreate"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetUserTeam(t.Context(), user.ID, "local-team", "developer"); err != nil {
		t.Fatal(err)
	}
	_, team, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-nocreate", "department": "Unknown Dept"})
	if err != nil || team != "local-team" {
		t.Fatalf("unmatched department changed the team: team=%q err=%v", team, err)
	}
	mustTeamCount(t, db, 0)
	events := departmentAuditEvents(t, db, "sso_department_unmatched")
	if len(events) != 1 || !strings.Contains(events[0].Detail, "reason=department_unmatched") || !strings.Contains(events[0].Detail, `"Unknown Dept"`) {
		t.Fatalf("unmatched audit = %+v", events)
	}
	// A new user whose department matches nothing gets no team at all.
	_, team, err = s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-nocreate-new", "department": "Unknown Dept"})
	if err != nil || team != "" {
		t.Fatalf("new user team=%q err=%v", team, err)
	}
}

func TestKeycloakDepartmentHoldKeepsPreviousGrantForLaterWithdrawal(t *testing.T) {
	s, db := newDepartmentTestServer(t, nil)
	claims := map[string]any{"sub": "dept-hold", "department": "Research"}
	user, team, err := s.provisionKeycloakUser(t.Context(), claims)
	if err != nil || team == "" {
		t.Fatalf("team=%q err=%v", team, err)
	}
	// A control character makes the value unusable: the team is held, not withdrawn.
	if _, held, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-hold", "department": "Res\x00earch"}); err != nil || held != team {
		t.Fatalf("invalid department changed the team: team=%q err=%v", held, err)
	}
	if events := departmentAuditEvents(t, db, "sso_department_invalid"); len(events) != 1 || strings.Contains(events[0].Detail, "\x00") {
		t.Fatalf("invalid audit = %+v", events)
	}
	identity, _, _ := db.AuthIdentityBySubject(t.Context(), "keycloak", s.keycloakConfig().IssuerURL, "dept-hold")
	if identity.IdPTeam != team || identity.IdPTeamSource != "department" {
		t.Fatalf("held grant lost: %+v", identity)
	}
	// The attribute is then removed: the remembered department grant is withdrawn.
	if _, after, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-hold"}); err != nil || after != "" {
		t.Fatalf("team after removal = %q err=%v", after, err)
	}
	if primary, _ := db.PrimaryTeamForUser(t.Context(), user.ID); primary != "" {
		t.Fatalf("primary team = %q", primary)
	}
}

func TestKeycloakDepartmentRejectsControlCharactersAndOversizedValues(t *testing.T) {
	for _, value := range []string{"Dev\nOps", "Dev\u0085Ops", "\x7fDev", strings.Repeat("가", 100)} {
		if keycloakDepartmentValid(value) {
			t.Errorf("department %q accepted", value)
		}
	}
	for _, value := range []string{"Dev Ops", " 개발팀 ", strings.Repeat("a", 256)} {
		if !keycloakDepartmentValid(value) {
			t.Errorf("department %q rejected", value)
		}
	}
	s, db := newDepartmentTestServer(t, nil)
	if _, team, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-ctl", "department": "Dev\tOps", "groups": []any{"/teams/fallback"}}); err != nil || team != "fallback" {
		t.Fatalf("invalid department did not fall back to groups: team=%q err=%v", team, err)
	}
	for _, team := range mustTeamCount(t, db, 1) {
		if strings.ContainsAny(team.Name, "\t") {
			t.Fatalf("team created from an invalid department: %+v", team)
		}
	}
}

func TestKeycloakDepartmentDisabledKeepsGroupsBehaviour(t *testing.T) {
	s, db := newDepartmentTestServer(t, func(kc *config.KeycloakConfig) { kc.DepartmentClaim = "" })
	_, team, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-off", "department": "Ignored", "groups": []any{"/teams/platform"}})
	if err != nil || team != "platform" {
		t.Fatalf("team = %q err=%v", team, err)
	}
	mustTeamCount(t, db, 1)
	identity, _, _ := db.AuthIdentityBySubject(t.Context(), "keycloak", s.keycloakConfig().IssuerURL, "dept-off")
	if identity.IdPTeamSource != "groups" {
		t.Fatalf("identity = %+v", identity)
	}
}

func TestKeycloakDepartmentFromAccessTokenFallbackAndBearer(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const issuer = "https://kc-dept.example/realms/vibe"
	jwksMu.Lock()
	jwksCache = map[string]jwksCacheEntry{issuer + "\x00http://unused": {keys: map[string]*rsa.PublicKey{"dept-kid": &key.PublicKey}, fetched: time.Now()}}
	jwksMu.Unlock()
	discMu.Lock()
	discCache = oidcDiscovery{Issuer: issuer, JWKSURI: "http://unused", AuthorizationEndpoint: "x", TokenEndpoint: "y"}
	discFetch = time.Now()
	discMu.Unlock()
	disc := oidcDiscovery{Issuer: issuer, JWKSURI: "http://unused"}

	s, db := newDepartmentTestServer(t, func(kc *config.KeycloakConfig) { kc.IssuerURL = issuer })
	if err := db.UpsertAuthTeam(t.Context(), store.AuthTeam{ID: "team_ml", Name: "ML Research"}); err != nil {
		t.Fatal(err)
	}
	token := func(claims map[string]any) string {
		claims["iss"], claims["aud"] = issuer, "vibe-coders"
		claims["exp"] = float64(time.Now().Add(time.Hour).Unix())
		return signRS256(t, key, "dept-kid", claims)
	}

	// Interactive login: the ID token lacks the claim, the access token of the same
	// login carries it.
	idClaims := map[string]any{"sub": "dept-at", "groups": []any{"/teams/other"}}
	fallback := s.keycloakDepartmentFallbackClaims(t.Context(), disc, idClaims, token(map[string]any{"sub": "dept-at", "department": "ml research"}))
	if fallback == nil {
		t.Fatal("verified access token not used as department fallback")
	}
	if _, team, err := s.provisionKeycloakUserWith(t.Context(), idClaims, fallback); err != nil || team != "team_ml" {
		t.Fatalf("fallback department team=%q err=%v", team, err)
	}
	if got := s.keycloakDepartmentFallbackClaims(t.Context(), disc, idClaims, token(map[string]any{"sub": "someone-else", "department": "x"})); got != nil {
		t.Fatal("access token for another subject used as fallback")
	}
	if got := s.keycloakDepartmentFallbackClaims(t.Context(), disc, map[string]any{"sub": "dept-at", "department": "ML Research"}, "not-a-jwt"); got != nil {
		t.Fatal("fallback consulted although the ID token carries the department")
	}

	// Bearer path: department overrides groups for TeamID.
	claims, ok := s.verifyKeycloakAccessToken(t.Context(), token(map[string]any{"sub": "svc-dept", "department": "ML  RESEARCH", "groups": []any{"/teams/other"}}))
	if !ok || claims.TeamID != "team_ml" {
		t.Fatalf("bearer TeamID = %q ok=%v", claims.TeamID, ok)
	}
	claims, ok = s.verifyKeycloakAccessToken(t.Context(), token(map[string]any{"sub": "svc-dept", "department": "New Dept", "groups": []any{"/teams/other"}}))
	if !ok || claims.TeamID != "New Dept" {
		t.Fatalf("bearer unmatched TeamID = %q ok=%v", claims.TeamID, ok)
	}
	claims, ok = s.verifyKeycloakAccessToken(t.Context(), token(map[string]any{"sub": "svc-dept", "department": "Bad\x01", "groups": []any{"/teams/other"}}))
	if !ok || claims.TeamID != "other" {
		t.Fatalf("bearer invalid department TeamID = %q ok=%v", claims.TeamID, ok)
	}
	off, _ := newDepartmentTestServer(t, func(kc *config.KeycloakConfig) { kc.IssuerURL = issuer; kc.DepartmentCreateTeams = false })
	claims, ok = off.verifyKeycloakAccessToken(t.Context(), token(map[string]any{"sub": "svc-dept", "department": "New Dept", "groups": []any{"/teams/other"}}))
	if !ok || claims.TeamID != "other" {
		t.Fatalf("bearer unmatched TeamID with creation off = %q ok=%v", claims.TeamID, ok)
	}
}

func TestKeycloakDepartmentTeamSourceAnnotation(t *testing.T) {
	s, db := newDepartmentTestServer(t, nil)
	dept, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "src-dept", "department": "Design"})
	if err != nil {
		t.Fatal(err)
	}
	groups, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "src-groups", "groups": []any{"/teams/web"}})
	if err != nil {
		t.Fatal(err)
	}
	manual, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "src-manual"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetUserTeam(t.Context(), manual.ID, "web", "developer"); err != nil {
		t.Fatal(err)
	}
	none, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "src-none"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := db.ListAuthAccountPage(t.Context(), store.AuthAccountQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.annotateAccountTeamSources(t.Context(), page.Accounts); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{dept.ID: "sso_department", groups.ID: "sso_groups", manual.ID: "manual", none.ID: ""}
	for _, account := range page.Accounts {
		if source, ok := want[account.ID]; ok && account.TeamSource != source {
			t.Errorf("account %s team_source = %q, want %q", account.ID, account.TeamSource, source)
		}
	}
}

func TestKeycloakDepartmentConfigPersistsAndValidates(t *testing.T) {
	db := openTestStore(t)
	defer db.Close()
	rec := store.SSOProviderConfig{Provider: "keycloak", IssuerURL: "https://kc.example/realms/vibe", ClientID: "c", DepartmentClaim: "attributes.department"}
	if err := db.SaveSSOProviderConfig(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	stored, found, err := db.GetSSOProviderConfig(t.Context(), "keycloak")
	if err != nil || !found || stored.DepartmentClaim != "attributes.department" || stored.DepartmentCreateTeams {
		t.Fatalf("stored = %+v found=%v err=%v", stored, found, err)
	}
	stored.DepartmentClaim, stored.DepartmentCreateTeams = "", true
	if err := db.SaveSSOProviderConfig(t.Context(), stored); err != nil {
		t.Fatal(err)
	}
	stored, _, _ = db.GetSSOProviderConfig(t.Context(), "keycloak")
	if eff := keycloakStoredFields(stored); eff.DepartmentClaim != "" || !eff.DepartmentCreateTeams {
		t.Fatalf("effective = %+v", eff)
	}
	for path, valid := range map[string]bool{"": true, "department": true, "attributes.department": true, "a..b": false, ".a": false, "has space": false, "x\x00": false, strings.Repeat("a", 257): false} {
		if validKeycloakClaimPath(path) != valid {
			t.Errorf("validKeycloakClaimPath(%q) = %v", path, !valid)
		}
	}
}

// Unicode format characters (zero-width, bidi controls, BOM, soft hyphen) render as
// nothing or reorder text, so a department carrying one could create or select a team
// that looks like another. Such a value is refused like a control character.
func TestKeycloakDepartmentRefusesFormatCharacters(t *testing.T) {
	for _, value := range []string{"Sa\u200bles", "\u202eSales", "Sales\ufeff", "Sa\u00adles", "\u2066Sales\u2069", "Sa\u200dles"} {
		if keycloakDepartmentValid(value) {
			t.Errorf("department %q accepted", value)
		}
	}
	s, db := newDepartmentTestServer(t, nil)
	if err := db.UpsertAuthTeam(t.Context(), store.AuthTeam{ID: "team_sales", Name: "Sales"}); err != nil {
		t.Fatal(err)
	}
	user, team, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-cf", "department": "Sa\u200bles", "groups": []any{"/teams/fallback"}})
	if err != nil || team != "fallback" {
		t.Fatalf("a department with a format character was used: team=%q err=%v", team, err)
	}
	for _, created := range mustTeamCount(t, db, 2) {
		if strings.ContainsRune(created.Name, '\u200b') {
			t.Fatalf("team created from a department with a format character: %+v", created)
		}
	}
	if events := departmentAuditEvents(t, db, "sso_department_invalid"); len(events) != 1 || events[0].ActorUserID != user.ID {
		t.Fatalf("sso_department_invalid = %+v", events)
	}
	if team, ok := s.keycloakAccessTokenDepartmentTeam(t.Context(), s.keycloakConfig(), map[string]any{"department": "\u202eSales"}); ok {
		t.Fatalf("bearer path used a department with a bidi control: %q", team)
	}
}

// The sso_team_synced detail names teams as people know them; an id appears only for a
// team that has no row (and so no name).
func TestKeycloakDepartmentTeamSyncAuditShowsNames(t *testing.T) {
	s, db := newDepartmentTestServer(t, nil)
	if err := db.UpsertAuthTeam(t.Context(), store.AuthTeam{ID: "team_sales", Name: "Sales"}); err != nil {
		t.Fatal(err)
	}
	user, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-names"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetUserTeam(t.Context(), user.ID, "local-team", "developer"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-names", "department": "sales"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.provisionKeycloakUser(t.Context(), map[string]any{"sub": "dept-names"}); err != nil {
		t.Fatal(err)
	}
	synced := departmentAuditEvents(t, db, "sso_team_synced")
	details := ""
	for _, event := range synced {
		details += event.Detail + "\n"
	}
	if len(synced) != 2 || !strings.Contains(details, `"local-team" → "Sales" source=department`) ||
		!strings.Contains(details, `"Sales" → "" source=withdrawn`) || strings.Contains(details, "team_sales") {
		t.Fatalf("sso_team_synced details:\n%s", details)
	}
}
