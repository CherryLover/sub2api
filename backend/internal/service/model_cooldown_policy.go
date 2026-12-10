package service

import (
	"net/http"
	"time"
)

// ============================================================================
// 冷却策略：429 与过载分家
// ----------------------------------------------------------------------------
// 2026-12 线上事故：OpenAI 几乎每次过载都回 502 server_is_overloaded，错误体内嵌
// error.headers.retry-after ≈ 300s；但同账号重试 1~3 次通常就能成功。严格按 300s
// 冷却 → 两分钟内所有账号的所有模型被冷光 → 每分钟上百个 503。
//
// 规则（两类都只冷却 (账号, 模型)，绝不整号）：
//
//	类别        判定                                      冷却时长          同账号重试
//	────────    ──────────────────────────────────────    ──────────────    ─────────────────
//	429         状态码 429 且无过载信号                   上游等待，否则默认  上游给了等待 → 换号
//	其余        529 / 过载信号（server_is_overloaded /    默认冷却（5s）     允许（恢复 #86 前）
//	            slow_down / overloaded_error ...）、
//	            带等待时间的普通 5xx
//
// 只有 429 采用上游等待：5xx 的 retry-after 在线上不可信（过载常给 ≈300s 却秒级恢复）。
//
// 过载时上游给的等待时间照样解析、照样落库（retry_after_seconds），只是不采用
// （retry_after_applied=false），供前端展示。
//
// 另有 accounts.extra.model_throttle_last[scope]：每个模型最近一次节流事件，
// 过期后保留（24h 内），即便单调守卫保留了更长的旧冷却，事件本身照样记录。
// ============================================================================

const (
	modelThrottleLastKey = "model_throttle_last"
	// ModelThrottleLastRetention：model_throttle_last 里早于此时长的事件在每次写入时剪掉。
	ModelThrottleLastRetention = 24 * time.Hour
)

// IsUpstreamOverloaded 判断一次上游失败是否属于"过载"：529，或响应体（JSON / SSE 帧）
// 带过载信号。过载信号优先于状态码——WS / 流内事件的状态码是合成的。
func IsUpstreamOverloaded(statusCode int, body []byte) bool {
	return statusCode == 529 || isUpstreamOverloadedSignal(body)
}

// UpstreamHonorsRetryAfter 报告这类失败是否采用上游等待作为冷却时长：只有 429（且无过载信号）。
// 其余（过载、普通 5xx）上游等待只记录不采用，冷却用默认值。
func UpstreamHonorsRetryAfter(statusCode int, body []byte) bool {
	return statusCode == http.StatusTooManyRequests && !IsUpstreamOverloaded(statusCode, body)
}

// UpstreamRequiresAccountSwitch 报告这次失败是否禁止同账号原地重试：
// 429 且上游给了等待时间（其余失败的等待只记录不采用，照旧允许同账号重试）。
func UpstreamRequiresAccountSwitch(statusCode int, headers http.Header, body []byte) bool {
	return UpstreamHonorsRetryAfter(statusCode, body) && UpstreamGaveRetryAfter(statusCode, headers, body)
}

// withTiming 填写冷却的时长字段，是所有冷却写入方共用的唯一时长决策点。
//
//	upstream/source/parsed  上游建议的等待（parsed=false 表示没给）——无论是否采用都记录
//	apply                   是否采用上游等待（429 类且 parsed 时为 true）
//	fallback                不采用时的时长（默认冷却）
func (c ModelCooldown) withTiming(now time.Time, upstream time.Duration, source string, parsed, apply bool, fallback time.Duration) ModelCooldown {
	c.RetryAfterSeconds = nil
	c.RetryAfterSource = RetryAfterSourceDefault
	if parsed {
		seconds := RetryAfterWholeSeconds(upstream)
		c.RetryAfterSeconds = &seconds
		c.RetryAfterSource = source
	}
	wait := fallback
	c.RetryAfterApplied = parsed && apply
	if c.RetryAfterApplied {
		wait = upstream
	}
	c.Until = ceilToSecond(now.Add(wait))
	c.CooldownSeconds = RetryAfterWholeSeconds(wait)
	return c
}

// withModelThrottleLast 返回写入本次事件、并剪掉 24h 以前事件后的 model_throttle_last（写时复制）。
// 与仓储 SQL 的剪枝规则一致：rate_limited_at 早于 now-24h 的条目丢弃。
func withModelThrottleLast(raw any, cooldown ModelCooldown, now time.Time) map[string]any {
	old, _ := raw.(map[string]any)
	cutoff := now.Add(-ModelThrottleLastRetention).UTC().Format(time.RFC3339)
	last := make(map[string]any, len(old)+1)
	for scope, v := range old {
		entry, _ := v.(map[string]any)
		if at, _ := entry["rate_limited_at"].(string); at >= cutoff {
			last[scope] = v
		}
	}
	last[cooldown.Scope] = cooldown.Entry(now)
	return last
}

// recordAccountModelThrottleSnapshot 只把节流事件写进账号快照的 model_throttle_last
// （单调守卫保留旧冷却时用：冷却不变，事件照记）。
func recordAccountModelThrottleSnapshot(account *Account, cooldown ModelCooldown, now time.Time) {
	if account == nil || cooldown.Scope == "" {
		return
	}
	account.Extra = copyExtraWith(account.Extra, modelThrottleLastKey, withModelThrottleLast(account.Extra[modelThrottleLastKey], cooldown, now))
}

func copyExtraWith(src map[string]any, key string, value any) map[string]any {
	extra := make(map[string]any, len(src)+1)
	for k, v := range src {
		extra[k] = v
	}
	extra[key] = value
	return extra
}
