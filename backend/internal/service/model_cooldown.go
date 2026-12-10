package service

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

// ============================================================================
// 模型级冷却：限流 / 过载的唯一落点
// ----------------------------------------------------------------------------
// 产品规则（不可协商）：
//
//  1. 冷却粒度 = (账号, 模型)。429 / 502·503 overloaded / 529 等任何上游节流信号，
//     只冷却"这个账号上的这个模型"；同账号的其它模型照常可调度。
//     账号级限流（accounts.rate_limit_reset_at / overload_until）在所有平台上都已废弃。
//  2. 冷却时长：能解析出上游等待时间就原样采用；否则用默认冷却（5s，可在设置里调）。
//  3. 账号状态 / 额度类（401、token 吊销、5h/7d 自动暂停、调度阈值、手动停调、过期）
//     不属于限流，不走这里。
//
// 存储：accounts.extra.model_rate_limits[scope]（调度器早已在读的同一份数据）
//
//	{ rate_limited_at, rate_limit_reset_at, reason, status_code,
//	  retry_after_seconds, retry_after_source, message }
//
// 外加 accounts.extra.last_cooldown_event = 同结构 + model，过期后仍保留用于展示。
// ============================================================================

const (
	lastCooldownEventKey = "last_cooldown_event"

	// modelCooldownMessageMaxBytes 限制落库的上游报错原文长度。
	modelCooldownMessageMaxBytes = 256

	ModelCooldownReasonUpstream429        = "upstream_429"
	ModelCooldownReasonUpstream529        = "upstream_529_overloaded"
	ModelCooldownReasonUpstreamRetryAfter = "upstream_retry_after"
)

// ModelCooldown 是一条模型级冷却记录（写库前的完整形态）。
type ModelCooldown struct {
	Scope             string
	Until             time.Time
	Reason            string
	StatusCode        int
	RetryAfterSeconds *int   // nil = 上游没给等待时间，用的是默认冷却
	RetryAfterSource  string // header:retry-after | body:headers.retry-after | ... | default
	Message           string
}

// Entry 返回写进 model_rate_limits[scope] 的 JSON 对象。
func (c ModelCooldown) Entry(now time.Time) map[string]any {
	entry := map[string]any{
		"rate_limited_at":     now.UTC().Format(time.RFC3339),
		"rate_limit_reset_at": c.Until.UTC().Format(time.RFC3339),
	}
	if c.Reason != "" {
		entry["reason"] = c.Reason
	}
	if c.StatusCode > 0 {
		entry["status_code"] = c.StatusCode
	}
	if c.RetryAfterSeconds != nil {
		entry["retry_after_seconds"] = *c.RetryAfterSeconds
	}
	if c.RetryAfterSource != "" {
		entry["retry_after_source"] = c.RetryAfterSource
	}
	if c.Message != "" {
		entry["message"] = c.Message
	}
	return entry
}

// Event 返回写进 last_cooldown_event 的 JSON 对象（Entry + model）。
func (c ModelCooldown) Event(now time.Time) map[string]any {
	event := c.Entry(now)
	event["model"] = c.Scope
	return event
}

// ModelCooldownRepository 是写入完整冷却记录的可选仓储接口。
// 真实仓储实现它；只实现了 SetModelRateLimit 的测试替身自动降级为旧格式写入。
type ModelCooldownRepository interface {
	SetModelCooldown(ctx context.Context, id int64, cooldown ModelCooldown) error
}

// UpstreamThrottle 描述一次上游节流响应。
type UpstreamThrottle struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
	Reason     string // 为空时按状态码推导
}

// ApplyModelCooldown 把一次上游节流落成 (账号, 模型) 级冷却。
// model 为请求 / 上游模型名，scope 与调度器读取 model_rate_limits 用的 key 一致。
// 返回写入（或已存在更长）的冷却；ok=false 表示没有落任何冷却（无模型 / 默认冷却被关闭）。
func (s *RateLimitService) ApplyModelCooldown(ctx context.Context, account *Account, model string, t UpstreamThrottle) (ModelCooldown, bool) {
	if s == nil || s.accountRepo == nil || account == nil {
		return ModelCooldown{}, false
	}
	if strings.TrimSpace(model) == "" {
		// 调用方拿不到模型时退回本请求路由轨迹记录的请求模型。
		model = RoutingTraceFromContext(ctx).Model()
	}
	scope := modelRateLimitKeyForUpstreamModelNotFound(ctx, account, model)
	if scope == "" {
		slog.Warn("model_cooldown_skipped_no_model", "account_id", account.ID, "platform", account.Platform, "status_code", t.StatusCode)
		return ModelCooldown{}, false
	}
	now := time.Now()
	cooldown, ok := s.buildModelCooldown(ctx, account, scope, t, now)
	if !ok {
		slog.Info("model_cooldown_default_disabled", "account_id", account.ID, "model", scope, "status_code", t.StatusCode)
		return ModelCooldown{}, false
	}
	return writeAccountModelCooldown(ctx, s.accountRepo, account, cooldown, now), true
}

// writeAccountModelCooldown 落库 + 更新账号对象快照 + 记到本请求的路由轨迹。
// 并发请求可能先写了一条更长的冷却（例如带 7d 窗口的 429），后到的短冷却不得把它缩短：
// 此时不写库，返回已存在的那条截止时间。
func writeAccountModelCooldown(ctx context.Context, repo AccountRepository, account *Account, cooldown ModelCooldown, now time.Time) ModelCooldown {
	if existing := account.modelRateLimitResetAt(cooldown.Scope); existing != nil && !existing.Before(cooldown.Until) {
		cooldown.Until = *existing
		recordRoutingModelCooldown(ctx, account, cooldown)
		return cooldown
	}
	if repo != nil {
		if err := persistModelCooldown(ctx, repo, account.ID, cooldown); err != nil {
			slog.Warn("model_cooldown_set_failed", "account_id", account.ID, "model", cooldown.Scope, "error", err)
		}
	}
	setAccountModelCooldownSnapshot(account, cooldown, now)
	recordRoutingModelCooldown(ctx, account, cooldown)
	slog.Info("model_cooldown_applied",
		"account_id", account.ID,
		"platform", account.Platform,
		"model", cooldown.Scope,
		"status_code", cooldown.StatusCode,
		"reason", cooldown.Reason,
		"retry_after_source", cooldown.RetryAfterSource,
		"until", cooldown.Until)
	return cooldown
}

// buildModelCooldown 解析等待时间；解析不到时用默认冷却。
func (s *RateLimitService) buildModelCooldown(ctx context.Context, account *Account, scope string, t UpstreamThrottle, now time.Time) (ModelCooldown, bool) {
	cooldown := ModelCooldown{
		Scope:      scope,
		Reason:     modelCooldownReason(t),
		StatusCode: t.StatusCode,
		Message:    modelCooldownMessage(t.Body),
	}
	if wait, source, ok := ParseUpstreamRetryAfter(t.StatusCode, t.Headers, t.Body, now); ok {
		seconds := RetryAfterWholeSeconds(wait)
		cooldown.RetryAfterSeconds = &seconds
		cooldown.RetryAfterSource = source
		cooldown.Until = ceilToSecond(now.Add(wait))
		return cooldown, true
	}
	wait, enabled := s.get429FallbackCooldown(ctx, account)
	if !enabled {
		return ModelCooldown{}, false
	}
	cooldown.RetryAfterSource = RetryAfterSourceDefault
	cooldown.Until = ceilToSecond(now.Add(wait))
	return cooldown, true
}

func persistModelCooldown(ctx context.Context, repo AccountRepository, accountID int64, cooldown ModelCooldown) error {
	if full, ok := repo.(ModelCooldownRepository); ok {
		return full.SetModelCooldown(ctx, accountID, cooldown)
	}
	return repo.SetModelRateLimit(ctx, accountID, cooldown.Scope, cooldown.Until, cooldown.Reason)
}

func modelCooldownReason(t UpstreamThrottle) string {
	if reason := strings.TrimSpace(t.Reason); reason != "" {
		return reason
	}
	switch {
	case t.StatusCode == http.StatusTooManyRequests:
		return ModelCooldownReasonUpstream429
	case t.StatusCode == 529:
		return ModelCooldownReasonUpstream529
	case t.StatusCode >= 500 && isUpstreamOverloadedSignal(t.Body):
		return "upstream_" + strconv.Itoa(t.StatusCode) + "_overloaded"
	case t.StatusCode >= 500:
		return "upstream_" + strconv.Itoa(t.StatusCode)
	default:
		return ModelCooldownReasonUpstreamRetryAfter
	}
}

func modelCooldownMessage(body []byte) string {
	msg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(body)))
	for _, payload := range retryAfterPayloads(body) {
		if msg != "" {
			break
		}
		msg = sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(payload)))
	}
	return truncateRoutingText(msg, modelCooldownMessageMaxBytes)
}

// IsUpstreamThrottle 判断一次上游失败是否属于"节流"（需要模型级冷却 + 不在同账号重试）：
// 429 / 529、带 overloaded 信号的 4xx/5xx，或给出了明确等待时间的 5xx。
func IsUpstreamThrottle(statusCode int, headers http.Header, body []byte) bool {
	if statusCode == http.StatusTooManyRequests || statusCode == 529 {
		return true
	}
	if statusCode < http.StatusBadRequest {
		return false
	}
	if isUpstreamOverloadedSignal(body) {
		return true
	}
	if statusCode < http.StatusInternalServerError {
		return false
	}
	_, _, ok := ParseUpstreamRetryAfter(statusCode, headers, body, time.Now())
	return ok
}

// isUpstreamOverloadedSignal 识别 server_is_overloaded / slow_down / "servers are overloaded"
// 等过载信号，兼容 JSON 与 SSE data 帧两种响应体。
func isUpstreamOverloadedSignal(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	for _, payload := range retryAfterPayloads(body) {
		if isOpenAIUpstreamCapacityShedEvent(payload) {
			return true
		}
		if strings.EqualFold(gjson.GetBytes(payload, "error.type").String(), "overloaded_error") {
			return true
		}
	}
	return isOpenAICapacityShedMessage(string(body))
}

// setAccountModelCooldownSnapshot 把冷却写进本账号对象（写时复制，见 setAccountModelRateLimitSnapshot）。
func setAccountModelCooldownSnapshot(account *Account, cooldown ModelCooldown, now time.Time) {
	if account == nil || strings.TrimSpace(cooldown.Scope) == "" {
		return
	}
	extra := make(map[string]any, len(account.Extra)+1)
	for k, v := range account.Extra {
		extra[k] = v
	}
	extra[modelRateLimitsKey] = withModelCooldownEntry(extra[modelRateLimitsKey], cooldown, now)
	extra[lastCooldownEventKey] = cooldown.Event(now)
	account.Extra = extra
}

func withModelCooldownEntry(raw any, cooldown ModelCooldown, now time.Time) map[string]any {
	old, _ := raw.(map[string]any)
	limits := make(map[string]any, len(old)+1)
	for k, v := range old {
		limits[k] = v
	}
	limits[cooldown.Scope] = cooldown.Entry(now)
	return limits
}

// recordRoutingModelCooldown 把冷却结果挂到本请求的路由轨迹上（若有），
// 诊断面板据此展示 retry_after / cooldown_model / cooldown_until。
func recordRoutingModelCooldown(ctx context.Context, account *Account, cooldown ModelCooldown) {
	trace := RoutingTraceFromContext(ctx)
	if trace == nil || account == nil {
		return
	}
	trace.NoteModelCooldown(account.ID, cooldown)
}

// latestModelCooldownUntil 返回一组生效中模型冷却里最晚的截止时间；没有时返回 nil。
func latestModelCooldownUntil(limits map[string]time.Time) *time.Time {
	var latest *time.Time
	for _, until := range limits {
		if latest == nil || until.After(*latest) {
			v := until
			latest = &v
		}
	}
	return latest
}

// ceilToSecond 把截止时间向上取整到整秒：落库格式是秒级 RFC3339，向下截断会让冷却提前结束；
// 上游给的绝对 reset（整秒）保持原样。
func ceilToSecond(t time.Time) time.Time {
	if truncated := t.Truncate(time.Second); !truncated.Equal(t) {
		return truncated.Add(time.Second)
	}
	return t
}
