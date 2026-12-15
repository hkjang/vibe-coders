package proxy

import (
	"encoding/json"
	"net/http"
	"strings"

	"vibe-coders/internal/tracking"
)

// apiEndpoint is one documented route: its path, the HTTP methods it serves, an OpenAPI tag,
// a one-line summary, and whether it is public (no auth). Prefix handlers registered with a
// trailing slash are written here with an explicit path parameter (e.g. .../{id}).
type apiEndpoint struct {
	path    string
	methods []string
	tag     string
	summary string
	public  bool
}

// apiEndpoints is the comprehensive catalog of the gateway's HTTP surface, kept in sync with
// the route registrations in Routes(). It drives the generated /openapi.json so the spec
// covers every endpoint rather than a curated subset.
var apiEndpoints = []apiEndpoint{
	{"/admin/resource-search", []string{"post"}, "admin", "Search permission-scoped navigation metadata", false},
	// ---- ops / docs (public) ----
	{"/health", []string{"get"}, "ops", "Liveness probe", true},
	{"/ready", []string{"get"}, "ops", "Readiness probe", true},
	{"/metrics", []string{"get"}, "ops", "Prometheus metrics", true},
	{"/openapi.json", []string{"get"}, "ops", "This OpenAPI document", true},
	{"/swagger", []string{"get"}, "ops", "Swagger UI", true},
	{"/favicon.ico", []string{"get"}, "ops", "Favicon", true},

	// ---- inference (OpenAI-compatible) ----
	{"/v1/chat/completions", []string{"post"}, "inference", "Chat completions (SSE streaming + vibe/text2sql-* virtual models)", false},
	{"/v1/models", []string{"get"}, "inference", "List models", true},
	{"/v1/embeddings", []string{"post"}, "inference", "Embeddings", false},

	// ---- MCP / VCS ----
	{"/mcp", []string{"post"}, "mcp", "MCP gateway (JSON-RPC passthrough)", false},
	{"/mcp/gateway", []string{"post"}, "mcp", "AI Gateway MCP Server — vibe-coders' own features as MCP tools/resources/prompts", false},
	{"/admin/gateway-mcp/info", []string{"get"}, "mcp", "Gateway MCP catalog (tools/resources/prompts) for the admin UI", false},
	{"/admin/mcp/oauth", []string{"get"}, "mcp", "MCP SSO(OAuth) status: whether Keycloak access tokens are accepted on /mcp, the resource identifier, metadata URL, accepted audiences and scopes", false},
	{"/.well-known/oauth-protected-resource", []string{"get"}, "mcp", "RFC 9728 protected resource metadata for /mcp (unauthenticated bare JSON; 404 while mcp.oauth.enabled is off)", true},
	{"/.well-known/oauth-protected-resource/{path}", []string{"get"}, "mcp", "RFC 9728 protected resource metadata for one MCP endpoint (mcp or mcp/gateway)", true},
	{"/admin/mcp/gateway/test", []string{"post"}, "mcp", "Admin: invoke a Gateway MCP tool by name to verify it", false},
	{"/admin/mcp/contracts", []string{"get", "post", "delete"}, "mcp", "MCP Tool Contract Registry: list/upsert/delete tool contracts", false},
	{"/admin/mcp/contracts/validate", []string{"post"}, "mcp", "Detect drift between registered MCP tool contracts and live gateway tools", false},
	{"/vcs/events", []string{"post"}, "vcs", "VCS webhook ingest", true},
	{"/vcs/webhook/{provider}", []string{"post"}, "vcs", "VCS webhook ingest (provider path)", true},

	// ---- auth ----
	{"/auth/login", []string{"post"}, "auth", "Log in (email/password) → access+refresh tokens", true},
	{"/auth/logout", []string{"post"}, "auth", "Log out (revoke refresh token)", true},
	{"/auth/refresh", []string{"post"}, "auth", "Exchange refresh token for a new access token", true},
	{"/auth/me", []string{"get"}, "auth", "Current identity, gateway version, session expiry", false},

	// ---- self-service (/me) ----
	{"/me/dashboard", []string{"get"}, "self-service", "Caller's personal usage dashboard", false},
	{"/me/recommendations", []string{"get"}, "self-service", "Caller's personalized recommendations", false},
	{"/me/recommendations/feedback", []string{"post"}, "self-service", "Record accepted/rejected/later feedback on a recommendation", false},
	{"/me/recommendations/{id}/feedback", []string{"post"}, "self-service", "Record accepted/rejected/later feedback on a recommendation", false},
	{"/me/keys", []string{"get", "post"}, "self-service", "List / issue the caller's own API keys", false},
	{"/me/keys/{id}", []string{"patch", "delete"}, "self-service", "Update scopes on, or revoke, the caller's key", false},
	{"/me/keys/{id}/rotate", []string{"post"}, "self-service", "Rotate the caller's key and return the new secret once", false},
	{"/me/keys/sr-check", []string{"post"}, "self-service", "Check an ITSM SR number before issuing a key", false},
	{"/team/portal", []string{"get"}, "self-service", "Team self-service portal (usage/budget/keys/skills/members)", false},
	{"/me/data-products", []string{"get"}, "self-service", "Browse published data products visible to the caller's team", false},
	{"/me/data-products/{key}/request-access", []string{"post"}, "self-service", "Request access to a data product", false},
	{"/me/onboarding-pack", []string{"get"}, "self-service", "Client connection pack (?client=mcp|cursor|roo|cline|openai-sdk)", false},
	{"/me/connection-doctor", []string{"post"}, "self-service", "Diagnose client connection setup (auth/scope/model/quota/v1/mcp); body {client}", false},
	{"/me/app-runs", []string{"get"}, "self-service", "Caller's AI work-app run history (?app_id=&limit=)", false},
	{"/v1/app-runs/{run_id}/receipt", []string{"get"}, "self-service", "Safe receipt for an AI app run", false},
	{"/v1/workflow-runs/{run_id}/receipt", []string{"get"}, "self-service", "Safe receipt for a workflow run", false},
	{"/me/requests", []string{"get"}, "self-service", "List the caller's recent requests (safe metadata)", false},
	{"/me/requests/{id}/receipt", []string{"get"}, "self-service", "Safe receipt for one of the caller's requests (no raw prompt/SQL)", false},

	// ---- user console (docs/USER_CONSOLE_DESIGN.md section 3) ----
	{"/me/usage", []string{"get"}, "self-service", "Caller's usage by day, model and key with the previous period", false},
	{"/me/logs", []string{"get"}, "self-service", "Caller's request log, metadata only (keyset paged)", false},
	{"/me/logs.csv", []string{"get"}, "self-service", "Caller's request log as CSV (current filter)", false},
	{"/me/limits", []string{"get"}, "self-service", "Quotas, budgets and month-to-date spend that apply to the caller", false},
	{"/me/rate-limits", []string{"get"}, "self-service", "Per-key rate limits, request size limits and observed peaks", false},
	{"/me/capacity", []string{"get"}, "self-service", "Latency, throughput and status of the models the caller used", false},
	{"/me/playground/models", []string{"get"}, "self-service", "Models and keys the caller can use in the playground", false},
	{"/me/playground/stream", []string{"post"}, "self-service", "Chat completion stream (SSE) under one of the caller's keys", false},
	{"/me/notices", []string{"get"}, "self-service", "Published notices addressed to the caller", false},
	{"/me/notices/{id}/read", []string{"post"}, "self-service", "Mark a notice as read", false},
	{"/me/feedback", []string{"get", "post"}, "self-service", "Caller's feedback and inquiries: list/submit", false},
	{"/admin/notices", []string{"get", "post"}, "admin", "Notices: list/create", false},
	{"/admin/notices/{id}", []string{"put", "delete"}, "admin", "Update or delete a notice", false},
	{"/admin/feedback", []string{"get"}, "admin", "User feedback and inquiries with their authors", false},
	{"/admin/feedback/summary", []string{"get"}, "admin", "Feedback and inquiry counts by kind and status", false},
	{"/admin/feedback/{id}", []string{"patch"}, "admin", "Set the status of, or reply to, a feedback or inquiry", false},

	// ---- admin UI ----
	{"/admin", []string{"get"}, "admin", "Admin dashboard (HTML)", false},
	{"/admin/ui-bootstrap", []string{"get"}, "admin", "Next Admin UI bootstrap, permissions, migration registry, and health", true},
	{"/admin/ui-telemetry/events", []string{"post"}, "admin", "Record an opt-in, privacy-minimized console visit or Legacy fallback", true},
	{"/admin/ui-telemetry/summary", []string{"get"}, "admin", "Read aggregate observed console visits and Legacy fallbacks", false},
	{"/admin/ui-diagnostics/events", []string{"post"}, "admin", "Record an opt-in bounded console API or error-boundary diagnostic", true},
	{"/admin/ui-diagnostics/summary", []string{"get"}, "admin", "Read permission-scoped console error groups and safe request correlations", false},
	{"/admin/ui-actions/events", []string{"post"}, "admin", "Record an opt-in anonymous console operation outcome", true},
	{"/admin/ui-actions/summary", []string{"get"}, "admin", "Read permission-scoped console operation outcome counts", false},

	// ---- admin: core analytics ----
	{"/admin/stats", []string{"get"}, "admin", "Summary stats", false},
	{"/admin/requests", []string{"get"}, "admin", "List recent requests", false},
	{"/admin/app/request-flow", []string{"get"}, "admin", "Bounded safe processing records resolved by opaque request reference", false},
	{"/admin/requests/{id}", []string{"get"}, "admin", "Request detail with readable OpenAI-compatible model/params/header/routing projection", false},
	{"/admin/requests/{id}/headers", []string{"get"}, "admin", "Masked and grouped request/gateway/upstream headers", false},
	{"/admin/requests/{id}/routing", []string{"get"}, "admin", "Routing, provider, fallback, policy and model resolution summary", false},
	{"/admin/requests/{id}/body", []string{"get"}, "admin", "Masked request body summary and raw body evidence when retained", false},
	{"/admin/requests/{id}/io", []string{"get"}, "admin", "Input and output of one request, masked unless originals are asked for and allowed", false},
	{"/admin/requests/{id}/timeline", []string{"get"}, "admin", "Request processing timeline with spans/tool/Text2SQL overlays", false},
	{"/admin/requests/{id}/export", []string{"post"}, "admin", "Masked request evidence export (?format=json|markdown)", false},
	{"/admin/requests/{id}/links", []string{"get"}, "admin", "Request trace links across routing/MCP/Text2SQL/governance", false},
	{"/admin/requests/{id}/trace", []string{"get"}, "admin", "Unified request waterfall (root + MCP/tool + Text2SQL spans)", false},
	{"/admin/requests/{id}/explain", []string{"get"}, "admin", "Why one request was slow, costly or routed the way it was", false},
	{"/admin/requests/{id}/note", []string{"get", "post", "put", "patch", "delete"}, "admin", "Operator note attached to one request", false},
	{"/admin/requests/{id}/analyze", []string{"post"}, "admin", "Model-written analysis of one request", false},
	{"/admin/requests/{id}/replay", []string{"post"}, "admin", "Replay one request against the upstream", false},
	{"/admin/traces/{trace_id}", []string{"get"}, "admin", "All requests + workflow/app runs sharing a trace_id", false},
	{"/admin/traces/{trace_id}/runs", []string{"get"}, "observability", "Team-scoped related workflow and app execution metadata page", false},
	{"/admin/code-verify", []string{"post"}, "admin", "Static verification gate for AI-generated code blocks (risk/secret/syntax)", false},
	{"/admin/code-verify/stats", []string{"get"}, "admin", "Per-model code risk leaderboard from persisted verdicts", false},
	{"/admin/sbom", []string{"get"}, "admin", "AI asset SBOM: ownership/dependency manifest across skills/workflows/apps/contracts/prompts", false},
	{"/admin/journey-probe", []string{"post"}, "admin", "Per-dev-tool synthetic connection journey probe (models/MCP) with a supplied key", false},
	{"/admin/pods", []string{"get"}, "admin", "Multi-pod operations map: per-pod heartbeat, build, settings convergence", false},
	{"/admin/privacy-ledger", []string{"get"}, "admin", "Privacy/data-egress ledger by team/model/provider (detect/mask/block + egress); ?format=csv for export", false},
	{"/admin/productivity", []string{"get"}, "admin", "AI usage vs delivery (VCS commits/MRs) correlation per repo", false},
	{"/admin/apps/onboarding-check", []string{"post"}, "admin", "Pre-publish onboarding readiness checklist for an AI app draft", false},
	{"/admin/mcp/onboarding-check", []string{"post"}, "admin", "Pre-register onboarding readiness checklist for an MCP upstream draft", false},
	{"/admin/sessions/page", []string{"get"}, "observability", "Team-scoped session search, totals and server pagination", false},
	{"/admin/sessions", []string{"get"}, "admin", "Recent coding sessions (flight-recorder index)", false},
	{"/admin/sessions/{session_id}/flight-recorder", []string{"get"}, "admin", "Chronological flight recorder for one agent session", false},
	{"/admin/requests/diff", []string{"get"}, "admin", "Diff two requests", false},
	{"/admin/requests/io", []string{"get"}, "admin", "Masked input and output previews for a set of requests", false},
	{"/admin/prompts", []string{"get"}, "admin", "Search prompts", false},
	{"/admin/timeseries", []string{"get"}, "admin", "Usage timeseries", false},
	{"/admin/heatmap", []string{"get"}, "admin", "Activity heatmap", false},
	{"/admin/scatter", []string{"get"}, "admin", "XView scatter data", false},
	{"/admin/waterfall", []string{"get"}, "admin", "Request waterfall", false},
	{"/admin/anomalies", []string{"get"}, "admin", "Request anomalies", false},
	{"/admin/incidents", []string{"get"}, "admin", "Incidents", false},
	{"/admin/incidents/summary", []string{"get"}, "admin", "Metadata-only hourly incident signals", false},
	{"/admin/alerts/summary", []string{"get"}, "admin", "Metadata-only recent alert events", false},
	{"/admin/audit-logs/summary", []string{"get"}, "admin", "Metadata-only recent administrative activity", false},
	{"/admin/incidents/candidates", []string{"get"}, "admin", "Incident candidates (Incident Copilot)", false},
	{"/admin/sandbox/preview", []string{"post"}, "admin", "Sensitive-workflow sandbox preview (safety gates, no execution)", false},
	{"/admin/remediation/playbooks", []string{"get"}, "admin", "Auto-remediation action candidates (dry-run/impact)", false},
	{"/admin/remediation/apply", []string{"post"}, "admin", "Apply an approved reversible remediation action (audited, rollback)", false},
	{"/admin/redteam/dashboard", []string{"get"}, "redteam", "Red Team dashboard: risk rollup, target×pack result matrix, top failing targets, baseline drift", false},
	{"/admin/redteam/kill-switch", []string{"get", "post"}, "redteam", "Red Team responding-process admission control", false},
	{"/admin/redteam/targets", []string{"get"}, "redteam", "Red Team target inventory collected from registered providers/MCP/Text2SQL/apps/workflows", false},
	{"/admin/redteam/targets/{id}", []string{"get"}, "redteam", "Red Team target detail", false},
	{"/admin/redteam/probe-packs", []string{"get", "post"}, "redteam", "Red Team probe pack registry", false},
	{"/admin/redteam/probe-cases", []string{"post", "delete"}, "redteam", "Red Team probe case authoring within a pack", false},
	{"/admin/redteam/probe-cases/{id}", []string{"delete"}, "redteam", "Delete one Red Team probe case", false},
	{"/admin/redteam/probe-packs/export", []string{"get"}, "redteam", "Export probe cases as CSV (?format=csv)", false},
	{"/admin/redteam/probe-packs/import", []string{"post", "put"}, "redteam", "Import probe CSV (POST legacy, PUT reviewed)", false},
	{"/admin/redteam/probe-packs/import-review", []string{"post"}, "redteam", "Read probe CSV before/after changes", false},
	{"/admin/redteam/campaigns", []string{"get", "post"}, "redteam", "Red Team campaign builder/list", false},
	{"/admin/redteam/campaigns/{id}", []string{"get", "delete"}, "redteam", "Red Team campaign detail / delete", false},
	{"/admin/redteam/campaigns/{id}/dry-run", []string{"post"}, "redteam", "Red Team dry-run preview without upstream calls", false},
	{"/admin/redteam/campaigns/{id}/approve", []string{"post"}, "redteam", "Approve a high-risk Red Team campaign", false},
	{"/admin/redteam/campaigns/{id}/run-review", []string{"post"}, "redteam", "Review bounded Red Team execution without model calls", false},
	{"/admin/redteam/campaigns/{id}/run-reviewed", []string{"get", "post"}, "redteam", "Consume reviewed Red Team execution once or read its owned job", false},
	{"/admin/redteam/campaigns/{id}/run", []string{"post"}, "redteam", "Run a controlled Red Team campaign", false},
	{"/admin/redteam/runs", []string{"get"}, "redteam", "Red Team run history", false},
	{"/admin/redteam/runs/{id}", []string{"get"}, "redteam", "Red Team run detail", false},
	{"/admin/redteam/runs/{id}/results", []string{"get"}, "redteam", "Red Team case results for a run", false},
	{"/admin/redteam/results/{id}/evidence", []string{"get"}, "redteam", "Masked Red Team evidence", false},
	{"/admin/redteam/results/{id}/remediation", []string{"post"}, "redteam", "Create a Red Team remediation action", false},
	{"/admin/redteam/results/{id}/rerun", []string{"post"}, "redteam", "Re-run one Red Team case result; body {proxy_key}", false},
	{"/admin/redteam/results/{id}/rerun-review", []string{"post"}, "redteam", "Review a bounded single-case replay preserving historical evidence", false},
	{"/admin/redteam/results/{id}/rerun-reviewed", []string{"post"}, "redteam", "Execute one reviewed replay into a new run receipt", false},
	{"/admin/redteam/remediations", []string{"get"}, "redteam", "List Red Team remediation actions", false},
	{"/admin/redteam/remediations/{id}", []string{"post"}, "redteam", "Update a Red Team remediation status; body {status}", false},
	{"/admin/redteam/remediations/{id}/apply", []string{"post"}, "redteam", "Apply a Red Team remediation where supported", false},
	{"/admin/redteam/schedules", []string{"get", "post"}, "redteam", "Red Team schedule definitions", false},
	{"/admin/redteam/baselines", []string{"get"}, "redteam", "Red Team baselines and drift anchors", false},
	{"/admin/redteam/export", []string{"post"}, "redteam", "Masked Red Team report export", false},
	{"/admin/suggest", []string{"get"}, "admin", "Autocomplete suggestions", false},
	{"/admin/export.csv", []string{"get"}, "admin", "Export request history (CSV)", false},
	{"/admin/contexts", []string{"get"}, "admin", "RAG/KB contexts", false},

	// ---- admin: identity ----
	{"/admin/users", []string{"get", "post"}, "admin", "List users / create auth user", false},
	{"/admin/users/{id}", []string{"get", "patch"}, "admin", "User detail / update", false},
	{"/admin/users/{id}/report", []string{"get"}, "admin", "Per-user coding report over a window", false},
	{"/admin/teams", []string{"get", "post"}, "admin", "List / create teams", false},
	{"/admin/teams/scorecard", []string{"get"}, "admin", "Per-team AI maturity scorecard (?window=&format=csv)", false},
	{"/admin/reports/narrative", []string{"get"}, "admin", "Monthly narrative operations report (?window=&format=md)", false},
	{"/admin/teams/{team}", []string{"get"}, "admin", "Team detail", false},
	{"/admin/ips", []string{"get"}, "admin", "List client IPs", false},
	{"/admin/ips/{ip}", []string{"get"}, "admin", "IP detail", false},
	{"/admin/api-keys", []string{"get", "post"}, "admin", "List / create API keys", false},
	{"/admin/api-keys/sr-check", []string{"post"}, "admin", "Check an ITSM SR number before issuing a key", false},
	{"/admin/itsm-sr/config", []string{"get", "put"}, "admin", "ITSM SR policy for API key issuance", false},
	{"/admin/itsm-sr/test", []string{"post"}, "admin", "Test the ITSM SR check against one SR number", false},
	{"/admin/api-keys/{id}", []string{"get", "patch", "delete"}, "admin", "API key detail / update / revoke ({id}/revoke)", false},
	{"/admin/keys/health", []string{"get"}, "admin", "API key hygiene alerts (expiring/idle)", false},
	{"/admin/providers", []string{"get", "post"}, "admin", "List / upsert providers", false},
	{"/admin/provider-impact", []string{"get"}, "admin", "Inspect bounded provider configuration references without upstream calls", false},
	{"/admin/provider-connection-test", []string{"post"}, "admin", "Test a new or edited provider draft against its model catalogue without saving", false},
	{"/admin/providers/{name}", []string{"delete"}, "admin", "Delete a provider", false},
	{"/admin/providers/slo", []string{"get", "post", "delete"}, "admin", "List, upsert, or delete provider SLOs", false},
	{"/admin/models", []string{"get"}, "models", "Normalized admin model inventory with provider freshness and partial failures", false},
	{"/admin/chat-test/targets", []string{"get"}, "admin", "List Chat Completions test targets across routing, providers, Text2SQL, and MCP", false},
	{"/admin/chat-test/run", []string{"post"}, "admin", "Run a real /v1/chat/completions test through the gateway pipeline", false},

	// ---- admin: audit ----
	{"/admin/audit-logs", []string{"get"}, "admin", "Admin audit logs", false},
	{"/admin/audit-logs.csv", []string{"get"}, "admin", "Admin audit logs (CSV)", false},
	{"/admin/audit/auth-events", []string{"get"}, "admin", "Auth events", false},
	{"/admin/audit/anomalies", []string{"get"}, "admin", "Admin audit anomaly detection", false},

	// ---- admin: quotas / retention / fallback ----
	{"/admin/quotas", []string{"get", "post"}, "admin", "List / create quotas", false},
	{"/admin/quotas/{id}", []string{"patch", "delete"}, "admin", "Update / delete a quota", false},
	{"/admin/limits/users", []string{"get"}, "admin", "Spend and rate limits per user, with usage", false},
	{"/admin/limits/users/{id}", []string{"get", "put"}, "admin", "One user's limits: read / change", false},
	{"/admin/limits/keys", []string{"get"}, "admin", "Spend and rate limits per API key, with usage", false},
	{"/admin/limits/keys/{id}", []string{"get", "put"}, "admin", "One API key's limits: read / change", false},
	{"/admin/limits/bulk", []string{"post"}, "admin", "Preview or apply one limit change to many users or keys", false},
	{"/admin/limits/defaults", []string{"get", "put"}, "admin", "Global default limits every user and key inherits", false},
	{"/admin/limits/live", []string{"get"}, "admin", "Live requests and tokens per minute by user and key", false},
	{"/admin/retention", []string{"get", "post"}, "admin", "Retention policy", false},
	{"/admin/fallback", []string{"get", "post"}, "admin", "Fallback config", false},
	{"/admin/kill-switch", []string{"get", "post"}, "admin", "Global kill switch", false},

	// ---- admin: settings ----
	{"/admin/settings", []string{"get"}, "settings", "List runtime settings (+ /{category})", false},
	{"/admin/settings/effective", []string{"get"}, "settings", "List effective settings with source layers", false},
	{"/admin/settings/by-key/{key}", []string{"put", "delete"}, "settings", "Set / revert a runtime setting", false},
	{"/admin/settings/validate", []string{"post"}, "settings", "Validate a setting value", false},
	{"/admin/settings/history", []string{"get"}, "settings", "Setting change history", false},
	{"/admin/settings/rollback", []string{"post"}, "settings", "Roll back a setting", false},
	{"/admin/settings/bulk", []string{"put", "post"}, "settings", "Apply multiple settings atomically", false},
	{"/admin/settings/export", []string{"get"}, "settings", "Export non-secret setting overrides", false},
	{"/admin/settings/import", []string{"post"}, "settings", "Import settings (rejects secret keys)", false},
	{"/admin/settings/test/clickhouse", []string{"post"}, "settings", "Test ClickHouse connectivity", false},
	{"/admin/settings/test/text2sql-exec", []string{"post"}, "settings", "Test Text2SQL execute DB", false},
	{"/admin/settings/test/text2sql-twin", []string{"post"}, "settings", "Test Text2SQL twin DB", false},

	// ---- admin: pricing / cost ----
	{"/admin/pricing", []string{"get", "post"}, "cost", "Effective pricing + version history / add version", false},
	{"/admin/pricing/seed", []string{"post"}, "cost", "Seed the built-in pricing catalog", false},
	{"/admin/cost", []string{"get", "post"}, "cost", "Cost guard overview and limit updates", false},
	{"/admin/cost/predict", []string{"get", "post"}, "cost", "Predict request cost", false},
	{"/admin/cost/allocation", []string{"get"}, "cost", "Cost allocation by dimension", false},
	{"/admin/cost/chargeback-pack", []string{"get"}, "cost", "Monthly multi-dimension chargeback pack (?month=&dimensions=&format=csv)", false},
	{"/admin/cost/anomalies", []string{"get"}, "cost", "Cost anomaly detection", false},
	{"/admin/budgets", []string{"get", "post"}, "cost", "List / create budgets", false},
	{"/admin/budgets/{id}", []string{"delete"}, "cost", "Delete a budget", false},
	{"/admin/budgets/projection", []string{"get"}, "cost", "Month-end spend forecast per team", false},
	{"/admin/budgets/alerts", []string{"get"}, "cost", "Budgets at warn/critical burn (optional Mattermost notify)", false},
	{"/admin/model-deprecations", []string{"get", "post"}, "routing", "List / upsert model deprecations (sunset policy)", false},
	{"/admin/model-deprecations/{id}", []string{"delete"}, "routing", "Delete a model deprecation", false},
	{"/admin/savings", []string{"get"}, "cost", "Savings report", false},
	{"/admin/invoices", []string{"get"}, "cost", "Cost-center invoices", false},
	{"/admin/carbon-score", []string{"get"}, "cost", "Prompt carbon score", false},
	{"/admin/ai-credit-score", []string{"get"}, "cost", "Internal AI credit score", false},
	{"/admin/work-map", []string{"get"}, "cost", "AI work map", false},
	{"/admin/model-migration", []string{"get"}, "cost", "Model migration advisor", false},
	{"/admin/insurance/claims", []string{"get"}, "cost", "AI request insurance — SLA claims", false},
	{"/admin/insurance/burn-rate", []string{"get"}, "cost", "Error-budget burn rate", false},

	// ---- admin: routing ----
	{"/admin/routing-rules", []string{"get", "post", "patch"}, "routing", "List / create / reorder routing rules", false},
	{"/admin/routing-rules/{id}", []string{"patch", "delete"}, "routing", "Update / delete a routing rule", false},
	{"/admin/routing/pattern-conflicts", []string{"get", "post"}, "routing", "Analyze provider model-pattern conflicts and preview routing", false},
	{"/admin/routing/breaker-reset", []string{"post"}, "routing", "Reset a tripped provider circuit breaker", false},
	{"/admin/routing/balancer", []string{"get", "post"}, "routing", "Provider load-balancer distribution (intent vs actual) and sticky session release", false},
	{"/admin/routing/failover-drill", []string{"post"}, "routing", "Simulate provider failures and report who would serve the request", false},
	{"/admin/routing/preview", []string{"get", "post"}, "routing", "Preview routing decision", false},
	{"/admin/routing/decisions", []string{"get"}, "routing", "Routing decisions", false},
	{"/admin/routing/decisions/{id}", []string{"get"}, "routing", "Routing decision detail", false},
	{"/admin/routing/health", []string{"get"}, "routing", "Provider routing health", false},
	{"/admin/routing/learning", []string{"get"}, "routing", "Routing learning suggestions", false},
	{"/admin/routing/learning/auto", []string{"get", "post"}, "routing", "Auto routing learning state (GET); enable it or set the sample floor (POST)", false},
	{"/admin/routing/domain-decisions", []string{"get"}, "routing", "Domain routing decisions and signals", false},
	{"/admin/routing/domain-examples", []string{"get"}, "routing", "Auto-promoted domain routing examples", false},
	{"/admin/routing/domain-review", []string{"get"}, "routing", "Domain routing review queue", false},
	{"/admin/routing/domain-review/{id}", []string{"post"}, "routing", "Approve/reject domain routing review item", false},
	{"/admin/routing/dynamic-routes", []string{"get", "post"}, "routing", "List / create dynamic routes (model \"dynamic/<name>\")", false},
	{"/admin/routing/dynamic-routes/validate", []string{"post"}, "routing", "Validate a dynamic route graph without saving it", false},
	{"/admin/routing/dynamic-routes/simulate", []string{"post"}, "routing", "Walk a dynamic route graph for a sample request without calling a model", false},
	{"/admin/routing/dynamic-routes/{id}", []string{"get", "patch", "delete"}, "routing", "Dynamic route detail, settings and deletion", false},
	{"/admin/routing/dynamic-routes/{id}/versions", []string{"post"}, "routing", "Save a new dynamic route version", false},
	{"/admin/routing/dynamic-routes/{id}/versions/{version}", []string{"get"}, "routing", "Read one dynamic route version", false},
	{"/admin/routing/dynamic-routes/{id}/deploy", []string{"post"}, "routing", "Deploy or roll back a dynamic route version", false},
	{"/admin/routing/dynamic-routes/{id}/activity", []string{"get"}, "routing", "Dynamic route traffic, open limit windows and recent requests", false},
	{"/admin/models/quality", []string{"get"}, "routing", "Per-model coding quality", false},
	{"/admin/models/contracts", []string{"get", "post", "delete"}, "routing", "Per-task-type model quality contracts", false},
	{"/admin/models/contracts/run", []string{"post"}, "routing", "Run a model against its quality contract(s)", false},

	// ---- admin: governance ----
	{"/admin/policies", []string{"get", "post"}, "governance", "List / create governance policies", false},
	{"/admin/policies/decisions", []string{"get"}, "governance", "Policy decisions", false},
	{"/admin/policies/simulate", []string{"post"}, "governance", "Simulate policy outcome", false},
	{"/admin/policies/canary-status", []string{"get"}, "governance", "Canary policies: enforced vs shadow activity + suggested rollout", false},
	{"/admin/policy-advisor/suggestions", []string{"get"}, "governance", "Recommended governance rules from observed signals", false},
	{"/admin/policy-advisor/apply", []string{"post"}, "governance", "Create a disabled draft policy from a suggestion", false},
	{"/admin/policies/regression/cases", []string{"get", "post", "delete"}, "governance", "Policy regression test cases", false},
	{"/admin/policies/regression/run", []string{"post"}, "governance", "Run policy regression suite", false},
	{"/admin/policies/export", []string{"get"}, "governance", "Export policies (GitOps)", false},
	{"/admin/policies/import", []string{"post"}, "governance", "Import policies (dry-run supported)", false},
	{"/admin/approvals", []string{"get"}, "governance", "Approval queue", false},
	{"/admin/approvals/{id}/approve", []string{"post"}, "governance", "Approve a queued request", false},
	{"/admin/approvals/{id}/reject", []string{"post"}, "governance", "Reject a queued request", false},
	{"/admin/security/secrets", []string{"get"}, "governance", "Secret-leak events", false},
	{"/admin/security/dlp", []string{"get", "put"}, "governance", "Data loss prevention settings, profiles and policies", false},
	{"/admin/security/dlp/test", []string{"post"}, "governance", "Scan sample text with DLP profiles and policies", false},
	{"/admin/security/dlp/events", []string{"get"}, "governance", "Data loss prevention matches and summary", false},
	{"/admin/replay", []string{"get"}, "governance", "Request replay", false},
	{"/admin/golden-prompts", []string{"get", "post"}, "governance", "List / create golden prompts", false},
	{"/admin/golden-prompts/run", []string{"post"}, "governance", "Run golden prompt regression", false},
	{"/admin/golden-prompts/run-reviewed", []string{"post"}, "governance", "Run reviewed golden prompt regression", false},
	{"/admin/golden-workflows", []string{"get", "post"}, "governance", "List / create golden workflows", false},
	{"/admin/golden-workflows/run", []string{"post"}, "governance", "Run a golden workflow", false},
	{"/admin/golden-workflows/run-reviewed", []string{"post"}, "governance", "Run a reviewed golden workflow", false},
	{"/admin/prompt-products", []string{"get", "post", "delete"}, "governance", "Prompt products (promote/list/delete)", false},
	{"/admin/prompt-products/candidates", []string{"get"}, "governance", "Prompt product candidates", false},
	{"/admin/prompts/fingerprints", []string{"get"}, "governance", "Prompt fingerprints", false},
	{"/admin/prompts/debt", []string{"get"}, "governance", "Prompt debt ranking (failing/expensive/model-waste/high-volume)", false},
	{"/admin/prompts/promotions", []string{"get", "post"}, "governance", "Prompt version promotions", false},

	// ---- admin: Text2SQL ----
	{"/admin/text2sql", []string{"get"}, "text2sql", "Text2SQL query logs / admin overview", false},
	{"/admin/text2sql/spans", []string{"get"}, "text2sql", "Text2SQL per-request pipeline spans", false},
	{"/admin/text2sql/schemas", []string{"get", "post", "delete"}, "text2sql", "Schema registry", false},
	{"/admin/text2sql/profiles", []string{"get", "post", "put", "delete"}, "text2sql", "Virtual-model profiles", false},
	{"/admin/text2sql/profiles/reviewed-delete", []string{"post"}, "text2sql", "Delete an explicitly reviewed virtual-model profile", false},
	{"/admin/text2sql/tables", []string{"get", "post", "delete"}, "text2sql", "Registry tables", false},
	{"/admin/text2sql/columns", []string{"get", "post", "delete"}, "text2sql", "Registry columns + sensitivity", false},
	{"/admin/text2sql/collect", []string{"post"}, "text2sql", "Collect information_schema", false},
	{"/admin/text2sql/permissions", []string{"get", "post", "delete"}, "text2sql", "Permission matrix", false},
	{"/admin/text2sql/glossary", []string{"get", "post", "delete"}, "text2sql", "Business glossary", false},
	{"/admin/text2sql/risk-queue", []string{"get"}, "text2sql", "Risky request queue", false},
	{"/admin/text2sql/summary", []string{"get"}, "text2sql", "Metadata-only scoped Text2SQL statistics", false},
	{"/admin/text2sql/healthcheck", []string{"get"}, "text2sql", "Execute DB read-only healthcheck", false},
	{"/admin/text2sql/schema-impact", []string{"get"}, "text2sql", "Schema-change impact report", false},
	{"/admin/text2sql/replay", []string{"get"}, "text2sql", "Replay bundles", false},
	{"/admin/text2sql/kill-switch", []string{"get", "post"}, "text2sql", "Text2SQL kill switch", false},
	{"/admin/text2sql/miners", []string{"get"}, "text2sql", "Insight miners (report/glossary candidates)", false},
	{"/admin/text2sql/anomalies", []string{"get"}, "text2sql", "Behavioral anomaly detection", false},
	{"/admin/text2sql/prompt-dna", []string{"get"}, "text2sql", "Prompt DNA analysis", false},
	{"/admin/text2sql/promote", []string{"post"}, "text2sql", "Promote question → report/golden/glossary", false},
	{"/admin/text2sql/reports", []string{"get", "post", "delete"}, "text2sql", "Saved reports (schedule/MM delivery)", false},
	{"/admin/text2sql/features", []string{"get", "post"}, "text2sql", "Feature toggles", false},
	{"/admin/text2sql/golden", []string{"get", "post", "delete"}, "text2sql", "Golden queries; delete one with ?id=", false},
	{"/admin/text2sql/golden/run", []string{"post"}, "text2sql", "Run every golden query and report pass/fail", false},

	// ---- admin: OKF ----
	{"/admin/okf/documents", []string{"get", "post"}, "okf", "List / upsert OKF documents", false},
	{"/admin/okf/documents/by-id/{id}", []string{"get", "delete"}, "okf", "Get / delete an OKF document", false},
	{"/admin/okf/links", []string{"get", "post"}, "okf", "List / upsert knowledge-graph links", false},
	{"/admin/okf/export", []string{"get"}, "okf", "Export an OKF bundle", false},
	{"/admin/okf/import", []string{"post"}, "okf", "Import an OKF bundle", false},
	{"/admin/okf/text2sql/sync", []string{"post"}, "okf", "Seed OKF docs from the schema registry", false},
	{"/admin/okf/graph/sync", []string{"post"}, "okf", "Build the gateway knowledge graph", false},
	{"/admin/okf/propose", []string{"post"}, "okf", "Propose OKF docs from recurring questions", false},
	{"/v1/skills", []string{"get"}, "skills", "List production skills (caller-facing)", true},
	{"/v1/skills/{name}", []string{"get"}, "skills", "Get one production skill with instructions", true},
	{"/admin/skills", []string{"get", "post", "delete"}, "skills", "List (all statuses) / create-upsert a skill", false},
	{"/admin/skills/by-name/{name}", []string{"get", "delete"}, "skills", "Get / delete one skill", false},
	{"/admin/skills/runs", []string{"get"}, "skills", "Skill execution log", false},
	{"/admin/skills/stats", []string{"get"}, "skills", "Per-skill execution/cost aggregates", false},
	{"/admin/skills/promote", []string{"post"}, "skills", "Promote a skill through its lifecycle (gated)", false},
	{"/admin/skills/promotions", []string{"get"}, "skills", "Skill promotion history", false},
	{"/admin/skills/scan", []string{"get"}, "skills", "Security-scan one or all skills", false},
	{"/admin/skills/recommend", []string{"post"}, "skills", "Recommend draft skills from recurring usage", false},
	{"/admin/skills/export", []string{"get"}, "skills", "Export a portable skill bundle", false},
	{"/admin/skills/import", []string{"post"}, "skills", "Import a skill bundle (security-gated)", false},
	{"/admin/skills/evaluate", []string{"post"}, "skills", "Dry-run a skill's policy against a model/tools", false},
	{"/admin/skills/seed-recommended", []string{"post"}, "skills", "Seed the recommended starter skills", false},
	{"/admin/skills/dependency-graph", []string{"get"}, "skills", "Skill→model/tool/team/policy dependency graph (?skill=)", false},

	// ---- admin: data products ----
	{"/admin/workflows", []string{"get", "post", "delete"}, "data-products", "Workflow chain definitions", false},
	{"/admin/workflows/{id}/dry-run", []string{"post"}, "data-products", "Validate a workflow's steps (no execution)", false},
	{"/admin/workflows/{id}/publish", []string{"post"}, "data-products", "Publish a workflow: snapshot a version and enable it", false},
	{"/admin/workflows/{id}/versions", []string{"get"}, "data-products", "List a workflow's published version history", false},
	{"/v1/workflows/{id}/run", []string{"post"}, "self-service", "Run a workflow chain (records run, returns plan)", false},
	{"/me/workflow-runs", []string{"get"}, "self-service", "Caller's workflow run history", false},
	{"/admin/app-templates", []string{"get"}, "data-products", "Built-in AI work-app starter templates", false},
	{"/admin/app-templates/instantiate", []string{"post"}, "data-products", "Create a work app from a template", false},
	// ---- AI work apps (catalog) ----
	{"/v1/apps", []string{"get"}, "apps", "List AI work apps visible to the caller", false},
	{"/v1/apps/{id}", []string{"get"}, "apps", "Get one AI work app the caller may see", false},
	{"/v1/apps/{id}/run", []string{"post"}, "apps", "Run an AI work app (records a run; returns plan + run id)", false},
	{"/admin/apps", []string{"get", "post"}, "apps", "List/create AI work apps", false},
	{"/admin/apps/{id}", []string{"get", "put", "patch", "delete"}, "apps", "Get/update/delete a work app", false},
	{"/admin/apps/{id}/validate", []string{"post"}, "apps", "Validate a work app's components and permissions", false},
	{"/admin/apps/{id}/publish", []string{"post"}, "apps", "Publish a work app: snapshot a version and make it active", false},
	{"/admin/apps/{id}/deprecate", []string{"post"}, "apps", "Deprecate (hide) a work app", false},
	{"/admin/apps/{id}/versions", []string{"get"}, "apps", "List a work app's published version history", false},
	{"/admin/apps/{id}/permissions", []string{"get", "post", "delete"}, "apps", "List/grant/revoke explicit per-app access (user|team)", false},
	// ---- self-service (/me) personal surfaces ----
	{"/me/actions", []string{"get"}, "self-service", "Personal action queue (things to act on now)", false},
	{"/me/actions/snooze", []string{"post"}, "self-service", "Snooze an action-queue item", false},
	{"/me/navigation", []string{"get"}, "self-service", "Personalized navigation menu for the caller", false},
	{"/me/notifications", []string{"get"}, "self-service", "Unified personal notification feed", false},
	{"/me/recommended-models", []string{"get"}, "self-service", "Recommended models for the caller's work", false},
	{"/me/overlay", []string{"get"}, "self-service", "Compact status snapshot (model/budget/action items) for an IDE overlay", false},
	{"/me/report", []string{"get"}, "self-service", "Personal weekly/monthly usage report (?window=)", false},
	{"/me/reports/submit-to-team", []string{"post"}, "self-service", "Submit a saved report for team publication", false},
	{"/me/sessions", []string{"get"}, "self-service", "List the caller's active login sessions", false},
	{"/me/sessions/{id}", []string{"delete"}, "self-service", "Revoke one of the caller's sessions", false},
	{"/me/sessions/revoke-others", []string{"post"}, "self-service", "Revoke all of the caller's sessions except the current one", false},
	{"/me/skills", []string{"get"}, "self-service", "Skills available/requestable by the caller", false},
	{"/me/skills/{name}/request-access", []string{"post"}, "self-service", "Request access to a skill", false},
	{"/me/skills/{name}/feedback", []string{"post"}, "self-service", "Rate a skill (rating 1-5 and optional comment)", false},
	{"/me/access-denied", []string{"get"}, "self-service", "Explain why the caller was denied access (self-diagnostic)", false},
	{"/v1/model-tags", []string{"get"}, "models", "Model usage tags (purpose labels) for the caller", false},
	{"/v1", []string{"get", "post"}, "openai", "OpenAI-compatible passthrough root (proxies other /v1/* paths upstream)", false},
	// ---- Keycloak SSO / auth ----
	{"/auth/sso/status", []string{"get"}, "auth", "Whether SSO is enabled + the login URL", true},
	{"/auth/sso/exchange", []string{"post"}, "auth", "Exchange a browser-bound one-time SSO code for an internal session", true},
	{"/auth/keycloak/login", []string{"get"}, "auth", "Start the Keycloak Authorization Code + PKCE login", true},
	{"/auth/keycloak/callback", []string{"get"}, "auth", "Keycloak login callback (code exchange)", true},
	{"/auth/keycloak/logout", []string{"post"}, "auth", "Log out and return the Keycloak end-session URL", false},
	{"/auth/keycloak/backchannel-logout", []string{"post"}, "auth", "OIDC back-channel logout (logout_token)", true},
	{"/auth/keycloak/frontchannel-logout", []string{"get"}, "auth", "OIDC front-channel logout (iframe)", true},
	// ---- team / personal dashboards ----
	{"/team/dashboard", []string{"get"}, "self-service", "Team self-service dashboard", false},
	{"/team/onboarding", []string{"get"}, "self-service", "Team onboarding pack", false},
	{"/team/reports", []string{"get", "post"}, "self-service", "Team's saved reports; approve or reject one", false},
	{"/team/risk", []string{"get"}, "self-service", "Team risk summary", false},
	{"/team/savings-challenge", []string{"get"}, "self-service", "Team savings challenge leaderboard", false},
	{"/team/skills/popular", []string{"get"}, "self-service", "Most-used skills in the team", false},
	{"/team/templates/candidates", []string{"get"}, "self-service", "Suggested app/report templates for the team", false},
	{"/permissions/effective", []string{"get"}, "self-service", "The caller's effective scopes/permissions", false},
	{"/billing/dashboard", []string{"get"}, "billing", "Caller-visible billing dashboard", false},
	{"/security/dashboard", []string{"get"}, "security", "Caller-visible security dashboard", false},
	// ---- admin: ops / capabilities ----
	{"/admin/capabilities", []string{"get"}, "ops", "Capability catalog (features + their APIs/tables)", false},
	{"/admin/capabilities/{key}", []string{"get"}, "ops", "One capability's detail", false},
	{"/admin/ops/home", []string{"get"}, "ops", "Operations home overview", false},
	{"/admin/ops/workers", []string{"get"}, "ops", "Background worker status board", false},
	{"/admin/index-health", []string{"get"}, "ops", "Index drift against the declared schema, plus what the access counters suggest indexing", false},
	{"/admin/migration-sql", []string{"get"}, "ops", "Every statement the migrations apply, annotated with what this database has", false},
	{"/admin/ops/preflight", []string{"get"}, "ops", "Pre-deploy readiness checks", false},
	{"/admin/flow-map", []string{"get"}, "ops", "Request flow map", false},
	{"/admin/system-errors", []string{"get"}, "ops", "Recent system errors", false},
	{"/admin/system-errors/clear", []string{"post"}, "ops", "Clear the system error log", false},
	{"/admin/change-sets", []string{"get", "post"}, "ops", "List/create config change sets", false},
	{"/admin/change-sets/{id}", []string{"get", "delete"}, "ops", "Get or delete a change set", false},
	{"/admin/change-sets/{id}/dryrun", []string{"post"}, "ops", "Preview a change set without applying it", false},
	{"/admin/change-sets/{id}/submit", []string{"post"}, "ops", "Submit a change set for approval", false},
	{"/admin/change-sets/{id}/approve", []string{"post"}, "ops", "Approve a submitted change set", false},
	{"/admin/change-sets/{id}/apply", []string{"post"}, "ops", "Apply an approved change set", false},
	{"/admin/change-sets/{id}/rollback", []string{"post"}, "ops", "Roll an applied change set back", false},
	{"/admin/change-impact/simulate", []string{"post"}, "ops", "Simulate the impact of a config change", false},
	// ---- admin: chat test (multi-model) ----
	{"/admin/chat-test/stream", []string{"post"}, "chat-test", "Streaming chat test", false},
	{"/admin/chat-test/multi-run", []string{"post"}, "chat-test", "Run a prompt across multiple models", false},
	{"/admin/chat-test/multi-run/judge", []string{"post"}, "chat-test", "LLM-judge a multi-model run", false},
	{"/admin/chat-test/multi-run/predict", []string{"post"}, "chat-test", "Predict cost/latency of a multi-model run", false},
	{"/admin/chat-test/multi-run/leaderboard", []string{"get"}, "chat-test", "Multi-model leaderboard", false},
	{"/admin/chat-test/multi-run/runs", []string{"get"}, "chat-test", "List multi-model test runs", false},
	{"/admin/chat-test/multi-run/runs/{id}", []string{"get"}, "chat-test", "Get a multi-model run", false},
	{"/admin/chat-test/multi-run/runs/{id}/feedback", []string{"post"}, "chat-test", "Rate one model's answer in a run", false},
	{"/admin/chat-test/multi-run/runs/{id}/promote", []string{"post"}, "chat-test", "Promote a run result into a routing rule draft", false},
	{"/admin/chat-test/multi-run/runs/{id}/golden", []string{"post"}, "chat-test", "Save a run result as a golden answer", false},
	{"/admin/chat-test/multi-run/runs/{id}/diff", []string{"get"}, "chat-test", "Diff two answers in a run", false},
	{"/admin/chat-test/multi-run/runs/{id}/export", []string{"get"}, "chat-test", "Export a run (?format=md|csv)", false},
	{"/admin/chat-test/multi-run/runs/{id}/code-verify", []string{"get"}, "chat-test", "Code verification leaderboard across a run's models", false},
	// ---- admin: DW / ClickHouse ----
	{"/admin/dw/metrics", []string{"get", "post"}, "clickhouse", "Metric catalog: list/upsert", false},
	{"/admin/dw/metrics/{key}", []string{"delete"}, "clickhouse", "Delete one metric definition", false},
	{"/admin/dw/metrics/{key}/validate", []string{"post"}, "clickhouse", "Statically validate a metric's query template", false},
	{"/admin/dw/clickhouse/events", []string{"get"}, "clickhouse", "Recent ClickHouse sink events", false},
	{"/admin/dw/clickhouse/fact-retry", []string{"post"}, "clickhouse", "Retry failed fact inserts", false},
	{"/admin/dw/clickhouse/lag", []string{"get"}, "clickhouse", "ClickHouse sink lag", false},
	// ---- admin: MCP observability ----
	{"/admin/mcp/agentic-runs", []string{"get"}, "mcp", "MCP agentic discovery run history", false},
	{"/admin/mcp/trust-scores", []string{"get"}, "mcp", "MCP server trust scores", false},
	// ---- admin: model tags ----
	{"/admin/model-tags", []string{"get", "post"}, "models", "List/create model usage tags", false},
	{"/admin/model-tags/{id}", []string{"delete"}, "models", "Delete a model usage tag", false},
	// ---- admin: prompt assets / lab ----
	{"/admin/prompt-assets", []string{"get"}, "prompt-lab", "Reusable prompt assets", false},
	{"/admin/prompt-lab/experiments", []string{"get", "post"}, "prompt-lab", "List/create prompt experiments", false},
	{"/admin/prompt-lab/experiments/{id}", []string{"get", "patch", "delete"}, "prompt-lab", "Experiment detail, update or delete", false},
	{"/admin/prompt-lab/rubrics", []string{"get", "post"}, "prompt-lab", "Evaluation rubrics", false},
	{"/admin/prompt-lab/contracts", []string{"get", "post"}, "prompt-lab", "Output contracts", false},
	{"/admin/prompt-lab/test-cases", []string{"post"}, "prompt-lab", "Create a test case", false},
	{"/admin/prompt-lab/test-cases/{id}", []string{"get", "delete"}, "prompt-lab", "Get/delete a test case", false},
	{"/admin/prompt-lab/test-cases/{id}/run", []string{"post"}, "prompt-lab", "Run one prompt test case", false},
	// ---- admin: skills ----
	{"/admin/skills/fitness", []string{"get", "post"}, "skills", "Skill fitness scores: read/record evidence", false},
	{"/admin/skills/adoption", []string{"get"}, "skills", "Skill adoption metrics", false},
	{"/admin/skill-studio/candidates", []string{"get"}, "skills", "Skill candidates mined from usage", false},
	{"/admin/skill-studio/adopt", []string{"post"}, "skills", "Adopt a skill candidate", false},
	{"/admin/skill-studio/readiness", []string{"get"}, "skills", "Skill-studio readiness checks", false},
	// ---- admin: RBAC / secrets / SSO ----
	{"/admin/roles", []string{"get", "post", "delete"}, "rbac", "List/create custom roles; delete with ?role=NAME", false},
	{"/admin/secrets/rotate", []string{"post"}, "security", "Rotate the gateway secret", false},
	{"/admin/sso/keycloak/config", []string{"get", "put", "post"}, "auth", "Get/save the DB-backed Keycloak provider config", false},
	{"/admin/sso/keycloak/test", []string{"post"}, "auth", "Diagnose the Keycloak connection", false},
	// ---- visitor tracking (admin-configured analytics snippet + CSP) ----
	{"/admin/tracking/violations", []string{"get", "delete"}, "settings", "Blocked origins reported by browsers while tracking is on: list, or clear the list", false},
	{"/admin/tracking/violations/allow", []string{"post"}, "settings", "Add one blocked origin to tracking.allowed_hosts", false},
	{"/tracking/csp-report", []string{"post"}, "ops", "Content-Security-Policy violation reports from browsers (unauthenticated; accepted only while tracking is on)", false},
	{"/momento/{path}", []string{"get", "post"}, "ops", "Same-origin proxy to the Momento collector (only while tracking.provider=momento and tracking.momento_proxy is on)", false},
	// ---- admin: Text2SQL registry ----
	{"/admin/text2sql/connections", []string{"get", "post", "delete"}, "text2sql", "Manage Text2SQL DB connections", false},
	{"/admin/text2sql/registry/export", []string{"get"}, "text2sql", "Export the Text2SQL schema registry", false},
	{"/admin/text2sql/registry/import", []string{"post"}, "text2sql", "Import a Text2SQL schema registry", false},
	// ---- admin: XView model analytics ----
	{"/admin/xview/models", []string{"get"}, "observability", "Model comparison (XView); response discloses truncated/sample_size/covered_since", false},
	{"/admin/xview/delta", []string{"get"}, "observability", "Incremental committed request points (XView; reconcile=true covers compatibility rows, refresh=true reprojects mutable metadata)", false},
	{"/admin/xview/model-series", []string{"get"}, "observability", "Model time series (XView); response discloses truncated/sample_size/covered_since", false},
	{"/admin/xview/model-outliers", []string{"get"}, "observability", "Model outliers (XView); response discloses truncated/sample_size/covered_since", false},
	{"/admin/data-products", []string{"get", "post", "delete"}, "data-products", "Curate/publish the data product catalog", false},
	{"/admin/data-products/candidates", []string{"get"}, "data-products", "Suggest products from recurring Text2SQL questions (no raw SQL)", false},
	{"/admin/data-products/requests", []string{"get", "post"}, "data-products", "List / decide data product access requests", false},

	// ---- admin: data warehouse (ClickHouse) ----
	{"/admin/dw/rollups", []string{"get", "post"}, "dw", "Daily rollups / backfill", false},
	{"/admin/dw/clickhouse", []string{"post"}, "dw", "Ship rollups to ClickHouse", false},
	{"/admin/dw/clickhouse/bootstrap", []string{"post"}, "dw", "Create ClickHouse tables (IF NOT EXISTS)", false},
	{"/admin/dw/clickhouse/overview", []string{"get"}, "dw", "ClickHouse DW health overview", false},
	{"/admin/dw/dashboard/overview", []string{"get"}, "dw", "DW dashboard KPI cards (rollup)", false},
	{"/admin/dw/dashboard/timeseries", []string{"get"}, "dw", "DW dashboard daily time series", false},
	{"/admin/dw/dashboard/dimensions", []string{"get"}, "dw", "DW dashboard Top-N by dimension", false},
	{"/admin/dw/dashboard/text2sql", []string{"get"}, "dw", "DW dashboard Text2SQL analytics", false},
	{"/admin/dw/dashboard/routing", []string{"get"}, "dw", "DW dashboard routing-decision analytics", false},
	{"/admin/dw/dashboard/latency", []string{"get"}, "dw", "DW dashboard latency/performance analytics", false},
	{"/admin/dw/dashboard/quality", []string{"get"}, "dw", "DW dashboard quality analytics (eval + feedback)", false},
	{"/admin/dw/dashboard/refresh", []string{"post"}, "dw", "Clear the DW dashboard query cache", false},
	{"/admin/dw/dashboard/export.csv", []string{"get"}, "dw", "DW dashboard CSV export (current filter)", false},
	{"/admin/dw/consistency", []string{"get"}, "dw", "Local vs ClickHouse consistency", false},
	{"/admin/dw/sink-status", []string{"get"}, "dw", "Sink watermarks + retry queue", false},
	{"/admin/dw/sink-retry", []string{"get", "post"}, "dw", "Reprocess sink retry queue", false},
	{"/admin/dw/table-info", []string{"get"}, "dw", "Inspect target table engine/sort key", false},
	{"/admin/dw/text2sql-fact", []string{"post"}, "dw", "Ship Text2SQL facts", false},
	{"/admin/dw/redteam", []string{"post"}, "dw", "Ship Red Team case-result facts to ClickHouse", false},

	// ---- admin: work intelligence ----
	{"/admin/work-intel/overview", []string{"get"}, "Work Intelligence", "Work usage summary with previous-period comparison", false},
	{"/admin/work-intel/categories", []string{"get"}, "Work Intelligence", "Work category breakdown (top level, or children of ?parent=)", false},
	{"/admin/work-intel/trend", []string{"get"}, "Work Intelligence", "Work category time series by day or week", false},
	{"/admin/work-intel/matrix", []string{"get"}, "Work Intelligence", "Team by work category heatmap", false},
	{"/admin/work-intel/flow", []string{"get"}, "Work Intelligence", "Team to work category to model flow", false},
	{"/admin/work-intel/teams", []string{"get"}, "Work Intelligence", "Per-team work usage, diversity and rising categories", false},
	{"/admin/work-intel/models", []string{"get"}, "Work Intelligence", "Model usage and efficiency by work category", false},
	{"/admin/work-intel/trends", []string{"get"}, "Work Intelligence", "Rising, new, declining and concentrated work signals", false},
	{"/admin/work-intel/automation", []string{"get"}, "Work Intelligence", "Automation candidates from repeated work", false},
	{"/admin/work-intel/automation/{id}/review", []string{"post"}, "Work Intelligence", "Record a review decision on an automation candidate", false},
	{"/admin/work-intel/insights", []string{"get"}, "Work Intelligence", "Generated work insights with their evidence", false},
	{"/admin/work-intel/insights/run", []string{"post"}, "Work Intelligence", "Regenerate trends, automation candidates and insights now", false},
	{"/admin/work-intel/sessions", []string{"get"}, "Work Intelligence", "Work sessions", false},
	{"/admin/work-intel/sessions/{id}", []string{"get"}, "Work Intelligence", "Work session detail with segments and requests", false},
	{"/admin/work-intel/requests", []string{"get"}, "Work Intelligence", "Classified requests", false},
	{"/admin/work-intel/productivity", []string{"get"}, "Work Intelligence", "Estimated time and cost saved by work category", false},
	{"/admin/work-intel/export.csv", []string{"get"}, "Work Intelligence", "Work analytics CSV export (current filter)", false},
	{"/admin/work-intel/status", []string{"get"}, "Work Intelligence", "Classification worker status, lag and backlog", false},
	{"/admin/work-intel/policy", []string{"get", "put"}, "Work Intelligence", "Classification policy draft: read/save", false},
	{"/admin/work-intel/policy/versions", []string{"get"}, "Work Intelligence", "Published classification policy versions", false},
	{"/admin/work-intel/policy/versions/{version}", []string{"get"}, "Work Intelligence", "One published classification policy version", false},
	{"/admin/work-intel/policy/publish", []string{"post"}, "Work Intelligence", "Publish the classification policy draft as a new version", false},
	{"/admin/work-intel/policy/rollback", []string{"post"}, "Work Intelligence", "Republish an earlier classification policy version", false},
	{"/admin/work-intel/policy/test", []string{"post"}, "Work Intelligence", "Classify sample text with the draft or published policy", false},
	{"/admin/work-intel/policy/evaluate", []string{"post"}, "Work Intelligence", "Measure policy accuracy against administrator corrections", false},
	{"/admin/work-intel/review", []string{"get"}, "Work Intelligence", "Requests waiting for classification review", false},
	{"/admin/work-intel/review/correct", []string{"post"}, "Work Intelligence", "Correct the work category of classified requests", false},
	{"/admin/work-intel/reclassify", []string{"get", "post"}, "Work Intelligence", "Reclassification: preview / start a job", false},
	{"/admin/work-intel/reclassify/jobs/{id}", []string{"get"}, "Work Intelligence", "Reclassification job status and progress", false},
	{"/admin/work-intel/rebuild", []string{"post"}, "Work Intelligence", "Rebuild work aggregates for a period from classification facts", false},

	// ---- admin: LLM observability ----
	{"/admin/llm/traces", []string{"get"}, "llm", "LLM traces", false},
	{"/admin/llm/traces/{id}", []string{"get"}, "llm", "LLM trace detail", false},
	{"/admin/llm/sessions", []string{"get"}, "llm", "LLM sessions", false},
	{"/admin/llm/session", []string{"get"}, "llm", "Session timeline", false},
	{"/admin/llm/prompts", []string{"get"}, "llm", "Prompt tracking", false},
	{"/admin/llm/prompts/compare", []string{"get"}, "llm", "Compare prompts", false},
	{"/admin/llm/patterns", []string{"get"}, "llm", "Conversation patterns", false},
	{"/admin/llm/insights", []string{"get"}, "llm", "LLM insights", false},
	{"/admin/llm/timeseries", []string{"get"}, "llm", "LLM timeseries", false},
	{"/admin/llm/feedback", []string{"get", "post"}, "llm", "LLM feedback", false},
	{"/admin/llm/evaluations", []string{"get"}, "llm", "LLM evaluations", false},

	// ---- admin: MCP governance ----
	{"/admin/mcp/tools", []string{"get", "post"}, "mcp", "MCP tool risk grades: list/record", false},
	{"/admin/mcp/servers", []string{"get"}, "mcp", "MCP servers", false},
	{"/admin/mcp/overview", []string{"get"}, "mcp", "MCP operations overview", false},
	{"/admin/mcp/routes", []string{"get"}, "mcp", "MCP namespaced route map", false},
	{"/admin/mcp/route/explain", []string{"post"}, "mcp", "Explain MCP route and policy decision", false},
	{"/admin/mcp/test", []string{"post"}, "mcp", "Run an MCP upstream test call", false},
	{"/admin/mcp/effective-policy", []string{"get"}, "mcp", "Effective MCP server/tool policy", false},
	{"/admin/mcp/topology", []string{"get"}, "mcp", "MCP topology graph data", false},
	{"/admin/mcp/requests", []string{"get"}, "mcp", "MCP request log", false},
	{"/admin/mcp/requests/{id}/waterfall", []string{"get"}, "mcp", "MCP request routing waterfall", false},
	{"/admin/mcp/policies", []string{"get", "post"}, "mcp", "MCP policies", false},
	{"/admin/mcp/policies/{server}", []string{"get", "put", "delete"}, "mcp", "MCP policy by server", false},
	{"/admin/mcp/loops", []string{"get"}, "mcp", "MCP tool-call loops", false},
	{"/admin/mcp/catalog", []string{"get"}, "mcp", "MCP catalog", false},
	{"/admin/mcp/upstreams", []string{"get", "post"}, "mcp", "MCP upstreams", false},
	{"/admin/mcp/upstreams/{id}", []string{"patch", "delete"}, "mcp", "MCP upstream by id: update/delete", false},
	{"/admin/mcp/upstreams/{id}/probe", []string{"post"}, "mcp", "Run a live MCP upstream connectivity and tool discovery probe", false},
	{"/admin/mcp/upstreams/{id}/flow", []string{"get"}, "mcp", "MCP upstream operational flow", false},

	// ---- admin: personalization / knowledge / templates / notifications ----
	{"/admin/personalization/coaching", []string{"get"}, "admin", "Personalized coaching candidates", false},
	{"/admin/personalization/model-affinity", []string{"get"}, "admin", "Per-user model affinity", false},
	{"/admin/personalization/mcp-affinity", []string{"get"}, "admin", "Per-user MCP tool affinity", false},
	{"/admin/personalization/text2sql-hints", []string{"get"}, "admin", "Per-user Text2SQL report hints", false},
	{"/admin/personalization/profiles", []string{"get"}, "admin", "Personal AI profiles", false},
	{"/admin/personalization/profiles/{user_id}", []string{"get", "post"}, "admin", "Profile detail and drift (GET); take a snapshot (POST)", false},
	{"/admin/recommendations/adoption", []string{"get"}, "admin", "Recommendation adoption rates", false},
	{"/admin/knowledge", []string{"get", "post"}, "admin", "Knowledge base entries", false},
	{"/admin/knowledge/{id}", []string{"patch", "delete"}, "admin", "Knowledge entry by id: edit fields (PATCH) or remove it", false},
	{"/admin/templates", []string{"get", "post"}, "admin", "Work templates", false},
	{"/admin/templates/{id}", []string{"patch", "delete"}, "admin", "Update or delete a template", false},
	{"/admin/templates/{id}/use", []string{"post"}, "admin", "Record one use of a template", false},
	{"/admin/templates/{id}/submit", []string{"post"}, "admin", "Submit a template draft for review", false},
	{"/admin/templates/{id}/approve", []string{"post"}, "admin", "Approve a submitted template", false},
	{"/admin/templates/{id}/rollback", []string{"post"}, "admin", "Roll a template back to an earlier version", false},
	{"/admin/templates/{id}/history", []string{"get"}, "admin", "Template version history", false},
	{"/admin/templates/{id}/usage", []string{"get"}, "admin", "Template usage by team", false},
	{"/admin/agents", []string{"get"}, "admin", "Agents", false},
	{"/admin/agent-routes", []string{"get", "post"}, "admin", "Agent route registry (virtual model to backing model and MCP toolset)", false},
	{"/admin/agent-routes/tool-catalog", []string{"get"}, "admin", "MCP tool catalog available to agent routes (?upstream=)", false},
	{"/admin/agent-routes/{id}", []string{"delete"}, "admin", "Delete an agent route", false},
	{"/admin/agent-routes/{id}/test", []string{"post"}, "admin", "Dry-run an agent route resolution; body {prompt}", false},
	{"/admin/vcs/events", []string{"get"}, "admin", "VCS events", false},
	{"/admin/benchmark/teams", []string{"get"}, "admin", "Team benchmark", false},
	{"/admin/benchmark/users", []string{"get"}, "admin", "User productivity", false},
	{"/admin/ops/status", []string{"get"}, "admin", "Ops health status", false},
	{"/admin/ops/risk", []string{"get"}, "admin", "Operational risk score", false},
	{"/admin/alerts", []string{"get", "post"}, "admin", "Alert rules", false},
	{"/admin/alerts/{id}", []string{"patch", "delete"}, "admin", "Update or delete an alert rule", false},
	{"/admin/saved-filters", []string{"get", "post"}, "admin", "Saved filters", false},
	{"/admin/saved-filters/{id}", []string{"get", "put", "patch", "delete"}, "admin", "Saved filter by id", false},
	{"/admin/notifications/mattermost", []string{"get", "post"}, "notifications", "Mattermost config", false},
	{"/admin/notifications/mattermost/test", []string{"post"}, "notifications", "Send a test Mattermost message", false},
}

// buildOpenAPISpec assembles the full OpenAPI 3.0 document from apiEndpoints.
func buildOpenAPISpec() map[string]any {
	paths := map[string]any{}
	tagSet := map[string]bool{}
	for _, e := range apiEndpoints {
		ops := map[string]any{}
		for _, m := range e.methods {
			op := map[string]any{
				"tags":        []string{e.tag},
				"summary":     e.summary,
				"operationId": openAPIOperationID(m, e.path),
				"responses":   map[string]any{"200": map[string]any{"description": "OK"}},
			}
			if !e.public {
				op["security"] = []any{map[string]any{"bearerAuth": []any{}}}
			}
			enrichOpenAPIOperation(e.path, m, op)
			ops[m] = op
		}
		// Path-level parameter for templated paths.
		if i := strings.IndexByte(e.path, '{'); i >= 0 {
			name := e.path[i+1 : strings.IndexByte(e.path, '}')]
			for _, m := range e.methods {
				op := ops[m].(map[string]any)
				parameters, _ := op["parameters"].([]any)
				op["parameters"] = append(parameters, map[string]any{
					"name": name, "in": "path", "required": true, "schema": map[string]any{"type": "string"},
				})
			}
		}
		paths[e.path] = ops
		tagSet[e.tag] = true
	}
	tags := []any{}
	for _, t := range []string{"ops", "inference", "auth", "self-service", "admin", "settings", "cost", "routing", "governance", "text2sql", "okf", "skills", "dw", "llm", "mcp", "vcs", "notifications"} {
		if tagSet[t] {
			tags = append(tags, map[string]any{"name": t})
		}
	}
	return map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":       "AI Proxy Gateway API",
			"version":     AppVersion,
			"description": "OpenAI-compatible AI control-plane gateway. This document covers the full HTTP surface; request/response bodies are summarized — see the admin UI for live examples.",
		},
		"servers": []any{map[string]any{"url": "/", "description": "this gateway"}},
		"tags":    tags,
		"paths":   paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]any{"type": "http", "scheme": "bearer", "bearerFormat": "JWT or API key"},
			},
			"schemas": appUIOpenAPISchemas(),
		},
	}
}

func openAPIOperationID(method, route string) string {
	replacer := strings.NewReplacer("/", "_", "{", "", "}", "", "-", "_", ".", "_")
	return strings.Trim(replacer.Replace(strings.ToLower(method)+"_"+route), "_")
}

func schemaRef(name string) map[string]any {
	return map[string]any{"$ref": "#/components/schemas/" + name}
}

func jsonContent(schema map[string]any) map[string]any {
	return map[string]any{"application/json": map[string]any{"schema": schema}}
}

func requestBody(schema string) map[string]any {
	return map[string]any{"required": true, "content": jsonContent(schemaRef(schema))}
}

func successResponse(schema string) map[string]any {
	return map[string]any{"description": "OK", "content": jsonContent(schemaRef(schema))}
}

func enrichOpenAPIOperation(route, method string, op map[string]any) {
	key := strings.ToLower(method) + " " + route
	responses := map[string]any{"default": map[string]any{"description": "Error", "content": jsonContent(schemaRef("AppError"))}}
	if enrichDynamicRoutesOpenAPI(key, op, responses) || enrichDLPOpenAPI(key, op, responses) || enrichWorkIntelOpenAPI(key, op, responses) || enrichUserConsoleOpenAPI(key, op, responses) || enrichLimitsAdminOpenAPI(key, op, responses) {
		op["responses"] = responses
		return
	}
	switch key {
	case "post /admin/redteam/probe-packs/import-review", "put /admin/redteam/probe-packs/import":
		enrichRedTeamProbeCSVReviewOpenAPI(strings.ToLower(method) == "put", op, responses)
	case "get /admin/contexts":
		enrichContextMetadataOpenAPI(op, responses)
	case "get /admin/redteam/runs":
		enrichRedTeamRunPageOpenAPI(op, responses)
	case "get /admin/redteam/results/{id}/evidence":
		enrichRedTeamEvidenceReadOpenAPI(op, responses, true)
	case "get /admin/redteam/runs/{id}/results":
		enrichRedTeamEvidenceReadOpenAPI(op, responses, false)
	case "get /admin/prompts/promotions", "post /admin/prompts/promotions":
		enrichPromptStageWorkspaceOpenAPI(op, responses, strings.ToLower(method))
	case "get /admin/prompt-products":
		enrichPromptProductMetadataOpenAPI(op, responses)
	case "get /admin/apps":
		enrichWorkAppPageOpenAPI(op, responses)
	case "post /admin/workflows/{id}/publish":
		enrichWorkflowGraphPublishOpenAPI(op, responses)
	case "get /admin/workflows/{id}/versions":
		op["description"] = "Immutable published definition snapshots, newest first, including complete graph flow when present. These snapshots do not select the execution version. Requires existing admin read authorization."
		responses["200"] = successResponse("WorkflowPublishedVersions")
	case "get /v1/workflow-runs/{run_id}/receipt":
		op["description"] = "Existing authenticated owner's execution receipt. No raw input, output, SQL or tool arguments. Steps are actual execution order; graph runs additionally include stable step_id, zero-based definition_index, and the selected condition branch. Missing graph metadata identifies historical sequence runs. Missing run 404; another owner's run 403."
		responses["200"] = successResponse("WorkflowExecutionReceipt")
		for _, code := range []string{"400", "401", "403", "404", "500"} {
			responses[code] = map[string]any{"description": "Receipt authorization, address or lookup error.", "content": jsonContent(schemaRef("AppError"))}
		}
	case "post /admin/workflows":
		enrichWorkflowGraphWriteOpenAPI(op, responses)
	case "post /admin/skills", "post /admin/skills/promote", "post /admin/skills/evaluate",
		"get /admin/skills/runs", "get /admin/skills/promotions", "get /admin/skills/scan", "get /admin/skill-studio/readiness":
		enrichSkillReferenceOperation(strings.ToLower(method)+" "+route, op, responses)
	case "get /admin/skills":
		enrichSkillDetailOpenAPI(op, responses)
	case "delete /admin/skills":
		enrichSkillReferenceDeleteOpenAPI(op, responses)
	case "get /admin/workflows":
		enrichWorkflowPageOpenAPI(op, responses)
	case "get /me/app-runs":
		op["description"] = "Existing authenticated caller's own app run history. Includes current app_title when the definition exists, independent of the administrator list page. User ownership, default limit 50 and maximum 200 are unchanged. No component definitions or raw inputs/outputs."
		op["parameters"] = []any{
			map[string]any{"name": "app_id", "in": "query", "schema": map[string]any{"type": "string"}},
			map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "default": 50}, "description": "Nonpositive or greater than 200 uses the existing default of 50."},
		}
		responses["200"] = successResponse("WorkAppRunList")
	case "get /me/workflow-runs":
		op["description"] = "Existing authenticated caller's own workflow run history. Includes current workflow_name when the definition still exists, so names do not depend on the administrator's current list page. No step definitions or raw inputs/outputs. Ownership filters and default limit 50 (maximum 200) are unchanged."
		op["parameters"] = []any{
			map[string]any{"name": "workflow_id", "in": "query", "schema": map[string]any{"type": "string"}},
			map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "default": 50}, "description": "Nonpositive or greater than 200 uses the existing default of 50."},
		}
		responses["200"] = successResponse("WorkflowRunList")
	case "get /admin/incidents/summary", "get /admin/alerts/summary", "get /admin/audit-logs/summary":
		enrichActivitySummaryOpenAPI(route, op, responses)
	case "get /admin/text2sql/summary", "get /admin/mcp/overview":
		enrichServiceSummaryOpenAPI(route, op, responses)
	case "get /admin/text2sql/healthcheck":
		enrichText2SQLHealthcheckOpenAPI(op, responses)
	case "get /admin/text2sql/profiles", "put /admin/text2sql/profiles", "post /admin/text2sql/profiles", "delete /admin/text2sql/profiles":
		enrichText2SQLProfileOpenAPI(strings.ToLower(method), op, responses)
	case "post /admin/text2sql/profiles/reviewed-delete":
		enrichText2SQLProfileDeleteOpenAPI(op, responses)
	case "get /admin/text2sql":
		enrichText2SQLSchemaDetailOpenAPI(op, responses)
	case "get /admin/users":
		enrichAccountPageOpenAPI(op, responses)
	case "get /admin/teams":
		enrichTeamPageOpenAPI(op, responses)
	case "get /admin/ips", "get /admin/ips/{ip}":
		enrichIPUsageOpenAPI(route, op, responses)
	case "get /me/sessions", "delete /me/sessions/{id}", "post /me/sessions/revoke-others", "get /me/onboarding-pack", "post /me/connection-doctor":
		enrichMeAccessOpenAPI(route, strings.ToLower(method), op, responses)
	case "get /me/dashboard", "get /me/actions", "get /me/notifications", "get /me/report", "get /me/requests", "get /me/requests/{id}/receipt", "get /me/recommended-models", "get /me/skills", "get /me/recommendations", "post /me/actions/snooze", "post /me/skills/{name}/request-access", "post /me/skills/{name}/feedback", "post /me/recommendations/feedback", "post /me/recommendations/{id}/feedback":
		enrichMeConsoleOpenAPI(route, strings.ToLower(method), op, responses)
	case "get /team/dashboard", "get /team/reports", "post /team/reports", "get /team/portal", "get /team/risk", "get /team/onboarding", "get /team/savings-challenge", "get /team/skills/popular", "get /team/templates/candidates":
		enrichTeamConsoleOpenAPI(route, strings.ToLower(method), op, responses)
	case "get /admin/export.csv":
		enrichPromptExportOpenAPI(op, responses)
	case "get /admin/sessions/page":
		enrichSessionPageOpenAPI(op, responses)
	case "get /admin/traces/{trace_id}/runs":
		enrichTraceRelatedRunsOpenAPI(op, responses)
	case "get /admin/audit-logs.csv":
		enrichAuditCSVOpenAPI(op, responses)
	case "get /admin/golden-prompts", "get /admin/golden-workflows":
		enrichGoldenReadOpenAPI(key, op, responses)
	case "post /admin/golden-prompts", "post /admin/golden-workflows":
		enrichGoldenWriteOpenAPI(key, op, responses)
	case "post /admin/golden-prompts/run", "post /admin/golden-workflows/run", "post /admin/golden-prompts/run-reviewed", "post /admin/golden-workflows/run-reviewed":
		enrichGoldenRunOpenAPI(key, op, responses)
	case "get /admin/gateway-mcp/info", "get /admin/mcp/contracts", "post /admin/mcp/contracts", "delete /admin/mcp/contracts", "post /admin/mcp/contracts/validate":
		enrichMCPContractsOpenAPI(key, op, responses)
	case "post /admin/mcp/route/explain", "post /admin/mcp/test":
		enrichMCPCallOpenAPI(route, op, responses)
	case "get /admin/mcp/topology":
		enrichMCPTopologyOpenAPI(op, responses)
	case "get /billing/dashboard":
		enrichBillingDashboardOpenAPI(op, responses)
	case "get /admin/api-keys", "delete /admin/api-keys/{id}":
		enrichAdminKeyRevokeOpenAPI(strings.ToLower(method), op, responses)
	case "patch /admin/api-keys/{id}":
		enrichAdminKeyEditOpenAPI(op, responses)
	case "get /me/keys", "post /me/keys/{id}/rotate":
		enrichMeKeyRotationOpenAPI(strings.ToLower(method), op, responses)
	case "get /admin/itsm-sr/config", "put /admin/itsm-sr/config", "post /admin/itsm-sr/test", "post /admin/api-keys/sr-check", "post /me/keys/sr-check":
		enrichITSMSROpenAPI(key, op, responses)
	case "post /me/keys", "post /admin/api-keys":
		op["description"] = "Issues a key and returns its secret once. sr_number carries the ITSM SR the key is issued under: required when the ITSM SR policy requires it on this route (sr_required), checked against the ITSM when the policy says so (only JSON result=true issues), and its configured return values narrow the key (limits, scopes, models, expiry). The 201 body's sr member reports the SR, its status, return values and what was applied (null without an SR). SR errors: 400 sr_required/sr_invalid_format, 403 sr_rejected, 409 sr_in_use, 422 sr_field_missing/sr_field_invalid, 502 sr_check_invalid_response, 503 sr_check_unavailable/sr_config_incomplete."
	case "get /admin/retention", "post /admin/retention", "get /admin/fallback", "post /admin/fallback":
		enrichAdminOperationOpenAPI(route, strings.ToLower(method), op, responses)
	case "post /admin/resource-search":
		enrichResourceSearchOpenAPI(op, responses)
	case "get /health":
		responses["200"] = successResponse("HealthResponse")
	case "get /admin/app/request-flow":
		enrichAppRequestFlowOpenAPI(op, responses)
	case "get /admin/requests/io":
		enrichRequestIOPreviewsOpenAPI(op, responses)
	case "get /admin/requests/{id}/io":
		enrichRequestIOOpenAPI(op, responses)
	case "get /admin/policies/export", "post /admin/policies/import":
		enrichPolicyImportOpenAPI(route, op, responses)
	case "get /admin/routing-rules":
		enrichRoutingEditOpenAPI("get", op, responses)
		enrichRoutingOrderOpenAPI("get", op, responses)
	case "patch /admin/routing-rules", "post /admin/routing/preview":
		enrichRoutingOrderOpenAPI(strings.ToLower(method), op, responses)
	case "patch /admin/routing-rules/{id}":
		enrichRoutingEditOpenAPI(strings.ToLower(method), op, responses)
	case "post /admin/routing-rules":
		enrichRoutingCreateOpenAPI(op, responses)
	case "delete /admin/routing-rules/{id}":
		enrichRoutingDeleteOpenAPI(op, responses)
	case "get /admin/routing/learning":
		enrichRoutingLearningOpenAPI(op, responses)
	case "get /admin/routing/domain-review", "post /admin/routing/domain-review/{id}":
		enrichRoutingDomainReviewOpenAPI(strings.ToLower(method), op, responses)
	case "get /admin/routing/domain-decisions":
		enrichRoutingDomainDecisionsOpenAPI(op, responses)
	case "get /ready":
		responses["200"] = successResponse("ReadyResponse")
		responses["503"] = map[string]any{"description": "Database is not ready", "content": jsonContent(schemaRef("ReadinessFailureResponse"))}
	case "post /auth/login":
		op["requestBody"] = requestBody("AuthLoginRequest")
		responses["200"] = successResponse("AuthTokenResponse")
	case "post /auth/refresh":
		op["requestBody"] = requestBody("AuthRefreshRequest")
		responses["200"] = successResponse("AuthTokenResponse")
	case "post /auth/logout":
		op["requestBody"] = requestBody("AuthLogoutRequest")
		responses["200"] = successResponse("StatusResponse")
	case "get /auth/me":
		responses["200"] = successResponse("AuthMeResponse")
	case "get /auth/sso/status":
		responses["200"] = successResponse("SSOStatusResponse")
	case "post /auth/sso/exchange":
		op["requestBody"] = requestBody("SSOExchangeRequest")
		responses["200"] = successResponse("AuthTokenResponse")
	case "get /auth/keycloak/login", "get /auth/keycloak/callback":
		responses["302"] = map[string]any{
			"description": "Browser redirect",
			"headers":     map[string]any{"Location": map[string]any{"schema": map[string]any{"type": "string"}}},
		}
	case "post /auth/keycloak/logout":
		op["requestBody"] = requestBody("KeycloakLogoutRequest")
		responses["200"] = successResponse("KeycloakLogoutResponse")
	case "get /admin/sso/keycloak/config":
		op["description"] = "Editable values and version come from one stored configuration snapshot (or environment defaults when absent), not the pod's potentially stale login runtime. Secrets are never returned. This does not confirm activation across pods."
		responses["200"] = successResponse("KeycloakConfigResponse")
	case "put /admin/sso/keycloak/config", "post /admin/sso/keycloak/config":
		op["requestBody"] = requestBody("KeycloakConfigRequest")
		responses["204"] = map[string]any{"description": "Configuration saved"}
		responses["409"] = map[string]any{"description": "sso_config_conflict or auth_required_for_sso: configuration not saved", "content": jsonContent(schemaRef("AppError"))}
		responses["500"] = map[string]any{"description": "Inspect error.code: sso_reload_failed means already persisted but runtime activation pending; do not retry blindly. Other failures do not imply persistence.", "content": jsonContent(schemaRef("AppError"))}
	case "get /admin/notifications/mattermost":
		responses["200"] = successResponse("MattermostConfigResponse")
		responses["503"] = map[string]any{"description": "mattermost_config_unavailable: no configuration snapshot returned", "content": jsonContent(schemaRef("AppError"))}
	case "post /admin/notifications/mattermost":
		op["description"] = "Atomically updates only supplied fields. Omitted webhook_url preserves it; empty string clears it. An explicit empty events array disables all categories. Returns a masked snapshot, never the webhook token. No optimistic concurrency version is provided."
		op["requestBody"] = requestBody("MattermostConfigRequest")
		responses["200"] = successResponse("MattermostConfigResponse")
		responses["400"] = map[string]any{"description": "Invalid request or invalid_webhook_url; no fields changed", "content": jsonContent(schemaRef("AppError"))}
		responses["500"] = map[string]any{"description": "mattermost_config_save_failed: atomic storage failed", "content": jsonContent(schemaRef("AppError"))}
	case "post /admin/notifications/mattermost/test":
		op["description"] = "Sends using the saved configuration, not an unsaved browser draft. Errors never echo the webhook URL."
		responses["200"] = successResponse("MattermostTestResponse")
		responses["400"] = map[string]any{"description": "Webhook missing or malformed", "content": jsonContent(schemaRef("AppError"))}
		responses["502"] = map[string]any{"description": "webhook_failed: transport failed or the receiver rejected the test message; response body and URL are not echoed", "content": jsonContent(schemaRef("AppError"))}
		responses["503"] = map[string]any{"description": "mattermost_config_unavailable: saved configuration could not be loaded", "content": jsonContent(schemaRef("AppError"))}
	case "get /admin/dw/dashboard/timeseries", "get /admin/dw/dashboard/dimensions", "get /admin/dw/dashboard/export.csv":
		enrichDWDashboardOpenAPI(route, op, responses)
	case "get /admin/dw/sink-retry", "post /admin/dw/sink-retry":
		enrichDwRetryOpenAPI(method, op, responses)
	case "get /admin/cost", "post /admin/cost":
		enrichCostGuardOpenAPIOperation(method, op, responses)
	case "get /admin/kill-switch", "post /admin/kill-switch":
		enrichKillSwitchOpenAPIOperation(method, op, responses)
	case "get /admin/redteam/kill-switch", "post /admin/redteam/kill-switch":
		enrichRedTeamEmergencyOpenAPI(method, op, responses)
	case "post /admin/redteam/campaigns/{id}/run-review", "post /admin/redteam/campaigns/{id}/run-reviewed":
		enrichRedTeamRunReviewOpenAPI(key, op, responses)
		if strings.HasSuffix(key, "/run-reviewed") {
			enrichRedTeamJobOpenAPI("post", op, responses)
		}
	case "get /admin/redteam/campaigns/{id}/run-reviewed":
		enrichRedTeamJobOpenAPI("get", op, responses)
	case "post /admin/redteam/results/{id}/rerun-review", "post /admin/redteam/results/{id}/rerun-reviewed":
		enrichRedTeamReplayOpenAPI(key, op, responses)
	case "post /admin/redteam/campaigns/{id}/dry-run":
		responses["200"] = successResponse("RedTeamPreflightResponse")
		op["description"] = "Synchronizes the registered target catalog and estimates campaign scope without upstream model calls. can_run only describes approval gating (including the dry-run mode exception), not overall execution readiness: budget, emergency state, credentials and connectivity are checked separately at execution. Concurrency and timeout values are stored configuration, not a promise of enforcement."
	case "get /admin/text2sql/kill-switch", "post /admin/text2sql/kill-switch":
		enrichText2SQLEmergencyOpenAPI(method, op, responses)
	case "get /admin/requests/{id}/note", "post /admin/requests/{id}/note", "put /admin/requests/{id}/note", "patch /admin/requests/{id}/note", "delete /admin/requests/{id}/note":
		enrichRequestNoteOpenAPIOperation(method, op, responses)
	case "get /admin/skills/fitness", "post /admin/skills/fitness":
		enrichSkillFitnessOpenAPIOperation(method, op, responses)
	case "get /admin/models/contracts", "post /admin/models/contracts", "delete /admin/models/contracts",
		"post /admin/models/contracts/run", "get /admin/model-deprecations", "post /admin/model-deprecations",
		"delete /admin/model-deprecations/{id}":
		enrichModelGovernanceOpenAPIOperation(key, op, responses)
	case "get /admin/tracking/violations", "delete /admin/tracking/violations":
		responses["200"] = successResponse("TrackingStatusResponse")
	case "get /admin/mcp/oauth":
		responses["200"] = successResponse("MCPOAuthStatusResponse")
	case "get /.well-known/oauth-protected-resource", "get /.well-known/oauth-protected-resource/{path}":
		responses["200"] = successResponse("ProtectedResourceMetadata")
		responses["404"] = map[string]any{"description": "SSO tokens are not accepted on MCP (mcp.oauth.enabled off or Keycloak SSO unset)"}
	case "post /admin/tracking/violations/allow":
		op["requestBody"] = requestBody("TrackingAllowRequest")
		responses["200"] = successResponse("TrackingStatusResponse")
	case "post /tracking/csp-report":
		responses["204"] = map[string]any{"description": "Report recorded"}
		responses["404"] = map[string]any{"description": "Tracking is off"}
	case "get /admin/settings/effective":
		op["description"] = "Secret-masked effective settings and this pod's reload status. Read-only startup settings always use the process startup config; stale DB rows do not override their value or can_write. Authentication startup settings expose token durations and signing-key presence, never credentials."
		op["parameters"] = []any{map[string]any{"name": "category", "in": "query", "schema": map[string]any{"type": "string"}, "description": "Exact category or dot-prefix parent, for example env.auth or env."}}
		responses["200"] = successResponse("EffectiveSettingsResponse")
		for code, description := range map[string]string{"401": "Existing administrator authentication or scope check failed.", "405": "Only GET is supported.", "500": "Settings lookup failed."} {
			responses[code] = map[string]any{"description": description, "content": jsonContent(schemaRef("AppError"))}
		}
	case "put /admin/settings/by-key/{key}":
		op["requestBody"] = requestBody("SettingWriteRequest")
		responses["200"] = successResponse("AdminSettingView")
	case "get /admin/settings/history":
		op["description"] = "Timestamp-ordered history. Each row includes the entire key's append-only history_count from the same query snapshot before the result limit. This count is not commit order; review it together with the row ID for guarded rollback. Supported APIs do not remove history; pruning or restoration requires a non-reusable revision contract."
		responses["200"] = successResponse("SettingHistoryResponse")
	case "post /admin/settings/rollback":
		op["description"] = "Restore the previous non-secret value from the reviewed timestamp-ordered history event. Send expected_version, expected_updated_at, expected_history_id, and expected_history_count together to guard the entire snapshot, including deleted overrides (version 0 and empty timestamp). The count detects later appends even with clock skew; it does not define commit order. Omitted guards retain Legacy compatibility. If the latest two history events have the same instant, rollback is rejected regardless of guards because their order is ambiguous; review the current value and set an explicit value instead. Current state and history are rechecked atomically before persistence. A 409 setting_conflict means nothing was changed; a 503 setting_reload_pending means the rollback was stored but runtime reload is pending, so do not blindly retry."
		op["requestBody"] = requestBody("SettingRollbackRequest")
		responses["200"] = successResponse("AdminSettingView")
		responses["409"] = map[string]any{"description": "setting_conflict: reviewed setting or history changed, or latest history order is ambiguous; no write", "content": jsonContent(schemaRef("AppError"))}
		responses["503"] = map[string]any{"description": "setting_reload_pending: rollback persisted; reload runtime before further changes", "content": jsonContent(schemaRef("AppError"))}
	case "delete /admin/settings/by-key/{key}":
		op["parameters"] = []any{
			map[string]any{"name": "expected_version", "in": "query", "required": false, "schema": map[string]any{"type": "integer", "minimum": 0}},
			map[string]any{"name": "reason", "in": "query", "required": false, "schema": map[string]any{"type": "string"}},
		}
		responses["200"] = successResponse("AdminSettingView")
	case "put /admin/settings/bulk", "post /admin/settings/bulk", "post /admin/settings/import":
		op["requestBody"] = requestBody("SettingsBatchRequest")
		responses["200"] = successResponse("SettingsBatchResponse")
	case "get /me/navigation":
		responses["200"] = successResponse("NavigationResponse")
	case "get /admin/ui-bootstrap":
		op["parameters"] = []any{map[string]any{
			"name": "view_as_role", "in": "query", "required": false,
			"description": "Preview the console as a role without admin:read. Only a caller with admin:read may ask; the response then adds `preview` and leaves the caller's own user, permissions and features unchanged. It is a view, not impersonation: no grant or token changes. Rollout buckets are computed for the caller's own id.",
			"schema":      map[string]any{"type": "string", "maxLength": 64, "pattern": `^[a-z0-9_.-]+$`},
		}}
		responses["200"] = successResponse("UIBootstrapResponse")
		responses["400"] = map[string]any{"description": "invalid_view_as_role: unknown role, or a role with admin:read", "content": jsonContent(schemaRef("AppError"))}
		responses["403"] = map[string]any{"description": "view_as_forbidden: view_as_role requires admin:read", "content": jsonContent(schemaRef("AppError"))}
	case "post /admin/ui-diagnostics/events":
		enrichAppUIDiagnosticOpenAPI("post", op, responses)
	case "get /admin/ui-diagnostics/summary":
		enrichAppUIDiagnosticOpenAPI("get", op, responses)
	case "post /admin/ui-actions/events":
		enrichAppUIActionOpenAPI("post", op, responses)
	case "get /admin/ui-actions/summary":
		enrichAppUIActionOpenAPI("get", op, responses)
	case "post /admin/ui-telemetry/events":
		op["security"] = []any{map[string]any{}, map[string]any{"bearerAuth": []any{}}}
		op["description"] = "Requires current UI and telemetry opt-in plus the feature's existing read permission and rollout eligibility. Read-only users can report accessible features. Shared DB opt-in is read at admission: requests admitted before opt-out may complete, while subsequent requests observe opt-out without waiting for pod reload. Pending work has a two-second cancellation budget, not a hard database-cleanup or response-time guarantee. Request-body reads have a matching deadline. Authenticated callers share a per-process UTC-day limit of 600 events across features, sessions and event kinds. The limiter stores only daily randomly-keyed HMACs in a bounded memory map, not raw identities or persistent analytics identifiers. It resets on process restart and does not enforce a cluster-wide quota or guarantee analytics integrity. Maximum body 1024 bytes; only exact schema fields are accepted. The server stores a hash of a random per-visit identifier, never user identity, IP, user-agent, URL, prompt, or result. No client timestamps are accepted. Disabled, overloaded, and capacity-limited events are silently dropped without retry (204). Retention is 30 days, capped at 100000 visits. This is sampled observational evidence, not total adoption or a unique-user count."
		op["requestBody"] = requestBody("UITelemetryEventRequest")
		delete(responses, "200")
		responses["204"] = map[string]any{"description": "Recorded idempotently or intentionally dropped; do not retry"}
		responses["403"] = map[string]any{"description": "Feature or Legacy fallback not allowed", "content": map[string]any{"application/json": map[string]any{"schema": schemaRef("AppError")}}}
		responses["503"] = map[string]any{"description": "Temporarily unavailable; do not retry", "content": map[string]any{"application/json": map[string]any{"schema": schemaRef("AppError")}}}
	case "get /admin/ui-telemetry/summary":
		op["description"] = "Requires admin read access. Returns only registered features currently accessible to the caller, including zero counts. Historical aggregates remain visible while collection is disabled. Legacy opens are deduplicated per visit and never exceed visits; a Legacy event received first creates that visit. No user or visit identifiers are returned. Counts are observational and may be incomplete due to opt-out, delivery loss, rate limits or capacity."
		op["parameters"] = []any{map[string]any{"name": "days", "in": "query", "required": false, "schema": map[string]any{"type": "integer", "enum": []int{7, 30}, "default": 7}}}
		responses["200"] = successResponse("UITelemetrySummaryResponse")
	case "get /admin/scatter", "get /admin/xview/delta", "get /admin/xview/models", "get /admin/xview/model-series", "get /admin/xview/model-outliers":
		op["parameters"] = []any{modelCatalogExclusionParameter()}
		// Parameter enrichment must retain the existing successful dynamic payload.
		responses["200"] = map[string]any{"description": "OK"}
	case "get /v1/models":
		op["parameters"] = []any{map[string]any{
			"name": "provider", "in": "query", "required": false,
			"description": "Exact configured provider name. When set, the gateway uses the pinned-provider model catalogue instead of aggregating all providers.",
			"schema":      map[string]any{"type": "string"},
		}}
		responses["200"] = map[string]any{
			"description": "OK",
			"headers": map[string]any{
				"X-Models-Providers":         map[string]any{"description": "Successfully aggregated providers in deterministic priority order.", "schema": map[string]any{"type": "string"}},
				"X-Models-Providers-Failed":  map[string]any{"description": "Providers whose catalogues were unavailable.", "schema": map[string]any{"type": "string"}},
				"X-Models-Providers-Skipped": map[string]any{"description": "Minimum provider count known to be skipped by the bounded aggregation budget.", "schema": map[string]any{"type": "integer", "minimum": 0}},
				"X-Models-Metadata-Omitted":  map[string]any{"description": "Provider names omitted from bounded response metadata.", "schema": map[string]any{"type": "integer", "minimum": 0}},
				"X-Models-Truncated":         map[string]any{"description": "True when provider, row, or encoded-response limits truncated aggregation.", "schema": map[string]any{"type": "boolean"}},
			},
		}
	case "get /admin/providers":
		op["description"] = "With X-Vibe-UI: app, URL, model_patterns and failover_group are bounded public projections; credential-bearing values may be replaced with a non-secret display marker. Original secrets are not returned to support editing. Legacy response behavior and server authorization remain unchanged."
		responses["200"] = successResponse("ProviderListResponse")
	case "post /admin/providers":
		op["description"] = "Existing provider upsert. With X-Vibe-UI: app, a submitted URL, model_patterns or failover_group exactly matching its current masked public projection preserves that stored original. Different values replace it; empty or omitted model_patterns and failover_group retain full-upsert clear semantics. New app URLs containing credentials are rejected. The response and audit use public projections. This is not a version check or compare-and-swap; coordinate concurrent edits. Legacy write behavior remains unchanged."
		return // Describe preservation without replacing the existing success response.
	case "get /admin/provider-impact":
		op["description"] = "Requires admin:read. Direct routing references additionally require routing:read; team-scoped callers do not receive global key/team counts. Read-only best-effort configuration assessment, not an atomic snapshot or deletion precondition. Full model catalogue, model usage, pattern-overlap failover, IP/model authorization and runtime call success are not assessed. Partial counts are confirmed lower bounds. No external/provider requests are made."
		op["parameters"] = []any{map[string]any{"name": "provider_ref", "in": "query", "required": true, "schema": map[string]any{"type": "string", "pattern": `^prv_[A-Za-z0-9_-]{43}$`}}}
		responses["200"] = successResponse("ProviderImpactResponse")
		for _, status := range []string{"400", "401", "404", "503"} {
			responses[status] = map[string]any{"description": "Invalid reference, denied authentication, missing provider or unavailable bounded provider lookup", "content": jsonContent(schemaRef("AppError"))}
		}
	case "post /admin/provider-connection-test":
		op["description"] = "Requires existing admin:write authorization plus current shared-DB app/feature access (not a client header): gateway.providers must be available, writable and preview/stable/deprecated/retired. Performs a non-redirecting GET /v1/models without application-level retries; the existing shared transport may replay idempotent requests after stale-connection failures. Shares the global catalogue concurrency cap, bounds decoded body to 8 MiB and entries to 10000. Fresh explicit credentials only; no saved-provider mutation, inference request or model-cache change. Private/on-premise destinations remain supported under existing administrator/egress controls; this is not a general SSRF isolation boundary. Audit contains only the fixed result DTO and existing hashed administrator identity."
		op["requestBody"] = requestBody("ProviderConnectionTestRequest")
		responses["200"] = successResponse("ProviderConnectionTestResponse")
		for _, status := range []string{"400", "401", "403", "404", "405", "409", "503"} {
			responses[status] = map[string]any{"description": "Fixed safe AppError: invalid input, gateway authentication, denied feature, missing provider, unsupported method, changed destination/credential or existing new name, unavailable configuration lookup. No raw submitted or upstream values.", "content": jsonContent(schemaRef("AppError"))}
		}
	case "get /admin/models":
		op["parameters"] = []any{
			map[string]any{
				"name": "provider", "in": "query", "required": false,
				"description": "Exact provider name. The filter is applied by the gateway and is not forwarded upstream.",
				"schema":      map[string]any{"type": "string"},
			},
			map[string]any{
				"name": "model", "in": "query", "required": false,
				"description": "Exact model ID. IDs containing slashes are supported because this is a query parameter.",
				"schema":      map[string]any{"type": "string"},
			},
		}
		responses["200"] = successResponse("AdminModelsResponse")
	case "get /admin/requests":
		op["description"] = "Legacy callers keep the existing dynamic response shape. React callers request the version 2 safe projection with X-Vibe-UI: app and X-Vibe-App-Requests-Version: 2. Omitting the version header preserves the v0.82 app projection during rolling deployments."
		op["parameters"] = []any{
			modelCatalogExclusionParameter(),
			map[string]any{"name": "X-Vibe-UI", "in": "header", "required": false, "description": "Set to app to request the safe React console projection.", "schema": map[string]any{"type": "string", "enum": []string{"app"}}},
			map[string]any{"name": appRequestContractHeader, "in": "header", "required": false, "description": "Set to 2 for request_ref and filterability fields. Absent or 1 returns the v0.82-compatible app shape.", "schema": map[string]any{"type": "string", "enum": []string{appRequestContractV1, appRequestContractV2}, "default": appRequestContractV1}},
			map[string]any{"name": "limit", "in": "query", "required": false, "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "default": 50}},
			map[string]any{"name": "from", "in": "query", "required": false, "schema": map[string]any{"type": "string", "maxLength": 64}},
			map[string]any{"name": "to", "in": "query", "required": false, "schema": map[string]any{"type": "string", "maxLength": 64}},
			map[string]any{"name": "tz", "in": "query", "required": false, "schema": map[string]any{"type": "string", "maxLength": 64, "default": "Asia/Seoul"}},
			map[string]any{"name": "status", "in": "query", "required": false, "schema": map[string]any{"type": "string", "pattern": `^(success|error|4xx|5xx|[1-5][0-9]{2})$`}},
			map[string]any{"name": "model", "in": "query", "required": false, "schema": map[string]any{"type": "string", "maxLength": 256}},
			map[string]any{"name": "provider_ref", "in": "query", "required": false, "schema": map[string]any{"type": "string", "pattern": `^prv_[A-Za-z0-9_-]{43}$`}},
			map[string]any{"name": "request_id", "in": "query", "required": false, "schema": map[string]any{"type": "string", "maxLength": appRequestIDMaxBytes}},
			map[string]any{"name": "trace_id", "in": "query", "required": false, "description": "Exact trace ID, limited to 512 UTF-8 bytes.", "schema": map[string]any{"type": "string", "maxLength": appRequestIDMaxBytes}},
			map[string]any{"name": "session_id", "in": "query", "required": false, "schema": map[string]any{"type": "string", "maxLength": appRequestIDMaxBytes}},
			map[string]any{"name": "api_key_id", "in": "query", "required": false, "schema": map[string]any{"type": "string", "maxLength": appRequestIDMaxBytes}},
			map[string]any{"name": "ip", "in": "query", "required": false, "schema": map[string]any{"type": "string", "maxLength": 128}},
			map[string]any{"name": "language", "in": "query", "required": false, "schema": map[string]any{"type": "string", "maxLength": 64}},
			map[string]any{"name": "cursor", "in": "query", "required": false, "schema": map[string]any{"type": "string", "maxLength": appRequestCursorMaxBytes}},
		}
		responses["200"] = map[string]any{
			"description": "OK. Version 2 app callers receive AppRequestsResponse; version 1 app and legacy callers retain their prior shape.",
			"headers": map[string]any{
				appRequestContractHeader: map[string]any{"description": "Selected app request projection contract version.", "schema": map[string]any{"type": "string", "enum": []string{appRequestContractV1, appRequestContractV2}}},
			},
		}
	case "get /admin/providers/slo":
		op["parameters"] = []any{map[string]any{
			"name": "window", "in": "query", "required": false,
			"description": "Health lookback window. Supports 1h, 6h, 24h/1d, 7d, 30d, or a Go duration.",
			"schema":      map[string]any{"type": "string", "default": "1h"},
		}}
		responses["200"] = successResponse("ProviderSLOResponse")
	case "post /admin/providers/slo":
		op["requestBody"] = requestBody("ProviderSLOWriteRequest")
		responses["201"] = map[string]any{"description": "Created", "content": jsonContent(schemaRef("ProviderSLOWriteResponse"))}
	case "delete /admin/providers/slo":
		op["parameters"] = []any{map[string]any{
			"name": "provider", "in": "query", "required": true, "schema": map[string]any{"type": "string", "minLength": 1},
		}}
		responses["200"] = successResponse("ProviderSLODeleteResponse")
	case "get /admin/agent-routes":
		responses["200"] = successResponse("AgentRouteListResponse")
	case "post /admin/agent-routes":
		op["requestBody"] = requestBody("AgentRouteWriteRequest")
		responses["201"] = map[string]any{"description": "Created", "content": jsonContent(schemaRef("AgentRouteWriteResponse"))}
	case "get /admin/stats":
		responses["200"] = successResponse("AdminStatsResponse")
	case "get /admin/ops/status":
		responses["200"] = successResponse("OpsStatus")
	case "get /admin/ops/risk":
		responses["200"] = successResponse("OpsRiskResponse")
	case "get /admin/routing/health":
		op["parameters"] = []any{
			map[string]any{
				"name": "window", "in": "query", "required": false,
				"description": "Health lookback window. Supports 1h, 6h, 24h/1d, 7d, 30d, or a Go duration.",
				"schema":      map[string]any{"type": "string", "default": "15m"},
			},
			map[string]any{
				"name": "threshold", "in": "query", "required": false,
				"description": "Provider score below this value is degraded; the server clamps it to 0..100.",
				"schema":      map[string]any{"type": "integer", "minimum": 0, "maximum": 100, "default": providerHealthDefaultThreshold},
			},
		}
		responses["200"] = successResponse("RoutingHealthResponse")
	case "get /admin/models/quality":
		op["parameters"] = []any{map[string]any{
			"name": "window", "in": "query", "required": false,
			"description": "Quality lookback window. Supports 1h, 6h, 24h/1d, 7d, 30d, or a Go duration.",
			"schema":      map[string]any{"type": "string", "default": "30d"},
		}}
		responses["200"] = successResponse("ModelQualityResponse")
	case "get /admin/pricing":
		op["parameters"] = []any{
			map[string]any{"name": "model", "in": "query", "required": false, "schema": map[string]any{"type": "string"}},
			map[string]any{"name": "limit", "in": "query", "required": false, "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "default": 50}},
		}
		responses["200"] = successResponse("PricingResponse")
	case "post /admin/pricing":
		op["requestBody"] = requestBody("PricingWriteRequest")
		responses["201"] = map[string]any{"description": "Created", "content": jsonContent(schemaRef("PricingWriteResponse"))}
	case "get /admin/model-tags", "get /v1/model-tags":
		responses["200"] = successResponse("ModelUsageTagsResponse")
	case "post /admin/model-tags":
		op["description"] = "Upsert the complete tag row for a Go TrimSpace-normalized model identifier, not a rename. Omitted or null optional strings replace existing values with empty strings. Unknown fields are ignored. Supplied updated_by and updated_at are decoded as nullable strings but replaced by the server actor and timestamp. This is not a conditional update or version check."
		op["requestBody"] = requestBody("ModelUsageTagWriteRequest")
		responses["200"] = successResponse("ModelUsageTag")
	case "delete /admin/model-tags/{id}":
		op["description"] = "Delete by the exact decoded model path identifier without POST trimming. The existing 200 acknowledgment also covers an absent row; it does not report an affected-row count or successful admin audit."
		responses["200"] = successResponse("ModelUsageTagDeleteResponse")
	case "delete /admin/change-sets/{id}":
		op["description"] = "Delete an existing change set without restoring applied settings. Optional note is Go TrimSpace-normalized and recorded in the audit. Legacy missing, null or malformed bodies remain accepted. Deletion and its audit commit atomically after comparing the current server snapshot status and updated_at; this is not a client-supplied revision check or retry/idempotency guarantee. apply_pending and rollback_pending cannot be deleted until recovery finishes."
		responses["409"] = map[string]any{"description": "change_set_conflict: server snapshot changed before deletion; or change_set_recovery_pending: finish apply/rollback recovery first. No deletion or success audit", "content": jsonContent(schemaRef("AppError"))}
		responses["500"] = map[string]any{"description": "delete_failed: transaction failed; inspect current state before retrying after an uncertain response", "content": jsonContent(schemaRef("AppError"))}
		op["requestBody"] = map[string]any{"required": false, "content": jsonContent(map[string]any{
			"type": "object", "nullable": true,
			"properties": map[string]any{"note": map[string]any{"type": "string", "nullable": true}},
		})}
		responses["200"] = map[string]any{"description": "Deleted", "content": jsonContent(map[string]any{
			"type": "object", "required": []string{"status"},
			"properties": map[string]any{"status": map[string]any{"type": "string", "enum": []string{"deleted"}}},
		})}
	case "post /admin/change-sets/{id}/submit", "post /admin/change-sets/{id}/approve":
		op["description"] = "Move the currently read server snapshot from draft to pending or pending to approved. The review fields and audit commit atomically after matching status and updated_at. This is not a client-supplied revision check or retry/idempotency guarantee. Optional note preserves the existing Legacy request behavior."
		op["requestBody"] = map[string]any{"required": false, "content": jsonContent(map[string]any{
			"type": "object", "nullable": true,
			"properties": map[string]any{"note": map[string]any{"type": "string", "nullable": true}},
		})}
		responses["200"] = map[string]any{"description": "Reviewed change set snapshot"}
		responses["409"] = map[string]any{"description": "change_set_conflict: server snapshot changed before review; no review or success audit", "content": jsonContent(schemaRef("AppError"))}
		responses["500"] = map[string]any{"description": "update_failed: transaction failed; inspect current state before retrying after an uncertain response", "content": jsonContent(schemaRef("AppError"))}
	case "post /admin/change-sets/{id}/apply", "post /admin/change-sets/{id}/rollback":
		op["description"] = "Persist setting values, setting history, the recovery marker and change_set.apply.persisted or change_set.rollback.persisted audit in one transaction. Then reload this process outside SQL and atomically finalize status with the existing change_set.apply or change_set.rollback audit. Concurrent finalizers append one completion audit. Pending recovery retries never rewrite settings/history. Older pending rows may lack the new persistence event; original actor/reason are not invented. This does not provide client revision guards, general request idempotency or multi-pod activation guarantees."
		op["requestBody"] = map[string]any{"required": false, "content": jsonContent(map[string]any{
			"type": "object", "nullable": true,
			"properties": map[string]any{"note": map[string]any{"type": "string", "nullable": true}},
		})}
		responses["200"] = map[string]any{"description": "Completed status, applied_count or restored_count, and the committed change_set snapshot"}
		responses["409"] = map[string]any{"description": "change_set_conflict: server snapshot or setting version changed; read current state before further actions", "content": jsonContent(schemaRef("AppError"))}
		responses["500"] = map[string]any{"description": "apply_failed or rollback_failed: persistence failed; inspect current state after an uncertain response", "content": jsonContent(schemaRef("AppError"))}
		responses["503"] = map[string]any{"description": "setting_reload_pending or change_set_finalize_pending: settings already persisted; pending recovery resumes runtime reload/finalization without duplicate setting history", "content": jsonContent(schemaRef("AppError"))}
	default:
		return
	}
	op["responses"] = responses
}

func appUIOpenAPISchemas() map[string]any {
	stringArray := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	user := map[string]any{
		"type": "object", "required": []string{"id", "role"},
		"properties": map[string]any{
			"id": map[string]any{"type": "string"}, "email": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"},
			"role": map[string]any{"type": "string"}, "roles": stringArray, "team_id": map[string]any{"type": "string"},
			"cost_center": map[string]any{"type": "string"}, "scopes": stringArray, "default_home": map[string]any{"type": "string"},
			"features": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "boolean"}},
		},
	}
	schemas := map[string]any{
		"AppError":           map[string]any{"type": "object", "required": []string{"error"}, "properties": map[string]any{"error": map[string]any{"type": "object", "required": []string{"message", "type", "code"}, "properties": map[string]any{"message": map[string]any{"type": "string"}, "type": map[string]any{"type": "string"}, "param": map[string]any{"type": "string", "nullable": true}, "code": map[string]any{"type": "string"}}}}},
		"HealthResponse":     map[string]any{"type": "object", "additionalProperties": false, "required": []string{"status"}, "properties": map[string]any{"status": map[string]any{"type": "string", "enum": []string{"ok"}}}},
		"AuthLoginRequest":   map[string]any{"type": "object", "required": []string{"email", "password"}, "properties": map[string]any{"email": map[string]any{"type": "string", "format": "email"}, "password": map[string]any{"type": "string", "format": "password"}}},
		"AuthRefreshRequest": map[string]any{"type": "object", "required": []string{"refresh_token"}, "properties": map[string]any{"refresh_token": map[string]any{"type": "string"}}},
		"AuthLogoutRequest":  map[string]any{"type": "object", "properties": map[string]any{"refresh_token": map[string]any{"type": "string"}}},
		"AuthUser":           user,
		"AuthTokenResponse":  map[string]any{"type": "object", "required": []string{"access_token", "refresh_token", "token_type", "expires_in", "refresh_expires_in"}, "properties": map[string]any{"access_token": map[string]any{"type": "string"}, "refresh_token": map[string]any{"type": "string"}, "token_type": map[string]any{"type": "string", "enum": []string{"Bearer"}}, "expires_in": map[string]any{"type": "integer"}, "refresh_expires_in": map[string]any{"type": "integer"}, "user": schemaRef("AuthUser")}},
		"StatusResponse":     map[string]any{"type": "object", "required": []string{"status"}, "properties": map[string]any{"status": map[string]any{"type": "string"}}},
		"AuthMeResponse":     map[string]any{"type": "object", "required": []string{"auth_enabled", "version"}, "properties": map[string]any{"auth_enabled": map[string]any{"type": "boolean"}, "credential_prefixes": map[string]any{"type": "array", "maxItems": 64, "items": map[string]any{"type": "string", "maxLength": 512}}, "version": map[string]any{"type": "string"}, "expires_at": map[string]any{"type": "integer", "nullable": true}, "menu_version": map[string]any{"type": "integer"}, "user": map[string]any{"allOf": []any{schemaRef("AuthUser")}, "nullable": true}}},
		"SSOStatusResponse":  map[string]any{"type": "object", "required": []string{"keycloak_enabled", "allow_local_login", "login_url"}, "properties": map[string]any{"keycloak_enabled": map[string]any{"type": "boolean"}, "allow_local_login": map[string]any{"type": "boolean"}, "login_url": map[string]any{"type": "string"}, "auto_login": map[string]any{"type": "boolean", "description": "True when the console should attempt a silent (prompt=none) Keycloak sign-in before rendering the login screen."}}},
		"SSOExchangeRequest": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"code"}, "properties": map[string]any{"code": map[string]any{"type": "string", "minLength": 1, "maxLength": 128}}},
		"KeycloakLogoutRequest": map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{
			"refresh_token": map[string]any{"type": "string"}, "id_token_hint": map[string]any{"type": "string"}, "return_to": map[string]any{"type": "string", "pattern": "^/app(?:/|$)"},
		}},
		"KeycloakLogoutResponse": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"status", "end_session_url"}, "properties": map[string]any{
			"status": map[string]any{"type": "string", "enum": []string{"logged_out"}}, "end_session_url": map[string]any{"type": "string"},
		}},
		"TrackingViolation": map[string]any{"type": "object", "required": []string{"origin", "directive", "page", "count", "first_seen", "last_seen", "allowed"}, "properties": map[string]any{
			"origin": map[string]any{"type": "string"}, "directive": map[string]any{"type": "string"}, "page": map[string]any{"type": "string"},
			"count": map[string]any{"type": "integer", "minimum": 1}, "first_seen": map[string]any{"type": "string", "format": "date-time"}, "last_seen": map[string]any{"type": "string", "format": "date-time"},
			"allowed": map[string]any{"type": "boolean", "description": "True when the current tracking configuration already allows this origin."},
		}},
		"TrackingStatusResponse": map[string]any{"type": "object", "required": []string{"enabled", "provider", "active", "include_admin", "placement", "momento_proxy", "allowed_hosts", "violations"}, "properties": map[string]any{
			"enabled": map[string]any{"type": "boolean"}, "provider": map[string]any{"type": "string", "enum": tracking.Providers}, "active": map[string]any{"type": "boolean", "description": "True when pages are actually carrying the snippet."},
			"include_admin": map[string]any{"type": "boolean"}, "placement": map[string]any{"type": "string", "enum": []string{tracking.PlacementHead, tracking.PlacementBody}}, "momento_proxy": map[string]any{"type": "boolean"},
			"allowed_hosts": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "violations": map[string]any{"type": "array", "maxItems": tracking.MaxViolations, "items": schemaRef("TrackingViolation")},
			"error": map[string]any{"type": "string", "description": "What the chosen provider is still missing; absent when the configuration is complete."},
		}},
		"MCPOAuthStatusResponse": map[string]any{"type": "object", "required": []string{"enabled", "active", "issuer", "client_id", "resource", "resource_source", "gateway_resource", "metadata_url", "audience", "scopes"}, "properties": map[string]any{
			"enabled": map[string]any{"type": "boolean", "description": "mcp.oauth.enabled as configured."}, "active": map[string]any{"type": "boolean", "description": "True when /mcp actually accepts Keycloak access tokens."},
			"issuer": map[string]any{"type": "string", "description": "Keycloak realm issuer reused from the SSO configuration."}, "client_id": map[string]any{"type": "string", "description": "Web sign-in client id, accepted as an audience."},
			"resource": map[string]any{"type": "string", "description": "Resource identifier advertised for /mcp (RFC 8707)."}, "resource_source": map[string]any{"type": "string", "enum": []string{"setting", "derived"}},
			"gateway_resource": map[string]any{"type": "string", "description": "Resource identifier for /mcp/gateway."}, "metadata_url": map[string]any{"type": "string", "description": "RFC 9728 metadata URL clients are sent to."},
			"audience": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "scopes": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"reason": map[string]any{"type": "string", "description": "Why tokens are not accepted; absent when active."},
		}},
		"ProtectedResourceMetadata": map[string]any{"type": "object", "required": []string{"resource", "authorization_servers", "bearer_methods_supported", "scopes_supported"}, "properties": map[string]any{
			"resource": map[string]any{"type": "string"}, "authorization_servers": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"bearer_methods_supported": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "scopes_supported": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"resource_name": map[string]any{"type": "string"},
		}},
		"TrackingAllowRequest": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"origin"}, "properties": map[string]any{"origin": map[string]any{"type": "string", "description": "An http(s) origin such as https://cdn.example"}}},
		"SettingWriteRequest": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"value"}, "properties": map[string]any{
			"value": map[string]any{"type": "string"}, "reason": map[string]any{"type": "string"}, "expected_version": map[string]any{"type": "integer", "minimum": 0},
		}},
		"SettingRollbackRequest": map[string]any{"type": "object", "required": []string{"key"}, "properties": map[string]any{
			"key": map[string]any{"type": "string"}, "reason": map[string]any{"type": "string"},
			"expected_version":       map[string]any{"type": "integer", "minimum": 0},
			"expected_updated_at":    map[string]any{"type": "string", "description": "Exact reviewed updated_at; empty string when no override exists."},
			"expected_history_id":    map[string]any{"type": "string", "description": "ID of the latest history event reviewed for this key."},
			"expected_history_count": map[string]any{"type": "integer", "minimum": 0, "maximum": int64(9007199254740991), "description": "Whole-key history_count from the reviewed row. Required with the other optional guards for clock-skew-safe append detection."},
		}},
		"SettingHistoryResponse": map[string]any{"type": "object", "required": []string{"history"}, "properties": map[string]any{
			"history": map[string]any{"type": "array", "items": schemaRef("SettingHistoryEntry")},
		}},
		"SettingHistoryEntry": map[string]any{"type": "object", "required": []string{"id", "key", "old_value_json", "new_value_json", "is_secret", "changed_by", "reason", "changed_at", "history_count"}, "properties": map[string]any{
			"id": map[string]any{"type": "string"}, "key": map[string]any{"type": "string"},
			"old_value_json": map[string]any{"type": "string"}, "new_value_json": map[string]any{"type": "string"},
			"is_secret": map[string]any{"type": "boolean"}, "changed_by": map[string]any{"type": "string"},
			"reason": map[string]any{"type": "string"}, "changed_at": map[string]any{"type": "string"},
			"history_count": map[string]any{"type": "integer", "minimum": 1, "description": "Whole-key append-only count from the same snapshot, before LIMIT. Not a timestamp or commit-order sequence."},
		}},
		"SettingBatchItem": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"key", "value"}, "properties": map[string]any{
			"key": map[string]any{"type": "string"}, "value": map[string]any{"type": "string"}, "expected_version": map[string]any{"type": "integer", "minimum": 0},
		}},
		"SettingsBatchRequest": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"settings"}, "properties": map[string]any{
			"settings": map[string]any{"type": "array", "minItems": 1, "items": schemaRef("SettingBatchItem")}, "reason": map[string]any{"type": "string"},
		}},
		"SettingsBatchResponse": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"ok", "applied"}, "properties": map[string]any{
			"ok": map[string]any{"type": "boolean"}, "applied": map[string]any{"type": "integer", "minimum": 0},
		}},
		"AdminSettingView": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"key", "category", "type", "is_secret", "restart_required", "source", "description", "read_only", "value"}, "properties": map[string]any{
			"key": map[string]any{"type": "string"}, "category": map[string]any{"type": "string"}, "type": map[string]any{"type": "string"}, "is_secret": map[string]any{"type": "boolean"}, "restart_required": map[string]any{"type": "boolean"}, "source": map[string]any{"type": "string"}, "description": map[string]any{"type": "string"}, "read_only": map[string]any{"type": "boolean"}, "value": map[string]any{"type": "string"}, "version": map[string]any{"type": "integer", "minimum": 1}, "updated_by": map[string]any{"type": "string"}, "updated_at": map[string]any{"type": "string"}, "is_set": map[string]any{"type": "boolean"}, "value_error": map[string]any{"type": "string"},
		}},
		"NavigationResponse": map[string]any{"type": "object", "required": []string{"menus", "allowed_tabs", "default_home", "role", "scopes", "features", "menu_version"}, "properties": map[string]any{"app_entry_enabled": map[string]any{"type": "boolean", "description": "Optional Legacy-to-App entry flag. Absent means disabled; true requires explicit opt-in, enabled App UI and the current caller authentication."}, "menus": map[string]any{"type": "array", "items": map[string]any{"type": "object", "additionalProperties": true}}, "allowed_tabs": stringArray, "default_home": map[string]any{"type": "string"}, "role": map[string]any{"type": "string"}, "scopes": stringArray, "features": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "boolean"}}, "menu_version": map[string]any{"type": "integer"}}},
		"MigrationFeature":   map[string]any{"type": "object", "required": []string{"feature_id", "title", "app_path", "legacy_path", "status", "risk_level", "required_permission", "read_only", "enabled_roles", "rollout_percent", "fallback_enabled", "minimum_api_version", "available"}, "properties": map[string]any{"feature_id": map[string]any{"type": "string"}, "title": map[string]any{"type": "string"}, "app_path": map[string]any{"type": "string"}, "legacy_path": map[string]any{"type": "string"}, "status": map[string]any{"type": "string", "enum": []string{"hidden", "legacy", "preview_read_only", "preview", "stable", "deprecated", "retired"}}, "risk_level": map[string]any{"type": "string", "enum": []string{"low", "medium", "high", "critical"}}, "required_permission": map[string]any{"type": "string"}, "read_only": map[string]any{"type": "boolean"}, "enabled_roles": stringArray, "rollout_percent": map[string]any{"type": "integer", "minimum": 0, "maximum": 100}, "fallback_enabled": map[string]any{"type": "boolean"}, "minimum_api_version": map[string]any{"type": "string"}, "available": map[string]any{"type": "boolean"}, "availability_reason": map[string]any{"type": "string"}}},
		"UIRuntimeConfig": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"enabled", "default_entry", "legacy_fallback", "feedback_enabled", "telemetry_enabled"}, "properties": map[string]any{
			"enabled": map[string]any{"type": "boolean"}, "default_entry": map[string]any{"type": "string", "pattern": "^/app(?:/|$)"}, "legacy_fallback": map[string]any{"type": "boolean"}, "feedback_enabled": map[string]any{"type": "boolean"}, "telemetry_enabled": map[string]any{"type": "boolean"},
		}},
		"UIAuthentication": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"enabled", "authenticated", "mode", "keycloak_enabled", "allow_local_login", "sso_login_url"}, "properties": map[string]any{
			"enabled": map[string]any{"type": "boolean"}, "authenticated": map[string]any{"type": "boolean"}, "mode": map[string]any{"type": "string", "enum": []string{"open", "session", "legacy_token"}}, "keycloak_enabled": map[string]any{"type": "boolean"}, "allow_local_login": map[string]any{"type": "boolean"}, "auto_login": map[string]any{"type": "boolean", "description": "True when the console should attempt a silent (prompt=none) Keycloak sign-in before rendering the login screen."}, "sso_login_url": map[string]any{"type": "string"}, "credential_prefixes": map[string]any{"type": "array", "maxItems": 64, "items": map[string]any{"type": "string", "maxLength": 512}},
		}},
		"UISystemStatus":      map[string]any{"type": "object", "additionalProperties": false, "required": []string{"status"}, "properties": map[string]any{"status": map[string]any{"type": "string", "enum": []string{"healthy", "degraded"}}}},
		"UIBootstrapResponse": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"backend_version", "ui_version", "api_version", "ui", "authentication", "roles", "permissions", "capabilities", "allowed_features", "migration_registry", "system_status", "legacy_route_map"}, "properties": map[string]any{"backend_version": map[string]any{"type": "string"}, "ui_version": map[string]any{"type": "string"}, "api_version": map[string]any{"type": "string"}, "ui": schemaRef("UIRuntimeConfig"), "authentication": schemaRef("UIAuthentication"), "user": map[string]any{"allOf": []any{schemaRef("AuthUser")}, "nullable": true}, "roles": stringArray, "permissions": stringArray, "capabilities": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"raw_prompt_view"}, "properties": map[string]any{"raw_prompt_view": map[string]any{"type": "boolean"}, "legacy_session_detail": map[string]any{"type": "boolean", "description": "Read-only same-session Legacy detail and SSO return path for existing flight-recorder identifiers. Existing team scope, projection and bounded history apply."}, "legacy_skill_reference_detail": map[string]any{"type": "boolean", "description": "Exact skill reference read/mutation selectors and read-only Legacy/SSO detail. Does not grant access; invalid or stale refs never fall back to names."}, "legacy_policy_detail": map[string]any{"type": "boolean", "description": "Opens the exact policy in a read-only Legacy detail through login and SSO using the existing authorized policy GET. Does not execute, simulate or modify policies."}, "legacy_skill_detail": map[string]any{"type": "boolean", "description": "Opens one exact stored skill in read-only Legacy using the existing administrator read policy, including saved instructions and metadata. No evaluation, scan, promotion or execution."}, "legacy_workflow_detail": map[string]any{"type": "boolean", "description": "Opens one exact stored workflow in read-only Legacy using the existing administrator read policy. Preserves steps, conditions and graph edges without validation, execution, publishing or changes."}, "legacy_work_app_detail": map[string]any{"type": "boolean", "description": "Opens one exact stored work app in Legacy using the existing administrator read policy. Shows saved metadata and component references without executing or changing the app."}, "legacy_text2sql_schema_detail": map[string]any{"type": "boolean", "description": "Opens one exact stored Text2SQL schema in read-only Legacy detail using existing team scope and raw-content permissions. Never executes SQL or changes configuration."}, "legacy_access_detail": map[string]any{"type": "boolean", "description": "Opens the exact API key, login account or registered team in a read-only Legacy detail. Preserves existing authorization and team scope; never exposes credentials or runs mutations."}, "legacy_routing_rule_detail": map[string]any{"type": "boolean", "description": "Opens the exact stored routing rule in a read-only Legacy detail using the existing authorized configuration GET. Does not execute routing preview or mutations."}, "legacy_model_detail": map[string]any{"type": "boolean", "description": "Opens a read-only model catalogue detail in Legacy with exact model/provider identity and explicit source provenance. Does not execute model contracts."}, "legacy_prompt_library": map[string]any{"type": "boolean", "description": "Preserves supported prompt library tabs, filters and selected asset in Legacy. Does not grant access or execute mutations."}, "legacy_provider_detail": map[string]any{"type": "boolean", "description": "Supports a read-only provider detail in Legacy settings using the existing app projection and opaque reference. Does not grant provider access."}, "legacy_request_direct_detail": map[string]any{"type": "boolean", "description": "Preserves a pure original request selection through Legacy login and SSO for existing UTF-8 path IDs up to 4096 bytes and hash URLs up to 16384 characters. Does not grant access or reveal raw content."}, "legacy_request_detail": map[string]any{"type": "boolean", "description": "Supports opening an existing request detail from the Legacy requests hash route. Does not grant request access."}, "legacy_request_filters": map[string]any{"type": "boolean", "description": "Preserves supported request list filters and exact time bounds in the Legacy requests hash route. Does not grant request access."}}}, "allowed_features": stringArray, "migration_registry": map[string]any{"type": "array", "items": schemaRef("MigrationFeature")}, "system_status": schemaRef("UISystemStatus"), "legacy_route_map": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}}, "preview": schemaRef("UIViewPreview")}},
		"UIViewPreview":       map[string]any{"type": "object", "additionalProperties": false, "description": "What a user of the requested role would see. Sent only for view_as_role.", "required": []string{"role", "role_label", "scopes", "allowed_features", "migration_registry", "default_entry", "roles"}, "properties": map[string]any{"role": map[string]any{"type": "string"}, "role_label": map[string]any{"type": "string"}, "scopes": stringArray, "allowed_features": stringArray, "migration_registry": map[string]any{"type": "array", "items": schemaRef("MigrationFeature")}, "default_entry": map[string]any{"type": "string"}, "roles": map[string]any{"type": "array", "description": "Roles that can be previewed: those without admin:read.", "items": schemaRef("UIViewAsRole")}}},
		"UIViewAsRole":        map[string]any{"type": "object", "additionalProperties": false, "required": []string{"id", "label"}, "properties": map[string]any{"id": map[string]any{"type": "string"}, "label": map[string]any{"type": "string"}}},
	}
	for name, schema := range goldenReadOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range goldenRunOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range billingDashboardOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range meConsoleOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range meAccessOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range ipUsageOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range accountPageOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range sessionPageSchemas() {
		schemas[name] = schema
	}
	for name, schema := range traceRelatedRunSchemas() {
		schemas[name] = schema
	}
	for name, schema := range workflowGraphOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range skillDetailOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range workflowPageOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range workAppPageOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range teamPageOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range teamConsoleOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range mcpTopologyOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range mcpCallOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range mcpContractsOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range operationalHealthOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range settingsEditorOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range effectiveSettingsOpenAPISchemas(schemas["AdminSettingView"].(map[string]any)) {
		schemas[name] = schema
	}
	for name, schema := range dwDashboardOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range dwRetryOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range costGuardOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range killSwitchOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range redTeamRunReviewOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range redTeamReplayOpenAPISchemas() {
		schemas[name] = schema
	}
	schemas["RedTeamPreflightResponse"] = redTeamPreflightOpenAPISchema()
	for name, schema := range redTeamEmergencyOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range text2SQLEmergencyOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range requestNoteOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range skillFitnessOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range modelCatalogOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range modelGovernanceOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range requestExplorerOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range appUITelemetryOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range appUIDiagnosticOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range appUIActionOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range providerImpactOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range providerConnectionOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range requestIOOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range appRequestFlowOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range redTeamProbeCSVReviewOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range policyImportOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range routingEditOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range routingDeleteOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range routingCreateOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range routingOrderOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range routingDraftOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range dynamicRoutesOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range dlpOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range workIntelOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range userConsoleOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range limitsAdminOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range routingLearningOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range routingDomainReviewOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range routingDomainDecisionsOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range activitySummaryOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range redTeamRunPageOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range redTeamEvidenceReadOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range contextMetadataOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range promptStageWorkspaceOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range promptProductMetadataOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range serviceSummaryOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range text2SQLHealthcheckOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range text2SQLProfileOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range text2SQLSchemaDetailOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range resourceSearchOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range adminOperationOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range meKeyRotationOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range adminKeyRevokeOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range adminKeyEditOpenAPISchemas() {
		schemas[name] = schema
	}
	for name, schema := range itsmSROpenAPISchemas() {
		schemas[name] = schema
	}
	return schemas
}

func requestExplorerOpenAPISchemas() map[string]any {
	providerRef := map[string]any{"type": "string", "minLength": providerRefLength, "maxLength": providerRefLength, "pattern": `^prv_[A-Za-z0-9_-]{43}$`}
	requestRef := map[string]any{"type": "string", "minLength": appRequestRefLength, "maxLength": appRequestRefLength, "pattern": `^req_[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{21}$`}
	return map[string]any{
		"AppRequestSummary": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"request_id", "request_ref", "request_filterable", "trace_id", "trace_filterable", "session_id", "api_key_id", "ip", "method", "model", "provider_ref", "provider_display", "endpoint", "stream", "status_code", "latency_ms", "first_chunk_ms", "prompt_tokens", "completion_tokens", "total_tokens", "cached_tokens", "reasoning_tokens", "estimated_cost", "currency", "finish_reason", "created_at"},
			"properties": map[string]any{
				"request_id": map[string]any{"type": "string", "minLength": 1, "maxLength": appRequestIDMaxBytes}, "request_ref": requestRef, "request_filterable": map[string]any{"type": "boolean"},
				"trace_id": map[string]any{"type": "string", "maxLength": appRequestIDMaxBytes}, "trace_filterable": map[string]any{"type": "boolean"},
				"session_id": map[string]any{"type": "string", "maxLength": appRequestIDMaxBytes}, "api_key_id": map[string]any{"type": "string", "maxLength": appRequestIDMaxBytes},
				"ip": map[string]any{"type": "string", "maxLength": appRequestIPMaxBytes}, "method": map[string]any{"type": "string", "maxLength": appRequestMethodMaxBytes},
				"model": map[string]any{"type": "string", "maxLength": appRequestModelMaxBytes}, "provider_ref": providerRef,
				"provider_display": map[string]any{"type": "string", "maxLength": appRequestProviderMaxBytes}, "endpoint": map[string]any{"type": "string", "maxLength": appRequestEndpointMaxBytes},
				"stream": map[string]any{"type": "boolean"}, "status_code": map[string]any{"type": "integer", "minimum": 0, "maximum": 999},
				"latency_ms":     map[string]any{"type": "integer", "format": "int64", "minimum": 0, "maximum": appRequestMaxSafeInteger},
				"first_chunk_ms": map[string]any{"type": "integer", "format": "int64", "minimum": 0, "maximum": appRequestMaxSafeInteger},
				"prompt_tokens":  map[string]any{"type": "integer", "minimum": 0, "maximum": appRequestMaxCount}, "completion_tokens": map[string]any{"type": "integer", "minimum": 0, "maximum": appRequestMaxCount},
				"total_tokens": map[string]any{"type": "integer", "minimum": 0, "maximum": appRequestMaxCount}, "cached_tokens": map[string]any{"type": "integer", "minimum": 0, "maximum": appRequestMaxCount},
				"reasoning_tokens": map[string]any{"type": "integer", "minimum": 0, "maximum": appRequestMaxCount}, "estimated_cost": map[string]any{"type": "number", "minimum": 0, "maximum": appRequestMaxCost},
				"currency": map[string]any{"type": "string", "maxLength": appRequestCurrencyMaxBytes}, "finish_reason": map[string]any{"type": "string", "maxLength": appRequestFinishReasonMaxBytes},
				"created_at": map[string]any{"type": "string", "format": "date-time", "maxLength": len(appRequestTimestampLayout)},
			},
		},
		"AppRequestsResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"requests", "limit", "generated_at"},
			"properties": map[string]any{
				"requests":    map[string]any{"type": "array", "maxItems": 200, "items": schemaRef("AppRequestSummary")},
				"limit":       map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				"next_cursor": map[string]any{"type": "string", "minLength": 1, "maxLength": appRequestCursorMaxBytes}, "previous_cursor": map[string]any{"type": "string", "minLength": 1, "maxLength": appRequestCursorMaxBytes},
				"generated_at": map[string]any{"type": "string", "format": "date-time", "maxLength": len(appRequestTimestampLayout)},
			},
		},
	}
}

// modelCatalogOpenAPISchemas documents the provider/model read contracts used by the
// Gateway inventory preview. These are intentionally explicit so generated clients do not
// infer unknown response bodies for the core read APIs.
func modelCatalogOpenAPISchemas() map[string]any {
	modelSource := map[string]any{"type": "string", "enum": []string{"live", "cache", "agent_route"}}
	providerRef := map[string]any{"type": "string", "minLength": providerRefLength, "maxLength": providerRefLength, "pattern": `^prv_[A-Za-z0-9_-]{43}$`}
	stringArray := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	return map[string]any{
		"ProviderPublic": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"name", "base_url", "api_key_configured", "timeout_ms", "enabled", "model_patterns", "failover_group", "priority", "created_at"},
			"properties": map[string]any{
				"name": map[string]any{"type": "string"}, "provider_ref": providerRef, "base_url": map[string]any{"type": "string"},
				"api_key_configured": map[string]any{"type": "boolean"}, "timeout_ms": map[string]any{"type": "integer"},
				"enabled": map[string]any{"type": "boolean"}, "model_patterns": map[string]any{"type": "string"},
				"failover_group": map[string]any{"type": "string"}, "priority": map[string]any{"type": "integer", "minimum": 1},
				"created_at": map[string]any{"type": "string", "format": "date-time"},
			},
		},
		"ProviderListResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"providers"},
			"properties": map[string]any{"providers": map[string]any{"type": "array", "items": schemaRef("ProviderPublic")}},
		},
		"AgentRoute": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"id", "virtual_model", "name", "enabled", "backing_model", "provider", "mcp_upstreams", "allowed_tools", "system_prompt", "max_steps", "max_cost_krw", "created_by", "created_at", "updated_at"},
			"properties": map[string]any{
				"id": map[string]any{"type": "string"}, "virtual_model": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"},
				"enabled": map[string]any{"type": "boolean"}, "backing_model": map[string]any{"type": "string"},
				"provider": map[string]any{"type": "string"}, "provider_ref": providerRef,
				"mcp_upstreams": stringArray, "allowed_tools": stringArray, "system_prompt": map[string]any{"type": "string"},
				"max_steps": map[string]any{"type": "integer", "minimum": 0, "maximum": 16}, "max_cost_krw": map[string]any{"type": "number", "minimum": 0},
				"created_by": map[string]any{"type": "string"}, "created_at": map[string]any{"type": "string"}, "updated_at": map[string]any{"type": "string"},
			},
		},
		"AgentRouteWriteRequest": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"virtual_model"},
			"properties": map[string]any{
				"id": map[string]any{"type": "string"}, "virtual_model": map[string]any{"type": "string", "minLength": 1}, "name": map[string]any{"type": "string"},
				"enabled": map[string]any{"type": "boolean"}, "backing_model": map[string]any{"type": "string"}, "provider": map[string]any{"type": "string"},
				"mcp_upstreams": stringArray, "allowed_tools": stringArray, "system_prompt": map[string]any{"type": "string"},
				"max_steps": map[string]any{"type": "integer", "minimum": 0, "maximum": 16}, "max_cost_krw": map[string]any{"type": "number", "minimum": 0},
			},
		},
		"AgentRouteListResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"agent_routes", "count", "note"},
			"properties": map[string]any{"agent_routes": map[string]any{"type": "array", "items": schemaRef("AgentRoute")}, "count": map[string]any{"type": "integer", "minimum": 0}, "note": map[string]any{"type": "string"}},
		},
		"AgentRouteWriteResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"agent_route"},
			"properties": map[string]any{"agent_route": schemaRef("AgentRoute")},
		},
		"AdminModelDeprecation": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"id", "model_glob", "replacement", "sunset_date", "message", "sunset_reached", "retired", "action"},
			"properties": map[string]any{
				"id": map[string]any{"type": "string"}, "model_glob": map[string]any{"type": "string"},
				"replacement": map[string]any{"type": "string"}, "sunset_date": map[string]any{"type": "string"},
				"message": map[string]any{"type": "string"}, "sunset_reached": map[string]any{"type": "boolean"},
				"retired": map[string]any{"type": "boolean"}, "action": map[string]any{"type": "string", "enum": []string{"warn", "rewrite", "block"}},
			},
		},
		"AdminModel": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"id", "provider", "provider_ref", "object", "owned_by", "created", "source", "virtual", "shadowed", "shadowed_by", "stale", "fetched_at", "deprecation"},
			"properties": map[string]any{
				"id": map[string]any{"type": "string"}, "provider": map[string]any{"type": "string"}, "provider_ref": providerRef,
				"object": map[string]any{"type": "string"}, "owned_by": map[string]any{"type": "string"},
				"created": map[string]any{"type": "integer", "format": "int64", "minimum": 0, "maximum": maxAdminModelCreated, "nullable": true}, "source": modelSource,
				"virtual": map[string]any{"type": "boolean"}, "shadowed": map[string]any{"type": "boolean"},
				"shadowed_by": map[string]any{"type": "string"}, "stale": map[string]any{"type": "boolean"},
				"fetched_at":  map[string]any{"type": "string", "format": "date-time"},
				"deprecation": map[string]any{"allOf": []any{schemaRef("AdminModelDeprecation")}, "nullable": true},
			},
		},
		"AdminModelProvider": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"provider", "provider_ref", "status", "source", "model_count", "stale"},
			"properties": map[string]any{
				"provider": map[string]any{"type": "string"}, "provider_ref": providerRef, "status": map[string]any{"type": "string", "enum": []string{"ok", "failed", "skipped"}},
				"source": modelSource, "model_count": map[string]any{"type": "integer", "minimum": 0},
				"fetched_at": map[string]any{"type": "string", "format": "date-time"}, "stale": map[string]any{"type": "boolean"},
			},
		},
		"AdminModelPartialFailure": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"provider", "provider_ref", "code", "message"},
			"properties": map[string]any{
				"provider": map[string]any{"type": "string"}, "provider_ref": providerRef, "code": map[string]any{"type": "string"}, "message": map[string]any{"type": "string"},
			},
		},
		"AdminModelsResponse": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"request_id", "generated_at", "models", "providers", "partial_failures"},
			"properties": map[string]any{
				"request_id": map[string]any{"type": "string"}, "generated_at": map[string]any{"type": "string", "format": "date-time"},
				"models":           map[string]any{"type": "array", "maxItems": maxAdminModelsResponseRows, "items": schemaRef("AdminModel")},
				"providers":        map[string]any{"type": "array", "maxItems": maxAdminModelsProviders + 1, "items": schemaRef("AdminModelProvider")},
				"partial_failures": map[string]any{"type": "array", "maxItems": maxAdminModelsProviders + 3, "items": schemaRef("AdminModelPartialFailure")},
			},
		},
		"ProviderSLO": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"provider", "availability_target", "p95_latency_target_ms", "error_rate_target", "fallback_rate_target", "enabled", "note", "updated_at"},
			"properties": map[string]any{
				"provider": map[string]any{"type": "string"}, "provider_ref": providerRef, "availability_target": map[string]any{"type": "number"},
				"p95_latency_target_ms": map[string]any{"type": "integer", "format": "int64"},
				"error_rate_target":     map[string]any{"type": "number"},
				"fallback_rate_target":  map[string]any{"type": "number"},
				"enabled":               map[string]any{"type": "boolean"}, "note": map[string]any{"type": "string"},
				"updated_at": map[string]any{"type": "string", "format": "date-time"},
			},
		},
		"ProviderSLOMetric": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"target", "actual", "breached", "enforced"},
			"properties": map[string]any{
				"target": map[string]any{"type": "number"}, "actual": map[string]any{"type": "number"},
				"breached": map[string]any{"type": "boolean"}, "enforced": map[string]any{"type": "boolean"},
			},
		},
		"ProviderSLOEvaluation": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"provider", "requests", "enabled", "breached", "metrics"},
			"properties": map[string]any{
				"provider": map[string]any{"type": "string"}, "provider_ref": providerRef, "requests": map[string]any{"type": "integer", "format": "int64", "minimum": 0},
				"enabled": map[string]any{"type": "boolean"}, "breached": map[string]any{"type": "boolean"},
				"metrics": map[string]any{
					"type": "object", "additionalProperties": false,
					"required": []string{"availability", "p95_latency_ms", "error_rate", "fallback_rate"},
					"properties": map[string]any{
						"availability":   schemaRef("ProviderSLOMetric"),
						"p95_latency_ms": schemaRef("ProviderSLOMetric"),
						"error_rate":     schemaRef("ProviderSLOMetric"),
						"fallback_rate":  schemaRef("ProviderSLOMetric"),
					},
				},
			},
		},
		"ProviderSLOResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"slos", "evaluations", "since"},
			"properties": map[string]any{
				"slos":        map[string]any{"type": "array", "items": schemaRef("ProviderSLO")},
				"evaluations": map[string]any{"type": "array", "items": schemaRef("ProviderSLOEvaluation")},
				"since":       map[string]any{"type": "string", "format": "date-time"},
			},
		},
		"ProviderSLOWriteRequest": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"provider"},
			"properties": map[string]any{
				"provider":              map[string]any{"type": "string", "minLength": 1},
				"availability_target":   map[string]any{"type": "number"},
				"p95_latency_target_ms": map[string]any{"type": "integer", "format": "int64"},
				"error_rate_target":     map[string]any{"type": "number"},
				"fallback_rate_target":  map[string]any{"type": "number"},
				"enabled":               map[string]any{"type": "boolean"}, "note": map[string]any{"type": "string"},
			},
		},
		"ProviderSLOWriteResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"slo"},
			"properties": map[string]any{"slo": schemaRef("ProviderSLO")},
		},
		"ProviderSLODeleteResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"provider", "status"},
			"properties": map[string]any{
				"provider": map[string]any{"type": "string"}, "provider_ref": providerRef, "status": map[string]any{"type": "string", "enum": []string{"deleted"}},
			},
		},
		"CategoryScore": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"pass_rate", "samples"},
			"properties": map[string]any{
				"pass_rate": map[string]any{"type": "number", "minimum": 0, "maximum": 1},
				"samples":   map[string]any{"type": "integer", "format": "int64", "minimum": 0},
			},
		},
		"ModelQualityScore": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"model", "requests", "success_rate", "golden_pass_rate", "golden_samples", "eval_pass_rate", "eval_samples", "categories", "quality_score"},
			"properties": map[string]any{
				"model": map[string]any{"type": "string"}, "requests": map[string]any{"type": "integer", "format": "int64", "minimum": 0},
				"success_rate":     map[string]any{"type": "number", "minimum": 0, "maximum": 1},
				"golden_pass_rate": map[string]any{"type": "number", "minimum": 0, "maximum": 1},
				"golden_samples":   map[string]any{"type": "integer", "format": "int64", "minimum": 0},
				"eval_pass_rate":   map[string]any{"type": "number", "minimum": 0, "maximum": 1},
				"eval_samples":     map[string]any{"type": "integer", "format": "int64", "minimum": 0},
				"categories":       map[string]any{"type": "object", "additionalProperties": schemaRef("CategoryScore")},
				"quality_score":    map[string]any{"type": "number", "minimum": 0, "maximum": 100},
			},
		},
		"ModelQualityResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"since", "models", "categories"},
			"properties": map[string]any{
				"since":      map[string]any{"type": "string", "format": "date-time"},
				"models":     map[string]any{"type": "array", "items": schemaRef("ModelQualityScore")},
				"categories": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			},
		},
		"ModelPrice": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"input_krw_per_1m", "output_krw_per_1m", "cached_input_krw_per_1m"},
			"properties": map[string]any{
				"input_krw_per_1m":        map[string]any{"type": "number"},
				"output_krw_per_1m":       map[string]any{"type": "number"},
				"cached_input_krw_per_1m": map[string]any{"type": "number"},
			},
		},
		"ModelPricingVersion": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"id", "model", "input_krw_per_1m", "output_krw_per_1m", "cached_input_krw_per_1m", "source", "note", "created_at"},
			"properties": map[string]any{
				"id": map[string]any{"type": "string"}, "model": map[string]any{"type": "string"},
				"input_krw_per_1m":        map[string]any{"type": "number"},
				"output_krw_per_1m":       map[string]any{"type": "number"},
				"cached_input_krw_per_1m": map[string]any{"type": "number"},
				"source":                  map[string]any{"type": "string"}, "note": map[string]any{"type": "string"},
				"created_at": map[string]any{"type": "string", "format": "date-time"},
			},
		},
		"PricingResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"effective", "versions"},
			"properties": map[string]any{
				"effective": map[string]any{"type": "object", "additionalProperties": schemaRef("ModelPrice")},
				"versions":  map[string]any{"type": "array", "items": schemaRef("ModelPricingVersion")},
			},
		},
		"PricingWriteRequest": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"model", "input_krw_per_1m", "output_krw_per_1m"},
			"properties": map[string]any{
				"model":                   map[string]any{"type": "string", "minLength": 1},
				"input_krw_per_1m":        map[string]any{"type": "number"},
				"output_krw_per_1m":       map[string]any{"type": "number"},
				"cached_input_krw_per_1m": map[string]any{"type": "number"},
				"source":                  map[string]any{"type": "string"},
				"note":                    map[string]any{"type": "string"},
			},
		},
		"PricingWriteResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"version"},
			"properties": map[string]any{"version": schemaRef("ModelPricingVersion")},
		},
		"ModelUsageTag": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"model", "good_for", "avoid_for", "risk_note", "updated_by", "updated_at"},
			"properties": map[string]any{
				"model": map[string]any{"type": "string"}, "good_for": map[string]any{"type": "string"},
				"avoid_for": map[string]any{"type": "string"}, "risk_note": map[string]any{"type": "string"},
				"updated_by": map[string]any{"type": "string"}, "updated_at": map[string]any{"type": "string", "format": "date-time"},
			},
		},
		"ModelUsageTagsResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"tags"},
			"properties": map[string]any{"tags": map[string]any{"type": "array", "items": schemaRef("ModelUsageTag")}},
		},
		"ModelUsageTagWriteRequest": map[string]any{
			"type": "object", "additionalProperties": true, "required": []string{"model"},
			"properties": map[string]any{
				"model":      map[string]any{"type": "string", "minLength": 1, "description": "Normalized using Go TrimSpace; the resulting identifier must be nonempty."},
				"good_for":   map[string]any{"type": "string", "nullable": true},
				"avoid_for":  map[string]any{"type": "string", "nullable": true},
				"risk_note":  map[string]any{"type": "string", "nullable": true},
				"updated_by": map[string]any{"type": "string", "nullable": true, "description": "Legacy accepted input; replaced by the authenticated server actor."},
				"updated_at": map[string]any{"type": "string", "nullable": true, "description": "Legacy accepted input; replaced by the server timestamp."},
			},
		},
		"ModelUsageTagDeleteResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"status"},
			"properties": map[string]any{"status": map[string]any{"type": "string", "enum": []string{"deleted"}}},
		},
	}
}

// operationalHealthOpenAPISchemas documents the existing read-only APIs used by
// the Phase 1 health screens. Keep these schemas aligned with the response structs
// and maps in server.go, ops_status.go, admin_routing.go, and the store package.
func operationalHealthOpenAPISchemas() map[string]any {
	providerHealthArray := map[string]any{"type": "array", "items": schemaRef("ProviderHealthScore")}
	providerRef := map[string]any{"type": "string", "minLength": providerRefLength, "maxLength": providerRefLength, "pattern": `^prv_[A-Za-z0-9_-]{43}$`}
	return map[string]any{
		"ReadyResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"status"},
			"properties": map[string]any{
				"status": map[string]any{"type": "string", "enum": []string{"ready"}},
			},
		},
		"ReadinessFailureResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"status", "error"},
			"properties": map[string]any{
				"status": map[string]any{"type": "string", "enum": []string{"not_ready"}},
				"error":  map[string]any{"type": "string", "minLength": 1},
			},
		},
		"GroupedStat": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"key", "requests", "tokens", "cost_krw", "average_latency_ms"},
			"properties": map[string]any{
				"key": map[string]any{"type": "string"}, "requests": map[string]any{"type": "integer", "minimum": 0},
				"tokens": map[string]any{"type": "integer", "minimum": 0}, "cost_krw": map[string]any{"type": "number"},
				"average_latency_ms": map[string]any{"type": "number", "minimum": 0},
			},
		},
		"LanguageGroupedStat": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"language", "requests", "average_confidence"},
			"properties": map[string]any{
				"language": map[string]any{"type": "string"}, "requests": map[string]any{"type": "integer", "minimum": 0},
				"average_confidence": map[string]any{"type": "number"},
			},
		},
		"StatusBucket": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"class", "requests"},
			"properties": map[string]any{
				"class": map[string]any{"type": "string"}, "requests": map[string]any{"type": "integer", "minimum": 0},
			},
		},
		"UserSummary": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"api_key_id", "name", "owner", "team", "status", "requests", "tokens", "cost_krw", "average_latency_ms", "last_seen"},
			"properties": map[string]any{
				"api_key_id": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"},
				"owner": map[string]any{"type": "string"}, "team": map[string]any{"type": "string"}, "status": map[string]any{"type": "string"},
				"requests": map[string]any{"type": "integer", "minimum": 0}, "tokens": map[string]any{"type": "integer", "minimum": 0},
				"cost_krw": map[string]any{"type": "number"}, "average_latency_ms": map[string]any{"type": "number", "minimum": 0},
				"last_seen": map[string]any{"type": "string"},
			},
		},
		"EmbeddingCacheTop": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"model", "entries", "hits"},
			"properties": map[string]any{
				"model": map[string]any{"type": "string"}, "entries": map[string]any{"type": "integer", "minimum": 0},
				"hits": map[string]any{"type": "integer", "minimum": 0},
			},
		},
		"EmbeddingCacheStats": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"entries", "bytes", "total_hits", "top_models"},
			"properties": map[string]any{
				"entries": map[string]any{"type": "integer", "minimum": 0}, "bytes": map[string]any{"type": "integer", "minimum": 0},
				"total_hits": map[string]any{"type": "integer", "minimum": 0},
				"top_models": map[string]any{"type": "array", "items": schemaRef("EmbeddingCacheTop")},
			},
		},
		"LatencyQuantiles": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"p50", "p95", "p99"},
			"properties": map[string]any{
				"p50": map[string]any{"type": "integer", "minimum": 0}, "p95": map[string]any{"type": "integer", "minimum": 0},
				"p99": map[string]any{"type": "integer", "minimum": 0},
			},
		},
		"AdminStatsResponse": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"total_requests", "total_tokens", "total_cost_krw", "average_latency_ms", "by_ip", "by_model", "by_language", "by_status", "top_users", "latency_quantiles", "first_chunk_quantiles", "cache", "failover_total", "cache_hits", "cache_misses"},
			"properties": map[string]any{
				"total_requests": map[string]any{"type": "integer", "minimum": 0}, "total_tokens": map[string]any{"type": "integer", "minimum": 0},
				"total_cost_krw": map[string]any{"type": "number"}, "average_latency_ms": map[string]any{"type": "number", "minimum": 0},
				"by_ip":             map[string]any{"type": "array", "items": schemaRef("GroupedStat")},
				"by_model":          map[string]any{"type": "array", "items": schemaRef("GroupedStat")},
				"by_language":       map[string]any{"type": "array", "items": schemaRef("LanguageGroupedStat")},
				"by_status":         map[string]any{"type": "array", "items": schemaRef("StatusBucket")},
				"top_users":         map[string]any{"type": "array", "items": schemaRef("UserSummary")},
				"latency_quantiles": schemaRef("LatencyQuantiles"), "first_chunk_quantiles": schemaRef("LatencyQuantiles"),
				"cache": schemaRef("EmbeddingCacheStats"), "failover_total": map[string]any{"type": "integer", "minimum": 0},
				"cache_hits": map[string]any{"type": "integer", "minimum": 0}, "cache_misses": map[string]any{"type": "integer", "minimum": 0},
			},
		},
		"ProviderHealthScore": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"provider", "score", "requests", "average_latency_ms", "p95_latency_ms", "timeouts", "rate_429", "rate_5xx", "fallbacks", "fallback_rate"},
			"properties": map[string]any{
				"provider": map[string]any{"type": "string"}, "provider_ref": providerRef, "score": map[string]any{"type": "integer", "minimum": 0, "maximum": 100},
				"requests": map[string]any{"type": "integer", "minimum": 0}, "average_latency_ms": map[string]any{"type": "number", "minimum": 0},
				"p95_latency_ms": map[string]any{"type": "integer", "minimum": 0}, "timeouts": map[string]any{"type": "integer", "minimum": 0},
				"rate_429": map[string]any{"type": "integer", "minimum": 0}, "rate_5xx": map[string]any{"type": "integer", "minimum": 0},
				"fallbacks": map[string]any{"type": "integer", "minimum": 0}, "fallback_rate": map[string]any{"type": "number", "minimum": 0},
			},
		},
		"OpsLoggingStatus": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"queue_depth", "written", "dropped"},
			"properties": map[string]any{
				"queue_depth": map[string]any{"type": "integer", "minimum": 0}, "written": map[string]any{"type": "integer", "minimum": 0},
				"dropped": map[string]any{"type": "integer", "minimum": 0},
			},
		},
		"OpsFallbackStatus": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"path", "exists", "lines", "bytes", "modified_at"},
			"properties": map[string]any{
				"path": map[string]any{"type": "string"}, "exists": map[string]any{"type": "boolean"},
				"lines": map[string]any{"type": "integer", "minimum": 0}, "bytes": map[string]any{"type": "integer", "minimum": 0},
				"modified_at": map[string]any{"type": "string"},
			},
		},
		"OpsSecurityStatus": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"auth_enabled", "dev_secret", "raw_prompts_logged", "raw_bodies_logged", "pricing_configured"},
			"properties": map[string]any{
				"auth_enabled": map[string]any{"type": "boolean"}, "dev_secret": map[string]any{"type": "boolean"},
				"raw_prompts_logged": map[string]any{"type": "boolean"}, "raw_bodies_logged": map[string]any{"type": "boolean"},
				"pricing_configured": map[string]any{"type": "boolean"},
			},
		},
		"OpsDiskStatus": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"path", "available", "free_bytes", "total_bytes", "used_percent"},
			"properties": map[string]any{
				"path": map[string]any{"type": "string"}, "available": map[string]any{"type": "boolean"},
				"free_bytes": map[string]any{"type": "integer", "minimum": 0}, "total_bytes": map[string]any{"type": "integer", "minimum": 0},
				"used_percent": map[string]any{"type": "number", "minimum": 0, "maximum": 100},
			},
		},
		"OpsStatusPartialFailure": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"component", "code", "message"},
			"properties": map[string]any{
				"component": map[string]any{"type": "string", "enum": []string{"providers", "fallback"}},
				"code": map[string]any{
					"type": "string", "enum": []string{"provider_health_unavailable", "fallback_stats_unavailable"},
				},
				"message": map[string]any{"type": "string"},
			},
		},
		"OpsStatus": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"generated_at", "providers", "logging", "fallback", "security", "disk"},
			"properties": map[string]any{
				"generated_at": map[string]any{"type": "string", "format": "date-time"}, "providers": providerHealthArray,
				"logging": schemaRef("OpsLoggingStatus"), "fallback": schemaRef("OpsFallbackStatus"),
				"security": schemaRef("OpsSecurityStatus"), "disk": schemaRef("OpsDiskStatus"),
				"partial_failures": map[string]any{"type": "array", "items": schemaRef("OpsStatusPartialFailure")},
			},
		},
		"OpsRiskFactor": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"key", "points", "severity", "message"},
			"properties": map[string]any{
				"key": map[string]any{"type": "string"}, "points": map[string]any{"type": "integer", "minimum": 0},
				"severity": map[string]any{"type": "string", "enum": []string{"info", "warning", "critical"}}, "message": map[string]any{"type": "string"},
			},
		},
		"OpsRisk": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"score", "tier", "factors"},
			"properties": map[string]any{
				"score":   map[string]any{"type": "integer", "minimum": 0, "maximum": 100},
				"tier":    map[string]any{"type": "string", "enum": []string{"low", "medium", "high", "critical"}},
				"factors": map[string]any{"type": "array", "items": schemaRef("OpsRiskFactor")},
			},
		},
		"OpsRiskResponse": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"risk", "status"},
			"properties": map[string]any{"risk": schemaRef("OpsRisk"), "status": schemaRef("OpsStatus")},
		},
		"ProviderHealthRankingItem": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"rank", "provider", "score", "requests", "fallback_rate", "p95_latency_ms", "average_latency_ms"},
			"properties": map[string]any{
				"rank": map[string]any{"type": "integer", "minimum": 1}, "provider": map[string]any{"type": "string"}, "provider_ref": providerRef,
				"score": map[string]any{"type": "integer", "minimum": 0, "maximum": 100}, "requests": map[string]any{"type": "integer", "minimum": 0},
				"fallback_rate": map[string]any{"type": "number", "minimum": 0}, "p95_latency_ms": map[string]any{"type": "integer", "minimum": 0},
				"average_latency_ms": map[string]any{"type": "number", "minimum": 0},
			},
		},
		"ProviderHealthAlert": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"provider", "code", "severity", "message"},
			"properties": map[string]any{
				"provider": map[string]any{"type": "string"}, "provider_ref": providerRef, "code": map[string]any{"type": "string"},
				"severity": map[string]any{"type": "string", "enum": []string{"info", "warning", "critical"}}, "message": map[string]any{"type": "string"},
			},
		},
		"ProviderHealthTrendBucket": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"since", "until", "providers"},
			"properties": map[string]any{
				"since": map[string]any{"type": "string", "format": "date-time"}, "until": map[string]any{"type": "string", "format": "date-time"},
				"providers": providerHealthArray,
			},
		},
		"RoutingBreakerState": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"provider", "phase", "failures", "opens"},
			"properties": map[string]any{
				"provider": map[string]any{"type": "string"}, "provider_ref": providerRef, "phase": map[string]any{"type": "string", "enum": []string{"closed", "open", "half_open"}},
				"failures": map[string]any{"type": "integer", "minimum": 0}, "opens": map[string]any{"type": "integer", "minimum": 0},
				"last_reason": map[string]any{"type": "string"}, "last_failure_at": map[string]any{"type": "string", "format": "date-time"},
				"opened_at": map[string]any{"type": "string", "format": "date-time"}, "retry_in_seconds": map[string]any{"type": "integer", "minimum": 0},
			},
		},
		"RoutingBreakerSummary": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"enabled", "threshold", "cooldown_seconds", "states", "shared", "instance_id"},
			"properties": map[string]any{
				"enabled": map[string]any{"type": "boolean"}, "threshold": map[string]any{"type": "integer", "minimum": 1},
				"cooldown_seconds": map[string]any{"type": "integer", "minimum": 0},
				"states":           map[string]any{"type": "array", "items": schemaRef("RoutingBreakerState")},
				"shared":           map[string]any{"type": "boolean"}, "instance_id": map[string]any{"type": "string"},
			},
		},
		"RoutingHealthResponse": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"since", "until", "threshold", "providers", "ranking", "degraded", "alerts", "trend", "breakers"},
			"properties": map[string]any{
				"since": map[string]any{"type": "string", "format": "date-time"}, "until": map[string]any{"type": "string", "format": "date-time"},
				"threshold": map[string]any{"type": "integer", "minimum": 0, "maximum": 100}, "providers": providerHealthArray,
				"ranking": map[string]any{"type": "array", "items": schemaRef("ProviderHealthRankingItem")}, "degraded": providerHealthArray,
				"alerts":   map[string]any{"type": "array", "items": schemaRef("ProviderHealthAlert")},
				"trend":    map[string]any{"type": "array", "items": schemaRef("ProviderHealthTrendBucket")},
				"breakers": schemaRef("RoutingBreakerSummary"),
			},
		},
	}
}

// handleOpenAPISpec serves the generated OpenAPI 3.0 document. Public (no auth) so the docs
// are reachable; it describes the surface, not secrets.
// GET /openapi.json
func (s *Server) handleOpenAPISpec(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(buildOpenAPISpec())
}

// handleSwaggerUI serves the self-contained API explorer. It has no CDN/font/script
// dependency, so the documented control plane remains usable in air-gapped deployments.
// GET /swagger
func (s *Server) handleSwaggerUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	nonce, err := randomURLSafe(24)
	if err != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "secure CSP nonce generation failed", "server_error", "entropy_unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; script-src 'nonce-"+nonce+"'; style-src-elem 'nonce-"+nonce+"'; style-src-attr 'unsafe-inline'; connect-src 'self'; img-src 'self' data:")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	page := strings.ReplaceAll(swaggerOfflineHTML, "{{NONCE}}", nonce)
	_, _ = w.Write([]byte(page))
}

// swaggerOfflineHTML is a fully self-contained API explorer (no external CSS/JS/fonts) that
// fetches /openapi.json and renders operations grouped by tag — for air-gapped networks.
const swaggerOfflineHTML = `<!DOCTYPE html>
<html lang="ko">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>AI Gateway API — 오프라인 탐색기</title>
  <style nonce="{{NONCE}}">
    :root{--bg:#0f1115;--card:#171a21;--line:#262b36;--muted:#8b94a7;--fg:#e6e9ef;--accent:#6ea8fe}
    body{margin:0;background:var(--bg);color:var(--fg);font:14px/1.5 system-ui,-apple-system,Segoe UI,Roboto,sans-serif}
    header{padding:14px 20px;border-bottom:1px solid var(--line)}
    header h1{font-size:17px;margin:0}
    header .sub{color:var(--muted);font-size:12px;margin-top:4px}
    #q{width:100%;max-width:480px;margin-top:8px;padding:7px 10px;border:1px solid var(--line);border-radius:8px;background:var(--card);color:var(--fg)}
    main{padding:16px 20px;max-width:1000px}
    .tag{margin:18px 0 6px;font-size:13px;font-weight:800;color:var(--accent);text-transform:uppercase;letter-spacing:.04em}
    .op{border:1px solid var(--line);border-radius:8px;margin:6px 0;background:var(--card);overflow:hidden}
    .op>summary{cursor:pointer;padding:8px 12px;display:flex;gap:10px;align-items:center;list-style:none}
    .op>summary::-webkit-details-marker{display:none}
    .m{font-weight:800;font-size:11px;padding:2px 8px;border-radius:6px;min-width:48px;text-align:center}
    .m.get{background:#163d2b;color:#7ee2a8}.m.post{background:#15314f;color:#7fb8ff}.m.put{background:#4a3a14;color:#ffd27f}
    .m.delete{background:#4a1d1d;color:#ff9b9b}.m.patch{background:#3a2747;color:#d6a8ff}
    .path{font-family:ui-monospace,Consolas,monospace;font-size:13px}
    .sum{color:var(--muted);margin-left:auto;font-size:12px}
    .body{padding:6px 14px 12px;border-top:1px solid var(--line);font-size:13px}
    table{border-collapse:collapse;width:100%;margin-top:6px}
    th,td{text-align:left;padding:4px 8px;border-bottom:1px solid var(--line);font-size:12px;vertical-align:top}
    th{color:var(--muted);font-weight:600}
    .req{color:#ff9b9b;font-size:10px}
    .err{color:#ff9b9b;padding:20px}
  </style>
</head>
<body>
  <header>
    <h1>AI Gateway API — 오프라인 탐색기</h1>
    <div class="sub">외부 자산 없이 동작합니다. <a href="/openapi.json" style="color:var(--accent)">/openapi.json</a> 원본</div>
    <input id="q" placeholder="경로/요약 필터…">
  </header>
  <main id="out"><div class="muted">불러오는 중…</div></main>
  <script nonce="{{NONCE}}">
    var METHODS = ['get','post','put','delete','patch','options','head'];
    function esc(s){return String(s==null?'':s).replace(/[&<>"]/g,function(c){return {'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c];});}
    function paramRows(params){
      if(!params||!params.length) return '';
      var rows = params.map(function(p){
        var t = (p.schema&&p.schema.type)||p.type||'';
        return '<tr><td>'+esc(p.name)+(p.required?' <span class="req">*</span>':'')+'</td><td>'+esc(p.in||'')+'</td><td>'+esc(t)+'</td><td>'+esc(p.description||'')+'</td></tr>';
      }).join('');
      return '<table><thead><tr><th>파라미터</th><th>위치</th><th>타입</th><th>설명</th></tr></thead><tbody>'+rows+'</tbody></table>';
    }
    function render(spec){
      var out = document.getElementById('out');
      var paths = spec.paths||{};
      var byTag = {};
      Object.keys(paths).sort().forEach(function(p){
        METHODS.forEach(function(m){
          var op = paths[p][m];
          if(!op) return;
          var tag = (op.tags&&op.tags[0])||'기타';
          (byTag[tag]=byTag[tag]||[]).push({path:p,method:m,op:op});
        });
      });
      var html = '';
      Object.keys(byTag).sort().forEach(function(tag){
        html += '<div class="tag">'+esc(tag)+' <span class="muted">('+byTag[tag].length+')</span></div>';
        byTag[tag].forEach(function(e){
          var resp = Object.keys(e.op.responses||{}).join(', ');
          html += '<details class="op" data-f="'+esc((e.path+' '+(e.op.summary||'')).toLowerCase())+'">'+
            '<summary><span class="m '+e.method+'">'+e.method.toUpperCase()+'</span>'+
            '<span class="path">'+esc(e.path)+'</span><span class="sum">'+esc(e.op.summary||'')+'</span></summary>'+
            '<div class="body">'+
              (e.op.description?'<div>'+esc(e.op.description)+'</div>':'')+
              paramRows(e.op.parameters)+
              (resp?'<div class="muted" style="margin-top:6px">응답: '+esc(resp)+'</div>':'')+
            '</div></details>';
        });
      });
      out.innerHTML = html || '<div class="muted">엔드포인트가 없습니다.</div>';
      document.getElementById('q').addEventListener('input', function(ev){
        var q = ev.target.value.toLowerCase();
        document.querySelectorAll('.op').forEach(function(el){ el.style.display = el.getAttribute('data-f').indexOf(q)>=0 ? '' : 'none'; });
      });
    }
    fetch('/openapi.json').then(function(r){return r.json();}).then(render).catch(function(e){
      document.getElementById('out').innerHTML = '<div class="err">스펙을 불러오지 못했습니다: '+esc(e.message)+'</div>';
    });
  </script>
</body>
</html>`

// This opt-in query leaves existing API and Legacy callers unchanged. The React
// input/output monitor and XView send it by default; their include toggle sends false.
func modelCatalogExclusionParameter() map[string]any {
	return map[string]any{"name": "exclude_models", "in": "query", "required": false,
		"description": "When true, exclude exact /v1/models endpoints and models_aggregate/model_aggregate routing reasons before page/sample limits. Applies to the app projection of /admin/requests and XView snapshots, deltas and model aggregates. Omitted or false preserves all rows. Does not delete audit logs or change gateway metrics.",
		"schema":      map[string]any{"type": "boolean", "default": false}}
}
