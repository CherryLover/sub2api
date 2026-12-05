package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBuildOpenAIResponsesRequestMetadata_CompactModes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("endpoint mode prefers explicit session_id header", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses/compact", nil)
		c.Request.Header.Set("session_id", "explicit-session-123")

		rawBody := []byte(`{"model":"gpt-5.4","prompt_cache_key":"cache-fallback-key","input":[{"role":"user","content":"compact please"}]}`)
		meta := buildOpenAIResponsesRequestMetadata(c, rawBody, true, true, false)
		require.NotNil(t, meta)
		require.True(t, meta.IsCompact)
		require.Equal(t, service.CompactModeEndpoint, meta.CompactMode)
		require.Equal(t, "explicit-session-123", meta.CompactSessionKey)
		require.Equal(t, len(rawBody), meta.PreCompactContextBytes)
		require.Equal(t, len(rawBody), meta.RequestBodyBytes)
		require.Equal(t, "compact please", meta.PromptPreview)
	})

	t.Run("body_signal promoted mode falls back to prompt_cache_key", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

		rawBody := []byte(`{"model":"gpt-5.4","prompt_cache_key":"cache-key-abc","input":[{"role":"user","content":"trigger compact"}]}`)
		meta := buildOpenAIResponsesRequestMetadata(c, rawBody, false, true, false)
		require.NotNil(t, meta)
		require.True(t, meta.IsCompact)
		require.Equal(t, service.CompactModeBodySignal, meta.CompactMode)
		require.Equal(t, "cache-key-abc", meta.CompactSessionKey)
		require.Equal(t, len(rawBody), meta.PreCompactContextBytes)
	})

	t.Run("native v2 streaming body_signal mode", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

		rawBody := []byte(`{"model":"gpt-5.4","stream":true,"prompt_cache_key":"v2-key","input":[{"role":"user","content":"v2 compact"}]}`)
		meta := buildOpenAIResponsesRequestMetadata(c, rawBody, false, false, true)
		require.NotNil(t, meta)
		require.True(t, meta.IsCompact)
		require.Equal(t, service.CompactModeBodySignal, meta.CompactMode)
		require.Equal(t, "v2-key", meta.CompactSessionKey)
		require.Equal(t, len(rawBody), meta.PreCompactContextBytes)
	})

	t.Run("regular non-compact request", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

		rawBody := []byte(`{"model":"gpt-5.4","input":"normal question"}`)
		meta := buildOpenAIResponsesRequestMetadata(c, rawBody, false, false, false)
		require.NotNil(t, meta)
		require.False(t, meta.IsCompact)
		require.Equal(t, "", meta.CompactMode)
		require.Equal(t, "", meta.CompactSessionKey)
		require.Equal(t, 0, meta.PreCompactContextBytes)
		require.Equal(t, len(rawBody), meta.RequestBodyBytes)
		require.Equal(t, "normal question", meta.PromptPreview)
	})
}

func TestComputePostCompactContextBytes(t *testing.T) {
	require.Equal(t, 0, computePostCompactContextBytes(-1, -1))
	require.Equal(t, 0, computePostCompactContextBytes(-1, 0))
	require.Equal(t, 128, computePostCompactContextBytes(-1, 128))
	require.Equal(t, 160, computePostCompactContextBytes(100, 260))
	require.Equal(t, 0, computePostCompactContextBytes(100, 100))
	require.Equal(t, 0, computePostCompactContextBytes(100, 80))
}
