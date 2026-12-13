//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestResolveGrokStreamIdleTimeout(t *testing.T) {
	require.Equal(t, 90*time.Second, resolveGrokStreamIdleTimeout(90))
	require.Equal(t, defaultGrokStreamIdleTimeout, resolveGrokStreamIdleTimeout(0))
	require.Equal(t, defaultGrokStreamIdleTimeout, resolveGrokStreamIdleTimeout(-1))
}

func TestGrokStreamIdleFailoverError(t *testing.T) {
	account := &Account{ID: 1, Platform: PlatformGrok, Type: AccountTypeOAuth}
	err := grokStreamIdleFailoverError(account, 180*time.Second)
	require.NotNil(t, err)
	require.Equal(t, 502, err.StatusCode)
	require.True(t, err.SafeToFailoverAfterWrite)
	require.True(t, err.RetryableOnSameAccount)
	require.True(t, err.RequestScopedTransient)
	require.Equal(t, 1, err.SameAccountRetryMax)
	require.Contains(t, string(err.ResponseBody), "empty_upstream")
	require.WithinDuration(t, time.Now().Add(180*time.Second), err.SameAccountRetryDeadline, 2*time.Second)
}

func TestGrokStreamIdleFailoverErrorRequiresGrokAccount(t *testing.T) {
	openAI := &Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	err := grokStreamIdleFailoverError(openAI, time.Second)
	require.False(t, err.RetryableOnSameAccount)
	require.True(t, err.RequestScopedTransient)
}

// ── Grok 流空闲超时 → (账号, 模型) 递增冷却，不整号停调 ──────────────────────

// requireGrokModelOnlyCooldown 断言只落了模型冷却：无 temp_unschedulable、账号未被运行时拉黑。
func requireGrokModelOnlyCooldown(t *testing.T, svc *OpenAIGatewayService, repo *grokQuotaAccountRepo, account *Account) {
	t.Helper()
	require.Zero(t, repo.tempUnschedCalls, "不再整号停调 2 分钟")
	require.Nil(t, account.TempUnschedulableUntil)
	require.False(t, svc.isOpenAIAccountRuntimeBlocked(account), "同账号其它模型照常可调度")
}

func TestGrokStreamIdleFirstTimeoutCoolsOnlyModelFiveSeconds(t *testing.T) {
	svc, repo, account := newGrokBackoffTestService(9301, "grok-4.5")
	before := time.Now()

	svc.handleOpenAIStreamIdleAccountState(context.Background(), account, "grok-4.5", "grok-4.5", 180*time.Second)

	requireGrokModelOnlyCooldown(t, svc, repo, account)
	require.Equal(t, 1, repo.rateLimitedCalls)
	require.WithinDuration(t, before.Add(5*time.Second), repo.lastRateLimitResetAt, 2*time.Second)
	require.Equal(t, 5, grokBackoffCooldownSeconds(t, account, "grok-4.5"))
}

func TestGrokStreamIdleSharesStreakWithServerError(t *testing.T) {
	svc, repo, account := newGrokBackoffTestService(9302, "grok-4.5")
	ctx := grokBackoffTestCtx("grok-4.5")

	svc.handleGrokAccountUpstreamError(ctx, account, http.StatusInternalServerError, nil, nil)
	require.Equal(t, 5, grokBackoffCooldownSeconds(t, account, "grok-4.5"))
	svc.handleOpenAIStreamIdleAccountState(ctx, account, "grok-4.5", "grok-4.5", time.Second)
	require.Equal(t, 10, grokBackoffCooldownSeconds(t, account, "grok-4.5"), "空闲超时接着 5xx 的计数升级")
	svc.handleGrokAccountUpstreamError(ctx, account, http.StatusBadGateway, nil, grokEmptyUpstreamBody)
	require.Equal(t, 20, grokBackoffCooldownSeconds(t, account, "grok-4.5"), "空上游接着空闲超时的计数升级")
	requireGrokModelOnlyCooldown(t, svc, repo, account)
}

func TestGrokStreamIdleModelsAreIndependent(t *testing.T) {
	svc, repo, account := newGrokBackoffTestService(9303, "grok-4.5", "grok-4.3")
	for i := 0; i < 2; i++ {
		svc.handleOpenAIStreamIdleAccountState(context.Background(), account, "grok-4.5", "grok-4.5", time.Second)
	}
	svc.handleOpenAIStreamIdleAccountState(context.Background(), account, "grok-4.3", "grok-4.3", time.Second)

	require.Equal(t, 10, grokBackoffCooldownSeconds(t, account, "grok-4.5"))
	require.Equal(t, 5, grokBackoffCooldownSeconds(t, account, "grok-4.3"))
	requireGrokModelOnlyCooldown(t, svc, repo, account)
}

func TestGrokStreamIdleWithoutModelSkipsAccountState(t *testing.T) {
	svc, repo, account := newGrokBackoffTestService(9304)

	svc.handleOpenAIStreamIdleAccountState(context.Background(), account, "", "", time.Second)

	requireGrokModelOnlyCooldown(t, svc, repo, account)
	require.Zero(t, repo.rateLimitedCalls, "拿不到模型只打日志，不写账号状态")
}

// 端到端：Grok 上游 SSE 挂起 → 开始输出前仍 failover 换号，且只冷却该模型。
func TestGrokStreamingIdleBeforeOutputFailsOverAndCoolsOnlyModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc, repo, account := newGrokBackoffTestService(9305, "grok-4.5")
	svc.cfg = &config.Config{Gateway: config.GatewayConfig{StreamDataIntervalTimeout: 1, MaxLineSize: defaultMaxLineSize}}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	resp := &http.Response{StatusCode: http.StatusOK, Body: pr, Header: http.Header{}}

	_, err := svc.handleStreamingResponse(grokBackoffTestCtx("grok-4.5"), resp, c, account, time.Now(), "grok-4.5", "grok-4.5")

	var failoverErr *UpstreamFailoverError
	require.True(t, errors.As(err, &failoverErr), "开始输出前保留 failover，got %v", err)
	require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
	requireGrokModelOnlyCooldown(t, svc, repo, account)
	require.Equal(t, 5, grokBackoffCooldownSeconds(t, account, "grok-4.5"))
}
