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
	StatusCode        int // 0 = no upstream response
	Kind              string
	Message           string
	CooldownUntil     *time.Time
	CooldownSeconds   int  // effective cooldown length (0 = unknown / none written)
	RetryAfterSeconds *int // upstream-suggested wait, applied or not
	RetryAfterSource  string
	RetryAfterApplied *bool             // nil = unknown; false = default cooldown used (overloaded / no wait)
	Headers           map[string]string // already redacted (CaptureUpstreamHeaders)
}

// routingCooldownNote is the model cooldown the rate limiter wrote while an
// attempt was in flight; FailAttempt folds it into that attempt.
type routingCooldownNote struct {
	accountID int64
	cooldown  ModelCooldown
	// deferred：冷却进了延迟箱、尚未生效——只记上游建议，不记截止时间 / 时长。
	deferred bool
}

// Model returns the request model the trace was started with ("" for nil).
func (t *RoutingTrace) Model() string {
	if t == nil {
		return ""
	}
	return t.meta.Model
}

// NoteModelCooldown records the (account, model) cooldown written for the
// in-flight attempt. A later note for the same attempt replaces the earlier one.
func (t *RoutingTrace) NoteModelCooldown(accountID int64, cooldown ModelCooldown) {
	if t == nil || accountID <= 0 {
		return
	}
	t.mu.Lock()
	t.cooldownNote = &routingCooldownNote{accountID: accountID, cooldown: cooldown}
	t.mu.Unlock()
}

// noteDeferredModelCooldown records a cooldown that is deferred (not yet
// written): the attempt keeps the upstream suggestion only. If the deferral
// is later flushed, NoteFlushedModelCooldown fills in the effective cooldown.
func (t *RoutingTrace) noteDeferredModelCooldown(accountID int64, cooldown ModelCooldown) {
	if t == nil || accountID <= 0 {
		return
	}
	t.mu.Lock()
	t.cooldownNote = &routingCooldownNote{accountID: accountID, cooldown: cooldown, deferred: true}
	t.mu.Unlock()
}

// NoteFlushedModelCooldown attaches a deferred cooldown that was finally
// written to the most recent failed attempt on that account.
func (t *RoutingTrace) NoteFlushedModelCooldown(accountID int64, cooldown ModelCooldown) {
	if t == nil || accountID <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(t.attempts) - 1; i >= 0; i-- {
		a := &t.attempts[i]
		if a.AccountID != accountID || a.ErrorKind == "" {
			continue
		}
		until := cooldown.Until
		applied := cooldown.RetryAfterApplied
		a.CooldownModel = cooldown.Scope
		a.CooldownUntil = &until
		a.CooldownSeconds = cooldown.CooldownSeconds
		a.RetryAfterApplied = &applied
		return
	}
}

// FailAttempt closes the current attempt as failed, keeping the error kind,
// the (truncated) upstream message, the parsed upstream wait, the captured
// headers and the model cooldown written for it on the recorded attempt.
func (t *RoutingTrace) FailAttempt(f RoutingAttemptFailure) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.inFlight {
		return
	}
	accountID := t.inFlightAccount
	note := t.cooldownNote
	t.cooldownNote = nil
	if note != nil && note.accountID == accountID {
		applied := note.cooldown.RetryAfterApplied
		f.RetryAfterSeconds = note.cooldown.RetryAfterSeconds
		f.RetryAfterSource = note.cooldown.RetryAfterSource
		f.RetryAfterApplied = &applied
		f.CooldownUntil, f.CooldownSeconds = nil, 0
		if !note.deferred {
			until := note.cooldown.Until
			f.CooldownUntil = &until
			f.CooldownSeconds = note.cooldown.CooldownSeconds
		}
	}
	t.endAttemptLocked(f.StatusCode, true, f.CooldownUntil)
	last := &t.attempts[len(t.attempts)-1]
	last.ErrorKind = f.Kind
	last.UpstreamMessage = truncateRoutingText(f.Message, RoutingAttemptMessageMaxLen)
	last.RetryAfterSeconds = f.RetryAfterSeconds
	last.RetryAfterSource = f.RetryAfterSource
	last.RetryAfterApplied = f.RetryAfterApplied
	last.CooldownSeconds = f.CooldownSeconds
	last.CooldownUntil = f.CooldownUntil
	last.UpstreamHeaders = f.Headers
	if note != nil && note.accountID == accountID && !note.deferred {
		last.CooldownModel = note.cooldown.Scope
	}
}

// LastAttemptRetryAfterSeconds returns the parsed upstream wait of the most
// recent failed attempt (ops_error_logs.retry_after_seconds), nil when none.
func (t *RoutingTrace) LastAttemptRetryAfterSeconds() *int {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(t.attempts) - 1; i >= 0; i-- {
		if t.attempts[i].Next == "" {
			continue
		}
		if v := t.attempts[i].RetryAfterSeconds; v != nil {
			out := *v
			return &out
		}
		return nil
	}
	return nil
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
