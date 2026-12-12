//go:build unit

package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// ── 递增序列与计数器 ─────────────────────────────────────────────────────────

func TestEscalatingCooldownDoublesAndCaps(t *testing.T) {
	want := []time.Duration{5, 10, 20, 40, 80, 120, 120}
	for i, w := range want {
		got := escalatingCooldown(i+1, 5*time.Second, 120*time.Second)
		require.Equal(t, w*time.Second, got, "streak=%d", i+1)
	}
	require.Equal(t, 5*time.Second, escalatingCooldown(0, 5*time.Second, 120*time.Second))
}

func TestModelFailureStreaksResetAndExpire(t *testing.T) {
	s := newModelFailureStreaks()
	now := time.Now()
	require.Equal(t, 1, s.Fail(1, "grok-4.5", now))
	require.Equal(t, 2, s.Fail(1, "GROK-4.5 ", now.Add(time.Second)))
	require.Equal(t, 1, s.Fail(1, "grok-4.3", now), "不同模型各自计数")

	s.Reset(1, "grok-4.5")
	require.Equal(t, 1, s.Fail(1, "grok-4.5", now.Add(2*time.Second)), "成功后清零")

	later := now.Add(2*time.Second + modelFailureStreakTTL + time.Second)
	require.Equal(t, 1, s.Fail(1, "grok-4.5", later), "超过 TTL 无失败自动清零")
}

// ── Grok 普通 5xx → (账号, 模型) 递增冷却 ────────────────────────────────────

func grokBackoffTestCtx(model string) context.Context {
	return withGrokTeamRateLimitModel(context.Background(), model)
}

func grokBackoffCooldownSeconds(t *testing.T, account *Account, scope string) int {
	t.Helper()
	entry := account.modelRateLimitEntry(scope)
	require.NotNil(t, entry, "model_rate_limits[%s] 应存在", scope)
	seconds, ok := entry["cooldown_seconds"].(int)
	require.True(t, ok)
	return seconds
}

func newGrokBackoffTestService(accountID int64, models ...string) (*OpenAIGatewayService, *grokQuotaAccountRepo, *Account) {
	for _, m := range models {
		resetGrokModelFailureStreak(accountID, m)
	}
	repo := &grokQuotaAccountRepo{}
	account := &Account{ID: accountID, Platform: PlatformGrok, Type: AccountTypeOAuth}
	return &OpenAIGatewayService{accountRepo: repo}, repo, account
}

func TestGrokServerErrorFirstFailureCoolsModelFiveSeconds(t *testing.T) {
	svc, repo, account := newGrokBackoffTestService(9101, "grok-4.5")
	before := time.Now()

	svc.handleGrokAccountUpstreamError(grokBackoffTestCtx("grok-4.5"), account, http.StatusInternalServerError, nil, []byte(`{"error":"internal"}`))

	require.Zero(t, repo.tempUnschedCalls, "不再写 temp_unschedulable")
	require.Nil(t, account.TempUnschedulableUntil)
	require.False(t, svc.isOpenAIAccountRuntimeBlocked(account), "不整号停调")
	require.Equal(t, 1, repo.rateLimitedCalls)
	require.WithinDuration(t, before.Add(5*time.Second), repo.lastRateLimitResetAt, 2*time.Second)
	require.Equal(t, 5, grokBackoffCooldownSeconds(t, account, "grok-4.5"))
	require.Contains(t, account.Extra, modelThrottleLastKey, "管理端限流历史可见")
}

func TestGrokServerErrorEscalatesAndCaps(t *testing.T) {
	svc, _, account := newGrokBackoffTestService(9102, "grok-4.5")
	ctx := grokBackoffTestCtx("grok-4.5")
	for _, want := range []int{5, 10, 20, 40, 80, 120, 120} {
		svc.handleGrokAccountUpstreamError(ctx, account, http.StatusBadGateway, nil, nil)
		require.Equal(t, want, grokBackoffCooldownSeconds(t, account, "grok-4.5"))
	}
}

func TestGrokServerErrorSuccessResetsStreak(t *testing.T) {
	svc, _, account := newGrokBackoffTestService(9103, "grok-4.5")
	ctx := grokBackoffTestCtx("grok-4.5")
	svc.handleGrokAccountUpstreamError(ctx, account, http.StatusServiceUnavailable, nil, nil)
	svc.handleGrokAccountUpstreamError(ctx, account, http.StatusServiceUnavailable, nil, nil)
	require.Equal(t, 10, grokBackoffCooldownSeconds(t, account, "grok-4.5"))

	svc.ReportOpenAIAccountScheduleResult(account.ID, account.GetMappedModel("grok-4.5"), true, nil)
	account.Extra = nil // 模拟上一条冷却已到期

	svc.handleGrokAccountUpstreamError(ctx, account, http.StatusServiceUnavailable, nil, nil)
	require.Equal(t, 5, grokBackoffCooldownSeconds(t, account, "grok-4.5"))
}

func TestGrokServerErrorModelsAreIndependent(t *testing.T) {
	svc, _, account := newGrokBackoffTestService(9104, "grok-4.5", "grok-4.3")
	for i := 0; i < 3; i++ {
		svc.handleGrokAccountUpstreamError(grokBackoffTestCtx("grok-4.5"), account, http.StatusBadGateway, nil, nil)
	}
	svc.handleGrokAccountUpstreamError(grokBackoffTestCtx("grok-4.3"), account, http.StatusBadGateway, nil, nil)

	require.Equal(t, 20, grokBackoffCooldownSeconds(t, account, "grok-4.5"))
	require.Equal(t, 5, grokBackoffCooldownSeconds(t, account, "grok-4.3"))
}

func TestGrokServerErrorRecordsButIgnoresRetryAfter(t *testing.T) {
	svc, _, account := newGrokBackoffTestService(9105, "grok-4.5")
	headers := http.Header{"Retry-After": []string{"300"}}

	svc.handleGrokAccountUpstreamError(grokBackoffTestCtx("grok-4.5"), account, http.StatusServiceUnavailable, headers, nil)

	entry := account.modelRateLimitEntry("grok-4.5")
	require.Equal(t, 5, entry["cooldown_seconds"])
	require.Equal(t, 300, entry["retry_after_seconds"])
	require.Equal(t, false, entry["retry_after_applied"])
}

func TestGrokServerErrorWithoutModelSkipsAccountState(t *testing.T) {
	svc, repo, account := newGrokBackoffTestService(9106)

	svc.handleGrokAccountUpstreamError(context.Background(), account, http.StatusInternalServerError, nil, nil)

	require.Zero(t, repo.tempUnschedCalls)
	require.Zero(t, repo.rateLimitedCalls)
	require.False(t, svc.isOpenAIAccountRuntimeBlocked(account))
}
