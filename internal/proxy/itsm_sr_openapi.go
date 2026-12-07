package proxy

// OpenAPI contract of the ITSM SR policy, the pre-issue check and the SR members of
// key catalogs (docs/ADMIN_GUIDE.md, "ITSM SR 연동").

func enrichITSMSROpenAPI(key string, op, responses map[string]any) {
	errorResponses := func(codes map[string]string) {
		for code, description := range codes {
			responses[code] = map[string]any{"description": description, "content": jsonContent(schemaRef("AppError"))}
		}
	}
	switch key {
	case "get /admin/itsm-sr/config":
		op["description"] = "The ITSM SR policy for API key issuance. Before an administrator saves one, the default policy is returned with source=default (required on every route unless ITSM_SR_REQUIRED=false). The check URL credential is never returned; verify.auth.key_set says whether one is stored."
		responses["200"] = successResponse("ITSMSRConfigState")
		errorResponses(map[string]string{"401": "Authentication required", "503": "Policy could not be read"})
	case "put /admin/itsm-sr/config":
		op["description"] = "Replaces the policy when expected_version still matches. auth_key omitted or null keeps the stored credential, an empty string clears it, a value replaces it (sealed with the gateway cipher). Moving the check URL to another host while keeping a stored credential is refused: the credential must be re-entered. team_admin cannot change the policy."
		op["requestBody"] = requestBody("ITSMSRConfigWrite")
		responses["200"] = successResponse("ITSMSRConfigState")
		errorResponses(map[string]string{"400": "Invalid policy (message names the item)", "401": "Authentication required", "403": "Caller may not change the policy", "409": "Policy changed since it was read", "500": "Policy not saved"})
	case "post /admin/itsm-sr/test":
		op["description"] = "Checks one SR number against the ITSM with the saved policy or a draft (config). The stored credential is used only when the draft's check URL has the saved host; otherwise auth_key must be supplied. Returns the outcome, request URL, HTTP status, latency, each return field and the first 4 KiB of the answer. Nothing is saved."
		op["requestBody"] = requestBody("ITSMSRTestRequest")
		responses["200"] = successResponse("ITSMSRTestResult")
		errorResponses(map[string]string{"400": "Invalid SR number or draft policy", "401": "Authentication required", "403": "Caller may not test the policy", "503": "Policy could not be read"})
	case "post /admin/api-keys/sr-check", "post /me/keys/sr-check":
		op["description"] = "Checks an SR number before issuing a key, exactly as the issue would, without issuing. ITSM outcomes (approved, rejected, unreachable, unusable answer, unusable return values) are a 200 result with issuable; a missing or malformed number, an SR already backing an active key (unique_active) or an incomplete policy is an error. Checks and issues that reach the ITSM share a budget of 20 per caller per minute (per instance). A team_admin may check only for users of its own team."
		op["requestBody"] = requestBody("ITSMSRCheckRequest")
		responses["200"] = successResponse("ITSMSRCheckResult")
		errorResponses(map[string]string{"400": "SR number required or malformed (sr_required, sr_invalid_format)", "401": "Authentication required", "404": "Self-service keys disabled", "409": "SR already backs an active key (sr_in_use)", "429": "Too many checks (sr_check_rate_limited)", "503": "Policy unreadable or incomplete (sr_config_unavailable, sr_config_incomplete)"})
	}
}

func itsmSROpenAPISchemas() map[string]any {
	text := map[string]any{"type": "string"}
	texts := map[string]any{"type": "array", "items": text}
	boolean := map[string]any{"type": "boolean"}
	routes := map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"admin_console", "self_service", "service_account", "api"}}}
	applyEnum := []string{"none", "rpm", "tpm", "daily_tokens", "monthly_tokens", "daily_krw", "monthly_krw", "budget_krw", "scopes", "allowed_models", "expires_at", "expires_in_days"}
	outcome := map[string]any{"type": "string", "enum": []string{"verified", "not_checked", "rejected", "unavailable", "invalid_response", "field_error"}}
	status := map[string]any{"type": "string", "enum": []string{"verified", "not_verified", "check_unavailable", ""}}
	applied := map[string]any{"type": "object", "additionalProperties": false, "description": "What the SR's return values set on the key. Absent members were not set. Values only ever narrow the key.", "properties": map[string]any{
		"rpm": map[string]any{"type": "integer"}, "tpm": map[string]any{"type": "integer"},
		"daily_tokens": map[string]any{"type": "integer"}, "monthly_tokens": map[string]any{"type": "integer"},
		"daily_krw": map[string]any{"type": "number"}, "monthly_krw": map[string]any{"type": "number"}, "budget_krw": map[string]any{"type": "number"},
		"scopes": texts, "allowed_models": texts, "expires_at": map[string]any{"type": "string", "format": "date-time"},
	}}
	fieldValue := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"key", "label", "value", "apply", "error"}, "properties": map[string]any{
		"key": text, "label": text, "value": text, "apply": map[string]any{"type": "string", "enum": applyEnum}, "error": text,
	}}
	field := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"key", "label", "path", "type", "required", "apply"}, "properties": map[string]any{
		"key":       map[string]any{"type": "string", "pattern": "^[a-z][a-z0-9_]{0,39}$"},
		"label":     map[string]any{"type": "string", "minLength": 1, "maxLength": 40},
		"path":      map[string]any{"type": "string", "minLength": 1, "maxLength": 200, "description": "Dotted JSON path in the ITSM answer; a numeric segment indexes an array."},
		"type":      map[string]any{"type": "string", "enum": []string{"string", "number", "boolean", "list"}},
		"required":  boolean,
		"apply":     map[string]any{"type": "string", "enum": applyEnum, "description": "rpm/tpm/daily_tokens/monthly_tokens/daily_krw/monthly_krw/budget_krw/expires_in_days need type number, scopes/allowed_models need list, expires_at needs string. One field per target."},
		"value_map": map[string]any{"type": "object", "additionalProperties": text, "maxProperties": 100, "description": "ITSM value → gateway value for string and list fields."},
	}}
	config := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"required", "routes", "label", "placeholder", "help_text", "pattern", "unique_active", "verify", "fields"}, "properties": map[string]any{
		"required": boolean, "routes": routes,
		"label": map[string]any{"type": "string", "maxLength": 40}, "placeholder": map[string]any{"type": "string", "maxLength": 80},
		"help_text": map[string]any{"type": "string", "maxLength": 300}, "pattern": map[string]any{"type": "string", "maxLength": 200, "description": "Optional RE2 the SR number must match."},
		"unique_active": map[string]any{"type": "boolean", "description": "Only one active, unexpired key per SR (rotation keeps the SR of its predecessor)."},
		"verify": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"enabled", "url", "method", "sr_param", "send_requester", "timeout_ms", "result_path", "message_path", "on_error", "auth"}, "properties": map[string]any{
			"enabled":        boolean,
			"url":            map[string]any{"type": "string", "maxLength": 2048, "description": "Absolute http(s) URL; {sr} is replaced by the escaped SR number."},
			"method":         map[string]any{"type": "string", "enum": []string{"GET", "POST"}},
			"sr_param":       map[string]any{"type": "string", "pattern": "^[A-Za-z0-9_.\\-]{1,64}$", "description": "GET query parameter (unless {sr} is in the URL) or POST JSON body field carrying the SR number. Default sr_id."},
			"send_requester": map[string]any{"type": "boolean", "description": "Also send requester_id, requester_email, key_name and route."},
			"timeout_ms":     map[string]any{"type": "integer", "minimum": 500, "maximum": 30000},
			"result_path":    map[string]any{"type": "string", "description": "Path of the approval flag; only JSON true with a 2xx status approves."},
			"message_path":   text,
			"on_error":       map[string]any{"type": "string", "enum": []string{"reject", "allow"}, "description": "When the ITSM is unreachable (timeout, connection failure, 5xx): reject the issue, or issue without a check and record check_unavailable. A rejection, an ITSM 429, a full gateway check cap or an answer cut off mid-body never issue."},
			"auth": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"enabled", "header", "scheme", "key_set"}, "properties": map[string]any{
				"enabled": boolean, "header": text, "scheme": text, "key_set": map[string]any{"type": "boolean", "readOnly": true},
			}},
		}},
		"fields": map[string]any{"type": "array", "maxItems": 20, "items": schemaRef("ITSMSRField")},
	}}
	checkResult := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"sr_number", "outcome", "issuable", "status", "message", "fields", "applied"}, "properties": map[string]any{
		"sr_number": text, "outcome": outcome, "issuable": boolean, "status": status, "message": text,
		"fields": map[string]any{"type": "array", "items": schemaRef("ITSMSRFieldValue")}, "applied": schemaRef("APIKeySRApplied"),
	}}
	testResult := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"sr_number", "outcome", "issuable", "status", "message", "fields", "applied", "request_url", "http_status", "latency_ms", "response_preview", "detail"}, "properties": map[string]any{
		"sr_number": text, "outcome": outcome, "issuable": boolean, "status": status, "message": text,
		"fields": map[string]any{"type": "array", "items": schemaRef("ITSMSRFieldValue")}, "applied": schemaRef("APIKeySRApplied"),
		"request_url": text, "http_status": map[string]any{"type": "integer"}, "latency_ms": map[string]any{"type": "integer"},
		"response_preview": map[string]any{"type": "string", "description": "First 4 KiB of the ITSM answer."}, "detail": text,
	}}
	return map[string]any{
		"APIKeySRApplied":  applied,
		"ITSMSRFieldValue": fieldValue,
		"ITSMSRField":      field,
		"ITSMSRConfig":     config,
		"ITSMSRConfigState": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"config", "version", "source", "updated_by", "updated_at"}, "properties": map[string]any{
			"config": schemaRef("ITSMSRConfig"), "version": map[string]any{"type": "integer", "minimum": 0},
			"source": map[string]any{"type": "string", "enum": []string{"default", "db"}}, "updated_by": text, "updated_at": text,
		}},
		"ITSMSRConfigWrite": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"config", "expected_version"}, "properties": map[string]any{
			"config": schemaRef("ITSMSRConfig"), "expected_version": map[string]any{"type": "integer", "minimum": 0},
			"auth_key": map[string]any{"type": "string", "nullable": true, "maxLength": 4096, "writeOnly": true, "description": "Omitted or null keeps, empty clears, a value replaces the stored credential."},
		}},
		"ITSMSRTestRequest": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"sr_number"}, "properties": map[string]any{
			"sr_number": map[string]any{"type": "string", "minLength": 1, "maxLength": 64}, "config": schemaRef("ITSMSRConfig"),
			"auth_key": map[string]any{"type": "string", "maxLength": 4096, "writeOnly": true},
		}},
		"ITSMSRTestResult": testResult,
		"ITSMSRCheckRequest": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"sr_number"}, "properties": map[string]any{
			"sr_number": map[string]any{"type": "string", "maxLength": 64}, "name": text,
			"user_id": map[string]any{"type": "string", "description": "Admin check only: the key's user."}, "role": map[string]any{"type": "string", "description": "Admin check only."},
			"service_account_id": map[string]any{"type": "string", "description": "Admin check only."}, "scopes": texts,
		}},
		"ITSMSRCheckResult": checkResult,
		"ITSMSRPolicy": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"required", "required_routes", "label", "placeholder", "help_text", "pattern", "verify_enabled", "unique_active", "fields"}, "properties": map[string]any{
			"required":        map[string]any{"type": "boolean", "description": "Whether this catalog's issue route needs an SR (self_service for /me/keys, the caller's admin route for /admin/api-keys)."},
			"required_routes": routes, "label": text, "placeholder": text, "help_text": text, "pattern": text,
			"verify_enabled": boolean, "unique_active": boolean,
			"fields": map[string]any{"type": "array", "items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"key", "label", "apply"}, "properties": map[string]any{
				"key": text, "label": text, "apply": map[string]any{"type": "string", "enum": applyEnum},
			}}},
		}},
		"APIKeySRField": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"key", "label", "value"}, "properties": map[string]any{"key": text, "label": text, "value": text}},
	}
}
