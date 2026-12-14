package service

import (
	"fmt"
	"strings"
)

// =============================================================================
// 上游模型同步能力 —— 单一真相源
// -----------------------------------------------------------------------------
// FetchUpstreamSupportedModels 以 SupportsUpstreamModelSync 作为入口闸门，
// 账号 DTO 也用它向前端暴露 supports_upstream_model_sync，二者无从漂移。
// 新增可同步的账号类型时只改这里的表，并在对应的请求构造分支里实现。
// =============================================================================

// upstreamModelSyncAccountTypes 列出各平台可同步上游模型的账号类型。
// 国产 OpenAI 兼容供应商（kimi/zhipu/deepseek）统一走 API Key，见 IsCNProvider。
var upstreamModelSyncAccountTypes = map[string]map[string]bool{
	PlatformAnthropic:   {AccountTypeAPIKey: true, AccountTypeOAuth: true, AccountTypeSetupToken: true},
	PlatformOpenAI:      {AccountTypeAPIKey: true, AccountTypeOAuth: true},
	PlatformGrok:        {AccountTypeAPIKey: true, AccountTypeOAuth: true},
	PlatformGemini:      {AccountTypeAPIKey: true, AccountTypeOAuth: true, AccountTypeServiceAccount: true},
	PlatformAntigravity: {AccountTypeAPIKey: true, AccountTypeOAuth: true, AccountTypeUpstream: true},
}

// SupportsUpstreamModelSync 报告账号能否使用"同步上游模型"。
func SupportsUpstreamModelSync(account *Account) bool {
	if account == nil || !upstreamModelSyncTypeSupported(account.Platform, account.Type) {
		return false
	}
	// Gemini Code Assist（OAuth + project_id）没有可供同步的模型列表端点。
	return !isGeminiCodeAssistAccount(account)
}

func upstreamModelSyncTypeSupported(platform, accountType string) bool {
	if IsCNProvider(platform) {
		return accountType == AccountTypeAPIKey
	}
	return upstreamModelSyncAccountTypes[platform][accountType]
}

func isGeminiCodeAssistAccount(account *Account) bool {
	return account.IsGemini() && account.Type == AccountTypeOAuth &&
		strings.TrimSpace(account.GetCredential("project_id")) != ""
}

func newUpstreamModelSyncNotSupportedError(account *Account) error {
	return newUpstreamModelSyncUnsupportedError(
		fmt.Sprintf("Upstream model sync is not supported for %s %s accounts", account.Platform, account.Type), nil,
	)
}
