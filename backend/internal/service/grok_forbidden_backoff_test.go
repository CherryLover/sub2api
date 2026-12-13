//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// ============================================================================
// Grok 未分类 403 → (账号, 模型) 阶梯冷却 2m → 5m → 30m（封顶），成功清零
// ----------------------------------------------------------------------------
// 计数独立于 5xx；内容审核 / spending limit / 管理员 403 规则优先级不变；
// 拿不到模型时退回整号停调，时长按账号维度同一阶梯。
// ============================================================================

var grokForbiddenBody = []byte(`{"error":{"message":"subscription required"}}`)

var grokForbiddenLadderSeconds = []int{120, 300, 1800, 1800}

func grokForbidden(svc *OpenAIGatewayService, account *Account, model string) {
	svc.handleGrokAccountUpstreamError(grokBackoffTestCtx(model), account, http.StatusForbidden, nil, grokForbiddenBody)
}

// newGrokForbiddenTestService 在 newGrokBackoffTestService 之上额外清零账号维度 403 计数。
func newGrokForbiddenTestService(accountID int64, models ...string) (*OpenAIGatewayService, *grokQuotaAccountRepo, *Account) {
	resetGrokModelFailureStreak(accountID, "")
	return newGrokBackoffTestService(accountID, models...)
}

// ── 阶梯本身 ────────────────────────────────────────────────────────────────

func TestSteppedCooldownCapsAtLastStep(t *testing.T) {
	steps := grokForbiddenBackoff.Steps
	require.Equal(t, 2*time.Minute, steppedCooldown(0, steps))
	require.Equal(t, 2*time.Minute, steppedCooldown(1, steps))
	require.Equal(t, 5*time.Minute, steppedCooldown(2, steps))
	require.Equal(t, 30*time.Minute, steppedCooldown(3, steps))
	require.Equal(t, 30*time.Minute, steppedCooldown(9, steps))
}

func TestGrokForbiddenStreakOutlivesCap(t *testing.T) {
	s := newModelFailureStreaks(grokForbiddenStreakTTL)
	now := time.Now()
	require.Equal(t, 1, s.Fail(1, "grok-4.5", now))
	require.Equal(t, 2, s.Fail(1, "grok-4.5", now.Add(31*time.Minute)), "30m 冷却到期后的下一次 403 继续计数")
	require.Equal(t, 1, s.Fail(1, "grok-4.5", now.Add(31*time.Minute+grokForbiddenStreakTTL+time.Second)), "TTL 后作废")
}

// ── 网关：有模型 ────────────────────────────────────────────────────────────

func TestGrokForbiddenModelLadderEscalatesAndCaps(t *testing.T) {
	svc, repo, account := newGrokForbiddenTestService(9301, "grok-4.5")
	before := time.Now()
	for i, want := range grokForbiddenLadderSeconds {
		grokForbidden(svc, account, "grok-4.5")
		require.Equal(t, want, grokBackoffCooldownSeconds(t, account, "grok-4.5"), "第 %d 次", i+1)
		if i == 0 {
			require.WithinDuration(t, before.Add(2*time.Minute), repo.lastRateLimitResetAt, 2*time.Second)
		}
	}
	require.Zero(t, repo.tempUnschedCalls, "有模型时不写 temp_unschedulable")
	require.Nil(t, account.TempUnschedulableUntil)
	require.False(t, svc.isOpenAIAccountRuntimeBlocked(account), "不整号停调")
}

func TestGrokForbiddenSuccessResetsLadder(t *testing.T) {
	svc, _, account := newGrokForbiddenTestService(9302, "grok-4.5")
	grokForbidden(svc, account, "grok-4.5")
	grokForbidden(svc, account, "grok-4.5")
	require.Equal(t, 300, grokBackoffCooldownSeconds(t, account, "grok-4.5"))

	svc.ReportOpenAIAccountScheduleResult(account.ID, account.GetMappedModel("grok-4.5"), true, nil)
	account.Extra = nil // 模拟上一条冷却已到期

	grokForbidden(svc, account, "grok-4.5")
	require.Equal(t, 120, grokBackoffCooldownSeconds(t, account, "grok-4.5"))
}

func TestGrokForbiddenAndServerErrorStreaksAreIndependent(t *testing.T) {
	svc, _, account := newGrokForbiddenTestService(9303, "grok-4.5")
	ctx := grokBackoffTestCtx("grok-4.5")
	serverError := func() {
		svc.handleGrokAccountUpstreamError(ctx, account, http.StatusInternalServerError, nil, nil)
	}

	grokForbidden(svc, account, "grok-4.5")
	grokForbidden(svc, account, "grok-4.5")
	account.Extra = nil
	serverError()
	require.Equal(t, 5, grokBackoffCooldownSeconds(t, account, "grok-4.5"), "403 不推高 5xx 计数")

	account.Extra = nil
	grokForbidden(svc, account, "grok-4.5")
	require.Equal(t, 1800, grokBackoffCooldownSeconds(t, account, "grok-4.5"), "5xx 不打断 403 阶梯")

	account.Extra = nil
	serverError()
	require.Equal(t, 10, grokBackoffCooldownSeconds(t, account, "grok-4.5"))
}

func TestGrokForbiddenModelsAreIndependent(t *testing.T) {
	svc, _, account := newGrokForbiddenTestService(9304, "grok-4.5", "grok-4.3")
	grokForbidden(svc, account, "grok-4.5")
	grokForbidden(svc, account, "grok-4.5")
	grokForbidden(svc, account, "grok-4.3")

	require.Equal(t, 300, grokBackoffCooldownSeconds(t, account, "grok-4.5"))
	require.Equal(t, 120, grokBackoffCooldownSeconds(t, account, "grok-4.3"))
}

func TestGrokForbiddenStillFailsOverWithoutSameAccountRetry(t *testing.T) {
	svc := &OpenAIGatewayService{}
	require.True(t, svc.shouldFailoverGrokUpstreamError(http.StatusForbidden, grokForbiddenBody))
	account := &Account{ID: 9305, Platform: PlatformGrok, Type: AccountTypeOAuth}
	require.False(t, grokRetryableOnSameAccount(account, http.StatusForbidden, grokForbiddenBody))
}

// ── 优先级不变 ──────────────────────────────────────────────────────────────

func TestGrokForbiddenConfiguredRuleStillWins(t *testing.T) {
	svc, repo, account := newGrokForbiddenTestService(9306, "grok-4.5")
	account.Credentials = map[string]any{
		"temp_unschedulable_enabled": true,
		"temp_unschedulable_rules": []any{map[string]any{
			"error_code":       float64(http.StatusForbidden),
			"keywords":         []any{"subscription"},
			"duration_minutes": float64(7),
		}},
	}
	before := time.Now()

	grokForbidden(svc, account, "grok-4.5")

	require.Equal(t, 1, repo.tempUnschedCalls)
	require.Equal(t, "grok configured forbidden rule", repo.lastTempUnschedReason)
	require.WithinDuration(t, before.Add(7*time.Minute), repo.lastTempUnschedUntil, 2*time.Second)
	require.Nil(t, account.modelRateLimitEntry("grok-4.5"), "命中规则时不落模型冷却")
}

func TestGrokForbiddenContentRefusalUntouched(t *testing.T) {
	svc, repo, account := newGrokForbiddenTestService(9307, "grok-4.5")
	body := []byte(`{"code":"permission-denied","error":"Content violates usage guidelines. "}`)

	svc.handleGrokAccountUpstreamError(grokBackoffTestCtx("grok-4.5"), account, http.StatusForbidden, nil, body)

	require.Zero(t, repo.tempUnschedCalls)
	require.Zero(t, repo.rateLimitedCalls)
	require.Nil(t, account.modelRateLimitEntry("grok-4.5"))
	require.False(t, svc.isOpenAIAccountRuntimeBlocked(account))
}

func TestGrokForbiddenSpendingLimitUntouched(t *testing.T) {
	svc, repo, account := newGrokForbiddenTestService(9308, "grok-4.5")
	body := []byte(`{"code":"personal-team-blocked:spending-limit","error":"You have run out of credits"}`)

	svc.handleGrokAccountUpstreamError(grokBackoffTestCtx("grok-4.5"), account, http.StatusForbidden, nil, body)

	require.Equal(t, 1, repo.tempUnschedCalls)
	require.NotEqual(t, "grok access or entitlement denied", repo.lastTempUnschedReason)
	require.Nil(t, account.modelRateLimitEntry("grok-4.5"))
}

// ── 网关：无模型 → 整号停调，账号维度阶梯 ──────────────────────────────────

func TestGrokForbiddenWithoutModelUsesAccountLadder(t *testing.T) {
	svc, repo, account := newGrokForbiddenTestService(9309)
	for i, want := range grokForbiddenLadderSeconds {
		before := time.Now()
		svc.handleGrokAccountUpstreamError(context.Background(), account, http.StatusForbidden, nil, grokForbiddenBody)
		require.Equal(t, i+1, repo.tempUnschedCalls)
		require.Equal(t, "grok access or entitlement denied", repo.lastTempUnschedReason)
		require.WithinDuration(t, before.Add(time.Duration(want)*time.Second), repo.lastTempUnschedUntil, 2*time.Second, "第 %d 次", i+1)
	}
	require.Zero(t, repo.rateLimitedCalls)

	svc.ReportOpenAIAccountScheduleResult(account.ID, "grok-4.5", true, nil)
	account.TempUnschedulableUntil = nil // 模拟上一次停调已到期
	before := time.Now()
	svc.handleGrokAccountUpstreamError(context.Background(), account, http.StatusForbidden, nil, grokForbiddenBody)
	require.WithinDuration(t, before.Add(2*time.Minute), repo.lastTempUnschedUntil, 2*time.Second, "任一模型成功即清零账号维度计数")
}

// ── 后台测试探测：有模型时与网关对齐 ────────────────────────────────────────

func TestObserveGrokTestResponseForbiddenWithModelUsesLadder(t *testing.T) {
	account := &Account{ID: 9310, Platform: PlatformGrok, Type: AccountTypeOAuth}
	resetGrokModelFailureStreak(account.ID, "grok-4.5")
	t.Cleanup(func() { resetGrokModelFailureStreak(account.ID, "grok-4.5") })
	repo := &grokQuotaAccountRepo{mockAccountRepoForPlatform: &mockAccountRepoForPlatform{
		accountsByID: map[int64]*Account{account.ID: account},
	}}
	svc := &AccountTestService{accountRepo: repo}
	ctx := withGrokTeamRateLimitModel(context.Background(), "grok-4.5")
	probe := func() {
		svc.observeGrokTestResponse(ctx, account, &http.Response{
			StatusCode: http.StatusForbidden,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(string(grokForbiddenBody))),
		})
	}

	probe()
	require.Equal(t, 120, grokBackoffCooldownSeconds(t, account, "grok-4.5"))
	probe()
	require.Equal(t, 300, grokBackoffCooldownSeconds(t, account, "grok-4.5"))
	require.Zero(t, repo.tempUnschedCalls, "有模型时探测也不整号停调 30 分钟")
}
