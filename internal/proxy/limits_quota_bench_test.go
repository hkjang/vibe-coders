package proxy

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

// benchQuotaServer is a server over a fresh SQLite store with one key of one user,
// some traffic, and the quotas a typical deployment has: a global and a key quota.
func benchQuotaServer(b *testing.B) *Server {
	b.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", DSN: filepath.Join(b.TempDir(), "bench.db")})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		b.Fatal(err)
	}
	now := time.Now().UTC()
	for _, id := range []string{"k-bench", "k-bench-2"} {
		if err := db.UpsertAPIKey(ctx, store.APIKeyRecord{ID: id, Name: id, KeyHash: "h-" + id, Owner: "o", UserID: "u-bench",
			Team: "alpha", Role: "member", Status: "active", CreatedAt: now}); err != nil {
			b.Fatal(err)
		}
	}
	for _, q := range []store.QuotaRecord{
		{ID: "q-global", Scope: "global", ScopeValue: "*", Period: "monthly", TokenLimit: 1 << 40, Enabled: true},
		{ID: "q-key", Scope: "api_key", ScopeValue: "k-bench", Period: "daily", KRWLimit: 1e12, Enabled: true},
	} {
		if err := db.UpsertQuota(ctx, q); err != nil {
			b.Fatal(err)
		}
	}
	s := &Server{db: db, metrics: &Metrics{}}
	return s
}

// BenchmarkCheckQuotasKeyAndGlobal is the quota step of a request whose key has a key
// quota and sits under a global one, with the team already known from authentication.
func BenchmarkCheckQuotasKeyAndGlobal(b *testing.B) {
	s := benchQuotaServer(b)
	team := "alpha"
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d, err := s.checkQuotas(ctx, "k-bench", "127.0.0.1", &quotaKeyOwner{Team: team, UserID: "u-bench"})
		if err != nil || !d.Allowed {
			b.Fatalf("refused: %+v %v", d, err)
		}
	}
}

// BenchmarkCheckQuotasWithUserQuota is the same request when its user also has a
// monthly quota: the one extra usage query a user quota costs.
func BenchmarkCheckQuotasWithUserQuota(b *testing.B) {
	s := benchQuotaServer(b)
	if err := s.db.UpsertQuota(context.Background(), store.QuotaRecord{ID: "q-user", Scope: "user", ScopeValue: "u-bench",
		Period: "monthly", KRWLimit: 1e12, Enabled: true}); err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	known := &quotaKeyOwner{Team: "alpha", UserID: "u-bench"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d, err := s.checkQuotas(ctx, "k-bench", "127.0.0.1", known)
		if err != nil || !d.Allowed {
			b.Fatalf("refused: %+v %v", d, err)
		}
	}
}

// BenchmarkRateLimitStepOverridesElsewhere is a key with no limit of its own while other
// users and keys have overrides: one map lookup per table, then nothing to enforce.
func BenchmarkRateLimitStepOverridesElsewhere(b *testing.B) {
	s := &Server{metrics: &Metrics{}}
	s.rateOverrides.Store(newRateOverrideSet([]store.RateLimitOverride{
		{Scope: "user", ScopeValue: "someone-else", RPM: intp(10)},
		{Scope: "api_key", ScopeValue: "another-key", TPM: intp(100)},
	}))
	rc := rateLimitPipeline(s, "key_bench")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !rc.stepRateLimit() {
			b.Fatal("refused")
		}
	}
}

// BenchmarkRateLimitStepUserCap is a key limited through its user's override: the key's
// bucket and the user's shared bucket are both admitted.
func BenchmarkRateLimitStepUserCap(b *testing.B) {
	s := &Server{metrics: &Metrics{}}
	s.rateOverrides.Store(newRateOverrideSet([]store.RateLimitOverride{
		{Scope: "user", ScopeValue: "u-bench", RPM: intp(1 << 30), TPM: intp(1 << 40)},
	}))
	rc := rateLimitPipeline(s, "key_bench")
	rc.authCtx = &store.AuthContext{APIKeyID: "key_bench", UserID: "u-bench"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !rc.stepRateLimit() {
			b.Fatal("refused")
		}
	}
}
