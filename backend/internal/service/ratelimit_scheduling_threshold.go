package service

import (
	"context"
	"log/slog"
	"time"
)

// =============================================================================
// 调度阈值：调度期实时判定
// =============================================================================
//
// 阈值判定只读账号当前的用量快照（accounts.extra），不再落成 temp_unschedulable。
//
// 为什么不能落库：上游经常比快照里的 reset_at 更早开启新窗口。一旦把 reset_at 固化成
// "暂停到 X"，账号就拿不到流量、快照也就不会再被响应头刷新，只能干等到 X 或人工解除
// （生产事故：账号被停到 12-17，上游 12-13 已开新窗口、实际用量 3%）。
//
// 实时判定让快照成为唯一真相源：响应头 / 额度卡探针 / OpenAIThresholdUsageRefresher
// 任一路径写入新快照后，下一次选号立即按新数据放行；reset_at 一过也自然放行。

// ApplyAccountSchedulingThreshold 按管理员配置的平台阈值实时判定账号是否应被排除调度。
// 返回 true 表示账号当前超阈值且窗口未重置，本次选号应跳过它。
//
// 账号级排除不写任何持久状态；唯一的副作用是 Anthropic Fable 的模型级限流
// （只挡 Fable 模型、不影响整号），沿用原有的落库语义。
func (s *RateLimitService) ApplyAccountSchedulingThreshold(ctx context.Context, account *Account) bool {
	if s == nil || s.settingService == nil || account == nil || account.ID <= 0 {
		return false
	}
	if !account.IsActive() || !account.Schedulable {
		return false
	}

	now := time.Now().UTC()
	thresholds := s.settingService.GetAccountSchedulingThresholds(ctx)
	decision := EvaluateAccountSchedulingThreshold(account, thresholds, now)
	if !decision.ShouldPause {
		s.applyAnthropicFableSchedulingThreshold(ctx, account, thresholds, now)
		s.noteSchedulingThresholdReleased(account.ID)
		return false
	}
	s.noteSchedulingThresholdExcluded(account, decision)
	return true
}

// noteSchedulingThresholdExcluded 仅在排除状态首次出现或窗口变化时记一次观测与日志，
// 避免每次选号都刷屏。
func (s *RateLimitService) noteSchedulingThresholdExcluded(account *Account, decision AccountSchedulingThresholdDecision) {
	untilUnix := decision.Until.Unix()
	if prev, loaded := s.thresholdExclusions.Swap(account.ID, untilUnix); loaded && prev == untilUnix {
		return
	}
	s.quotaWindowWorker.Load().ObservePause(account, decision.Window, *decision.Until, decision.UsedPercent)
	slog.Info("account_scheduling_threshold_excluded",
		"account_id", account.ID,
		"platform", decision.Platform,
		"window", decision.Window,
		"scope", decision.Scope,
		"threshold_percent", decision.ThresholdPercent,
		"used_percent", decision.UsedPercent,
		"until", decision.Until.UTC())
}

// noteSchedulingThresholdReleased 在账号从"被排除"回到"可调度"时记一次日志。
func (s *RateLimitService) noteSchedulingThresholdReleased(accountID int64) {
	if _, loaded := s.thresholdExclusions.LoadAndDelete(accountID); loaded {
		slog.Info("account_scheduling_threshold_released", "account_id", accountID)
	}
}

func (s *RateLimitService) applyAnthropicFableSchedulingThreshold(ctx context.Context, account *Account, thresholds map[string]int, now time.Time) {
	if s.accountRepo == nil {
		return
	}
	decision := evaluateAnthropicFableSchedulingThreshold(account, thresholds, now)
	if !decision.ShouldPause || decision.Until == nil || !decision.Until.After(now) {
		return
	}
	if account.isRateLimitActiveForKey(anthropicFableRateLimitKey) {
		return
	}

	reason := BuildDetailedAccountSchedulingThresholdReason(AccountSchedulingThresholdReasonInput{
		Platform:         decision.Platform,
		Window:           decision.Window,
		Scope:            decision.Scope,
		ThresholdPercent: decision.ThresholdPercent,
		UsedPercent:      decision.UsedPercent,
		Until:            *decision.Until,
		Now:              now,
	})
	setAccountModelRateLimitSnapshot(account, anthropicFableRateLimitKey, *decision.Until, reason, now)
	if err := s.accountRepo.SetModelRateLimit(ctx, account.ID, anthropicFableRateLimitKey, *decision.Until, reason); err != nil {
		slog.Warn("anthropic_fable_scheduling_threshold_set_model_limit_failed",
			"account_id", account.ID,
			"threshold_percent", decision.ThresholdPercent,
			"used_percent", decision.UsedPercent,
			"until", decision.Until.UTC(),
			"error", err)
		return
	}

	slog.Info("anthropic_fable_scheduling_threshold_model_limited",
		"account_id", account.ID,
		"scope", anthropicFableRateLimitKey,
		"threshold_percent", decision.ThresholdPercent,
		"used_percent", decision.UsedPercent,
		"until", decision.Until.UTC())
}
