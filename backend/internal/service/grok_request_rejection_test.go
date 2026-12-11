//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 线上 2026-12：Codex 远程压缩 v2 的 compaction_trigger 被 xAI 以 422 拒绝。
const grokCompactionTrigger422Body = `{"error":"Failed to deserialize the JSON body into the target type: input[14]: unknown item type \"compaction_trigger\"; expected one of message, reasoning at line 1 column 4096"}`

type grokRejectionFixture struct {
	recorder *httptest.ResponseRecorder
	ctx      *gin.Context
	account  *Account
	repo     *grokQuotaAccountRepo
	upstream *httpUpstreamRecorder
	svc      *OpenAIGatewayService
}

func newGrokRejectionFixture(t *testing.T, accountID int64, stream bool, resp *http.Response) *grokRejectionFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	body := `{"model":"grok","input":[{"type":"message","role":"user","content":"hi"}],"stream":false}`
	if stream {
		body = strings.Replace(body, `"stream":false`, `"stream":true`, 1)
	}
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader([]byte(body)))
	account := &Account{
		ID: accountID, Name: "grok-api-key", Platform: PlatformGrok, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: map[string]any{"api_key": "token", "base_url": "https://api.x.ai/v1"},
	}
	repo := &grokQuotaAccountRepo{}
	upstream := &httpUpstreamRecorder{responses: []*http.Response{resp}}
	svc := &OpenAIGatewayService{httpUpstream: upstream, accountRepo: repo}
	return &grokRejectionFixture{recorder: recorder, ctx: c, account: account, repo: repo, upstream: upstream, svc: svc}
}

func grokJSONResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}, "Xai-Request-Id": []string{"xai-req-1"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func (f *grokRejectionFixture) forward(t *testing.T, stream bool) *UpstreamFailoverError {
	t.Helper()
	body, _ := io.ReadAll(f.ctx.Request.Body)
	f.ctx.Request.Body = io.NopCloser(bytes.NewReader(body))
	result, err := f.svc.forwardGrokResponses(context.Background(), f.ctx, f.account, body, "grok", stream, time.Now())
	require.Nil(t, result)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	return failoverErr
}

func (f *grokRejectionFixture) requireNoAccountStateChange(t *testing.T) {
	t.Helper()
	require.Zero(t, f.repo.rateLimitedCalls, "不得写模型冷却")
	require.Zero(t, f.repo.tempUnschedCalls, "不得临时停调")
	require.False(t, f.svc.isOpenAIAccountRuntimeBlocked(f.account), "不得运行时屏蔽账号")
	require.Empty(t, peekGrokModelQuotaBlocks(f.account.ID, time.Now()), "不得写单模型软封锁")
}

func (f *grokRejectionFixture) upstreamEvents(t *testing.T) []*OpsUpstreamErrorEvent {
	t.Helper()
	raw, ok := f.ctx.Get(OpsUpstreamErrorsKey)
	require.True(t, ok)
	events, ok := raw.([]*OpsUpstreamErrorEvent)
	require.True(t, ok)
	return events
}

func requireTerminalRequestRejection(t *testing.T, failoverErr *UpstreamFailoverError, status int) {
	t.Helper()
	require.True(t, failoverErr.IsUpstreamRequestRejected())
	require.False(t, failoverErr.ShouldRetryNextAccount(), "不得换号")
	require.False(t, failoverErr.AllowsSameAccountRetry(), "不得同账号重试")
	require.False(t, failoverErr.ShouldReportAccountScheduleFailure(), "不得计入账号调度失败")
	require.Equal(t, status, failoverErr.StatusCode)
	require.Equal(t, status, failoverErr.ClientStatusCode)
}

func TestForwardGrokResponses422SchemaRejectionIsTerminal(t *testing.T) {
	f := newGrokRejectionFixture(t, 47101, false, grokJSONResponse(http.StatusUnprocessableEntity, grokCompactionTrigger422Body))

	failoverErr := f.forward(t, false)

	requireTerminalRequestRejection(t, failoverErr, http.StatusUnprocessableEntity)
	require.Contains(t, failoverErr.ClientMessage, `unknown item type "compaction_trigger"`)
	require.Len(t, f.upstream.requests, 1, "确定性拒绝只打一次上游")
	f.requireNoAccountStateChange(t)
	require.Zero(t, f.recorder.Body.Len(), "响应由 handler 按流式状态渲染")

	events := f.upstreamEvents(t)
	require.Len(t, events, 1, "每次上游尝试只记一条")
	require.Equal(t, http.StatusUnprocessableEntity, events[0].UpstreamStatusCode)
	require.Equal(t, "http_error", events[0].Kind)
	require.Contains(t, events[0].Message, "compaction_trigger")
	require.Equal(t, http.StatusUnprocessableEntity, f.ctx.GetInt(OpsUpstreamStatusCodeKey))
}

func TestForwardGrokResponses400ValidationRejectionIsTerminalWhenStreaming(t *testing.T) {
	body := `{"code":"Client specified an invalid argument","error":"tools[0].function.parameters: expected object"}`
	f := newGrokRejectionFixture(t, 47102, true, grokJSONResponse(http.StatusBadRequest, body))

	failoverErr := f.forward(t, true)

	requireTerminalRequestRejection(t, failoverErr, http.StatusBadRequest)
	require.Equal(t, "tools[0].function.parameters: expected object", failoverErr.ClientMessage)
	require.Equal(t, "Client specified an invalid argument", failoverErr.UpstreamRequestRejectionCode())
	require.Len(t, f.upstream.requests, 1)
	f.requireNoAccountStateChange(t)
	require.Len(t, f.upstreamEvents(t), 1)
}

func TestGrokRequestRejectionMessageIsTruncatedAndSanitized(t *testing.T) {
	long := strings.Repeat("x", 3000)
	msg := grokRequestRejectionMessage([]byte(`{"error":"bad https://h/p?key=SECRET1 ` + long + `"}`))
	require.LessOrEqual(t, len(msg), grokRequestRejectionMessageLimit)
	require.NotContains(t, msg, "SECRET1")

	require.Equal(t, openAIUpstreamClientErrorFallbackMessage, grokRequestRejectionMessage([]byte(`{}`)))
	require.Equal(t, "nested", grokRequestRejectionMessage([]byte(`{"error":{"message":"nested"}}`)))
}

func TestIsGrokRequestRejectionKeepsSpecialCases(t *testing.T) {
	plain := &Account{ID: 47103, Platform: PlatformGrok, Type: AccountTypeAPIKey}
	tests := []struct {
		name    string
		account *Account
		status  int
		body    string
	}{
		{"encrypted content recovery", plain, http.StatusBadRequest, `{"code":"invalid-argument","error":"Could not decrypt the provided encrypted_content."}`},
		{"compaction blob compatibility", plain, http.StatusUnprocessableEntity, `{"code":"invalid_compaction","error":"could not decode the compaction blob"}`},
		{"incorrect api key", plain, http.StatusBadRequest, `{"code":"Client specified an invalid argument","error":"Incorrect API key provided: xa***"}`},
		{"spending limit", plain, http.StatusBadRequest, `{"code":"personal-team-blocked:spending-limit","error":"blocked"}`},
		{"free usage exhausted", plain, http.StatusBadRequest, `{"error":"You've used all the included free usage for this model"}`},
		{"model capacity", plain, http.StatusBadRequest, `{"error":"model is at capacity"}`},
		{"organization disabled", plain, http.StatusBadRequest, `{"error":{"message":"organization has been disabled"}}`},
		{"rate limit status", plain, http.StatusTooManyRequests, `{"error":"slow down"}`},
		{"server error status", plain, http.StatusInternalServerError, `{"error":"unknown item type"}`},
		{"forbidden status", plain, http.StatusForbidden, `{"error":"unknown item type"}`},
		{"admin temp-unschedulable rule", &Account{
			ID: 47104, Platform: PlatformGrok, Type: AccountTypeAPIKey,
			Credentials: map[string]any{
				"temp_unschedulable_enabled": true,
				"temp_unschedulable_rules": []any{map[string]any{
					"error_code": float64(http.StatusUnprocessableEntity), "keywords": []any{"deserialize"}, "duration_minutes": float64(5),
				}},
			},
		}, http.StatusUnprocessableEntity, grokCompactionTrigger422Body},
		{"custom error codes exclude status", &Account{
			ID: 47105, Platform: PlatformGrok, Type: AccountTypeAPIKey,
			Credentials: map[string]any{
				"custom_error_codes_enabled": true,
				"custom_error_codes":         []any{float64(http.StatusTooManyRequests)},
			},
		}, http.StatusUnprocessableEntity, grokCompactionTrigger422Body},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.False(t, isGrokRequestRejection(tt.account, tt.status, []byte(tt.body)))
		})
	}
	require.True(t, isGrokRequestRejection(plain, http.StatusUnprocessableEntity, []byte(grokCompactionTrigger422Body)))
}

func TestForwardGrokResponsesTransientErrorsStillFailOver(t *testing.T) {
	tests := []struct {
		name   string
		status int
		header http.Header
	}{
		{"503", http.StatusServiceUnavailable, http.Header{}},
		{"429", http.StatusTooManyRequests, http.Header{"Retry-After": []string{"30"}}},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := grokJSONResponse(tt.status, `{"error":{"message":"temporary"}}`)
			for key, values := range tt.header {
				resp.Header[key] = values
			}
			f := newGrokRejectionFixture(t, int64(47110+i), false, resp)

			failoverErr := f.forward(t, false)

			require.False(t, failoverErr.IsUpstreamRequestRejected())
			require.True(t, failoverErr.ShouldRetryNextAccount())
			require.Equal(t, tt.status, failoverErr.StatusCode)
		})
	}
}
