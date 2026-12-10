package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// ============================================================================
// 过载同账号重试端到端：冷却延迟到换号时才落下
// ----------------------------------------------------------------------------
// 若在同账号重试期间就写下 (账号, 模型) 的 5s 冷却，调度器会排除刚失败的账号，
// "同账号重试"实际落到别的账号且不计切换次数。这里的仓储把冷却真实写进账号的
// model_rate_limits，调度器会据此排除——所以重试仍命中同一账号，才证明冷却被延迟了。
// ============================================================================

// overloadCooldownRepoStub 把 SetModelCooldown 写进账号 Extra（调度器读的同一份数据）。
type overloadCooldownRepoStub struct {
	openAIWSFailoverHandlerAccountRepoStub
	mu        sync.Mutex
	cooldowns []service.ModelCooldown
}

func (s *overloadCooldownRepoStub) SetModelCooldown(_ context.Context, id int64, cooldown service.ModelCooldown) (*time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cooldowns = append(s.cooldowns, cooldown)
	for i := range s.accounts {
		if s.accounts[i].ID != id {
			continue
		}
		extra := make(map[string]any, len(s.accounts[i].Extra)+1)
		for k, v := range s.accounts[i].Extra {
			extra[k] = v
		}
		extra["model_rate_limits"] = map[string]any{cooldown.Scope: cooldown.Entry(time.Now())}
		s.accounts[i].Extra = extra
	}
	return nil, nil
}

func (s *overloadCooldownRepoStub) recorded() []service.ModelCooldown {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]service.ModelCooldown(nil), s.cooldowns...)
}

// overloadThenHealthyUpstream：账号 9930 恒定回 502 server_is_overloaded（SSE 体，retry-after 305），
// 账号 9931 正常。
type overloadThenHealthyUpstream struct {
	service.HTTPUpstream
	mu         sync.Mutex
	accountIDs []int64
}

func (u *overloadThenHealthyUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	u.accountIDs = append(u.accountIDs, accountID)
	u.mu.Unlock()
	if accountID == 9931 {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"resp_healthy","object":"response","model":"gpt-5.2","status":"completed","usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)),
		}, nil
	}
	body := "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"server_error\",\"code\":\"server_is_overloaded\",\"message\":\"Our servers are currently overloaded. Please try again later.\",\"headers\":{\"retry-after\":\"305\"}}}\n\n"
	return &http.Response{
		StatusCode: http.StatusBadGateway,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

func (u *overloadThenHealthyUpstream) calls() []int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]int64(nil), u.accountIDs...)
}

func TestOpenAIResponses_Overload502RetriesSameAccountThenSwitchesAndCoolsOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(4230)
	accounts := []service.Account{
		{
			ID: 9930, Name: "overloaded", Platform: service.PlatformOpenAI,
			Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Priority: 1,
			Credentials: map[string]any{"api_key": "sk-overloaded", "base_url": "https://api.example.test"},
			Extra:       map[string]any{"openai_passthrough": true},
		},
		{
			ID: 9931, Name: "healthy", Platform: service.PlatformOpenAI,
			Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Priority: 2,
			Credentials: map[string]any{"api_key": "sk-healthy", "base_url": "https://api.example.test"},
			Extra:       map[string]any{"openai_passthrough": true},
		},
	}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Default.RateMultiplier = 1
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Gateway.MaxAccountSwitches = 2

	accountRepo := &overloadCooldownRepoStub{openAIWSFailoverHandlerAccountRepoStub: openAIWSFailoverHandlerAccountRepoStub{accounts: accounts}}
	upstream := &overloadThenHealthyUpstream{}
	rateLimitSvc := service.NewRateLimitService(accountRepo, nil, cfg, nil, nil)
	billingCacheSvc := service.NewBillingCacheService(nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCacheSvc.Stop)
	gatewaySvc := service.NewOpenAIGatewayService(
		accountRepo, nil, nil, nil, nil, cfg, nil, nil,
		service.NewBillingService(cfg, nil),
		rateLimitSvc,
		billingCacheSvc,
		upstream,
		&service.DeferredService{},
		nil, nil, nil, nil, nil, nil,
	)
	h := NewOpenAIGatewayHandler(
		gatewaySvc,
		service.NewConcurrencyService(nil),
		billingCacheSvc,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, cfg),
		nil, nil, nil,
		cfg,
	)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/responses", strings.NewReader(`{"model":"gpt-5.2","input":"hello","stream":false}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{
		ID: 1830, GroupID: &groupID,
		User:  &service.User{ID: 1730, Status: service.StatusActive},
		Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive},
	})
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1730, Concurrency: 0})

	before := time.Now()
	h.Responses(c)
	elapsed := time.Since(before)

	// 首次 + 3 次同账号重试都落在 9930；预算用尽才切到 9931（计一次切换）。
	require.Equal(t, []int64{9930, 9930, 9930, 9930, 9931}, upstream.calls())
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "resp_healthy", gjson.GetBytes(rec.Body.Bytes(), "id").String())
	// 重试间隔是指数退避 0.5+1+2s，而不是上游 305s（或封顶 8s）——过载的等待只记录不采用。
	require.GreaterOrEqual(t, elapsed, 3*time.Second)
	require.Less(t, elapsed, 6*time.Second, "overload retries must not wait for the upstream retry-after")

	// 冷却只在换号时写一次：默认 5s，上游 305 只记录不采用。
	cooldowns := accountRepo.recorded()
	require.Len(t, cooldowns, 1)
	got := cooldowns[0]
	require.Equal(t, "gpt-5.2", got.Scope)
	require.Equal(t, "upstream_502_overloaded", got.Reason)
	require.Equal(t, 5, got.CooldownSeconds)
	require.NotNil(t, got.RetryAfterSeconds)
	require.Equal(t, 305, *got.RetryAfterSeconds)
	require.False(t, got.RetryAfterApplied)
	require.True(t, got.Until.After(time.Now()), "cooldown is counted from the switch, not from the first failure")
	require.True(t, got.Until.Before(time.Now().Add(7*time.Second)))
	require.True(t, got.Until.After(before.Add(5*time.Second)))
}
