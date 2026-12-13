package service

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// ============================================================================
//  Grok 上游对「请求本身」的确定性拒绝（400 / 422）
// ----------------------------------------------------------------------------
//  xAI 在 JSON 反序列化 / schema 校验失败时返回 422（偶尔 400），例如：
//    {"error":"Failed to deserialize the JSON body into the target type:
//              input[14]: unknown item type \"compaction_trigger\"; ..."}
//  同一份请求体在任何账号上都会得到同样的结果，所以：
//    - 不在同账号重试，不换号（NextAccountStop）；
//    - 不写任何账号 / 模型冷却，不临时停调，不计入账号调度失败；
//    - 把上游真实状态码与原因交还客户端（由 handler 按流式状态渲染）。
//  已有专门处理的 400/422 一律不归入此类，保持原行为：
//    encrypted_content / compaction blob 恢复、额度 / 计费 / 限流 / 容量 /
//    兼容性分类、账号鉴权与停用类文案、管理员临时停调规则、自定义错误码。
// ============================================================================

// UpstreamRequestRejectedReason 标记上游对请求本身的确定性拒绝。
const UpstreamRequestRejectedReason GatewayFailureReason = "upstream_request_rejected"

// grokRequestRejectionMessageLimit 回给客户端的上游原因最大字节数。
const grokRequestRejectionMessageLimit = 1000

// grokAccountRejectionPhrases 出现即说明是账号 / 凭据层面的问题，不是请求非法。
var grokAccountRejectionPhrases = []string{
	"api key", "api-key", "apikey", "unauthorized", "unauthenticated",
	"organization has been disabled", "identity verification",
	"credit balance", "permission",
}

// isGrokRequestRejection 判断 Grok 上游 400/422 是否为请求本身的确定性拒绝。
func isGrokRequestRejection(account *Account, statusCode int, body []byte) bool {
	if statusCode != http.StatusBadRequest && statusCode != http.StatusUnprocessableEntity {
		return false
	}
	if account == nil || !account.ShouldHandleErrorCode(statusCode) {
		return false
	}
	if isGrokInvalidEncryptedContentResponse(statusCode, body) || isGrokAccountLevelRejection(body) {
		return false
	}
	if classifyGrokUpstreamFailure(statusCode, body, "").Class != GrokFailureNone {
		return false
	}
	return len(matchTempUnschedulableRules(account, statusCode, body)) == 0
}

// isGrokAccountLevelRejection 识别借 400 返回的鉴权 / 停用 / 计费类账号问题。
func isGrokAccountLevelRejection(body []byte) bool {
	low := strings.ToLower(string(body))
	if isGrokSpendingLimitError(body) || grokAccountAccessMessage(low) {
		return true
	}
	for _, phrase := range grokAccountRejectionPhrases {
		if strings.Contains(low, phrase) {
			return true
		}
	}
	return false
}

// grokUpstreamErrorMessage 兼容 xAI 的扁平 {"error":"..."} 与 OpenAI 嵌套错误体。
func grokUpstreamErrorMessage(body []byte) string {
	if msg := strings.TrimSpace(extractUpstreamErrorMessage(body)); msg != "" {
		return msg
	}
	_, msg := parseGrokUpstreamErrorJSON(string(body))
	return msg
}

// grokRequestRejectionMessage 生成回给客户端的原因：脱敏 + 截断，空则兜底。
func grokRequestRejectionMessage(body []byte) string {
	msg := sanitizeUpstreamErrorMessage(grokUpstreamErrorMessage(body))
	msg = strings.TrimSpace(truncateString(msg, grokRequestRejectionMessageLimit))
	if msg == "" {
		return openAIUpstreamClientErrorFallbackMessage
	}
	return msg
}

// newGrokRequestRejection 记录观测并构造「不重试、不换号」的终止错误。
// ctx 需已绑定上游模型（withGrokTeamRateLimitModel），供额度观测归属。
func (s *OpenAIGatewayService) newGrokRequestRejection(ctx context.Context, c *gin.Context, account *Account, resp *http.Response, body []byte) *UpstreamFailoverError {
	s.observeGrokQuota(ctx, grokQuotaObservationInput{
		Account: account, Model: grokRequestedModelFromCtx(ctx), Source: GrokQuotaObservationSourceError,
		StatusCode: resp.StatusCode, Headers: resp.Header, Body: body,
	})
	body = s.redactAgentIdentitySensitiveBody(ctx, account, body)
	message := grokRequestRejectionMessage(body)
	setOpsUpstreamError(c, resp.StatusCode, message, sanitizeOpsUpstreamResponseBody(string(body)))
	return &UpstreamFailoverError{
		StatusCode:        resp.StatusCode,
		ResponseBody:      body,
		ResponseHeaders:   resp.Header.Clone(),
		Scope:             GatewayFailureScopeRequest,
		Reason:            UpstreamRequestRejectedReason,
		NextAccountAction: NextAccountStop,
		ClientStatusCode:  resp.StatusCode,
		ClientMessage:     message,
	}
}

// IsUpstreamRequestRejected 报告该错误是否为上游对请求本身的确定性拒绝。
func (e *UpstreamFailoverError) IsUpstreamRequestRejected() bool {
	return e != nil && e.Reason == UpstreamRequestRejectedReason
}

// UpstreamRequestRejectionCode 返回上游错误体中的 code（可能为空）。
func (e *UpstreamFailoverError) UpstreamRequestRejectionCode() string {
	if e == nil {
		return ""
	}
	if code := strings.TrimSpace(extractUpstreamErrorCode(e.ResponseBody)); code != "" {
		return code
	}
	code, _ := parseGrokUpstreamErrorJSON(string(e.ResponseBody))
	return code
}
