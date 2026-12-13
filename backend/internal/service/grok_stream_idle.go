package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Default Grok stream idle when gateway.stream_data_interval_timeout is 0.
// Long enough for slow thinking models, short enough to release hung sockets.
const defaultGrokStreamIdleTimeout = 180 * time.Second

// resolveGrokStreamIdleTimeout returns the effective upstream-read idle timeout
// for Grok streams. Prefers the global gateway setting when positive; otherwise
// applies a Grok-only default so hung SSE bodies still fail over.
func resolveGrokStreamIdleTimeout(cfgStreamIntervalSec int) time.Duration {
	if cfgStreamIntervalSec > 0 {
		return time.Duration(cfgStreamIntervalSec) * time.Second
	}
	return defaultGrokStreamIdleTimeout
}

// grokStreamIdleBody 合成空闲超时的上游错误体：code=empty_upstream，与空上游同类。
func grokStreamIdleBody(idle time.Duration) []byte {
	msg := fmt.Sprintf("Grok stream idle timeout after %s with no upstream data", idle.Round(time.Second))
	return []byte(`{"error":{"code":"empty_upstream","message":"` + strings.ReplaceAll(msg, `"`, `'`) + `"}}`)
}

// grokStreamIdleFailoverError builds a pre-commit/handler-visible failover so
// the gateway can switch OAuth accounts after a hung Grok upstream stream.
func grokStreamIdleFailoverError(account *Account, idle time.Duration) *UpstreamFailoverError {
	return &UpstreamFailoverError{
		StatusCode:               http.StatusBadGateway,
		ResponseBody:             grokStreamIdleBody(idle),
		SafeToFailoverAfterWrite: true,
		// An idle upstream stream is transient and should get the configured
		// same-account retry budget before switching credentials. This applies
		// to both pooled and dedicated Grok accounts; the handler still enforces
		// the request's retry limit.
		RetryableOnSameAccount: account != nil && account.Platform == PlatformGrok,
		RequestScopedTransient: true,
		SameAccountRetryMax:    1,
		// Permit at most one same-account replay after the idle failure. The
		// deadline is anchored at failure time, so a hung stream cannot consume
		// the normal three-attempt budget before failover.
		SameAccountRetryDeadline: time.Now().Add(idle),
	}
}

// coolGrokModelAfterStreamIdle 流空闲超时按空上游处理：只冷却 (账号, 模型)，
// 与普通 5xx / 空上游共用连续失败计数（5s 起步翻倍、封顶 120s、成功清零），不整号停调。
// 拿不到模型时 Apply 只打日志、不写账号状态。
func (s *OpenAIGatewayService) coolGrokModelAfterStreamIdle(ctx context.Context, account *Account, model string, idle time.Duration) {
	if grokRequestedModelFromCtx(ctx) == "" {
		ctx = withGrokTeamRateLimitModel(ctx, model)
	}
	s.coolGrokModelAfterServerError(ctx, account, http.StatusBadGateway, nil, grokStreamIdleBody(idle))
}

// handleOpenAIStreamIdleAccountState 流空闲超时的账号状态处理：
// Grok 只冷却超时的模型（不走系统级流超时策略，避免整号停调）；其它平台沿用 HandleStreamTimeout。
func (s *OpenAIGatewayService) handleOpenAIStreamIdleAccountState(ctx context.Context, account *Account, originalModel, mappedModel string, idle time.Duration) {
	if account != nil && account.Platform == PlatformGrok {
		s.coolGrokModelAfterStreamIdle(ctx, account, mappedModel, idle)
		return
	}
	if s.rateLimitService != nil {
		s.rateLimitService.HandleStreamTimeout(ctx, account, originalModel)
	}
}
