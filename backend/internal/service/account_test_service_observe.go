package service

// ==========================================================================
// 账号连通性测试 · 结果观测与账号状态写入
// Grok 测试响应的状态回写、OpenAI 429 到模型级冷却的同步。
// ==========================================================================

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"time"
)

func (s *AccountTestService) observeGrokTestResponse(ctx context.Context, account *Account, resp *http.Response) {
	if resp == nil {
		return
	}
	if resp.StatusCode < http.StatusBadRequest {
		// 探测成功：清零该 (账号, 模型) 的 5xx / 空上游连续失败计数。
		resetGrokModelFailureStreak(account.ID, account.modelCooldownScope(ctx, grokRequestedModelFromCtx(ctx)))
	}
	now := time.Now()
	// Error bodies carry Grok's free-usage, billing, and content-policy
	// classifications when quota headers are absent. Read only non-success
	// responses here, then restore the body because the caller still needs it
	// for the user-facing test result.
	var responseBody []byte
	if resp.StatusCode >= http.StatusBadRequest && resp.Body != nil {
		responseBody, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(responseBody))
	}
	snapshot := parseGrokQuotaSnapshot(resp.Header, resp.StatusCode, now)
	stampGrokQuotaSnapshotForPlan(account, snapshot, grokRequestedModelFromCtx(ctx))
	if snapshot != nil && s.accountRepo != nil {
		resetAt, resetSource, limited := grokRateLimitReset(snapshot, now)
		if limited {
			normalizeGrokExhaustedWindowResets(snapshot, resetAt, now)
		}
		_ = s.accountRepo.UpdateExtra(ctx, account.ID, map[string]any{
			grokQuotaSnapshotExtraKey: snapshot,
		})
		if limited {
			persistGrokRateLimit(ctx, s.accountRepo, account, grokRequestedModelFromCtx(ctx), resetAt, resetSource)
		}
	}
	if s.accountRepo == nil || len(responseBody) == 0 {
		if resp.StatusCode == http.StatusPaymentRequired && s.accountRepo != nil {
			stateCtx, cancel := openAIAccountStateContext(ctx)
			defer cancel()
			_ = s.accountRepo.SetTempUnschedulable(stateCtx, account.ID, now.Add(30*time.Minute), "grok payment required")
		}
		return
	}
	if isGrokContentPolicyRejection(resp.StatusCode, responseBody) {
		return
	}
	decision := classifyGrokUpstreamFailure(resp.StatusCode, responseBody, "")
	if decision.Class == GrokFailureFreeUsage {
		if resetAt, resetSource, limited := grokRateLimitReset(snapshot, now); limited && resetAt.After(now) {
			persistGrokRateLimit(ctx, s.accountRepo, account, grokRequestedModelFromCtx(ctx), resetAt, resetSource)
		} else {
			stateCtx, cancel := openAIAccountStateContext(ctx)
			_ = s.accountRepo.SetTempUnschedulable(stateCtx, account.ID, now.Add(grokFreeUsageProbeCooldown), "grok free usage exhausted")
			cancel()
		}
		return
	}
	if decision.Class == GrokFailureBilling && (isGrokSpendingLimitError(responseBody) || strings.Contains(strings.ToLower(decision.Reason), "credit")) {
		// 消费上限是账号额度状态（非限流）：整号临时停调到账期结束。
		stateCtx, cancel := openAIAccountStateContext(ctx)
		defer cancel()
		_ = s.accountRepo.SetTempUnschedulable(stateCtx, account.ID, grokSpendingLimitResetAt(account, now), "grok spending limit reached")
		return
	}
	cooldown := time.Duration(0)
	reason := ""
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		cooldown, reason = 10*time.Minute, "grok oauth token unauthorized"
	case http.StatusPaymentRequired:
		cooldown, reason = 30*time.Minute, "grok payment required"
	case http.StatusForbidden:
		// 与网关一致：拿得到模型时未分类 403 只做 (账号, 模型) 2m→5m→30m 阶梯冷却，不整号停调。
		if decision.Class != GrokFailureBilling && applyGrokForbiddenModelBackoff(ctx, s.accountRepo, account, resp.Header, responseBody) {
			return
		}
		cooldown, reason = 30*time.Minute, "grok entitlement or subscription tier denied"
	default:
		if usesGrokModelBackoff(resp.StatusCode, decision) {
			// 与网关一致：普通 5xx / 空上游只做 (账号, 模型) 递增冷却，不整号停调。
			t := UpstreamThrottle{StatusCode: resp.StatusCode, Headers: resp.Header, Body: responseBody}
			grokServerErrorBackoff.Apply(ctx, s.accountRepo, account, grokRequestedModelFromCtx(ctx), t)
			return
		}
		if resp.StatusCode >= 500 {
			// 容量等其它 5xx 类别不在本次范围，保持原 2 分钟整号冷却。
			cooldown, reason = 2*time.Minute, "grok upstream temporary error"
		}
	}
	if decision.Class == GrokFailureBilling && cooldown == 0 {
		cooldown, reason = 30*time.Minute, "grok payment required"
	}
	if cooldown > 0 {
		stateCtx, cancel := openAIAccountStateContext(ctx)
		defer cancel()
		until := now.Add(cooldown)
		if account.TempUnschedulableUntil != nil && account.TempUnschedulableUntil.After(until) {
			until = *account.TempUnschedulableUntil
		}
		_ = s.accountRepo.SetTempUnschedulable(
			stateCtx,
			account.ID,
			until,
			reason,
		)
	}
}

// reconcileOpenAI429State 把账号测试撞到的 429 同步成 (账号, 模型) 级冷却。
// 只在上游给出了等待时间时才冷却（测试请求不套默认冷却，避免手动测试把模型压出调度）。
func (s *AccountTestService) reconcileOpenAI429State(ctx context.Context, account *Account, model string, headers http.Header, body []byte) {
	if s == nil || s.accountRepo == nil || account == nil {
		return
	}

	persistOpenAI429PlanType(ctx, s.accountRepo, account, body)

	now := time.Now()
	wait, source, ok := ParseUpstreamRetryAfter(http.StatusTooManyRequests, headers, body, now)
	scope := account.modelCooldownScope(ctx, model)
	if !ok || scope == "" {
		return
	}
	writeAccountModelCooldown(ctx, s.accountRepo, account, ModelCooldown{
		Scope:      scope,
		Reason:     ModelCooldownReasonUpstream429,
		StatusCode: http.StatusTooManyRequests,
		Message:    modelCooldownMessage(body),
	}.withTiming(now, wait, source, true, true, 0), now)

	if account.Status == StatusError {
		if err := s.accountRepo.ClearError(ctx, account.ID); err != nil {
			return
		}
		account.Status = StatusActive
		account.ErrorMessage = ""
	}
}
