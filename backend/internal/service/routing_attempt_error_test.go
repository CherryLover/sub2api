//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type routingTimeoutNetError struct{}

func (routingTimeoutNetError) Error() string   { return "i/o timeout" }
func (routingTimeoutNetError) Timeout() bool   { return true }
func (routingTimeoutNetError) Temporary() bool { return true }

func TestRoutingAttemptErrorKind(t *testing.T) {
	tests := []struct {
		name   string
		status int
		err    error
		want   string
	}{
		{name: "429", status: http.StatusTooManyRequests, want: RoutingErrorKindRateLimit},
		{name: "502", status: http.StatusBadGateway, want: RoutingErrorKindUpstreamError},
		{name: "401", status: http.StatusUnauthorized, want: RoutingErrorKindUpstreamError},
		{name: "deadline", err: context.DeadlineExceeded, want: RoutingErrorKindTimeout},
		{name: "wrapped deadline", err: fmt.Errorf("forward: %w", context.DeadlineExceeded), want: RoutingErrorKindTimeout},
		{name: "net timeout", err: routingTimeoutNetError{}, want: RoutingErrorKindTimeout},
		{name: "connection refused", err: errors.New("dial tcp: connection refused"), want: RoutingErrorKindNetwork},
		{name: "nil error", want: RoutingErrorKindNetwork},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, RoutingAttemptErrorKind(tc.status, tc.err))
		})
	}
}

func TestRoutingTraceFailAttemptRecordsKindAndMessage(t *testing.T) {
	now := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	trace := NewRoutingTrace(RoutingTraceMeta{RequestID: "req-fail", GroupID: 1})
	trace.now = func() time.Time { return now }
	cooldown := now.Add(time.Minute)

	trace.BeginAttempt(&Account{ID: 7, Name: "acc-7"})
	trace.FailAttempt(RoutingAttemptFailure{
		StatusCode:    http.StatusTooManyRequests,
		Kind:          RoutingErrorKindRateLimit,
		Message:       "  " + strings.Repeat("限", RoutingAttemptMessageMaxLen) + "  ",
		CooldownUntil: &cooldown,
	})
	trace.ResolveAttempt(RoutingNextSwitch)

	d := trace.Diagnosis("")
	require.NotNil(t, d)
	require.Len(t, d.Attempts, 1)
	a := d.Attempts[0]
	require.Equal(t, http.StatusTooManyRequests, a.StatusCode)
	require.Equal(t, RoutingErrorKindRateLimit, a.ErrorKind)
	require.Equal(t, RoutingNextSwitch, a.Next)
	require.LessOrEqual(t, len(a.UpstreamMessage), RoutingAttemptMessageMaxLen)
	require.True(t, strings.HasPrefix(a.UpstreamMessage, "限"))
	require.True(t, strings.HasSuffix(a.UpstreamMessage, "限"), "never splits a rune")
}

func TestRoutingTraceInfoOmitsUpstreamMessage(t *testing.T) {
	trace := NewRoutingTrace(RoutingTraceMeta{RequestID: "req-info", GroupID: 1})
	trace.BeginAttempt(&Account{ID: 7, Name: "acc-7"})
	trace.FailAttempt(RoutingAttemptFailure{StatusCode: http.StatusTooManyRequests, Kind: RoutingErrorKindRateLimit, Message: "slow down"})
	trace.ResolveAttempt(RoutingNextSwitch)

	info := trace.Info()
	require.NotNil(t, info)
	require.Len(t, info.Attempts, 1)
	require.Equal(t, RoutingErrorKindRateLimit, info.Attempts[0].ErrorKind, "short enum stays on usage_logs")
	require.Empty(t, info.Attempts[0].UpstreamMessage, "upstream text never reaches usage_logs")

	d := trace.Diagnosis("")
	require.NotNil(t, d)
	require.Equal(t, "slow down", d.Attempts[0].UpstreamMessage, "diagnosis keeps its own copy")
}

func TestRoutingTraceFailAttemptWithoutInFlightIsNoop(t *testing.T) {
	trace := NewRoutingTrace(RoutingTraceMeta{RequestID: "req-noop"})
	trace.FailAttempt(RoutingAttemptFailure{StatusCode: 500, Kind: RoutingErrorKindUpstreamError})
	require.False(t, trace.Failed())

	var nilTrace *RoutingTrace
	nilTrace.FailAttempt(RoutingAttemptFailure{})
}
