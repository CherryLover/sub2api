package service

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ============================================================================
// Grok × Codex remote compaction v2
// ----------------------------------------------------------------------------
// Codex v2 压缩回合 = 流式 POST /responses，input 末尾带 {"type":"compaction_trigger"}，
// 期望 SSE 最终输出恰好一个 type=compaction 的 item。xAI 不认识该 trigger（422），
// 也没有原生压缩能力。这里复用 legacy /responses/compact 的 Grok 转换：
//
//	客户端 v2 (stream) ──► 剥 trigger + 摘要提示 ──► xAI unary /responses
//	客户端 ◄── SSE(created/added/done/completed) ◄── compaction item ◄──┘
//
// 回写借用 compact SSE 桥（writeOpenAICompactSSEBridge），仅在 Grok v2 标记
// 存在时换用本文件的完整事件序列；OpenAI 原生 v2 路径完全不经过这里。
// ============================================================================

// grokRemoteCompactionV2Key 标记当前请求是转往 Grok 的 v2 压缩回合。
const grokRemoteCompactionV2Key = "grok_remote_compaction_v2"

// isGrokRemoteCompactionV2Request 识别 v2 压缩回合：客户端流式 + input 含 trigger。
func isGrokRemoteCompactionV2Request(body []byte, reqStream bool) bool {
	return reqStream && HasCompactionTriggerInInput(body)
}

// beginGrokRemoteCompactionV2 打上 Grok v2 标记并让 compact SSE 桥接管回写。
// 返回的函数在本次转发结束时恢复现场，防止 failover 到其他账号时标记残留。
func beginGrokRemoteCompactionV2(c *gin.Context) func() {
	if c == nil {
		return func() {}
	}
	prevClientStream := openAICompactClientWantsStream(c)
	c.Set(grokRemoteCompactionV2Key, true)
	c.Set(openAICompactClientStreamKey, true)
	return func() {
		c.Set(grokRemoteCompactionV2Key, false)
		c.Set(openAICompactClientStreamKey, prevClientStream)
	}
}

func isGrokRemoteCompactionV2(c *gin.Context) bool {
	return c != nil && c.GetBool(grokRemoteCompactionV2Key)
}

// isGrokCompactTurn 统一 legacy /responses/compact 与 v2 两种压缩回合。
func isGrokCompactTurn(c *gin.Context) bool {
	return isOpenAIResponsesCompactPath(c) || isGrokRemoteCompactionV2(c)
}

// stripGrokCompactionTriggerItems 从 input 剔除所有 compaction_trigger。
// xAI 拒绝该 item 类型，任何 Grok Responses 出站都必须先过这一步。
func stripGrokCompactionTriggerItems(body []byte) ([]byte, error) {
	if !HasCompactionTriggerInInput(body) {
		return body, nil
	}
	kept := make([]json.RawMessage, 0)
	gjson.GetBytes(body, "input").ForEach(func(_, item gjson.Result) bool {
		if item.Get("type").String() != openAICompactionTriggerItemType {
			kept = append(kept, json.RawMessage(item.Raw))
		}
		return true
	})
	raw, err := json.Marshal(kept)
	if err != nil {
		return nil, err
	}
	return sjson.SetRawBytes(body, "input", raw)
}

// ----------------------------------------------------------------------------
// SSE 回写
// ----------------------------------------------------------------------------

// buildOpenAICompactSSEPayloadForRequest 为 compact SSE 桥挑选事件序列。
func buildOpenAICompactSSEPayloadForRequest(c *gin.Context, finalResponse []byte) ([]byte, bool) {
	if isGrokRemoteCompactionV2(c) {
		return buildGrokRemoteCompactionV2SSEPayload(finalResponse)
	}
	return buildOpenAICompactSSEPayload(finalResponse)
}

// buildGrokRemoteCompactionV2SSEPayload 输出与原生 v2 同形的完整事件序列：
// response.created → output_item.added → output_item.done → response.completed。
func buildGrokRemoteCompactionV2SSEPayload(finalResponse []byte) ([]byte, bool) {
	response, ok := normalizeGrokCompactionV2Response(finalResponse)
	if !ok {
		return nil, false
	}
	preamble, ok := buildGrokCompactionV2Preamble(response)
	if !ok {
		return nil, false
	}
	tail, ok := buildOpenAICompactSSEPayload(response)
	if !ok {
		return nil, false
	}
	return append(preamble, tail...), true
}

// normalizeGrokCompactionV2Response 压成单行 JSON 并补齐 id，
// 保证 created 与 completed 两个事件引用同一个 response.id。
func normalizeGrokCompactionV2Response(finalResponse []byte) ([]byte, bool) {
	if len(finalResponse) == 0 || !gjson.ValidBytes(finalResponse) || !gjson.ParseBytes(finalResponse).IsObject() {
		return nil, false
	}
	var compacted bytes.Buffer
	if err := json.Compact(&compacted, finalResponse); err != nil {
		return nil, false
	}
	response := compacted.Bytes()
	if strings.TrimSpace(gjson.GetBytes(response, "id").String()) != "" {
		return response, true
	}
	next, err := sjson.SetBytes(response, "id", "resp_"+strings.ReplaceAll(uuid.NewString(), "-", ""))
	return next, err == nil
}

// buildGrokCompactionV2Preamble 生成 response.created 与每个 item 的 output_item.added。
func buildGrokCompactionV2Preamble(response []byte) ([]byte, bool) {
	snapshot, ok := grokCompactionV2InProgressSnapshot(response)
	if !ok {
		return nil, false
	}
	var buf bytes.Buffer
	if !writeGrokCompactionV2Event(&buf, "response.created", map[string]any{"response": json.RawMessage(snapshot)}) {
		return nil, false
	}
	outputIndex := 0
	for _, item := range gjson.GetBytes(response, "output").Array() {
		if !item.IsObject() {
			continue
		}
		fields := map[string]any{"output_index": outputIndex, "item": json.RawMessage(item.Raw)}
		if !writeGrokCompactionV2Event(&buf, "response.output_item.added", fields) {
			return nil, false
		}
		outputIndex++
	}
	return buf.Bytes(), true
}

// grokCompactionV2InProgressSnapshot 派生 created 事件里的 in_progress 响应快照。
func grokCompactionV2InProgressSnapshot(response []byte) ([]byte, bool) {
	snapshot, err := sjson.SetBytes(append([]byte(nil), response...), "status", "in_progress")
	if err == nil {
		snapshot, err = sjson.SetRawBytes(snapshot, "output", []byte(`[]`))
	}
	if err == nil {
		snapshot, err = sjson.DeleteBytes(snapshot, "usage")
	}
	return snapshot, err == nil
}

func writeGrokCompactionV2Event(buf *bytes.Buffer, eventType string, fields map[string]any) bool {
	fields["type"] = eventType
	data, err := json.Marshal(fields)
	if err != nil {
		return false
	}
	_, _ = buf.WriteString("event: " + eventType + "\ndata: ")
	_, _ = buf.Write(data)
	_, _ = buf.WriteString("\n\n")
	return true
}
