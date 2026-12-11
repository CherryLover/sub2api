package service

// =============================================================================
// Grok 额度观测 —— 网关 / 探测侧的注入点与钩子
// -----------------------------------------------------------------------------
// observer 由 wire 在启动期（开始接流量前）注入，之后只读；未注入时所有钩子为空操作。
// 钩子统一从 ctx 解析 request_id，调用方无需关心关联口径。
// =============================================================================

import "context"

// SetGrokQuotaObserver 注入额度观测器。
func (s *OpenAIGatewayService) SetGrokQuotaObserver(observer *GrokQuotaObserver) {
	if s != nil {
		s.grokQuotaObserver = observer
	}
}

// SetGrokQuotaObserver 注入额度观测器（主动探测也是一次观测）。
func (s *GrokQuotaService) SetGrokQuotaObserver(observer *GrokQuotaObserver) {
	if s != nil {
		s.grokQuotaObserver = observer
	}
}

func (s *OpenAIGatewayService) observeGrokQuota(ctx context.Context, in grokQuotaObservationInput) {
	if s != nil {
		s.grokQuotaObserver.observe(withGrokObservationRequestID(ctx, in))
	}
}

func (s *GrokQuotaService) observeGrokQuota(ctx context.Context, in grokQuotaObservationInput) {
	if s != nil {
		s.grokQuotaObserver.observe(withGrokObservationRequestID(ctx, in))
	}
}

func withGrokObservationRequestID(ctx context.Context, in grokQuotaObservationInput) grokQuotaObservationInput {
	if in.RequestID == "" {
		in.RequestID = grokObservationRequestID(ctx, in.Headers)
	}
	return in
}
