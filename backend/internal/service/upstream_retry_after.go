package service

import (
	"bufio"
	"bytes"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

// ============================================================================
// 上游等待时间解析：所有平台、所有限流 / 过载信号的唯一入口
// ----------------------------------------------------------------------------
// 上游告诉我们"多久后再来"的方式五花八门：
//
//   - 标准头       Retry-After（秒 / HTTP-date）、Retry-After-Ms
//   - 错误体内嵌头 OpenAI SSE error 事件 {"error":{"headers":{"retry-after":"305"}}}
//   - 错误体字段   resets_at / resets_in_seconds（usage_limit_reached 等）
//   - Gemini       error.details[].retryDelay / quotaResetDelay
//   - 窗口头       x-codex-*（仅窗口真的耗尽时）、anthropic-ratelimit-unified-*、
//                  x-ratelimit-reset-requests / -tokens
//
// 解析顺序 = 可信度顺序：针对"这一次被拒请求"的显式等待在前，窗口类推断在后。
// 窗口类头（x-codex / anthropic / x-ratelimit-reset-*）在每个正常响应上都有，
// 只有 429 时才代表"被拒的原因"，因此只在 429 上采信。
//
// 本函数是纯函数：不读配置、不写库；"解析不到"时由调用方决定默认冷却。
// ============================================================================

// Values of retry_after_source (model cooldown entry / routing attempt).
const (
	RetryAfterSourceHeaderRetryAfter      = "header:retry-after"
	RetryAfterSourceHeaderRetryAfterMs    = "header:retry-after-ms"
	RetryAfterSourceHeaderRateLimitReset  = "header:x-ratelimit-reset-*"
	RetryAfterSourceHeaderCodexReset      = "header:x-codex-reset-after-seconds"
	RetryAfterSourceHeaderAnthropicReset  = "header:anthropic-ratelimit-unified-reset"
	RetryAfterSourceBodyHeadersRetryAfter = "body:headers.retry-after"
	RetryAfterSourceBodyHeadersRetryMs    = "body:headers.retry-after-ms"
	RetryAfterSourceBodyResetsInSeconds   = "body:resets_in_seconds"
	RetryAfterSourceBodyResetsAt          = "body:resets_at"
	RetryAfterSourceBodyRetryDelay        = "body:retry_delay"
	RetryAfterSourceDefault               = "default"
)

// retryAfterInput 是一次解析的全部输入；payloads 是 body 本身加上 SSE data 帧里的 JSON。
type retryAfterInput struct {
	statusCode int
	headers    http.Header
	payloads   [][]byte
	now        time.Time
}

type retryAfterExtractor func(in retryAfterInput) (time.Duration, string, bool)

// retryAfterExtractors 按可信度排序，第一个命中即返回。
var retryAfterExtractors = []retryAfterExtractor{
	extractHeaderRetryAfterMs,
	extractHeaderRetryAfter,
	extractBodyHeadersRetryAfter,
	extractBodyResets,
	extractBodyGeminiRetryDelay,
	extractCodexExhaustedWindow,
	extractAnthropicWindowReset,
	extractRateLimitResetHeaders,
}

// ParseUpstreamRetryAfter 从上游响应（头 + 体）解析"上游要求的等待时间"。
// ok=false 表示上游没有给出任何可用的等待时间（调用方使用默认冷却）。
func ParseUpstreamRetryAfter(statusCode int, headers http.Header, body []byte, now time.Time) (wait time.Duration, source string, ok bool) {
	if now.IsZero() {
		now = time.Now()
	}
	in := retryAfterInput{statusCode: statusCode, headers: headers, payloads: retryAfterPayloads(body), now: now}
	for _, extract := range retryAfterExtractors {
		if wait, source, ok := extract(in); ok && wait > 0 {
			return wait, source, true
		}
	}
	return 0, "", false
}

// RetryAfterWholeSeconds 把等待时间向上取整为秒（10.1s → 11s），供落库 / 展示。
func RetryAfterWholeSeconds(wait time.Duration) int {
	if wait <= 0 {
		return 0
	}
	return int(math.Ceil(wait.Seconds()))
}

// retryAfterPayloads 返回 body 本身（合法 JSON 时）以及其中每个 SSE `data:` 帧的 JSON。
// 上游会把 SSE 错误事件直接当作 502 的响应体吐回来，不拆帧就读不到 error.headers。
func retryAfterPayloads(body []byte) [][]byte {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return nil
	}
	if gjson.ValidBytes(body) {
		return [][]byte{body}
	}
	var out [][]byte
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		data := bytes.TrimSpace(line[len("data:"):])
		if len(data) > 0 && gjson.ValidBytes(data) {
			out = append(out, append([]byte(nil), data...))
		}
	}
	return out
}

// ── 标准头 ───────────────────────────────────────────────────────────────────

func extractHeaderRetryAfterMs(in retryAfterInput) (time.Duration, string, bool) {
	wait, ok := parseRetryAfterMillis(headerValue(in.headers, "Retry-After-Ms"))
	return wait, RetryAfterSourceHeaderRetryAfterMs, ok
}

func extractHeaderRetryAfter(in retryAfterInput) (time.Duration, string, bool) {
	wait, ok := parseRetryAfterValue(headerValue(in.headers, "Retry-After"), in.now)
	return wait, RetryAfterSourceHeaderRetryAfter, ok
}

// ── 错误体 ───────────────────────────────────────────────────────────────────

// extractBodyHeadersRetryAfter 读 OpenAI SSE error 事件内嵌的 headers 对象。
func extractBodyHeadersRetryAfter(in retryAfterInput) (time.Duration, string, bool) {
	for _, payload := range in.payloads {
		for _, prefix := range []string{"error.headers", "response.error.headers", "headers"} {
			if wait, ok := parseRetryAfterMillis(gjson.GetBytes(payload, prefix+`.retry-after-ms`).String()); ok {
				return wait, RetryAfterSourceBodyHeadersRetryMs, true
			}
			if wait, ok := parseRetryAfterValue(gjson.GetBytes(payload, prefix+`.retry-after`).String(), in.now); ok {
				return wait, RetryAfterSourceBodyHeadersRetryAfter, true
			}
		}
	}
	return 0, "", false
}

// extractBodyResets 复用 parseOpenAIRateLimitResetTime（usage_limit_reached 等），
// 来源按 body 里实际出现的字段标注。
func extractBodyResets(in retryAfterInput) (time.Duration, string, bool) {
	for _, payload := range in.payloads {
		resetUnix := parseOpenAIRateLimitResetTime(payload)
		if resetUnix == nil {
			continue
		}
		source := RetryAfterSourceBodyResetsInSeconds
		if gjson.GetBytes(payload, "error.resets_at").Exists() {
			source = RetryAfterSourceBodyResetsAt
		}
		return time.Unix(*resetUnix, 0).Sub(in.now), source, true
	}
	return 0, "", false
}

func extractBodyGeminiRetryDelay(in retryAfterInput) (time.Duration, string, bool) {
	for _, payload := range in.payloads {
		if !gjson.GetBytes(payload, "error.details").Exists() {
			continue
		}
		if resetUnix := ParseGeminiRateLimitResetTime(payload); resetUnix != nil {
			return time.Unix(*resetUnix, 0).Sub(in.now), RetryAfterSourceBodyRetryDelay, true
		}
	}
	return 0, "", false
}

// ── 窗口头（只在 429 上采信）────────────────────────────────────────────────

// extractCodexExhaustedWindow 只在 x-codex-* 某个窗口 used>=100 时返回，详见
// calculateOpenAI429ResetTime 头注释（未耗尽的窗口 reset 与本次 429 无关）。
func extractCodexExhaustedWindow(in retryAfterInput) (time.Duration, string, bool) {
	if in.statusCode != http.StatusTooManyRequests || in.headers == nil {
		return 0, "", false
	}
	resetAt := calculateOpenAI429ResetTime(in.headers)
	if resetAt == nil {
		return 0, "", false
	}
	return resetAt.Sub(in.now), RetryAfterSourceHeaderCodexReset, true
}

// extractAnthropicWindowReset：分窗口头只认真正耗尽的窗口；没有分窗口头时退到聚合
// anthropic-ratelimit-unified-reset（与旧 handle429 的兼容路径一致）。
func extractAnthropicWindowReset(in retryAfterInput) (time.Duration, string, bool) {
	if in.statusCode != http.StatusTooManyRequests || in.headers == nil {
		return 0, "", false
	}
	if limit := selectAnthropicExhaustedWindow(in.headers, in.now); limit != nil {
		return limit.resetAt.Sub(in.now), RetryAfterSourceHeaderAnthropicReset, true
	}
	if headerValue(in.headers, "anthropic-ratelimit-unified-5h-reset") != "" ||
		headerValue(in.headers, "anthropic-ratelimit-unified-7d-reset") != "" {
		return 0, "", false
	}
	resetAt, ok := parseAnthropicResetTimestamp(headerValue(in.headers, "anthropic-ratelimit-unified-reset"), in.now, 366*24*time.Hour)
	if !ok {
		return 0, "", false
	}
	return resetAt.Sub(in.now), RetryAfterSourceHeaderAnthropicReset, true
}

// extractRateLimitResetHeaders 读 OpenAI 兼容的 x-ratelimit-reset-requests / -tokens
// （"1s" / "6m0s" / "20ms" / 纯秒数）。优先取 remaining 已归零的那一项，否则取较大者。
func extractRateLimitResetHeaders(in retryAfterInput) (time.Duration, string, bool) {
	if in.statusCode != http.StatusTooManyRequests || in.headers == nil {
		return 0, "", false
	}
	var best time.Duration
	for _, kind := range []string{"requests", "tokens"} {
		wait, ok := parseRateLimitResetDuration(headerValue(in.headers, "x-ratelimit-reset-"+kind))
		if !ok {
			continue
		}
		if headerValue(in.headers, "x-ratelimit-remaining-"+kind) == "0" {
			return wait, RetryAfterSourceHeaderRateLimitReset, true
		}
		if wait > best {
			best = wait
		}
	}
	return best, RetryAfterSourceHeaderRateLimitReset, best > 0
}

// ── 值解析 ───────────────────────────────────────────────────────────────────

func headerValue(headers http.Header, key string) string {
	if headers == nil {
		return ""
	}
	return strings.TrimSpace(headers.Get(key))
}

// parseRetryAfterValue 解析 Retry-After：delta 秒（允许小数）或 HTTP-date。
func parseRetryAfterValue(raw string, now time.Time) (time.Duration, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseFloat(raw, 64); err == nil {
		wait := time.Duration(seconds * float64(time.Second))
		return wait, wait > 0
	}
	if at, err := http.ParseTime(raw); err == nil {
		wait := at.Sub(now)
		return wait, wait > 0
	}
	return 0, false
}

func parseRetryAfterMillis(raw string) (time.Duration, bool) {
	millis, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || millis <= 0 {
		return 0, false
	}
	return time.Duration(millis * float64(time.Millisecond)), true
}

// parseRateLimitResetDuration 接受 Go 风格时长（"6m0s"、"20ms"）或纯秒数。
func parseRateLimitResetDuration(raw string) (time.Duration, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseFloat(raw, 64); err == nil {
		wait := time.Duration(seconds * float64(time.Second))
		return wait, wait > 0
	}
	wait, err := time.ParseDuration(raw)
	return wait, err == nil && wait > 0
}
