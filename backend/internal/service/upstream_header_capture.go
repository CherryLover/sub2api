package service

import (
	"net/http"
	"sort"
	"strings"
)

// ============================================================================
// 上游响应头抓取：失败尝试的"现场照片"
// ----------------------------------------------------------------------------
// 限流 / 过载的真实原因常常藏在非标准头里（x-codex-*、anthropic-ratelimit-*、
// x-ratelimit-*、cf-ray ...），所以失败尝试保存全部响应头，而不是挑几个。
//
//   - key 统一小写；
//   - 凭据类头（authorization / cookie / x-api-key / 含 token、secret 的头）值替换为 [redacted]；
//     限流计数头（*ratelimit-*-tokens）例外：那里的 tokens 是用量单位；
//   - 最多 64 个头，每个值 ≤ 512 字节，按 key 排序后截断，结果稳定可比。
// ============================================================================

const (
	upstreamHeaderCaptureMaxHeaders    = 64
	upstreamHeaderCaptureMaxValueBytes = 512
	upstreamHeaderRedacted             = "[redacted]"
)

var upstreamHeaderRedactedKeys = map[string]struct{}{
	"authorization":       {},
	"proxy-authorization": {},
	"cookie":              {},
	"set-cookie":          {},
	"x-api-key":           {},
	"api-key":             {},
}

// CaptureUpstreamHeaders 返回脱敏、限量后的响应头快照；没有头时返回 nil。
func CaptureUpstreamHeaders(headers http.Header) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	keys := make([]string, 0, len(headers))
	for key := range headers {
		if strings.TrimSpace(key) != "" {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return strings.ToLower(keys[i]) < strings.ToLower(keys[j]) })
	if len(keys) > upstreamHeaderCaptureMaxHeaders {
		keys = keys[:upstreamHeaderCaptureMaxHeaders]
	}
	out := make(map[string]string, len(keys))
	for _, key := range keys {
		lower := strings.ToLower(strings.TrimSpace(key))
		out[lower] = capturedHeaderValue(lower, strings.Join(headers[key], ", "))
	}
	return out
}

func capturedHeaderValue(lowerKey, value string) string {
	if isRedactedUpstreamHeader(lowerKey) {
		return upstreamHeaderRedacted
	}
	return truncateRoutingText(value, upstreamHeaderCaptureMaxValueBytes)
}

func isRedactedUpstreamHeader(lowerKey string) bool {
	if _, ok := upstreamHeaderRedactedKeys[lowerKey]; ok {
		return true
	}
	// 限流计数头（x-ratelimit-remaining-tokens 等）里的 "tokens" 是用量单位，不是凭据。
	if strings.Contains(lowerKey, "ratelimit-") {
		return false
	}
	return strings.Contains(lowerKey, "token") || strings.Contains(lowerKey, "secret")
}
