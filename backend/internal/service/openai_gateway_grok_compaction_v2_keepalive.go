package service

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// ============================================================================
// Grok remote compaction v2 下游心跳
// ----------------------------------------------------------------------------
// v2 压缩回合对 xAI 发的是 unary 摘要请求，大上下文可静默数分钟。handler 层
// 的 compact 心跳在进入 Forward 前启动，此时 Grok v2 标记尚未打上，是 no-op；
// 这里在标记生效后补启同一套心跳（StartOpenAICompactSSEKeepalive）：
//
//	标记 ──► 心跳(首拍延迟一个间隔) ──► 上游 unary ──► 停拍 ──► SSE 桥/response.failed
//
// 首拍前的快速失败仍走 JSON+状态码；首拍后 200 已提交，所有错误降级为
// response.failed 流内终止事件。
// ============================================================================

// grokCompactionV2KeepaliveUnit 是 StreamKeepaliveInterval 的计量单位；仅测试缩放。
var grokCompactionV2KeepaliveUnit = time.Second

// grokCompactionV2KeepaliveInterval 复用流式心跳配置；0 表示禁用。
func (s *OpenAIGatewayService) grokCompactionV2KeepaliveInterval() time.Duration {
	if s == nil || s.cfg == nil || s.cfg.Gateway.StreamKeepaliveInterval <= 0 {
		return 0
	}
	return time.Duration(s.cfg.Gateway.StreamKeepaliveInterval) * grokCompactionV2KeepaliveUnit
}

// startGrokCompactionV2Keepalive 在 v2 标记生效后启动下游心跳，返回幂等停止函数。
// failover 换号会再次进入：新心跳继承上一轮的提交状态与心跳字节数，既不重复
// 提交响应头，也保持 failover 判定对心跳字节的扣除口径。
func (s *OpenAIGatewayService) startGrokCompactionV2Keepalive(c *gin.Context) func() {
	prev := currentOpenAICompactSSEKeepalive(c)
	stop := StartOpenAICompactSSEKeepalive(c, s.grokCompactionV2KeepaliveInterval())
	if next := currentOpenAICompactSSEKeepalive(c); next != nil && next != prev {
		next.inherit(prev)
	}
	return stop
}

func currentOpenAICompactSSEKeepalive(c *gin.Context) *openAICompactSSEKeepalive {
	if c == nil {
		return nil
	}
	value, _ := c.Get(openAICompactSSEKeepaliveKey)
	k, _ := value.(*openAICompactSSEKeepalive)
	return k
}

// inherit 拷贝上一轮心跳的提交状态与字节数；两段独立加锁，避免嵌套锁。
func (k *openAICompactSSEKeepalive) inherit(prev *openAICompactSSEKeepalive) {
	if prev == nil {
		return
	}
	prev.mu.Lock()
	started, written := prev.started, prev.bytes
	prev.mu.Unlock()

	k.mu.Lock()
	k.started = k.started || started
	k.bytes += written
	k.mu.Unlock()
}

// ----------------------------------------------------------------------------
// 心跳已提交后的上游错误收尾
// ----------------------------------------------------------------------------

// handleGrokCompactionV2ErrorResponse 包装 handleErrorResponse：未提交时原样走
// JSON 链路；已提交时捕获其 JSON 写回（账号状态、ops 记录等副作用照常发生），
// 再转成 response.failed 终止事件，避免 JSON 与 SSE 流交错。
func handleGrokCompactionV2ErrorResponse(
	handle func() (*OpenAIForwardResult, error), c *gin.Context,
) (*OpenAIForwardResult, error) {
	if !StopOpenAICompactSSEKeepaliveCommitted(c) {
		return handle()
	}
	capture := &grokCompactionV2CaptureWriter{ResponseWriter: c.Writer, header: http.Header{}}
	c.Writer = capture
	result, err := handle()
	c.Writer = capture.ResponseWriter
	if !capture.Written() {
		return result, err // 未写回（如 failover）：交给 handler 统一收尾
	}
	writeOpenAICompactSSEFailure(c, capture.Status(), capture.body.Bytes())
	if err == nil {
		err = errors.New("grok compaction v2 upstream error")
	}
	// 前缀告知 handler 终止事件已写出，不再追加兜底 response.failed。
	return result, fmt.Errorf("upstream response failed: %w", err)
}

// grokCompactionV2CaptureWriter 把 JSON 错误写回截留在内存，不触达真实连接。
type grokCompactionV2CaptureWriter struct {
	gin.ResponseWriter
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *grokCompactionV2CaptureWriter) Header() http.Header {
	return w.header
}

func (w *grokCompactionV2CaptureWriter) WriteHeaderNow() {
	// 截留模式：状态码由 Write/WriteHeader 记录
}

func (w *grokCompactionV2CaptureWriter) Flush() {
	// 截留模式：内存缓冲无需刷新
}

func (w *grokCompactionV2CaptureWriter) Size() int {
	return w.body.Len()
}

func (w *grokCompactionV2CaptureWriter) Written() bool {
	return w.status != 0
}

func (w *grokCompactionV2CaptureWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}

func (w *grokCompactionV2CaptureWriter) Write(data []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.body.Write(data)
}

func (w *grokCompactionV2CaptureWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *grokCompactionV2CaptureWriter) Status() int {
	if w.status == 0 {
		return http.StatusBadGateway
	}
	return w.status
}
