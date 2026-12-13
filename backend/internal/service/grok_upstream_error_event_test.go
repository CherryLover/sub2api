//go:build unit

package service

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// ============================================================================
// grokUpstreamErrorEvent 与三处原内联构造逐字段等价
// (openai_gateway_grok / _chat_bridge / _composer_image)
// ============================================================================

func TestGrokUpstreamErrorEventMatchesInlineConstruction(t *testing.T) {
	account := &Account{ID: 47201, Name: "grok-a", Platform: PlatformGrok}
	body := []byte(`{"error":{"message":"denied"}}`)

	for _, tc := range []struct {
		name     string
		header   http.Header
		failover bool
		kind     string
	}{
		{"http_error with x-request-id", http.Header{"X-Request-Id": {"req-1"}, "Xai-Request-Id": {"xai-1"}, "Content-Type": {"application/json"}}, false, "http_error"},
		{"failover falls back to xai-request-id", http.Header{"Xai-Request-Id": {"xai-2"}}, true, "failover"},
		{"no request id", http.Header{}, false, "http_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: http.StatusForbidden, Header: tc.header}
			want := OpsUpstreamErrorEvent{
				Platform:             account.Platform,
				AccountID:            account.ID,
				AccountName:          account.Name,
				UpstreamStatusCode:   resp.StatusCode,
				UpstreamRequestID:    firstNonEmpty(resp.Header.Get("x-request-id"), resp.Header.Get("xai-request-id")),
				Headers:              CaptureUpstreamHeaders(resp.Header),
				Kind:                 tc.kind,
				Message:              "denied",
				UpstreamResponseBody: string(body),
			}
			require.Equal(t, want, grokUpstreamErrorEvent(account, resp, "denied", body, tc.failover))
		})
	}
}
