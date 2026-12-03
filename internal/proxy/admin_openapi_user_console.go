package proxy

import "strings"

// OpenAPI contract for the user console API (user_console_api.go), following
// docs/USER_CONSOLE_DESIGN.md section 3.
//
// Every 200 JSON response is the same open object, UserConsoleObject, for the reason the
// work intelligence responses are: the shapes are described per operation and may gain
// fields without regenerating the console's contract. Parameters and request bodies are
// specific, because the console builds its requests from them.

// userConsoleOpenAPIRoutes are the routes enrichUserConsoleOpenAPI owns.
var userConsoleOpenAPIRoutes = map[string]struct{}{
	"/me/usage": {}, "/me/logs": {}, "/me/logs.csv": {}, "/me/limits": {}, "/me/rate-limits": {}, "/me/capacity": {},
	"/me/playground/models": {}, "/me/playground/stream": {},
	"/me/notices": {}, "/me/notices/{id}/read": {}, "/me/feedback": {},
	"/admin/notices": {}, "/admin/notices/{id}": {},
	"/admin/feedback": {}, "/admin/feedback/summary": {}, "/admin/feedback/{id}": {},
}

func enrichUserConsoleOpenAPI(key string, op map[string]any, responses map[string]any) bool {
	method, route, _ := strings.Cut(key, " ")
	if _, ok := userConsoleOpenAPIRoutes[route]; !ok {
		return false
	}
	errorResponse := func(description string) map[string]any {
		return map[string]any{"description": description, "content": jsonContent(schemaRef("AppError"))}
	}
	query := func(name, description string, schema map[string]any) map[string]any {
		return map[string]any{"name": name, "in": "query", "description": description, "schema": schema}
	}
	text := func() map[string]any { return map[string]any{"type": "string"} }
	day := func() map[string]any { return map[string]any{"type": "string", "format": "date"} }
	enum := func(values ...string) map[string]any { return map[string]any{"type": "string", "enum": values} }
	limit := func(maximum, fallback int) map[string]any {
		return query("limit", "Page size.", map[string]any{"type": "integer", "minimum": 1, "maximum": maximum, "default": fallback})
	}
	offset := query("offset", "Rows to skip.", map[string]any{"type": "integer", "minimum": 0})
	logFilters := func() []any {
		return []any{
			query("from", "First day of the period, a Seoul calendar date (YYYY-MM-DD). The default period is the last 7 days; at most 90 days.", day()),
			query("to", "Last day of the period, a Seoul calendar date (YYYY-MM-DD).", day()),
			query("model", "Model name.", text()),
			query("status", "ok (2xx), error (5xx and upstream errors) or blocked (4xx: policy and limit blocks).", enum("ok", "error", "blocked")),
			query("key_id", "One of the caller's own API keys; another key returns 404 key_not_found.", text()),
			query("q", "Request ID prefix.", text()),
		}
	}
	const ownOnly = " Only requests sent with the caller's own API keys are counted; no prompt or response text is returned."
	const busy = "console_busy: two heavy console reads of the caller are already running; retry after the Retry-After seconds."
	const sessionOnly = "playground_session_required: the playground accepts only a signed-in session token, not an API key."

	var parameters []any
	body := ""
	responses["200"] = successResponse("UserConsoleObject")
	switch method + " " + route {
	case "get /me/usage":
		op["description"] = "Requests, tokens, cost, cache hit rate and latency for the period next to the previous period of the same length, by day (empty days are zero), by model with unit prices, by key, and by day and model for the eight most expensive models. Day boundaries are Asia/Seoul; amounts are KRW." + ownOnly
		parameters = []any{
			query("days", "Length of the period in days.", map[string]any{"type": "integer", "minimum": 1, "maximum": 90, "default": 30}),
			query("model", "Model name.", text()),
			query("key_id", "One of the caller's own API keys; another key returns 404 key_not_found.", text()),
		}
		responses["404"] = errorResponse("key_not_found: key_id is not one of the caller's keys.")
		responses["429"] = errorResponse(busy)
	case "get /me/logs":
		op["description"] = "The caller's requests, newest first, one keyset page at a time: model, provider, endpoint, status, latency, tokens, cost, key and error code. Pass next_cursor back as cursor for the next page. The detail of one request is GET /me/requests/{id}/receipt." + ownOnly
		parameters = append(logFilters(), limit(200, 50), query("cursor", "next_cursor of the previous page.", text()))
		responses["404"] = errorResponse("key_not_found: key_id is not one of the caller's keys.")
	case "get /me/logs.csv":
		op["description"] = "The same rows as /me/logs with the same filter as CSV: UTF-8 with a byte order mark, at most 10,000 rows, cells guarded against formula injection."
		parameters = logFilters()
		responses["200"] = map[string]any{"description": "UTF-8 CSV with a byte order mark.", "content": map[string]any{"text/csv": map[string]any{"schema": map[string]any{"type": "string"}}}}
		responses["404"] = errorResponse("key_not_found: key_id is not one of the caller's keys.")
		responses["429"] = errorResponse(busy)
	case "get /me/limits":
		op["description"] = "The quotas that actually apply to the caller (global, their team, their keys, their own user quota across all their keys, and the address their keys last sent a request from) with usage and reset time, per-key budgets and model restrictions, their team's budgets, month-to-date and projected spend, and recent blocked requests. Empty lists mean no limit is configured."
	case "get /me/rate-limits":
		op["description"] = "The caller's effective per-key requests-per-minute and tokens-per-minute limits (0 = unlimited) with their source (default, user or api_key), each key's own effective limit, the cap on all of the caller's keys together when an administrator set one (user_cap), request size limits, the current rate of each of the caller's keys, the peaks observed over the last 24 hours by hour, and how often the caller was throttled."
	case "get /me/capacity":
		op["description"] = "For the models the caller used in the window: status, error rate, latency percentiles, time to first chunk and output tokens per second, with requests, tokens and peak rates by hour and the headroom against the rate limits."
		parameters = []any{query("hours", "Length of the window in hours.", map[string]any{"type": "integer", "minimum": 1, "maximum": 168, "default": 24})}
		responses["429"] = errorResponse(busy)
	case "get /me/playground/models":
		op["description"] = "Whether the caller can chat in the playground (reason no_key or scope_missing when not), the models their keys allow with prices and tags, the default model, and their usable keys. Key secrets are never returned. Requires a signed-in session."
		responses["403"] = errorResponse(sessionOnly)
	case "post /me/playground/stream":
		op["description"] = "Relay a /v1/chat/completions stream under one of the caller's own keys (key_id, or the most recently used active key), through the whole pipeline: quota, DLP, policy, rate limit and request log. The key secret is not needed. At most 100 messages and 1 MiB. Requires a signed-in session: an API key client calls /v1 directly."
		body = "UserConsolePlaygroundRequest"
		responses["200"] = map[string]any{"description": "Server-sent events in the /v1/chat/completions stream format.", "content": map[string]any{"text/event-stream": map[string]any{"schema": map[string]any{"type": "string"}}}}
		responses["403"] = errorResponse("scope_missing: the key lacks the chat:completion scope; ip_denied: the key is not allowed from this address; or " + sessionOnly)
		responses["404"] = errorResponse("key_not_found: key_id is not one of the caller's keys.")
		responses["409"] = errorResponse("playground_no_key: the caller has no usable key.")
		responses["429"] = errorResponse("rate_limit_exceeded, or a quota is exhausted.")
	case "get /me/notices":
		op["description"] = "Notices inside their publication period that are addressed to the caller's role, with whether the caller has read each, and the unread count."
		parameters = []any{limit(100, 20)}
	case "post /me/notices/{id}/read":
		op["description"] = "Mark one notice as read by the caller."
		responses["404"] = errorResponse("The notice does not exist or is not addressed to the caller.")
	case "get /me/feedback":
		op["description"] = "The feedback and inquiries the caller submitted, with status and the operator's reply."
		parameters = []any{query("kind", "Restrict to feedback or inquiries.", enum("feedback", "inquiry")), limit(200, 50), offset}
	case "post /me/feedback":
		op["description"] = "Submit feedback or an inquiry and return the stored row (201). The message is redacted before it is stored. At most 10 submissions per user per hour."
		body = "UserConsoleFeedbackCreate"
		delete(responses, "200")
		responses["201"] = map[string]any{"description": "Created", "content": jsonContent(schemaRef("UserConsoleObject"))}
		responses["429"] = errorResponse("More than 10 submissions in one hour.")
	case "get /admin/notices":
		op["description"] = "Every notice, including disabled, scheduled and expired ones."
	case "post /admin/notices":
		op["description"] = "Create a notice and return it. Recorded in the audit log."
		body = "UserConsoleNoticeWrite"
	case "put /admin/notices/{id}":
		op["description"] = "Replace a notice and return it. Recorded in the audit log."
		body = "UserConsoleNoticeWrite"
		responses["404"] = errorResponse("The notice does not exist.")
	case "delete /admin/notices/{id}":
		op["description"] = "Delete a notice with its read marks. Recorded in the audit log."
		responses["404"] = errorResponse("The notice does not exist.")
	case "get /admin/feedback":
		op["description"] = "Feedback and inquiries of every user with the author's email, one page at a time. A team_admin sees only those of users in its team."
		parameters = []any{
			query("kind", "Restrict to feedback or inquiries.", enum("feedback", "inquiry")),
			query("status", "Handling status.", enum("open", "in_progress", "answered", "closed")),
			query("q", "Text to search in subject, message and author email.", text()),
			limit(200, 50), offset,
		}
	case "get /admin/feedback/summary":
		op["description"] = "Counts of feedback and inquiries by kind and status (for a team_admin, of its team's users)."
	case "patch /admin/feedback/{id}":
		op["description"] = "Set the status of one feedback or inquiry, reply to it, or both, and return the updated row. Recorded in the audit log. A team_admin may answer those of users in its team only."
		body = "UserConsoleFeedbackUpdate"
		responses["404"] = errorResponse("The feedback or inquiry does not exist, or belongs to a user outside the team of a team_admin.")
	default:
		return false
	}

	if len(parameters) > 0 {
		op["parameters"] = parameters
	}
	switch {
	case body != "":
		op["requestBody"] = requestBody(body)
		responses["400"] = errorResponse("The body is not valid JSON, or a field or parameter is missing or out of range.")
	case len(parameters) > 0 || strings.Contains(route, "{"):
		responses["400"] = errorResponse("A parameter is malformed or out of range.")
	}
	if strings.HasPrefix(route, "/admin/") {
		required := "admin:read"
		if method != "get" {
			required = "admin:write"
		}
		responses["401"] = errorResponse("invalid_api_key: the token is missing or invalid.")
		responses["403"] = errorResponse("forbidden: a valid session token that lacks " + required + ".")
		if strings.HasPrefix(route, "/admin/notices") && method != "get" {
			responses["403"] = errorResponse("forbidden: a valid session token that lacks admin:write; notice_scope_denied: a team-scoped administrator (team_admin) cannot change global notices.")
		}
	} else {
		responses["401"] = errorResponse("invalid_api_key: the caller could not be identified from a session token or an owned API key.")
	}
	return true
}

func userConsoleOpenAPISchemas() map[string]any {
	object := func(required []string, properties map[string]any) map[string]any {
		return map[string]any{"type": "object", "additionalProperties": false, "required": required, "properties": properties}
	}
	text := map[string]any{"type": "string"}
	flag := map[string]any{"type": "boolean"}
	bounded := func(maximum int) map[string]any { return map[string]any{"type": "string", "maxLength": maximum} }
	return map[string]any{
		"UserConsoleObject": map[string]any{"type": "object", "additionalProperties": true, "description": "A user console response. Deliberately open: the members are described per operation and may gain fields without a contract change."},
		"UserConsolePlaygroundRequest": object([]string{"model", "messages"}, map[string]any{
			"model": map[string]any{"type": "string", "minLength": 1},
			"messages": map[string]any{"type": "array", "minItems": 1, "maxItems": 100, "items": object([]string{"role", "content"}, map[string]any{
				"role": map[string]any{"type": "string", "enum": []string{"system", "user", "assistant"}}, "content": text,
			})},
			"system":      text,
			"temperature": map[string]any{"type": "number", "minimum": 0, "maximum": 2},
			"top_p":       map[string]any{"type": "number", "minimum": 0, "maximum": 1},
			"max_tokens":  map[string]any{"type": "integer", "minimum": 1},
			"key_id":      text,
		}),
		"UserConsoleFeedbackCreate": object([]string{"kind", "category", "message"}, map[string]any{
			"kind":     map[string]any{"type": "string", "enum": []string{"feedback", "inquiry"}},
			"category": map[string]any{"type": "string", "description": "feedback: ui, quality, feature or other. inquiry: account, key, billing, error or other.", "enum": []string{"ui", "quality", "feature", "account", "key", "billing", "error", "other"}},
			"subject":  bounded(160),
			"message":  map[string]any{"type": "string", "minLength": 1, "maxLength": 4000},
			"rating":   map[string]any{"type": "integer", "minimum": 1, "maximum": 5, "description": "Feedback only."},
			"page":     text,
		}),
		"UserConsoleNoticeWrite": object([]string{"title", "body", "level"}, map[string]any{
			"title":          map[string]any{"type": "string", "minLength": 1, "maxLength": 120},
			"body":           map[string]any{"type": "string", "maxLength": 4000, "description": "Plain text."},
			"level":          map[string]any{"type": "string", "enum": []string{"info", "success", "warning", "critical"}},
			"pinned":         flag,
			"link_url":       map[string]any{"type": "string", "description": "Empty, or starting with https://, http:// or /app/."},
			"link_label":     text,
			"starts_at":      map[string]any{"type": "string", "description": "RFC 3339 time the notice becomes visible; empty for immediately."},
			"ends_at":        map[string]any{"type": "string", "description": "RFC 3339 time the notice stops being visible; empty for never."},
			"audience_roles": map[string]any{"type": "array", "items": text, "description": "Roles the notice is addressed to; empty for everyone."},
			"enabled":        flag,
		}),
		// Both members are optional, so there is no required list (an empty one is not valid OpenAPI 3.0).
		"UserConsoleFeedbackUpdate": map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{
			"status": map[string]any{"type": "string", "enum": []string{"open", "in_progress", "answered", "closed"}},
			"reply":  bounded(4000),
		}},
	}
}
