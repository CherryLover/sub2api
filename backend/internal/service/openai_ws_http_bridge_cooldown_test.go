//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// ============================================================================
// WS HTTP bridge 多轮冷却 scope 回归
// ----------------------------------------------------------------------------
// 连接首轮模型 A 已进入路由轨迹并被绑定；第二轮客户端换成模型 B 被限流，
// 冷却必须落在 B 上，A 照常可调度。HTTP 错误状态与 SSE error 事件两条路径都覆盖。
// ============================================================================

func TestProxyOpenAIWSHTTPBridgeTurn_PerTurnModelOwnsCooldownScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name string
		resp func() *http.Response
	}{
		{"http_429", func() *http.Response {
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"limited"}}`)),
			}
		}},
		{"sse_error_event", func() *http.Response {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body: io.NopCloser(strings.NewReader(
					"data: {\"type\":\"error\",\"error\":{\"type\":\"rate_limit_error\",\"code\":\"rate_limit_exceeded\",\"message\":\"limited\"}}\n\n",
				)),
			}
		}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			rl, repo := newModelCooldownTestService()
			svc := &OpenAIGatewayService{
				cfg:              &config.Config{},
				httpUpstream:     &httpUpstreamRecorder{resp: tt.resp()},
				rateLimitService: rl,
			}
			account := &Account{ID: 9806, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)

			trace := NewRoutingTrace(RoutingTraceMeta{RequestID: "ws-bridge", Model: "gpt-turn-a"})
			ctx := WithRoutingTrace(context.Background(), trace)
			ctx = bindModelCooldownRequest(ctx, c, "gpt-turn-a")

			payload := []byte(`{"type":"response.create","model":"gpt-turn-b","input":"hi"}`)
			_, err := svc.proxyOpenAIWSHTTPBridgeTurn(
				ctx, c, account, "sk-test", payload, len(payload),
				"gpt-turn-b", "", "", "", "", 2, func([]byte) error { return nil },
			)
			require.Error(t, err)

			require.NotEmpty(t, repo.cooldowns)
			for _, cd := range repo.cooldowns {
				require.Equal(t, "gpt-turn-b", cd.Scope)
			}
			require.True(t, account.IsSchedulableForModelWithContext(context.Background(), "gpt-turn-a"))
			require.False(t, account.IsSchedulableForModelWithContext(context.Background(), "gpt-turn-b"))
		})
	}
}
