package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"vibe-coders/internal/config"
)

// The bearer path matches a department against the cached team index; a team created or
// renamed afterwards is seen at once because every team write invalidates the cache.
func TestMatchDepartmentTeamCachedIndexFollowsTeamWrites(t *testing.T) {
	db := openStoreForTest(t)
	defer db.Close()
	ctx := context.Background()
	if _, result, err := db.MatchDepartmentTeam(ctx, "platform  ENG", false); err != nil || result != DepartmentTeamUnmatched {
		t.Fatalf("before the team exists: %v %v", result, err)
	}
	if err := db.UpsertAuthTeam(ctx, AuthTeam{ID: "team_platform", Name: "Platform Eng"}); err != nil {
		t.Fatal(err)
	}
	if team, result, err := db.MatchDepartmentTeam(ctx, "platform  ENG", false); err != nil || result != DepartmentTeamMatched || team.ID != "team_platform" {
		t.Fatalf("after create: %+v %v %v", team, result, err)
	}
	if err := db.UpsertAuthTeam(ctx, AuthTeam{ID: "team_platform", Name: "Core Platform"}); err != nil {
		t.Fatal(err)
	}
	if _, result, err := db.MatchDepartmentTeam(ctx, "platform eng", false); err != nil || result != DepartmentTeamUnmatched {
		t.Fatalf("the old name still matches after a rename: %v %v", result, err)
	}
	if team, result, err := db.MatchDepartmentTeam(ctx, "CORE platform", false); err != nil || result != DepartmentTeamMatched || team.ID != "team_platform" {
		t.Fatalf("after rename: %+v %v %v", team, result, err)
	}
	if err := db.UpsertAuthTeam(ctx, AuthTeam{ID: "team_other", Name: "core  platform"}); err != nil {
		t.Fatal(err)
	}
	if _, result, err := db.MatchDepartmentTeam(ctx, "Core Platform ", false); err != nil || result != DepartmentTeamAmbiguous {
		t.Fatalf("two teams normalising alike: %v %v", result, err)
	}
}

// BenchmarkMatchDepartmentTeam2000Teams measures the bearer-path match (cached index)
// against 2,000 teams: a department matched only after normalisation, and one that
// matches nothing (the worst case: both tiers are consulted).
func BenchmarkMatchDepartmentTeam2000Teams(b *testing.B) {
	ctx := context.Background()
	db, err := Open(ctx, config.DatabaseConfig{Driver: "sqlite", DSN: filepath.Join(b.TempDir(), "gateway.db")})
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		b.Fatal(err)
	}
	for i := range 2000 {
		if err := db.UpsertAuthTeam(ctx, AuthTeam{ID: fmt.Sprintf("team_%04d", i), Name: fmt.Sprintf("개발 본부 %04d 팀", i)}); err != nil {
			b.Fatal(err)
		}
	}
	for _, bench := range []struct {
		name, value string
		want        DepartmentTeamMatch
	}{
		{"matched", "  개발   본부 1999 팀 ", DepartmentTeamMatched},
		{"unmatched", "영업 본부 0001 팀", DepartmentTeamUnmatched},
	} {
		b.Run(bench.name, func(b *testing.B) {
			if _, result, err := db.MatchDepartmentTeam(ctx, bench.value, false); err != nil || result != bench.want {
				b.Fatalf("result %v err %v", result, err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				_, _, _ = db.MatchDepartmentTeam(ctx, bench.value, false)
			}
		})
	}
}
