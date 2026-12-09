package service

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"
)

// ============================================================================
// 上游尝试的失败归类：每次 failover 尝试记下 error_kind 与截断后的上游报错，
// 让诊断面板能区分「被限流」「上游坏了」「网络不通」「超时」。
// ============================================================================

// Values of RoutingAttempt.ErrorKind.
const (
	RoutingErrorKindRateLimit     = "rate_limit"
	RoutingErrorKindUpstreamError = "upstream_error"
	RoutingErrorKindNetwork       = "network"
	RoutingErrorKindTimeout       = "timeout"
)

// RoutingAttemptMessageMaxLen caps RoutingAttempt.UpstreamMessage (bytes).
const RoutingAttemptMessageMaxLen = 512

// RoutingAttemptFailure describes why an upstream attempt failed.
type RoutingAttemptFailure struct {
	StatusCode    int // 0 = no upstream response
	Kind          string
	Message       string
	CooldownUntil *time.Time
}

// FailAttempt closes the current attempt as failed, keeping the error kind
// and the (truncated) upstream message on the recorded attempt.
func (t *RoutingTrace) FailAttempt(f RoutingAttemptFailure) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.inFlight {
		return
	}
	t.endAttemptLocked(f.StatusCode, true, f.CooldownUntil)
	last := &t.attempts[len(t.attempts)-1]
	last.ErrorKind = f.Kind
	last.UpstreamMessage = truncateRoutingText(f.Message, RoutingAttemptMessageMaxLen)
}

// RoutingAttemptErrorKind classifies a failed attempt from the upstream
// status (0 = no response) and the forward error.
func RoutingAttemptErrorKind(statusCode int, err error) string {
	switch {
	case statusCode == http.StatusTooManyRequests:
		return RoutingErrorKindRateLimit
	case statusCode > 0:
		return RoutingErrorKindUpstreamError
	case isRoutingTimeout(err):
		return RoutingErrorKindTimeout
	default:
		return RoutingErrorKindNetwork
	}
}

func isRoutingTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// truncateRoutingText trims s and caps it at limit bytes without splitting a
// multi-byte rune.
func truncateRoutingText(s string, limit int) string {
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut]
}
