package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func upstreamRequestRejectionTestError() *service.UpstreamFailoverError {
	return &service.UpstreamFailoverError{
		StatusCode:        http.StatusUnprocessableEntity,
		ResponseBody:      []byte(`{"code":"invalid-argument","error":"unknown item type \"compaction_trigger\""}`),
		Scope:             service.GatewayFailureScopeRequest,
		Reason:            service.UpstreamRequestRejectedReason,
		NextAccountAction: service.NextAccountStop,
		ClientStatusCode:  http.StatusUnprocessableEntity,
		ClientMessage:     `unknown item type "compaction_trigger"`,
	}
}

func newUpstreamRequestRejectionContext() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(nil))
	return c, rec
}

func TestOpenAIFailoverExhaustedUpstreamRequestRejectionReturnsRealStatus(t *testing.T) {
	c, rec := newUpstreamRequestRejectionContext()

	(&OpenAIGatewayHandler{}).handleFailoverExhausted(c, upstreamRequestRejectionTestError(), false)

	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	body := rec.Body.String()
	require.Equal(t, "invalid_request_error", gjson.Get(body, "error.type").String())
	require.Equal(t, "invalid-argument", gjson.Get(body, "error.code").String())
	require.Equal(t, `unknown item type "compaction_trigger"`, gjson.Get(body, "error.message").String())
	require.NotContains(t, body, "Upstream request failed")
}

func TestOpenAIFailoverExhaustedUpstreamRequestRejectionStreamsResponsesFailed(t *testing.T) {
	c, rec := newUpstreamRequestRejectionContext()

	(&OpenAIGatewayHandler{}).handleFailoverExhausted(c, upstreamRequestRejectionTestError(), true)

	body := rec.Body.String()
	require.True(t, strings.HasPrefix(body, "event: response.failed\n"))
	require.Contains(t, body, `"code":"invalid-argument"`)
	require.Contains(t, body, "compaction_trigger")
}
