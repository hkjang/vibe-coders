package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"vibe-coders/internal/store"
)

// ITSM SR policy for API key issuance (docs/ADMIN_GUIDE.md, "ITSM SR 연동").
//
// Administrators decide whether an ITSM service request number is required, on which
// issue routes, how it is checked against the ITSM (URL, method, credential, where the
// approval flag sits in the JSON answer) and which other values of the answer are read
// ("return fields"), recorded on the key and optionally applied to it. Applying a value
// only ever narrows the key: a smaller limit, an intersection of permissions, an
// earlier expiry.

// Issue routes an SR can be required on. They match api_keys.created_via.
const (
	srRouteAdminConsole  = store.APIKeyIssuedAdminConsole
	srRouteSelfService   = store.APIKeyIssuedSelfService
	srRouteServiceAcct   = store.APIKeyIssuedServiceAcct
	srRouteAPI           = store.APIKeyIssuedAPI
	itsmSRMaxFields      = 20
	itsmSRMaxValueMap    = 100
	itsmSRNumberMaxRunes = 64
)

var itsmSRRoutes = []string{srRouteAdminConsole, srRouteSelfService, srRouteServiceAcct, srRouteAPI}

// Field application targets.
const (
	srApplyNone          = "none"
	srApplyRPM           = "rpm"
	srApplyTPM           = "tpm"
	srApplyDailyTokens   = "daily_tokens"
	srApplyMonthlyTokens = "monthly_tokens"
	srApplyDailyKRW      = "daily_krw"
	srApplyMonthlyKRW    = "monthly_krw"
	srApplyBudgetKRW     = "budget_krw"
	srApplyScopes        = "scopes"
	srApplyModels        = "allowed_models"
	srApplyExpiresAt     = "expires_at"
	srApplyExpiresInDays = "expires_in_days"
)

// srApplyType is the field type each target accepts.
var srApplyType = map[string]string{
	srApplyRPM: "number", srApplyTPM: "number", srApplyDailyTokens: "number", srApplyMonthlyTokens: "number",
	srApplyDailyKRW: "number", srApplyMonthlyKRW: "number", srApplyBudgetKRW: "number", srApplyExpiresInDays: "number",
	srApplyScopes: "list", srApplyModels: "list", srApplyExpiresAt: "string",
}

var (
	itsmSRFieldKeyRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	itsmSRParamRe    = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)
	itsmSRHeaderRe   = regexp.MustCompile(`^[A-Za-z0-9\-]{1,64}$`)
	itsmSRSchemeRe   = regexp.MustCompile(`^[A-Za-z0-9_.\-]{0,32}$`)
)

type itsmSRAuth struct {
	Enabled bool   `json:"enabled"`
	Header  string `json:"header"`
	Scheme  string `json:"scheme"`
	// KeySet is response-only: whether a credential is stored. Never the credential.
	KeySet bool `json:"key_set"`
}

type itsmSRVerify struct {
	Enabled       bool       `json:"enabled"`
	URL           string     `json:"url"`
	Method        string     `json:"method"`
	SRParam       string     `json:"sr_param"`
	SendRequester bool       `json:"send_requester"`
	TimeoutMS     int        `json:"timeout_ms"`
	ResultPath    string     `json:"result_path"`
	MessagePath   string     `json:"message_path"`
	OnError       string     `json:"on_error"`
	Auth          itsmSRAuth `json:"auth"`
}

type itsmSRField struct {
	Key      string            `json:"key"`
	Label    string            `json:"label"`
	Path     string            `json:"path"`
	Type     string            `json:"type"`
	Required bool              `json:"required"`
	Apply    string            `json:"apply"`
	ValueMap map[string]string `json:"value_map,omitempty"`
}

type itsmSRConfig struct {
	Required     bool          `json:"required"`
	Routes       []string      `json:"routes"`
	Label        string        `json:"label"`
	Placeholder  string        `json:"placeholder"`
	HelpText     string        `json:"help_text"`
	Pattern      string        `json:"pattern"`
	UniqueActive bool          `json:"unique_active"`
	Verify       itsmSRVerify  `json:"verify"`
	Fields       []itsmSRField `json:"fields"`
}

func defaultITSMSRConfig(required bool) itsmSRConfig {
	return itsmSRConfig{
		Required:    required,
		Routes:      append([]string(nil), itsmSRRoutes...),
		Label:       "ITSM SR 번호",
		Placeholder: "예: SR-2026-000123",
		Verify: itsmSRVerify{
			Method: http.MethodGet, SRParam: "sr_id", TimeoutMS: 5000,
			ResultPath: "result", MessagePath: "message", OnError: "reject",
			Auth: itsmSRAuth{Header: "Authorization", Scheme: "Bearer"},
		},
		Fields: []itsmSRField{},
	}
}

// normalized trims text, fills blanks that have a default and orders routes, so equal
// policies serialise equally. It does not validate.
func (c itsmSRConfig) normalized() itsmSRConfig {
	def := defaultITSMSRConfig(c.Required)
	c.Label = strings.TrimSpace(c.Label)
	if c.Label == "" {
		c.Label = def.Label
	}
	c.Placeholder = strings.TrimSpace(c.Placeholder)
	c.HelpText = strings.TrimSpace(c.HelpText)
	c.Pattern = strings.TrimSpace(c.Pattern)
	seen := map[string]bool{}
	for _, route := range c.Routes {
		seen[strings.TrimSpace(route)] = true
	}
	routes := []string{}
	for _, route := range itsmSRRoutes {
		if seen[route] {
			routes = append(routes, route)
			delete(seen, route)
		}
	}
	for route := range seen {
		if route != "" {
			routes = append(routes, route) // kept so validation can name it
		}
	}
	c.Routes = routes
	v := &c.Verify
	v.URL = strings.TrimSpace(v.URL)
	v.Method = strings.ToUpper(strings.TrimSpace(v.Method))
	if v.Method == "" {
		v.Method = def.Verify.Method
	}
	v.SRParam = strings.TrimSpace(v.SRParam)
	if v.SRParam == "" {
		v.SRParam = def.Verify.SRParam
	}
	if v.TimeoutMS == 0 {
		v.TimeoutMS = def.Verify.TimeoutMS
	}
	v.ResultPath = strings.TrimSpace(v.ResultPath)
	if v.ResultPath == "" {
		v.ResultPath = def.Verify.ResultPath
	}
	v.MessagePath = strings.TrimSpace(v.MessagePath)
	v.OnError = strings.ToLower(strings.TrimSpace(v.OnError))
	if v.OnError == "" {
		v.OnError = def.Verify.OnError
	}
	v.Auth.Header = strings.TrimSpace(v.Auth.Header)
	if v.Auth.Header == "" {
		v.Auth.Header = def.Verify.Auth.Header
	}
	v.Auth.Scheme = strings.TrimSpace(v.Auth.Scheme)
	fields := make([]itsmSRField, 0, len(c.Fields))
	for _, f := range c.Fields {
		f.Key = strings.TrimSpace(f.Key)
		f.Label = strings.TrimSpace(f.Label)
		f.Path = strings.TrimSpace(f.Path)
		f.Type = strings.ToLower(strings.TrimSpace(f.Type))
		f.Apply = strings.ToLower(strings.TrimSpace(f.Apply))
		if f.Apply == "" {
			f.Apply = srApplyNone
		}
		if len(f.ValueMap) > 0 {
			cleaned := make(map[string]string, len(f.ValueMap))
			for k, val := range f.ValueMap {
				k, val = strings.TrimSpace(k), strings.TrimSpace(val)
				if k != "" {
					cleaned[k] = val
				}
			}
			f.ValueMap = cleaned
		}
		if len(f.ValueMap) == 0 {
			f.ValueMap = nil
		}
		fields = append(fields, f)
	}
	c.Fields = fields
	return c
}

// requiredOn reports whether an SR is mandatory on the route.
func (c itsmSRConfig) requiredOn(route string) bool {
	if !c.Required {
		return false
	}
	for _, r := range c.Routes {
		if r == route {
			return true
		}
	}
	return false
}

func hasControlOrInvisible(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

func checkText(name, value string, min, max int) error {
	n := utf8.RuneCountInString(value)
	if n < min || n > max {
		if min > 0 {
			return fmt.Errorf("%s은(는) %d~%d자여야 합니다", name, min, max)
		}
		return fmt.Errorf("%s은(는) %d자를 넘을 수 없습니다", name, max)
	}
	if hasControlOrInvisible(value) {
		return fmt.Errorf("%s에 제어 문자나 보이지 않는 문자를 쓸 수 없습니다", name)
	}
	return nil
}

// validJSONPath accepts a dotted path of non-empty segments ("data.items.0.ok").
func validJSONPath(path string) bool {
	if path == "" || len(path) > 200 || hasControlOrInvisible(path) {
		return false
	}
	for _, seg := range strings.Split(path, ".") {
		if strings.TrimSpace(seg) == "" || seg != strings.TrimSpace(seg) {
			return false
		}
	}
	return true
}

// validateITSMSRCheckURL accepts an absolute http(s) URL with a host and no embedded
// credentials; "{sr}" may appear anywhere and is replaced per call.
func validateITSMSRCheckURL(raw string) error {
	if len(raw) > 2048 || hasControlOrInvisible(raw) || strings.ContainsAny(raw, " \t") {
		return errors.New("확인 URL에 공백·제어 문자를 쓸 수 없고 2048자를 넘을 수 없습니다")
	}
	u, err := url.Parse(strings.ReplaceAll(raw, "{sr}", "SR"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("확인 URL은 http:// 또는 https:// 로 시작하는 절대 주소여야 합니다")
	}
	if u.User != nil {
		return errors.New("확인 URL에 사용자 이름·비밀번호를 넣지 마세요. 인증 키 설정을 쓰세요")
	}
	if u.Fragment != "" {
		return errors.New("확인 URL에 # 조각을 쓸 수 없습니다")
	}
	return nil
}

var itsmSRForbiddenHeaders = map[string]bool{
	"host": true, "content-length": true, "content-type": true, "transfer-encoding": true,
	"connection": true, "upgrade": true, "te": true, "trailer": true, "keep-alive": true,
	"proxy-connection": true, "accept": true, "user-agent": true,
}

// validate reports the first problem of a normalized policy. authKeyAvailable says
// whether a credential is stored or being set with it.
func (c itsmSRConfig) validate(authKeyAvailable bool) error {
	for _, route := range c.Routes {
		known := false
		for _, r := range itsmSRRoutes {
			known = known || r == route
		}
		if !known {
			return fmt.Errorf("알 수 없는 발급 경로입니다: %s", route)
		}
	}
	if err := checkText("입력란 이름", c.Label, 1, 40); err != nil {
		return err
	}
	if err := checkText("입력 예시", c.Placeholder, 0, 80); err != nil {
		return err
	}
	if err := checkText("안내 문구", c.HelpText, 0, 300); err != nil {
		return err
	}
	if len(c.Pattern) > 200 {
		return errors.New("형식 정규식은 200자를 넘을 수 없습니다")
	}
	if c.Pattern != "" {
		if _, err := regexp.Compile(c.Pattern); err != nil {
			return fmt.Errorf("형식 정규식이 올바르지 않습니다: %v", err)
		}
	}
	v := c.Verify
	if v.URL != "" {
		if err := validateITSMSRCheckURL(v.URL); err != nil {
			return err
		}
	}
	if v.Enabled && v.URL == "" {
		return errors.New("ITSM 확인을 켜려면 확인 URL이 필요합니다")
	}
	if v.Method != http.MethodGet && v.Method != http.MethodPost {
		return errors.New("호출 방식은 GET 또는 POST 여야 합니다")
	}
	if !itsmSRParamRe.MatchString(v.SRParam) {
		return errors.New("SR 매개변수 이름은 영문·숫자·_ . - 로 1~64자여야 합니다")
	}
	if v.TimeoutMS < 500 || v.TimeoutMS > 30000 {
		return errors.New("시간 제한은 500~30000ms 사이여야 합니다")
	}
	if !validJSONPath(v.ResultPath) {
		return errors.New("승인 여부(result) 경로가 올바르지 않습니다. 점으로 구분한 이름(예: data.result)을 쓰세요")
	}
	if v.MessagePath != "" && !validJSONPath(v.MessagePath) {
		return errors.New("메시지 경로가 올바르지 않습니다")
	}
	if v.OnError != "reject" && v.OnError != "allow" {
		return errors.New("연결 실패 시 동작은 reject 또는 allow 여야 합니다")
	}
	if !itsmSRHeaderRe.MatchString(v.Auth.Header) || itsmSRForbiddenHeaders[strings.ToLower(v.Auth.Header)] {
		return errors.New("인증 헤더 이름이 올바르지 않거나 쓸 수 없는 헤더입니다")
	}
	if !itsmSRSchemeRe.MatchString(v.Auth.Scheme) {
		return errors.New("인증 방식(scheme)은 영문·숫자·_ . - 로 32자 이하여야 합니다")
	}
	if v.Enabled && v.Auth.Enabled && !authKeyAvailable {
		return errors.New("인증을 켜려면 인증 키를 입력하세요")
	}
	if len(c.Fields) > itsmSRMaxFields {
		return fmt.Errorf("반환 필드는 %d개까지 정의할 수 있습니다", itsmSRMaxFields)
	}
	keys := map[string]bool{}
	targets := map[string]string{}
	for i, f := range c.Fields {
		name := fmt.Sprintf("반환 필드 %d", i+1)
		if !itsmSRFieldKeyRe.MatchString(f.Key) {
			return fmt.Errorf("%s: 키는 영문 소문자로 시작하고 소문자·숫자·_ 로 40자 이하여야 합니다", name)
		}
		if keys[f.Key] {
			return fmt.Errorf("%s: 키 %q 가 중복되었습니다", name, f.Key)
		}
		keys[f.Key] = true
		if err := checkText(name+" 이름", f.Label, 1, 40); err != nil {
			return err
		}
		if !validJSONPath(f.Path) {
			return fmt.Errorf("%s: 응답 경로가 올바르지 않습니다", name)
		}
		switch f.Type {
		case "string", "number", "boolean", "list":
		default:
			return fmt.Errorf("%s: 형식은 string, number, boolean, list 중 하나여야 합니다", name)
		}
		if f.Apply != srApplyNone {
			want, ok := srApplyType[f.Apply]
			if !ok {
				return fmt.Errorf("%s: 알 수 없는 적용 대상입니다: %s", name, f.Apply)
			}
			if want != f.Type {
				return fmt.Errorf("%s: 적용 대상 %s 에는 %s 형식만 쓸 수 있습니다", name, f.Apply, want)
			}
			if other, dup := targets[f.Apply]; dup {
				return fmt.Errorf("%s: 적용 대상 %s 는 이미 %q 필드가 씁니다", name, f.Apply, other)
			}
			targets[f.Apply] = f.Key
		}
		if (srApplyExpiresAt == f.Apply || srApplyExpiresInDays == f.Apply) && targets[srApplyExpiresAt] != "" && targets[srApplyExpiresInDays] != "" {
			return fmt.Errorf("%s: 만료일과 만료 일수는 함께 쓸 수 없습니다", name)
		}
		if len(f.ValueMap) > itsmSRMaxValueMap {
			return fmt.Errorf("%s: 값 변환은 %d개까지입니다", name, itsmSRMaxValueMap)
		}
		if len(f.ValueMap) > 0 && f.Type != "string" && f.Type != "list" {
			return fmt.Errorf("%s: 값 변환은 string, list 형식에만 쓸 수 있습니다", name)
		}
		for k, val := range f.ValueMap {
			if utf8.RuneCountInString(k) > 200 || utf8.RuneCountInString(val) > 200 || hasControlOrInvisible(k) || hasControlOrInvisible(val) {
				return fmt.Errorf("%s: 값 변환 항목은 200자 이하이고 제어 문자가 없어야 합니다", name)
			}
		}
	}
	return nil
}

// itsmSRState is the effective policy and its credential.
type itsmSRState struct {
	Config    itsmSRConfig
	AuthKey   string
	AuthKeyOK bool // the stored credential could be read
	Record    store.ITSMSRConfigRecord
	Stored    bool
}

// loadITSMSR reads the stored policy, or the default when none was saved. Issuance is
// rare, so it reads the database every time and every instance sees a save at once.
func (s *Server) loadITSMSR(ctx context.Context) (itsmSRState, error) {
	rec, found, err := s.db.GetITSMSRConfig(ctx)
	if err != nil {
		return itsmSRState{}, err
	}
	if !found {
		return itsmSRState{Config: defaultITSMSRConfig(s.cfg.ITSM.SRRequired).normalized(), AuthKeyOK: true}, nil
	}
	cfg := defaultITSMSRConfig(s.cfg.ITSM.SRRequired)
	cfg.Fields = nil
	if err := json.Unmarshal([]byte(rec.ConfigJSON), &cfg); err != nil {
		return itsmSRState{}, fmt.Errorf("decode stored ITSM SR config: %w", err)
	}
	state := itsmSRState{Config: cfg.normalized(), Record: rec, Stored: true, AuthKeyOK: true}
	if rec.AuthKeyEnc != "" {
		plain, err := s.secrets.Load().Decrypt(rec.AuthKeyEnc)
		if err != nil {
			state.AuthKeyOK = false
		} else {
			state.AuthKey = plain
		}
	}
	// The credential is only usable for the host it was entered for.
	if state.AuthKey != "" && (rec.AuthKeyHost == "" || itsmSRHostOf(state.Config.Verify.URL) != rec.AuthKeyHost) {
		state.AuthKey = ""
	}
	state.Config.Verify.Auth.KeySet = rec.AuthKeyEnc != ""
	return state, nil
}

func (s *Server) itsmSRConfigResponse(state itsmSRState) map[string]any {
	source := "default"
	if state.Stored {
		source = "db"
	}
	return map[string]any{
		"config": state.Config, "version": state.Record.Version, "source": source,
		"updated_by": state.Record.UpdatedBy, "updated_at": state.Record.UpdatedAt,
	}
}

// srPolicyView is what an issue form needs: whether the SR is required on the form's
// route and how to label it. Check URLs, credentials and paths stay server-side.
func srPolicyView(cfg itsmSRConfig, route string) map[string]any {
	required := []string{}
	if cfg.Required {
		required = append(required, cfg.Routes...)
	}
	fields := make([]map[string]any, 0, len(cfg.Fields))
	for _, f := range cfg.Fields {
		fields = append(fields, map[string]any{"key": f.Key, "label": f.Label, "apply": f.Apply})
	}
	return map[string]any{
		"required": cfg.requiredOn(route), "required_routes": required,
		"label": cfg.Label, "placeholder": cfg.Placeholder, "help_text": cfg.HelpText, "pattern": cfg.Pattern,
		"verify_enabled": cfg.Verify.Enabled, "unique_active": cfg.UniqueActive, "fields": fields,
	}
}

// srPolicyFor reads the policy for a list response; a failed read is reported as
// required on every route so a form never hides a mandatory field.
func (s *Server) srPolicyFor(ctx context.Context, route string) map[string]any {
	state, err := s.loadITSMSR(ctx)
	if err != nil {
		cfg := defaultITSMSRConfig(true).normalized()
		return srPolicyView(cfg, route)
	}
	return srPolicyView(state.Config, route)
}

// adminIssueRoute is the route an /admin/api-keys issue is recorded under.
func (s *Server) adminIssueRoute(r *http.Request, serviceAccount bool) string {
	return s.adminAPIKeyIssuer(r, serviceAccount).Via
}

// handleITSMSRConfig serves GET/PUT /admin/itsm-sr/config.
func (s *Server) handleITSMSRConfig(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	switch r.Method {
	case http.MethodGet:
		state, err := s.loadITSMSR(r.Context())
		if err != nil {
			writeOpenAIError(w, http.StatusServiceUnavailable, "ITSM SR 설정을 읽지 못했습니다", "server_error", "itsm_sr_config_unavailable")
			return
		}
		writeJSON(w, http.StatusOK, s.itsmSRConfigResponse(state))
	case http.MethodPut:
		if claims, ok := s.currentAccessClaims(r); ok && claims.Role == "team_admin" {
			writeOpenAIError(w, http.StatusForbidden, "team_admin cannot change the ITSM SR policy", "permission_error", "scope_denied")
			return
		}
		var payload struct {
			Config          *itsmSRConfig `json:"config"`
			ExpectedVersion *int          `json:"expected_version"`
			AuthKey         *string       `json:"auth_key"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&payload); err != nil || payload.Config == nil || payload.ExpectedVersion == nil {
			writeOpenAIError(w, http.StatusBadRequest, "config 와 expected_version 이 필요합니다", "invalid_request_error", "invalid_itsm_sr_config")
			return
		}
		state, err := s.loadITSMSR(r.Context())
		if err != nil {
			writeOpenAIError(w, http.StatusServiceUnavailable, "ITSM SR 설정을 읽지 못했습니다", "server_error", "itsm_sr_config_unavailable")
			return
		}
		next := payload.Config.normalized()
		next.Verify.Auth.KeySet = false
		nextHost := itsmSRHostOf(next.Verify.URL)
		authEnc, authHost := state.Record.AuthKeyEnc, state.Record.AuthKeyHost
		if payload.AuthKey != nil {
			key := strings.TrimSpace(*payload.AuthKey)
			if utf8.RuneCountInString(key) > 4096 || hasControlOrInvisible(key) {
				writeOpenAIError(w, http.StatusBadRequest, "인증 키는 4096자 이하이고 제어 문자가 없어야 합니다", "invalid_request_error", "invalid_itsm_sr_config")
				return
			}
			enc, err := s.secrets.Load().Encrypt(key)
			if err != nil {
				writeOpenAIError(w, http.StatusInternalServerError, "인증 키를 암호화하지 못했습니다", "server_error", "encrypt_failed")
				return
			}
			authEnc, authHost = enc, nextHost
			if key == "" {
				authHost = ""
			}
		} else if authEnc != "" && authHost != nextHost {
			// A stored credential belongs to the host it was entered for. Moving the
			// check URL elsewhere either needs the credential again (auth on) or
			// drops it (auth off), so it can never follow the URL unseen.
			if next.Verify.Auth.Enabled {
				writeOpenAIError(w, http.StatusBadRequest, "확인 URL의 호스트가 바뀌었습니다. 새 주소에 보낼 인증 키를 다시 입력하세요", "invalid_request_error", "invalid_itsm_sr_config")
				return
			}
			authEnc, authHost = "", ""
		}
		if err := next.validate(authEnc != ""); err != nil {
			writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "invalid_itsm_sr_config")
			return
		}
		encoded, _ := json.Marshal(next)
		actor := s.adminKeyActor(r)
		updatedBy := actor
		if claims, ok := s.currentAccessClaims(r); ok && claims.Email != "" {
			updatedBy = claims.Email
		}
		before := s.itsmSRAuditView(state.Config, state.Record.AuthKeyEnc)
		after := s.itsmSRAuditView(next, authEnc)
		audit := &store.AdminAuditLog{ID: newID("aud"), AdminID: adminID(r), Action: "itsm_sr.config.update", BeforeValue: before, AfterValue: after}
		saved, err := s.db.SaveITSMSRConfig(r.Context(), store.ITSMSRConfigRecord{ConfigJSON: string(encoded), AuthKeyEnc: authEnc, AuthKeyHost: authHost, UpdatedBy: updatedBy}, *payload.ExpectedVersion, audit)
		if errors.Is(err, store.ErrITSMSRConfigConflict) {
			writeOpenAIError(w, http.StatusConflict, "다른 관리자가 먼저 설정을 바꿨습니다. 새로 불러온 뒤 다시 저장하세요", "conflict_error", "itsm_sr_config_conflict")
			return
		}
		if err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "ITSM SR 설정을 저장하지 못했습니다", "server_error", "itsm_sr_config_save_failed")
			return
		}
		next.Verify.Auth.KeySet = authEnc != ""
		writeJSON(w, http.StatusOK, s.itsmSRConfigResponse(itsmSRState{Config: next, Record: saved, Stored: true}))
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
	}
}

// itsmSRHostOf is the scheme://host a check URL sends to, lower-cased, or "".
func itsmSRHostOf(raw string) string {
	u, err := url.Parse(strings.ReplaceAll(strings.TrimSpace(raw), "{sr}", "SR"))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// itsmSRAuditView is the policy as audited: the credential appears only as whether
// one is set, never its value or ciphertext.
func (s *Server) itsmSRAuditView(cfg itsmSRConfig, authEnc string) string {
	cfg.Verify.Auth.KeySet = authEnc != ""
	b, _ := json.Marshal(cfg)
	return string(b)
}
