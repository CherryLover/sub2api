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
	cooldowns []ModelCooldown
	keptUntil *time.Time // 非 nil 时模拟 SQL 单调守卫拒绝写入
}

func (r *modelCooldownRecorderRepo) SetModelCooldown(_ context.Context, _ int64, cooldown ModelCooldown) (*time.Time, error) {
	if r.keptUntil != nil {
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

func TestModelCooldown_Plain5xxIsNotACooldown(t *testing.T) {
	svc, repo := newModelCooldownTestService()
	account := &Account{ID: 31, Platform: PlatformOpenAI, Type: AccountTypeOAuth}

	svc.HandleUpstreamError(context.Background(), account, http.StatusInternalServerError, http.Header{}, []byte(`{"error":{"message":"boom"}}`), "gpt-5.5")

	require.Empty(t, repo.cooldowns)
}

func TestModelCooldown_DoesNotShortenLongerExistingCooldown(t *testing.T) {
	svc, repo := newModelCooldownTestService()
	longer := time.Now().Add(time.Hour)
	account := &Account{ID: 32, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: modelCooldownExtraForTest("gpt-5.5", longer)}

	cooldown, ok := svc.ApplyModelCooldown(context.Background(), account, "gpt-5.5", UpstreamThrottle{StatusCode: http.StatusTooManyRequests})

	require.True(t, ok)
	require.Empty(t, repo.cooldowns, "a shorter default must not overwrite a longer cooldown")
	require.WithinDuration(t, longer, cooldown.Until, time.Second)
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
	withWait := &UpstreamFailoverError{
		StatusCode:             http.StatusBadGateway,
		RetryableOnSameAccount: true,
		ResponseBody:           []byte(`{"error":{"code":"server_is_overloaded","headers":{"retry-after":"305"}}}`),
	}
	require.False(t, withWait.AllowsSameAccountRetry(), "upstream wait given → switch account")

	withoutWait := &UpstreamFailoverError{StatusCode: http.StatusBadGateway, RetryableOnSameAccount: true}
	require.True(t, withoutWait.AllowsSameAccountRetry())

	notRetryable := &UpstreamFailoverError{StatusCode: http.StatusBadGateway}
	require.False(t, notRetryable.AllowsSameAccountRetry())
	require.False(t, (*UpstreamFailoverError)(nil).AllowsSameAccountRetry())
}
