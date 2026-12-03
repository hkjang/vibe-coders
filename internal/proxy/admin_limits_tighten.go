package proxy

import (
	"net/http"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

// A team admin may only tighten limits (docs/ADMIN_GUIDE.md §5.1). Its changes, single
// and bulk, pass limitTightenGuard, which the store runs for every target inside the
// write transaction against the state read under the target's lock:
//
//   - rate limits: "unlimited" is refused; a value must not exceed what applies to the
//     target now (any value tightens an unlimited dimension); "inherit" is refused when
//     what it would inherit is higher or unlimited, and for a user also when the user's
//     own value caps all of the user's keys together, a cap inheriting would drop;
//   - spend quotas: a period's quota may be added or lowered, never raised, removed or
//     set to 0, and every dimension (tokens, KRW) limited now stays limited;
//   - a key's per-request ceiling may be lowered or set where there is none, never raised
//     or cleared.
//
// Lowering is the only change allowed, so it does not matter who wrote the current value:
// a team admin cannot loosen a full administrator's limit, nor its own earlier one.

const limitLoosenMessage = "팀 관리자는 한도를 낮추기만 할 수 있습니다"

// limitLoosenError is a team admin's change refused because it would loosen a limit.
type limitLoosenError struct {
	field string // the request field, e.g. "monthly.limit_krw"
	label string // the field as the console names it
}

func (e *limitLoosenError) Error() string {
	return limitLoosenMessage + ". 늘리거나 없앨 수 없는 항목: " + e.label
}

func writeLimitLoosenError(w http.ResponseWriter, e *limitLoosenError) {
	writeJSON(w, http.StatusForbidden, map[string]any{"error": map[string]any{
		"message": e.Error(), "type": "permission_error", "param": e.field, "code": "limit_loosen_forbidden",
	}})
}

// limitLoosens reports whether going from current to next per-minute or spend limit
// loosens it; 0 is unlimited.
func limitLoosens(current, next float64) bool {
	return current > 0 && (next <= 0 || next > current)
}

func limitTightenGuard(lim config.LimitsConfig) store.LimitChangeGuard {
	return func(in store.LimitGuardInput) error {
		change, before := in.Change, in.Before
		for _, dim := range []struct {
			field, label string
			value        *store.LimitRateValue
			pick         func(*store.RateLimitOverride) *int
			fallback     int
		}{
			{"rpm", "분당 요청 수(RPM)", change.RPM, func(o *store.RateLimitOverride) *int { return o.RPM }, max(lim.KeyRPM, 0)},
			{"tpm", "분당 토큰 수(TPM)", change.TPM, func(o *store.RateLimitOverride) *int { return o.TPM }, max(lim.KeyTPM, 0)},
		} {
			if dim.value == nil {
				continue
			}
			refuse := &limitLoosenError{field: dim.field, label: dim.label}
			if !dim.value.Inherit && dim.value.Value <= 0 {
				return refuse
			}
			var own *int
			if before.RateOverride != nil {
				own = dim.pick(before.RateOverride)
			}
			// What the target inherits: the default for a user; for a key its user's
			// override, then the default.
			inherited := dim.fallback
			if before.Scope == "api_key" && in.UserOverride != nil {
				if v := dim.pick(in.UserOverride); v != nil {
					inherited = max(*v, 0)
				}
			}
			current := inherited
			if own != nil {
				current = max(*own, 0)
			}
			next := dim.value.Value
			if dim.value.Inherit {
				next = inherited
				// A user's own value also caps the sum of the user's keys; inheriting drops
				// that cap even where the per-key default is lower.
				if before.Scope == "user" && own != nil && *own > 0 {
					return refuse
				}
			}
			if limitLoosens(float64(current), float64(next)) {
				return refuse
			}
		}
		for _, period := range []struct {
			name, label string
			value       *store.LimitQuotaValue
		}{{"daily", "일", change.Daily}, {"monthly", "월", change.Monthly}} {
			if period.value == nil {
				continue
			}
			// What applies now is the lowest enabled limit of each dimension.
			var tokens, krw float64
			for _, q := range before.Quotas {
				if q.Period != period.name || !q.Enabled {
					continue
				}
				if q.TokenLimit > 0 && (tokens == 0 || float64(q.TokenLimit) < tokens) {
					tokens = float64(q.TokenLimit)
				}
				if q.KRWLimit > 0 && (krw == 0 || q.KRWLimit < krw) {
					krw = q.KRWLimit
				}
			}
			if limitLoosens(tokens, float64(period.value.TokenLimit)) {
				return &limitLoosenError{field: period.name + ".limit_tokens", label: period.label + " 토큰 한도"}
			}
			if limitLoosens(krw, period.value.KRWLimit) {
				return &limitLoosenError{field: period.name + ".limit_krw", label: period.label + " 금액 한도"}
			}
		}
		if change.BudgetLimitKRW != nil && before.BudgetLimitKRW != nil && limitLoosens(*before.BudgetLimitKRW, *change.BudgetLimitKRW) {
			return &limitLoosenError{field: "budget_limit_krw", label: "요청당 예산 한도"}
		}
		return nil
	}
}

// limitGuardFor is the guard of the caller's writes: none for a full administrator.
func (s *Server) limitGuardFor(team *limitsTeamScope) store.LimitChangeGuard {
	if team == nil {
		return nil
	}
	return limitTightenGuard(s.limitsConf())
}
