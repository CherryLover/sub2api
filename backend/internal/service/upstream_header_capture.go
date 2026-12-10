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
//   - 凭据类头（key 含 authorization / api-key / apikey / cookie / secret / token）值替换为 [redacted]；
//     限流计数头（*ratelimit-*-tokens）例外：那里的 tokens 是用量单位；
//   - 最多 64 个头，每个值 ≤ 512 字节；限流相关头（retry-after* / x-ratelimit-* / x-codex-* /
//     anthropic-ratelimit-* / openai-*）先保留，其余按 key 排序后截断，结果稳定可比。
// ============================================================================

const (
	upstreamHeaderCaptureMaxHeaders    = 64
	upstreamHeaderCaptureMaxValueBytes = 512
	upstreamHeaderRedacted             = "[redacted]"
)

// upstreamHeaderRedactedSubstrings：key 含其一即脱敏（x-forwarded-authorization、x-goog-api-key ...）。
var upstreamHeaderRedactedSubstrings = []string{"authorization", "api-key", "apikey", "cookie", "secret", "token"}

// upstreamHeaderPriorityPrefixes：限流诊断相关的头在 64 个的截断之前优先保留。
var upstreamHeaderPriorityPrefixes = []string{"retry-after", "x-ratelimit-", "x-codex-", "anthropic-ratelimit-", "openai-"}

// CaptureUpstreamHeaders 返回脱敏、限量后的响应头快照；没有头时返回 nil。
// 截断顺序：限流相关头优先，其余按 key 字典序，结果稳定可比。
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
	sort.Slice(keys, func(i, j int) bool {
		li, lj := strings.ToLower(keys[i]), strings.ToLower(keys[j])
		if pi, pj := isPriorityUpstreamHeader(li), isPriorityUpstreamHeader(lj); pi != pj {
			return pi
		}
		return li < lj
	})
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

func isPriorityUpstreamHeader(lowerKey string) bool {
	for _, prefix := range upstreamHeaderPriorityPrefixes {
		if strings.HasPrefix(lowerKey, prefix) {
			return true
		}
	}
	return false
}

func capturedHeaderValue(lowerKey, value string) string {
	if isRedactedUpstreamHeader(lowerKey) {
		return upstreamHeaderRedacted
	}
	return truncateRoutingText(value, upstreamHeaderCaptureMaxValueBytes)
}

func isRedactedUpstreamHeader(lowerKey string) bool {
	// 限流计数头（x-ratelimit-remaining-tokens 等）里的 "tokens" 是用量单位，不是凭据。
	rateLimitCounter := strings.Contains(lowerKey, "ratelimit-")
	for _, needle := range upstreamHeaderRedactedSubstrings {
		if !strings.Contains(lowerKey, needle) {
			continue
		}
		if needle == "token" && rateLimitCounter {
			continue
		}
		return true
	}
	return false
}

// firstUpstreamHeader 取可变参数里的第一份响应头（便于给旧签名追加可选 headers 参数）。
func firstUpstreamHeader(headers []http.Header) http.Header {
	if len(headers) == 0 {
		return nil
	}
	return headers[0]
}
