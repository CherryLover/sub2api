//go:build unit

package service

// =============================================================================
// Grok 60 秒滑动窗口限流：冷却兜底时长与调度阈值 reset_at 推算
// -----------------------------------------------------------------------------
//   有 retry-after / reset 头     → 以上游为准
//   remaining ≤ 0 且无 reset 头   → 观测时刻 + 60s
//   仅 429、无任何可用头          → now + 20s
// =============================================================================

import (
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	"github.com/stretchr/testify/require"
)

func grokRateWindowSnapshot(status int, observedAt time.Time, reqRemaining, tokRemaining int64) *xai.QuotaSnapshot {
	return &xai.QuotaSnapshot{
		StatusCode: status,
		UpdatedAt:  observedAt.UTC().Format(time.RFC3339),
		Requests:   &xai.QuotaWindow{Limit: grokInt64PtrForTest(8300), Remaining: grokInt64PtrForTest(reqRemaining)},
		Tokens:     &xai.QuotaWindow{Limit: grokInt64PtrForTest(53_000_000), Remaining: grokInt64PtrForTest(tokRemaining)},
	}
}

func TestGrokRateLimitReset_RetryAfterWinsOverWindowFallback(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	snapshot := grokRateWindowSnapshot(http.StatusTooManyRequests, now, 0, 100)
	retryAfter := 7
	snapshot.RetryAfterSeconds = &retryAfter

	resetAt, source, limited := grokRateLimitReset(snapshot, now)

	require.True(t, limited)
	require.Equal(t, RetryAfterSourceHeaderRetryAfter, source)
	require.WithinDuration(t, now.Add(7*time.Second), resetAt, time.Millisecond)
}

func TestGrokRateLimitReset_ExplicitWindowResetWins(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	snapshot := grokRateWindowSnapshot(http.StatusOK, now, 0, 100)
	reset := now.Add(15 * time.Second)
	snapshot.Requests.ResetUnix = grokInt64PtrForTest(reset.Unix())

	resetAt, source, limited := grokRateLimitReset(snapshot, now)

	require.True(t, limited)
	require.Equal(t, RetryAfterSourceHeaderRateLimitReset, source)
	require.WithinDuration(t, reset, resetAt, time.Millisecond)
}

func TestGrokRateLimitReset_ExhaustedWithoutResetCoolsFullWindow(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	observedAt := now.Add(-5 * time.Second)
	cases := map[string]*xai.QuotaSnapshot{
		"requests_exhausted_200": grokRateWindowSnapshot(http.StatusOK, observedAt, 0, 100),
		"tokens_exhausted_200":   grokRateWindowSnapshot(http.StatusOK, observedAt, 10, 0),
		"tokens_negative_429":    grokRateWindowSnapshot(http.StatusTooManyRequests, observedAt, 10, -42),
	}
	for name, snapshot := range cases {
		t.Run(name, func(t *testing.T) {
			resetAt, source, limited := grokRateLimitReset(snapshot, now)
			require.True(t, limited)
			require.Equal(t, RetryAfterSourceDefault, source)
			require.WithinDuration(t, observedAt.Add(grokRateLimitWindow), resetAt, time.Millisecond)
		})
	}
}

func TestGrokRateLimitReset_Bare429UsesShortFallback(t *testing.T) {
	now := time.Now().UTC()

	resetAt, source, limited := grokRateLimitReset(&xai.QuotaSnapshot{StatusCode: http.StatusTooManyRequests}, now)
	require.True(t, limited)
	require.Equal(t, RetryAfterSourceDefault, source)
	require.WithinDuration(t, now.Add(grokRateLimit429FallbackCooldown), resetAt, time.Millisecond)

	// 有窗口头但未耗尽的 429（无 reset/retry-after）同样只是短冷却。
	resetAt, _, limited = grokRateLimitReset(grokRateWindowSnapshot(http.StatusTooManyRequests, now, 5, 100), now)
	require.True(t, limited)
	require.WithinDuration(t, now.Add(grokRateLimit429FallbackCooldown), resetAt, time.Millisecond)
}

func TestGrokRateLimitReset_NotLimitedWhenHealthyOrStale(t *testing.T) {
	now := time.Now().UTC()

	_, _, limited := grokRateLimitReset(grokRateWindowSnapshot(http.StatusOK, now, 1, 1), now)
	require.False(t, limited, "仍有余量")

	_, _, limited = grokRateLimitReset(grokRateWindowSnapshot(http.StatusOK, now.Add(-2*time.Minute), 0, 0), now)
	require.False(t, limited, "观测已超过一个窗口，滑动窗口早已恢复")
}

func TestGrokRateLimitFallbackDurations(t *testing.T) {
	require.Equal(t, 60*time.Second, grokRateLimitWindow)
	require.Equal(t, 20*time.Second, grokRateLimit429FallbackCooldown)
	require.Equal(t, 5, defaultRateLimit429CooldownSeconds, "非 Grok 平台的默认冷却不受影响")
}

func TestHandleGrokAccountUpstreamError429ExhaustedWithoutResetCoolsModelForWindow(t *testing.T) {
	account := &Account{ID: 9101, Platform: PlatformGrok, Type: AccountTypeOAuth}
	repo := &grokQuotaAccountRepo{}
	svc := &OpenAIGatewayService{accountRepo: repo}
	headers := http.Header{
		"X-Ratelimit-Limit-Requests":     []string{"8300"},
		"X-Ratelimit-Remaining-Requests": []string{"0"},
		"X-Ratelimit-Limit-Tokens":       []string{"53000000"},
		"X-Ratelimit-Remaining-Tokens":   []string{"1000"},
	}
	before := time.Now()

	svc.handleGrokAccountUpstreamError(grokModelTestCtx(), account, http.StatusTooManyRequests, headers, nil)

	require.Equal(t, 1, repo.rateLimitedCalls)
	require.WithinDuration(t, before.Add(grokRateLimitWindow), repo.lastRateLimitResetAt, 2*time.Second)
	require.False(t, svc.isOpenAIAccountRuntimeBlocked(account), "仍是 (账号, 模型) 级冷却，不整号停调")
}

// -----------------------------------------------------------------------------
// grok_sched_reset_at
// -----------------------------------------------------------------------------

func TestBuildGrokSchedulerExtraUpdates_WritesObservedPlusWindowWithoutResetHeader(t *testing.T) {
	observedAt := time.Now().UTC().Truncate(time.Second).Add(-10 * time.Second)
	snapshot := grokRateWindowSnapshot(http.StatusOK, observedAt, 415, 53_000_000) // 95% 请求已用

	updates := buildGrokSchedulerExtraUpdates(snapshot)

	require.Equal(t, observedAt.Add(grokRateLimitWindow).Format(time.RFC3339), updates["grok_sched_reset_at"])
	decision := EvaluateAccountSchedulingThreshold(&Account{Platform: PlatformGrok, Extra: updates}, map[string]int{PlatformGrok: 90}, time.Now())
	require.True(t, decision.ShouldPause, "有了 reset_at 阈值停调才会生效")
	require.WithinDuration(t, observedAt.Add(grokRateLimitWindow), *decision.Until, time.Millisecond)
}

func TestBuildGrokSchedulerExtraUpdates_FallsBackToNowWithoutObservedAt(t *testing.T) {
	snapshot := grokRateWindowSnapshot(http.StatusOK, time.Now(), 100, 100)
	snapshot.UpdatedAt = ""
	before := time.Now()

	updates := buildGrokSchedulerExtraUpdates(snapshot)

	resetAt, err := time.Parse(time.RFC3339, updates["grok_sched_reset_at"].(string))
	require.NoError(t, err)
	require.WithinDuration(t, before.Add(grokRateLimitWindow), resetAt, 2*time.Second)
}

func TestBuildGrokSchedulerExtraUpdates_SkipsStaleObservedReset(t *testing.T) {
	snapshot := grokRateWindowSnapshot(http.StatusOK, time.Now().Add(-2*time.Minute), 100, 100)

	updates := buildGrokSchedulerExtraUpdates(snapshot)

	require.Contains(t, updates, "grok_sched_utilization")
	require.NotContains(t, updates, "grok_sched_reset_at", "过期的推算时刻不写入")
}

func TestBuildGrokSchedulerExtraUpdates_KeepsUpstreamReset(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	snapshot := grokRateWindowSnapshot(http.StatusOK, now, 100, 100)
	upstreamReset := now.Add(5 * time.Minute)
	snapshot.Tokens.ResetUnix = grokInt64PtrForTest(upstreamReset.Unix()) // tokens 是最紧窗口

	updates := buildGrokSchedulerExtraUpdates(snapshot)

	require.Equal(t, upstreamReset.Format(time.RFC3339), updates["grok_sched_reset_at"])
}
