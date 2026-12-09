//go:build unit

package handler

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestRoutingAttemptFailure(t *testing.T) {
	tests := []struct {
		name         string
		err          error
		wantStatus   int
		wantKind     string
		wantMessage  string
		wantCooldown bool
	}{
		{
			name: "429 with structured body and retry-after",
			err: &service.UpstreamFailoverError{
				StatusCode:      http.StatusTooManyRequests,
				ResponseBody:    []byte(`{"error":{"type":"rate_limit_error","message":"Rate limit reached"}}`),
				ResponseHeaders: http.Header{"Retry-After": []string{"30"}},
			},
			wantStatus: http.StatusTooManyRequests, wantKind: service.RoutingErrorKindRateLimit,
			wantMessage: "Rate limit reached", wantCooldown: true,
		},
		{
			name:       "5xx with plain body",
			err:        &service.UpstreamFailoverError{StatusCode: http.StatusBadGateway, ResponseBody: []byte("bad gateway")},
			wantStatus: http.StatusBadGateway, wantKind: service.RoutingErrorKindUpstreamError,
			wantMessage: "bad gateway",
		},
		{
			name:       "empty body falls back to error text",
			err:        &service.UpstreamFailoverError{StatusCode: http.StatusServiceUnavailable},
			wantStatus: http.StatusServiceUnavailable, wantKind: service.RoutingErrorKindUpstreamError,
			wantMessage: "upstream error: 503 (failover)",
		},
		{
			name:     "timeout without response",
			err:      fmt.Errorf("forward: %w", context.DeadlineExceeded),
			wantKind: service.RoutingErrorKindTimeout, wantMessage: "forward: context deadline exceeded",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := routingAttemptFailure(tc.err)
			require.Equal(t, tc.wantStatus, got.StatusCode)
			require.Equal(t, tc.wantKind, got.Kind)
			require.Equal(t, tc.wantMessage, got.Message)
			require.Equal(t, tc.wantCooldown, got.CooldownUntil != nil)
		})
	}
}
