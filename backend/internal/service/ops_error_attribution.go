package service

import (
	"net/http"
	"strings"
)

// ============================================================================
// 错误归因：读取时由纯函数从一行错误日志算出，历史行同样生效，不落库。
// ----------------------------------------------------------------------------
// 规则按序命中第一条：
//   client_error        owner=client，或客户端状态码 4xx 且非 429；
//                       上游透传的错误只认 400/413/422（请求本身有问题）
//   gateway_no_account  phase=routing，或无可用账号
//   upstream_rate_limit 429 / 过载 / 配额 / 并发
//   upstream_error      上游 5xx / 超时 / 网络 / 其他上游失败
//   internal            其余
// 规则即数据：新增归类只需往 opsAttributionRules 里加一行。
// ============================================================================

// Values of OpsErrorAttribution.Category.
const (
	OpsAttributionClientError       = "client_error"
	OpsAttributionGatewayNoAccount  = "gateway_no_account"
	OpsAttributionUpstreamRateLimit = "upstream_rate_limit"
	OpsAttributionUpstreamError     = "upstream_error"
	OpsAttributionInternal          = "internal"
)

const (
	OpsAttributionRawMaxLen       = 8 << 10
	opsAttributionBriefMaxLen     = 300
	opsAttributionRuleInternal    = "internal_error"
	opsAttributionRuleNoAccount   = "no_available_account"
	opsErrNoAvailableAccountsText = "no available account"
)

// OpsErrorAttribution is the unified "why did this request fail" block.
type OpsErrorAttribution struct {
	Category       string `json:"category"`
	Rule           string `json:"rule"`
	ClientStatus   int    `json:"client_status"`
	UpstreamStatus *int   `json:"upstream_status"`
	Summary        string `json:"summary"`
	RawResponse    string `json:"raw_response,omitempty"` // 仅详情接口返回
}

// OpsErrorRawFields are row columns read only to compute the attribution.
type OpsErrorRawFields struct {
	ClientStatusCode     int
	UpstreamStatusCode   *int
	ErrorReason          string
	UpstreamErrorMessage string
}

// opsAttributionFacts is the normalized view the rules match against.
type opsAttributionFacts struct {
	phase    string
	owner    string
	errType  string
	reason   string
	text     string // lower-cased messages, for keyword rules
	client   int
	upstream int // 0 = no upstream status
}

var opsAttributionRules = []struct {
	category string
	rule     func(f opsAttributionFacts) string // "" = no match
}{
	{OpsAttributionClientError, opsClientErrorRule},
	{OpsAttributionGatewayNoAccount, opsNoAccountRule},
	{OpsAttributionUpstreamRateLimit, opsRateLimitRule},
	{OpsAttributionUpstreamError, opsUpstreamErrorRule},
}

var opsAttributionLabels = map[string]string{
	OpsAttributionClientError:       "客户端请求错误",
	OpsAttributionGatewayNoAccount:  "网关选号失败",
	OpsAttributionUpstreamRateLimit: "上游限流",
	OpsAttributionUpstreamError:     "上游异常",
	OpsAttributionInternal:          "网关内部错误",
}

var opsClientStatusRules = map[int]string{
	http.StatusUnauthorized:          "unauthorized",
	http.StatusPaymentRequired:       "payment_required",
	http.StatusForbidden:             "forbidden",
	http.StatusNotFound:              "not_found",
	http.StatusRequestEntityTooLarge: "request_too_large",
	http.StatusTooManyRequests:       "client_rate_limit",
}

// opsUpstreamClientFaultStatuses 是上游透传错误里真正归咎于客户端请求的状态码；
// 其余（401/402/403/404…）是账号凭证、余额或上游配置问题，交给上游规则。
var opsUpstreamClientFaultStatuses = map[int]bool{
	http.StatusBadRequest:            true,
	http.StatusRequestEntityTooLarge: true,
	http.StatusUnprocessableEntity:   true,
}

var opsUpstreamStatusRules = map[int]string{
	http.StatusUnauthorized:    "upstream_auth",
	http.StatusForbidden:       "upstream_auth",
	http.StatusPaymentRequired: "upstream_payment_required",
	http.StatusNotFound:        "upstream_not_found",
}

var opsUpstreamStatusClassRules = map[int]string{
	4: "upstream_4xx",
	5: "upstream_5xx",
}

// ComputeOpsErrorAttribution classifies one error log. raw is the upstream
// error body / original error text shown as raw_response.
func ComputeOpsErrorAttribution(e *OpsErrorLog, raw string) *OpsErrorAttribution {
	if e == nil {
		return nil
	}
	f := newOpsAttributionFacts(e)
	category, rule := classifyOpsAttribution(f)
	return &OpsErrorAttribution{
		Category:       category,
		Rule:           rule,
		ClientStatus:   f.client,
		UpstreamStatus: e.Raw.UpstreamStatusCode,
		Summary:        opsAttributionSummary(category, rule, opsAttributionBrief(e)),
		RawResponse:    truncateRoutingText(raw, OpsAttributionRawMaxLen),
	}
}

func classifyOpsAttribution(f opsAttributionFacts) (category, rule string) {
	for _, r := range opsAttributionRules {
		if code := r.rule(f); code != "" {
			return r.category, code
		}
	}
	return OpsAttributionInternal, opsAttributionRuleInternal
}

func newOpsAttributionFacts(e *OpsErrorLog) opsAttributionFacts {
	f := opsAttributionFacts{
		phase:   strings.ToLower(strings.TrimSpace(e.Phase)),
		owner:   strings.ToLower(strings.TrimSpace(e.Owner)),
		errType: strings.ToLower(e.Type),
		reason:  strings.TrimSpace(e.Raw.ErrorReason),
		text:    strings.ToLower(e.Message + "\n" + e.Raw.UpstreamErrorMessage),
		client:  e.Raw.ClientStatusCode,
	}
	if f.client <= 0 {
		f.client = e.StatusCode
	}
	if e.Raw.UpstreamStatusCode != nil {
		f.upstream = *e.Raw.UpstreamStatusCode
	}
	return f
}

func opsClientErrorRule(f opsAttributionFacts) string {
	status, fault := f.clientFault()
	if !fault {
		return ""
	}
	if rule, ok := opsClientStatusRules[status]; ok {
		return rule
	}
	return "invalid_request"
}

// clientFault 判定错误是否归咎于客户端，并返回据以判定的状态码。
func (f opsAttributionFacts) clientFault() (status int, fault bool) {
	if f.upstreamReported() {
		return f.upstream, opsUpstreamClientFaultStatuses[f.upstream]
	}
	client4xx := f.client >= 400 && f.client < 500 && f.client != http.StatusTooManyRequests
	return f.client, f.owner == "client" || client4xx
}

// upstreamReported 表示状态码来自上游响应（而非网关自身鉴权 / 校验）。
func (f opsAttributionFacts) upstreamReported() bool {
	if f.upstream <= 0 {
		return false
	}
	return f.phase == "upstream" || f.phase == "account_auth" || f.owner == "provider"
}

func opsNoAccountRule(f opsAttributionFacts) string {
	noAccount := f.phase == "routing" || f.reason != "" || strings.Contains(f.text, opsErrNoAvailableAccountsText)
	switch {
	case !noAccount:
		return ""
	case f.reason == "" || f.reason == OpsNoAccountReasonUnknown:
		return opsAttributionRuleNoAccount
	default:
		return routingCandidateReason(f.reason)
	}
}

func opsRateLimitRule(f opsAttributionFacts) string {
	switch {
	case f.upstream == http.StatusTooManyRequests || f.client == http.StatusTooManyRequests:
		return "upstream_429"
	case f.upstream == 529 || strings.Contains(f.errType, "overloaded"):
		return "upstream_overloaded"
	case strings.Contains(f.text, "quota"):
		return "upstream_quota"
	case strings.Contains(f.text, "concurrency"):
		return RoutingReasonConcurrencyFull
	}
	return ""
}

func opsUpstreamErrorRule(f opsAttributionFacts) string {
	switch {
	case !f.fromUpstream():
		return ""
	case f.isTimeout():
		return "upstream_timeout"
	case f.phase == "network":
		return "upstream_network"
	}
	if rule, ok := opsUpstreamStatusRules[f.upstream]; ok {
		return rule
	}
	if rule, ok := opsUpstreamStatusClassRules[f.upstream/100]; ok {
		return rule
	}
	return "upstream_error"
}

func (f opsAttributionFacts) fromUpstream() bool {
	switch f.phase {
	case "upstream", "network", "account_auth":
		return true
	}
	return f.upstream > 0
}

func (f opsAttributionFacts) isTimeout() bool {
	return f.upstream == http.StatusGatewayTimeout || f.client == http.StatusGatewayTimeout ||
		strings.Contains(f.text, "timeout") || strings.Contains(f.text, "deadline exceeded")
}

func opsAttributionBrief(e *OpsErrorLog) string {
	brief := strings.TrimSpace(e.Raw.UpstreamErrorMessage)
	if brief == "" {
		brief = strings.TrimSpace(e.Message)
	}
	return truncateRoutingText(brief, opsAttributionBriefMaxLen)
}

func opsAttributionSummary(category, rule, brief string) string {
	head := opsAttributionLabels[category] + "（" + rule + "）"
	if brief == "" {
		return head
	}
	return head + "：" + brief
}

// opsDetailRawResponse prefers the upstream error body over derived text.
func opsDetailRawResponse(d *OpsErrorLogDetail) string {
	return firstNonBlank(d.UpstreamErrorDetail, d.ErrorBody, d.UpstreamErrorMessage, d.Message)
}

func firstNonBlank(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// attachOpsErrorAttributions fills Attribution on every list row. 列表不带
// raw_response（≤8KB/行会把分页撑爆），展开时由详情接口补全。
func attachOpsErrorAttributions(list *OpsErrorLogList) {
	if list == nil {
		return
	}
	for _, e := range list.Errors {
		if e != nil {
			e.Attribution = ComputeOpsErrorAttribution(e, "")
		}
	}
}

// attachOpsErrorDetailAttribution fills Attribution on a detail row.
func attachOpsErrorDetailAttribution(d *OpsErrorLogDetail) {
	if d != nil {
		d.Attribution = ComputeOpsErrorAttribution(&d.OpsErrorLog, opsDetailRawResponse(d))
	}
}
