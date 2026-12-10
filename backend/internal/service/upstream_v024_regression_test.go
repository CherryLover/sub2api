//go:build unit

package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type backportFailingCooldownRepo struct {
	AccountRepository
	calls int
}

func (r *backportFailingCooldownRepo) SetTempUnschedulable(context.Context, int64, time.Time, string) error {
	r.calls++
	return fmt.Errorf("database unavailable")
}

func TestBackportTransportCooldownSurvivesDatabaseFailure(t *testing.T) {
	repo := &backportFailingCooldownRepo{}
	svc := &OpenAIGatewayService{accountRepo: repo}
	account := &Account{ID: 43, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	svc.tempUnscheduleOpenAITransportError(context.Background(), account, "proxy connection refused")
	require.Equal(t, 1, repo.calls)
	require.True(t, svc.isOpenAIAccountRequestRuntimeBlocked(account, "gpt-5.4"))
}

func TestBackportRawChatUnsupportedFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, platform := range []string{PlatformGrok, PlatformOpenAI} {
		t.Run(platform, func(t *testing.T) {
			body := []byte(`{"model":"grok-4","messages":[{"role":"user","content":"hello"}],"stream":false,"external_web_access":true,"metadata":{"external_web_access":true,"keep":"ok"}}`)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
			c.Request.Header.Set("Content-Type", "application/json")
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{"id":"chat_1","object":"chat.completion","model":"grok-4","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)),
			}}
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
			account := rawChatCompletionsTestAccount()
			account.Platform = platform
			_, err := svc.forwardAsRawChatCompletions(context.Background(), c, account, body, "")
			require.NoError(t, err)
			require.NotNil(t, upstream.lastReq)
			require.Equal(t, platform != PlatformGrok, gjson.GetBytes(upstream.lastBody, "external_web_access").Exists())
			require.Equal(t, platform != PlatformGrok, gjson.GetBytes(upstream.lastBody, "metadata.external_web_access").Exists())
			require.Equal(t, "ok", gjson.GetBytes(upstream.lastBody, "metadata.keep").String())
		})
	}
}
