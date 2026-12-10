package service

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// ============================================================================
// 分组成员逐项体检
// ----------------------------------------------------------------------------
// 诊断表 1 的每一行除了「卡在哪一关」，还要回答六个是非题与几项读数：
//
//	status_ok       账号状态（启用、可调度、未过期、无临时封锁）
//	quota_limited   配置了额度窗口 / 自动暂停阈值
//	quota_ok        没有越过任何额度阈值
//	model_supported 支持本次请求模型
//	model_cooldown  本模型正在冷却（extra.model_rate_limits 或进程内模型封锁）
//	has_slot        load_current < load_max
//
// 一切时间窗都以选号时刻 at 求值（见 routing_selection_capture.go）。
// 冷却记录兼容新旧两种形态：旧条目只有 rate_limited_at / rate_limit_reset_at，
// 新条目多出 reason / retry_after_seconds / retry_after_source（合约 §1）。
// 纯函数，不做 I/O。
// ============================================================================

// RoutingAccountChecks is the per-member checklist of the group table.
type RoutingAccountChecks struct {
	StatusOK       bool `json:"status_ok"`
	QuotaLimited   bool `json:"quota_limited"`   // account has quota windows / auto-pause thresholds configured
	QuotaOK        bool `json:"quota_ok"`        // not over any quota threshold
	ModelSupported bool `json:"model_supported"` // serves the requested model
	ModelCooldown  bool `json:"model_cooldown"`  // currently cooling for the requested model
	HasSlot        bool `json:"has_slot"`        // load_current < load_max
}

// routingQuotaBlockSources are blocks that mean "over a quota threshold"
// rather than "account state is broken".
var routingQuotaBlockSources = map[string]bool{
	AccountSchedulingBlockQuotaAutoPause: true,
	AccountSchedulingBlockQuotaExceeded:  true,
}

// routingModelCooldown is the model cooldown active at the selection time.
type routingModelCooldown struct {
	until      time.Time
	reason     string
	retryAfter *int
	source     string
}

// detail renders the cooldown for reason_detail, e.g.
// "upstream_429 · retry-after 305s (header:retry-after)".
func (c routingModelCooldown) detail() string {
	if c.retryAfter == nil {
		return c.reason
	}
	text := fmt.Sprintf("%s · retry-after %ds", c.reason, *c.retryAfter)
	if c.source != "" {
		text += " (" + c.source + ")"
	}
	return text
}

// routingModelCooldownAt returns the cooldown that kept model off a at the
// instant at (nil when none): the latest-ending model_rate_limits entry among
// the model's scopes, else an in-process model block. Entries written after
// at did not exist when the scheduler looked and are ignored.
func routingModelCooldownAt(ctx context.Context, a *Account, model string, blocks []AccountSchedulingBlock, at time.Time) *routingModelCooldown {
	if a == nil || model == "" {
		return nil
	}
	// 冷却 scope 与写入侧同源：调度模型经账号映射一次（modelCooldownScope），
	// 存储条目与进程内模型封锁都按 scope 查，而不是按原始请求模型字面比对。
	scopes := a.modelRateLimitKeysForRequest(ctx, model)
	limits, _ := a.Extra[modelRateLimitsKey].(map[string]any)
	var best *routingModelCooldown
	for _, scope := range scopes {
		entry, _ := limits[scope].(map[string]any)
		if c := parseRoutingModelCooldown(entry, at); c != nil && (best == nil || c.until.After(best.until)) {
			best = c
		}
	}
	if best != nil {
		return best
	}
	return routingModelBlockCooldown(blocks, append(slices.Clip(scopes), model))
}

// routingModelScopes is every key a model-scoped record of a may use for
// model: the cooldown scopes (modelCooldownScope + family keys) plus the
// model itself. 诊断侧所有模型级比对都走它，与写入/调度同源。
func routingModelScopes(ctx context.Context, a *Account, model string) []string {
	if a == nil || model == "" {
		return nil
	}
	return append(slices.Clip(a.modelRateLimitKeysForRequest(ctx, model)), model)
}

// parseRoutingModelCooldown reads one model_rate_limits entry (old or new
// shape); nil unless it was active at at.
func parseRoutingModelCooldown(entry map[string]any, at time.Time) *routingModelCooldown {
	until, ok := routingEntryTime(entry, "rate_limit_reset_at")
	if !ok || !at.Before(until) {
		return nil
	}
	if since, ok := routingEntryTime(entry, "rate_limited_at"); ok && since.After(at) {
		return nil
	}
	c := &routingModelCooldown{until: until.UTC(), reason: OpsNoAccountReasonModelRateLimited}
	if reason, _ := entry["reason"].(string); reason != "" {
		c.reason = reason
	}
	if seconds, ok := resolveAccountExtraNumber(entry, "retry_after_seconds"); ok {
		n := int(seconds)
		c.retryAfter = &n
	}
	c.source, _ = entry["retry_after_source"].(string)
	return c
}

func routingEntryTime(entry map[string]any, key string) (time.Time, bool) {
	raw, _ := entry[key].(string)
	if raw == "" {
		return time.Time{}, false
	}
	t, err := parseTime(raw)
	return t, err == nil
}

// routingModelBlockCooldown maps an in-process model block on any of the
// model's scopes to a cooldown; DiagnoseAccountScheduling already evaluated
// it at the same time. 进程内封锁按映射后的模型记账，所以拿 scope 集合比对。
func routingModelBlockCooldown(blocks []AccountSchedulingBlock, scopes []string) *routingModelCooldown {
	for _, b := range blocks {
		if b.Source == AccountSchedulingBlockModelRuntime && b.Until != nil && slices.Contains(scopes, b.Model) {
			return &routingModelCooldown{until: *b.Until, reason: OpsNoAccountReasonModelRateLimited}
		}
	}
	return nil
}

// routingCandidateCooldown is the scheduler's own model_rate_limited verdict
// for an in-pool candidate, used when extra carries no matching entry.
func routingCandidateCooldown(c RoutingCandidate, inPool bool) *routingModelCooldown {
	if !inPool || c.Reason != OpsNoAccountReasonModelRateLimited || c.RecoverAt == nil {
		return nil
	}
	return &routingModelCooldown{until: c.RecoverAt.UTC(), reason: OpsNoAccountReasonModelRateLimited}
}

// routingAccountChecks answers the checklist for one member row.
func routingAccountChecks(m routingGroupMember, row RoutingGroupAccount, model string, cooling bool) *RoutingAccountChecks {
	statusOK, quotaOK := m.account.IsActive() && m.account.Schedulable, true
	for _, b := range m.scheduling.Blocks {
		_, modelScoped := modelScopedSchedulingBlockSources[b.Source]
		switch {
		case routingQuotaBlockSources[b.Source]:
			quotaOK = false
		case !modelScoped:
			statusOK = false
		}
	}
	return &RoutingAccountChecks{
		StatusOK:       statusOK,
		QuotaLimited:   m.quotaLimited || !quotaOK,
		QuotaOK:        quotaOK,
		ModelSupported: model == "" || m.account.IsModelSupported(model),
		ModelCooldown:  cooling,
		HasSlot:        row.LoadCurrent < row.LoadMax,
	}
}

// routingQuotaLimited reports whether a has any quota window or auto-pause
// threshold configured; quotaCtx carries the global auto-pause defaults.
func routingQuotaLimited(quotaCtx context.Context, a *Account) bool {
	if a.SupportsAccountQuota() && a.HasAnyQuotaLimit() {
		return true
	}
	if !a.IsOpenAI() {
		return false
	}
	if ResolveCodexCreditsMode(a.Extra) == CodexCreditsModeOff {
		return true
	}
	t5h, t7d := resolveOpenAIQuotaAutoPauseThresholds(quotaCtx, a)
	return (t5h > 0 && !resolveAccountExtraBool(a.Extra, "auto_pause_5h_disabled")) ||
		(t7d > 0 && !resolveAccountExtraBool(a.Extra, "auto_pause_7d_disabled"))
}

// routingQuotaUsedPct is the Codex window usage in percent at at; nil when the
// account never reported it. A window that already reset reads as 0.
func routingQuotaUsedPct(a *Account, window string, at time.Time) *float64 {
	if _, ok := resolveAccountExtraNumber(a.Extra, "codex_"+window+"_used_percent"); !ok {
		return nil
	}
	pct := readOpenAIQuotaUsedPercent(a.Extra, window)
	if openAIQuotaWindowReset(a.Extra, window, at) {
		pct = 0
	}
	return &pct
}
