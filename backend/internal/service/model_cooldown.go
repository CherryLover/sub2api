package service

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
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
//  2. 冷却时长：429 类能解析出上游等待时间就原样采用；否则用默认冷却（5s，可在设置里调）。
//     过载（529 / overloaded 信号）一律默认冷却，上游等待只记录不采用（见 model_cooldown_policy.go）。
//  3. 账号状态 / 额度类（401、token 吊销、5h/7d 自动暂停、调度阈值、手动停调、过期）
//     不属于限流，不走这里。
//
// 存储：accounts.extra.model_rate_limits[scope]（调度器早已在读的同一份数据）
//
//	{ rate_limited_at, rate_limit_reset_at, reason, status_code, cooldown_seconds,
//	  retry_after_seconds (上游建议，可为 null), retry_after_source, retry_after_applied, message }
//
// 外加 accounts.extra.last_cooldown_event = 同结构 + model，过期后仍保留用于展示；
// accounts.extra.model_throttle_last[scope] = 同结构，每个模型最近一次节流事件（保留 24h）。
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
	CooldownSeconds   int    // 实际生效的冷却时长（秒）
	RetryAfterSeconds *int   // 上游建议的等待（无论是否采用）；nil = 上游没给
	RetryAfterSource  string // header:retry-after | body:headers.retry-after | ... | default
	RetryAfterApplied bool   // true = 冷却采用了上游等待（429 类）；false = 用的默认冷却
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
	entry["cooldown_seconds"] = c.CooldownSeconds
	entry["retry_after_seconds"] = nil
	if c.RetryAfterSeconds != nil {
		entry["retry_after_seconds"] = *c.RetryAfterSeconds
	}
	entry["retry_after_applied"] = c.RetryAfterApplied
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
//
// 写入必须单调：库里已有一条尚未到期且更晚的冷却时不得缩短它（多实例 / 快照陈旧）。
// 此时不改冷却，返回被保留的那条截止时间 kept（非 nil）；kept == nil 表示本次已写入。
// 无论是否被保留，节流事件都要记进 model_throttle_last（同一条写入）。
type ModelCooldownRepository interface {
	SetModelCooldown(ctx context.Context, id int64, cooldown ModelCooldown) (kept *time.Time, err error)
}

// UpstreamThrottle 描述一次上游节流响应。
type UpstreamThrottle struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
	Reason     string // 为空时按状态码推导
	// ThirdPartyGemini：第三方 Gemini 中转，不套用 AI Studio 每日配额 → PST 午夜的推断。
	ThirdPartyGemini bool
}

// ApplyModelCooldown 把一次上游节流落成 (账号, 模型) 级冷却。
// scope 由「客户端请求模型」经 Account.modelCooldownScope 推导——与调度器读取
// model_rate_limits 用的是同一个函数。model 只是兜底：请求上下文里绑定了调度模型
// （bindModelCooldownRequest）或有路由轨迹时，以它们为准，避免对已改写过的上游模型二次映射。
// 返回写入（或已存在更长）的冷却；ok=false 表示没有落任何冷却（无模型 / 默认冷却被关闭）。
func (s *RateLimitService) ApplyModelCooldown(ctx context.Context, account *Account, model string, t UpstreamThrottle) (ModelCooldown, bool) {
	if s == nil || s.accountRepo == nil || account == nil {
		return ModelCooldown{}, false
	}
	scope := account.modelCooldownScope(ctx, modelCooldownRequestModel(ctx, model))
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
// 完整仓储在 SQL 里做单调判定（快照可能陈旧、可能多实例），以库的结果为准；
// 只实现了旧接口的仓储退回本地快照判定。
// 被保留时，返回值与路由轨迹记录的都是那条已存在的冷却（截止时间），而不是本次解析结果。
// 请求装了延迟箱（同账号重试中）且不是 429 时，只存进箱子，换号 / 放弃时才落库。
func writeAccountModelCooldown(ctx context.Context, repo AccountRepository, account *Account, cooldown ModelCooldown, now time.Time) ModelCooldown {
	if deferModelCooldown(ctx, repo, account, cooldown, now) {
		// 冷却尚未生效：轨迹只记上游建议（retry_after_*），截止时间等落库时再补记。
		if trace := RoutingTraceFromContext(ctx); trace != nil {
			trace.noteDeferredModelCooldown(account.ID, cooldown)
		}
		return cooldown
	}
	keptUntil := persistAccountModelCooldown(ctx, repo, account, cooldown)
	if keptUntil != nil {
		kept := keptModelCooldown(account, cooldown, *keptUntil, now)
		// 快照陈旧（另一实例写的更长冷却）：把库里保留的那条同步回快照，
		// 否则随后推给调度缓存的仍是旧状态。
		if cur := account.modelRateLimitResetAt(cooldown.Scope); cur == nil || cur.Before(kept.Until) {
			setAccountModelCooldownSnapshot(account, kept, now)
		}
		recordAccountModelThrottleSnapshot(account, cooldown, now)
		recordRoutingModelCooldown(ctx, account, kept)
		return kept
	}
	setAccountModelCooldownSnapshot(account, cooldown, now)
	recordRoutingModelCooldown(ctx, account, cooldown)
	slog.Info("model_cooldown_applied",
		"account_id", account.ID,
		"platform", account.Platform,
		"model", cooldown.Scope,
		"status_code", cooldown.StatusCode,
		"reason", cooldown.Reason,
		"cooldown_seconds", cooldown.CooldownSeconds,
		"retry_after_source", cooldown.RetryAfterSource,
		"retry_after_applied", cooldown.RetryAfterApplied,
		"until", cooldown.Until)
	return cooldown
}

// persistAccountModelCooldown 落库并返回"被保留的更长冷却"（nil = 本次生效）。
//
//	完整仓储        以 SQL 单调守卫为准（同一条 SQL 无论如何都记 model_throttle_last）；
//	                写库失败时退回本地快照判定
//	旧接口仓储      本地快照已有更长冷却时不写，否则走 SetModelRateLimit（同样单调）
func persistAccountModelCooldown(ctx context.Context, repo AccountRepository, account *Account, cooldown ModelCooldown) *time.Time {
	snapshotKept := account.modelRateLimitResetAt(cooldown.Scope)
	if snapshotKept != nil && snapshotKept.Before(cooldown.Until) {
		snapshotKept = nil
	}
	if full, ok := repo.(ModelCooldownRepository); ok {
		kept, err := full.SetModelCooldown(ctx, account.ID, cooldown)
		if err == nil {
			return kept
		}
		slog.Warn("model_cooldown_set_failed", "account_id", account.ID, "model", cooldown.Scope, "error", err)
		return snapshotKept
	}
	if snapshotKept != nil || repo == nil {
		return snapshotKept
	}
	if err := repo.SetModelRateLimit(ctx, account.ID, cooldown.Scope, cooldown.Until, cooldown.Reason); err != nil {
		slog.Warn("model_cooldown_set_failed", "account_id", account.ID, "model", cooldown.Scope, "error", err)
	}
	return nil
}

// keptModelCooldown 描述"已存在且更晚、因此被保留"的那条冷却：截止时间取自它，
// 本地快照里有完整记录时原因一并沿用。retry_after_seconds / source 仍是本次上游的建议
// （诊断要看的是"这次上游说了什么"）；上游没给时来源记为 existing_cooldown。
// 本次等待没有被采用（生效的是旧冷却），retry_after_applied=false。
func keptModelCooldown(account *Account, attempted ModelCooldown, until time.Time, now time.Time) ModelCooldown {
	kept := attempted
	kept.Until = until
	kept.CooldownSeconds = RetryAfterWholeSeconds(until.Sub(now))
	kept.RetryAfterApplied = false
	if attempted.RetryAfterSeconds == nil {
		kept.RetryAfterSource = RetryAfterSourceExistingCooldown
	}
	entry := account.modelRateLimitEntry(attempted.Scope)
	if reason, _ := entry["reason"].(string); reason != "" {
		kept.Reason = reason
	}
	return kept
}

// buildModelCooldown 解析上游等待：只有 429 采用它，其余只记录不采用；不采用 / 解析不到时用默认冷却。
func (s *RateLimitService) buildModelCooldown(ctx context.Context, account *Account, scope string, t UpstreamThrottle, now time.Time) (ModelCooldown, bool) {
	cooldown := ModelCooldown{
		Scope:      scope,
		Reason:     modelCooldownReason(t),
		StatusCode: t.StatusCode,
		Message:    modelCooldownMessage(t.Body),
	}
	in := retryAfterInput{statusCode: t.StatusCode, headers: t.Headers, payloads: retryAfterPayloads(t.Body), now: now, noGeminiDailyQuota: t.ThirdPartyGemini}
	wait, source, parsed := parseUpstreamRetryAfter(in)
	apply := parsed && UpstreamHonorsRetryAfter(t.StatusCode, t.Body)
	var fallback time.Duration
	if !apply {
		var enabled bool
		if fallback, enabled = s.get429FallbackCooldown(ctx, account); !enabled {
			return ModelCooldown{}, false
		}
	}
	return cooldown.withTiming(now, wait, source, parsed, apply, fallback), true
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
	case IsUpstreamOverloaded(t.StatusCode, t.Body):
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

// IsUpstreamThrottle 判断一次上游失败是否属于"节流"（需要模型级冷却）：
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
	extra := copyExtraWith(account.Extra, modelRateLimitsKey, withModelCooldownEntry(account.Extra[modelRateLimitsKey], cooldown, now))
	extra[lastCooldownEventKey] = cooldown.Event(now)
	extra[modelThrottleLastKey] = withModelThrottleLast(extra[modelThrottleLastKey], cooldown, now)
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

// ── 冷却 scope：写与读共用 ───────────────────────────────────────────────────

type modelCooldownRequestModelKey struct{}

// modelCooldownRequestModelGinKey 让拿不到 ctx 的流内节流路径也能读到调度模型。
const modelCooldownRequestModelGinKey = "model_cooldown_request_model"

// bindModelCooldownRequest 在转发入口绑定「调度器选号时用的客户端请求模型」。
// 只绑定第一次（最外层入口为准）；model 为空时原样返回。
func bindModelCooldownRequest(ctx context.Context, c *gin.Context, model string) context.Context {
	model = strings.TrimSpace(model)
	if model == "" {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if c != nil {
		if _, exists := c.Get(modelCooldownRequestModelGinKey); !exists {
			c.Set(modelCooldownRequestModelGinKey, model)
		}
	}
	if existing, _ := ctx.Value(modelCooldownRequestModelKey{}).(string); existing != "" {
		return ctx
	}
	return context.WithValue(ctx, modelCooldownRequestModelKey{}, model)
}

// BindModelCooldownRequestModel 由 handler 在每次转发前调用：把「调度器本轮选号用的
// 模型」（渠道映射之前）设为冷却 scope 的权威来源，覆盖 ctx 与 gin 上的旧绑定。
// 与 bindModelCooldownRequest 的「首次为准」相反，这里是「最近一次为准」——
// 同一请求内调度模型可能随 failover 变化，WS 多轮也是逐轮变化。
func BindModelCooldownRequestModel(ctx context.Context, c *gin.Context, model string) context.Context {
	model = strings.TrimSpace(model)
	if model == "" {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if c != nil {
		c.Set(modelCooldownRequestModelGinKey, model)
	}
	if existing, _ := ctx.Value(modelCooldownRequestModelKey{}).(string); existing == model {
		return ctx
	}
	return context.WithValue(ctx, modelCooldownRequestModelKey{}, model)
}

// bindModelCooldownRequestFromBody 从 JSON 请求体的 model 字段绑定调度模型。
func bindModelCooldownRequestFromBody(ctx context.Context, c *gin.Context, body []byte) context.Context {
	return bindModelCooldownRequest(ctx, c, gjson.GetBytes(body, "model").String())
}

// modelCooldownRequestModel 返回写冷却时该用的请求模型：入口绑定的调度模型 >
// 路由轨迹的请求模型 > 调用方给的兜底模型。
func modelCooldownRequestModel(ctx context.Context, fallback string) string {
	if ctx != nil {
		if model, _ := ctx.Value(modelCooldownRequestModelKey{}).(string); model != "" {
			return model
		}
	}
	if model := strings.TrimSpace(RoutingTraceFromContext(ctx).Model()); model != "" {
		return model
	}
	return strings.TrimSpace(fallback)
}

// modelCooldownRequestModelFromGin 是 modelCooldownRequestModel 的 gin 版本。
func modelCooldownRequestModelFromGin(c *gin.Context) string {
	if c == nil {
		return ""
	}
	if v, ok := c.Get(modelCooldownRequestModelGinKey); ok {
		if model, _ := v.(string); model != "" {
			return model
		}
	}
	if c.Request != nil {
		return modelCooldownRequestModel(c.Request.Context(), "")
	}
	return ""
}

// UpstreamGaveRetryAfter 报告上游这次失败是否给出了明确的等待时间。
// 是否因此换号由 UpstreamRequiresAccountSwitch 决定（过载除外）。
func UpstreamGaveRetryAfter(statusCode int, headers http.Header, body []byte) bool {
	_, _, ok := ParseUpstreamRetryAfter(statusCode, headers, body, time.Now())
	return ok
}
