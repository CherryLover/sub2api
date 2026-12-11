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

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// ----------------------------------------------------------------------------
// 测试夹具：慢上游 + 毫秒级心跳
// ----------------------------------------------------------------------------

const grokCompactionV2SlowUpstreamDelay = 120 * time.Millisecond

// slowGrokUpstream 在返回响应前阻塞，模拟 xAI unary 摘要的长时间静默。
type slowGrokUpstream struct {
	*httpUpstreamRecorder
	delay time.Duration
}

func (u *slowGrokUpstream) Do(req *http.Request, proxyURL string, accountID int64, accountConcurrency int) (*http.Response, error) {
	time.Sleep(u.delay)
	return u.httpUpstreamRecorder.Do(req, proxyURL, accountID, accountConcurrency)
}

type grokCompactionV2KeepaliveFixture struct {
	recorder *httptest.ResponseRecorder
	ctx      *gin.Context
	svc      *OpenAIGatewayService
	body     []byte
}

// newGrokCompactionV2KeepaliveFixture 把心跳单位缩到毫秒：10ms 一拍，慢上游 120ms。
func newGrokCompactionV2KeepaliveFixture(t *testing.T, status int, upstreamBody string) *grokCompactionV2KeepaliveFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	prevUnit := grokCompactionV2KeepaliveUnit
	grokCompactionV2KeepaliveUnit = time.Millisecond
	t.Cleanup(func() { grokCompactionV2KeepaliveUnit = prevUnit })

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	body := []byte(grokCompactionV2RequestBody)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
	c.Set("api_key", &APIKey{ID: 9311})
	cfg := &config.Config{}
	cfg.Gateway.StreamKeepaliveInterval = 10
	upstream := &slowGrokUpstream{delay: grokCompactionV2SlowUpstreamDelay, httpUpstreamRecorder: &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(upstreamBody)),
	}}}
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, accountRepo: &grokQuotaAccountRepo{}}
	return &grokCompactionV2KeepaliveFixture{recorder: recorder, ctx: c, svc: svc, body: body}
}

func (f *grokCompactionV2KeepaliveFixture) forward() (*OpenAIForwardResult, error) {
	return f.svc.forwardGrokResponses(context.Background(), f.ctx, newGrokCompactionV2APIKeyAccount(), f.body, "grok", true, time.Now())
}

// requireKeepaliveStopped 断言返回后心跳 goroutine 不再写入。
func (f *grokCompactionV2KeepaliveFixture) requireKeepaliveStopped(t *testing.T) {
	t.Helper()
	size := f.recorder.Body.Len()
	waitForKeepaliveBeats()
	require.Equal(t, size, f.recorder.Body.Len(), "返回后心跳必须已停止")
}

// ----------------------------------------------------------------------------
// 成功路径：等待期间心跳，最终完整 v2 事件序列
// ----------------------------------------------------------------------------

func TestGrokCompactionV2KeepaliveDuringSlowUpstream(t *testing.T) {
	f := newGrokCompactionV2KeepaliveFixture(t, http.StatusOK, grokCompactionV2UpstreamResponse)

	result, err := f.forward()

	require.NoError(t, err)
	require.NotNil(t, result)
	f.requireKeepaliveStopped(t)
	raw := f.recorder.Body.String()
	require.Equal(t, http.StatusOK, f.recorder.Code)
	require.Contains(t, f.recorder.Header().Get("Content-Type"), "text/event-stream")
	require.Contains(t, raw, ": keepalive\n\n")
	require.Less(t, strings.Index(raw, ": keepalive"), strings.Index(raw, "event: response.created"),
		"心跳必须先于语义事件写出")
	// 语义事件之后不得再有心跳交错。
	require.NotContains(t, raw[strings.Index(raw, "event: response.created"):], ": keepalive")

	events := parseGrokSSEEvents(t, stripKeepaliveComments(raw))
	require.Equal(t, []string{
		"response.created", "response.output_item.added", "response.output_item.done", "response.completed",
	}, grokSSEEventNames(events))
	require.Equal(t, "compaction", events[3].data.Get("response.output.0.type").String())
	require.False(t, openAICompactClientWantsStream(f.ctx))
}

func TestGrokCompactionV2KeepaliveDisabledKeepsPlainBridge(t *testing.T) {
	f := newGrokCompactionV2KeepaliveFixture(t, http.StatusOK, grokCompactionV2UpstreamResponse)
	f.svc.cfg.Gateway.StreamKeepaliveInterval = 0

	_, err := f.forward()

	require.NoError(t, err)
	require.NotContains(t, f.recorder.Body.String(), ": keepalive")
	events := parseGrokSSEEvents(t, f.recorder.Body.String())
	require.Equal(t, "response.created", events[0].name)
}

// ----------------------------------------------------------------------------
// 失败路径：心跳已提交 200 后的上游错误
// ----------------------------------------------------------------------------

func TestGrokCompactionV2KeepaliveCommittedErrorEndsWithResponseFailed(t *testing.T) {
	upstreamBody := `{"error":{"code":"content_policy_violation","message":"summary refused upstream"}}`
	f := newGrokCompactionV2KeepaliveFixture(t, http.StatusForbidden, upstreamBody)

	result, err := f.forward()

	require.Nil(t, result)
	require.Error(t, err)
	require.True(t, strings.HasPrefix(err.Error(), "upstream response failed:"), "handler 不应再追加兜底终止事件")
	f.requireKeepaliveStopped(t)
	raw := f.recorder.Body.String()
	require.Equal(t, http.StatusOK, f.recorder.Code)
	require.Contains(t, raw, ": keepalive\n\n")
	require.NotContains(t, raw, `{"error"`, "JSON 错误体不得与 SSE 流交错")

	events := parseGrokSSEEvents(t, stripKeepaliveComments(raw))
	require.Equal(t, []string{"response.failed"}, grokSSEEventNames(events))
	require.Equal(t, "failed", events[0].data.Get("response.status").String())
	require.Contains(t, events[0].data.Get("response.error.message").String(), "summary refused upstream")
}

func TestGrokCompactionV2KeepaliveCommittedFailoverLeavesTerminalToHandler(t *testing.T) {
	f := newGrokCompactionV2KeepaliveFixture(t, http.StatusBadGateway, `{"error":{"message":"bad gateway"}}`)

	_, err := f.forward()

	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	f.requireKeepaliveStopped(t)
	// 仅心跳字节：failover 判定扣除后视为"未写出"，handler 可换号或写 response.failed。
	require.Empty(t, strings.TrimSpace(stripKeepaliveComments(f.recorder.Body.String())))
	require.Equal(t, -1, OpenAICompactKeepaliveAdjustedWrittenSize(f.ctx))
	require.True(t, StopOpenAICompactSSEKeepaliveCommitted(f.ctx))
}

func TestGrokCompactionV2KeepaliveFailoverInheritsCommittedState(t *testing.T) {
	f := newGrokCompactionV2KeepaliveFixture(t, http.StatusBadGateway, `{"error":{"message":"bad gateway"}}`)
	_, err := f.forward()
	require.Error(t, err)
	firstBytes := f.recorder.Body.Len()
	require.Positive(t, firstBytes)

	// 换号后的第二轮：新心跳继承已提交状态与心跳字节。
	restore := beginGrokRemoteCompactionV2(f.ctx)
	stop := f.svc.startGrokCompactionV2Keepalive(f.ctx)
	stop()
	restore()

	require.True(t, StopOpenAICompactSSEKeepaliveCommitted(f.ctx))
	require.Equal(t, -1, OpenAICompactKeepaliveAdjustedWrittenSize(f.ctx))
}
