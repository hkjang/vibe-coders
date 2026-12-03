package proxy

import (
	"context"
	"log/slog"
	"time"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

// Per-user and per-key rate-limit overrides (docs/ADMIN_GUIDE.md, "한도 관리").
//
// limits.key_rpm and limits.key_tpm are the default every key inherits. An administrator
// may override them for one key or for one user; each dimension resolves on its own:
//
//	key override → user override → global default
//
// A nil dimension inherits, 0 is unlimited. A user override does a second thing: it caps
// the sum of all the user's keys, counted in a bucket of its own, so a user cannot
// multiply their allowance by creating keys.
//
// The overrides live in rate_limit_overrides and are held here as one immutable snapshot,
// replaced on every change this instance makes and re-read periodically for changes other
// instances make. The request path reads the snapshot with one atomic load; with no
// overrides it is nil, and with the global default off too the step returns before
// touching anything (stepRateLimit).

type rateOverrideValues struct {
	rpm, tpm *int
}

// rateOverrideSet is one snapshot of every override. It is never modified once stored.
type rateOverrideSet struct {
	byKey  map[string]rateOverrideValues
	byUser map[string]rateOverrideValues
}

func newRateOverrideSet(rows []store.RateLimitOverride) *rateOverrideSet {
	if len(rows) == 0 {
		return nil
	}
	set := &rateOverrideSet{byKey: map[string]rateOverrideValues{}, byUser: map[string]rateOverrideValues{}}
	for _, row := range rows {
		values := rateOverrideValues{rpm: row.RPM, tpm: row.TPM}
		switch row.Scope {
		case "api_key":
			set.byKey[row.ScopeValue] = values
		case "user":
			set.byUser[row.ScopeValue] = values
		}
	}
	return set
}

// Where an effective rate limit comes from.
const (
	rateSourceDefault = "default"
	rateSourceUser    = "user"
	rateSourceKey     = "api_key"
)

// effectiveRateLimit is what one request of one key is limited by.
type effectiveRateLimit struct {
	// KeyRPM and KeyTPM limit the key's own bucket (0 = off), from the source named.
	KeyRPM, KeyTPM             int
	KeyRPMSource, KeyTPMSource string
	// UserRPM and UserTPM cap all of the user's keys together (0 = off); they are set only
	// by a user override.
	UserID           string
	UserRPM, UserTPM int
}

func (e effectiveRateLimit) keyOn() bool  { return e.KeyRPM > 0 || e.KeyTPM > 0 }
func (e effectiveRateLimit) userOn() bool { return e.UserID != "" && (e.UserRPM > 0 || e.UserTPM > 0) }

// resolveRateLimit applies the precedence above to one key of one user.
func resolveRateLimit(lim config.LimitsConfig, set *rateOverrideSet, apiKeyID, userID string) effectiveRateLimit {
	e := effectiveRateLimit{
		KeyRPM: max(lim.KeyRPM, 0), KeyTPM: max(lim.KeyTPM, 0),
		KeyRPMSource: rateSourceDefault, KeyTPMSource: rateSourceDefault,
		UserID: userID,
	}
	if set == nil {
		return e
	}
	if userID != "" {
		if u, ok := set.byUser[userID]; ok {
			if u.rpm != nil {
				e.KeyRPM, e.KeyRPMSource, e.UserRPM = max(*u.rpm, 0), rateSourceUser, max(*u.rpm, 0)
			}
			if u.tpm != nil {
				e.KeyTPM, e.KeyTPMSource, e.UserTPM = max(*u.tpm, 0), rateSourceUser, max(*u.tpm, 0)
			}
		}
	}
	if k, ok := set.byKey[apiKeyID]; ok {
		if k.rpm != nil {
			e.KeyRPM, e.KeyRPMSource = max(*k.rpm, 0), rateSourceKey
		}
		if k.tpm != nil {
			e.KeyTPM, e.KeyTPMSource = max(*k.tpm, 0), rateSourceKey
		}
	}
	return e
}

// effectiveRateLimit resolves the current limits of a key owned by userID.
func (s *Server) effectiveRateLimit(apiKeyID, userID string) effectiveRateLimit {
	return resolveRateLimit(s.limitsConf(), s.rateOverrides.Load(), apiKeyID, userID)
}

// userOverride returns the user's own override and whether there is one.
func (s *Server) userRateOverride(userID string) (rateOverrideValues, bool) {
	set := s.rateOverrides.Load()
	if set == nil || userID == "" {
		return rateOverrideValues{}, false
	}
	v, ok := set.byUser[userID]
	return v, ok
}

// userRateBucket is the limiter key of a user's shared bucket. The NUL byte keeps it
// apart from every API key id.
func userRateBucket(userID string) string { return "user\x00" + userID }

// rateLimiterInUse reports whether anything can be rate limited: a global default or at
// least one override.
func (s *Server) rateLimiterInUse() bool {
	lim := s.limitsConf()
	return lim.KeyRPM > 0 || lim.KeyTPM > 0 || s.rateOverrides.Load() != nil
}

// reloadRateOverrides replaces the snapshot with what the database holds. When nothing
// can be limited any more the counters are dropped, as when the global default is
// switched off: the request path stops touching them, so nothing else would.
func (s *Server) reloadRateOverrides(ctx context.Context) error {
	rows, err := s.db.ListRateLimitOverrides(ctx)
	if err != nil {
		return err
	}
	s.rateOverrides.Store(newRateOverrideSet(rows))
	if !s.rateLimiterInUse() {
		s.keyLimiter.reset()
	}
	return nil
}

// startRateOverrideReloader loads the overrides once and then re-reads them every
// interval, so a change made on another instance applies here within one interval. It
// follows the runtime settings reload: with no interval there is no polling.
func (s *Server) startRateOverrideReloader(interval time.Duration) {
	if s.db == nil {
		return
	}
	if err := s.reloadRateOverrides(context.Background()); err != nil {
		slog.Warn("load rate limit overrides failed", "error", err)
	}
	if interval <= 0 {
		return
	}
	parent := s.db.LifecycleContext()
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-parent.Done():
				return
			case <-t.C:
			}
			ctx, cancel := context.WithTimeout(parent, 10*time.Second)
			if err := s.reloadRateOverrides(ctx); err != nil {
				// Keep the last snapshot: a read failure must not lift every override.
				slog.Warn("reload rate limit overrides failed", "error", err)
			}
			cancel()
		}
	}()
}
