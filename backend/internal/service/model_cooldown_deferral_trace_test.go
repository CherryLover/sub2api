//go:build unit

package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// 延迟的冷却在落库前不出现在诊断里；落库时补记到该账号最近一次失败尝试；被丢弃则从不出现。
func TestModelCooldownDeferral_TraceRecordsCooldownOnlyWhenFlushed(t *testing.T) {
	body := []byte(`{"error":{"code":"server_is_overloaded","headers":{"retry-after":"305"}}}`)
	for _, flush := range []bool{true, false} {
		svc, repo := newModelCooldownTestService()
		account := &Account{ID: 41, Name: "a", Platform: PlatformOpenAI, Type: AccountTypeOAuth}
		trace := NewRoutingTrace(RoutingTraceMeta{Model: "gpt-5.5"})
		ctx, deferral := WithModelCooldownDeferral(WithRoutingTrace(context.Background(), trace))

		trace.BeginAttempt(account)
		svc.ApplyModelCooldown(ctx, account, "gpt-5.5", UpstreamThrottle{StatusCode: http.StatusBadGateway, Body: body})
		trace.FailAttempt(RoutingAttemptFailure{StatusCode: http.StatusBadGateway, Kind: RoutingErrorKindUpstreamError})

		attempt := trace.Diagnosis("").Attempts[0]
		require.Nil(t, attempt.CooldownUntil, "deferred: no cooldown shown yet")
		require.Empty(t, attempt.CooldownModel)
		require.Equal(t, 305, *attempt.RetryAfterSeconds)
		require.Empty(t, repo.cooldowns)

		if flush {
			deferral.Flush()
			attempt = trace.Diagnosis("").Attempts[0]
			require.Len(t, repo.cooldowns, 1)
			require.NotNil(t, attempt.CooldownUntil)
			require.Equal(t, "gpt-5.5", attempt.CooldownModel)
			require.Equal(t, defaultRateLimit429CooldownSeconds, attempt.CooldownSeconds)
			require.False(t, *attempt.RetryAfterApplied)
		} else {
			deferral.Attempt(account.ID, nil)
			deferral.Flush()
			attempt = trace.Diagnosis("").Attempts[0]
			require.Empty(t, repo.cooldowns)
			require.Nil(t, attempt.CooldownUntil, "discarded cooldown never appears in the diagnosis")
		}
	}
}
