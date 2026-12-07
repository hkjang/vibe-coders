package proxy

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"vibe-coders/internal/config"
	"vibe-coders/internal/store"
)

const (
	appUIEnabledKey          = "ui.app.enabled"
	appUIDefaultEntryKey     = "ui.app.default_entry"
	appUILegacyFallbackKey   = "ui.app.legacy_fallback"
	appUILegacyEntryKey      = "ui.app.legacy_entry_link"
	appUIFeedbackEnabledKey  = "ui.app.feedback_enabled"
	appUITelemetryEnabledKey = "ui.app.telemetry_enabled"
)

type appUIRuntimeConfig struct {
	Enabled          bool   `json:"enabled"`
	DefaultEntry     string `json:"default_entry"`
	LegacyFallback   bool   `json:"legacy_fallback"`
	LegacyEntryLink  bool   `json:"-"` // Consumed by Legacy navigation, not the React bootstrap.
	FeedbackEnabled  bool   `json:"feedback_enabled"`
	TelemetryEnabled bool   `json:"telemetry_enabled"`
}

type appUIFeature struct {
	FeatureID          string   `json:"feature_id"`
	Title              string   `json:"title"`
	AppPath            string   `json:"app_path"`
	LegacyPath         string   `json:"legacy_path"`
	Status             string   `json:"status"`
	RiskLevel          string   `json:"risk_level"`
	RequiredPermission string   `json:"required_permission"`
	ReadOnly           bool     `json:"read_only"`
	EnabledRoles       []string `json:"enabled_roles"`
	RolloutPercent     int      `json:"rollout_percent"`
	FallbackEnabled    bool     `json:"fallback_enabled"`
	MinimumAPIVersion  string   `json:"minimum_api_version"`
	Available          bool     `json:"available"`
	AvailabilityReason string   `json:"availability_reason,omitempty"`
}

func uiCredentialPrefixes(cfg config.AuthConfig) []string {
	const maximumPrefixes = 64
	candidates := make([]string, 0, 4+len(cfg.HistoricalKeyPrefixes))
	candidates = append(candidates, cfg.APIKeyPrefix, cfg.ServiceKeyPrefix, "vc_sk_", "vc_sa_")
	candidates = append(candidates, cfg.HistoricalKeyPrefixes...)
	prefixes := make([]string, 0, min(len(candidates), maximumPrefixes))
	seen := make(map[string]struct{}, len(candidates))
	for _, prefix := range candidates {
		if prefix == "" || len(prefix) > 512 || !utf8.ValidString(prefix) {
			continue
		}
		if _, exists := seen[prefix]; exists {
			continue
		}
		seen[prefix] = struct{}{}
		prefixes = append(prefixes, prefix)
		if len(prefixes) == maximumPrefixes {
			break
		}
	}
	return prefixes
}

// appUIFeatures is deliberately conservative. New React screens enter as read-only
// previews for a narrow role cohort; every other domain keeps its proven /admin path.
var appUIFeatures = []appUIFeature{
	{FeatureID: "overview", Title: "통합 현황", AppPath: "/app/overview", LegacyPath: "/admin#/dashboard", Status: "preview_read_only", RiskLevel: "low", RequiredPermission: "admin:read", ReadOnly: true, EnabledRoles: []string{"super_admin", "admin", "ops_admin", "ai_admin", "security_admin", "billing_admin", "readonly_admin", "viewer"}, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.80.0"},
	{FeatureID: "me.home", Title: "내 홈", AppPath: "/app/me", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.86.71"},
	{FeatureID: "my.dashboard", Title: "대시보드", AppPath: "/app/console", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "my.playground", Title: "플레이그라운드", AppPath: "/app/console/playground", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "my.keys", Title: "API 키", AppPath: "/app/console/keys", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "my.usage", Title: "사용량", AppPath: "/app/console/usage", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "my.cost", Title: "비용", AppPath: "/app/console/cost", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "my.capacity", Title: "용량", AppPath: "/app/console/capacity", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "my.logs", Title: "로그", AppPath: "/app/console/logs", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "my.spend_limits", Title: "지출 한도", AppPath: "/app/console/limits", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "my.rate_limits", Title: "속도 제한", AppPath: "/app/console/rate-limits", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "my.notices", Title: "공지", AppPath: "/app/console/notices", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "my.feedback", Title: "피드백", AppPath: "/app/console/feedback", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "my.contact", Title: "문의하기", AppPath: "/app/console/contact", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "my.docs", Title: "문서", AppPath: "/app/console/docs", LegacyPath: "/admin#/me", Status: "preview", RiskLevel: "low", RequiredPermission: "", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "team.home", Title: "팀 대시보드", AppPath: "/app/team", LegacyPath: "/admin#/team", Status: "preview", RiskLevel: "low", RequiredPermission: "team:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "gateway.health", Title: "게이트웨이 상태", AppPath: "/app/gateway/health", LegacyPath: "/admin#/routing/health", Status: "preview", RiskLevel: "low", RequiredPermission: "routing:read", ReadOnly: false, EnabledRoles: []string{"super_admin", "admin", "ai_admin"}, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "gateway.providers", Title: "AI 공급자", AppPath: "/app/gateway/providers", LegacyPath: "/admin#/settings", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, EnabledRoles: []string{"super_admin", "admin", "ai_admin"}, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.86.10"},
	{FeatureID: "gateway.models", Title: "모델", AppPath: "/app/gateway/models", LegacyPath: "/admin#/model-contracts", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, EnabledRoles: []string{"super_admin", "admin", "ai_admin"}, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "gateway.chat", Title: "채팅 테스트", AppPath: "/app/gateway/chat", LegacyPath: "/admin#/chat-test", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "routing.rules", Title: "라우팅", AppPath: "/app/routing/rules", LegacyPath: "/admin#/routing", Status: "preview", RiskLevel: "high", RequiredPermission: "routing:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "routing.dynamic", Title: "동적 라우팅", AppPath: "/app/routing/dynamic", LegacyPath: "/admin#/routing", Status: "preview", RiskLevel: "high", RequiredPermission: "routing:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.182"},
	{FeatureID: "observability.requests", Title: "요청 탐색기", AppPath: "/app/observability/requests", LegacyPath: "/admin#/requests", Status: "preview", RiskLevel: "low", RequiredPermission: "admin:read", ReadOnly: false, EnabledRoles: []string{"super_admin", "admin", "ops_admin", "ai_admin", "security_admin", "billing_admin", "readonly_admin"}, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.83.0"},
	{FeatureID: "observability.traces", Title: "추적 탐색기", AppPath: "/app/observability/traces", LegacyPath: "/admin#/llm", Status: "preview_read_only", RiskLevel: "low", RequiredPermission: "admin:read", ReadOnly: true, EnabledRoles: []string{"super_admin", "admin", "ops_admin", "ai_admin", "security_admin", "billing_admin", "readonly_admin"}, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.83.0"},
	{FeatureID: "observability.sessions", Title: "세션 비행기록", AppPath: "/app/observability/sessions", LegacyPath: "/admin#/sessions", Status: "preview", RiskLevel: "low", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "observability.io", Title: "입출력 모니터", AppPath: "/app/observability/io", LegacyPath: "/admin#/requests", Status: "preview", RiskLevel: "low", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.86.62"},
	{FeatureID: "observability.xview", Title: "XView 실시간", AppPath: "/app/observability/xview", LegacyPath: "/admin#/xview", Status: "preview", RiskLevel: "low", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "observability.llm", Title: "LLM 관측", AppPath: "/app/observability/llm", LegacyPath: "/admin#/llm", Status: "preview", RiskLevel: "low", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "observability.probes", Title: "진단 프로브", AppPath: "/app/observability/probes", LegacyPath: "/admin#/journey-probe", Status: "preview", RiskLevel: "low", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "prompts.lab", Title: "프롬프트 실험실", AppPath: "/app/prompts/lab", LegacyPath: "/admin#/prompt-lab", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "prompts.library", Title: "프롬프트 라이브러리", AppPath: "/app/prompts/library", LegacyPath: "/admin#/prompts", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "prompts.regression", Title: "회귀 검증 세트", AppPath: "/app/prompts/regression", LegacyPath: "/admin#/prompt-lab", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.66"},
	{FeatureID: "access.users", Title: "사용자와 팀", AppPath: "/app/access/users", LegacyPath: "/admin#/users", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "access.itsm_sr", Title: "ITSM SR 연동", AppPath: "/app/access/itsm-sr", LegacyPath: "/admin#/users", Status: "preview", RiskLevel: "high", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.189"},
	{FeatureID: "governance.policies", Title: "정책 및 거버넌스", AppPath: "/app/governance/policies", LegacyPath: "/admin#/safety", Status: "preview", RiskLevel: "high", RequiredPermission: "security:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "governance.remediation", Title: "자동 조치", AppPath: "/app/governance/remediation", LegacyPath: "/admin#/remediation", Status: "preview", RiskLevel: "high", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "governance.reports", Title: "운영 리포트", AppPath: "/app/governance/reports", LegacyPath: "/admin#/scorecard", Status: "preview", RiskLevel: "low", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "governance.assets", Title: "AI 자산", AppPath: "/app/governance/assets", LegacyPath: "/admin#/sbom", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "mcp.overview", Title: "MCP 및 에이전트", AppPath: "/app/mcp", LegacyPath: "/admin#/mcp", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "mcp.gateway", Title: "게이트웨이 MCP", AppPath: "/app/mcp-gateway", LegacyPath: "/admin#/gateway-mcp", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "agents.registry", Title: "에이전트", AppPath: "/app/agents/registry", LegacyPath: "/admin#/agents", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "agents.workflows", Title: "워크플로", AppPath: "/app/agents/workflows", LegacyPath: "/admin#/workflows", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "agents.apps", Title: "AI 업무 앱", AppPath: "/app/agents/apps", LegacyPath: "/admin#/apps", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "agents.skills", Title: "스킬", AppPath: "/app/agents/skills", LegacyPath: "/admin#/skills", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "text2sql.overview", Title: "Text2SQL 및 데이터", AppPath: "/app/text2sql", LegacyPath: "/admin#/text2sql", Status: "preview", RiskLevel: "high", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "data.warehouse", Title: "DW 대시보드", AppPath: "/app/data/warehouse", LegacyPath: "/admin#/dwdashboard", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "data.products", Title: "데이터 상품", AppPath: "/app/data/products", LegacyPath: "/admin#/data-products", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "insights.usage", Title: "업무 활용 분석", AppPath: "/app/insights/usage", LegacyPath: "/admin#/dwdashboard", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.186"},
	{FeatureID: "insights.classification", Title: "업무 분류 관리", AppPath: "/app/insights/classification", LegacyPath: "/admin#/dwdashboard", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.186"},
	{FeatureID: "finops.overview", Title: "비용 관리", AppPath: "/app/finops", LegacyPath: "/admin#/billing", Status: "preview", RiskLevel: "medium", RequiredPermission: "costs:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "security.overview", Title: "보안", AppPath: "/app/security", LegacyPath: "/admin#/security", Status: "preview", RiskLevel: "high", RequiredPermission: "security:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "security.dlp", Title: "데이터 유출 방지", AppPath: "/app/dlp", LegacyPath: "/admin#/security", Status: "preview", RiskLevel: "high", RequiredPermission: "security:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.183"},
	{FeatureID: "security.redteam", Title: "레드팀 자동화", AppPath: "/app/redteam", LegacyPath: "/admin#/redteam", Status: "preview", RiskLevel: "high", RequiredPermission: "security:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "security.sandbox", Title: "민감 샌드박스", AppPath: "/app/sandbox", LegacyPath: "/admin#/sandbox", Status: "preview", RiskLevel: "high", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "system.health", Title: "시스템 상태", AppPath: "/app/system/health", LegacyPath: "/admin#/ops-home", Status: "preview_read_only", RiskLevel: "low", RequiredPermission: "admin:read", ReadOnly: true, EnabledRoles: []string{"super_admin", "admin", "ops_admin", "ai_admin", "security_admin", "billing_admin", "readonly_admin"}, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.81.0"},
	{FeatureID: "system.secrets", Title: "비밀키 교체", AppPath: "/app/system/secrets", LegacyPath: "/admin#/settings", Status: "preview", RiskLevel: "critical", RequiredPermission: "admin:write", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.62"},
	{FeatureID: "system.settings", Title: "시스템 설정", AppPath: "/app/system/settings", LegacyPath: "/admin#/settings", Status: "preview", RiskLevel: "critical", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: true, MinimumAPIVersion: "v0.84.0"},
	{FeatureID: "system.support", Title: "공지·문의 관리", AppPath: "/app/system/support", LegacyPath: "/admin#/settings", Status: "preview", RiskLevel: "medium", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.187"},
	{FeatureID: "finops.limits", Title: "한도 관리", AppPath: "/app/finops/limits", LegacyPath: "/admin#/billing", Status: "preview", RiskLevel: "high", RequiredPermission: "admin:read", ReadOnly: false, RolloutPercent: 100, FallbackEnabled: false, MinimumAPIVersion: "v0.86.188"},
}

// appUIImplementedFeatureIDs lists the features this build ships a React screen for.
// It is the server-side half of the same capability boundary the UI enforces in
// src/features/registry.ts: a runtime setting must never promote a route no screen owns.
var appUIImplementedFeatureIDs = map[string]struct{}{
	"overview":                {},
	"me.home":                 {},
	"my.dashboard":            {},
	"my.playground":           {},
	"my.keys":                 {},
	"my.usage":                {},
	"my.cost":                 {},
	"my.capacity":             {},
	"my.logs":                 {},
	"my.spend_limits":         {},
	"my.rate_limits":          {},
	"my.notices":              {},
	"my.feedback":             {},
	"my.contact":              {},
	"my.docs":                 {},
	"team.home":               {},
	"gateway.health":          {},
	"gateway.providers":       {},
	"gateway.models":          {},
	"gateway.chat":            {},
	"routing.rules":           {},
	"routing.dynamic":         {},
	"observability.requests":  {},
	"observability.traces":    {},
	"observability.sessions":  {},
	"observability.io":        {},
	"observability.xview":     {},
	"observability.llm":       {},
	"observability.probes":    {},
	"prompts.lab":             {},
	"prompts.library":         {},
	"prompts.regression":      {},
	"access.users":            {},
	"access.itsm_sr":          {},
	"governance.policies":     {},
	"governance.remediation":  {},
	"governance.reports":      {},
	"governance.assets":       {},
	"mcp.overview":            {},
	"mcp.gateway":             {},
	"agents.registry":         {},
	"agents.workflows":        {},
	"agents.apps":             {},
	"agents.skills":           {},
	"text2sql.overview":       {},
	"data.warehouse":          {},
	"data.products":           {},
	"insights.usage":          {},
	"insights.classification": {},
	"finops.overview":         {},
	"security.overview":       {},
	"security.dlp":            {},
	"security.redteam":        {},
	"security.sandbox":        {},
	"system.health":           {},
	"system.secrets":          {},
	"system.settings":         {},
	"system.support":          {},
	"finops.limits":           {},
}

func appUIEnv(name, fallback string) string {
	if value, ok := os.LookupEnv(name); ok {
		return strings.TrimSpace(value)
	}
	return fallback
}

func validateAppUIPath(value string) error {
	value = strings.TrimSpace(value)
	lower := strings.ToLower(value)
	if strings.Contains(value, "\\") || strings.ContainsAny(value, "\r\n\x00") ||
		strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") || strings.Contains(lower, "%00") {
		return fmt.Errorf("must be an internal /app path")
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || strings.HasPrefix(value, "//") {
		return fmt.Errorf("must be an internal /app path without query or fragment")
	}
	if u.Path != "/app" && !strings.HasPrefix(u.Path, "/app/") {
		return fmt.Errorf("must start with /app/")
	}
	cleanPath := path.Clean(u.Path)
	if strings.HasSuffix(u.Path, "/") && cleanPath != "/" {
		cleanPath += "/"
	}
	if cleanPath != u.Path {
		return fmt.Errorf("must be a normalized internal /app path")
	}
	for _, feature := range appUIFeatures {
		if cleanPath == feature.AppPath {
			return nil
		}
	}
	return fmt.Errorf("must match a registered /app feature path")
}

func validateAppUIStatus(value string) error {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "hidden", "legacy", "preview_read_only", "preview", "stable", "deprecated", "retired":
		return nil
	default:
		return fmt.Errorf("must be hidden|legacy|preview_read_only|preview|stable|deprecated|retired")
	}
}

func validateAppUIRoles(value string) error {
	for _, role := range strings.Split(value, ",") {
		role = strings.TrimSpace(role)
		if role == "" {
			continue
		}
		for _, r := range role {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' && r != '.' {
				return fmt.Errorf("roles must contain only lowercase letters, numbers, dot, dash, or underscore")
			}
		}
	}
	return nil
}

func appUIFeatureSettingDefs() []settingDef {
	defs := make([]settingDef, 0, len(appUIFeatures)*4)
	for _, feature := range appUIFeatures {
		prefix := "ui.app.feature." + feature.FeatureID
		defs = append(defs,
			settingDef{Key: prefix + ".status", Category: "ui.app.features", Type: stString, validate: validateAppUIStatus, envValue: func(config.Config) string { return feature.Status }},
			settingDef{Key: prefix + ".roles", Category: "ui.app.features", Type: stCSV, validate: validateAppUIRoles, envValue: func(config.Config) string { return strings.Join(feature.EnabledRoles, ",") }},
			settingDef{Key: prefix + ".rollout", Category: "ui.app.features", Type: stInt, validate: func(value string) error {
				n, err := strconv.Atoi(strings.TrimSpace(value))
				if err != nil || n < 0 || n > 100 {
					return fmt.Errorf("must be an integer between 0 and 100")
				}
				return nil
			}, envValue: func(config.Config) string { return strconv.Itoa(feature.RolloutPercent) }},
			settingDef{Key: prefix + ".readonly", Category: "ui.app.features", Type: stBool, envValue: func(config.Config) string { return strconv.FormatBool(feature.ReadOnly) }},
		)
	}
	return defs
}

func init() {
	for _, feature := range appUIFeatures {
		prefix := "ui.app.feature." + feature.FeatureID
		settingDescriptions[prefix+".status"] = feature.Title + "의 Legacy/Preview/Stable 전환 상태."
		settingDescriptions[prefix+".roles"] = feature.Title + " Preview를 사용할 수 있는 역할 목록(CSV)."
		settingDescriptions[prefix+".rollout"] = feature.Title + "의 사용자 점진 배포 비율(0~100)."
		settingDescriptions[prefix+".readonly"] = feature.Title + " 신규 화면의 읽기 전용 강제 여부."
	}
}

func (s *Server) appUIConf() appUIRuntimeConfig {
	if value := s.appUIRuntime.Load(); value != nil {
		return *value
	}
	return appUIRuntimeConfig{Enabled: true, DefaultEntry: "/app/overview", LegacyFallback: true}
}

func (s *Server) reloadAppUIRuntime(stored map[string]store.AdminSetting) {
	get := func(key string) string {
		def, ok := settingDefByKey(key)
		if !ok {
			return ""
		}
		value, _, _ := s.effectiveSettingValue(stored, def)
		return strings.TrimSpace(value)
	}
	boolValue := func(key string, fallback bool) bool {
		value, err := strconv.ParseBool(get(key))
		if err != nil {
			return fallback
		}
		return value
	}
	entry := get(appUIDefaultEntryKey)
	if validateAppUIPath(entry) != nil {
		entry = "/app/overview"
	}
	conf := appUIRuntimeConfig{
		Enabled:          boolValue(appUIEnabledKey, true),
		DefaultEntry:     entry,
		LegacyFallback:   boolValue(appUILegacyFallbackKey, true),
		LegacyEntryLink:  boolValue(appUILegacyEntryKey, false),
		FeedbackEnabled:  boolValue(appUIFeedbackEnabledKey, false),
		TelemetryEnabled: boolValue(appUITelemetryEnabledKey, false),
	}
	s.appUIRuntime.Store(&conf)
}

func effectiveAppUIFeatures(stored map[string]store.AdminSetting, s *Server, userID, role string, scopes []string, authenticated bool) []appUIFeature {
	return effectiveAppUIFeaturesWithFallback(stored, s, userID, role, scopes, authenticated, s.appUIConf().LegacyFallback)
}

// A privacy-sensitive intake must use the current shared DB decision rather than
// the pod's eventually convergent runtime snapshot.
func effectiveAppUIFeaturesWithFallback(stored map[string]store.AdminSetting, s *Server, userID, role string, scopes []string, authenticated, legacyFallback bool) []appUIFeature {
	out := make([]appUIFeature, 0, len(appUIFeatures))
	for _, base := range appUIFeatures {
		feature := base
		feature.EnabledRoles = append([]string{}, base.EnabledRoles...)
		prefix := "ui.app.feature." + feature.FeatureID
		if def, ok := settingDefByKey(prefix + ".status"); ok {
			if value, _, _ := s.effectiveSettingValue(stored, def); value != "" {
				feature.Status = strings.ToLower(strings.TrimSpace(value))
			}
		}
		if def, ok := settingDefByKey(prefix + ".roles"); ok {
			if value, _, _ := s.effectiveSettingValue(stored, def); strings.TrimSpace(value) != "" {
				feature.EnabledRoles = splitCSV(value)
			}
		}
		if def, ok := settingDefByKey(prefix + ".rollout"); ok {
			if value, _, _ := s.effectiveSettingValue(stored, def); value != "" {
				if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && n >= 0 && n <= 100 {
					feature.RolloutPercent = n
				}
			}
		}
		if def, ok := settingDefByKey(prefix + ".readonly"); ok {
			if value, _, _ := s.effectiveSettingValue(stored, def); value != "" {
				if b, err := strconv.ParseBool(strings.TrimSpace(value)); err == nil {
					feature.ReadOnly = b
				}
			}
		}
		feature.Available, feature.AvailabilityReason = appUIFeatureAvailable(feature, userID, role, scopes, authenticated)
		if feature.Status != "retired" && !feature.Available && feature.FallbackEnabled && legacyFallback && feature.LegacyPath != "" &&
			(feature.AvailabilityReason == "role_not_enabled" || feature.AvailabilityReason == "outside_rollout") {
			feature.Status = "legacy"
			feature.ReadOnly = true
			feature.Available = true
			feature.AvailabilityReason = "legacy_fallback"
		}
		if feature.Status == "legacy" && feature.Available && (!legacyFallback || !feature.FallbackEnabled || feature.LegacyPath == "") {
			feature.Available = false
			feature.AvailabilityReason = "legacy_fallback_disabled"
		}
		if !appUIFeatureImplemented(feature.FeatureID) && feature.Available {
			switch {
			case feature.Status == "retired":
				feature.Available = false
				feature.AvailabilityReason = "ui_not_implemented"
			case feature.Status == "legacy":
				// The common Legacy gate above has already validated this bridge.
			case legacyFallback && feature.FallbackEnabled && feature.LegacyPath != "":
				feature.Status = "legacy"
				feature.ReadOnly = true
				feature.AvailabilityReason = "ui_not_implemented"
			default:
				feature.Available = false
				feature.AvailabilityReason = "ui_not_implemented"
			}
		}
		out = append(out, feature)
	}
	return out
}

func appUIFeatureImplemented(featureID string) bool {
	_, ok := appUIImplementedFeatureIDs[featureID]
	return ok
}

func appUIFeatureAvailable(feature appUIFeature, userID, role string, scopes []string, authenticated bool) (bool, string) {
	if feature.Status == "hidden" {
		return false, "feature_hidden"
	}
	if !authenticated {
		return false, "authentication_required"
	}
	if feature.RequiredPermission != "" && !hasScope(scopes, feature.RequiredPermission) {
		return false, "permission_denied"
	}
	if strings.HasPrefix(feature.Status, "preview") && len(feature.EnabledRoles) > 0 && !hasScope(feature.EnabledRoles, role) {
		return false, "role_not_enabled"
	}
	if feature.RolloutPercent < 100 {
		if feature.RolloutPercent <= 0 || appUIRolloutBucket(userID, feature.FeatureID) >= feature.RolloutPercent {
			return false, "outside_rollout"
		}
	}
	return true, ""
}

func appUIRolloutBucket(userID, featureID string) int {
	sum := sha256.Sum256([]byte(userID + "\x00" + featureID))
	return int(uint16(sum[0])<<8|uint16(sum[1])) % 100
}

type appUIBootstrapUser struct {
	ID          string   `json:"id"`
	Email       string   `json:"email"`
	Name        string   `json:"name,omitempty"`
	Role        string   `json:"role"`
	Roles       []string `json:"roles"`
	TeamID      string   `json:"team_id"`
	Scopes      []string `json:"scopes"`
	DefaultHome string   `json:"default_home"`
}

func secureTokenEqual(left, right string) bool {
	return len(left) == len(right) && subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

func (s *Server) appUIBootstrapIdentity(r *http.Request) (*appUIBootstrapUser, bool, bool) {
	token := bearerToken(r.Header.Get("Authorization"))
	if s.cfg.Auth.Enabled {
		if token == "" {
			return nil, false, true
		}
		claims, ok := s.currentAccessClaims(r)
		if !ok {
			return nil, false, false
		}
		return &appUIBootstrapUser{ID: claims.Subject, Email: claims.Email, Name: s.accountDisplayName(r.Context(), claims.Subject), Role: claims.Role, Roles: []string{claims.Role}, TeamID: claims.TeamID, Scopes: append([]string{}, claims.Scopes...), DefaultHome: resolveHome(claims.Role, claims.Scopes)}, true, true
	}

	legacyRequired := s.cfg.Auth.AdminToken != "" || s.cfg.Auth.AdminReadonlyToken != ""
	if legacyRequired && token == "" {
		return nil, false, true
	}
	role := "super_admin"
	if legacyRequired {
		switch {
		case s.cfg.Auth.AdminToken != "" && secureTokenEqual(token, s.cfg.Auth.AdminToken):
			role = "super_admin"
		case s.cfg.Auth.AdminReadonlyToken != "" && secureTokenEqual(token, s.cfg.Auth.AdminReadonlyToken):
			role = "readonly_admin"
		default:
			return nil, false, false
		}
	}
	scopes := scopesForRole(role)
	return &appUIBootstrapUser{ID: "legacy-admin", Email: "", Role: role, Roles: []string{role}, Scopes: scopes, DefaultHome: resolveHome(role, scopes)}, true, true
}

// handleAdminUIBootstrap aggregates existing auth, permission, migration, and minimum
// health information. It does not introduce separate business logic for the React UI.
func (s *Server) handleAdminUIBootstrap(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	user, authenticated, valid := s.appUIBootstrapIdentity(r)
	if !valid {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid access token", "invalid_request_error", "invalid_access_token")
		return
	}
	stored, err := s.loadStoredSettings(r)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "failed to load UI settings", "server_error", "ui_bootstrap_failed")
		return
	}
	role, userID := "", ""
	scopes := []string{}
	roles := []string{}
	if user != nil {
		role, userID = user.Role, user.ID
		scopes = append(scopes, user.Scopes...)
		roles = append(roles, user.Roles...)
	}
	var preview *appUIViewPreview
	if r.URL.Query().Has(appUIViewAsRoleParam) {
		var status int
		var code, message string
		preview, status, code, message = s.appUIViewPreviewFor(r, stored, userID, scopes, authenticated)
		if preview == nil {
			errorType := "invalid_request_error"
			if status >= http.StatusInternalServerError {
				errorType = "server_error"
			}
			writeOpenAIError(w, status, message, errorType, code)
			return
		}
	}
	uiConfig := s.appUIConf()
	features := effectiveAppUIFeatures(stored, s, userID, role, scopes, authenticated)
	allowedFeatures := make([]string, 0, len(features))
	legacyRouteMap := map[string]string{}
	for _, feature := range features {
		if feature.Available {
			allowedFeatures = append(allowedFeatures, feature.FeatureID)
			if uiConfig.LegacyFallback && feature.Status != "retired" && feature.LegacyPath != "" && feature.FallbackEnabled {
				legacyRouteMap[feature.AppPath] = feature.LegacyPath
			}
		}
	}
	kc := s.keycloakConfig()
	mode := "open"
	if s.cfg.Auth.Enabled {
		mode = "session"
	} else if s.cfg.Auth.AdminToken != "" || s.cfg.Auth.AdminReadonlyToken != "" {
		mode = "legacy_token"
	}
	status := "healthy"
	if err := s.db.Ping(r.Context()); err != nil {
		status = "degraded"
	}
	response := map[string]any{
		"backend_version": AppVersion,
		"ui_version":      AppVersion,
		"api_version":     "v1",
		"ui":              uiConfig,
		"authentication": map[string]any{
			"enabled": s.cfg.Auth.Enabled, "authenticated": authenticated, "mode": mode,
			"keycloak_enabled": kc.Enabled, "allow_local_login": !kc.Enabled || kc.AllowLocalLogin,
			"auto_login":          kc.Enabled && kc.AutoLogin,
			"sso_login_url":       "/auth/keycloak/login",
			"credential_prefixes": uiCredentialPrefixes(s.cfg.Auth),
		},
		"user":  user,
		"roles": roles,
		// Some server rules are decided by role rather than by scope, so a client
		// cannot derive them from "permissions". Report them here instead of
		// letting a screen discover them from a 403 after the operator clicks.
		"capabilities": map[string]any{
			"raw_prompt_view": s.canViewRawPrompts(r),
			// Navigation support only; existing request APIs still enforce authentication and scope.
			"legacy_request_detail":         true,
			"legacy_request_direct_detail":  true,
			"legacy_provider_detail":        true,
			"legacy_prompt_library":         true,
			"legacy_model_detail":           true,
			"legacy_text2sql_schema_detail": true,
			"legacy_work_app_detail":        true,
			"legacy_workflow_detail":        true,
			"legacy_skill_detail":           true,
			"legacy_policy_detail":          true,
			"legacy_skill_reference_detail": true,
			"legacy_session_detail":         true,
			"legacy_access_detail":          true,
			"legacy_routing_rule_detail":    true,
			"legacy_request_filters":        true,
		},
		"permissions":        scopes,
		"allowed_features":   allowedFeatures,
		"migration_registry": features,
		"system_status":      map[string]any{"status": status},
		"legacy_route_map":   legacyRouteMap,
	}
	if preview != nil {
		response["preview"] = preview
	}
	writeJSON(w, http.StatusOK, response)
}

// accountDisplayName is the name the console greets a signed-in user with. The access
// token carries no name, so it is read from the account (one primary-key lookup per
// bootstrap). An unknown account or a read failure yields "", and the console then
// falls back to the e-mail's local part.
func (s *Server) accountDisplayName(ctx context.Context, userID string) string {
	if userID == "" || s.db == nil {
		return ""
	}
	user, ok, err := s.db.AuthUserByID(ctx, userID)
	if err != nil || !ok {
		return ""
	}
	return strings.TrimSpace(user.Name)
}
