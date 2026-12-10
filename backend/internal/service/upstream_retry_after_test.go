//go:build unit

package service

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseUpstreamRetryAfter(t *testing.T) {
	now := time.Now()
	httpDate := now.Add(90 * time.Second).UTC().Format(http.TimeFormat)
	future := now.Add(2 * time.Hour).Unix()

	cases := []struct {
		name       string
		status     int
		headers    map[string]string
		body       string
		wantOK     bool
		wantSource string
		wantWait   time.Duration
	}{
		{
			name:       "retry-after seconds",
			status:     http.StatusTooManyRequests,
			headers:    map[string]string{"Retry-After": "45"},
			wantOK:     true,
			wantSource: RetryAfterSourceHeaderRetryAfter,
			wantWait:   45 * time.Second,
		},
		{
			name:       "retry-after http date",
			status:     http.StatusServiceUnavailable,
			headers:    map[string]string{"Retry-After": httpDate},
			wantOK:     true,
			wantSource: RetryAfterSourceHeaderRetryAfter,
			wantWait:   90 * time.Second,
		},
		{
			name:       "retry-after-ms wins over retry-after",
			status:     http.StatusTooManyRequests,
			headers:    map[string]string{"Retry-After": "9", "Retry-After-Ms": "1500"},
			wantOK:     true,
			wantSource: RetryAfterSourceHeaderRetryAfterMs,
			wantWait:   1500 * time.Millisecond,
		},
		{
			// 2026-12 线上事故的原始形态：502 + SSE error 事件，等待时间只在 error.headers 里。
			name:       "sse error event body headers",
			status:     http.StatusBadGateway,
			body:       "event: error\ndata: {\"type\":\"error\",\"error\":{\"code\":\"server_is_overloaded\",\"headers\":{\"retry-after\":\"305\",\"retry-after-ms\":\"305000\"}}}\n\n",
			wantOK:     true,
			wantSource: RetryAfterSourceBodyHeadersRetryMs,
			wantWait:   305 * time.Second,
		},
		{
			name:       "json body headers retry-after",
			status:     http.StatusBadGateway,
			body:       `{"error":{"code":"server_is_overloaded","headers":{"retry-after":"12"}}}`,
			wantOK:     true,
			wantSource: RetryAfterSourceBodyHeadersRetryAfter,
			wantWait:   12 * time.Second,
		},
		{
			name:       "usage_limit_reached resets_in_seconds",
			status:     http.StatusTooManyRequests,
			body:       `{"error":{"type":"usage_limit_reached","resets_in_seconds":600}}`,
			wantOK:     true,
			wantSource: RetryAfterSourceBodyResetsInSeconds,
			wantWait:   600 * time.Second,
		},
		{
			name:       "usage_limit_reached resets_at",
			status:     http.StatusTooManyRequests,
			body:       `{"error":{"type":"usage_limit_reached","resets_at":` + strconv.FormatInt(future, 10) + `}}`,
			wantOK:     true,
			wantSource: RetryAfterSourceBodyResetsAt,
			wantWait:   2 * time.Hour,
		},
		{
			name:       "gemini retry info",
			status:     http.StatusTooManyRequests,
			body:       `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"39s"}]}}`,
			wantOK:     true,
			wantSource: RetryAfterSourceBodyRetryDelay,
			wantWait:   39 * time.Second,
		},
		{
			name:   "codex window exhausted",
			status: http.StatusTooManyRequests,
			headers: map[string]string{
				"x-codex-primary-used-percent":        "100",
				"x-codex-primary-reset-after-seconds": "3600",
				"x-codex-primary-window-minutes":      "10080",
			},
			wantOK:     true,
			wantSource: RetryAfterSourceHeaderCodexReset,
			wantWait:   time.Hour,
		},
		{
			name:   "codex window not exhausted is ignored",
			status: http.StatusTooManyRequests,
			headers: map[string]string{
				"x-codex-primary-used-percent":        "12",
				"x-codex-primary-reset-after-seconds": "500000",
				"x-codex-primary-window-minutes":      "10080",
			},
			wantOK: false,
		},
		{
			name:   "anthropic exhausted 5h window",
			status: http.StatusTooManyRequests,
			headers: map[string]string{
				"anthropic-ratelimit-unified-5h-status": "rejected",
				"anthropic-ratelimit-unified-5h-reset":  strconv.FormatInt(future, 10),
			},
			wantOK:     true,
			wantSource: RetryAfterSourceHeaderAnthropicReset,
			wantWait:   2 * time.Hour,
		},
		{
			name:       "openai x-ratelimit-reset on 429",
			status:     http.StatusTooManyRequests,
			headers:    map[string]string{"x-ratelimit-remaining-requests": "0", "x-ratelimit-reset-requests": "6m0s", "x-ratelimit-reset-tokens": "20ms"},
			wantOK:     true,
			wantSource: RetryAfterSourceHeaderRateLimitReset,
			wantWait:   6 * time.Minute,
		},
		{
			name:    "x-ratelimit-reset ignored outside 429",
			status:  http.StatusBadGateway,
			headers: map[string]string{"x-ratelimit-reset-requests": "6m0s"},
			wantOK:  false,
		},
		{
			// 2026-12 线上 429：没有任何可解析的等待时间 → 交给默认冷却。
			name:   "route_rate_limit_exceeded without reset",
			status: http.StatusTooManyRequests,
			body:   `{"detail":"Rate limit exceeded","error":{"code":"route_rate_limit_exceeded"}}`,
			wantOK: false,
		},
		{
			name:    "past retry-after is not a wait",
			status:  http.StatusTooManyRequests,
			headers: map[string]string{"Retry-After": now.Add(-time.Minute).UTC().Format(http.TimeFormat)},
			wantOK:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			for k, v := range tc.headers {
				headers.Set(k, v)
			}
			wait, source, ok := ParseUpstreamRetryAfter(tc.status, headers, []byte(tc.body), now)
			require.Equal(t, tc.wantOK, ok)
			if !tc.wantOK {
				return
			}
			require.Equal(t, tc.wantSource, source)
			require.InDelta(t, tc.wantWait.Seconds(), wait.Seconds(), 2)
		})
	}
}

func TestRetryAfterWholeSecondsRoundsUp(t *testing.T) {
	require.Equal(t, 0, RetryAfterWholeSeconds(0))
	require.Equal(t, 1, RetryAfterWholeSeconds(20*time.Millisecond))
	require.Equal(t, 11, RetryAfterWholeSeconds(10100*time.Millisecond))
	require.Equal(t, 305, RetryAfterWholeSeconds(305*time.Second))
}

func TestCaptureUpstreamHeadersRedactsAndLimits(t *testing.T) {
	headers := http.Header{}
	headers.Set("Authorization", "Bearer sk-secret")
	headers.Set("Set-Cookie", "a=b")
	headers.Set("X-Api-Key", "k")
	headers.Set("X-Refresh-Token", "t")
	headers.Set("X-Client-Secret", "s")
	headers.Set("X-Ratelimit-Remaining-Tokens", "0")
	headers.Set("Retry-After", "305")
	headers.Set("X-Long", string(make([]byte, 2048)))

	got := CaptureUpstreamHeaders(headers)
	require.Equal(t, upstreamHeaderRedacted, got["authorization"])
	require.Equal(t, upstreamHeaderRedacted, got["set-cookie"])
	require.Equal(t, upstreamHeaderRedacted, got["x-api-key"])
	require.Equal(t, upstreamHeaderRedacted, got["x-refresh-token"])
	require.Equal(t, upstreamHeaderRedacted, got["x-client-secret"])
	require.Equal(t, "305", got["retry-after"])
	require.LessOrEqual(t, len(got["x-long"]), upstreamHeaderCaptureMaxValueBytes)
	require.Nil(t, CaptureUpstreamHeaders(nil))

	many := http.Header{}
	for i := 0; i < 80; i++ {
		many.Set("X-Filler-"+strconv.Itoa(1000+i), "v")
	}
	require.Len(t, CaptureUpstreamHeaders(many), upstreamHeaderCaptureMaxHeaders)

	small := http.Header{}
	small.Set("X-Ratelimit-Remaining-Tokens", "0")
	require.Equal(t, "0", CaptureUpstreamHeaders(small)["x-ratelimit-remaining-tokens"], "rate-limit counters are not credentials")
}
