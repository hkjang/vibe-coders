package proxy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"vibe-coders/internal/audit"
	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

// openTransientSQLDB opens a short-lived DB connection (for connection tests), applying the
// same driver normalization as the Text2SQL execute/twin DBs.
func openTransientSQLDB(dsn, driver string) (*sql.DB, string, error) {
	d := strings.ToLower(strings.TrimSpace(driver))
	if d == "postgres" || d == "postgresql" {
		d = "pgx"
	}
	if d == "" {
		d = "sqlite"
	}
	db, err := sql.Open(d, dsn)
	if err != nil {
		return nil, d, err
	}
	db.SetMaxOpenConns(2)
	return db, d, nil
}

// settingType describes how a setting's string value is parsed/validated.
type settingType string

const (
	stString   settingType = "string"
	stInt      settingType = "int"
	stBool     settingType = "bool"
	stFloat    settingType = "float"
	stDuration settingType = "duration"
	stCSV      settingType = "csv"
)

var errSettingReloadPending = errors.New("runtime setting reload pending")

type settingWriteInput struct {
	Key             string `json:"key"`
	Value           string `json:"value"`
	ExpectedVersion *int   `json:"expected_version,omitempty"`
}

// settingDef is a registry entry: the env/default source, type, category, and whether the
// value is a secret (encrypted at rest, masked in responses). validate is optional.
// ReadOnly=true entries are shown in the UI as view-only (no save/revert) and reject PUT via API.
type settingDef struct {
	Key      string
	Category string
	Type     settingType
	Secret   bool
	Restart  bool // changing this requires a worker restart / connection swap (informational)
	ReadOnly bool // env-only: shown for visibility but cannot be changed via admin settings
	envValue func(cfg config.Config) string
	validate func(string) error
}

// settingRegistry is the ordered set of admin-manageable settings. First slice: ClickHouse
// and Text2SQL (the spec's 1차 범위).
var settingRegistry = buildSettingRegistry()

func buildSettingRegistry() []settingDef {
	posInt := func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return fmt.Errorf("must be a non-negative integer")
		}
		return nil
	}
	rate01 := func(v string) error {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 || f > 1 {
			return fmt.Errorf("must be between 0 and 1")
		}
		return nil
	}
	nonNegFloat := func(v string) error {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 {
			return fmt.Errorf("must be a non-negative number")
		}
		return nil
	}
	posFloat := func(v string) error {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 {
			return fmt.Errorf("must be a positive number")
		}
		return nil
	}
	dur := func(v string) error {
		if _, err := time.ParseDuration(v); err != nil {
			return fmt.Errorf("must be a duration (e.g. 15s, 1h)")
		}
		return nil
	}
	chIdent := func(v string) error {
		if !validCHIdentifier(v) {
			return fmt.Errorf("must be a valid ClickHouse identifier (letters, digits, underscore, optional db.table)")
		}
		return nil
	}
	registry := []settingDef{
		// ---- ClickHouse ----
		{Key: "clickhouse.url", Category: "clickhouse", Type: stString, Restart: true, envValue: func(c config.Config) string { return c.ClickHouse.URL }},
		{Key: "clickhouse.database", Category: "clickhouse", Type: stString, validate: chIdent, envValue: func(c config.Config) string { return c.ClickHouse.Database }},
		{Key: "clickhouse.table", Category: "clickhouse", Type: stString, validate: chIdent, envValue: func(c config.Config) string { return c.ClickHouse.Table }},
		{Key: "clickhouse.user", Category: "clickhouse", Type: stString, envValue: func(c config.Config) string { return c.ClickHouse.User }},
		{Key: "clickhouse.password", Category: "clickhouse", Type: stString, Secret: true, envValue: func(c config.Config) string { return c.ClickHouse.Password }},
		{Key: "clickhouse.sink_interval", Category: "clickhouse", Type: stDuration, Restart: true, validate: dur, envValue: func(c config.Config) string { return c.ClickHouse.SinkInterval.String() }},
		{Key: "clickhouse.sink_days", Category: "clickhouse", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.ClickHouse.SinkDays) }},
		{Key: "clickhouse.text2sql_fact_table", Category: "clickhouse", Type: stString, validate: chIdent, envValue: func(c config.Config) string { return c.ClickHouse.Text2SQLFactTable }},
		{Key: "clickhouse.request_fact_table", Category: "clickhouse", Type: stString, validate: chIdent, envValue: func(c config.Config) string { return c.ClickHouse.RequestFactTable }},
		{Key: "clickhouse.tool_fact_table", Category: "clickhouse", Type: stString, validate: chIdent, envValue: func(c config.Config) string { return c.ClickHouse.ToolFactTable }},
		{Key: "clickhouse.routing_fact_table", Category: "clickhouse", Type: stString, validate: chIdent, envValue: func(c config.Config) string { return c.ClickHouse.RoutingFactTable }},
		{Key: "clickhouse.eval_fact_table", Category: "clickhouse", Type: stString, validate: chIdent, envValue: func(c config.Config) string { return c.ClickHouse.EvalFactTable }},
		{Key: "clickhouse.feedback_fact_table", Category: "clickhouse", Type: stString, validate: chIdent, envValue: func(c config.Config) string { return c.ClickHouse.FeedbackFactTable }},
		{Key: "clickhouse.policy_fact_table", Category: "clickhouse", Type: stString, validate: chIdent, envValue: func(c config.Config) string { return c.ClickHouse.PolicyFactTable }},
		{Key: "clickhouse.skill_fact_table", Category: "clickhouse", Type: stString, validate: chIdent, envValue: func(c config.Config) string { return c.ClickHouse.SkillFactTable }},
		{Key: "clickhouse.batch_size", Category: "clickhouse", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.ClickHouse.BatchSize) }},
		{Key: "clickhouse.flush_interval", Category: "clickhouse", Type: stDuration, validate: dur, envValue: func(c config.Config) string { return c.ClickHouse.FlushInterval.String() }},

		// ---- Text2SQL ----
		{Key: "text2sql.enabled", Category: "text2sql", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Text2SQL.Enabled) }},
		{Key: "text2sql.preview_model", Category: "text2sql.models", Type: stString, envValue: func(c config.Config) string { return c.Text2SQL.PreviewModel }},
		{Key: "text2sql.execute_model", Category: "text2sql.models", Type: stString, envValue: func(c config.Config) string { return c.Text2SQL.ExecuteModel }},
		{Key: "text2sql.accurate_model", Category: "text2sql.models", Type: stString, envValue: func(c config.Config) string { return c.Text2SQL.AccurateModel }},
		{Key: "text2sql.local_model", Category: "text2sql.models", Type: stString, envValue: func(c config.Config) string { return c.Text2SQL.LocalModel }},
		{Key: "text2sql.summary_model", Category: "text2sql.models", Type: stString, envValue: func(c config.Config) string { return c.Text2SQL.SummaryModel }},
		{Key: "text2sql.dialect", Category: "text2sql", Type: stString, envValue: func(c config.Config) string { return c.Text2SQL.Dialect }},
		{Key: "text2sql.default_limit", Category: "text2sql.safety", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Text2SQL.DefaultLimit) }},
		{Key: "text2sql.max_limit", Category: "text2sql.safety", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Text2SQL.MaxLimit) }},
		{Key: "text2sql.max_explain_cost", Category: "text2sql.safety", Type: stFloat, envValue: func(c config.Config) string { return strconv.FormatFloat(c.Text2SQL.MaxExplainCost, 'f', -1, 64) }},
		{Key: "text2sql.mask_results", Category: "text2sql.safety", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Text2SQL.MaskResults) }},
		{Key: "text2sql.exec_driver", Category: "text2sql", Type: stString, Restart: true, envValue: func(c config.Config) string { return c.Text2SQL.ExecDriver }},
		{Key: "text2sql.exec_dsn", Category: "text2sql", Type: stString, Secret: true, Restart: true, envValue: func(c config.Config) string { return c.Text2SQL.ExecDSN }},
		{Key: "text2sql.cache_enabled", Category: "text2sql", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Text2SQL.CacheEnabled) }},
		{Key: "text2sql.cache_ttl", Category: "text2sql", Type: stDuration, validate: dur, envValue: func(c config.Config) string { return c.Text2SQL.CacheTTL.String() }},
		{Key: "text2sql.clarify_enabled", Category: "text2sql", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Text2SQL.ClarifyEnabled) }},
		{Key: "text2sql.require_date_filter", Category: "text2sql", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Text2SQL.RequireDateFilter) }},
		{Key: "text2sql.statement_timeout", Category: "text2sql.safety", Type: stDuration, validate: dur, envValue: func(c config.Config) string { return c.Text2SQL.StatementTimeout.String() }},
		{Key: "text2sql.work_mem", Category: "text2sql.safety", Type: stString, envValue: func(c config.Config) string { return c.Text2SQL.WorkMem }},
		{Key: "text2sql.shadow_models", Category: "text2sql.eval", Type: stCSV, envValue: func(c config.Config) string { return strings.Join(c.Text2SQL.ShadowModels, ",") }},
		{Key: "text2sql.shadow_sample_rate", Category: "text2sql.eval", Type: stFloat, validate: rate01, envValue: func(c config.Config) string { return strconv.FormatFloat(c.Text2SQL.ShadowSampleRate, 'f', -1, 64) }},
		{Key: "text2sql.replay_bundles", Category: "text2sql", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Text2SQL.ReplayBundles) }},
		{Key: "text2sql.daily_risk_limit", Category: "text2sql.safety", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Text2SQL.DailyRiskLimit) }},
		{Key: "text2sql.daily_risk_warn", Category: "text2sql.safety", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Text2SQL.DailyRiskWarn) }},
		{Key: "text2sql.twin_driver", Category: "text2sql", Type: stString, Restart: true, envValue: func(c config.Config) string { return c.Text2SQL.TwinDriver }},
		{Key: "text2sql.twin_dsn", Category: "text2sql", Type: stString, Secret: true, Restart: true, envValue: func(c config.Config) string { return c.Text2SQL.TwinDSN }},

		// ---- Carbon (Prompt Carbon Score coefficients) ----
		{Key: "carbon.wh_per_1k_tokens", Category: "carbon", Type: stFloat, validate: nonNegFloat, envValue: func(c config.Config) string { return strconv.FormatFloat(c.Carbon.WhPer1KTokens, 'f', -1, 64) }},
		{Key: "carbon.pue", Category: "carbon", Type: stFloat, validate: nonNegFloat, envValue: func(c config.Config) string { return strconv.FormatFloat(c.Carbon.PUE, 'f', -1, 64) }},
		{Key: "carbon.grid_intensity_g", Category: "carbon", Type: stFloat, validate: nonNegFloat, envValue: func(c config.Config) string { return strconv.FormatFloat(c.Carbon.GridIntensityG, 'f', -1, 64) }},

		// ---- Insurance (AI request SLA) ----
		{Key: "insurance.sla_target", Category: "insurance", Type: stFloat, validate: rate01, envValue: func(c config.Config) string { return strconv.FormatFloat(c.Insurance.SLATarget, 'f', -1, 64) }},
		{Key: "insurance.fast_burn", Category: "insurance", Type: stFloat, validate: posFloat, envValue: func(c config.Config) string { return strconv.FormatFloat(c.Insurance.FastBurnThreshold, 'f', -1, 64) }},
		{Key: "insurance.slow_burn", Category: "insurance", Type: stFloat, validate: posFloat, envValue: func(c config.Config) string { return strconv.FormatFloat(c.Insurance.SlowBurnThreshold, 'f', -1, 64) }},

		// ---- Cache ----
		// Upstream resilience knobs. These are incident-response controls — the moment
		// you need to change a breaker threshold or turn off balancing is during an
		// outage, which is the worst time to require a redeploy. Connection details
		// (base URL, api key, provider name) stay bootstrap-only on purpose.
		{Key: "quota.reservations_enabled", Category: "quota", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Quota.ReservationsEnabled) }},
		{Key: "upstream.breaker_enabled", Category: "upstream", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Upstream.BreakerEnabled) }},
		{Key: "upstream.breaker_threshold", Category: "upstream", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Upstream.BreakerThreshold) }},
		{Key: "upstream.breaker_cooldown", Category: "upstream", Type: stDuration, validate: dur, envValue: func(c config.Config) string { return c.Upstream.BreakerCooldown.String() }},
		{Key: "upstream.failover_budget", Category: "upstream", Type: stDuration, validate: dur, envValue: func(c config.Config) string { return c.Upstream.FailoverBudget.String() }},
		{Key: "upstream.health_demote_threshold", Category: "upstream", Type: stInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Upstream.HealthDemoteThreshold) }},
		{Key: "upstream.load_balance", Category: "upstream", Type: stString, envValue: func(c config.Config) string { return c.Upstream.LoadBalance }},
		{Key: "upstream.sticky_sessions", Category: "upstream", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Upstream.StickySessions) }},
		{Key: "upstream.sticky_ttl", Category: "upstream", Type: stDuration, validate: dur, envValue: func(c config.Config) string { return c.Upstream.StickyTTL.String() }},
		{Key: "cache.embedding_enabled", Category: "cache", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Cache.EmbeddingEnabled) }},
		{Key: "cache.embedding_ttl", Category: "cache", Type: stDuration, validate: dur, envValue: func(c config.Config) string { return c.Cache.EmbeddingTTL.String() }},
		{Key: "cache.embedding_max_bytes", Category: "cache", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Cache.EmbeddingMaxBytes) }},
		{Key: "cache.chat_enabled", Category: "cache", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Cache.ChatEnabled) }},
		{Key: "cache.chat_ttl", Category: "cache", Type: stDuration, validate: dur, envValue: func(c config.Config) string { return c.Cache.ChatTTL.String() }},
		{Key: "cache.chat_scope", Category: "cache", Type: stString, envValue: func(c config.Config) string { return c.Cache.ChatScope }},
		{Key: "cache.embedding_scope", Category: "cache", Type: stString, envValue: func(c config.Config) string { return c.Cache.EmbeddingScope }},
		{Key: "cache.chat_semantic_enabled", Category: "cache", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Cache.ChatSemanticEnabled) }},
		{Key: "cache.chat_semantic_model", Category: "cache", Type: stString, envValue: func(c config.Config) string { return c.Cache.ChatSemanticModel }},
		{Key: "cache.chat_semantic_threshold", Category: "cache", Type: stFloat, validate: rate01, envValue: func(c config.Config) string { return strconv.FormatFloat(c.Cache.ChatSemanticThreshold, 'f', -1, 64) }},
		{Key: "cache.chat_semantic_max_candidates", Category: "cache", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Cache.ChatSemanticMaxCandidates) }},
		{Key: "cache.chat_semantic_multiturn", Category: "cache", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Cache.ChatSemanticMultiTurn) }},
		{Key: "cache.embedding_provider", Category: "cache", Type: stString, envValue: func(c config.Config) string { return c.Cache.EmbeddingProvider }},
		{Key: "cache.embedding_base_url", Category: "cache", Type: stString, envValue: func(c config.Config) string { return c.Cache.EmbeddingBaseURL }},
		{Key: "cache.embedding_api_key", Category: "cache", Type: stString, Secret: true, envValue: func(c config.Config) string { return c.Cache.EmbeddingAPIKey }},

		// ---- Retention ----
		{Key: "retention.request_days", Category: "retention", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Retention.RequestDays) }},
		{Key: "retention.prompt_days", Category: "retention", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Retention.PromptDays) }},
		{Key: "retention.response_days", Category: "retention", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Retention.ResponseDays) }},
		{Key: "retention.text2sql_replay_days", Category: "retention", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Retention.Text2SQLReplayDays) }},
		{Key: "retention.domain_example_days", Category: "retention", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Retention.DomainExampleDays) }},
		{Key: "retention.interval", Category: "retention", Type: stDuration, Restart: true, validate: dur, envValue: func(c config.Config) string { return c.Retention.Interval.String() }},

		// ---- Pricing ----
		{Key: "pricing.fallback_model", Category: "pricing", Type: stString, envValue: func(c config.Config) string { return c.PricingConf.FallbackModel }},
		{Key: "pricing.usd_krw", Category: "pricing", Type: stFloat, validate: posFloat, envValue: func(c config.Config) string { return strconv.FormatFloat(c.PricingConf.USDToKRW, 'f', -1, 64) }},

		// ---- Skills (policy enforcement) ----
		{Key: "skills.enforcement", Category: "skills", Type: stString, validate: skillEnforceMode, envValue: func(c config.Config) string { return c.Skills.Enforcement }},

		// ---- MCP (discovery / grounding agentic loop) ----
		{Key: "mcp.agentic_model", Category: "mcp", Type: stString, envValue: func(c config.Config) string { return c.MCP.AgenticModel }},
		{Key: "mcp.max_agent_steps", Category: "mcp", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.MCP.MaxAgentSteps) }},
		{Key: "mcp.max_tokens", Category: "mcp", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.MCP.MaxTokens) }},
		{Key: "mcp.force_tool_first", Category: "mcp", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.MCP.ForceToolFirst) }},
		{Key: "mcp.max_tools", Category: "mcp", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.MCP.MaxTools) }},

		// ---- Limits (request guardrails) ----
		{Key: "limits.max_output_tokens", Category: "limits", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Limits.MaxOutputTokens) }},
		{Key: "limits.max_request_bytes", Category: "limits", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Limits.MaxRequestBytes) }},
		{Key: "limits.max_messages", Category: "limits", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Limits.MaxMessages) }},
		{Key: "limits.key_rpm", Category: "limits", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Limits.KeyRPM) }},
		{Key: "limits.key_tpm", Category: "limits", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Limits.KeyTPM) }},

		// ---- Logging (runtime-adjustable capture flags) ----
		{Key: "logging.response_text", Category: "logging", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Logging.ResponseText) }},
		{Key: "logging.raw_prompts", Category: "logging", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Logging.RawPrompts) }},
		{Key: "logging.raw_bodies", Category: "logging", Type: stBool, envValue: func(c config.Config) string { return strconv.FormatBool(c.Logging.RawBodies) }},
		{Key: "logging.response_max_bytes", Category: "logging", Type: stInt, validate: posInt, envValue: func(c config.Config) string { return strconv.Itoa(c.Logging.ResponseMaxBytes) }},

		// ---- Next Admin UI (/app) ----
		{Key: appUIEnabledKey, Category: "ui.app", Type: stBool, envValue: func(config.Config) string { return appUIEnv("UI_APP_ENABLED", "true") }},
		{Key: appUIDefaultEntryKey, Category: "ui.app", Type: stString, validate: validateAppUIPath, envValue: func(config.Config) string { return appUIEnv("UI_APP_DEFAULT_ENTRY", "/app/overview") }},
		{Key: appUILegacyFallbackKey, Category: "ui.app", Type: stBool, envValue: func(config.Config) string { return appUIEnv("UI_APP_LEGACY_FALLBACK", "true") }},
		{Key: appUILegacyEntryKey, Category: "ui.app", Type: stBool, envValue: func(config.Config) string { return appUIEnv("UI_APP_LEGACY_ENTRY_LINK", "false") }},
		{Key: appUIFeedbackEnabledKey, Category: "ui.app", Type: stBool, envValue: func(config.Config) string { return appUIEnv("UI_APP_FEEDBACK_ENABLED", "false") }},
		{Key: appUITelemetryEnabledKey, Category: "ui.app", Type: stBool, envValue: func(config.Config) string { return appUIEnv("UI_APP_TELEMETRY_ENABLED", "false") }},

		// Authentication is fixed at startup. Expose only non-secret state; writes
		// still use the deployment environment and require a process restart.
		{Key: "env.auth_enabled", Category: "env.auth", Type: stBool, ReadOnly: true, Restart: true, envValue: func(c config.Config) string { return strconv.FormatBool(c.Auth.Enabled) }},
		{Key: "env.auth_access_token_ttl", Category: "env.auth", Type: stDuration, ReadOnly: true, Restart: true, envValue: func(c config.Config) string { return c.Auth.AccessTokenTTL.String() }},
		{Key: "env.auth_refresh_token_ttl", Category: "env.auth", Type: stDuration, ReadOnly: true, Restart: true, envValue: func(c config.Config) string { return c.Auth.RefreshTokenTTL.String() }},
		{Key: "env.auth_jwt_configured", Category: "env.auth", Type: stBool, ReadOnly: true, Restart: true, envValue: func(c config.Config) string { return strconv.FormatBool(c.Auth.JWTSecret != "") }},
		{Key: "env.self_service_keys_enabled", Category: "env.auth", Type: stBool, ReadOnly: true, Restart: true, envValue: func(c config.Config) string { return strconv.FormatBool(c.Auth.SelfServiceKeys) }},

		// ---- Env (read-only view of startup environment variables) ----
		{Key: "env.upstream_base_url", Category: "env", Type: stString, ReadOnly: true, envValue: func(c config.Config) string { return c.Upstream.BaseURL }},
		{Key: "env.upstream_provider", Category: "env", Type: stString, ReadOnly: true, envValue: func(c config.Config) string { return c.Upstream.Provider }},
		{Key: "env.upstream_default_model", Category: "env", Type: stString, ReadOnly: true, envValue: func(c config.Config) string { return c.Upstream.DefaultModel }},
		{Key: "env.upstream_api_key", Category: "env", Type: stString, Secret: true, ReadOnly: true, envValue: func(c config.Config) string { return c.Upstream.APIKey }},
		{Key: "env.listen_addr", Category: "env", Type: stString, ReadOnly: true, envValue: func(c config.Config) string { return c.ListenAddr }},
		{Key: "env.log_queue_size", Category: "env", Type: stInt, ReadOnly: true, envValue: func(c config.Config) string { return strconv.Itoa(c.Logging.QueueSize) }},
		{Key: "env.log_fallback_path", Category: "env", Type: stString, ReadOnly: true, envValue: func(c config.Config) string { return c.Logging.FallbackPath }},
		{Key: "env.settings_reload_interval", Category: "env", Type: stString, ReadOnly: true, envValue: func(c config.Config) string { return c.RuntimeReloadInterval.String() }},

		// ---- SSO / Keycloak (SSO_KEYCLOAK_*; read-only view — edit via the SSO 설정 screen,
		// which stores a DB override with the client secret encrypted at rest) ----
		{Key: "env.sso_keycloak_enabled", Category: "env.sso", Type: stBool, ReadOnly: true, envValue: func(c config.Config) string { return strconv.FormatBool(c.Keycloak.Enabled) }},
		{Key: "env.sso_keycloak_issuer_url", Category: "env.sso", Type: stString, ReadOnly: true, envValue: func(c config.Config) string { return c.Keycloak.IssuerURL }},
		{Key: "env.sso_keycloak_client_id", Category: "env.sso", Type: stString, ReadOnly: true, envValue: func(c config.Config) string { return c.Keycloak.ClientID }},
		{Key: "env.sso_keycloak_client_secret", Category: "env.sso", Type: stString, Secret: true, ReadOnly: true, envValue: func(c config.Config) string { return c.Keycloak.ClientSecret }},
		{Key: "env.sso_keycloak_redirect_uri", Category: "env.sso", Type: stString, ReadOnly: true, envValue: func(c config.Config) string { return c.Keycloak.RedirectURI }},
		{Key: "env.sso_keycloak_scopes", Category: "env.sso", Type: stCSV, ReadOnly: true, envValue: func(c config.Config) string { return strings.Join(c.Keycloak.Scopes, ",") }},
		{Key: "env.sso_keycloak_default_role", Category: "env.sso", Type: stString, ReadOnly: true, envValue: func(c config.Config) string { return c.Keycloak.DefaultRole }},
		{Key: "env.sso_keycloak_role_claim", Category: "env.sso", Type: stString, ReadOnly: true, envValue: func(c config.Config) string { return c.Keycloak.RoleClaim }},
		{Key: "env.sso_keycloak_group_claim", Category: "env.sso", Type: stString, ReadOnly: true, envValue: func(c config.Config) string { return c.Keycloak.GroupClaim }},
		{Key: "env.sso_keycloak_allow_local_login", Category: "env.sso", Type: stBool, ReadOnly: true, envValue: func(c config.Config) string { return strconv.FormatBool(c.Keycloak.AllowLocalLogin) }},
		{Key: "env.sso_keycloak_auto_login", Category: "env.sso", Type: stBool, ReadOnly: true, envValue: func(c config.Config) string { return strconv.FormatBool(c.Keycloak.AutoLogin) }},
		{Key: "env.sso_keycloak_department_claim", Category: "env.sso", Type: stString, ReadOnly: true, envValue: func(c config.Config) string { return c.Keycloak.DepartmentClaim }},
		{Key: "env.sso_keycloak_department_create_teams", Category: "env.sso", Type: stBool, ReadOnly: true, envValue: func(c config.Config) string { return strconv.FormatBool(c.Keycloak.DepartmentCreateTeams) }},
		{Key: "env.sso_keycloak_trust_email", Category: "env.sso", Type: stBool, ReadOnly: true, envValue: func(c config.Config) string { return strconv.FormatBool(c.Keycloak.TrustEmail) }},
	}
	registry = append(registry, trackingSettingDefs()...)
	registry = append(registry, mcpOAuthSettingDefs()...)
	registry = append(registry, workIntelSettingDefs()...)
	return append(registry, appUIFeatureSettingDefs()...)
}

// skillEnforceMode validates the Skill enforcement mode setting.
func skillEnforceMode(v string) error {
	switch strings.TrimSpace(strings.ToLower(v)) {
	case "off", "warn", "enforce", "":
		return nil
	}
	return fmt.Errorf("must be one of off|warn|enforce")
}

// settingDescriptions maps each setting key to a short Korean help string shown under the key
// in the admin UI. Kept separate from the registry so the registry stays terse.
var settingDescriptions = map[string]string{
	"env.auth_enabled":              "계정 인증 사용 여부(AUTH_ENABLED). 이 파드가 시작할 때 읽은 값이며 변경 후 재시작해야 합니다. SSO 사용과 로컬 로그인 허용은 SSO 설정도 함께 확인하세요.",
	"env.auth_access_token_ttl":     "새 접근 토큰의 유효기간(AUTH_ACCESS_TOKEN_TTL). 예: 15m0s는 15분입니다. 변경 후 재시작해야 하며 이미 발급한 토큰의 만료시각을 바꾸지 않습니다.",
	"env.auth_refresh_token_ttl":    "갱신 토큰과 로그인 세션의 유효기간(AUTH_REFRESH_TOKEN_TTL). 예: 168h0m0s는 7일입니다. 변경 후 재시작해야 하며 기존 세션의 만료시각을 바꾸지 않습니다.",
	"env.auth_jwt_configured":       "JWT 서명 키의 설정 여부(AUTH_JWT_SECRET)만 표시합니다. 키 값은 반환하지 않습니다. 키 변경은 기존 로그인에 영향을 주므로 배포 환경에서 관리하세요.",
	"env.self_service_keys_enabled": "개인이 자신의 API 키를 관리할 수 있는지(SELF_SERVICE_KEYS_ENABLED). 키 권한은 사용자의 역할 범위로 제한됩니다. 변경 후 재시작해야 합니다.",
	// Next Admin UI
	appUIEnabledKey:          "React 기반 Next Admin Console(/app) 활성화. 비활성 시 Legacy Admin 안내 화면만 제공합니다.",
	appUIDefaultEntryKey:     "Next Admin Console의 기본 진입 경로. 외부 URL이 아닌 /app/ 내부 경로만 허용합니다.",
	appUILegacyFallbackKey:   "신규 화면에서 동일 기능의 Legacy Admin(/admin) 이동 링크 제공 여부.",
	appUILegacyEntryKey:      "기존 관리자(/admin)에 새 콘솔 열기 링크 표시. 기본 비활성화이며 /app이 활성화된 경우에만 표시합니다.",
	appUIFeedbackEnabledKey:  "신규 UI의 사용자 피드백 진입점 활성화 여부.",
	appUITelemetryEnabledKey: "민감 원문을 제외한 신규 UI 사용성 텔레메트리 활성화 여부.",
	// ClickHouse
	"clickhouse.url":                 "ClickHouse HTTP 엔드포인트 URL. 비우면 DW 적재 비활성. 변경 시 sink 워커 재시작.",
	"clickhouse.database":            "적재 대상 데이터베이스 이름.",
	"clickhouse.table":               "일별 rollup 적재 테이블 이름.",
	"clickhouse.user":                "ClickHouse 접속 계정.",
	"clickhouse.password":            "ClickHouse 접속 비밀번호. 암호화 저장·마스킹.",
	"clickhouse.sink_interval":       "자동 적재 주기(예: 1h). 변경 시 sink 워커 재시작.",
	"clickhouse.sink_days":           "적재 시 조회할 최근 일수(증분 watermark 기준 백필 범위).",
	"clickhouse.text2sql_fact_table": "Text2SQL 질의 단위 fact 테이블 이름. 지정 시 질의별 상세 적재(질문 원문 제외).",
	"clickhouse.request_fact_table":  "요청 단위 fact 테이블 이름(예: ai_request_fact). 지정 시 모든 요청을 1행씩 비동기 배치 적재(프롬프트 원문 제외, IP는 해시).",
	"clickhouse.tool_fact_table":     "도구/MCP 호출 fact 테이블 이름(예: ai_tool_fact). 지정 시 호출 1건당 1행 적재(server/tool/source/error/arg_hash).",
	"clickhouse.routing_fact_table":  "라우팅 결정 fact 테이블 이름(예: ai_routing_fact). 요청당 1행(요청/선택 모델·complexity·risk·health·fallback).",
	"clickhouse.eval_fact_table":     "LLM 평가 fact 테이블 이름(예: ai_eval_fact). 평가 1건당 1행(name/category/score/passed).",
	"clickhouse.feedback_fact_table": "사람 피드백 fact 테이블 이름(예: ai_feedback_fact). 피드백 1건당 1행(rating/label/source/created_by). 직접 best-effort 적재.",
	"clickhouse.policy_fact_table":   "거버넌스 정책 결정 fact 테이블 이름(예: ai_policy_fact). 결정 1건당 1행(phase/policy/rule/decision/risk). best-effort 적재.",
	"clickhouse.skill_fact_table":    "Skill 실행 fact 테이블 이름(예: ai_skill_fact). Skill 실행 1건당 1행(skill/version/actor/model/status/cost/latency). best-effort 적재.",
	"clickhouse.batch_size":          "요청 fact 배치 적재 시 1회 INSERT 행 수(기본 200).",
	"clickhouse.flush_interval":      "요청 fact 큐가 배치 미달이어도 강제 flush하는 주기(예: 5s).",
	// Text2SQL
	"text2sql.enabled":             "Text2SQL 가상 모델(자연어→읽기전용 SQL) 기능 전체 on/off.",
	"text2sql.preview_model":       "preview(미실행 SQL 생성) 모드에 사용할 업스트림 모델.",
	"text2sql.execute_model":       "execute(실행 포함) 모드의 SQL 생성 모델.",
	"text2sql.accurate_model":      "정확도 우선 승격 시 사용할 모델(기본 모델 유효율 저하 시).",
	"text2sql.local_model":         "로컬/저비용 경로용 모델.",
	"text2sql.summary_model":       "결과 요약·자연어 설명 생성 모델.",
	"text2sql.dialect":             "생성 SQL 방언(예: PostgreSQL, MySQL).",
	"text2sql.default_limit":       "SQL에 자동 주입할 기본 LIMIT 행 수.",
	"text2sql.max_limit":           "허용 최대 LIMIT(초과 시 강제 축소). default_limit ≤ max_limit 이어야 함.",
	"text2sql.max_explain_cost":    "EXPLAIN 추정 비용 상한. 초과 시 위험 처리(차단/경고).",
	"text2sql.mask_results":        "실행 결과의 민감 컬럼 마스킹 여부.",
	"text2sql.exec_driver":         "실행 DB 드라이버(postgres/mysql/sqlite). 변경 시 커넥션 재오픈.",
	"text2sql.exec_dsn":            "실행 DB 접속 DSN. read-only 계정 권장. 암호화 저장·마스킹, 변경 시 재오픈.",
	"text2sql.cache_enabled":       "preview 결과 캐시 사용 여부.",
	"text2sql.cache_ttl":           "preview 캐시 보존 시간(예: 10m).",
	"text2sql.clarify_enabled":     "모호한 질문에 재질문(clarification) 게이트 사용.",
	"text2sql.require_date_filter": "기간 필터가 없는 질문을 차단/재질문.",
	"text2sql.statement_timeout":   "실행 SQL의 statement timeout(예: 15s).",
	"text2sql.work_mem":            "실행 세션 work_mem(예: 64MB).",
	"text2sql.shadow_models":       "shadow 평가용 후보 모델(CSV). 비동기 재생성으로 라이브 KPI 비오염.",
	"text2sql.shadow_sample_rate":  "shadow 평가 샘플 비율(0~1).",
	"text2sql.replay_bundles":      "질의 사후 재현용 Replay Bundle 저장 on/off.",
	"text2sql.daily_risk_limit":    "API Key 일일 위험 요청 차단 한도(초과 시 SQL 생성 전 차단).",
	"text2sql.daily_risk_warn":     "일일 위험 요청 경고 임계값(차단 한도 미만 경고 구간).",
	"text2sql.twin_driver":         "Twin(마스킹·샘플) DB 드라이버. 변경 시 커넥션 재오픈.",
	"text2sql.twin_dsn":            "Twin DB DSN. 골든 결과 동등성 검증용. 암호화 저장·마스킹, 변경 시 재오픈.",
	// Carbon
	"carbon.wh_per_1k_tokens": "토큰 1K당 기본 전력(Wh). 탄소 점수 계산 계수.",
	"carbon.pue":              "데이터센터 PUE(전력 사용 효율). 전력 환산 배수.",
	"carbon.grid_intensity_g": "전력망 탄소 강도(gCO2e/kWh).",
	// Insurance
	"insurance.sla_target": "SLA 목표 성공률(0~1, 예: 0.99).",
	"insurance.fast_burn":  "fast burn 임계 배수(즉시 page 경보 기준).",
	"insurance.slow_burn":  "slow burn 임계 배수(ticket 경보 기준).",
	// Cache
	"cache.embedding_enabled": "임베딩 응답 캐시 on/off.",

	// Upstream (장애 대응)
	"upstream.breaker_enabled":         "차단기 on/off. 끄면 연속 실패한 provider도 계속 후보로 남습니다.",
	"upstream.breaker_threshold":       "연속 실패 몇 회에 provider를 차단할지. 낮추면 빨리 빼고, 높이면 잔실패를 견딥니다.",
	"upstream.breaker_cooldown":        "차단 유지 시간(예: 30s). 지나면 1건만 시험 전송(half-open)해 회복을 확인합니다.",
	"upstream.failover_budget":         "요청 1건이 폴백에 쓸 수 있는 총 시간(예: 20s). 0이면 무제한 — 재시도가 길어져 클라이언트가 먼저 끊길 수 있습니다.",
	"upstream.health_demote_threshold": "health 점수가 이 값 미만인 provider를 후보 뒤로 미룹니다(제외 아님). 0이면 강등 없음.",
	"upstream.load_balance":            "같은 모델을 여러 provider가 제공할 때 분배 방식: first(우선순위 1순위 고정) · round_robin · session_hash.",
	"upstream.sticky_sessions":         "세션 고정 on/off. 켜면 한 대화는 처음 붙은 provider로 계속 갑니다(vLLM prefix 캐시 적중률 유지).",
	"upstream.sticky_ttl":              "세션 고정 유지 시간(예: 30m). 이 시간 동안 요청이 없으면 고정이 풀립니다.",

	// Quota
	"quota.reservations_enabled":         "동시 요청의 예상 사용량을 예약해 쿼터에 합산합니다. 끄면 in-flight 요청이 서로 안 보여 한도를 넘길 수 있고, 켜면 쿼터 확인 비용이 늡니다.",
	"cache.embedding_ttl":                "임베딩 캐시 보존 시간.",
	"cache.embedding_max_bytes":          "임베딩 캐시 항목 최대 바이트.",
	"cache.chat_enabled":                 "chat 정확 캐시(temperature 0/seed 고정) on/off.",
	"cache.chat_ttl":                     "chat 캐시 보존 시간.",
	"cache.chat_scope":                   "chat 캐시를 누구와 공유할지: global(기본, 동일 프롬프트면 팀이 달라도 재사용) · team · api_key. ⚠️ global에서는 다른 팀이 저장한 응답이 X-Cache: HIT로 반환되고, HIT 자체가 누군가 이 질문을 이미 했다는 사실을 알려줍니다. 좁힐수록 적중률은 떨어집니다.",
	"cache.embedding_scope":              "임베딩 캐시 공유 범위: global(기본) · team · api_key. 임베딩은 (모델, 입력)의 순수 함수라 공유해도 남의 내용이 오지는 않지만, X-Cache: HIT 자체가 누군가 같은 텍스트를 이미 임베딩했다는 사실을 알려줍니다.",
	"cache.chat_semantic_enabled":        "의미(임베딩) 유사도 기반 chat 근사 캐시 on/off.",
	"cache.chat_semantic_model":          "시맨틱 캐시용 임베딩 모델.",
	"cache.chat_semantic_threshold":      "시맨틱 캐시 적중 코사인 유사도 임계값(0~1).",
	"cache.chat_semantic_max_candidates": "시맨틱 비교 후보 최대 개수.",
	"cache.chat_semantic_multiturn":      "멀티턴/툴 요청도 임베딩할지 여부. 기본 off(단발성 요청만) — 멀티턴은 적중률이 낮고 잘못 적중 위험이 있어 임베딩 호출을 생략.",
	"cache.embedding_provider":           "임베딩 호출에 강제할 프로바이더 이름. 비우면 기존 라우팅(모델 glob→기본 업스트림) 사용.",
	"cache.embedding_base_url":           "임베딩 전용 엔드포인트 base URL(예: 사내 임베딩 서버). 설정 시 {base_url}/v1/embeddings로 직접 호출. 비우면 프로바이더 라우팅 사용.",
	"cache.embedding_api_key":            "임베딩 base URL용 인증 키. 암호화 저장·마스킹. 비우면 기본 업스트림 키로 폴백(또는 무인증).",
	// Retention
	"retention.request_days":         "요청 로그 보존 일수.",
	"retention.prompt_days":          "프롬프트 본문 보존 일수.",
	"retention.response_days":        "응답 본문 보존 일수.",
	"retention.text2sql_replay_days": "Text2SQL Replay Bundle 보존 일수.",
	"retention.domain_example_days":  "라우팅 예시로 적립된 리닥션 프롬프트 텍스트의 보존 일수. 0이면 무기한 보관. 프롬프트 보존 기간과 별개입니다.",
	"retention.interval":             "보존 정리 워커 실행 주기(예: 6h). 변경 시 ticker 재생성.",
	// Pricing
	"pricing.fallback_model": "가격표에 매칭되지 않는 모델의 비용을 계산할 기준 모델(기본 qwen-plus). 해당 모델이 가격표에 있어야 적용, 없으면 0 처리.",
	"pricing.usd_krw":        "가격 카탈로그 시드 시 USD→KRW 환율(기본 1380). 변경 후 /admin/pricing/seed?overwrite=1로 재적용.",
	// Skills
	"skills.enforcement": "Skill 정책(allowed_models/allowed_tools) 적용 모드. off=비활성, warn=위반 시 헤더 경고만(기본), enforce=위반 시 요청 차단(403). 요청은 X-Vibe-Skill 헤더로 Skill을 지정해야 검사됨.",
	// MCP
	"mcp.agentic_model":    "vibe/grounded·vibe/research·vibe/all-mcp가 MCP 도구 선택/합성에 사용할 백킹 Chat 모델. 비워두면 auto-router가 정책 기반으로 선택. 설정하면 해당 모델을 provider 설정에서 해석해 사용.",
	"mcp.max_agent_steps":  "에이전틱 MCP 루프의 최대 LLM 턴 수(기본 8, 상한 16). 한 턴에 여러 도구를 호출할 수 있으며, 이 수를 넘으면 도구 없이 최종 답변을 강제 생성.",
	"mcp.max_tokens":       "에이전틱 MCP 루프의 턴당 completion 토큰 예산(기본 2048). 너무 작으면 도구 호출 인자 JSON이나 최종 답변이 잘려 간헐적 실패의 원인이 됨.",
	"mcp.force_tool_first": "true면 첫 턴에 MCP 도구를 최소 1회 호출하도록 강제(tool_choice=required)해 근거 기반 답변을 보장. false면 모델이 도구 사용 여부를 자유 판단(기본 true).",
	"mcp.max_tools":        "에이전틱 루프에서 모델에 노출할 MCP 도구 최대 개수(기본 32). vibe/all-mcp처럼 도구가 많으면 선택 정확도·토큰 비용이 나빠지므로 상위 랭크 후보의 도구만 노출.",
	// Limits
	"limits.max_output_tokens": "응답 최대 출력 토큰 상한(0=비활성). >0이면 chat 요청의 max_tokens/max_completion_tokens를 이 값으로 클램프(없으면 주입). 런어웨이 생성·비용 폭주 가드.",
	"limits.max_request_bytes": "chat 요청 본문 최대 바이트(0=비활성). 초과 시 413 payload_too_large로 거부. 비정상적으로 큰 프롬프트·남용 차단.",
	"limits.max_messages":      "chat 요청 messages 배열 최대 개수(0=비활성). 초과 시 400 too_many_messages로 거부. 컨텍스트 스터핑·과도한 멀티턴 누적 차단.",
	"limits.key_rpm":           "API 키 하나가 1분 동안 보낼 수 있는 요청 수(LIMITS_KEY_RPM, 0=제한 없음). 넘으면 429 rate_limit_exceeded와 Retry-After로 거부하고, 켜져 있는 동안 키로 인증된 /v1 모델 요청의 응답에 x-ratelimit-*-requests 헤더를 싣습니다(이때 업스트림의 x-ratelimit-* 헤더는 내려보내지 않습니다). 계수는 인스턴스 메모리의 60초 슬라이딩 윈도라 여러 인스턴스면 인스턴스별로 적용됩니다.",
	"limits.key_tpm":           "API 키 하나가 1분 동안 쓸 수 있는 토큰 수(LIMITS_KEY_TPM, 0=제한 없음). 요청을 받을 때 추정 입력 토큰으로 세고 응답이 끝나면 실제 총 토큰으로 보정합니다. 넘으면 429 rate_limit_exceeded와 Retry-After로 거부하고 x-ratelimit-*-tokens 헤더를 싣습니다. 인스턴스별 계수입니다.",
	// Logging
	"logging.response_text":      "AI 응답 본문 캡처 여부(LOG_RESPONSE_TEXT). true면 응답 텍스트를 개인정보·비밀값을 마스킹한 뒤 response_text_optional에 저장하고 입출력 모니터와 요청 상세에서 조회한다. 저장 공간 증가 주의.",
	"logging.raw_prompts":        "프롬프트 원문 캡처 여부(LOG_RAW_PROMPTS). true면 content_text(원문)도 별도 저장. false면 redacted_text(리덕션)만 보관.",
	"logging.raw_bodies":         "요청·응답 원시 바디 캡처 여부(LOG_RAW_BODIES). ⚠️ 켜면 프롬프트가 **마스킹 없이 그대로** 저장됩니다 — API 키·주민번호·카드번호가 본문에 있으면 평문으로 남고 retention 기간까지 유지됩니다. 재실행(replay)에는 원본 바이트가 필요하므로 마스킹할 수 없습니다. 디스크 암호화와 접근 제한을 먼저 확보하세요(docs/OPERATIONS.md). 저장 공간도 늘어납니다.",
	"logging.response_max_bytes": "응답 캡처 최대 바이트(LOG_RESPONSE_MAX_BYTES). 초과 분 잘림. 기본 1MB.",
	// Env (read-only)
	"env.upstream_base_url":        "업스트림 엔드포인트 URL(UPSTREAM_BASE_URL). 변경하려면 컨테이너 환경변수를 수정 후 재시작.",
	"env.upstream_provider":        "업스트림 프로바이더 이름(UPSTREAM_PROVIDER). 변경하려면 환경변수 수정 후 재시작.",
	"env.upstream_api_key":         "업스트림 API 키(UPSTREAM_API_KEY). 마스킹 표시. 변경하려면 환경변수 수정 후 재시작.",
	"env.listen_addr":              "게이트웨이 수신 주소/포트(PORT or LISTEN_ADDR). 변경하려면 환경변수 수정 후 재시작.",
	"env.log_queue_size":           "비동기 로그 큐 크기(LOG_QUEUE_SIZE). 변경하려면 환경변수 수정 후 재시작.",
	"env.log_fallback_path":        "로그 큐 오버플로 시 fallback NDJSON 파일 경로(LOG_FALLBACK_PATH).",
	"env.upstream_default_model":   "모델을 지정하지 않은 요청에 쓰이는 기본 모델(UPSTREAM_DEFAULT_MODEL). 변경하려면 환경변수 수정 후 재시작.",
	"env.settings_reload_interval": "각 파드가 런타임 설정을 DB에서 다시 읽는 주기(SETTINGS_RELOAD_INTERVAL). 다중 파드 반영 지연의 상한입니다.",
	// Env · SSO (read-only)
	"env.sso_keycloak_enabled":           "Keycloak SSO 사용 여부(KEYCLOAK_ENABLED). DB 기반 SSO 설정 화면이 이 값을 덮어쓸 수 있습니다.",
	"env.sso_keycloak_issuer_url":        "Keycloak realm issuer URL(KEYCLOAK_ISSUER_URL). OIDC discovery 기준점.",
	"env.sso_keycloak_client_id":         "이 게이트웨이에 발급된 Keycloak client id(KEYCLOAK_CLIENT_ID).",
	"env.sso_keycloak_client_secret":     "Keycloak client secret(KEYCLOAK_CLIENT_SECRET). 마스킹 표시.",
	"env.sso_keycloak_redirect_uri":      "로그인 후 돌아올 콜백 URI(KEYCLOAK_REDIRECT_URI). Keycloak 클라이언트에 등록된 값과 정확히 같아야 합니다.",
	"env.sso_keycloak_scopes":            "인가 요청에 포함할 OIDC scope 목록(KEYCLOAK_SCOPES).",
	"env.sso_keycloak_default_role":      "역할 클레임이 매핑되지 않은 신규 SSO 사용자에게 부여할 역할(KEYCLOAK_DEFAULT_ROLE).",
	"env.sso_keycloak_role_claim":        "역할을 읽어올 토큰 클레임 이름(KEYCLOAK_ROLE_CLAIM).",
	"env.sso_keycloak_group_claim":       "그룹/팀을 읽어올 토큰 클레임 이름(KEYCLOAK_GROUP_CLAIM).",
	"env.sso_keycloak_allow_local_login": "SSO와 함께 로컬 ID/PW 로그인도 허용할지(KEYCLOAK_ALLOW_LOCAL_LOGIN). 끄면 SSO 장애 시 관리자도 로그인할 수 없습니다.",
	"env.sso_keycloak_auto_login":        "Keycloak 세션이 살아 있으면 /app 콘솔이 로그인 화면 없이 조용히 로그인할지(SSO_KEYCLOAK_AUTO_LOGIN, prompt=none). 기본 꺼짐. DB 기반 SSO 설정 화면이 이 값을 덮어쓸 수 있습니다.",

	// Env · SSO department sync (read-only)
	"env.sso_keycloak_department_claim":        "사용자의 부서를 읽을 토큰 클레임(SSO_KEYCLOAK_DEPARTMENT_CLAIM, 기본 department). attributes.department 처럼 점으로 중첩 경로도 지정할 수 있고, 비워 두면 부서 동기화를 끕니다. 값이 있으면 로그인할 때마다 그 부서와 같은 이름의 팀으로 사용자의 팀을 덮어씁니다(그룹 클레임·관리자 지정보다 우선). Keycloak 클라이언트에 User Attribute 매퍼가 있어야 토큰에 들어갑니다. DB 기반 SSO 설정 화면이 이 값을 덮어쓸 수 있습니다.",
	"env.sso_keycloak_trust_email":             "이메일 인증 여부(email_verified)와 상관없이 Keycloak 이메일을 계정 이메일로 쓸지(SSO_KEYCLOAK_TRUST_EMAIL, 기본 꺼짐). 사내 디렉터리(LDAP·AD)에서 오는 주소처럼 관리되는 이메일일 때만 켜세요. 켜면 같은 이메일의 일반 SSO 계정 연결에도 쓰이며, 로컬 비밀번호·관리자 계정은 여전히 연결하지 않습니다. DB 기반 SSO 설정 화면이 이 값을 덮어쓸 수 있습니다.",
	"env.sso_keycloak_department_create_teams": "부서와 일치하는 팀이 없을 때 그 이름으로 팀을 만들지(SSO_KEYCLOAK_DEPARTMENT_CREATE_TEAMS, 기본 켜짐). 끄면 팀을 바꾸지 않고 sso_department_unmatched 감사 이벤트만 남깁니다. DB 기반 SSO 설정 화면이 이 값을 덮어쓸 수 있습니다.",
}

// t2sConf returns the effective Text2SQL config (admin-settings overlay over env/default).
func (s *Server) t2sConf() config.Text2SQLConfig {
	if p := s.t2sRuntime.Load(); p != nil {
		return *p
	}
	return s.cfg.Text2SQL
}

// chConf returns the effective ClickHouse config (admin-settings overlay over env/default).
func (s *Server) chConf() config.ClickHouseConfig {
	if p := s.chRuntime.Load(); p != nil {
		return *p
	}
	return s.cfg.ClickHouse
}

// carbonConf returns the effective Carbon config (admin-settings overlay over env/default).
func (s *Server) carbonConf() config.CarbonConfig {
	if p := s.carbonRuntime.Load(); p != nil {
		return *p
	}
	return s.cfg.Carbon
}

// insuranceConf returns the effective Insurance config (admin-settings overlay over env/default).
func (s *Server) insuranceConf() config.InsuranceConfig {
	if p := s.insRuntime.Load(); p != nil {
		return *p
	}
	return s.cfg.Insurance
}

// quotaConf returns the effective Quota config (admin-settings overlay over env/default).
func (s *Server) quotaConf() config.QuotaConfig {
	if p := s.quotaRuntime.Load(); p != nil {
		return *p
	}
	return s.cfg.Quota
}

// upstreamConf returns the effective Upstream config (admin-settings overlay over env/default).
//
// Only the resilience knobs are overlaid — the breaker, the balancer, sticky sessions,
// the failover budget and the health demotion threshold. Connection identity (BaseURL,
// APIKey, Provider, Providers) is deliberately left to startup: those decide where
// traffic goes and are wired into clients built once at boot, so changing them under a
// live request would be a different kind of change than tuning a threshold.
func (s *Server) upstreamConf() config.UpstreamConfig {
	if p := s.upstreamRuntime.Load(); p != nil {
		return *p
	}
	return s.cfg.Upstream
}

// cacheConf returns the effective Cache config (admin-settings overlay over env/default).
func (s *Server) cacheConf() config.CacheConfig {
	if p := s.cacheRuntime.Load(); p != nil {
		return *p
	}
	return s.cfg.Cache
}

// pricingConf returns the effective pricing policy (admin-settings overlay over env/default).
func (s *Server) pricingConf() config.PricingConfig {
	if p := s.pricingRuntime.Load(); p != nil {
		return *p
	}
	return s.cfg.PricingConf
}

// skillsConf returns the effective Skills config (admin-settings overlay over env/default).
func (s *Server) skillsConf() config.SkillsConfig {
	if p := s.skillsRuntime.Load(); p != nil {
		return *p
	}
	return s.cfg.Skills
}

// limitsConf returns the effective Limits config (admin-settings overlay over env/default).
func (s *Server) limitsConf() config.LimitsConfig {
	if p := s.limitsRuntime.Load(); p != nil {
		return *p
	}
	return s.cfg.Limits
}

// loggingConf returns the effective Logging config (admin-settings overlay over env/default).
func (s *Server) loggingConf() config.LoggingConfig {
	if p := s.loggingRuntime.Load(); p != nil {
		return *p
	}
	return s.cfg.Logging
}

// mcpConf returns the effective MCP discovery config (admin-settings overlay over env/default).
func (s *Server) mcpConf() config.MCPConfig {
	if p := s.mcpRuntime.Load(); p != nil {
		return *p
	}
	return s.cfg.MCP
}

// runtimeReloadLoop periodically polls the admin_settings change token and, when it differs from
// what this pod last applied, rebuilds the runtime config (and the other DB-backed overlays:
// Text2SQL feature toggles + Keycloak provider). This is what makes a settings change on ONE
// Kubernetes pod take effect on ALL pods within one poll interval — without a restart. The pod
// that made the change has already reloaded inline, so it simply observes a matching token here.
// Disabled when RuntimeReloadInterval <= 0.
func (s *Server) runtimeReloadLoop(ctx context.Context, interval time.Duration) {
	// Always record this pod once at startup so the operations map shows it even when the
	// settings-reload poll is disabled (single-pod / interval<=0).
	s.heartbeatPod(ctx, interval)
	if interval <= 0 {
		return
	}
	// Start from the token actually applied during startup. Reading a fresh token here can miss a
	// change committed after the startup reload but before this goroutine begins polling.
	last := ""
	if applied := s.lastReloadTok.Load(); applied != nil {
		last = *applied
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			token, err := s.db.AdminSettingsChangeToken(ctx)
			if err != nil {
				slog.Warn("runtime settings poll failed", "error", err)
				s.heartbeatPod(ctx, interval)
				continue
			}
			if token != last {
				slog.Info("admin settings changed on another pod; reloading runtime config")
				if err := s.reloadRuntimeConfig(ctx); err != nil {
					slog.Warn("runtime config reload failed; retaining last-known-good settings", "error", err)
					s.heartbeatPod(ctx, interval)
					continue
				}
				if err := s.reloadText2SQLFeatures(ctx); err != nil {
					slog.Warn("Text2SQL feature reload failed; retaining last-known-good flags", "error", err)
					s.heartbeatPod(ctx, interval)
					continue
				}
				if err := s.reloadKeycloakConfig(ctx); err != nil {
					slog.Warn("Keycloak config reload failed; retaining last-known-good SSO settings", "error", err)
					s.heartbeatPod(ctx, interval)
					continue
				}
				applied, err := s.db.AdminSettingsChangeToken(ctx)
				if err != nil {
					slog.Warn("runtime config reload token read failed; reload will be retried", "error", err)
					s.heartbeatPod(ctx, interval)
					continue
				}
				if applied != token {
					slog.Info("runtime settings changed during reload; retrying the newer snapshot on the next poll")
					s.heartbeatPod(ctx, interval)
					continue
				}
				last = applied
				s.lastReloadTok.Store(&applied)
				s.lastReloadNano.Store(time.Now().UnixNano())
			}
			// Heartbeat every tick so the operations map sees a live last_seen + convergence state.
			s.heartbeatPod(ctx, interval)
		}
	}
}

// heartbeatPod upserts this pod's current operational state for the multi-pod operations map.
func (s *Server) heartbeatPod(ctx context.Context, interval time.Duration) {
	host, _ := os.Hostname()
	applied := ""
	if p := s.lastReloadTok.Load(); p != nil {
		applied = *p
	}
	current, _ := s.db.AdminSettingsChangeToken(ctx)
	_ = s.db.UpsertPodStatus(ctx, store.PodStatus{
		Hostname:        host,
		BuildVersion:    AppVersion,
		AppliedToken:    applied,
		CurrentToken:    current,
		ReloadIntervalS: int(interval.Seconds()),
	})
}

// reloadRuntimeConfig rebuilds the Text2SQL/ClickHouse runtime snapshots from env defaults
// overlaid with admin-managed settings. Called at startup and after every settings change.
func (s *Server) reloadRuntimeConfig(ctx context.Context) error {
	list, err := s.db.ListAdminSettings(ctx)
	if err != nil {
		return fmt.Errorf("list admin settings: %w", err)
	}
	stored := make(map[string]store.AdminSetting, len(list))
	for _, a := range list {
		stored[a.Key] = a
	}
	prevCH := s.chConf()
	prevRet := s.cfg.Retention
	if s.retention != nil {
		prevRet = s.retention.Config()
	}
	t2s := s.cfg.Text2SQL
	ch := s.cfg.ClickHouse
	carbon := s.cfg.Carbon
	ins := s.cfg.Insurance
	cache := s.cfg.Cache
	ret := s.cfg.Retention
	pricing := s.cfg.PricingConf
	skills := s.cfg.Skills
	limits := s.cfg.Limits
	logging := s.cfg.Logging
	mcp := s.cfg.MCP
	up := s.cfg.Upstream
	quota := s.cfg.Quota
	for _, d := range settingRegistry {
		if d.ReadOnly {
			continue
		}
		if _, ok := stored[d.Key]; !ok {
			continue
		}
		val, source, err := s.effectiveSettingValue(stored, d)
		if err != nil {
			return fmt.Errorf("load runtime setting %s: %w", d.Key, err)
		}
		if source != "admin" {
			continue
		}
		applyRuntimeSetting(&t2s, &ch, &carbon, &ins, &cache, &ret, &pricing, &skills, &limits, &logging, &mcp, &up, &quota, d.Key, val)
	}
	s.applyText2SQLRuntime(t2s)
	s.chRuntime.Store(&ch)
	s.carbonRuntime.Store(&carbon)
	s.insRuntime.Store(&ins)
	s.cacheRuntime.Store(&cache)
	s.pricingRuntime.Store(&pricing)
	s.skillsRuntime.Store(&skills)
	s.limitsRuntime.Store(&limits)
	// A limiter that was just switched off keeps no counters: the request path stops
	// touching it, so nothing else would ever evict them.
	if limits.KeyRPM <= 0 && limits.KeyTPM <= 0 && s.rateOverrides.Load() == nil {
		s.keyLimiter.reset()
	}
	s.loggingRuntime.Store(&logging)
	s.mcpRuntime.Store(&mcp)
	s.upstreamRuntime.Store(&up)
	s.quotaRuntime.Store(&quota)
	s.reloadAppUIRuntime(stored)
	s.reloadTrackingRuntime(stored)
	s.reloadMCPOAuthRuntime(stored)
	s.reloadWorkIntelRuntime(stored)
	audit.SetFallbackPriceModel(pricing.FallbackModel) // apply the runtime fallback model
	// Apply retention changes to the running worker (day thresholds next run; interval recreates the ticker).
	if s.retention != nil && prevRet != ret {
		s.retention.Reconfigure(ret)
	}

	// Restart the ClickHouse sink worker when its URL or interval changed (start/stop too).
	if s.chSinkStarted && (prevCH.URL != ch.URL || prevCH.SinkInterval != ch.SinkInterval) {
		s.applyClickHouseSinkWorker()
	}
	return nil
}

func applyRuntimeSetting(t2s *config.Text2SQLConfig, ch *config.ClickHouseConfig, carbon *config.CarbonConfig, ins *config.InsuranceConfig, cache *config.CacheConfig, ret *config.RetentionConfig, pricing *config.PricingConfig, skills *config.SkillsConfig, limits *config.LimitsConfig, logging *config.LoggingConfig, mcp *config.MCPConfig, up *config.UpstreamConfig, quota *config.QuotaConfig, key, val string) {
	val = strings.TrimSpace(val)
	atoi := func() int { n, _ := strconv.Atoi(val); return n }
	atof := func() float64 { f, _ := strconv.ParseFloat(val, 64); return f }
	atob := func() bool { b, _ := strconv.ParseBool(val); return b }
	adur := func(d time.Duration) time.Duration {
		if v, err := time.ParseDuration(val); err == nil {
			return v
		}
		return d
	}
	switch key {
	case "clickhouse.url":
		ch.URL = val
	case "clickhouse.database":
		ch.Database = val
	case "clickhouse.table":
		ch.Table = val
	case "clickhouse.user":
		ch.User = val
	case "clickhouse.password":
		ch.Password = val
	case "clickhouse.sink_interval":
		ch.SinkInterval = adur(ch.SinkInterval)
	case "clickhouse.sink_days":
		ch.SinkDays = atoi()
	case "clickhouse.text2sql_fact_table":
		ch.Text2SQLFactTable = val
	case "clickhouse.request_fact_table":
		ch.RequestFactTable = val
	case "clickhouse.tool_fact_table":
		ch.ToolFactTable = val
	case "clickhouse.routing_fact_table":
		ch.RoutingFactTable = val
	case "clickhouse.eval_fact_table":
		ch.EvalFactTable = val
	case "clickhouse.feedback_fact_table":
		ch.FeedbackFactTable = val
	case "clickhouse.skill_fact_table":
		ch.SkillFactTable = val
	case "clickhouse.policy_fact_table":
		ch.PolicyFactTable = val
	case "clickhouse.batch_size":
		ch.BatchSize = atoi()
	case "clickhouse.flush_interval":
		ch.FlushInterval = adur(ch.FlushInterval)
	case "text2sql.enabled":
		t2s.Enabled = atob()
	case "text2sql.preview_model":
		t2s.PreviewModel = val
	case "text2sql.execute_model":
		t2s.ExecuteModel = val
	case "text2sql.accurate_model":
		t2s.AccurateModel = val
	case "text2sql.local_model":
		t2s.LocalModel = val
	case "text2sql.summary_model":
		t2s.SummaryModel = val
	case "text2sql.dialect":
		t2s.Dialect = val
	case "text2sql.default_limit":
		t2s.DefaultLimit = atoi()
	case "text2sql.max_limit":
		t2s.MaxLimit = atoi()
	case "text2sql.max_explain_cost":
		t2s.MaxExplainCost = atof()
	case "text2sql.mask_results":
		t2s.MaskResults = atob()
	case "text2sql.exec_driver":
		t2s.ExecDriver = val
	case "text2sql.exec_dsn":
		t2s.ExecDSN = val
	case "text2sql.cache_enabled":
		t2s.CacheEnabled = atob()
	case "text2sql.cache_ttl":
		t2s.CacheTTL = adur(t2s.CacheTTL)
	case "text2sql.clarify_enabled":
		t2s.ClarifyEnabled = atob()
	case "text2sql.require_date_filter":
		t2s.RequireDateFilter = atob()
	case "text2sql.statement_timeout":
		t2s.StatementTimeout = adur(t2s.StatementTimeout)
	case "text2sql.work_mem":
		t2s.WorkMem = val
	case "text2sql.shadow_models":
		parts := strings.Split(val, ",")
		out := parts[:0]
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		if len(out) == 0 {
			t2s.ShadowModels = nil
		} else {
			t2s.ShadowModels = out
		}
	case "text2sql.shadow_sample_rate":
		t2s.ShadowSampleRate = atof()
	case "text2sql.replay_bundles":
		t2s.ReplayBundles = atob()
	case "text2sql.daily_risk_limit":
		t2s.DailyRiskLimit = atoi()
	case "text2sql.daily_risk_warn":
		t2s.DailyRiskWarn = atoi()
	case "text2sql.twin_driver":
		t2s.TwinDriver = val
	case "text2sql.twin_dsn":
		t2s.TwinDSN = val
	case "carbon.wh_per_1k_tokens":
		carbon.WhPer1KTokens = atof()
	case "carbon.pue":
		carbon.PUE = atof()
	case "carbon.grid_intensity_g":
		carbon.GridIntensityG = atof()
	case "insurance.sla_target":
		ins.SLATarget = atof()
	case "insurance.fast_burn":
		ins.FastBurnThreshold = atof()
	case "insurance.slow_burn":
		ins.SlowBurnThreshold = atof()
	case "quota.reservations_enabled":
		quota.ReservationsEnabled = atob()
	case "upstream.breaker_enabled":
		up.BreakerEnabled = atob()
	case "upstream.breaker_threshold":
		up.BreakerThreshold = atoi()
	case "upstream.breaker_cooldown":
		up.BreakerCooldown = adur(up.BreakerCooldown)
	case "upstream.failover_budget":
		up.FailoverBudget = adur(up.FailoverBudget)
	case "upstream.health_demote_threshold":
		up.HealthDemoteThreshold = atoi()
	case "upstream.load_balance":
		up.LoadBalance = val
	case "upstream.sticky_sessions":
		up.StickySessions = atob()
	case "upstream.sticky_ttl":
		up.StickyTTL = adur(up.StickyTTL)
	case "cache.embedding_enabled":
		cache.EmbeddingEnabled = atob()
	case "cache.embedding_ttl":
		cache.EmbeddingTTL = adur(cache.EmbeddingTTL)
	case "cache.embedding_max_bytes":
		cache.EmbeddingMaxBytes = atoi()
	case "cache.chat_enabled":
		cache.ChatEnabled = atob()
	case "cache.embedding_scope":
		cache.EmbeddingScope = val
	case "cache.chat_scope":
		cache.ChatScope = val
	case "cache.chat_ttl":
		cache.ChatTTL = adur(cache.ChatTTL)
	case "cache.chat_semantic_enabled":
		cache.ChatSemanticEnabled = atob()
	case "cache.chat_semantic_model":
		cache.ChatSemanticModel = val
	case "cache.chat_semantic_threshold":
		cache.ChatSemanticThreshold = atof()
	case "cache.chat_semantic_max_candidates":
		cache.ChatSemanticMaxCandidates = atoi()
	case "cache.chat_semantic_multiturn":
		cache.ChatSemanticMultiTurn = atob()
	case "cache.embedding_provider":
		cache.EmbeddingProvider = val
	case "cache.embedding_base_url":
		cache.EmbeddingBaseURL = val
	case "cache.embedding_api_key":
		cache.EmbeddingAPIKey = val
	case "retention.request_days":
		ret.RequestDays = atoi()
	case "retention.prompt_days":
		ret.PromptDays = atoi()
	case "retention.response_days":
		ret.ResponseDays = atoi()
	case "retention.text2sql_replay_days":
		ret.Text2SQLReplayDays = atoi()
	case "retention.domain_example_days":
		ret.DomainExampleDays = atoi()
	case "retention.interval":
		ret.Interval = adur(ret.Interval)
	case "pricing.fallback_model":
		pricing.FallbackModel = val
	case "pricing.usd_krw":
		pricing.USDToKRW = atof()
	case "skills.enforcement":
		skills.Enforcement = strings.ToLower(val)
	case "mcp.agentic_model":
		mcp.AgenticModel = val
	case "mcp.max_agent_steps":
		mcp.MaxAgentSteps = atoi()
	case "mcp.max_tokens":
		mcp.MaxTokens = atoi()
	case "mcp.force_tool_first":
		mcp.ForceToolFirst = atob()
	case "mcp.max_tools":
		mcp.MaxTools = atoi()
	case "limits.max_output_tokens":
		limits.MaxOutputTokens = atoi()
	case "limits.max_request_bytes":
		limits.MaxRequestBytes = atoi()
	case "limits.max_messages":
		limits.MaxMessages = atoi()
	case "limits.key_rpm":
		limits.KeyRPM = atoi()
	case "limits.key_tpm":
		limits.KeyTPM = atoi()
	case "logging.response_text":
		logging.ResponseText = atob()
	case "logging.raw_prompts":
		logging.RawPrompts = atob()
	case "logging.raw_bodies":
		logging.RawBodies = atob()
	case "logging.response_max_bytes":
		logging.ResponseMaxBytes = atoi()
	}
}

// settingPermissionGroup classifies a setting key into a permission group so role-scoped
// admins can be limited to their slice (per spec §11). Secret keys and masking/risk/replay
// controls are "security"; ClickHouse/retention/cache are "ops"; Text2SQL (model/eval/etc.)
// is "ai"; everything else (carbon/insurance) is admin-only.
func settingPermissionGroup(d settingDef) string {
	if d.Secret {
		return "security"
	}
	switch d.Key {
	case "text2sql.mask_results", "text2sql.daily_risk_limit", "text2sql.daily_risk_warn", "text2sql.replay_bundles":
		return "security"
	}
	if strings.HasPrefix(d.Category, "skills") {
		return "security" // Skill policy enforcement is a governance gate
	}
	switch {
	case strings.HasPrefix(d.Category, "clickhouse"), strings.HasPrefix(d.Category, "retention"), strings.HasPrefix(d.Category, "cache"), strings.HasPrefix(d.Category, "limits"):
		return "ops"
	case strings.HasPrefix(d.Category, "text2sql"), strings.HasPrefix(d.Category, "mcp"):
		return "ai"
	case strings.HasPrefix(d.Category, "logging"):
		return "security" // captures sensitive content (prompts/responses)
	default:
		return "admin"
	}
}

// settingsSubAdminRole reports whether a role is one of the settings-scoped sub-admins.
func settingsSubAdminRole(role string) bool {
	switch role {
	case "ops_admin", "ai_admin", "security_admin":
		return true
	}
	return false
}

// roleCanWriteGroup reports whether a role may write settings in a permission group.
func roleCanWriteGroup(role, group string) bool {
	switch role {
	case "super_admin", "admin", "legacy_admin":
		return true
	case "ops_admin":
		return group == "ops"
	case "ai_admin":
		return group == "ai"
	case "security_admin":
		return group == "security"
	default:
		return false
	}
}

// callerSettingsRole returns the caller's role for settings authorization. Legacy-token
// mode uses an explicit sentinel; a failed JWT re-verification is always denied and can
// never be confused with a full administrator.
func (s *Server) callerSettingsRole(r *http.Request) string {
	if !s.cfg.Auth.Enabled {
		token := bearerToken(r.Header.Get("Authorization"))
		// Match authorizeAdmin's ordering when the two legacy tokens are accidentally
		// configured to the same value: the full admin credential takes precedence.
		if s.cfg.Auth.AdminToken != "" && secureTokenEqual(token, s.cfg.Auth.AdminToken) {
			return "legacy_admin"
		}
		if s.cfg.Auth.AdminReadonlyToken != "" && secureTokenEqual(token, s.cfg.Auth.AdminReadonlyToken) {
			return "legacy_readonly"
		}
		if s.cfg.Auth.AdminToken == "" && s.cfg.Auth.AdminReadonlyToken == "" {
			return "legacy_admin"
		}
		return "invalid"
	}
	if claims, ok := s.currentAccessClaims(r); ok {
		return claims.Role
	}
	return "invalid"
}

// canWriteSetting reports whether the caller may modify a specific setting.
func (s *Server) canWriteSetting(r *http.Request, d settingDef) bool {
	return !d.ReadOnly && roleCanWriteGroup(s.callerSettingsRole(r), settingPermissionGroup(d))
}

func settingDefByKey(key string) (settingDef, bool) {
	for _, d := range settingRegistry {
		if d.Key == key {
			return d, true
		}
	}
	return settingDef{}, false
}

// validateSettingValue checks the proposed string value against the key's type + validator.
func validateSettingValue(d settingDef, value string) error {
	switch d.Type {
	case stInt:
		if _, err := strconv.Atoi(strings.TrimSpace(value)); err != nil {
			return fmt.Errorf("must be an integer")
		}
	case stBool:
		if _, err := strconv.ParseBool(strings.TrimSpace(value)); err != nil {
			return fmt.Errorf("must be true or false")
		}
	case stFloat:
		if _, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err != nil {
			return fmt.Errorf("must be a number")
		}
	case stDuration:
		if _, err := time.ParseDuration(strings.TrimSpace(value)); err != nil {
			return fmt.Errorf("must be a duration (e.g. 15s, 1h)")
		}
	}
	if d.validate != nil {
		return d.validate(strings.TrimSpace(value))
	}
	return nil
}

// effectiveSettingValue returns the current effective string value for a key: the stored
// admin override (decrypted for secrets) if present, else the env/default. The second
// return reports the source ("admin" or "env").
func (s *Server) effectiveSettingValue(stored map[string]store.AdminSetting, d settingDef) (string, string, error) {
	// Startup-only values never consume DB overrides, including historical rows.
	if d.ReadOnly {
		stored = nil
	}

	if a, ok := stored[d.Key]; ok {
		raw := a.ValueJSON
		var decoded string
		if json.Unmarshal([]byte(raw), &decoded) != nil {
			decoded = raw
		}
		if d.Secret {
			if plain, err := s.secrets.Load().Decrypt(decoded); err == nil {
				return plain, "admin", nil
			} else {
				return "", "admin", fmt.Errorf("stored secret cannot be decrypted: %w", err)
			}
		}
		return decoded, "admin", nil
	}
	return d.envValue(s.cfg), "env", nil
}

// settingView is the API representation of one setting (secret-masked).
func (s *Server) settingView(stored map[string]store.AdminSetting, d settingDef) map[string]any {
	// Startup-only values never consume DB overrides, including historical rows.
	if d.ReadOnly {
		stored = nil
	}

	eff, source, valueErr := s.effectiveSettingValue(stored, d)
	view := map[string]any{
		"key": d.Key, "category": d.Category, "type": string(d.Type),
		"is_secret": d.Secret, "restart_required": d.Restart, "source": source,
		"description": settingDescriptions[d.Key], "read_only": d.ReadOnly,
	}
	if a, ok := stored[d.Key]; ok {
		view["version"] = a.Version
		view["updated_by"] = a.UpdatedBy
		view["updated_at"] = a.UpdatedAt
	}
	value, isSet := settingMaskedValue(eff, d.Secret)
	if valueErr != nil {
		view["value_error"] = "stored secret is unavailable; runtime kept the last-known-good value"
		if d.Secret {
			value, isSet = "********", true
		}
	}
	view["value"] = value
	if d.Secret {
		view["is_set"] = isSet
	}
	return view
}

func settingMaskedValue(value string, secret bool) (string, bool) {
	isSet := strings.TrimSpace(value) != ""
	if !secret {
		return value, isSet
	}
	if !isSet {
		return "", false
	}
	return "********", true
}

func (s *Server) effectiveSettingView(stored map[string]store.AdminSetting, d settingDef, r *http.Request) map[string]any {
	// Startup-only values never consume DB overrides, including historical rows.
	if d.ReadOnly {
		stored = nil
	}

	eff, source, valueErr := s.effectiveSettingValue(stored, d)
	effectiveSource := "bootstrap_env"
	if source == "admin" {
		effectiveSource = "db_setting"
	}
	value, isSet := settingMaskedValue(eff, d.Secret)
	if valueErr != nil && d.Secret {
		value, isSet = "********", true
	}
	envRaw := d.envValue(s.cfg)
	envValue, envSet := settingMaskedValue(envRaw, d.Secret)

	layers := []map[string]any{
		{
			"name":       "bootstrap_env",
			"source":     "env",
			"configured": envSet,
			"active":     effectiveSource == "bootstrap_env",
			"value":      envValue,
			"is_set":     envSet,
			"writable":   false,
		},
	}
	if a, ok := stored[d.Key]; ok {
		adminRaw, _, adminErr := s.effectiveSettingValue(map[string]store.AdminSetting{d.Key: a}, d)
		adminValue, adminSet := settingMaskedValue(adminRaw, d.Secret)
		if adminErr != nil && d.Secret {
			adminValue, adminSet = "********", true
		}
		layers = append(layers, map[string]any{
			"name":       "db_setting",
			"source":     "admin",
			"configured": true,
			"active":     effectiveSource == "db_setting",
			"value":      adminValue,
			"is_set":     adminSet,
			"writable":   !d.ReadOnly,
			"version":    a.Version,
			"updated_by": a.UpdatedBy,
			"updated_at": a.UpdatedAt,
			"error":      adminErr != nil,
		})
	} else {
		layers = append(layers, map[string]any{
			"name":       "db_setting",
			"source":     "admin",
			"configured": false,
			"active":     false,
			"value":      "",
			"is_set":     false,
			"writable":   !d.ReadOnly,
		})
	}
	layers = append(layers,
		map[string]any{
			"name":       "runtime_flag",
			"source":     "runtime",
			"configured": false,
			"active":     false,
			"value":      "",
			"is_set":     false,
			"writable":   false,
		},
		map[string]any{
			"name":       "request_override",
			"source":     "request",
			"configured": false,
			"active":     false,
			"value":      "",
			"is_set":     false,
			"writable":   false,
		},
	)

	view := map[string]any{
		"key":                d.Key,
		"category":           d.Category,
		"type":               string(d.Type),
		"is_secret":          d.Secret,
		"is_set":             isSet,
		"value":              value,
		"source":             source,
		"effective_source":   effectiveSource,
		"active_layer":       effectiveSource,
		"layers":             layers,
		"restart_required":   d.Restart,
		"read_only":          d.ReadOnly,
		"description":        settingDescriptions[d.Key],
		"permission_group":   settingPermissionGroup(d),
		"can_write":          s.canWriteSetting(r, d),
		"runtime_overridden": false,
		"request_scoped":     false,
	}
	if a, ok := stored[d.Key]; ok {
		view["version"] = a.Version
		view["updated_by"] = a.UpdatedBy
		view["updated_at"] = a.UpdatedAt
	}
	return view
}

func (s *Server) loadStoredSettings(r *http.Request) (map[string]store.AdminSetting, error) {
	list, err := s.db.ListAdminSettings(r.Context())
	if err != nil {
		return nil, err
	}
	m := map[string]store.AdminSetting{}
	for _, a := range list {
		m[a.Key] = a
	}
	return m, nil
}

// handleAdminSettingsEffective serves GET /admin/settings/effective.
func (s *Server) handleAdminSettingsEffective(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	if r.Method != http.MethodGet {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	category := strings.TrimSpace(r.URL.Query().Get("category"))
	stored, err := s.loadStoredSettings(r)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "settings_failed")
		return
	}
	items := []map[string]any{}
	for _, d := range settingRegistry {
		if category != "" && d.Category != category && !strings.HasPrefix(d.Category, category+".") {
			continue
		}
		items = append(items, s.effectiveSettingView(stored, d, r))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":         items,
		"category":         category,
		"layers":           []string{"bootstrap_env", "db_setting", "runtime_flag", "request_override"},
		"resolution_order": []string{"request_override", "runtime_flag", "db_setting", "bootstrap_env"},
		"this_pod":         s.runtimeReloadStatus(r.Context()),
	})
}

// handleAdminSettings serves GET /admin/settings and GET /admin/settings/{category}.
func (s *Server) handleAdminSettings(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	if r.Method != http.MethodGet {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	category := strings.Trim(strings.TrimPrefix(r.URL.Path, "/admin/settings"), "/")
	stored, err := s.loadStoredSettings(r)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "settings_failed")
		return
	}
	items := []map[string]any{}
	for _, d := range settingRegistry {
		if category != "" && d.Category != category && !strings.HasPrefix(d.Category, category+".") {
			continue
		}
		view := s.settingView(stored, d)
		view["permission_group"] = settingPermissionGroup(d)
		view["can_write"] = s.canWriteSetting(r, d)
		items = append(items, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": items, "category": category, "this_pod": s.runtimeReloadStatus(r.Context())})
}

// runtimeReloadStatus reports this pod's convergence state: its hostname, when it last applied the
// runtime config, the token it applied, the current DB token, and whether it is up to date. In a
// multi-pod deploy an operator can hit each pod (or watch the value change) to confirm a settings
// change has propagated everywhere.
func (s *Server) runtimeReloadStatus(ctx context.Context) map[string]any {
	host, _ := os.Hostname()
	applied := ""
	if p := s.lastReloadTok.Load(); p != nil {
		applied = *p
	}
	current, _ := s.db.AdminSettingsChangeToken(ctx)
	lastReload := ""
	if n := s.lastReloadNano.Load(); n > 0 {
		lastReload = time.Unix(0, n).UTC().Format(time.RFC3339)
	}
	return map[string]any{
		"hostname":        host,
		"last_reload_at":  lastReload,
		"applied_token":   applied,
		"current_token":   current,
		"up_to_date":      applied == current,
		"reload_interval": s.cfg.RuntimeReloadInterval.String(),
	}
}

// handleAdminSettingByKey serves PUT (set) and DELETE (revert to env) for one key.
func (s *Server) handleAdminSettingByKey(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	key := strings.Trim(strings.TrimPrefix(r.URL.Path, "/admin/settings/by-key/"), "/")
	d, ok := settingDefByKey(key)
	if !ok {
		writeOpenAIError(w, http.StatusNotFound, "unknown setting key", "invalid_request_error", "unknown_key")
		return
	}
	if (r.Method == http.MethodPut || r.Method == http.MethodDelete) && d.ReadOnly {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "this setting is read-only (env variable); change it via container environment", "invalid_request_error", "setting_read_only")
		return
	}
	if (r.Method == http.MethodPut || r.Method == http.MethodDelete) && !s.canWriteSetting(r, d) {
		writeOpenAIError(w, http.StatusForbidden, "your role cannot modify this setting category", "permission_error", "settings_role_denied")
		return
	}
	switch r.Method {
	case http.MethodPut:
		var payload struct {
			Value           string `json:"value"`
			Reason          string `json:"reason"`
			ExpectedVersion *int   `json:"expected_version,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
			return
		}
		if err := s.applySettingWriteExpected(r, d, payload.Value, payload.Reason, payload.ExpectedVersion, nil); err != nil {
			if errors.Is(err, store.ErrAdminSettingConflict) {
				writeOpenAIError(w, http.StatusConflict, "setting changed concurrently; reload and review the latest value", "conflict_error", "setting_conflict")
			} else if errors.Is(err, errSettingReloadPending) {
				s.auditCommittedSetting(r, "setting.update", key, auditJSON(map[string]any{"key": key, "secret": d.Secret, "reason": payload.Reason, "reload_pending": true}))
				writeOpenAIError(w, http.StatusServiceUnavailable, "setting was stored but runtime reload is pending", "server_error", "setting_reload_pending")
			} else {
				writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "setting_invalid")
			}
			return
		}
		s.auditCommittedSetting(r, "setting.update", key, auditJSON(map[string]any{"key": key, "secret": d.Secret, "reason": payload.Reason}))
		stored, _ := s.loadStoredSettings(r)
		writeJSON(w, http.StatusOK, s.settingView(stored, d))
	case http.MethodDelete:
		var expectedVersion *int
		if raw := strings.TrimSpace(r.URL.Query().Get("expected_version")); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 0 {
				writeOpenAIError(w, http.StatusBadRequest, "expected_version must be a non-negative integer", "invalid_request_error", "bad_expected_version")
				return
			}
			expectedVersion = &parsed
		}
		reason := strings.TrimSpace(r.URL.Query().Get("reason"))
		var err error
		if expectedVersion == nil {
			err = s.db.DeleteAdminSetting(r.Context(), key, adminID(r), reason)
		} else {
			err = s.db.DeleteAdminSetting(r.Context(), key, adminID(r), reason, *expectedVersion)
		}
		if err != nil {
			if errors.Is(err, store.ErrAdminSettingConflict) {
				writeOpenAIError(w, http.StatusConflict, "setting changed concurrently; reload and review the latest value", "conflict_error", "setting_conflict")
			} else {
				writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "setting_delete_failed")
			}
			return
		}
		if err := s.reloadRuntimeConfig(r.Context()); err != nil {
			s.auditCommittedSetting(r, "setting.revert", key, auditJSON(map[string]any{"key": key, "secret": d.Secret, "reason": reason, "reload_pending": true}))
			writeOpenAIError(w, http.StatusServiceUnavailable, "setting was reverted but runtime reload is pending", "server_error", "setting_reload_pending")
			return
		}
		s.auditCommittedSetting(r, "setting.revert", key, auditJSON(map[string]any{"key": key, "secret": d.Secret, "reason": reason}))
		stored, _ := s.loadStoredSettings(r)
		writeJSON(w, http.StatusOK, s.settingView(stored, d))
	default:
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
	}
}

// applySettingWrite persists one setting value and reloads the runtime snapshot.
func (s *Server) applySettingWrite(r *http.Request, d settingDef, value, reason string) error {
	return s.applySettingWriteExpected(r, d, value, reason, nil, nil)
}

type settingSnapshotGuard struct {
	updatedAt    string
	historyID    string
	historyCount int64
}

func (s *Server) applySettingWriteExpected(r *http.Request, d settingDef, value, reason string, expectedVersion *int, snapshot *settingSnapshotGuard) error {
	if err := s.persistSettingValueExpected(r, d, value, reason, expectedVersion, snapshot); err != nil {
		return err
	}
	if err := s.reloadRuntimeConfig(r.Context()); err != nil {
		return fmt.Errorf("%w: %v", errSettingReloadPending, err)
	}
	return nil
}

// persistSettingValue validates, encrypts (if secret), and writes a setting WITHOUT
// reloading the runtime snapshot (callers reload once after a batch).
func (s *Server) persistSettingValue(r *http.Request, d settingDef, value, reason string) error {
	return s.persistSettingValueExpected(r, d, value, reason, nil, nil)
}

func (s *Server) persistSettingValueExpected(r *http.Request, d settingDef, value, reason string, expectedVersion *int, snapshot *settingSnapshotGuard) error {
	record, err := s.prepareSettingValue(d, value)
	if err != nil {
		return err
	}
	current, found, err := s.db.GetAdminSetting(r.Context(), d.Key)
	if err != nil {
		return err
	}
	if err := setSettingExpectedVersion(&record, current, found, expectedVersion); err != nil {
		return err
	}
	if snapshot != nil {
		record.ExpectedUpdatedAt = &snapshot.updatedAt
		record.ExpectedHistoryID = &snapshot.historyID
		record.ExpectedHistoryCount = &snapshot.historyCount
	}
	return s.db.UpsertAdminSetting(r.Context(), record, adminID(r), reason)
}

func setSettingExpectedVersion(record *store.AdminSetting, current store.AdminSetting, found bool, requested *int) error {
	version := 0
	if found {
		version = current.Version
	}
	if requested != nil {
		if *requested < 0 {
			return fmt.Errorf("expected_version must be a non-negative integer")
		}
		version = *requested
	}
	record.Version = version
	record.ExpectedVersion = &version
	return nil
}

func (s *Server) prepareSettingValue(d settingDef, value string) (store.AdminSetting, error) {
	value = strings.TrimSpace(value)
	if !d.Secret && value == "" && d.Type != stString && d.Type != stCSV {
		return store.AdminSetting{}, fmt.Errorf("value is required")
	}
	if !d.Secret || value != "" {
		if err := validateSettingValue(d, value); err != nil {
			return store.AdminSetting{}, err
		}
	}
	// Secret with empty value = leave unchanged (don't overwrite with blank).
	if d.Secret && value == "" {
		return store.AdminSetting{}, fmt.Errorf("secret value is empty; provide a value to change it or use DELETE to revert")
	}
	storeValue := value
	if d.Secret {
		enc, err := s.secrets.Load().Encrypt(value)
		if err != nil {
			return store.AdminSetting{}, fmt.Errorf("encrypt secret: %w", err)
		}
		storeValue = enc
	}
	encoded, err := json.Marshal(storeValue)
	if err != nil {
		return store.AdminSetting{}, err
	}
	return store.AdminSetting{
		Key: d.Key, Category: d.Category, ValueJSON: string(encoded), ValueType: string(d.Type), IsSecret: d.Secret, Source: "admin",
	}, nil
}

// handleAdminSettingsBulk applies many settings atomically: validate all first, then write
// all and reload once. PUT/POST /admin/settings/bulk {settings:[{key,value}], reason}
func (s *Server) handleAdminSettingsBulk(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		w.Header().Set("Allow", "PUT, POST")
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	var payload struct {
		Settings []settingWriteInput `json:"settings"`
		Reason   string              `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return
	}
	s.applySettingsBatch(w, r, payload.Settings, payload.Reason, false)
}

// handleAdminSettingsImport imports non-secret settings (the export format). Secret keys
// are rejected (they must be set individually). POST /admin/settings/import
func (s *Server) handleAdminSettingsImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	var payload struct {
		Settings []settingWriteInput `json:"settings"`
		Reason   string              `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return
	}
	s.applySettingsBatch(w, r, payload.Settings, payload.Reason, true)
}

// applySettingsBatch validates every item (rejecting the whole batch on any error, so a
// partial apply can't break the gateway), then persists all and reloads once. When
// rejectSecret is set (import), secret keys are refused.
func (s *Server) applySettingsBatch(w http.ResponseWriter, r *http.Request, items []settingWriteInput, reason string, rejectSecret bool) {
	if len(items) == 0 {
		writeOpenAIError(w, http.StatusBadRequest, "no settings provided", "invalid_request_error", "empty_batch")
		return
	}
	type resolved struct {
		def             settingDef
		value           string
		expectedVersion *int
	}
	stored, err := s.loadStoredSettings(r)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "settings_failed")
		return
	}
	out := make([]resolved, 0, len(items))
	errs := map[string]string{}
	proposed := map[string]string{}
	for _, it := range items {
		key := strings.TrimSpace(it.Key)
		d, ok := settingDefByKey(key)
		if !ok {
			errs[key] = "unknown setting key"
			continue
		}
		if rejectSecret && d.Secret {
			errs[key] = "secret keys cannot be imported; set them individually"
			continue
		}
		if d.ReadOnly {
			errs[key] = "this setting is read-only and must be changed through the environment"
			continue
		}
		if !s.canWriteSetting(r, d) {
			errs[key] = "your role cannot modify this setting category"
			continue
		}
		if it.ExpectedVersion != nil && *it.ExpectedVersion < 0 {
			errs[key] = "expected_version must be a non-negative integer"
			continue
		}
		val := strings.TrimSpace(it.Value)
		if !d.Secret || val != "" {
			if err := validateSettingValue(d, val); err != nil {
				errs[key] = err.Error()
				continue
			}
		}
		proposed[key] = val
		out = append(out, resolved{def: d, value: val, expectedVersion: it.ExpectedVersion})
	}
	// Cross-key: default_limit <= max_limit after the batch is applied.
	if errs["text2sql.default_limit"] == "" && errs["text2sql.max_limit"] == "" {
		get := func(key string) int {
			if v, ok := proposed[key]; ok {
				n, _ := strconv.Atoi(v)
				return n
			}
			d, _ := settingDefByKey(key)
			eff, _, _ := s.effectiveSettingValue(stored, d)
			n, _ := strconv.Atoi(eff)
			return n
		}
		if get("text2sql.default_limit") > get("text2sql.max_limit") {
			errs["text2sql.default_limit"] = "default_limit must be <= max_limit"
		}
	}
	if len(errs) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"ok": false, "errors": errs})
		return
	}
	records := make([]store.AdminSetting, 0, len(out))
	for _, rsv := range out {
		record, err := s.prepareSettingValue(rsv.def, rsv.value)
		if err != nil {
			writeOpenAIError(w, http.StatusUnprocessableEntity, err.Error(), "invalid_request_error", "bulk_value_invalid")
			return
		}
		current, found := stored[rsv.def.Key]
		if err := setSettingExpectedVersion(&record, current, found, rsv.expectedVersion); err != nil {
			writeOpenAIError(w, http.StatusUnprocessableEntity, err.Error(), "invalid_request_error", "bad_expected_version")
			return
		}
		records = append(records, record)
	}
	if err := s.db.UpsertAdminSettings(r.Context(), records, adminID(r), reason); err != nil {
		status, code := http.StatusInternalServerError, "bulk_write_failed"
		if errors.Is(err, store.ErrAdminSettingConflict) {
			status, code = http.StatusConflict, "setting_conflict"
		}
		writeOpenAIError(w, status, err.Error(), "server_error", code)
		return
	}
	if err := s.reloadRuntimeConfig(r.Context()); err != nil {
		s.auditCommittedSetting(r, "setting.bulk", "", auditJSON(map[string]any{"count": len(out), "import": rejectSecret, "reason": reason, "reload_pending": true}))
		writeOpenAIError(w, http.StatusServiceUnavailable, "settings were stored atomically but runtime reload is pending", "server_error", "setting_reload_pending")
		return
	}
	s.auditCommittedSetting(r, "setting.bulk", "", auditJSON(map[string]any{"count": len(out), "import": rejectSecret, "reason": reason}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "applied": len(out)})
}

// handleAdminSettingsExport returns admin-overridden, non-secret settings (the importable
// format). Secrets are excluded. GET /admin/settings/export
func (s *Server) handleAdminSettingsExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	stored, err := s.loadStoredSettings(r)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "export_failed")
		return
	}
	items := []map[string]string{}
	for _, d := range settingRegistry {
		if d.Secret {
			continue
		}
		if _, ok := stored[d.Key]; !ok {
			continue // only export admin overrides
		}
		val, _, _ := s.effectiveSettingValue(stored, d)
		items = append(items, map[string]string{"key": d.Key, "value": val})
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": items, "note": "secrets excluded; set them individually after import"})
}

// handleAdminSettingsValidate validates a proposed value without persisting it.
// POST /admin/settings/validate {key, value}
func (s *Server) handleAdminSettingsValidate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	var payload struct{ Key, Value string }
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return
	}
	d, ok := settingDefByKey(strings.TrimSpace(payload.Key))
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "unknown setting key"})
		return
	}
	if err := validateSettingValue(d, strings.TrimSpace(payload.Value)); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	// Cross-key check: default_limit <= max_limit.
	stored, _ := s.loadStoredSettings(r)
	if d.Key == "text2sql.default_limit" || d.Key == "text2sql.max_limit" {
		def, max := s.crossLimit(stored, d.Key, strings.TrimSpace(payload.Value))
		if def > max {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "default_limit must be <= max_limit"})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) crossLimit(stored map[string]store.AdminSetting, changingKey, newValue string) (int, int) {
	get := func(key string) int {
		d, _ := settingDefByKey(key)
		eff, _, _ := s.effectiveSettingValue(stored, d)
		n, _ := strconv.Atoi(eff)
		return n
	}
	def, max := get("text2sql.default_limit"), get("text2sql.max_limit")
	n, _ := strconv.Atoi(newValue)
	if changingKey == "text2sql.default_limit" {
		def = n
	} else {
		max = n
	}
	return def, max
}

// handleSettingsTestClickHouse pings ClickHouse and (when a table is given) checks the
// table exists, using provided overrides or the current effective config.
// POST /admin/settings/test/clickhouse {url?,user?,password?,database?,table?}
func (s *Server) handleSettingsTestClickHouse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	permissionDef, _ := settingDefByKey("clickhouse.url")
	if !s.canWriteSetting(r, permissionDef) {
		writeOpenAIError(w, http.StatusForbidden, "your role cannot test this setting category", "permission_error", "settings_role_denied")
		return
	}
	var p struct{ URL, User, Password, Database, Table string }
	_ = json.NewDecoder(r.Body).Decode(&p)
	ch := s.chConf()
	pick := func(override, cur string) string {
		if strings.TrimSpace(override) != "" {
			return strings.TrimSpace(override)
		}
		return cur
	}
	chURL := pick(p.URL, ch.URL)
	if chURL == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "no ClickHouse URL configured or provided"})
		return
	}
	user, pass, dbName := pick(p.User, ch.User), pick(p.Password, ch.Password), pick(p.Database, ch.Database)
	table := pick(p.Table, ch.Table)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	start := time.Now()
	chGet := func(query string) (int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, chURL+"/?query="+url.QueryEscape(query), nil)
		if err != nil {
			return 0, err
		}
		if user != "" {
			req.Header.Set("X-ClickHouse-User", user)
			req.Header.Set("X-ClickHouse-Key", pass)
		}
		resp, err := s.client.Do(req)
		if err != nil {
			return 0, err
		}
		resp.Body.Close()
		return resp.StatusCode, nil
	}
	code, err := chGet("SELECT 1")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "ping failed: " + err.Error()})
		return
	}
	if code != http.StatusOK {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": fmt.Sprintf("ping returned HTTP %d (check auth/url)", code)})
		return
	}
	result := map[string]any{"ok": true, "latency_ms": time.Since(start).Milliseconds(), "ping": "ok"}
	if table != "" {
		ref := table
		if dbName != "" && !strings.Contains(table, ".") {
			ref = dbName + "." + table
		}
		tc, terr := chGet("EXISTS TABLE " + ref)
		result["table_checked"] = ref
		result["table_ok"] = terr == nil && tc == http.StatusOK
		if terr != nil || tc != http.StatusOK {
			result["table_message"] = "table existence check failed (table may be missing or no permission)"
		}
	}
	s.auditAdmin(r, "setting.test.clickhouse", "", auditJSON(map[string]any{"url_set": chURL != "", "table": table}))
	writeJSON(w, http.StatusOK, result)
}

// handleSettingsTestText2SQLDB opens a Text2SQL execute/twin DB (provided override or
// effective config) and runs SELECT 1. dbKind is "exec" or "twin".
func (s *Server) handleSettingsTestText2SQLDB(w http.ResponseWriter, r *http.Request, dbKind string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	permissionKey := "text2sql.exec_dsn"
	if dbKind == "twin" {
		permissionKey = "text2sql.twin_dsn"
	}
	permissionDef, _ := settingDefByKey(permissionKey)
	if !s.canWriteSetting(r, permissionDef) {
		writeOpenAIError(w, http.StatusForbidden, "your role cannot test this setting category", "permission_error", "settings_role_denied")
		return
	}
	var p struct{ DSN, Driver string }
	_ = json.NewDecoder(r.Body).Decode(&p)
	t2s := s.t2sConf()
	dsn, driver := strings.TrimSpace(p.DSN), strings.TrimSpace(p.Driver)
	if dsn == "" {
		if dbKind == "twin" {
			dsn, driver = t2s.TwinDSN, t2s.TwinDriver
		} else {
			dsn, driver = t2s.ExecDSN, t2s.ExecDriver
		}
	}
	if strings.TrimSpace(dsn) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "no DSN configured or provided"})
		return
	}
	db, drv, err := openTransientSQLDB(dsn, driver)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "open failed: " + err.Error()})
		return
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	start := time.Now()
	var one int
	if err := db.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "SELECT 1 failed: " + err.Error()})
		return
	}
	result := map[string]any{"ok": true, "driver": drv, "latency_ms": time.Since(start).Milliseconds()}
	if dbKind == "twin" && dsn == t2s.ExecDSN && dsn != "" {
		result["warning"] = "twin DSN equals the execute DSN — a separate masked/sample DB is recommended"
	}
	s.auditAdmin(r, "setting.test.text2sql_"+dbKind, "", "")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleSettingsTestText2SQLExec(w http.ResponseWriter, r *http.Request) {
	s.handleSettingsTestText2SQLDB(w, r, "exec")
}
func (s *Server) handleSettingsTestText2SQLTwin(w http.ResponseWriter, r *http.Request) {
	s.handleSettingsTestText2SQLDB(w, r, "twin")
}

// handleAdminSettingsHistory serves GET /admin/settings/history?key=.
func (s *Server) handleAdminSettingsHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	hist, err := s.db.ListAdminSettingHistory(r.Context(), strings.TrimSpace(r.URL.Query().Get("key")), recentLimit(r))
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "history_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"history": hist})
}

// handleAdminSettingsRollback reverts a (non-secret) key to its previous value from history.
// POST /admin/settings/rollback {key, reason, expected_version?, expected_updated_at?, expected_history_id?, expected_history_count?}
func (s *Server) handleAdminSettingsRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	var payload struct {
		Key                  string  `json:"key"`
		Reason               string  `json:"reason"`
		ExpectedVersion      *int    `json:"expected_version,omitempty"`
		ExpectedUpdatedAt    *string `json:"expected_updated_at,omitempty"`
		ExpectedHistoryID    *string `json:"expected_history_id,omitempty"`
		ExpectedHistoryCount *int64  `json:"expected_history_count,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return
	}
	key := strings.TrimSpace(payload.Key)
	d, ok := settingDefByKey(key)
	if !ok {
		writeOpenAIError(w, http.StatusNotFound, "unknown setting key", "invalid_request_error", "unknown_key")
		return
	}
	if d.ReadOnly {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "this setting is read-only and must be changed through the environment", "invalid_request_error", "setting_read_only")
		return
	}
	if !s.canWriteSetting(r, d) {
		writeOpenAIError(w, http.StatusForbidden, "your role cannot modify this setting category", "permission_error", "settings_role_denied")
		return
	}
	if d.Secret {
		writeOpenAIError(w, http.StatusBadRequest, "secret values cannot be rolled back (history stores no value); set or revert instead", "invalid_request_error", "secret_rollback_unsupported")
		return
	}
	if payload.ExpectedVersion != nil && *payload.ExpectedVersion < 0 {
		writeOpenAIError(w, http.StatusBadRequest, "expected_version must be a non-negative integer", "invalid_request_error", "bad_expected_version")
		return
	}
	if payload.ExpectedHistoryCount != nil && (*payload.ExpectedHistoryCount < 0 || *payload.ExpectedHistoryCount > 9007199254740991) {
		writeOpenAIError(w, http.StatusBadRequest, "expected_history_count must be a non-negative safe integer", "invalid_request_error", "bad_expected_history_count")
		return
	}
	// Pin current state BEFORE history selection; reading the version afterwards
	// could authorize an older history target against a newer concurrent value.
	current, found, err := s.db.GetAdminSetting(r.Context(), key)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "setting snapshot could not be loaded", "server_error", "rollback_failed")
		return
	}
	version, updatedAt := 0, ""
	if found {
		version, updatedAt = current.Version, current.UpdatedAt
	}
	if (payload.ExpectedVersion != nil && *payload.ExpectedVersion != version) ||
		(payload.ExpectedUpdatedAt != nil && *payload.ExpectedUpdatedAt != updatedAt) {
		writeOpenAIError(w, http.StatusConflict, "setting changed concurrently; reload and review the latest value", "conflict_error", "setting_conflict")
		return
	}
	hist, err := s.db.ListAdminSettingHistory(r.Context(), key, 5)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "setting history could not be loaded", "server_error", "rollback_failed")
		return
	}
	if (payload.ExpectedHistoryID != nil && (len(hist) == 0 || *payload.ExpectedHistoryID != hist[0].ID)) ||
		(payload.ExpectedHistoryCount != nil && (len(hist) == 0 || *payload.ExpectedHistoryCount != hist[0].HistoryCount)) {
		writeOpenAIError(w, http.StatusConflict, "setting history changed concurrently; reload and review the latest value", "conflict_error", "setting_conflict")
		return
	}
	// Random IDs cannot establish commit order for an equal-time history group.
	// Reject ambiguity even if an older event's value and time match after ABA.
	if len(hist) > 1 && sameSettingHistoryInstant(hist[0].ChangedAt, hist[1].ChangedAt) {
		writeOpenAIError(w, http.StatusConflict, "setting history has ambiguous timestamps; review the current value and set an explicit value instead", "conflict_error", "setting_conflict")
		return
	}
	if len(hist) == 0 || strings.TrimSpace(hist[0].OldValueJSON) == "" {
		writeOpenAIError(w, http.StatusBadRequest, "no previous value to roll back to", "invalid_request_error", "no_history")
		return
	}
	// Existing rows and the latest history must describe the same committed write.
	// For an absent row the latest event must be its deletion, not an intervening insert.
	if (found && (hist[0].ChangedAt != current.UpdatedAt || hist[0].NewValueJSON != current.ValueJSON)) ||
		(!found && hist[0].NewValueJSON != "") {
		writeOpenAIError(w, http.StatusConflict, "setting changed concurrently; reload and review the latest value", "conflict_error", "setting_conflict")
		return
	}
	var prev string
	if json.Unmarshal([]byte(hist[0].OldValueJSON), &prev) != nil {
		prev = hist[0].OldValueJSON
	}
	guard := &settingSnapshotGuard{updatedAt: updatedAt, historyID: hist[0].ID, historyCount: hist[0].HistoryCount}
	if err := s.applySettingWriteExpected(r, d, prev, "rollback: "+strings.TrimSpace(payload.Reason), &version, guard); err != nil {
		if errors.Is(err, store.ErrAdminSettingConflict) {
			writeOpenAIError(w, http.StatusConflict, "setting changed concurrently; reload and review the latest value", "conflict_error", "setting_conflict")
		} else if errors.Is(err, errSettingReloadPending) {
			s.auditCommittedSetting(r, "setting.rollback", key, auditJSON(map[string]any{"key": key, "reload_pending": true}))
			writeOpenAIError(w, http.StatusServiceUnavailable, "setting was stored but runtime reload is pending", "server_error", "setting_reload_pending")
		} else {
			writeOpenAIError(w, http.StatusBadRequest, "setting rollback could not be completed", "invalid_request_error", "rollback_failed")
		}
		return
	}
	s.auditCommittedSetting(r, "setting.rollback", key, auditJSON(map[string]any{"key": key}))
	stored, _ := s.loadStoredSettings(r)
	writeJSON(w, http.StatusOK, s.settingView(stored, d))
}

func sameSettingHistoryInstant(left, right string) bool {
	if left == right {
		return true
	}
	first, err := time.Parse(time.RFC3339Nano, left)
	if err != nil {
		return false
	}
	second, err := time.Parse(time.RFC3339Nano, right)
	return err == nil && first.Equal(second)
}
