//go:build unit

package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func opsAttrIntPtr(v int) *int { return &v }

func TestComputeOpsErrorAttributionRules(t *testing.T) {
	tests := []struct {
		name         string
		log          OpsErrorLog
		wantCategory string
		wantRule     string
	}{
		// ---- client_error ---------------------------------------------------
		{
			name:         "owner client bad request",
			log:          OpsErrorLog{Phase: "request", Owner: "client", Raw: OpsErrorRawFields{ClientStatusCode: 400}},
			wantCategory: OpsAttributionClientError, wantRule: "invalid_request",
		},
		{
			name:         "4xx without owner is client fault",
			log:          OpsErrorLog{Phase: "auth", Owner: "platform", Raw: OpsErrorRawFields{ClientStatusCode: 401}},
			wantCategory: OpsAttributionClientError, wantRule: "unauthorized",
		},
		{
			name:         "forbidden",
			log:          OpsErrorLog{Phase: "auth", Raw: OpsErrorRawFields{ClientStatusCode: 403}},
			wantCategory: OpsAttributionClientError, wantRule: "forbidden",
		},
		{
			name:         "request too large",
			log:          OpsErrorLog{Phase: "request", Raw: OpsErrorRawFields{ClientStatusCode: 413}},
			wantCategory: OpsAttributionClientError, wantRule: "request_too_large",
		},
		{
			name:         "client owned 429 stays client error",
			log:          OpsErrorLog{Phase: "request", Owner: "client", Raw: OpsErrorRawFields{ClientStatusCode: 429}},
			wantCategory: OpsAttributionClientError, wantRule: "client_rate_limit",
		},
		{
			name:         "upstream 400 passed through is client fault",
			log:          OpsErrorLog{Phase: "upstream", Owner: "provider", Raw: OpsErrorRawFields{ClientStatusCode: 400, UpstreamStatusCode: opsAttrIntPtr(400)}},
			wantCategory: OpsAttributionClientError, wantRule: "invalid_request",
		},
		{
			name:         "upstream 413 passed through is client fault",
			log:          OpsErrorLog{Phase: "upstream", Raw: OpsErrorRawFields{ClientStatusCode: 413, UpstreamStatusCode: opsAttrIntPtr(413)}},
			wantCategory: OpsAttributionClientError, wantRule: "request_too_large",
		},
		{
			name:         "upstream 422 passed through is client fault",
			log:          OpsErrorLog{Phase: "account_auth", Raw: OpsErrorRawFields{ClientStatusCode: 422, UpstreamStatusCode: opsAttrIntPtr(422)}},
			wantCategory: OpsAttributionClientError, wantRule: "invalid_request",
		},
		{
			name:         "provider owned 400 without phase is client fault",
			log:          OpsErrorLog{Phase: "internal", Owner: "provider", Raw: OpsErrorRawFields{ClientStatusCode: 502, UpstreamStatusCode: opsAttrIntPtr(400)}},
			wantCategory: OpsAttributionClientError, wantRule: "invalid_request",
		},
		{
			name:         "gateway auth 401 with stale upstream status stays client fault",
			log:          OpsErrorLog{Phase: "auth", Owner: "client", Raw: OpsErrorRawFields{ClientStatusCode: 401, UpstreamStatusCode: opsAttrIntPtr(401)}},
			wantCategory: OpsAttributionClientError, wantRule: "unauthorized",
		},
		{
			name:         "historical row falls back to status_code",
			log:          OpsErrorLog{Phase: "request", StatusCode: 404},
			wantCategory: OpsAttributionClientError, wantRule: "not_found",
		},
		// ---- gateway_no_account ---------------------------------------------
		{
			name:         "routing phase without reason",
			log:          OpsErrorLog{Phase: "routing", Owner: "platform", Raw: OpsErrorRawFields{ClientStatusCode: 503}},
			wantCategory: OpsAttributionGatewayNoAccount, wantRule: "no_available_account",
		},
		{
			name:         "quota auto pause reason",
			log:          OpsErrorLog{Phase: "routing", Raw: OpsErrorRawFields{ClientStatusCode: 503, ErrorReason: "quota_auto_pause_5h"}},
			wantCategory: OpsAttributionGatewayNoAccount, wantRule: "quota_auto_pause_5h",
		},
		{
			name:         "capacity full maps to concurrency_full",
			log:          OpsErrorLog{Phase: "routing", Raw: OpsErrorRawFields{ClientStatusCode: 503, ErrorReason: RoutingReasonCapacityFull}},
			wantCategory: OpsAttributionGatewayNoAccount, wantRule: RoutingReasonConcurrencyFull,
		},
		{
			name:         "unknown reason is generic",
			log:          OpsErrorLog{Phase: "routing", Raw: OpsErrorRawFields{ClientStatusCode: 503, ErrorReason: OpsNoAccountReasonUnknown}},
			wantCategory: OpsAttributionGatewayNoAccount, wantRule: "no_available_account",
		},
		{
			name:         "reason without routing phase",
			log:          OpsErrorLog{Phase: "upstream", Raw: OpsErrorRawFields{ClientStatusCode: 503, ErrorReason: OpsNoAccountReasonModelRateLimited}},
			wantCategory: OpsAttributionGatewayNoAccount, wantRule: OpsNoAccountReasonModelRateLimited,
		},
		{
			name:         "no available accounts message",
			log:          OpsErrorLog{Phase: "internal", Message: "No available accounts: pool=0", Raw: OpsErrorRawFields{ClientStatusCode: 503}},
			wantCategory: OpsAttributionGatewayNoAccount, wantRule: "no_available_account",
		},
		// ---- upstream_rate_limit --------------------------------------------
		{
			name:         "upstream 429",
			log:          OpsErrorLog{Phase: "upstream", Owner: "provider", Raw: OpsErrorRawFields{ClientStatusCode: 429, UpstreamStatusCode: opsAttrIntPtr(429)}},
			wantCategory: OpsAttributionUpstreamRateLimit, wantRule: "upstream_429",
		},
		{
			name:         "upstream 429 surfaced as 502",
			log:          OpsErrorLog{Phase: "upstream", Owner: "provider", Raw: OpsErrorRawFields{ClientStatusCode: 502, UpstreamStatusCode: opsAttrIntPtr(429)}},
			wantCategory: OpsAttributionUpstreamRateLimit, wantRule: "upstream_429",
		},
		{
			name:         "client 429 from provider",
			log:          OpsErrorLog{Phase: "upstream", Owner: "provider", Raw: OpsErrorRawFields{ClientStatusCode: 429}},
			wantCategory: OpsAttributionUpstreamRateLimit, wantRule: "upstream_429",
		},
		{
			name:         "upstream 529 overloaded",
			log:          OpsErrorLog{Phase: "upstream", Raw: OpsErrorRawFields{ClientStatusCode: 503, UpstreamStatusCode: opsAttrIntPtr(529)}},
			wantCategory: OpsAttributionUpstreamRateLimit, wantRule: "upstream_overloaded",
		},
		{
			name:         "overloaded error type",
			log:          OpsErrorLog{Phase: "upstream", Type: "overloaded_error", Raw: OpsErrorRawFields{ClientStatusCode: 503}},
			wantCategory: OpsAttributionUpstreamRateLimit, wantRule: "upstream_overloaded",
		},
		{
			name:         "quota keyword in upstream message",
			log:          OpsErrorLog{Phase: "upstream", Raw: OpsErrorRawFields{ClientStatusCode: 502, UpstreamErrorMessage: "You exceeded your current quota"}},
			wantCategory: OpsAttributionUpstreamRateLimit, wantRule: "upstream_quota",
		},
		{
			name:         "concurrency keyword",
			log:          OpsErrorLog{Phase: "upstream", Message: "Concurrency limit exceeded", Raw: OpsErrorRawFields{ClientStatusCode: 503}},
			wantCategory: OpsAttributionUpstreamRateLimit, wantRule: RoutingReasonConcurrencyFull,
		},
		// ---- upstream_error -------------------------------------------------
		{
			name:         "upstream 500",
			log:          OpsErrorLog{Phase: "upstream", Owner: "provider", Raw: OpsErrorRawFields{ClientStatusCode: 502, UpstreamStatusCode: opsAttrIntPtr(500)}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_5xx",
		},
		{
			name:         "upstream 504 is timeout",
			log:          OpsErrorLog{Phase: "upstream", Raw: OpsErrorRawFields{ClientStatusCode: 502, UpstreamStatusCode: opsAttrIntPtr(504)}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_timeout",
		},
		{
			name:         "network timeout text",
			log:          OpsErrorLog{Phase: "network", Message: "read tcp: i/o timeout", Raw: OpsErrorRawFields{ClientStatusCode: 502}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_timeout",
		},
		{
			name:         "context deadline exceeded",
			log:          OpsErrorLog{Phase: "upstream", Message: "context deadline exceeded", Raw: OpsErrorRawFields{ClientStatusCode: 502}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_timeout",
		},
		{
			name:         "network connection refused",
			log:          OpsErrorLog{Phase: "network", Message: "dial tcp: connection refused", Raw: OpsErrorRawFields{ClientStatusCode: 502}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_network",
		},
		{
			name:         "upstream 401 hidden behind 502",
			log:          OpsErrorLog{Phase: "upstream", Raw: OpsErrorRawFields{ClientStatusCode: 502, UpstreamStatusCode: opsAttrIntPtr(401)}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_auth",
		},
		// 上游 4xx 原样透传给客户端：账号 / 上游问题，不能算客户端的错。
		{
			name:         "upstream 401 passed through",
			log:          OpsErrorLog{Phase: "upstream", Owner: "provider", Raw: OpsErrorRawFields{ClientStatusCode: 401, UpstreamStatusCode: opsAttrIntPtr(401)}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_auth",
		},
		{
			name:         "upstream 403 passed through in account_auth phase",
			log:          OpsErrorLog{Phase: "account_auth", Raw: OpsErrorRawFields{ClientStatusCode: 403, UpstreamStatusCode: opsAttrIntPtr(403)}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_auth",
		},
		{
			name:         "upstream 402 passed through",
			log:          OpsErrorLog{Phase: "upstream", Raw: OpsErrorRawFields{ClientStatusCode: 402, UpstreamStatusCode: opsAttrIntPtr(402)}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_payment_required",
		},
		{
			name:         "upstream 404 passed through",
			log:          OpsErrorLog{Phase: "upstream", Owner: "provider", Raw: OpsErrorRawFields{ClientStatusCode: 404, UpstreamStatusCode: opsAttrIntPtr(404)}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_not_found",
		},
		{
			name:         "upstream 409 passed through falls back to class",
			log:          OpsErrorLog{Phase: "upstream", Raw: OpsErrorRawFields{ClientStatusCode: 409, UpstreamStatusCode: opsAttrIntPtr(409)}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_4xx",
		},
		{
			name:         "provider owned 401 without phase",
			log:          OpsErrorLog{Phase: "internal", Owner: "provider", Raw: OpsErrorRawFields{ClientStatusCode: 401, UpstreamStatusCode: opsAttrIntPtr(401)}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_auth",
		},
		{
			name:         "upstream phase without status",
			log:          OpsErrorLog{Phase: "upstream", Raw: OpsErrorRawFields{ClientStatusCode: 502}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_error",
		},
		{
			name:         "account auth failure",
			log:          OpsErrorLog{Phase: "account_auth", Owner: "provider", Raw: OpsErrorRawFields{ClientStatusCode: 502, UpstreamStatusCode: opsAttrIntPtr(0)}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_error",
		},
		{
			name:         "upstream status without phase",
			log:          OpsErrorLog{Phase: "internal", Raw: OpsErrorRawFields{ClientStatusCode: 502, UpstreamStatusCode: opsAttrIntPtr(503)}},
			wantCategory: OpsAttributionUpstreamError, wantRule: "upstream_5xx",
		},
		// ---- internal -------------------------------------------------------
		{
			name:         "internal error",
			log:          OpsErrorLog{Phase: "internal", Message: "panic recovered", Raw: OpsErrorRawFields{ClientStatusCode: 500}},
			wantCategory: OpsAttributionInternal, wantRule: "internal_error",
		},
		{
			name:         "internal timeout is not upstream",
			log:          OpsErrorLog{Phase: "internal", Message: "db timeout", Raw: OpsErrorRawFields{ClientStatusCode: 500}},
			wantCategory: OpsAttributionInternal, wantRule: "internal_error",
		},
		{
			name:         "empty row",
			log:          OpsErrorLog{},
			wantCategory: OpsAttributionInternal, wantRule: "internal_error",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeOpsErrorAttribution(&tc.log, "")
			require.NotNil(t, got)
			require.Equal(t, tc.wantCategory, got.Category)
			require.Equal(t, tc.wantRule, got.Rule)
		})
	}
}

func TestComputeOpsErrorAttributionFields(t *testing.T) {
	log := &OpsErrorLog{
		Phase:   "upstream",
		Owner:   "provider",
		Message: "Upstream request failed",
		Raw: OpsErrorRawFields{
			ClientStatusCode:     429,
			UpstreamStatusCode:   opsAttrIntPtr(429),
			UpstreamErrorMessage: "  Rate limit reached for gpt-5  ",
		},
	}
	got := ComputeOpsErrorAttribution(log, `{"error":{"message":"Rate limit reached"}}`)
	require.Equal(t, 429, got.ClientStatus)
	require.NotNil(t, got.UpstreamStatus)
	require.Equal(t, 429, *got.UpstreamStatus)
	require.Equal(t, "上游限流（upstream_429）：Rate limit reached for gpt-5", got.Summary)
	require.Equal(t, `{"error":{"message":"Rate limit reached"}}`, got.RawResponse)
}

func TestComputeOpsErrorAttributionEdges(t *testing.T) {
	require.Nil(t, ComputeOpsErrorAttribution(nil, "x"))

	noBrief := ComputeOpsErrorAttribution(&OpsErrorLog{Phase: "routing", StatusCode: 503}, "")
	require.Equal(t, "网关选号失败（no_available_account）", noBrief.Summary)
	require.Nil(t, noBrief.UpstreamStatus)
	require.Equal(t, 503, noBrief.ClientStatus)

	long := ComputeOpsErrorAttribution(&OpsErrorLog{Phase: "internal", Message: strings.Repeat("错", 500)}, strings.Repeat("x", OpsAttributionRawMaxLen+100))
	require.Len(t, long.RawResponse, OpsAttributionRawMaxLen)
	require.LessOrEqual(t, len(long.Summary), len("网关内部错误（internal_error）：")+opsAttributionBriefMaxLen)
	require.True(t, strings.HasSuffix(long.Summary, "错"))
}

func TestOpsErrorAttributionRawResponseSources(t *testing.T) {
	detail := &OpsErrorLogDetail{OpsErrorLog: OpsErrorLog{Message: "msg"}, ErrorBody: "body", UpstreamErrorDetail: "detail"}
	require.Equal(t, "detail", opsDetailRawResponse(detail))
	detail.UpstreamErrorDetail = "  "
	require.Equal(t, "body", opsDetailRawResponse(detail))
	detail.ErrorBody = ""
	detail.UpstreamErrorMessage = "upstream"
	require.Equal(t, "upstream", opsDetailRawResponse(detail))
}

func TestAttachOpsErrorAttributionsJSON(t *testing.T) {
	list := &OpsErrorLogList{Errors: []*OpsErrorLog{
		{ID: 1, Phase: "routing", Raw: OpsErrorRawFields{ClientStatusCode: 503, ErrorReason: "quota_auto_pause_7d"}},
		nil,
	}}
	attachOpsErrorAttributions(list)
	attachOpsErrorAttributions(nil)
	require.Equal(t, "quota_auto_pause_7d", list.Errors[0].Attribution.Rule)

	raw, err := json.Marshal(list.Errors[0])
	require.NoError(t, err)
	var shape map[string]any
	require.NoError(t, json.Unmarshal(raw, &shape))
	attribution, ok := shape["attribution"].(map[string]any)
	require.True(t, ok)
	for _, key := range []string{"category", "rule", "client_status", "upstream_status", "summary"} {
		require.Contains(t, attribution, key)
	}
	require.NotContains(t, attribution, "raw_response", "list rows leave raw_response to the detail endpoint")
	require.NotContains(t, shape, "Raw")

	detail := &OpsErrorLogDetail{OpsErrorLog: OpsErrorLog{Phase: "upstream"}, UpstreamStatusCode: opsAttrIntPtr(502), ErrorBody: "bad gateway"}
	detail.Raw.UpstreamStatusCode = detail.UpstreamStatusCode
	attachOpsErrorDetailAttribution(detail)
	attachOpsErrorDetailAttribution(nil)
	require.Equal(t, OpsAttributionUpstreamError, detail.Attribution.Category)
	require.Equal(t, "upstream_5xx", detail.Attribution.Rule)
	require.Equal(t, "bad gateway", detail.Attribution.RawResponse)
}
