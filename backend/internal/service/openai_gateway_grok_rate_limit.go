package service

// ========================================================================
// Grok 额度快照、限流冷却 reset 推算与调度阈值 extra 更新
// ========================================================================

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
)

func (s *OpenAIGatewayService) updateGrokUsageSnapshot(ctx context.Context, account *Account, snapshot *xai.QuotaSnapshot) {
	s.updateGrokUsageSnapshotWithRateLimit(ctx, account, snapshot, true)
}

func (s *OpenAIGatewayService) updateGrokUsageSnapshotWithRateLimit(ctx context.Context, account *Account, snapshot *xai.QuotaSnapshot, installRateLimit bool) {
	if s == nil || account == nil || account.ID <= 0 || snapshot == nil {
		return
	}
	accountID := account.ID
	now := time.Now()
	resetAt, resetSource, hasActiveLimit := grokRateLimitReset(snapshot, now)
	if hasActiveLimit {
		normalizeGrokExhaustedWindowResets(snapshot, resetAt, now)
	}
	critical := snapshot.StatusCode == http.StatusTooManyRequests || hasActiveLimit
	if s.codexSnapshotThrottle != nil {
		allowed := s.codexSnapshotThrottle.Allow(accountID, now)
		if !critical && !allowed {
			return
		}
	}

	updates := map[string]any{
		grokQuotaSnapshotExtraKey: snapshot,
	}
	// Also derive the scheduling-threshold extras (grok_sched_*) the evaluator
	// reads in grokThresholdCandidates. Without this writer the admin-configured
	// Grok auto-pause threshold could never fire (the read side was dead config).
	for k, v := range buildGrokSchedulerExtraUpdates(snapshot) {
		updates[k] = v
	}
	stateCtx := ctx
	if hasActiveLimit {
		var cancel context.CancelFunc
		stateCtx, cancel = openAIAccountStateContext(ctx)
		defer cancel()
	}
	// Account pointers on the request path are per-request copies (Redis/DB decode),
	// not a shared in-process cache. Mutating Extra here matches token refresh /
	// rate-limit writers; do not reuse the same *Account across goroutines.
	if account.Extra == nil {
		account.Extra = map[string]any{}
	}
	account.Extra[grokQuotaSnapshotExtraKey] = snapshot
	if s.accountRepo != nil {
		_ = s.accountRepo.UpdateExtra(stateCtx, accountID, updates)
	}
	// Error responses are reconciled by handleGrokAccountUpstreamError. Pool-mode
	// API keys retain the snapshot for observability but leave account health to
	// the upstream pool. Other accounts install the immediate runtime and durable
	// rate-limit state when the observed window is exhausted.
	if installRateLimit && hasActiveLimit && !account.IsPoolMode() {
		s.rateLimitGrok(stateCtx, account, resetAt, resetSource)
	}
}

func (s *OpenAIGatewayService) updateGrokUsageFromResponse(ctx context.Context, account *Account, headers http.Header, statusCode int) {
	snapshot := parseGrokQuotaSnapshot(headers, statusCode, time.Now())
	if snapshot == nil {
		return
	}
	stampGrokQuotaSnapshotForPlan(account, snapshot, grokRequestedModelFromCtx(ctx))
	s.observeGrokQuota(ctx, grokQuotaObservationInput{
		Account: account, Model: grokRequestedModelFromCtx(ctx), Source: GrokQuotaObservationSourceResponse,
		StatusCode: statusCode, Headers: headers, Snapshot: snapshot,
	})
	s.updateGrokUsageSnapshot(ctx, account, snapshot)
}

func parseGrokQuotaSnapshot(headers http.Header, statusCode int, now time.Time) *xai.QuotaSnapshot {
	snapshot := xai.ParseQuotaHeaders(headers, statusCode)
	if snapshot == nil && statusCode == http.StatusTooManyRequests {
		return &xai.QuotaSnapshot{
			StatusCode: statusCode,
			UpdatedAt:  now.UTC().Format(time.RFC3339),
		}
	}
	return snapshot
}

func normalizeGrokExhaustedWindowResets(snapshot *xai.QuotaSnapshot, resetAt, now time.Time) {
	if snapshot == nil || !resetAt.After(now) {
		return
	}
	for _, window := range []*xai.QuotaWindow{snapshot.Requests, snapshot.Tokens} {
		if window == nil || window.Remaining == nil || *window.Remaining > 0 {
			continue
		}
		candidate := time.Time{}
		if window.ResetUnix != nil && *window.ResetUnix > 0 {
			candidate = time.Unix(*window.ResetUnix, 0)
		} else if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(window.ResetAt)); err == nil {
			candidate = parsed
		}
		if !candidate.After(now) {
			candidate = resetAt
		}
		resetUnix := candidate.Unix()
		window.ResetUnix = &resetUnix
		window.ResetAt = candidate.UTC().Format(time.RFC3339)
	}
}

// grokRateLimitReset 返回 Grok 限流截止时间及其真实来源
// （header:retry-after / header:x-ratelimit-reset-* / default），写冷却记录用。
func grokRateLimitReset(snapshot *xai.QuotaSnapshot, now time.Time) (time.Time, string, bool) {
	if snapshot == nil {
		return time.Time{}, "", false
	}
	source := ""

	// Retry-After is xAI's explicit retry boundary. Use the observation time so
	// a persisted snapshot does not start a fresh cooldown every time it is read.
	retryAfterExpired := false
	var resetAt time.Time
	if snapshot.RetryAfterSeconds != nil && *snapshot.RetryAfterSeconds > 0 {
		retryAfterResetAt := grokSnapshotObservedAt(snapshot, now).Add(time.Duration(*snapshot.RetryAfterSeconds) * time.Second)
		if retryAfterResetAt.After(now) {
			resetAt = retryAfterResetAt
			source = RetryAfterSourceHeaderRetryAfter
		} else {
			retryAfterExpired = true
		}
	}

	exhausted := false
	for _, window := range []*xai.QuotaWindow{snapshot.Requests, snapshot.Tokens} {
		if window == nil || window.Remaining == nil || *window.Remaining > 0 {
			continue
		}
		exhausted = true
		candidate := time.Time{}
		if window.ResetUnix != nil && *window.ResetUnix > 0 {
			candidate = time.Unix(*window.ResetUnix, 0)
		} else if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(window.ResetAt)); err == nil {
			candidate = parsed
		}
		if candidate.After(now) && candidate.After(resetAt) {
			resetAt = candidate
			source = RetryAfterSourceHeaderRateLimitReset
		}
	}
	if !resetAt.IsZero() {
		return resetAt, source, true
	}
	// An observed Retry-After is an absolute boundary once combined with the
	// snapshot timestamp. Do not turn an expired persisted snapshot into a new
	// rolling fallback cooldown, but still allow a later explicit window reset.
	if retryAfterExpired {
		return time.Time{}, "", false
	}
	return grokRateLimitFallbackReset(snapshot, exhausted, now)
}

// grokRateLimitFallbackReset 是上游没给任何截止时间时的兜底：
//
//	remaining-requests / remaining-tokens ≤ 0 → 观测时刻 + 60s（整个滑动窗口）
//	只有 429、没有可用限额头               → now + 20s
//	其余                                   → 不限流
func grokRateLimitFallbackReset(snapshot *xai.QuotaSnapshot, exhausted bool, now time.Time) (time.Time, string, bool) {
	if exhausted {
		if resetAt := grokSnapshotObservedAt(snapshot, now).Add(grokRateLimitWindow); resetAt.After(now) {
			return resetAt, RetryAfterSourceDefault, true
		}
	}
	if snapshot.StatusCode == http.StatusTooManyRequests {
		return now.Add(grokRateLimit429FallbackCooldown), RetryAfterSourceDefault, true
	}
	return time.Time{}, "", false
}

// grokSnapshotObservedAt 返回快照的观测时刻（UpdatedAt），缺失或无法解析时退回 now。
// 以观测时刻为基准，持久化的旧快照被再次读取时不会凭空开启一轮新冷却。
func grokSnapshotObservedAt(snapshot *xai.QuotaSnapshot, now time.Time) time.Time {
	if snapshot == nil {
		return now
	}
	if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(snapshot.UpdatedAt)); err == nil {
		return parsed
	}
	return now
}

func normalizeGrokRateLimitResetAt(resetAt, now time.Time) time.Time {
	if !resetAt.After(now) {
		resetAt = now.Add(grokRateLimit429FallbackCooldown)
	}
	return resetAt
}

// persistGrokRateLimit 把 Grok 的限流落成 (账号, 模型) 级冷却；model 为空时只记日志。
// 截止时间来自 xAI 的 Retry-After / x-ratelimit 窗口头（grokRateLimitResetAt），
// 解析不到时为默认冷却。
func persistGrokRateLimit(ctx context.Context, repo AccountRepository, account *Account, model string, resetAt time.Time, source string) {
	if repo == nil || account == nil || account.ID <= 0 {
		return
	}
	scope := account.modelCooldownScope(ctx, modelCooldownRequestModel(ctx, model))
	if scope == "" {
		slog.Warn("grok_model_cooldown_skipped_no_model", "account_id", account.ID)
		return
	}
	now := time.Now()
	if !resetAt.After(now) || source == "" {
		source = RetryAfterSourceDefault
	}
	resetAt = normalizeGrokRateLimitResetAt(resetAt, now)
	stateCtx, cancel := openAIAccountStateContext(ctx)
	defer cancel()
	// 429：解析到上游等待就采用（resetAt 即上游等待），否则 resetAt 本身就是默认冷却。
	parsed := source != RetryAfterSourceDefault
	cooldown := ModelCooldown{
		Scope:      scope,
		Reason:     ModelCooldownReasonUpstream429,
		StatusCode: http.StatusTooManyRequests,
	}.withTiming(now, resetAt.Sub(now), source, parsed, parsed, resetAt.Sub(now))
	writeAccountModelCooldown(stateCtx, repo, account, cooldown, now)
}

func (s *OpenAIGatewayService) rateLimitGrok(ctx context.Context, account *Account, resetAt time.Time, source string) {
	if s == nil || account == nil {
		return
	}
	now := time.Now()
	resetAt = normalizeGrokRateLimitResetAt(resetAt, now)
	model := grokRequestedModelFromCtx(ctx)
	persistGrokRateLimit(ctx, s.accountRepo, account, model, resetAt, source)

	// Propagate a short team+model cool so sibling OAuth accounts on the same
	// xAI team skip the hot model without waiting for each to hit 429 alone.
	// Empty model is a no-op inside markGrokTeamModelRateLimit.
	if model != "" {
		markGrokTeamModelRateLimit(account, model, resolveGrokTeamRateLimitUntil(resetAt, now))
	}
}

// buildGrokSchedulerExtraUpdates derives the grok_sched_* scheduling snapshot
// (utilization percent + reset time) consumed by EvaluateAccountSchedulingThreshold.
// Utilization is the most-constrained of the requests/tokens windows.
func buildGrokSchedulerExtraUpdates(snapshot *xai.QuotaSnapshot) map[string]any {
	if snapshot == nil {
		return nil
	}
	util, reset, ok := grokSnapshotUtilization(snapshot)
	if !ok {
		return nil
	}
	now := time.Now()
	updates := map[string]any{
		"grok_sched_utilization":      util,
		"grok_sched_usage_updated_at": now.UTC().Format(time.RFC3339),
	}
	if reset == nil {
		// xAI 不下发 reset 头。缺了截止时间，阈值评估器会直接放弃停调（阈值形同虚设），
		// 所以按 60s 滑动窗口推算：观测时刻 + 60s。
		fallback := grokSnapshotObservedAt(snapshot, now).Add(grokRateLimitWindow)
		reset = &fallback
	}
	// 防御：调度阈值暂停时长由 grok_sched_reset_at 决定。若上游返回脏的
	// reset 头（例如把相对毫秒 "6000" 误当相对秒解析出 ~33h 的未来时刻），
	// 不设上限会把耗尽账号长时间锁死。xAI 配额窗口不会超过一天，因此对
	// 未来时刻做 grokMaxSchedulingResetHorizon 钳制；过去/无效值直接不写。
	if reset.After(now) {
		capped := *reset
		if horizon := now.Add(grokMaxSchedulingResetHorizon); capped.After(horizon) {
			capped = horizon
		}
		updates["grok_sched_reset_at"] = capped.UTC().Format(time.RFC3339)
	}
	return updates
}

// grokSnapshotUtilization returns the highest window utilization (0-100) across
// the requests/tokens quota windows and the reset time of that window.
func grokSnapshotUtilization(snapshot *xai.QuotaSnapshot) (float64, *time.Time, bool) {
	if snapshot == nil {
		return 0, nil, false
	}
	best := -1.0
	var bestReset *time.Time
	consider := func(window *xai.QuotaWindow) {
		if window == nil || window.Limit == nil || *window.Limit <= 0 || window.Remaining == nil {
			return
		}
		remaining := *window.Remaining
		if remaining < 0 {
			remaining = 0
		}
		util := (1 - float64(remaining)/float64(*window.Limit)) * 100
		if util < 0 {
			util = 0
		}
		if util > 100 {
			util = 100
		}
		if util > best {
			best = util
			if window.ResetUnix != nil {
				t := time.Unix(*window.ResetUnix, 0).UTC()
				bestReset = &t
			} else {
				bestReset = nil
			}
		}
	}
	consider(snapshot.Requests)
	consider(snapshot.Tokens)
	if best < 0 {
		return 0, nil, false
	}
	return best, bestReset, true
}

// grokMaxSchedulingResetHorizon bounds how far into the future a Grok
// scheduling-threshold pause (grok_sched_reset_at) may be set, so a malformed
// upstream reset header can't park an over-threshold account for days. xAI quota
// windows do not exceed ~a day.
const grokMaxSchedulingResetHorizon = 25 * time.Hour

// grokTeamRateLimitModelContextKey carries the upstream model for team cools.
type grokTeamRateLimitModelContextKey struct{}

// withGrokTeamRateLimitModel attaches the upstream model name for rate-limit
// side effects (team+model cool). Safe when model is empty.
func withGrokTeamRateLimitModel(ctx context.Context, model string) context.Context {
	model = strings.TrimSpace(model)
	if model == "" || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, grokTeamRateLimitModelContextKey{}, model)
}

func grokRequestedModelFromCtx(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	model, _ := ctx.Value(grokTeamRateLimitModelContextKey{}).(string)
	return strings.TrimSpace(model)
}
