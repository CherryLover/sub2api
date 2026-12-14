package service

import (
	"encoding/json"
	"net/http"
	"strings"
)

// =============================================================================
// 凭据类临时停调识别
// =============================================================================
//
// 一次成功的 token 刷新只能证伪"凭据失效"这一类停调；429 / 过载 / 流超时 / 调度阈值 /
// 403 冷却 / 管理员错误码规则（非 401）等与凭据无关，刷新成功不代表它们已恢复。

// authTempUnschedReasonPrefixes 是各凭据失效路径写入 temp_unschedulable_reason 的前缀。
var authTempUnschedReasonPrefixes = []string{
	"OAuth 401",                   // ratelimit_service：OAuth 401 冷却（含 "OAuth 401 (no refresh_token)"）
	"Authentication failed (401)", // ratelimit_service：OAuth 401 冷却（无上游消息）
	"token refresh ",              // token_refresh_service 重试耗尽 / antigravity 请求路径刷新失败
}

// authTempUnschedReasons 是 Grok OAuth 凭据失败分类直接写入的原因码。
var authTempUnschedReasons = map[string]struct{}{
	string(GrokCredentialReasonRevoked):          {},
	string(GrokCredentialReasonMissing):          {},
	string(GrokCredentialReasonRefreshTransient): {},
}

// isAuthTempUnschedReason 判断临时停调是否源于凭据失效（可被成功刷新解除）。
func isAuthTempUnschedReason(reason string) bool {
	reason = strings.TrimSpace(reason)
	for _, prefix := range authTempUnschedReasonPrefixes {
		if strings.HasPrefix(reason, prefix) {
			return true
		}
	}
	if _, ok := authTempUnschedReasons[reason]; ok {
		return true
	}
	return tempUnschedRuleStatusCode(reason) == http.StatusUnauthorized
}

// tempUnschedRuleStatusCode 解析错误码规则写入的 TempUnschedState JSON，取触发状态码。
func tempUnschedRuleStatusCode(reason string) int {
	var state TempUnschedState
	if err := json.Unmarshal([]byte(reason), &state); err != nil {
		return 0
	}
	return state.StatusCode
}
