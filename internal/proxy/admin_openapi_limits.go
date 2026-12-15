package proxy

import "strings"

// OpenAPI contract for limit administration (admin_limits.go). Responses are one open
// object, like the user console's: the shapes are described per operation and may gain
// fields without regenerating the console's contract. Request bodies are specific.

func enrichLimitsAdminOpenAPI(key string, op map[string]any, responses map[string]any) bool {
	method, route, _ := strings.Cut(key, " ")
	if !strings.HasPrefix(route, "/admin/limits/") {
		return false
	}
	errorResponse := func(description string) map[string]any {
		return map[string]any{"description": description, "content": jsonContent(schemaRef("AppError"))}
	}
	query := func(name, description string, schema map[string]any) map[string]any {
		return map[string]any{"name": name, "in": "query", "description": description, "schema": schema}
	}
	text := map[string]any{"type": "string"}
	page := func(sorts ...string) []any {
		withDesc := make([]string, 0, len(sorts)*2)
		for _, s := range sorts {
			withDesc = append(withDesc, s, "-"+s)
		}
		return []any{
			query("q", "Text to search for.", text),
			query("team", "Team id (or, for keys, the team value the key stores).", text),
			query("sort", "Column to order by; a leading - orders descending.", map[string]any{"type": "string", "enum": withDesc}),
			query("limit", "Page size.", map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "default": 25}),
			query("offset", "Rows to skip.", map[string]any{"type": "integer", "minimum": 0, "maximum": 1000000}),
		}
	}
	const row = " Each row carries the quotas that apply (own ones marked own: true, inherited global, team and — for a key — user quotas) measured exactly as enforcement measures them (committed usage plus in-flight reservations), the month-to-date spend, spend_ratio (the highest quota ratio, null when none applies), and rate_limit: the effective per-key rpm/tpm (0 = unlimited) with their source (default, user or api_key), the user's cap on all their keys together (user_rpm/user_tpm), the row's own override, the current rate on this instance and the requests throttled in the last 24 hours."
	const teamScope = " A team_admin sees only users and keys of its own team."
	const tighten = " A team_admin may only tighten: no unlimited rate, no rate above what applies now, no inherit that raises it (nor, for a user, one that drops the user's cap on all their keys), no quota raised, removed or set to 0, no per-request ceiling raised or cleared. Such a change is refused with 403 limit_loosen_forbidden, whose param names the field and whose message names it in Korean; checked per target inside the write transaction."
	const notFound = "limit_target_not_found: the user or key does not exist, is revoked, or is outside the team of a team_admin."

	var parameters []any
	body := ""
	responses["200"] = successResponse("LimitsAdminObject")
	switch method + " " + route {
	case "get /admin/limits/users":
		op["description"] = "One page of users with their limits; usage is measured for the page's rows only." + row + teamScope + " spend, throttled and spend_ratio order by month-to-date spend from the day totals, 429s in the last 24 hours, and spend over the user's own monthly KRW quota."
		parameters = page("email", "name", "team", "keys", "spend", "throttled", "spend_ratio")
	case "get /admin/limits/keys":
		op["description"] = "One page of API keys (revoked keys left out) with their limits, the per-request ceiling (budget_limit_krw), model restrictions, expiry and owner." + row + teamScope
		parameters = append(page("name", "owner", "team", "created_at", "spend", "throttled", "spend_ratio", "budget"), query("user", "Only the keys of this user id.", text))
	case "get /admin/limits/users/{id}", "get /admin/limits/keys/{id}":
		op["description"] = "One target: its row, its own editable settings (own: daily, monthly, rate_override and for a key budget_limit_krw) and the revision a change must send back. A user also lists its keys." + teamScope
		responses["404"] = errorResponse(notFound)
	case "put /admin/limits/users/{id}", "put /admin/limits/keys/{id}":
		op["description"] = "Change one target's own daily and monthly quotas, rate override and (for a key) per-request ceiling in one atomic, audited write, and return the target as GET does. Fields left out are unchanged. The revision must be the one last read: a target changed in between is refused with 409 limit_conflict." + teamScope + tighten
		body = "LimitsTargetWrite"
		responses["404"] = errorResponse(notFound)
		responses["409"] = errorResponse("limit_conflict: the target changed since its revision was read.")
	case "post /admin/limits/bulk":
		op["description"] = "Apply the same change to up to 500 users or keys in one transaction recorded as one audit row with the target list. With dry_run true nothing is written: the response lists every target's settings before and after, and how many would change; for a team_admin each target it may not change carries refusal {code, field, message} (null otherwise) and refused counts them, while the apply is refused whole with 403. Targets are locked in id order, so overlapping bulk changes queue instead of deadlocking. Then send the same body with dry_run false." + teamScope + tighten
		body = "LimitsBulkRequest"
		responses["404"] = errorResponse(notFound)
	case "get /admin/limits/defaults":
		op["description"] = "The defaults every user and key inherits: the default per-key rate limit (the limits.key_rpm and limits.key_tpm settings, with their source), the global quotas with usage, how many users have no rate override of their own, and the revision a change must send back."
	case "put /admin/limits/defaults":
		op["description"] = "Change the global daily/monthly quotas and the default per-key rate limit in one transaction: the revision is checked under a lock, the quotas and the runtime settings (with their history) commit together or not at all, and of two saves of one revision exactly one succeeds. A team_admin cannot change the defaults."
		body = "LimitsDefaultsWrite"
		responses["409"] = errorResponse("limit_conflict: the defaults changed since their revision was read.")
	case "get /admin/limits/live":
		op["description"] = "Who is using the gateway right now. Every instance counts completed requests per API key in ten-second buckets in the background and writes them to the database; this sums all instances over the window (the bucket still open is left out, so figures lag by up to about ten seconds), groups keys under their user (a key without a user is its own group, id key:<id>) and ranks the groups. rpm and tpm are the window's requests and tokens per minute; tokens are those the requests reported on completion, so a request still streaming is not counted yet. Each group carries its masked label (name and email are never returned in full), team, totals, token_share and its keys with their status, revision (send it back with a key suspension through PATCH /admin/api-keys/{id}) and effective limit_rpm/limit_tpm (0 = unlimited). collector describes this instance's collection: events or buckets it dropped because a queue was full or the database failed. Several callers within two seconds share one read." + teamScope
		parameters = []any{
			query("window", "Window in seconds.", map[string]any{"type": "integer", "enum": []int{60, 300, 900, 3600}, "default": 60}),
			query("sort", "What to rank by, descending.", map[string]any{"type": "string", "enum": []string{"tokens", "requests", "throttled", "errors"}, "default": "tokens"}),
			query("limit", "Groups to return.", map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "default": 20}),
		}
	default:
		return false
	}
	if len(parameters) > 0 {
		op["parameters"] = parameters
	}
	if body != "" {
		op["requestBody"] = requestBody(body)
		responses["400"] = errorResponse("The body is not valid JSON, or a field is unknown, missing or out of range.")
	} else {
		responses["400"] = errorResponse("A parameter is malformed or out of range.")
	}
	required := "admin:read"
	if method != "get" {
		required = "admin:write"
	}
	responses["401"] = errorResponse("invalid_api_key: the token is missing or invalid.")
	responses["403"] = errorResponse("admin_write_required: an administrator who may read but lacks " + required + "; team_scope_denied: a team_admin changing the defaults; limit_loosen_forbidden: a team_admin loosening a limit.")
	return true
}

func limitsAdminOpenAPISchemas() map[string]any {
	quota := map[string]any{
		"nullable": true, "type": "object", "additionalProperties": false,
		"description": "One period's limits; null, or both 0, removes the quota.",
		"properties": map[string]any{
			"limit_tokens": map[string]any{"type": "integer", "minimum": 0},
			"limit_krw":    map[string]any{"type": "number", "minimum": 0},
		},
	}
	rate := map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"mode"},
		"properties": map[string]any{
			"mode":  map[string]any{"type": "string", "enum": []string{"inherit", "unlimited", "value"}},
			"value": map[string]any{"type": "integer", "minimum": 1, "description": "Per minute; required when mode is value."},
		},
	}
	change := map[string]any{
		"daily": quota, "monthly": quota, "rpm": rate, "tpm": rate,
		"budget_limit_krw": map[string]any{"type": "number", "minimum": 0, "description": "Keys only: the per-request cost ceiling; 0 removes it."},
		"note":             map[string]any{"type": "string", "maxLength": 500},
	}
	write := map[string]any{"revision": map[string]any{"type": "string"}}
	for k, v := range change {
		write[k] = v
	}
	return map[string]any{
		"LimitsAdminObject": map[string]any{"type": "object", "additionalProperties": true, "description": "A limit administration response. Deliberately open: the members are described per operation."},
		"LimitsTargetWrite": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"revision"}, "properties": write},
		"LimitsBulkRequest": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"scope", "ids", "change", "dry_run"}, "properties": map[string]any{
			"scope":   map[string]any{"type": "string", "enum": []string{"user", "api_key"}},
			"ids":     map[string]any{"type": "array", "minItems": 1, "maxItems": 500, "items": map[string]any{"type": "string"}},
			"change":  map[string]any{"type": "object", "additionalProperties": false, "properties": change},
			"dry_run": map[string]any{"type": "boolean"},
		}},
		"LimitsDefaultsWrite": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"revision"}, "properties": map[string]any{
			"revision": map[string]any{"type": "string"},
			"daily":    quota, "monthly": quota,
			"key_rpm": map[string]any{"type": "integer", "minimum": 0, "description": "Default requests per minute of one key; 0 is off."},
			"key_tpm": map[string]any{"type": "integer", "minimum": 0, "description": "Default tokens per minute of one key; 0 is off."},
		}},
	}
}
