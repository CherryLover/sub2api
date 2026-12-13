package service

// SanitizeStoredCredentials strips secrets that must never be persisted on the
// account credentials map after conversion to OAuth tokens (Grok Web SSO / password).
// Call from admin create/update/import/apply-oauth paths.
//
// Cookie is always stripped: bulk paths may pass an empty platform label, and
// session-jar residue must never sit next to OAuth tokens on any platform.
// The platform argument is retained for call-site clarity / future scrubbing.
func SanitizeStoredCredentials(platform string, creds map[string]any) map[string]any {
	if creds == nil {
		return nil
	}
	_ = platform
	for _, key := range []string{
		"password", "sso_token", "sso", "sso-rw", "clearTextPassword", "cookie",
	} {
		delete(creds, key)
	}
	return creds
}

// ============================================================================
// 重新授权凭据合并
// ============================================================================

// oauthGrantCredentialKeys 列出"由一次 OAuth 授权签发/派生"的非敏感身份键。
// 它们只属于签发它们的那次授权：重新授权时一律以新授权为准，新授权没给就删除，
// 绝不能从旧授权继承——否则换号重授权会把旧账号的 chatgpt_account_id、
// auth_mode=personal_access_token、project_id 等挂到新 token 上，导致请求打到错误身份。
//
// 敏感键（access_token / refresh_token / id_token 等）不在此列：
// 它们的"未提供则保留"语义由 UpdateAccount → MergePreservingSensitiveCreds 统一负责。
var oauthGrantCredentialKeys = []string{
	// 通用
	"token_type", "expires_in", "expires_at", "scope", "email", "client_id",
	// OpenAI
	"chatgpt_account_id", "chatgpt_user_id", "organization_id", "plan_type",
	"subscription_expires_at", "chatgpt_account_is_fedramp",
	openAIAuthModeCredentialKey, openAIAuthModeLegacyCredentialKey,
	// Anthropic
	"org_uuid", "account_uuid", "email_address",
	// Gemini / Antigravity
	"project_id", "oauth_type", "tier_id",
	// Grok
	"sub", "team_id", "subscription_tier", "entitlement_status",
}

// MergeReauthCredentials 计算重新授权后应落库的 credentials（返回新 map，不修改入参）：
//   - 用户配置（model_mapping、compact_model_mapping、account_scheduling_threshold、
//     请求头覆写、base_url 等）从 existing 保留；
//   - 授权身份键（oauthGrantCredentialKeys）完全由 incoming 决定；
//   - incoming 中的任何键覆盖 existing。
func MergeReauthCredentials(existing, incoming map[string]any) map[string]any {
	base := make(map[string]any, len(existing))
	for k, v := range existing {
		base[k] = v
	}
	for _, key := range oauthGrantCredentialKeys {
		delete(base, key)
	}
	out := make(map[string]any, len(incoming))
	for k, v := range incoming {
		out[k] = v
	}
	return MergeCredentials(base, out)
}
