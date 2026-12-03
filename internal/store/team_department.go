package store

import (
	"context"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// DepartmentTeamMatch is the outcome of matching an IdP department value to a team.
type DepartmentTeamMatch int

const (
	DepartmentTeamUnmatched DepartmentTeamMatch = iota
	DepartmentTeamMatched
	// DepartmentTeamAmbiguous means the value (or its normalised form) names more than
	// one team. It is never resolved to either of them.
	DepartmentTeamAmbiguous
)

// MatchDepartmentTeam matches a department value to exactly one existing team. Tier one is
// an exact match on the canonical id or the name; tier two compares a normalised form of the
// value with the normalised name and id of every team: Unicode NFC (so Korean NFD input from
// some directories matches NFC names), surrounding whitespace trimmed, inner whitespace runs
// collapsed to one space and case folded. A tier that names more than one team stops the
// search as ambiguous rather than picking one. fresh reads the database instead of the
// per-request cache, which provisioning needs so it does not miss a team created on another
// pod a moment ago.
func (s *SQLStore) MatchDepartmentTeam(ctx context.Context, value string, fresh bool) (AuthTeam, DepartmentTeamMatch, error) {
	if strings.TrimSpace(value) == "" {
		return AuthTeam{}, DepartmentTeamUnmatched, nil
	}
	var (
		index teamIndex
		err   error
	)
	if fresh {
		index, err = s.loadTeamIndex(ctx)
	} else {
		index, err = s.authTeamIndex(ctx)
	}
	if err != nil {
		return AuthTeam{}, DepartmentTeamUnmatched, err
	}
	pick := func(match func(AuthTeam) bool) (AuthTeam, DepartmentTeamMatch, bool) {
		var found AuthTeam
		count := 0
		for _, team := range index.all {
			if match(team) {
				found = team
				count++
			}
		}
		switch {
		case count == 1:
			return found, DepartmentTeamMatched, true
		case count > 1:
			return AuthTeam{}, DepartmentTeamAmbiguous, true
		}
		return AuthTeam{}, DepartmentTeamUnmatched, false
	}
	if team, result, done := pick(func(t AuthTeam) bool { return t.ID == value || t.Name == value }); done {
		return team, result, nil
	}
	key := NormalizeDepartmentName(value)
	if team, result, done := pick(func(t AuthTeam) bool {
		return NormalizeDepartmentName(t.Name) == key || NormalizeDepartmentName(t.ID) == key
	}); done {
		return team, result, nil
	}
	return AuthTeam{}, DepartmentTeamUnmatched, nil
}

// NormalizeDepartmentName is the comparison key used by MatchDepartmentTeam. It is never
// stored: a team created from a department keeps the name as the IdP sent it.
func NormalizeDepartmentName(value string) string {
	fields := strings.FieldsFunc(norm.NFC.String(value), unicode.IsSpace)
	var folded strings.Builder
	folded.Grow(len(value))
	for i, field := range fields {
		if i > 0 {
			folded.WriteByte(' ')
		}
		for _, current := range field {
			// The smallest rune of the case-folding orbit, as canonicalAuthTeamIdentity does,
			// so every pair strings.EqualFold accepts also compares equal here.
			minimum := current
			for next := unicode.SimpleFold(current); next != current; next = unicode.SimpleFold(next) {
				if next < minimum {
					minimum = next
				}
			}
			folded.WriteRune(minimum)
		}
	}
	return folded.String()
}

// AuthTeamSource reports, per user, the team the IdP granted at the last SSO login and the
// claim that granted it. Users without an SSO identity are absent.
type AuthTeamSource struct {
	IdPTeam       string
	IdPTeamSource string
}

// AuthTeamSources loads AuthTeamSource for the given users.
func (s *SQLStore) AuthTeamSources(ctx context.Context, userIDs []string) (map[string]AuthTeamSource, error) {
	out := make(map[string]AuthTeamSource, len(userIDs))
	if len(userIDs) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(userIDs)), ",")
	args := make([]any, 0, len(userIDs))
	for _, id := range userIDs {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT user_id, COALESCE(idp_team,''), COALESCE(idp_team_source,'')
		FROM auth_identities WHERE user_id IN (`+placeholders+`) AND COALESCE(idp_team,'') <> ''
		ORDER BY last_login_at ASC`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var userID string
		var source AuthTeamSource
		if err := rows.Scan(&userID, &source.IdPTeam, &source.IdPTeamSource); err != nil {
			return nil, err
		}
		// The most recent login wins when a user has several identities.
		out[userID] = source
	}
	return out, rows.Err()
}
