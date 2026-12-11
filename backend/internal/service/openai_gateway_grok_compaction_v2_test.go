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
	"github.com/tidwall/gjson"
)

// ----------------------------------------------------------------------------
// 测试夹具
// ----------------------------------------------------------------------------

const grokCompactionV2RequestBody = `{
	"model":"grok","stream":true,"prompt_cache_key":"codex-session",
	"tools":[{"type":"function","name":"shell","parameters":{"type":"object"}}],
	"input":[
		{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]},
		{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]},
		{"type":"compaction_trigger"}
	]
}`

const grokCompactionV2UpstreamResponse = `{
	"id":"resp_grok_v2","object":"response","status":"completed","model":"grok-4.5",
	"output":[
		{"id":"rs_1","type":"reasoning","summary":[],"encrypted_content":"grok-encrypted-state"},
		{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"<summary>s</summary>"}]}
	],
	"usage":{"input_tokens":10,"output_tokens":4,"total_tokens":14}
}`

type grokSSEEvent struct {
	name string
	data gjson.Result
}

func parseGrokSSEEvents(t *testing.T, raw string) []grokSSEEvent {
	t.Helper()
	var events []grokSSEEvent
	for _, block := range strings.Split(strings.TrimSpace(raw), "\n\n") {
		var event grokSSEEvent
		for _, line := range strings.Split(block, "\n") {
			switch {
			case strings.HasPrefix(line, "event: "):
				event.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				payload := strings.TrimPrefix(line, "data: ")
				require.True(t, gjson.Valid(payload), "SSE data 必须是单行合法 JSON: %s", payload)
				event.data = gjson.Parse(payload)
			}
		}
		require.NotEmpty(t, event.name)
		require.Equal(t, event.name, event.data.Get("type").String())
		events = append(events, event)
	}
	return events
}

func grokSSEEventNames(events []grokSSEEvent) []string {
	names := make([]string, 0, len(events))
	for _, event := range events {
		names = append(names, event.name)
	}
	return names
}

func newGrokCompactionV2APIKeyAccount() *Account {
	return &Account{
		ID:          9301,
		Name:        "grok-api-key",
		Platform:    PlatformGrok,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{"api_key": "xai-test-key", "base_url": "https://api.x.ai/v1"},
	}
}

// ----------------------------------------------------------------------------
// 识别与请求体转换
// ----------------------------------------------------------------------------

func TestIsGrokRemoteCompactionV2Request(t *testing.T) {
	body := []byte(grokCompactionV2RequestBody)
	require.True(t, isGrokRemoteCompactionV2Request(body, true))
	require.False(t, isGrokRemoteCompactionV2Request(body, false), "非流式走 legacy /compact 提升")
	require.False(t, isGrokRemoteCompactionV2Request([]byte(`{"stream":true,"input":[{"type":"message","role":"user","content":"hi"}]}`), true))
}

func TestStripGrokCompactionTriggerItems(t *testing.T) {
	out, err := stripGrokCompactionTriggerItems([]byte(grokCompactionV2RequestBody))
	require.NoError(t, err)
	items := gjson.GetBytes(out, "input").Array()
	require.Len(t, items, 2)
	require.Equal(t, "hello", items[0].Get("content.0.text").String())
	require.Equal(t, "assistant", items[1].Get("role").String())
	require.NotContains(t, string(out), "compaction_trigger")

	plain := []byte(`{"input":[{"type":"message","role":"user","content":"hi"}]}`)
	same, err := stripGrokCompactionTriggerItems(plain)
	require.NoError(t, err)
	require.Equal(t, plain, same)
}

func TestPatchGrokResponsesBodyNeverForwardsCompactionTrigger(t *testing.T) {
	body := []byte(`{"model":"grok","input":[
		{"id":"cmp_1","type":"compaction","encrypted_content":"grok-encrypted-state"},
		{"type":"message","role":"user","content":[{"type":"input_text","text":"go"}]},
		{"type":"compaction_trigger"}
	]}`)

	patched, err := patchGrokResponsesBody(body, "grok-4.5")

	require.NoError(t, err)
	require.NotContains(t, string(patched), "compaction_trigger")
	// 既有行为：上一轮 compaction item 仍还原为 Grok reasoning 回放。
	require.Equal(t, "reasoning", gjson.GetBytes(patched, "input.0.type").String())
	require.Equal(t, "grok-encrypted-state", gjson.GetBytes(patched, "input.0.encrypted_content").String())
	require.Equal(t, "go", gjson.GetBytes(patched, "input.1.content.0.text").String())
}

func TestGrokCompactionV2MarkerSkipsCacheIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c := newGrokCacheTestContext(9302)
	body := []byte(grokCompactionV2RequestBody)
	require.NotEmpty(t, resolveGrokCacheIdentity(c, body, "", "grok-4.5"))

	restore := beginGrokRemoteCompactionV2(c)
	require.Empty(t, resolveGrokCacheIdentity(c, body, "", "grok-4.5"))
	restore()
	require.False(t, isGrokRemoteCompactionV2(c))
	require.False(t, openAICompactClientWantsStream(c))
}

// ----------------------------------------------------------------------------
// SSE 输出
// ----------------------------------------------------------------------------

func TestBuildGrokRemoteCompactionV2SSEPayloadEventOrder(t *testing.T) {
	compacted, err := convertGrokResponseToOpenAICompact([]byte(grokCompactionV2UpstreamResponse))
	require.NoError(t, err)

	payload, ok := buildGrokRemoteCompactionV2SSEPayload(compacted)

	require.True(t, ok)
	require.True(t, bytes.HasSuffix(payload, []byte("\n\n")))
	events := parseGrokSSEEvents(t, string(payload))
	require.Equal(t, []string{
		"response.created", "response.output_item.added", "response.output_item.done", "response.completed",
	}, grokSSEEventNames(events))
	require.Equal(t, "in_progress", events[0].data.Get("response.status").String())
	require.Empty(t, events[0].data.Get("response.output").Array())
	require.Equal(t, "compaction", events[1].data.Get("item.type").String())
	require.Equal(t, int64(0), events[2].data.Get("output_index").Int())
	output := events[3].data.Get("response.output").Array()
	require.Len(t, output, 1)
	require.Equal(t, "compaction", output[0].Get("type").String())
	require.Equal(t, "grok-encrypted-state", output[0].Get("encrypted_content").String())
	require.Equal(t, events[0].data.Get("response.id").String(), events[3].data.Get("response.id").String())
	require.Equal(t, int64(14), events[3].data.Get("response.usage.total_tokens").Int())
}

func TestBuildGrokRemoteCompactionV2SSEPayloadGeneratesSharedID(t *testing.T) {
	payload, ok := buildGrokRemoteCompactionV2SSEPayload([]byte(`{"output":[{"type":"compaction","encrypted_content":"x"}]}`))

	require.True(t, ok)
	events := parseGrokSSEEvents(t, string(payload))
	id := events[0].data.Get("response.id").String()
	require.True(t, strings.HasPrefix(id, "resp_"))
	require.Equal(t, id, events[len(events)-1].data.Get("response.id").String())
}

func TestBuildOpenAICompactSSEPayloadForRequestKeepsLegacyShapeWithoutGrokMarker(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	response := []byte(`{"id":"resp_1","output":[{"type":"compaction","encrypted_content":"x"}]}`)

	got, ok := buildOpenAICompactSSEPayloadForRequest(c, response)
	want, wantOK := buildOpenAICompactSSEPayload(response)

	require.True(t, ok)
	require.True(t, wantOK)
	require.Equal(t, want, got)
	require.NotContains(t, string(got), "response.created")
}

// ----------------------------------------------------------------------------
// 端到端：Grok v2 压缩回合
// ----------------------------------------------------------------------------

func TestForwardGrokResponsesRemoteCompactionV2StreamsSingleCompactionItem(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	body := []byte(grokCompactionV2RequestBody)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
	c.Request.Header.Set("x-codex-beta-features", "remote_compaction_v2")
	c.Set("api_key", &APIKey{ID: 9303})
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(grokCompactionV2UpstreamResponse)),
	}}
	svc := &OpenAIGatewayService{httpUpstream: upstream}

	result, err := svc.forwardGrokResponses(context.Background(), c, newGrokCompactionV2APIKeyAccount(), body, "grok", true, time.Now())

	require.NoError(t, err)
	// 上游：剥 trigger、unary、末尾追加摘要提示、关闭工具与缓存身份。
	sent := upstream.lastBody
	require.NotContains(t, string(sent), "compaction_trigger")
	require.False(t, gjson.GetBytes(sent, "stream").Bool())
	require.Equal(t, "reasoning.encrypted_content", gjson.GetBytes(sent, "include.0").String())
	require.Equal(t, "none", gjson.GetBytes(sent, "tool_choice").String())
	require.False(t, gjson.GetBytes(sent, "prompt_cache_key").Exists())
	items := gjson.GetBytes(sent, "input").Array()
	require.Len(t, items, 3)
	require.Contains(t, items[2].Get("content.0.text").String(), "1. Primary Request and Intent")

	// 下游：完整 v2 SSE 序列，恰好一个 compaction item，并正常终止。
	require.Contains(t, recorder.Header().Get("Content-Type"), "text/event-stream")
	events := parseGrokSSEEvents(t, recorder.Body.String())
	require.Equal(t, []string{
		"response.created", "response.output_item.added", "response.output_item.done", "response.completed",
	}, grokSSEEventNames(events))
	output := events[3].data.Get("response.output").Array()
	require.Len(t, output, 1)
	require.Equal(t, "compaction", output[0].Get("type").String())
	require.Equal(t, "grok-encrypted-state", output[0].Get("encrypted_content").String())

	// 计费：用量照常记录，客户端视角仍是流式请求。
	require.NotNil(t, result)
	require.Equal(t, "resp_grok_v2", result.ResponseID)
	require.Equal(t, 10, result.Usage.InputTokens)
	require.Equal(t, 4, result.Usage.OutputTokens)
	require.True(t, result.Stream)

	// 标记在转发结束后复位，failover 不会污染下一个账号。
	require.False(t, isGrokRemoteCompactionV2(c))
	require.False(t, openAICompactClientWantsStream(c))
}

// ----------------------------------------------------------------------------
// 回归：OpenAI 原生 v2 原样透传
// ----------------------------------------------------------------------------

func TestOpenAIRemoteCompactionV2UnaffectedByGrokAdapter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstreamSSE := "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"compaction\",\"encrypted_content\":\"summary\"}}\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":2}}}\n\n" +
		"data: [DONE]\n\n"
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(upstreamSSE)),
	}}
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = false
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
	account := &Account{
		ID: 9304, Name: "openai-apikey", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://example.com/v1"},
		Extra:       map[string]any{"use_responses_api": true},
		Status:      StatusActive, Schedulable: true,
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
	body := []byte(`{"model":"gpt-5.4","stream":true,"input":[{"type":"message","role":"user","content":"hello"},{"type":"compaction_trigger"}]}`)

	_, err := svc.Forward(context.Background(), c, account, body)

	require.NoError(t, err)
	require.True(t, gjson.GetBytes(upstream.lastBody, "stream").Bool())
	require.Equal(t, "compaction_trigger", gjson.GetBytes(upstream.lastBody, "input.#(type==\"compaction_trigger\").type").String())
	require.NotContains(t, string(upstream.lastBody), "Primary Request and Intent")
	require.Contains(t, rec.Body.String(), `"encrypted_content":"summary"`)
	require.NotContains(t, rec.Body.String(), "response.output_item.added")
	require.False(t, isGrokRemoteCompactionV2(c))
}
