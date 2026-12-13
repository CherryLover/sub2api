package service

// ============================================================================
//  管理员编辑保存时的 extra 归属规则
// ----------------------------------------------------------------------------
//  编辑弹窗提交的是打开弹窗那一刻的 extra 快照，UpdateAccount 又是整体覆盖。
//  若不加区分，后端在此期间写入的运行时状态（模型冷却、用量快照、探测结果……）
//  会被旧快照抹掉，已过期的冷却也会被重新写回。
//
//  两类键，以数据库为准的程度不同：
//    runtimeExtraKeys    —— 后端独占：忽略请求里的值，保留数据库现值（缺失则不写）。
//    quotaUsageExtraKeys —— 配额用量（历史语义）：数据库有值时以数据库为准，
//                           数据库没有时沿用请求值。
//
//  显式清除（清除限流 / 恢复状态 / 重置配额 / 清内存封锁）都走独立接口与
//  定向 SQL，不依赖编辑保存，不受此规则影响。
// ============================================================================

// runtimeExtraKeys 由网关 / 调度 / 限流 / 观测 / 探测 / 刷新等后端链路写入，
// 管理员编辑无权覆盖。新增运行时键时请同步登记在这里。
var runtimeExtraKeys = buildRuntimeExtraKeys()

// quotaUsageExtraKeys 由计费链路累加的配额用量与窗口起点。
var quotaUsageExtraKeys = []string{
	"quota_used",
	"quota_daily_used",
	"quota_daily_start",
	"quota_weekly_used",
	"quota_weekly_start",
	"quota_monthly_used",
	"quota_monthly_start",
	"quota_monthly_prorated_limit",
	"quota_monthly_prorated_until",
}

// fixedRuntimeExtraKeys 是键名固定的运行时键。
var fixedRuntimeExtraKeys = []string{
	// 模型级冷却 / 限流（writeAccountModelCooldown、antigravity 限流等）
	modelRateLimitsKey,
	modelThrottleLastKey,
	lastCooldownEventKey,
	"antigravity_quota_scopes",
	"antigravity_credits_overages", // 旧版 overages 运行态
	"openai_rate_limit_source",     // 旧版账号级限流
	"openai_rate_limit_source_reset_at",
	// Anthropic 被动用量采样
	"session_window_utilization",
	"passive_usage_7d_utilization",
	"passive_usage_7d_reset",
	"passive_usage_7d_oi_utilization",
	"passive_usage_7d_oi_reset",
	"passive_usage_sampled_at",
	// Codex 用量 / credits 快照（codex_credits_mode 是管理员配置，不在此列）
	"codex_primary_used_percent",
	"codex_primary_reset_after_seconds",
	"codex_primary_window_minutes",
	"codex_secondary_used_percent",
	"codex_secondary_reset_after_seconds",
	"codex_secondary_window_minutes",
	"codex_primary_over_secondary_percent",
	"codex_usage_updated_at",
	"codex_5h_used_percent",
	"codex_5h_reset_after_seconds",
	"codex_5h_window_minutes",
	"codex_5h_reset_at",
	"codex_7d_used_percent",
	"codex_7d_reset_after_seconds",
	"codex_7d_window_minutes",
	"codex_7d_reset_at",
	AccountExtraCodexCreditsHas,
	AccountExtraCodexCreditsUnlimited,
	AccountExtraCodexCreditsBalance,
	AccountExtraCodexCreditsPeakBalance,
	AccountExtraCodexCreditsOverageReached,
	AccountExtraCodexCreditsUpdatedAt,
	openaiQuotaResetCreditsKey,
	// Grok 用量 / 账单 / 调度快照与软重授权标记
	grokQuotaSnapshotExtraKey,
	grokBillingExtraKey,
	grokObservedModelsExtraKey,
	"grok_sched_utilization",
	"grok_sched_usage_updated_at",
	"grok_sched_reset_at",
	"grok_needs_reauth",
	"grok_needs_reauth_reason",
	"grok_needs_reauth_at",
	// 上游能力探测结果（openai_responses_mode / openai_compact_mode 是配置，不在此列）
	"openai_responses_supported",
	"openai_compact_supported",
	"openai_compact_checked_at",
	"openai_compact_last_status",
	"openai_compact_last_error",
	// Antigravity 强制刷新标记
	antigravityForceTokenRefreshExtraKey,
	antigravityForceTokenRefreshReasonExtraKey,
	antigravityForceTokenRefreshAtExtraKey,
	// 专用服务托管（上游计费探测 / Ollama Cloud 用量），开关另走 ProbeEnabled 等字段
	UpstreamBillingProbeEnabledExtraKey,
	UpstreamBillingRateSyncEnabledExtraKey,
	UpstreamBillingProbeExtraKey,
	OllamaCloudUsageSessionExtraKey,
	OllamaCloudUsageAutoRefreshExtraKey,
	OllamaCloudUsageSnapshotExtraKey,
}

// cnProviderRuntimeExtraSuffixes 是国产上游 <platform>_<suffix> 形式的用量 / 余额快照。
var cnProviderRuntimeExtraSuffixes = []string{
	cnExtraSuffix5hUsed,
	cnExtraSuffix5hReset,
	cnExtraSuffixWeeklyUsed,
	cnExtraSuffixWeeklyReset,
	cnExtraSuffixUsageUpdated,
	cnBalanceExtraSuffixBalance,
	cnBalanceExtraSuffixCurrency,
	cnBalanceExtraSuffixAvailable,
	cnBalanceExtraSuffixUpdated,
	cnBalanceExtraSuffixBalances,
	cnBalanceExtraSuffixLow,
}

func buildRuntimeExtraKeys() []string {
	keys := append([]string(nil), fixedRuntimeExtraKeys...)
	for _, platform := range []string{PlatformKimi, PlatformZhipu, PlatformDeepseek} {
		for _, suffix := range cnProviderRuntimeExtraSuffixes {
			keys = append(keys, cnExtraKey(platform, suffix))
		}
	}
	return keys
}

// applyBackendOwnedExtra 把后端托管的键从数据库快照 current 覆盖回请求 extra。
// requested 会被原地修改；运行时键先删后补，配额用量键仅在数据库有值时覆盖。
func applyBackendOwnedExtra(requested, current map[string]any) {
	for _, key := range runtimeExtraKeys {
		delete(requested, key)
	}
	for _, keys := range [][]string{runtimeExtraKeys, quotaUsageExtraKeys} {
		for _, key := range keys {
			if v, ok := current[key]; ok {
				requested[key] = v
			}
		}
	}
}
