package service

import "time"

// modelCooldownExtraForTest 构造带一条 model_rate_limits 冷却的 Extra（账号级限流已废弃，
// 测试里"限流 / 过载账号"一律用模型级冷却表达）。
func modelCooldownExtraForTest(model string, until time.Time) map[string]any {
	return map[string]any{
		modelRateLimitsKey: map[string]any{
			model: map[string]any{
				"rate_limited_at":     time.Now().UTC().Format(time.RFC3339),
				"rate_limit_reset_at": until.UTC().Format(time.RFC3339),
				"reason":              ModelCooldownReasonUpstream429,
			},
		},
	}
}
