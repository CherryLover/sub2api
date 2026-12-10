//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// ============================================================================
// 冷却 scope 绑定回归（复审 fix2 A–D）
// ----------------------------------------------------------------------------
//	A  Antigravity 智能重试 / 限流清会话都走共享写入器：Retry-After 生效、
//	   scope 取调度模型、单调不缩短。
//	B  handler 在转发前绑定调度模型，转发层的渠道映射模型不得改写 scope。
//	C  WS 多轮：本轮显式模型覆盖首轮绑定与路由轨迹。
//	D  诊断表 1 的冷却列按 modelCooldownScope(调度模型) 查。
// ============================================================================

func newAntigravityBindingTestAccount() *Account {
	return &Account{
		ID: 9801, Platform: PlatformAntigravity, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{
			"model_mapping": map[string]any{"custom-sonnet": "claude-sonnet-4-5"},
		},
	}
}

// ── A ─────────────────────────────────────────────────────────────────────

func TestAntigravityCooldownWriter_HonorsRetryAfterAndBoundScope(t *testing.T) {
	account := newAntigravityBindingTestAccount()
	repo := &modelCooldownRecorderRepo{}
	svc := &AntigravityGatewayService{accountRepo: repo}
	ctx := bindModelCooldownRequest(context.Background(), nil, "custom-sonnet")

	before := time.Now()
	ok := svc.writeAntigravityCooldown(ctx, repo, account, antigravityCooldownWrite{
		prefix: "[t]", modelName: "body-model-name", statusCode: http.StatusTooManyRequests,
		headers: http.Header{"Retry-After": {"120"}}, fallbackWait: 30 * time.Second,
	})

	require.True(t, ok)
	require.Len(t, repo.cooldowns, 1)
	got := repo.cooldowns[0]
	require.Equal(t, account.modelCooldownScope(ctx, "custom-sonnet"), got.Scope, "scope 取调度模型，而不是错误体里的模型名")
	require.Equal(t, RetryAfterSourceHeaderRetryAfter, got.RetryAfterSource)
	require.NotNil(t, got.RetryAfterSeconds)
	require.Equal(t, 120, *got.RetryAfterSeconds)
	require.WithinDuration(t, before.Add(120*time.Second), got.Until, 2*time.Second)
}

func TestAntigravityCooldownWriter_FallbackWaitWhenUpstreamSilent(t *testing.T) {
	account := newAntigravityBindingTestAccount()
	repo := &modelCooldownRecorderRepo{}
	svc := &AntigravityGatewayService{accountRepo: repo}

	before := time.Now()
	require.True(t, svc.writeAntigravityCooldown(context.Background(), repo, account, antigravityCooldownWrite{
		prefix: "[t]", modelName: "claude-sonnet-4-5", statusCode: http.StatusTooManyRequests, fallbackWait: 40 * time.Second,
	}))
	require.Len(t, repo.cooldowns, 1)
	require.Equal(t, "claude-sonnet-4-5", repo.cooldowns[0].Scope)
	require.Equal(t, RetryAfterSourceDefault, repo.cooldowns[0].RetryAfterSource)
	require.WithinDuration(t, before.Add(40*time.Second), repo.cooldowns[0].Until, 2*time.Second)
}

func TestAntigravityCooldownWriter_IsMonotonic(t *testing.T) {
	account := newAntigravityBindingTestAccount()
	longer := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	account.Extra = modelCooldownExtraForTest("claude-sonnet-4-5", longer)
	repo := &modelCooldownRecorderRepo{keptUntil: &longer}
	svc := &AntigravityGatewayService{accountRepo: repo}

	require.True(t, svc.writeAntigravityCooldown(context.Background(), repo, account, antigravityCooldownWrite{
		prefix: "[t]", modelName: "claude-sonnet-4-5", statusCode: http.StatusTooManyRequests,
		headers: http.Header{"Retry-After": {"5"}},
	}))
	// 仍会调用仓储：同一条 SQL 由单调守卫保留更长冷却，只记 model_throttle_last 事件。
	require.Empty(t, repo.cooldowns, "更短的冷却不得写库")
	require.Len(t, repo.events, 1)
	_, recorded := account.Extra[modelThrottleLastKey].(map[string]any)["claude-sonnet-4-5"]
	require.True(t, recorded, "节流事件照记")
	reset := account.modelRateLimitResetAt("claude-sonnet-4-5")
	require.NotNil(t, reset)
	require.True(t, longer.Equal(*reset), "快照保留更长的那条")

	// 快照里没有、但库里已有更长冷却（另一实例写的）：以 SQL 守卫返回值为准。
	account.Extra = nil
	repo.keptUntil = &longer
	require.True(t, svc.writeAntigravityCooldown(context.Background(), repo, account, antigravityCooldownWrite{
		prefix: "[t]", modelName: "claude-sonnet-4-5", statusCode: http.StatusTooManyRequests,
		headers: http.Header{"Retry-After": {"5"}},
	}))
	reset = account.modelRateLimitResetAt("claude-sonnet-4-5")
	require.NotNil(t, reset)
	require.True(t, longer.Equal(*reset))
}

func TestSetModelRateLimitAndClearSession_UsesSharedWriter(t *testing.T) {
	account := newAntigravityBindingTestAccount()
	repo := &modelCooldownRecorderRepo{}
	svc := &AntigravityGatewayService{accountRepo: repo}
	ctx := bindModelCooldownRequest(context.Background(), nil, "custom-sonnet")

	before := time.Now()
	svc.setModelRateLimitAndClearSession(&handleModelRateLimitParams{
		ctx: ctx, prefix: "[t]", account: account, statusCode: http.StatusTooManyRequests,
		headers: http.Header{"Retry-After": {"90"}},
	}, &antigravitySmartRetryInfo{ModelName: "some-other-upstream-model", RetryDelay: 3 * time.Second})

	require.Len(t, repo.cooldowns, 1)
	got := repo.cooldowns[0]
	require.Equal(t, account.modelCooldownScope(ctx, "custom-sonnet"), got.Scope)
	require.Equal(t, RetryAfterSourceHeaderRetryAfter, got.RetryAfterSource)
	require.WithinDuration(t, before.Add(90*time.Second), got.Until, 2*time.Second)
}

// ── B ─────────────────────────────────────────────────────────────────────

func TestBindModelCooldownRequestModel_HandlerBindingBeatsForwardMappedModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	svc, repo := newModelCooldownTestService()
	account := &Account{ID: 9802, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true}

	// handler：调度器用 client-model 选号；转发层随后按渠道映射绑定 channel-mapped。
	ctx := BindModelCooldownRequestModel(context.Background(), c, "client-model")
	ctx = bindModelCooldownRequest(ctx, c, "channel-mapped")
	svc.ApplyModelCooldown(ctx, account, "channel-mapped", UpstreamThrottle{StatusCode: http.StatusTooManyRequests})

	require.Len(t, repo.cooldowns, 1)
	require.Equal(t, "client-model", repo.cooldowns[0].Scope)
	require.Equal(t, "client-model", modelCooldownRequestModelFromGin(c))
	require.True(t, account.IsSchedulableForModelWithContext(context.Background(), "channel-mapped"))
	require.False(t, account.IsSchedulableForModelWithContext(context.Background(), "client-model"))
}

func TestBindModelCooldownRequestModel_FailoverRebindsLatestSchedulingModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx := BindModelCooldownRequestModel(context.Background(), c, "first")
	ctx = BindModelCooldownRequestModel(ctx, c, "second")
	require.Equal(t, "second", modelCooldownRequestModel(ctx, ""))
	require.Equal(t, "second", modelCooldownRequestModelFromGin(c))
	require.Equal(t, ctx, BindModelCooldownRequestModel(ctx, c, "  "), "空模型不改绑定")
}

// ── C ─────────────────────────────────────────────────────────────────────

func TestPersistOpenAIWSRateLimitSignal_PerTurnModelIsAuthoritative(t *testing.T) {
	rl, repo := newModelCooldownTestService()
	svc := &OpenAIGatewayService{rateLimitService: rl}
	account := &Account{ID: 9803, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true}

	// 连接建立时：首轮模型 A 进了路由轨迹并被绑定。
	trace := NewRoutingTrace(RoutingTraceMeta{RequestID: "ws-1", Model: "gpt-turn-a"})
	ctx := WithRoutingTrace(context.Background(), trace)
	ctx = bindModelCooldownRequest(ctx, nil, "gpt-turn-a")

	// 第二轮客户端改用模型 B，B 被限流：冷却必须落在 B 上。
	svc.persistOpenAIWSRateLimitSignal(ctx, account, "gpt-turn-b", nil, nil, "rate_limit_exceeded", "rate_limit_error", "Rate limit reached")

	require.Len(t, repo.cooldowns, 1)
	require.Equal(t, "gpt-turn-b", repo.cooldowns[0].Scope)
	require.True(t, account.IsSchedulableForModelWithContext(context.Background(), "gpt-turn-a"))
}

// ── D ─────────────────────────────────────────────────────────────────────

func TestRoutingModelCooldownAt_UsesAccountScopeOfSchedulingModel(t *testing.T) {
	at := time.Now()
	account := &Account{
		ID: 9804, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"model_mapping": map[string]any{"client-x": "gpt-5.5"}},
	}
	require.Equal(t, "gpt-5.5", account.modelCooldownScope(context.Background(), "client-x"))

	account.Extra = modelCooldownExtraForTest("gpt-5.5", at.Add(time.Minute))
	c := routingModelCooldownAt(context.Background(), account, "client-x", nil, at)
	require.NotNil(t, c, "存储条目按映射后的 scope 查")

	// 进程内模型封锁同样按 scope 记账。
	account.Extra = nil
	until := at.Add(30 * time.Second)
	blocks := []AccountSchedulingBlock{{Source: AccountSchedulingBlockModelRuntime, Model: "gpt-5.5", Until: &until}}
	c = routingModelCooldownAt(context.Background(), account, "client-x", blocks, at)
	require.NotNil(t, c)
	require.True(t, until.Equal(c.until))
}

func TestRoutingDiagnosisSnapshotModel_PrefersSchedulingModel(t *testing.T) {
	trace := NewRoutingTrace(RoutingTraceMeta{RequestID: "req-d", Model: "client-model"})
	trace.beginSelection(PlatformOpenAI)
	trace.noteSelectionModel("channel-forward-model")
	trace.finishSelection(nil, false, errors.New("no available OpenAI accounts"))
	d := trace.Diagnosis("")
	require.Equal(t, "client-model", d.Model, "对外展示的仍是请求模型")
	require.Equal(t, "channel-forward-model", d.snapshotModel())
	require.Equal(t, "channel-forward-model", newRoutingGroupIndex(d, PlatformOpenAI).model)

	bare := NewRoutingTrace(RoutingTraceMeta{RequestID: "req-d2", Model: "client-model"}).Diagnosis("x")
	if bare != nil {
		require.Equal(t, "client-model", bare.snapshotModel())
	}
}

func TestRoutingNotInPoolVerdict_ModelScopedBlockMatchesByScope(t *testing.T) {
	until := time.Now().Add(time.Minute)
	a := routingSnapshotActive(9805)
	a.Platform = PlatformGrok
	a.Credentials = map[string]any{"model_mapping": map[string]any{"client-grok": "grok-4.6"}}
	member := routingSnapshotMember(a, AccountSchedulingBlock{Source: AccountSchedulingBlockGrokModelQuota, Model: "grok-4.6", Until: &until})
	x := routingGroupIndex{model: "client-grok"}

	v := x.notInPoolVerdict(context.Background(), member, nil)
	require.Equal(t, "grok_model_quota_block", v.reason, "封锁按映射后的 scope 记账，请求模型经映射后必须命中")
	require.NotNil(t, v.recoverAt)

	// 其它模型的封锁不影响本次判定。
	x.model = "grok-other"
	v = x.notInPoolVerdict(context.Background(), member, nil)
	require.NotEqual(t, "grok_model_quota_block", v.reason)
}
