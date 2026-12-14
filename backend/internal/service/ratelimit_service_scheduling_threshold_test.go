//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// newThresholdTestRateLimiter 构造只带阈值配置的 RateLimitService（全局阈值缓存每次重置）。
func newThresholdTestRateLimiter(t *testing.T, thresholdsJSON string) (*RateLimitService, *rateLimitAccountRepoStub) {
	t.Helper()
	accountSchedulingThresholdsSF.Forget(SettingKeyAccountSchedulingThresholds)
	accountSchedulingThresholdsCache.Store(&cachedAccountSchedulingThresholds{})
	t.Cleanup(func() {
		accountSchedulingThresholdsSF.Forget(SettingKeyAccountSchedulingThresholds)
		accountSchedulingThresholdsCache.Store(&cachedAccountSchedulingThresholds{})
	})

	settingsRepo := newMockSettingRepo()
	settingsRepo.data[SettingKeyAccountSchedulingThresholds] = thresholdsJSON
	accountRepo := &rateLimitAccountRepoStub{}
	rl := NewRateLimitService(accountRepo, nil, &config.Config{}, nil, nil)
	rl.SetSettingService(NewSettingService(settingsRepo, &config.Config{}))
	return rl, accountRepo
}

func openAIThresholdTestAccount(id int64, usedPercent float64, resetAt time.Time) *Account {
	return &Account{
		ID:          id,
		Platform:    PlatformOpenAI,
		Status:      StatusActive,
		Schedulable: true,
		Extra: map[string]any{
			"codex_7d_used_percent":  usedPercent,
			"codex_7d_reset_at":      resetAt.UTC().Format(time.RFC3339),
			"codex_usage_updated_at": time.Now().UTC().Format(time.RFC3339),
		},
	}
}

// 超阈值且窗口未重置：本次选号排除，但绝不落 temp_unschedulable。
func TestRateLimitService_ApplyAccountSchedulingThreshold_ExcludesWithoutPersistingPause(t *testing.T) {
	rl, accountRepo := newThresholdTestRateLimiter(t, `{"openai":80}`)
	account := openAIThresholdTestAccount(1001, 91.5, time.Now().Add(6*time.Hour))

	blocked := rl.ApplyAccountSchedulingThreshold(context.Background(), account)

	require.True(t, blocked)
	require.Zero(t, accountRepo.tempCalls)
	require.Nil(t, account.TempUnschedulableUntil)
	require.Empty(t, account.TempUnschedulableReason)
}

// 窗口 reset_at 已过：即使快照里 used_percent 仍 ≥ 阈值也立即放行。
func TestRateLimitService_ApplyAccountSchedulingThreshold_IncludesAfterResetPassed(t *testing.T) {
	rl, accountRepo := newThresholdTestRateLimiter(t, `{"openai":80}`)
	account := openAIThresholdTestAccount(1005, 99, time.Now().Add(-time.Minute))

	require.False(t, rl.ApplyAccountSchedulingThreshold(context.Background(), account))
	require.Zero(t, accountRepo.tempCalls)
}

// 上游提前开新窗口（生产事故形态）：新快照用量很低，下一次选号立即放行。
func TestRateLimitService_ApplyAccountSchedulingThreshold_IncludesWhenNewWindowIsLow(t *testing.T) {
	rl, accountRepo := newThresholdTestRateLimiter(t, `{"openai":95}`)
	account := openAIThresholdTestAccount(1006, 97, time.Now().Add(4*24*time.Hour))
	require.True(t, rl.ApplyAccountSchedulingThreshold(context.Background(), account))

	account.Extra = openAIThresholdTestAccount(1006, 3, time.Now().Add(7*24*time.Hour)).Extra

	require.False(t, rl.ApplyAccountSchedulingThreshold(context.Background(), account))
	require.Zero(t, accountRepo.tempCalls)
	_, tracked := rl.thresholdExclusions.Load(account.ID)
	require.False(t, tracked, "released account must leave the exclusion log set")
}

func TestRateLimitService_ApplyAccountSchedulingThreshold_UsesAccountOverride(t *testing.T) {
	accountSchedulingThresholdsSF.Forget(SettingKeyAccountSchedulingThresholds)
	accountSchedulingThresholdsCache.Store(&cachedAccountSchedulingThresholds{})

	settingsRepo := newMockSettingRepo()
	settingsRepo.data[SettingKeyAccountSchedulingThresholds] = `{"openai":90}`

	accountRepo := &rateLimitAccountRepoStub{}
	rl := NewRateLimitService(accountRepo, nil, &config.Config{}, nil, nil)
	rl.SetSettingService(NewSettingService(settingsRepo, &config.Config{}))

	until := time.Now().UTC().Add(6 * time.Hour)
	account := &Account{
		ID:          1003,
		Platform:    PlatformOpenAI,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"account_scheduling_threshold": 80,
		},
		Extra: map[string]any{
			"codex_7d_used_percent": 85.5,
			"codex_7d_reset_at":     until.Format(time.RFC3339),
		},
	}

	blocked := rl.ApplyAccountSchedulingThreshold(context.Background(), account)

	require.True(t, blocked, "account override 80 must win over the platform threshold 90")
	require.Zero(t, accountRepo.tempCalls)
}

type fableSchedulingThresholdRepoStub struct {
	rateLimitAccountRepoStub
	modelCalls      int
	lastModelScope  string
	lastModelReset  time.Time
	lastModelReason string
}

func (r *fableSchedulingThresholdRepoStub) SetModelRateLimit(_ context.Context, _ int64, scope string, resetAt time.Time, reason ...string) error {
	r.modelCalls++
	r.lastModelScope = scope
	r.lastModelReset = resetAt
	if len(reason) > 0 {
		r.lastModelReason = reason[0]
	}
	return nil
}

func TestRateLimitService_ApplyAccountSchedulingThreshold_FableOnlyLimitsFableModels(t *testing.T) {
	accountSchedulingThresholdsSF.Forget(SettingKeyAccountSchedulingThresholds)
	accountSchedulingThresholdsCache.Store(&cachedAccountSchedulingThresholds{})

	settingsRepo := newMockSettingRepo()
	settingsRepo.data[SettingKeyAccountSchedulingThresholds] = `{"anthropic":100}`

	accountRepo := &fableSchedulingThresholdRepoStub{}
	rl := NewRateLimitService(accountRepo, nil, &config.Config{}, nil, nil)
	rl.SetSettingService(NewSettingService(settingsRepo, &config.Config{}))

	until := time.Now().UTC().Add(4 * 24 * time.Hour).Truncate(time.Second)
	account := &Account{
		ID:          1004,
		Platform:    PlatformAnthropic,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"account_scheduling_threshold": 60,
		},
		Extra: map[string]any{
			"passive_usage_7d_utilization":    0.40,
			"passive_usage_7d_reset":          float64(time.Now().UTC().Add(3 * 24 * time.Hour).Unix()),
			"passive_usage_7d_oi_utilization": 0.61,
			"passive_usage_7d_oi_reset":       float64(until.Unix()),
		},
	}

	blocked := rl.ApplyAccountSchedulingThreshold(context.Background(), account)

	require.False(t, blocked, "the Fable-only window must not pause the whole account")
	require.Zero(t, accountRepo.tempCalls)
	require.Equal(t, 1, accountRepo.modelCalls)
	require.Equal(t, anthropicFableRateLimitKey, accountRepo.lastModelScope)
	require.WithinDuration(t, until, accountRepo.lastModelReset, time.Second)
	require.True(t, IsAccountSchedulingThresholdReason(accountRepo.lastModelReason))
	require.False(t, account.IsSchedulableForModel("claude-fable-5"))
	require.False(t, account.IsSchedulableForModel("claude-fable-5[1m]"))
	require.True(t, account.IsSchedulableForModel("claude-opus-4-8"))
	require.True(t, account.IsSchedulableForModel("claude-sonnet-4-6"))

	blocked = rl.ApplyAccountSchedulingThreshold(context.Background(), account)
	require.False(t, blocked)
	require.Equal(t, 1, accountRepo.modelCalls, "an active model limit should not be persisted twice")
}

func TestRateLimitService_ApplyAccountSchedulingThreshold_UnsupportedPlatformDoesNotBlock(t *testing.T) {
	accountSchedulingThresholdsSF.Forget(SettingKeyAccountSchedulingThresholds)
	accountSchedulingThresholdsCache.Store(&cachedAccountSchedulingThresholds{})

	settingsRepo := newMockSettingRepo()
	settingsRepo.data[SettingKeyAccountSchedulingThresholds] = `{"openai":80}`

	accountRepo := &rateLimitAccountRepoStub{}
	rl := NewRateLimitService(accountRepo, nil, &config.Config{}, nil, nil)
	rl.SetSettingService(NewSettingService(settingsRepo, &config.Config{}))

	account := &Account{
		ID:          2002,
		Platform:    PlatformKiro,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"account_scheduling_threshold": 1,
		},
		Extra: map[string]any{
			"kiro_sched_utilization": 99.0,
			"kiro_sched_reset_at":    time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339),
		},
	}

	blocked := rl.ApplyAccountSchedulingThreshold(context.Background(), account)

	require.False(t, blocked)
	require.Equal(t, 0, accountRepo.tempCalls)
	require.Nil(t, account.TempUnschedulableUntil)
	require.Empty(t, account.TempUnschedulableReason)
}

// 迁移 254 靠 "source":"account_scheduling_threshold" 子串识别历史阈值停调；
// 原因格式一旦漂移，迁移就会漏清阈值停调或误清其它停调。
func TestAccountSchedulingThresholdReason_MatchesLegacyCleanupPattern(t *testing.T) {
	const pattern = `"source":"account_scheduling_threshold"`
	thresholdReason := BuildDetailedAccountSchedulingThresholdReason(AccountSchedulingThresholdReasonInput{
		Platform: PlatformOpenAI, Window: "7d", ThresholdPercent: 95, UsedPercent: 97,
		Until: time.Now().Add(time.Hour), Now: time.Now(),
	})
	require.Contains(t, thresholdReason, pattern)

	for _, other := range []string{
		"OAuth 401: invalid_token",
		`{"until_unix":1,"status_code":429,"rule_index":0,"error_message":"rate limited"}`,
		BuildTempUnschedReasonPayload("", "temporary block"),
	} {
		require.NotContains(t, other, pattern)
	}
}

// 阈值不再落 temp_unschedulable，管理员诊断改由实时判定给出"超阈值直到 X"。
func TestDiagnoseAccountSchedulingThreshold_ReportsLiveExclusion(t *testing.T) {
	resetAt := time.Now().Add(6 * time.Hour).Truncate(time.Second)
	account := openAIThresholdTestAccount(1007, 97, resetAt)

	block, ok := diagnoseAccountSchedulingThreshold(account, map[string]int{PlatformOpenAI: 95}, time.Now())

	require.True(t, ok)
	require.Equal(t, AccountSchedulingBlockQuotaAutoPause, block.Source)
	require.Equal(t, "7d", block.Window)
	require.InDelta(t, 0.95, block.Threshold, 1e-9)
	require.InDelta(t, 0.97, block.Utilization, 1e-9)
	require.NotNil(t, block.Until)
	require.True(t, resetAt.Equal(*block.Until))

	_, ok = diagnoseAccountSchedulingThreshold(account, map[string]int{PlatformOpenAI: 98}, time.Now())
	require.False(t, ok)
}
