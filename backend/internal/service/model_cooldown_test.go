//go:build unit

package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// modelCooldownRecorderRepo 记录完整冷却记录（走 ModelCooldownRepository 分支）。
type modelCooldownRecorderRepo struct {
	mockAccountRepoForGemini
	cooldowns []ModelCooldown // 守卫放行、真正写入的冷却
	events    []ModelCooldown // 每一次调用（被守卫保留时 SQL 只记 model_throttle_last）
	keptUntil *time.Time      // 非 nil 时模拟库里已有这条更晚的冷却（SQL 单调守卫）
}

func (r *modelCooldownRecorderRepo) SetModelCooldown(_ context.Context, _ int64, cooldown ModelCooldown) (*time.Time, error) {
	r.events = append(r.events, cooldown)
	if r.keptUntil != nil && !r.keptUntil.Before(cooldown.Until) {
		return r.keptUntil, nil
	}
	r.cooldowns = append(r.cooldowns, cooldown)
	return nil, nil
}

func newModelCooldownTestService() (*RateLimitService, *modelCooldownRecorderRepo) {
	repo := &modelCooldownRecorderRepo{}
	return NewRateLimitService(repo, nil, &config.Config{}, nil, nil), repo
}

// 2026-12 线上：g2 的 429 没有可解析的 reset，整号被 SetRateLimited 5s，所有模型一起消失。
// 现在只冷却该模型 5s，同账号其它模型照常可调度，账号本身也仍是 IsSchedulable。
func TestModelCooldown_429WithoutResetCoolsOnlyThatModelForDefault(t *testing.T) {
	svc, repo := newModelCooldownTestService()
	account := &Account{ID: 29, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true}
	body := []byte(`{"detail":"Rate limit exceeded","error":{"code":"route_rate_limit_exceeded","message":"Rate limit exceeded"}}`)

	before := time.Now()
	svc.HandleUpstreamError(context.Background(), account, http.StatusTooManyRequests, http.Header{}, body, "gpt-5.5")

	require.Len(t, repo.cooldowns, 1)
	cooldown := repo.cooldowns[0]
	require.Equal(t, "gpt-5.5", cooldown.Scope)
	require.Equal(t, ModelCooldownReasonUpstream429, cooldown.Reason)
	require.Equal(t, http.StatusTooManyRequests, cooldown.StatusCode)
	require.Nil(t, cooldown.RetryAfterSeconds, "no upstream wait → default")
	require.Equal(t, RetryAfterSourceDefault, cooldown.RetryAfterSource)
	require.WithinDuration(t, before.Add(defaultRateLimit429CooldownSeconds*time.Second), cooldown.Until, 2*time.Second)
	require.Equal(t, "Rate limit exceeded", cooldown.Message)

	ctx := context.Background()
	require.True(t, account.IsSchedulable(), "account-level rate limiting no longer exists")
	require.False(t, account.IsSchedulableForModelWithContext(ctx, "gpt-5.5"))
	require.True(t, account.IsSchedulableForModelWithContext(ctx, "gpt-6-astra"))
	require.Nil(t, account.RateLimitResetAt)
	require.Nil(t, account.OverloadUntil)
}

func TestModelCooldown_ParsedWaitIsHonoredVerbatim(t *testing.T) {
	svc, repo := newModelCooldownTestService()
	account := &Account{ID: 28, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	headers := http.Header{}
	headers.Set("Retry-After", "305")

	before := time.Now()
	svc.HandleUpstreamError(context.Background(), account, http.StatusTooManyRequests, headers, nil, "gpt-5.5")

	require.Len(t, repo.cooldowns, 1)
	require.NotNil(t, repo.cooldowns[0].RetryAfterSeconds)
	require.Equal(t, 305, *repo.cooldowns[0].RetryAfterSeconds)
	require.Equal(t, RetryAfterSourceHeaderRetryAfter, repo.cooldowns[0].RetryAfterSource)
	require.WithinDuration(t, before.Add(305*time.Second), repo.cooldowns[0].Until, 2*time.Second)

	event, ok := account.Extra[lastCooldownEventKey].(map[string]any)
	require.True(t, ok, "last_cooldown_event is kept on the account snapshot")
	require.Equal(t, "gpt-5.5", event["model"])
	require.Equal(t, 305, event["retry_after_seconds"])
}

func TestModelCooldown_529AndOverloaded5xxAreModelScoped(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantReason string
	}{
		{"anthropic 529", 529, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, ModelCooldownReasonUpstream529},
		{"openai 503 overloaded", http.StatusServiceUnavailable, `{"error":{"code":"server_is_overloaded","message":"overloaded"}}`, "upstream_503_overloaded"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo := newModelCooldownTestService()
			account := &Account{ID: 30, Platform: PlatformAnthropic, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true}

			shouldDisable := svc.HandleUpstreamError(context.Background(), account, tc.status, http.Header{}, []byte(tc.body), "claude-sonnet-4-5")

			require.False(t, shouldDisable)
			require.Len(t, repo.cooldowns, 1)
			require.Equal(t, "claude-sonnet-4-5", repo.cooldowns[0].Scope)
			require.Equal(t, tc.wantReason, repo.cooldowns[0].Reason)
			require.True(t, account.IsSchedulable())
			require.True(t, account.IsSchedulableForModelWithContext(context.Background(), "claude-opus-4-1"))
		})
	}
}

// 普通 503 带 Retry-After（无过载信号）：与过载同策略——默认冷却 5s，上游 120 只记录不采用。
func TestModelCooldown_Plain5xxRetryAfterUsesDefault(t *testing.T) {
	svc, repo := newModelCooldownTestService()
	account := &Account{ID: 38, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	headers := http.Header{}
	headers.Set("Retry-After", "120")

	before := time.Now()
	svc.HandleUpstreamError(context.Background(), account, http.StatusServiceUnavailable, headers, []byte(`{"error":{"message":"service unavailable"}}`), "gpt-5.5")

	require.Len(t, repo.cooldowns, 1)
	got := repo.cooldowns[0]
	require.Equal(t, "upstream_503", got.Reason)
	require.Equal(t, defaultRateLimit429CooldownSeconds, got.CooldownSeconds)
	require.WithinDuration(t, before.Add(defaultRateLimit429CooldownSeconds*time.Second), got.Until, 2*time.Second)
	require.Equal(t, 120, *got.RetryAfterSeconds)
	require.Equal(t, RetryAfterSourceHeaderRetryAfter, got.RetryAfterSource)
	require.False(t, got.RetryAfterApplied)

	failoverErr := &UpstreamFailoverError{StatusCode: http.StatusServiceUnavailable, ResponseHeaders: headers, RetryableOnSameAccount: true}
	require.True(t, failoverErr.AllowsSameAccountRetry())
	require.False(t, UpstreamRequiresAccountSwitch(http.StatusServiceUnavailable, headers, nil))
	require.True(t, UpstreamRequiresAccountSwitch(http.StatusTooManyRequests, headers, nil))
}

func TestModelCooldown_Plain5xxIsNotACooldown(t *testing.T) {
	svc, repo := newModelCooldownTestService()
	account := &Account{ID: 31, Platform: PlatformOpenAI, Type: AccountTypeOAuth}

	svc.HandleUpstreamError(context.Background(), account, http.StatusInternalServerError, http.Header{}, []byte(`{"error":{"message":"boom"}}`), "gpt-5.5")

	require.Empty(t, repo.cooldowns)
}

func TestModelCooldown_DoesNotShortenLongerExistingCooldown(t *testing.T) {
	svc, repo := newModelCooldownTestService()
	longer := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	repo.keptUntil = &longer
	account := &Account{ID: 32, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: modelCooldownExtraForTest("gpt-5.5", longer)}

	cooldown, ok := svc.ApplyModelCooldown(context.Background(), account, "gpt-5.5", UpstreamThrottle{StatusCode: http.StatusTooManyRequests})

	require.True(t, ok)
	require.WithinDuration(t, longer, cooldown.Until, time.Second)
	require.WithinDuration(t, longer, *account.modelRateLimitResetAt("gpt-5.5"), time.Second, "snapshot keeps the longer cooldown")
	require.Empty(t, repo.cooldowns, "a shorter default must not overwrite a longer cooldown")
	require.Len(t, repo.events, 1, "the throttle event is still recorded (model_throttle_last)")
}

// 快照陈旧：本地以为有更长冷却，库里其实没有——以库的写入结果为准，快照同步成本次冷却。
func TestModelCooldown_StaleSnapshotFollowsRepositoryResult(t *testing.T) {
	svc, repo := newModelCooldownTestService()
	stale := time.Now().Add(time.Hour)
	account := &Account{ID: 39, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: modelCooldownExtraForTest("gpt-5.5", stale)}

	cooldown, ok := svc.ApplyModelCooldown(context.Background(), account, "gpt-5.5", UpstreamThrottle{StatusCode: http.StatusTooManyRequests})

	require.True(t, ok)
	require.Len(t, repo.cooldowns, 1)
	require.True(t, cooldown.Until.Before(stale))
	require.True(t, cooldown.Until.Equal(*account.modelRateLimitResetAt("gpt-5.5")))
}

// 429 已冷却 60s 后撞上过载：5s 默认冷却不得缩短 429 那条，但 model_throttle_last 要更新为本次过载事件。
func TestModelCooldown_OverloadAfterActive429KeepsLongerButRecordsThrottle(t *testing.T) {
	svc, repo := newModelCooldownTestService()
	account := &Account{ID: 35, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	headers := http.Header{}
	headers.Set("Retry-After", "60")
	first, ok := svc.ApplyModelCooldown(context.Background(), account, "gpt-5.5", UpstreamThrottle{StatusCode: http.StatusTooManyRequests, Headers: headers})
	require.True(t, ok)
	require.True(t, first.RetryAfterApplied)
	repo.keptUntil = &first.Until
	require.Equal(t, 60, first.CooldownSeconds)

	body := []byte(`{"error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded.","headers":{"retry-after":"305"}}}`)
	got, ok := svc.ApplyModelCooldown(context.Background(), account, "gpt-5.5", UpstreamThrottle{StatusCode: http.StatusBadGateway, Body: body})

	require.True(t, ok)
	require.True(t, first.Until.Equal(got.Until), "overload default must not shorten the active 429 cooldown")
	require.True(t, first.Until.Equal(*account.modelRateLimitResetAt("gpt-5.5")))
	require.False(t, got.RetryAfterApplied)
	require.Equal(t, 305, *got.RetryAfterSeconds)

	entry := account.modelRateLimitEntry("gpt-5.5")
	require.Equal(t, ModelCooldownReasonUpstream429, entry["reason"], "active cooldown entry is still the 429 one")
	event := account.Extra[lastCooldownEventKey].(map[string]any)
	require.Equal(t, ModelCooldownReasonUpstream429, event["reason"], "last_cooldown_event tracks applied cooldowns only")

	last := account.Extra[modelThrottleLastKey].(map[string]any)["gpt-5.5"].(map[string]any)
	require.Equal(t, "upstream_502_overloaded", last["reason"])
	require.Equal(t, 305, last["retry_after_seconds"])
	require.Equal(t, false, last["retry_after_applied"])
	require.Equal(t, defaultRateLimit429CooldownSeconds, last["cooldown_seconds"])
}

// 过载 502（SSE 体内嵌 retry-after=305）：冷却默认 5s，上游建议 305 只记录不采用。
func TestModelCooldown_Overloaded502UsesDefaultAndRecordsUpstreamWait(t *testing.T) {
	svc, repo := newModelCooldownTestService()
	account := &Account{ID: 36, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	body := []byte("event: error\ndata: {\"type\":\"error\",\"error\":{\"code\":\"server_is_overloaded\",\"message\":\"Our servers are currently overloaded.\",\"headers\":{\"retry-after\":\"305\"}}}\n\n")

	before := time.Now()
	svc.HandleUpstreamError(context.Background(), account, http.StatusBadGateway, http.Header{}, body, "gpt-5.5")

	require.Len(t, repo.cooldowns, 1)
	got := repo.cooldowns[0]
	require.Equal(t, "upstream_502_overloaded", got.Reason)
	require.Equal(t, defaultRateLimit429CooldownSeconds, got.CooldownSeconds)
	require.WithinDuration(t, before.Add(defaultRateLimit429CooldownSeconds*time.Second), got.Until, 2*time.Second)
	require.NotNil(t, got.RetryAfterSeconds)
	require.Equal(t, 305, *got.RetryAfterSeconds)
	require.Equal(t, RetryAfterSourceBodyHeadersRetryAfter, got.RetryAfterSource)
	require.False(t, got.RetryAfterApplied)

	entry := got.Entry(before)
	require.Equal(t, defaultRateLimit429CooldownSeconds, entry["cooldown_seconds"])
	require.Equal(t, 305, entry["retry_after_seconds"])
	require.Equal(t, false, entry["retry_after_applied"])

	failoverErr := &UpstreamFailoverError{StatusCode: http.StatusBadGateway, ResponseBody: body, RetryableOnSameAccount: true}
	require.True(t, failoverErr.AllowsSameAccountRetry(), "overloaded: same-account retry as before #86")
}

// 429 带 Retry-After=30：冷却 30s、applied=true，且不在同账号原地重试。
func TestModelCooldown_429RetryAfterIsAppliedAndSwitches(t *testing.T) {
	svc, repo := newModelCooldownTestService()
	account := &Account{ID: 37, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	headers := http.Header{}
	headers.Set("Retry-After", "30")

	before := time.Now()
	svc.HandleUpstreamError(context.Background(), account, http.StatusTooManyRequests, headers, nil, "gpt-5.5")

	require.Len(t, repo.cooldowns, 1)
	got := repo.cooldowns[0]
	require.Equal(t, 30, got.CooldownSeconds)
	require.Equal(t, 30, *got.RetryAfterSeconds)
	require.True(t, got.RetryAfterApplied)
	require.WithinDuration(t, before.Add(30*time.Second), got.Until, 2*time.Second)

	failoverErr := &UpstreamFailoverError{StatusCode: http.StatusTooManyRequests, ResponseHeaders: headers, RetryableOnSameAccount: true}
	require.False(t, failoverErr.AllowsSameAccountRetry())
}

// 没有上游等待：retry_after_seconds 为 null，applied=false，冷却=默认。
func TestModelCooldown_EntryWithoutUpstreamWaitHasNullRetryAfter(t *testing.T) {
	now := time.Now()
	c := ModelCooldown{Scope: "gpt-5.5", Reason: ModelCooldownReasonUpstream429}.withTiming(now, 0, "", false, false, 5*time.Second)
	entry := c.Entry(now)
	v, present := entry["retry_after_seconds"]
	require.True(t, present)
	require.Nil(t, v)
	require.Equal(t, RetryAfterSourceDefault, entry["retry_after_source"])
	require.Equal(t, false, entry["retry_after_applied"])
	require.Equal(t, 5, entry["cooldown_seconds"])
}

func TestWithModelThrottleLast_PrunesEventsOlderThan24h(t *testing.T) {
	now := time.Now()
	old := map[string]any{
		"stale":  map[string]any{"rate_limited_at": now.Add(-25 * time.Hour).UTC().Format(time.RFC3339)},
		"recent": map[string]any{"rate_limited_at": now.Add(-23 * time.Hour).UTC().Format(time.RFC3339)},
		"junk":   "not-an-object",
	}
	c := ModelCooldown{Scope: "gpt-5.5", Reason: ModelCooldownReasonUpstream429}.withTiming(now, 0, "", false, false, 5*time.Second)

	got := withModelThrottleLast(old, c, now)

	require.Contains(t, got, "recent")
	require.Contains(t, got, "gpt-5.5")
	require.NotContains(t, got, "stale")
	require.NotContains(t, got, "junk")
	require.Len(t, old, 3, "copy-on-write: the input map is untouched")
}

func TestModelCooldown_UsesMappedModelScope(t *testing.T) {
	svc, repo := newModelCooldownTestService()
	account := &Account{
		ID:          33,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"model_mapping": map[string]any{"gpt-5": "gpt-5.5"}},
	}

	svc.ApplyModelCooldown(context.Background(), account, "gpt-5", UpstreamThrottle{StatusCode: http.StatusTooManyRequests})

	require.Len(t, repo.cooldowns, 1)
	require.Equal(t, "gpt-5.5", repo.cooldowns[0].Scope, "scope must match the key the scheduler reads")
	require.False(t, account.IsSchedulableForModelWithContext(context.Background(), "gpt-5"))
}

func TestModelCooldown_FallsBackToRoutingTraceModelAndNotesAttempt(t *testing.T) {
	svc, repo := newModelCooldownTestService()
	account := &Account{ID: 34, Name: "g2", Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	trace := NewRoutingTrace(RoutingTraceMeta{Model: "gpt-5.5"})
	ctx := WithRoutingTrace(context.Background(), trace)
	headers := http.Header{}
	headers.Set("Retry-After", "30")
	headers.Set("Authorization", "secret")

	trace.BeginAttempt(account)
	svc.ApplyModelCooldown(ctx, account, "", UpstreamThrottle{StatusCode: http.StatusTooManyRequests, Headers: headers})
	trace.FailAttempt(RoutingAttemptFailure{
		StatusCode: http.StatusTooManyRequests,
		Kind:       RoutingErrorKindRateLimit,
		Message:    "slow down",
		Headers:    CaptureUpstreamHeaders(headers),
	})

	require.Len(t, repo.cooldowns, 1)
	require.Equal(t, "gpt-5.5", repo.cooldowns[0].Scope)

	diagnosis := trace.Diagnosis("")
	require.NotNil(t, diagnosis)
	require.Len(t, diagnosis.Attempts, 1)
	attempt := diagnosis.Attempts[0]
	require.Equal(t, "gpt-5.5", attempt.CooldownModel)
	require.NotNil(t, attempt.CooldownUntil)
	require.NotNil(t, attempt.RetryAfterSeconds)
	require.Equal(t, 30, *attempt.RetryAfterSeconds)
	require.Equal(t, RetryAfterSourceHeaderRetryAfter, attempt.RetryAfterSource)
	require.Equal(t, upstreamHeaderRedacted, attempt.UpstreamHeaders["authorization"])
	require.Equal(t, 30, *trace.LastAttemptRetryAfterSeconds())

	// usage_logs 路径不落上游头（也不落报错原文）。
	info := trace.Info()
	require.NotNil(t, info)
	require.Len(t, info.Attempts, 1)
	require.Nil(t, info.Attempts[0].UpstreamHeaders)
	require.Empty(t, info.Attempts[0].UpstreamMessage)
	require.Equal(t, "gpt-5.5", info.Attempts[0].CooldownModel)
}

func TestUpstreamFailoverError_AllowsSameAccountRetry(t *testing.T) {
	overloadedWithWait := &UpstreamFailoverError{
		StatusCode:             http.StatusBadGateway,
		RetryableOnSameAccount: true,
		ResponseBody:           []byte(`{"error":{"code":"server_is_overloaded","headers":{"retry-after":"305"}}}`),
	}
	require.True(t, overloadedWithWait.AllowsSameAccountRetry(), "overloaded: upstream wait is recorded, not applied")

	anthropic529 := &UpstreamFailoverError{
		StatusCode:             529,
		RetryableOnSameAccount: true,
		ResponseHeaders:        http.Header{"Retry-After": []string{"60"}},
	}
	require.True(t, anthropic529.AllowsSameAccountRetry())

	withWait := &UpstreamFailoverError{
		StatusCode:             http.StatusTooManyRequests,
		RetryableOnSameAccount: true,
		ResponseHeaders:        http.Header{"Retry-After": []string{"30"}},
	}
	require.False(t, withWait.AllowsSameAccountRetry(), "429 with upstream wait → switch account")

	plain5xxWithWait := &UpstreamFailoverError{
		StatusCode:             http.StatusServiceUnavailable,
		RetryableOnSameAccount: true,
		ResponseHeaders:        http.Header{"Retry-After": []string{"30"}},
	}
	require.True(t, plain5xxWithWait.AllowsSameAccountRetry(), "only 429 honors the upstream wait; plain 5xx retries as before #86")

	withoutWait := &UpstreamFailoverError{StatusCode: http.StatusBadGateway, RetryableOnSameAccount: true}
	require.True(t, withoutWait.AllowsSameAccountRetry())

	notRetryable := &UpstreamFailoverError{StatusCode: http.StatusBadGateway}
	require.False(t, notRetryable.AllowsSameAccountRetry())
	require.False(t, (*UpstreamFailoverError)(nil).AllowsSameAccountRetry())
}
