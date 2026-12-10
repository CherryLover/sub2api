//go:build unit

package service

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	"github.com/stretchr/testify/require"
)

// ============================================================================
// 冷却 scope：写入（ApplyModelCooldown / Grok）与调度读取必须是同一个 key
// ----------------------------------------------------------------------------
// 转发路径交给限流处理的往往是已改写过的上游模型（normalizeCodexModel、Grok 模型 ID 解析、
// Anthropic NormalizeModelID、链式映射 ...），再映射一次就会写到调度器永远不读的 key 上。
// 入口绑定客户端请求模型后，写入一律从它推导。
// ============================================================================

func TestModelCooldownScope_WriteMatchesSchedulerRead(t *testing.T) {
	cases := []struct {
		name          string
		account       *Account
		clientModel   string
		upstreamModel string // 转发路径传给限流处理的（已改写）模型
		otherModel    string
	}{
		{
			name:          "openai oauth reasoning suffix",
			account:       &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true},
			clientModel:   "gpt-5.5-high",
			upstreamModel: normalizeCodexModel("gpt-5.5-high"),
			otherModel:    "gpt-6-astra",
		},
		{
			name:          "openai oauth provider prefix",
			account:       &Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true},
			clientModel:   "openai/gpt-5.5",
			upstreamModel: "gpt-5.5",
			otherModel:    "gpt-6-astra",
		},
		{
			name: "anthropic oauth normalized id",
			account: &Account{
				ID: 3, Platform: PlatformAnthropic, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true,
			},
			clientModel:   "claude-sonnet-4-5",
			upstreamModel: "claude-sonnet-4-5-20250929",
			otherModel:    "claude-opus-4-1",
		},
		{
			name: "chained model mapping is applied once",
			account: &Account{
				ID: 4, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
				Credentials: map[string]any{"model_mapping": map[string]any{"alias": "gpt-5.5", "gpt-5.5": "gpt-5.4"}},
			},
			clientModel:   "alias",
			upstreamModel: "gpt-5.5",
			otherModel:    "gpt-6-astra",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &modelCooldownRecorderRepo{}
			svc := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
			ctx := bindModelCooldownRequest(context.Background(), nil, tc.clientModel)

			_, ok := svc.ApplyModelCooldown(ctx, tc.account, tc.upstreamModel, UpstreamThrottle{StatusCode: http.StatusTooManyRequests})
			require.True(t, ok)
			require.Len(t, repo.cooldowns, 1)
			require.Equal(t, tc.account.modelCooldownScope(context.Background(), tc.clientModel), repo.cooldowns[0].Scope)

			read := context.Background()
			require.True(t, isAccountModelRateLimitedForScheduling(read, tc.account, tc.clientModel), "scheduler must see the cooldown")
			require.False(t, tc.account.IsSchedulableForModelWithContext(read, tc.clientModel))
			require.True(t, tc.account.IsSchedulableForModelWithContext(read, tc.otherModel), "other models stay schedulable")
		})
	}
}

func TestModelCooldownScope_RoutingTraceModelIsUsedWithoutBinding(t *testing.T) {
	repo := &modelCooldownRecorderRepo{}
	svc := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	account := &Account{ID: 5, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	ctx := WithRoutingTrace(context.Background(), NewRoutingTrace(RoutingTraceMeta{Model: "gpt-5.5-high"}))

	svc.ApplyModelCooldown(ctx, account, "gpt-5.5", UpstreamThrottle{StatusCode: http.StatusTooManyRequests})

	require.Len(t, repo.cooldowns, 1)
	require.Equal(t, "gpt-5.5-high", repo.cooldowns[0].Scope)
}

func TestModelCooldownScope_GrokUsesClientModelAndRealSource(t *testing.T) {
	account := &Account{ID: 6, Platform: PlatformGrok, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true}
	repo := &modelCooldownRecorderRepo{}
	ctx := bindModelCooldownRequest(context.Background(), nil, "grok-latest")
	now := time.Now()

	retryAfter := 45
	resetAt, source, limited := grokRateLimitReset(&xai.QuotaSnapshot{
		StatusCode:        http.StatusTooManyRequests,
		UpdatedAt:         now.UTC().Format(time.RFC3339),
		RetryAfterSeconds: &retryAfter,
	}, now)
	require.True(t, limited)
	require.Equal(t, RetryAfterSourceHeaderRetryAfter, source)
	persistGrokRateLimit(ctx, repo, account, "grok-4.5-upstream-id", resetAt, source)

	require.Len(t, repo.cooldowns, 1)
	require.Equal(t, account.modelCooldownScope(context.Background(), "grok-latest"), repo.cooldowns[0].Scope)
	require.Equal(t, RetryAfterSourceHeaderRetryAfter, repo.cooldowns[0].RetryAfterSource)
	require.NotNil(t, repo.cooldowns[0].RetryAfterSeconds)
	require.True(t, isAccountModelRateLimitedForScheduling(context.Background(), account, "grok-latest"))

	// 没有任何等待信息的 429：默认冷却，来源 default，等待秒数为空。
	defaultReset, defaultSource, limited := grokRateLimitReset(&xai.QuotaSnapshot{StatusCode: http.StatusTooManyRequests}, now)
	require.True(t, limited)
	require.Equal(t, RetryAfterSourceDefault, defaultSource)
	other := &Account{ID: 7, Platform: PlatformGrok, Type: AccountTypeOAuth}
	persistGrokRateLimit(ctx, repo, other, "grok-4.5-upstream-id", defaultReset, defaultSource)
	require.Len(t, repo.cooldowns, 2)
	require.Equal(t, RetryAfterSourceDefault, repo.cooldowns[1].RetryAfterSource)
	require.Nil(t, repo.cooldowns[1].RetryAfterSeconds)
}

func TestModelCooldown_RepositoryKeptLongerCooldownIsReported(t *testing.T) {
	kept := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	repo := &modelCooldownRecorderRepo{keptUntil: &kept}
	svc := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	account := &Account{ID: 8, Name: "g2", Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	trace := NewRoutingTrace(RoutingTraceMeta{Model: "gpt-5.5"})
	ctx := WithRoutingTrace(context.Background(), trace)
	headers := http.Header{}
	headers.Set("Retry-After", "30")

	trace.BeginAttempt(account)
	cooldown, ok := svc.ApplyModelCooldown(ctx, account, "gpt-5.5", UpstreamThrottle{StatusCode: http.StatusTooManyRequests, Headers: headers})
	trace.FailAttempt(RoutingAttemptFailure{StatusCode: http.StatusTooManyRequests})

	require.True(t, ok)
	require.True(t, kept.Equal(cooldown.Until), "the effective (kept) deadline is returned")
	// retry_after_* 仍是本次上游的建议值；生效的是旧冷却，因此 applied=false。
	require.Equal(t, RetryAfterSourceHeaderRetryAfter, cooldown.RetryAfterSource)
	require.Equal(t, 30, *cooldown.RetryAfterSeconds)
	require.False(t, cooldown.RetryAfterApplied)

	attempt := trace.Diagnosis("").Attempts[0]
	require.True(t, kept.Equal(*attempt.CooldownUntil), "trace records the kept deadline")
	require.Equal(t, RetryAfterSourceHeaderRetryAfter, attempt.RetryAfterSource)
	require.Equal(t, 30, *attempt.RetryAfterSeconds)
	require.NotNil(t, attempt.RetryAfterApplied)
	require.False(t, *attempt.RetryAfterApplied)
	require.InDelta(t, 2*time.Hour.Seconds(), float64(attempt.CooldownSeconds), 2)

	// 上游没给等待、又被旧冷却保留：来源记为 existing_cooldown。
	silent, ok := svc.ApplyModelCooldown(context.Background(), account, "gpt-5.5", UpstreamThrottle{StatusCode: http.StatusTooManyRequests})
	require.True(t, ok)
	require.Equal(t, RetryAfterSourceExistingCooldown, silent.RetryAfterSource)
	require.Nil(t, silent.RetryAfterSeconds)
}

func TestParseUpstreamRetryAfter_RejectsBadValuesAndCaps(t *testing.T) {
	now := time.Now()
	parse := func(key, value string) (time.Duration, bool) {
		headers := http.Header{}
		headers.Set(key, value)
		wait, _, ok := ParseUpstreamRetryAfter(http.StatusTooManyRequests, headers, nil, now)
		return wait, ok
	}
	for _, bad := range []string{"NaN", "Inf", "-Inf", "+Inf", "-5", "0"} {
		_, ok := parse("Retry-After", bad)
		require.False(t, ok, bad)
		_, ok = parse("Retry-After-Ms", bad)
		require.False(t, ok, "ms "+bad)
	}

	// 大于 1e9 的"秒数"按 Unix 时间戳理解。
	future := now.Add(10 * time.Minute).Unix()
	wait, ok := parse("Retry-After", strconv.FormatInt(future, 10))
	require.True(t, ok)
	require.InDelta(t, (10 * time.Minute).Seconds(), wait.Seconds(), 2)
	_, ok = parse("Retry-After", strconv.FormatInt(now.Add(-time.Minute).Unix(), 10))
	require.False(t, ok, "past timestamp")
	wait, ok = parse("Retry-After-Ms", strconv.FormatInt(now.Add(10*time.Minute).UnixMilli(), 10))
	require.True(t, ok)
	require.InDelta(t, (10 * time.Minute).Seconds(), wait.Seconds(), 2)

	// 封顶 7d。
	wait, ok = parse("Retry-After", strconv.Itoa(30*24*3600))
	require.True(t, ok)
	require.Equal(t, maxUpstreamRetryAfter, wait)
	wait, ok = parse("Retry-After", strconv.FormatInt(now.Add(30*24*time.Hour).Unix(), 10))
	require.True(t, ok)
	require.Equal(t, maxUpstreamRetryAfter, wait)

	_, ok = retryAfterFromSeconds(math.NaN(), now)
	require.False(t, ok)
}

func TestParseUpstreamRetryAfter_ThirdPartyGeminiSkipsDailyQuota(t *testing.T) {
	body := []byte(`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Quota exceeded for metric: generate_content_free_tier_requests, limit: 50 per day","details":[{"@type":"type.googleapis.com/google.rpc.QuotaFailure"}]}}`)
	now := time.Now()
	_, _, official := parseUpstreamRetryAfter(retryAfterInput{statusCode: 429, payloads: retryAfterPayloads(body), now: now})
	require.True(t, official, "official AI Studio daily quota resets at PST midnight")
	_, _, relay := parseUpstreamRetryAfter(retryAfterInput{statusCode: 429, payloads: retryAfterPayloads(body), now: now, noGeminiDailyQuota: true})
	require.False(t, relay, "third-party relays do not share the daily quota semantics")
}

func TestOpenAIModelSelfHealOnlyOwnsQuotaCooldowns(t *testing.T) {
	now := time.Now()
	until := now.Add(time.Hour).UTC().Format(time.RFC3339)
	entry := func(reason, source string) map[string]any {
		return map[string]any{"rate_limit_reset_at": until, "reason": reason, "retry_after_source": source}
	}
	account := &Account{ID: 9, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{
		modelRateLimitsKey: map[string]any{
			"quota-usage":     entry(openAIModelUsageUnavailableReason, ""),
			"quota-resets":    entry(ModelCooldownReasonUpstream429, RetryAfterSourceBodyResetsAt),
			"quota-default":   entry(ModelCooldownReasonUpstream429, RetryAfterSourceDefault),
			"throttle-header": entry(ModelCooldownReasonUpstream429, RetryAfterSourceHeaderRetryAfter),
			"overloaded-502":  entry("upstream_502_overloaded", RetryAfterSourceBodyHeadersRetryMs),
			"legacy":          map[string]any{"rate_limit_reset_at": until},
		},
	}}

	owned := selfHealOwnedModelRateLimits(account, now)
	require.Contains(t, owned, "quota-usage")
	require.Contains(t, owned, "quota-resets")
	require.Contains(t, owned, "quota-default")
	require.Contains(t, owned, "legacy")
	require.NotContains(t, owned, "throttle-header", "an explicit upstream wait must run its course")
	require.NotContains(t, owned, "overloaded-502")
}

func TestCaptureUpstreamHeaders_PriorityAndSubstringRedaction(t *testing.T) {
	headers := http.Header{}
	for i := 0; i < 100; i++ {
		headers.Set("A-Filler-"+strconv.Itoa(1000+i), "v")
	}
	headers.Set("Retry-After", "305")
	headers.Set("X-Codex-Primary-Used-Percent", "100")
	headers.Set("X-Ratelimit-Remaining-Tokens", "0")
	headers.Set("Anthropic-Ratelimit-Unified-Reset", "1")
	headers.Set("Openai-Processing-Ms", "12")

	got := CaptureUpstreamHeaders(headers)
	require.Len(t, got, upstreamHeaderCaptureMaxHeaders)
	require.Equal(t, "305", got["retry-after"])
	require.Equal(t, "100", got["x-codex-primary-used-percent"])
	require.Equal(t, "0", got["x-ratelimit-remaining-tokens"])
	require.Equal(t, "1", got["anthropic-ratelimit-unified-reset"])
	require.Equal(t, "12", got["openai-processing-ms"])

	secrets := http.Header{}
	for _, key := range []string{"X-Forwarded-Authorization", "X-Goog-Api-Key", "X-Apikey", "Cookie2", "X-Session-Token", "X-Client-Secret"} {
		secrets.Set(key, "s3cret")
	}
	for key, value := range CaptureUpstreamHeaders(secrets) {
		require.Equal(t, upstreamHeaderRedacted, value, key)
	}
}

func TestUpstreamGaveRetryAfter(t *testing.T) {
	require.True(t, UpstreamGaveRetryAfter(http.StatusTooManyRequests, http.Header{"Retry-After": []string{"3"}}, nil))
	require.True(t, UpstreamGaveRetryAfter(http.StatusTooManyRequests, nil,
		[]byte(`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"2s"}]}}`)))
	require.False(t, UpstreamGaveRetryAfter(http.StatusTooManyRequests, nil, []byte(`{"error":{"message":"slow down"}}`)))
}
