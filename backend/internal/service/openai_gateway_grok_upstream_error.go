package service

// ========================================================================
// Grok 上游错误处理：瞬时模型冷却、账号限流 / 临时下线与 spending limit 识别
// ========================================================================

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

func persistGrokTransientModelCooldown(account *Account, decision GrokUpstreamFailureDecision) bool {
	if account == nil {
		return false
	}
	model := strings.TrimSpace(decision.Model)
	if model == "" {
		return false
	}
	cooldown := decision.Cooldown
	if cooldown <= 0 {
		cooldown = 3 * time.Minute
	}
	markGrokModelTransientBlock(account.ID, model, time.Now().Add(cooldown))
	return true
}

func (s *OpenAIGatewayService) handleGrokAccountUpstreamError(ctx context.Context, account *Account, statusCode int, headers http.Header, responseBody []byte) {
	if s == nil || account == nil {
		return
	}
	// 每个上游错误都入观测流水（含内容审核拒绝与无额度头的错误），先于任何早退分支。
	s.observeGrokQuota(ctx, grokQuotaObservationInput{
		Account: account, Model: grokRequestedModelFromCtx(ctx), Source: GrokQuotaObservationSourceError,
		StatusCode: statusCode, Headers: headers, Body: responseBody,
	})
	if isGrokContentPolicyRejection(statusCode, responseBody) {
		return
	}
	now := time.Now()
	decision := classifyGrokUpstreamFailure(statusCode, responseBody, grokRequestedModelFromCtx(ctx))
	snapshot := parseGrokQuotaSnapshot(headers, statusCode, now)
	stampGrokQuotaSnapshotForPlan(account, snapshot, grokRequestedModelFromCtx(ctx))
	// Capacity 429 is model pressure, not account quota exhaustion. Keep the
	// snapshot for observability but do not install account-level rate limiting;
	// the failover decision below applies a bounded model-scoped block instead.
	s.updateGrokUsageSnapshotWithRateLimit(ctx, account, snapshot, decision.Class != GrokFailureModelCapacity)

	// Body-first free-usage / empty / billing / capacity must run before the
	// status switch so non-429 free-usage bodies still cool the account.
	// Pool-mode still skips durable mutation unless an explicit temp rule matches.
	if decision.ShouldCooldown && decision.Class != GrokFailureNone && decision.Class != GrokFailureRateLimit {
		if account.IsPoolMode() {
			// Allow configured temp rules (403) below; skip default body cools.
		} else {
			// A free-tier exhaustion message describes a rolling usage window. Use
			// an upstream absolute reset (or Retry-After) when available; otherwise
			// apply only a short probe cooldown. Never start a fabricated 24h window
			// at the instant this error was received.
			if decision.Class == GrokFailureFreeUsage {
				if resetAt, resetSource, limited := grokRateLimitReset(parseGrokQuotaSnapshot(headers, statusCode, now), now); limited && resetAt.After(now) {
					if decision.Model != "" && isGrokModelSpecificFreeUsage(strings.ToLower(decision.Reason), decision.Model) {
						markGrokModelQuotaBlock(account.ID, decision.Model, resetAt)
						return
					}
					s.rateLimitGrok(ctx, account, resetAt, resetSource)
					return
				}
			}
			if s.applyGrokUpstreamFailureDecision(ctx, account, decision) {
				return
			}
		}
	}

	if statusCode == http.StatusForbidden && s.applyGrokForbiddenPolicy(ctx, account, responseBody) {
		return
	}
	if account.IsPoolMode() {
		slog.Info("grok_pool_mode_error_state_skipped", "account_id", account.ID, "status_code", statusCode)
		return
	}
	switch statusCode {
	case http.StatusUnauthorized:
		s.tempUnscheduleGrok(ctx, account, 10*time.Minute, "grok credentials unauthorized")
	case http.StatusPaymentRequired:
		// 402 without a body-classified billing decision: keep the legacy 30m cool.
		s.tempUnscheduleGrok(ctx, account, 30*time.Minute, "grok payment required")
	case http.StatusForbidden:
		// Spending-limit already handled by body classifier when phrasing matches.
		if isGrokSpendingLimitError(responseBody) {
			s.pauseGrokSpendingLimit(ctx, account)
			return
		}
		s.coolGrokAfterForbidden(ctx, account, headers, responseBody)
	case http.StatusTooManyRequests:
		// updateGrokUsageSnapshot installs rate-limit state for non-pool accounts.
		// Free-usage 429 was already cooled above via body classification.
	default:
		// 空上游按响应体识别、不看状态码（流式 error 事件可能被映射成非 5xx）。
		if statusCode >= 500 || decision.Class == GrokFailureEmptyUpstream {
			s.coolGrokModelAfterServerError(ctx, account, statusCode, headers, responseBody)
		}
	}
}

// coolGrokModelAfterServerError 普通 5xx（含 GrokFailureServer）与空上游（GrokFailureEmptyUpstream）
// 只冷却 (账号, 模型)：共用一个连续失败计数，5s 起步、翻倍、封顶 120s，成功清零
// （见 model_cooldown_backoff.go）。
// 不整号停调：同账号其它模型照常可调度；换号由 failover 循环负责。
func (s *OpenAIGatewayService) coolGrokModelAfterServerError(ctx context.Context, account *Account, statusCode int, headers http.Header, body []byte) {
	t := UpstreamThrottle{StatusCode: statusCode, Headers: headers, Body: body}
	if c, ok := grokServerErrorBackoff.Apply(ctx, s.accountRepo, account, grokRequestedModelFromCtx(ctx), t); ok {
		slog.Info("grok_server_error_model_cooldown", "account_id", account.ID, "model", c.Scope, "status_code", statusCode, "cooldown_seconds", c.CooldownSeconds)
	}
}

// grokForbiddenCooldownReason 是未分类 403 模型冷却在 model_rate_limits / 限流历史里的原因。
const grokForbiddenCooldownReason = "upstream_403"

// coolGrokAfterForbidden 兜底的未分类 403（非内容审核、非 spending limit、未命中管理员 403 规则）：
// 拿得到模型时只冷却 (账号, 模型)，2m→5m→30m 封顶，成功清零（计数独立于 5xx）；
// 拿不到模型时退回整号停调，时长走同一阶梯的账号维度计数——403 多半是账号问题，不能放过。
// 换号由 failover 循环负责，这里不做同账号重试。
func (s *OpenAIGatewayService) coolGrokAfterForbidden(ctx context.Context, account *Account, headers http.Header, body []byte) {
	if applyGrokForbiddenModelBackoff(ctx, s.accountRepo, account, headers, body) {
		return
	}
	wait := grokForbiddenBackoff.Next(account.ID, "", time.Now())
	s.tempUnscheduleGrok(ctx, account, wait, "grok access or entitlement denied")
}

// applyGrokForbiddenModelBackoff 对未分类 403 落 (账号, 模型) 阶梯冷却；false = 拿不到模型、未落冷却。
// 网关与后台测试探测共用，保证两条路径行为一致。
func applyGrokForbiddenModelBackoff(ctx context.Context, repo AccountRepository, account *Account, headers http.Header, body []byte) bool {
	t := UpstreamThrottle{StatusCode: http.StatusForbidden, Headers: headers, Body: body, Reason: grokForbiddenCooldownReason}
	c, ok := grokForbiddenBackoff.Apply(ctx, repo, account, grokRequestedModelFromCtx(ctx), t)
	if ok {
		slog.Info("grok_forbidden_model_cooldown", "account_id", account.ID, "model", c.Scope, "cooldown_seconds", c.CooldownSeconds)
	}
	return ok
}

// usesGrokModelBackoff 报告一次失败是否走 (账号, 模型) 递增冷却：
// 空上游（合成 502 / 空输出，不看状态码），或普通 5xx（server_error / 仅带限流措辞的 5xx）。
// 容量 / 计费 / 免费额度等另有处理。
func usesGrokModelBackoff(statusCode int, decision GrokUpstreamFailureDecision) bool {
	switch decision.Class {
	case GrokFailureEmptyUpstream:
		return true
	case GrokFailureServer, GrokFailureRateLimit:
		return statusCode >= 500
	}
	return false
}

// resetGrokModelFailureStreak 在 (账号, 模型) 成功一次后清零全部 Grok 递增计数：
// 5xx / 空上游共用计数、该模型的 403 计数，以及无模型兜底用的账号维度 403 计数
// （任一模型成功即说明账号本身可用）。
func resetGrokModelFailureStreak(accountID int64, model string) {
	grokServerErrorBackoff.Reset(accountID, model)
	grokForbiddenBackoff.Reset(accountID, model)
	grokForbiddenBackoff.Reset(accountID, "")
}

// isGrokSpendingLimitError detects xAI billing exhaustion bodies (often 403, sometimes 402).
func isGrokSpendingLimitError(responseBody []byte) bool {
	if len(responseBody) == 0 {
		return false
	}
	code := strings.ToLower(strings.TrimSpace(firstNonEmpty(
		gjson.GetBytes(responseBody, "code").String(),
		gjson.GetBytes(responseBody, "error.code").String(),
	)))
	if code == "personal-team-blocked:spending-limit" {
		return true
	}
	message := strings.ToLower(strings.TrimSpace(firstNonEmpty(
		gjson.GetBytes(responseBody, "error").String(),
		gjson.GetBytes(responseBody, "error.message").String(),
		gjson.GetBytes(responseBody, "message").String(),
	)))
	return strings.Contains(message, "spending limit") ||
		strings.Contains(message, "run out of credits")
}

func (s *OpenAIGatewayService) tempUnscheduleGrok(ctx context.Context, account *Account, cooldown time.Duration, reason string) {
	if s == nil || account == nil {
		return
	}
	until := time.Now().Add(cooldown)
	if account.TempUnschedulableUntil != nil && account.TempUnschedulableUntil.After(until) {
		until = *account.TempUnschedulableUntil
	}
	s.BlockAccountScheduling(account, until, reason)
	if s.accountRepo != nil {
		stateCtx, cancel := openAIAccountStateContext(ctx)
		defer cancel()
		_ = s.accountRepo.SetTempUnschedulable(stateCtx, account.ID, until, reason)
	}
}
