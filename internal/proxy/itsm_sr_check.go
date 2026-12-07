package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"vibe-coders/internal/store"
)

// Outcomes of an SR check.
const (
	srOutcomeVerified        = "verified"
	srOutcomeNotChecked      = "not_checked"
	srOutcomeRejected        = "rejected"
	srOutcomeUnavailable     = "unavailable"
	srOutcomeInvalidResponse = "invalid_response"
	srOutcomeFieldError      = "field_error"

	itsmSRMaxResponseBytes = 256 << 10
	itsmSRPreviewBytes     = 4 << 10
	itsmSRMessageMaxRunes  = 300
	itsmSRPrecheckPerMin   = 20
)

// itsmSRTransport is shared so checks reuse connections; it honours the standard
// proxy environment like the rest of the gateway's outbound calls.
var itsmSRTransport = func() http.RoundTripper {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		return t.Clone()
	}
	return http.DefaultTransport
}()

var kstLocation = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Seoul"); err == nil {
		return loc
	}
	return time.FixedZone("KST", 9*60*60)
}()

// itsmSRRequester is who the key is for, sent to the ITSM only when the policy says
// so. ActorID is who is acting (the audited caller), which differs when an
// administrator issues a key for a user.
type itsmSRRequester struct {
	UserID, Email, TeamID, KeyName, Route string
	ActorID                               string
}

// itsmSRCall is one ITSM answer as the gateway read it.
type itsmSRCall struct {
	Outcome    string
	HTTPStatus int
	LatencyMS  int64
	RequestURL string
	Message    string
	Detail     string // why the answer was unusable (gateway wording)
	// Throttled marks an unavailable answer that on_error=allow must not turn into
	// an issue: the ITSM said 429, or the gateway's own concurrency cap was full.
	Throttled bool
	Body      any
	Preview   string
}

// normalizeSRNumber folds width variants (NFKC), trims spaces and the separators an
// SR number cannot start or end with, so "ＳＲ-1." and "SR-1" are one number.
func normalizeSRNumber(raw string) string {
	return strings.Trim(norm.NFKC.String(strings.TrimSpace(raw)), " -_./#:")
}

// srNumberAllowed is the character set of an SR number: letters, digits and a few
// separators. It excludes everything that would need quoting in a URL query, and
// path segments "." and ".." that would move a {sr} URL.
func srNumberAllowed(number string) bool {
	if number == "" || utf8.RuneCountInString(number) > itsmSRNumberMaxRunes {
		return false
	}
	for _, seg := range strings.Split(number, "/") {
		if seg == "." || seg == ".." || seg == "" {
			return false
		}
	}
	for _, r := range number {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			continue
		}
		switch r {
		case '-', '_', '.', '/', '#', ':':
			continue
		}
		return false
	}
	return true
}

// buildITSMSRRequest renders the check request for one SR number.
func buildITSMSRRequest(ctx context.Context, v itsmSRVerify, authKey, number string, who itsmSRRequester) (*http.Request, string, error) {
	raw := v.URL
	if i := strings.Index(raw, "{sr}"); i >= 0 {
		escape := url.PathEscape
		if q := strings.Index(raw, "?"); q >= 0 && q < i {
			escape = url.QueryEscape
		}
		raw = strings.ReplaceAll(raw, "{sr}", escape(number))
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, "", err
	}
	params := map[string]string{}
	if !strings.Contains(v.URL, "{sr}") || v.Method == http.MethodPost {
		params[v.SRParam] = number
	}
	if v.SendRequester {
		params["requester_id"] = who.UserID
		params["requester_email"] = who.Email
		params["key_name"] = who.KeyName
		params["route"] = who.Route
	}
	var body io.Reader
	if v.Method == http.MethodGet {
		q := u.Query()
		for k, val := range params {
			q.Set(k, val)
		}
		u.RawQuery = q.Encode()
	} else {
		encoded, _ := json.Marshal(params)
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, v.Method, u.String(), body)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "vibe-coders-itsm-sr/"+AppVersion)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if v.Auth.Enabled {
		value := authKey
		if v.Auth.Scheme != "" {
			value = v.Auth.Scheme + " " + authKey
		}
		req.Header.Set(v.Auth.Header, value)
	}
	return req, u.String(), nil
}

// itsmSRSlots caps concurrent ITSM checks across the instance so a burst of issue
// requests cannot pile up connections to the ITSM.
var itsmSRSlots = make(chan struct{}, 16)

// callITSMSR asks the ITSM about one SR. It never follows redirects, reads at most
// 256 KiB and gives up after the policy's timeout.
func callITSMSR(ctx context.Context, v itsmSRVerify, authKey, number string, who itsmSRRequester) itsmSRCall {
	timeout := time.Duration(v.TimeoutMS) * time.Millisecond
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case itsmSRSlots <- struct{}{}:
		defer func() { <-itsmSRSlots }()
	case <-ctx.Done():
		return itsmSRCall{Outcome: srOutcomeUnavailable, Throttled: true, Detail: "ITSM 확인 요청이 몰려 처리하지 못했습니다. 잠시 뒤 다시 시도하세요"}
	}
	req, shownURL, err := buildITSMSRRequest(ctx, v, authKey, number, who)
	if err != nil {
		return itsmSRCall{Outcome: srOutcomeInvalidResponse, Detail: "확인 URL을 만들 수 없습니다"}
	}
	client := &http.Client{
		Transport:     itsmSRTransport,
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	started := time.Now()
	resp, err := client.Do(req)
	call := itsmSRCall{RequestURL: shownURL}
	if err != nil {
		call.LatencyMS = time.Since(started).Milliseconds()
		call.Outcome = srOutcomeUnavailable
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			call.Detail = "ITSM이 " + strconv.Itoa(v.TimeoutMS) + "ms 안에 응답하지 않았습니다"
		} else {
			call.Detail = "ITSM에 연결하지 못했습니다"
		}
		return call
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, itsmSRMaxResponseBytes+1))
	call.LatencyMS = time.Since(started).Milliseconds()
	call.HTTPStatus = resp.StatusCode
	call.Preview = previewText(data)
	serverSide := resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests
	call.Throttled = resp.StatusCode == http.StatusTooManyRequests
	switch {
	case readErr != nil:
		// The ITSM answered but the body broke off: it may have been a rejection,
		// so this never counts as "unreachable" for on_error=allow.
		call.Outcome, call.Detail = srOutcomeInvalidResponse, "ITSM 응답을 끝까지 읽지 못했습니다"
		return call
	case len(data) > itsmSRMaxResponseBytes:
		call.Outcome, call.Detail = srOutcomeInvalidResponse, "ITSM 응답이 256KB를 넘습니다"
		return call
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		call.Outcome, call.Detail = srOutcomeInvalidResponse, "ITSM이 다른 주소로 보냈습니다(HTTP "+strconv.Itoa(resp.StatusCode)+"). 리디렉션은 따르지 않으니 최종 주소를 확인 URL로 쓰세요"
		return call
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var body any
	if err := dec.Decode(&body); err != nil {
		if serverSide {
			call.Outcome, call.Detail = srOutcomeUnavailable, "ITSM이 오류로 응답했습니다(HTTP "+strconv.Itoa(resp.StatusCode)+")"
		} else {
			call.Outcome, call.Detail = srOutcomeInvalidResponse, "ITSM 응답이 JSON이 아닙니다(HTTP "+strconv.Itoa(resp.StatusCode)+")"
		}
		return call
	}
	call.Body = body
	if v.MessagePath != "" {
		if m, ok := lookupJSONPath(body, v.MessagePath); ok {
			call.Message = cleanITSMMessage(scalarText(m))
		}
	}
	result, found := lookupJSONPath(body, v.ResultPath)
	flag, isBool := result.(bool)
	switch {
	case found && isBool && !flag:
		call.Outcome = srOutcomeRejected
	case found && isBool && flag && resp.StatusCode >= 200 && resp.StatusCode < 300:
		call.Outcome = srOutcomeVerified
	case serverSide:
		call.Outcome, call.Detail = srOutcomeUnavailable, "ITSM이 오류로 응답했습니다(HTTP "+strconv.Itoa(resp.StatusCode)+")"
	case found && isBool:
		call.Outcome, call.Detail = srOutcomeInvalidResponse, "ITSM이 승인(true)과 함께 HTTP "+strconv.Itoa(resp.StatusCode)+" 로 응답했습니다"
	case !found:
		call.Outcome, call.Detail = srOutcomeInvalidResponse, "ITSM 응답에 승인 여부("+v.ResultPath+")가 없습니다"
	default:
		call.Outcome, call.Detail = srOutcomeInvalidResponse, "ITSM 응답의 승인 여부("+v.ResultPath+")가 JSON true/false 가 아닙니다"
	}
	return call
}

func previewText(data []byte) string {
	if len(data) > itsmSRPreviewBytes {
		data = data[:itsmSRPreviewBytes]
		for len(data) > 0 && !utf8.Valid(data) {
			data = data[:len(data)-1]
		}
	}
	return strings.ToValidUTF8(string(data), "")
}

func cleanITSMMessage(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(text))
	return clipText(text, itsmSRMessageMaxRunes)
}

func clipText(text string, max int) string {
	if r := []rune(text); len(r) > max {
		return string(r[:max])
	}
	return text
}

// lookupJSONPath follows a dotted path; a numeric segment indexes an array.
func lookupJSONPath(body any, path string) (any, bool) {
	current := body
	for _, seg := range strings.Split(path, ".") {
		switch node := current.(type) {
		case map[string]any:
			next, ok := node[seg]
			if !ok {
				return nil, false
			}
			current = next
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(node) {
				return nil, false
			}
			current = node[i]
		default:
			return nil, false
		}
	}
	return current, current != nil
}

func scalarText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	case nil:
		return ""
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

// srFieldValue is one return field as read from an answer.
type srFieldValue struct {
	Key    string   `json:"key"`
	Label  string   `json:"label"`
	Value  string   `json:"value"`
	Apply  string   `json:"apply"`
	Error  string   `json:"error"`
	found  bool     // the answer had a value at the path
	number *float64 // number fields
	list   []string // list fields (after value_map)
	text   string   // string fields (after value_map)
}

var numericText = regexp.MustCompile(`^-?[0-9][0-9,]*(\.[0-9]+)?$`)

// readSRFields reads every return field of the policy from an answer. missing names a
// required field the answer lacks; invalid names a value of the wrong shape.
func readSRFields(fields []itsmSRField, body any) (values []srFieldValue, missing, invalid string) {
	values = make([]srFieldValue, 0, len(fields))
	for _, f := range fields {
		fv := srFieldValue{Key: f.Key, Label: f.Label, Apply: f.Apply}
		raw, found := lookupJSONPath(body, f.Path)
		if !found {
			if f.Required {
				fv.Error = "응답에 값이 없습니다(" + f.Path + ")"
				if missing == "" {
					missing = f.Label
				}
			}
			values = append(values, fv)
			continue
		}
		fv.found = true
		mapped := func(s string) string {
			s = strings.TrimSpace(s)
			if m, ok := f.ValueMap[s]; ok {
				return m
			}
			return s
		}
		switch f.Type {
		case "number":
			var n float64
			ok := false
			switch x := raw.(type) {
			case json.Number:
				n, ok = parseFloatOK(x.String())
			case string:
				t := strings.TrimSpace(x)
				if numericText.MatchString(t) {
					n, ok = parseFloatOK(strings.ReplaceAll(t, ",", ""))
				}
			}
			if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
				fv.Error = "숫자가 아닙니다"
				fv.Value = clipText(scalarText(raw), 200)
			} else {
				fv.number = &n
				fv.Value = strconv.FormatFloat(n, 'f', -1, 64)
			}
		case "boolean":
			switch x := raw.(type) {
			case bool:
				fv.Value = strconv.FormatBool(x)
			case string:
				switch strings.ToLower(strings.TrimSpace(x)) {
				case "true", "y", "yes", "1":
					fv.Value = "true"
				case "false", "n", "no", "0":
					fv.Value = "false"
				default:
					fv.Error = "true/false 가 아닙니다"
					fv.Value = clipText(x, 200)
				}
			default:
				fv.Error = "true/false 가 아닙니다"
				fv.Value = clipText(scalarText(raw), 200)
			}
		case "list":
			var items []string
			switch x := raw.(type) {
			case []any:
				for _, item := range x {
					switch item.(type) {
					case string, json.Number, bool:
						if t := mapped(scalarText(item)); t != "" {
							items = append(items, t)
						}
					default:
						fv.Error = "목록 안에 문자열이 아닌 값이 있습니다"
					}
				}
			case string:
				for _, part := range strings.Split(x, ",") {
					if t := mapped(part); t != "" {
						items = append(items, t)
					}
				}
			case json.Number:
				items = append(items, mapped(x.String()))
			default:
				fv.Error = "목록이 아닙니다"
			}
			fv.list = dedupeStrings(items)
			fv.Value = clipText(strings.Join(fv.list, ", "), 512)
			if fv.Error == "" && len(fv.list) == 0 && f.Required {
				fv.Error = "목록이 비어 있습니다"
			}
		default: // string
			switch raw.(type) {
			case string, json.Number, bool:
				fv.text = mapped(scalarText(raw))
				fv.Value = clipText(cleanITSMMessage(fv.text), 512)
			default:
				fv.Error = "문자열이 아닙니다"
				fv.Value = clipText(scalarText(raw), 200)
			}
			if fv.Error == "" && fv.text == "" && f.Required {
				fv.Error = "값이 비어 있습니다"
			}
		}
		if fv.Error != "" && invalid == "" {
			if f.Required || f.Apply != srApplyNone {
				invalid = f.Label + ": " + fv.Error
			}
		}
		values = append(values, fv)
	}
	return values, missing, invalid
}

func parseFloatOK(s string) (float64, bool) {
	n, err := strconv.ParseFloat(s, 64)
	return n, err == nil
}

func dedupeStrings(items []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, item := range items {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}

// srKeyBase is what the key would get without the SR.
type srKeyBase struct {
	Scopes        []string
	AllowedModels []string
	BudgetKRW     float64
	ExpiresAt     time.Time
	UserID        string
}

// srApplication is what the SR changes on the key.
type srApplication struct {
	Scopes        []string
	AllowedModels []string
	BudgetKRW     float64
	ExpiresAt     time.Time
	Applied       store.APIKeySRApplied
	Limits        *store.LimitTargetChange
}

// applySRFields narrows base with the fields that have a target. It only ever
// tightens: the smaller limit, the intersection of permissions, the earlier expiry.
func (s *Server) applySRFields(values []srFieldValue, base srKeyBase, now time.Time) (srApplication, string) {
	out := srApplication{Scopes: base.Scopes, AllowedModels: base.AllowedModels, BudgetKRW: base.BudgetKRW, ExpiresAt: base.ExpiresAt}
	inherited := s.effectiveRateLimit("", base.UserID)
	change := store.LimitTargetChange{}
	changed := false
	for _, v := range values {
		if v.Error != "" || v.Apply == srApplyNone || !v.found {
			continue
		}
		switch v.Apply {
		case srApplyRPM, srApplyTPM:
			if v.number == nil || *v.number < 1 {
				continue
			}
			n := int(math.Min(math.Floor(*v.number), math.MaxInt32))
			current := inherited.KeyRPM
			if v.Apply == srApplyTPM {
				current = inherited.KeyTPM
			}
			if current > 0 && current <= n {
				// Already at least as strict: inherit, so a later change of the
				// default or the user's limit still reaches this key.
				continue
			}
			val := n
			if v.Apply == srApplyRPM {
				change.RPM, out.Applied.RPM = &store.LimitRateValue{Value: n}, &val
			} else {
				change.TPM, out.Applied.TPM = &store.LimitRateValue{Value: n}, &val
			}
			changed = true
		case srApplyDailyTokens, srApplyMonthlyTokens:
			if v.number == nil || *v.number < 1 {
				continue
			}
			n := int64(math.Min(math.Floor(*v.number), math.MaxInt64/2))
			target := &change.Daily
			if v.Apply == srApplyMonthlyTokens {
				target = &change.Monthly
				out.Applied.MonthlyTokens = &n
			} else {
				out.Applied.DailyTokens = &n
			}
			if *target == nil {
				*target = &store.LimitQuotaValue{}
			}
			(*target).TokenLimit = n
			changed = true
		case srApplyDailyKRW, srApplyMonthlyKRW:
			if v.number == nil || *v.number <= 0 {
				continue
			}
			n := *v.number
			target := &change.Daily
			if v.Apply == srApplyMonthlyKRW {
				target = &change.Monthly
				out.Applied.MonthlyKRW = &n
			} else {
				out.Applied.DailyKRW = &n
			}
			if *target == nil {
				*target = &store.LimitQuotaValue{}
			}
			(*target).KRWLimit = n
			changed = true
		case srApplyBudgetKRW:
			if v.number == nil || *v.number <= 0 {
				continue
			}
			n := *v.number
			if out.BudgetKRW > 0 && out.BudgetKRW < n {
				n = out.BudgetKRW
			}
			out.BudgetKRW, out.Applied.BudgetKRW = n, &n
		case srApplyScopes:
			if len(v.list) == 0 {
				continue
			}
			for _, scope := range v.list {
				if !hasScope(allScopes, scope) {
					return out, v.Label + ": 게이트웨이에 없는 권한 이름입니다(" + scope + "). 관리자가 값 변환을 설정해야 합니다"
				}
			}
			kept := []string{}
			for _, scope := range out.Scopes {
				if hasScope(v.list, scope) {
					kept = append(kept, scope)
				}
			}
			if len(kept) == 0 {
				return out, v.Label + ": SR이 허용한 API(" + strings.Join(v.list, ", ") + ")가 이 키에 줄 수 있는 권한과 겹치지 않습니다"
			}
			out.Scopes, out.Applied.Scopes = kept, kept
		case srApplyModels:
			if len(v.list) == 0 {
				continue
			}
			models := []string{}
			for _, m := range v.list {
				if m != "" && utf8.RuneCountInString(m) <= 200 {
					models = append(models, m)
				}
			}
			if len(out.AllowedModels) > 0 {
				kept := []string{}
				for _, m := range out.AllowedModels {
					if hasScope(models, m) {
						kept = append(kept, m)
					}
				}
				models = kept
			}
			if len(models) == 0 {
				return out, v.Label + ": SR이 허용한 모델이 없거나 이 키의 허용 모델과 겹치지 않습니다"
			}
			out.AllowedModels, out.Applied.AllowedModels = models, models
		case srApplyExpiresAt, srApplyExpiresInDays:
			var at time.Time
			if v.Apply == srApplyExpiresAt {
				if strings.TrimSpace(v.text) == "" {
					continue
				}
				t, ok := parseSRDate(v.text)
				if !ok {
					return out, v.Label + ": 날짜 형식이 아닙니다(YYYY-MM-DD 또는 RFC3339)"
				}
				at = t
			} else {
				if v.number == nil || *v.number < 1 {
					continue
				}
				at = now.Add(time.Duration(math.Min(math.Floor(*v.number), 36500)) * 24 * time.Hour)
			}
			if !at.After(now) {
				return out, v.Label + ": 사용 기간이 이미 지났습니다(" + at.In(kstLocation).Format("2006-01-02 15:04") + ")"
			}
			if !out.ExpiresAt.IsZero() && out.ExpiresAt.Before(at) {
				at = out.ExpiresAt
			}
			out.ExpiresAt, out.Applied.ExpiresAt = at, at.UTC().Format(time.RFC3339)
		}
	}
	if changed {
		note := "ITSM SR"
		change.Note = &note
		out.Limits = &change
	}
	return out, ""
}

// parseSRDate reads RFC3339, or a bare date meaning the end of that day in Seoul.
func parseSRDate(text string) (time.Time, bool) {
	text = strings.TrimSpace(text)
	if t, err := time.Parse(time.RFC3339, text); err == nil {
		return t.UTC(), true
	}
	for _, layout := range []string{"2006-01-02", "2006.01.02", "2006/01/02", "20060102"} {
		if t, err := time.ParseInLocation(layout, text, kstLocation); err == nil {
			return t.Add(24*time.Hour - time.Second).UTC(), true
		}
	}
	return time.Time{}, false
}

// srDecision is what the policy and the ITSM decided about one SR number.
type srDecision struct {
	Config  itsmSRConfig
	Number  string
	Outcome string
	Status  string // recorded on the key
	Message string
	Values  []srFieldValue
	Call    *itsmSRCall
}

// issuable reports whether the decision lets the key be issued.
func (d srDecision) issuable() bool {
	return d.Outcome == srOutcomeVerified || d.Outcome == srOutcomeNotChecked || d.Status == store.APIKeySRCheckUnavailable
}

func srErr(status int, msg, typ, code string) *meKeyError {
	return &meKeyError{status: status, msg: msg, typ: typ, code: code}
}

// srOutcomeError is the issue error for an ITSM outcome; nil when issuable.
func srOutcomeError(d srDecision) *meKeyError {
	switch {
	case d.issuable():
		return nil
	case d.Outcome == srOutcomeRejected:
		msg := "ITSM이 이 SR을 승인하지 않았습니다"
		if d.Message != "" {
			msg += ": " + d.Message
		}
		return srErr(http.StatusForbidden, msg, "permission_error", "sr_rejected")
	case d.Outcome == srOutcomeUnavailable:
		return srErr(http.StatusServiceUnavailable, "ITSM에서 SR을 확인할 수 없어 키를 발급하지 않았습니다: "+d.Message, "server_error", "sr_check_unavailable")
	case d.Outcome == srOutcomeInvalidResponse:
		return srErr(http.StatusBadGateway, "ITSM 응답을 해석할 수 없어 키를 발급하지 않았습니다: "+d.Message, "server_error", "sr_check_invalid_response")
	default: // field_error
		code := "sr_field_invalid"
		for _, v := range d.Values {
			if strings.HasPrefix(v.Error, "응답에 값이 없습니다") {
				code = "sr_field_missing"
				break
			}
		}
		return srErr(http.StatusUnprocessableEntity, d.Message, "invalid_request_error", code)
	}
}

// decideSR applies the policy to an SR number on an issue route. A non-nil error
// that is not an ITSM outcome (required, format, in use, configuration) means the
// decision was not reached. For ITSM outcomes the decision is filled and the error
// comes from srOutcomeError.
func (s *Server) decideSR(ctx context.Context, route, number, phase string, who itsmSRRequester, exceptKeyID string) (srDecision, *meKeyError) {
	state, err := s.loadITSMSR(ctx)
	if err != nil {
		return srDecision{}, srErr(http.StatusServiceUnavailable, "ITSM SR 설정을 읽지 못했습니다", "server_error", "sr_config_unavailable")
	}
	cfg := state.Config
	number = normalizeSRNumber(number)
	d := srDecision{Config: cfg, Number: number}
	if number == "" {
		if cfg.requiredOn(route) {
			return d, srErr(http.StatusBadRequest, cfg.Label+"을(를) 입력해야 키를 발급할 수 있습니다", "invalid_request_error", "sr_required")
		}
		d.Outcome = srOutcomeNotChecked
		return d, nil
	}
	if !srNumberAllowed(number) {
		return d, srErr(http.StatusBadRequest, cfg.Label+"은(는) 64자 이하의 영문·한글·숫자와 - _ . / # : 만 쓸 수 있습니다", "invalid_request_error", "sr_invalid_format")
	}
	if cfg.Pattern != "" {
		if re, err := regexp.Compile(cfg.Pattern); err != nil || !re.MatchString(number) {
			msg := cfg.Label + " 형식이 올바르지 않습니다"
			if cfg.Placeholder != "" {
				msg += " (" + cfg.Placeholder + ")"
			}
			return d, srErr(http.StatusBadRequest, msg, "invalid_request_error", "sr_invalid_format")
		}
	}
	if cfg.UniqueActive {
		inUse, err := s.db.ActiveKeyCarriesSR(ctx, number, exceptKeyID)
		if err != nil {
			return d, srErr(http.StatusServiceUnavailable, "SR 사용 여부를 확인하지 못했습니다", "server_error", "sr_config_unavailable")
		}
		if inUse {
			return d, srErr(http.StatusConflict, "이 SR로 이미 사용 중인 키가 있습니다. SR 하나로 활성 키를 하나만 발급할 수 있습니다", "invalid_request_error", "sr_in_use")
		}
	}
	if !cfg.Verify.Enabled {
		d.Outcome, d.Status = srOutcomeNotChecked, store.APIKeySRNotVerified
		return d, nil
	}
	if cfg.Verify.URL == "" || (cfg.Verify.Auth.Enabled && (state.AuthKey == "" || !state.AuthKeyOK)) {
		return d, srErr(http.StatusServiceUnavailable, "ITSM 확인 설정이 완전하지 않습니다(확인 URL 또는 인증 키). 관리자에게 알려 주세요", "server_error", "sr_config_incomplete")
	}
	// Issues reach the ITSM under the same per-caller budget as pre-checks, so the
	// issue endpoints are no faster way to sweep SR numbers.
	if phase == "issue" && !s.srChecks.allow(who.ActorID, time.Now()) {
		return d, srErr(http.StatusTooManyRequests, "SR 확인을 너무 자주 요청했습니다. 1분 뒤 다시 시도하세요", "rate_limit_error", "sr_check_rate_limited")
	}
	who.Route = route
	call := callITSMSR(ctx, cfg.Verify, state.AuthKey, number, who)
	d.Call = &call
	d.Message = call.Message
	s.auditSRCheck(ctx, who, number, phase, call)
	switch call.Outcome {
	case srOutcomeVerified:
		values, missing, invalid := readSRFields(cfg.Fields, call.Body)
		d.Values = values
		switch {
		case missing != "":
			d.Outcome, d.Message = srOutcomeFieldError, "ITSM 응답에 필수 값 '"+missing+"'이(가) 없어 키를 발급하지 않았습니다"
		case invalid != "":
			d.Outcome, d.Message = srOutcomeFieldError, "ITSM 응답 값을 쓸 수 없어 키를 발급하지 않았습니다: "+invalid
		default:
			d.Outcome, d.Status = srOutcomeVerified, store.APIKeySRVerified
		}
	case srOutcomeRejected:
		d.Outcome = srOutcomeRejected
	case srOutcomeUnavailable:
		d.Outcome = srOutcomeUnavailable
		if d.Message == "" {
			d.Message = call.Detail
		}
		if cfg.Verify.OnError == "allow" && !call.Throttled {
			d.Status = store.APIKeySRCheckUnavailable
		}
	default:
		d.Outcome = srOutcomeInvalidResponse
		d.Message = call.Detail
	}
	return d, srOutcomeError(d)
}

func (s *Server) auditSRCheck(ctx context.Context, who itsmSRRequester, number, phase string, call itsmSRCall) {
	fields := map[string]any{
		"sr": number, "route": who.Route, "phase": phase, "outcome": call.Outcome,
		"http_status": call.HTTPStatus, "latency_ms": call.LatencyMS,
	}
	if who.UserID != "" && who.UserID != who.ActorID {
		fields["for_user"] = who.UserID
	}
	detail, _ := json.Marshal(fields)
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = s.db.InsertAuditEvent(auditCtx, store.AuthEvent{ID: newID("ae"), EventType: "itsm_sr_checked", ActorUserID: who.ActorID, TeamID: who.TeamID,
		Detail: string(detail), CreatedAt: time.Now().UTC()})
}

// srRecord turns an issuable decision and its application into what the key keeps.
func srRecord(d srDecision, app srApplication, now time.Time) store.APIKeySR {
	if d.Number == "" {
		return store.APIKeySR{}
	}
	rec := store.APIKeySR{Number: d.Number, Status: d.Status, CheckedAt: now, Applied: app.Applied}
	for _, v := range d.Values {
		if v.Error == "" && v.Value != "" {
			rec.Fields = append(rec.Fields, store.APIKeySRField{Key: v.Key, Label: v.Label, Value: v.Value})
		}
	}
	return rec
}

// srResultView is the response shape of a check and the "sr" member of an issue.
func srResultView(d srDecision, app srApplication, rec *store.APIKeySR) map[string]any {
	fields := d.Values
	if fields == nil {
		fields = []srFieldValue{}
	}
	view := map[string]any{
		"sr_number": d.Number, "outcome": d.Outcome, "issuable": d.issuable(), "status": d.Status,
		"message": d.Message, "fields": fields, "applied": app.Applied,
	}
	if rec != nil {
		view = map[string]any{
			"number": rec.Number, "status": rec.Status, "checked_at": rec.CheckedAt.UTC().Format(time.RFC3339),
			"fields": fields, "applied": app.Applied, "message": d.Message,
		}
	}
	return view
}

// srCheckLimiter bounds pre-issue checks per caller so the check endpoint cannot be
// used to sweep SR numbers through the ITSM.
type srCheckLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

func (l *srCheckLimiter) allow(caller string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hits == nil {
		l.hits = map[string][]time.Time{}
	}
	cutoff := now.Add(-time.Minute)
	kept := l.hits[caller][:0]
	for _, t := range l.hits[caller] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= itsmSRPrecheckPerMin {
		l.hits[caller] = kept
		return false
	}
	l.hits[caller] = append(kept, now)
	if len(l.hits) > 10000 {
		for k, ts := range l.hits {
			if len(ts) == 0 || !ts[len(ts)-1].After(cutoff) {
				delete(l.hits, k)
			}
		}
	}
	return true
}

type srCheckPayload struct {
	SRNumber         string   `json:"sr_number"`
	Name             string   `json:"name"`
	UserID           string   `json:"user_id"`
	Role             string   `json:"role"`
	ServiceAccountID string   `json:"service_account_id"`
	Scopes           []string `json:"scopes"`
}

func readSRCheckPayload(w http.ResponseWriter, r *http.Request) (srCheckPayload, bool) {
	var p srCheckPayload
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return p, false
	}
	return p, true
}

// writeSRCheck answers a pre-issue check: ITSM outcomes are a 200 result with
// issuable=false; anything that stops the check before the ITSM is an error.
func (s *Server) writeSRCheck(w http.ResponseWriter, ctx context.Context, route string, p srCheckPayload, who itsmSRRequester, base srKeyBase) {
	d, errResp := s.decideSR(ctx, route, p.SRNumber, "precheck", who, "")
	if errResp != nil && d.Outcome == "" {
		writeOpenAIError(w, errResp.status, errResp.msg, errResp.typ, errResp.code)
		return
	}
	app := srApplication{}
	if d.issuable() && d.Outcome == srOutcomeVerified {
		var problem string
		app, problem = s.applySRFields(d.Values, base, time.Now().UTC())
		if problem != "" {
			d.Outcome, d.Status, d.Message = srOutcomeFieldError, "", "ITSM 응답 값을 쓸 수 없어 키를 발급할 수 없습니다: "+problem
		}
	}
	writeJSON(w, http.StatusOK, srResultView(d, app, nil))
}

// handleMySRCheck serves POST /me/keys/sr-check.
func (s *Server) handleMySRCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	if !s.cfg.Auth.SelfServiceKeys {
		writeOpenAIError(w, http.StatusNotFound, "self-service key management is disabled", "invalid_request_error", "not_found")
		return
	}
	me, ok := s.meKeyContext(r)
	if !ok {
		writeOpenAIError(w, http.StatusUnauthorized, "could not identify caller", "invalid_request_error", "invalid_api_key")
		return
	}
	p, ok := readSRCheckPayload(w, r)
	if !ok {
		return
	}
	if !s.srChecks.allow(me.UserID, time.Now()) {
		writeOpenAIError(w, http.StatusTooManyRequests, "SR 확인을 너무 자주 요청했습니다. 1분 뒤 다시 시도하세요", "rate_limit_error", "sr_check_rate_limited")
		return
	}
	scopes := me.Scopes
	if len(p.Scopes) > 0 {
		if normalized, ok := normalizeScopes(p.Scopes); ok && scopesWithin(normalized, me.Scopes) {
			scopes = normalized
		}
	}
	who := itsmSRRequester{UserID: me.UserID, Email: s.meEmail(r, me.UserID), TeamID: me.TeamID, KeyName: strings.TrimSpace(p.Name), ActorID: me.UserID}
	s.writeSRCheck(w, r.Context(), srRouteSelfService, p, who, srKeyBase{Scopes: scopes, UserID: me.UserID})
}

// handleAdminSRCheck serves POST /admin/api-keys/sr-check for whoever may issue keys.
func (s *Server) handleAdminSRCheck(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	p, ok := readSRCheckPayload(w, r)
	if !ok {
		return
	}
	if !s.srChecks.allow(s.adminKeyActor(r), time.Now()) {
		writeOpenAIError(w, http.StatusTooManyRequests, "SR 확인을 너무 자주 요청했습니다. 1분 뒤 다시 시도하세요", "rate_limit_error", "sr_check_rate_limited")
		return
	}
	userID := strings.TrimSpace(p.UserID)
	// A team admin may only check SRs for users it could issue keys to.
	if claims, ok := s.currentAccessClaims(r); ok && claims.Role == "team_admin" && userID != "" {
		team, err := s.db.PrimaryTeamForUser(r.Context(), userID)
		if err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "could not check the key's user", "server_error", "api_key_create_failed")
			return
		}
		if team == "" || team != claims.TeamID {
			writeOpenAIError(w, http.StatusForbidden, "team_admin can only issue keys to users of its own team", "permission_error", "key_user_forbidden")
			return
		}
	}
	role := strings.TrimSpace(p.Role)
	serviceAccount := role == "service_account" || strings.TrimSpace(p.ServiceAccountID) != ""
	scopes := defaultAPIKeyScopes(role, serviceAccount)
	if len(p.Scopes) > 0 {
		if normalized, ok := normalizeScopes(p.Scopes); ok {
			scopes = normalized
		}
	}
	who := s.adminSRRequester(r, userID, strings.TrimSpace(p.Name))
	s.writeSRCheck(w, r.Context(), s.adminSRRoute(r, role, p.ServiceAccountID, userID), p, who, srKeyBase{Scopes: scopes, UserID: userID})
}

// adminSRRequester names the key's user when one is given (the person the SR was
// raised for), otherwise the administrator issuing it.
func (s *Server) adminSRRequester(r *http.Request, userID, keyName string) itsmSRRequester {
	who := itsmSRRequester{KeyName: keyName, ActorID: s.adminKeyActor(r)}
	if claims, ok := s.currentAccessClaims(r); ok {
		who.UserID, who.Email, who.TeamID = claims.Subject, claims.Email, claims.TeamID
	}
	if userID != "" {
		who.UserID, who.Email = userID, s.meEmail(r, userID)
	}
	return who
}

// adminSRRoute is the issue route an admin-issued key's SR is judged on. Only the
// service_account role, or a service account ID on a key for no user, counts as a
// service-account key: a free-text service_account_id cannot move a user's key off
// the admin route.
func (s *Server) adminSRRoute(r *http.Request, role, serviceAccountID, userID string) string {
	role, serviceAccountID, userID = strings.TrimSpace(role), strings.TrimSpace(serviceAccountID), strings.TrimSpace(userID)
	if role == "service_account" || role == "" && serviceAccountID != "" && userID == "" {
		return srRouteServiceAcct
	}
	return s.adminIssueRoute(r, false)
}

// meEmail is a user's email for the ITSM requester fields.
func (s *Server) meEmail(r *http.Request, userID string) string {
	if user, found, err := s.db.AuthUserByID(r.Context(), userID); err == nil && found {
		return user.Email
	}
	return ""
}

// handleITSMSRTest serves POST /admin/itsm-sr/test: one check with the saved or a
// draft policy, reporting everything the administrator needs to map the answer.
func (s *Server) handleITSMSRTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	if !s.authorizeAdmin(r) {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid admin token", "invalid_request_error", "invalid_api_key")
		return
	}
	if claims, ok := s.currentAccessClaims(r); ok && claims.Role == "team_admin" {
		writeOpenAIError(w, http.StatusForbidden, "team_admin cannot test the ITSM SR policy", "permission_error", "scope_denied")
		return
	}
	var p struct {
		SRNumber string        `json:"sr_number"`
		Config   *itsmSRConfig `json:"config"`
		AuthKey  *string       `json:"auth_key"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return
	}
	state, err := s.loadITSMSR(r.Context())
	if err != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "ITSM SR 설정을 읽지 못했습니다", "server_error", "itsm_sr_config_unavailable")
		return
	}
	cfg, authKey := state.Config, state.AuthKey
	if p.Config != nil {
		cfg = p.Config.normalized()
		// The stored credential goes only to the host it was entered for; a draft
		// that points elsewhere must bring its own, or the test would hand it out.
		if itsmSRHostOf(cfg.Verify.URL) != state.Record.AuthKeyHost {
			authKey = ""
		}
	}
	if p.AuthKey != nil && strings.TrimSpace(*p.AuthKey) != "" {
		authKey = strings.TrimSpace(*p.AuthKey)
	}
	if err := cfg.validate(authKey != ""); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "invalid_itsm_sr_config")
		return
	}
	number := normalizeSRNumber(p.SRNumber)
	if !srNumberAllowed(number) {
		writeOpenAIError(w, http.StatusBadRequest, "시험할 SR 번호는 64자 이하의 영문·한글·숫자와 - _ . / # : 만 쓸 수 있습니다", "invalid_request_error", "sr_invalid_format")
		return
	}
	if cfg.Verify.URL == "" {
		writeOpenAIError(w, http.StatusBadRequest, "확인 URL을 입력하세요", "invalid_request_error", "invalid_itsm_sr_config")
		return
	}
	verify := cfg.Verify
	if !verify.Auth.Enabled {
		authKey = ""
	}
	who := s.adminSRRequester(r, "", "연결 테스트")
	who.Route = "test"
	call := callITSMSR(r.Context(), verify, authKey, number, who)
	s.auditSRCheck(r.Context(), who, number, "test", call)
	d := srDecision{Config: cfg, Number: number, Outcome: call.Outcome, Message: call.Message}
	if call.Outcome != srOutcomeVerified && call.Outcome != srOutcomeRejected {
		d.Message = call.Detail
	}
	app := srApplication{}
	if call.Outcome == srOutcomeVerified {
		values, missing, invalid := readSRFields(cfg.Fields, call.Body)
		d.Values, d.Status = values, store.APIKeySRVerified
		problem := ""
		if missing == "" && invalid == "" {
			app, problem = s.applySRFields(values, srKeyBase{Scopes: scopesForRole("developer")}, time.Now().UTC())
		}
		switch {
		case missing != "":
			d.Outcome, d.Status, d.Message = srOutcomeFieldError, "", "필수 값 '"+missing+"'이(가) 응답에 없습니다"
		case invalid != "":
			d.Outcome, d.Status, d.Message = srOutcomeFieldError, "", invalid
		case problem != "":
			d.Outcome, d.Status, d.Message = srOutcomeFieldError, "", problem
		}
	} else if call.Outcome == srOutcomeUnavailable && cfg.Verify.OnError == "allow" {
		d.Status = store.APIKeySRCheckUnavailable
	}
	view := srResultView(d, app, nil)
	view["request_url"] = call.RequestURL
	view["http_status"] = call.HTTPStatus
	view["latency_ms"] = call.LatencyMS
	view["response_preview"] = call.Preview
	view["detail"] = call.Detail
	writeJSON(w, http.StatusOK, view)
}

// issuedSR is the SR side of one issue: the decision, what it changes on the key and
// what the key keeps.
type issuedSR struct {
	Decision srDecision
	App      srApplication
	Record   store.APIKeySR
}

// view is the "sr" member of an issue response; nil when the key has no SR.
func (i issuedSR) view() any {
	if i.Record.Number == "" {
		return nil
	}
	return srResultView(i.Decision, i.App, &i.Record)
}

// issueSR decides the SR of a key being issued and narrows base with its values.
func (s *Server) issueSR(ctx context.Context, route, number string, who itsmSRRequester, base srKeyBase, keyID string) (issuedSR, *meKeyError) {
	out := issuedSR{App: srApplication{Scopes: base.Scopes, AllowedModels: base.AllowedModels, BudgetKRW: base.BudgetKRW, ExpiresAt: base.ExpiresAt}}
	d, errResp := s.decideSR(ctx, route, number, "issue", who, keyID)
	if errResp != nil {
		return out, errResp
	}
	out.Decision = d
	now := time.Now().UTC()
	if d.Outcome == srOutcomeVerified {
		app, problem := s.applySRFields(d.Values, base, now)
		if problem != "" {
			return out, srErr(http.StatusUnprocessableEntity, "ITSM 응답 값을 쓸 수 없어 키를 발급하지 않았습니다: "+problem, "invalid_request_error", "sr_field_invalid")
		}
		out.App = app
	}
	out.Record = srRecord(d, out.App, now)
	return out, nil
}

// storeIssuedKey writes the key with its SR limits in one transaction.
func (s *Server) storeIssuedKey(r *http.Request, record store.APIKeyRecord, sr issuedSR) *meKeyError {
	err := s.db.IssueAPIKey(r.Context(), record, store.IssueAPIKeyOptions{
		UniqueActiveSR: sr.Decision.Config.UniqueActive && sr.Record.Number != "",
		Limits:         sr.App.Limits,
		Actor:          "itsm_sr:" + sr.Record.Number,
		NewQuotaID:     func() string { return newID("quota") },
	})
	if errors.Is(err, store.ErrSRInUse) {
		return srErr(http.StatusConflict, "이 SR로 이미 사용 중인 키가 있습니다. SR 하나로 활성 키를 하나만 발급할 수 있습니다", "invalid_request_error", "sr_in_use")
	}
	if err != nil {
		return srErr(http.StatusInternalServerError, err.Error(), "server_error", "api_key_create_failed")
	}
	if l := sr.App.Limits; l != nil && (l.RPM != nil || l.TPM != nil) {
		if err := s.reloadRateOverrides(r.Context()); err != nil {
			slog.Warn("reload rate limit overrides after an SR key issue failed", "error", err)
		}
	}
	return nil
}

// srScopeCap refuses scopes beyond what the key's ITSM SR allowed. Owners and team
// administrators are held to it; full administrators may override an SR.
func (s *Server) srScopeCap(ctx context.Context, keyID string, scopes []string) *meKeyError {
	sr, found, err := s.db.GetAPIKeySR(ctx, keyID)
	if err != nil {
		return srErr(http.StatusServiceUnavailable, "could not read the key's ITSM SR", "server_error", "key_update_failed")
	}
	if !found || sr.Applied == nil || len(sr.Applied.Scopes) == 0 || scopesWithin(scopes, sr.Applied.Scopes) {
		return nil
	}
	return srErr(http.StatusForbidden, "ITSM SR "+sr.Number+"이(가) 허용한 API("+strings.Join(sr.Applied.Scopes, ", ")+") 밖의 권한은 줄 수 없습니다", "permission_error", "sr_scope_exceeded")
}

// srReactivationConflict refuses turning a key back on when its SR already backs
// another active key and the policy allows one.
func (s *Server) srReactivationConflict(ctx context.Context, keyID string) *meKeyError {
	sr, found, err := s.db.GetAPIKeySR(ctx, keyID)
	if err != nil {
		return srErr(http.StatusServiceUnavailable, "could not read the key's ITSM SR", "server_error", "api_key_update_failed")
	}
	if !found || sr.Number == "" {
		return nil
	}
	state, err := s.loadITSMSR(ctx)
	if err != nil {
		return srErr(http.StatusServiceUnavailable, "ITSM SR 설정을 읽지 못했습니다", "server_error", "sr_config_unavailable")
	}
	if !state.Config.UniqueActive {
		return nil
	}
	inUse, err := s.db.ActiveKeyCarriesSR(ctx, sr.Number, keyID)
	if err != nil {
		return srErr(http.StatusServiceUnavailable, "SR 사용 여부를 확인하지 못했습니다", "server_error", "sr_config_unavailable")
	}
	if inUse {
		return srErr(http.StatusConflict, "이 키의 SR("+sr.Number+")로 이미 다른 활성 키가 있어 다시 켤 수 없습니다", "invalid_request_error", "sr_in_use")
	}
	return nil
}
