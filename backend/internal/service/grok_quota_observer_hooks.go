package service

// =============================================================================
// Grok 额度观测 —— 网关 / 探测侧的注入点与钩子
// -----------------------------------------------------------------------------
// observer 由 wire 在启动期（开始接流量前）注入，之后只读；未注入时所有钩子为空操作。
// =============================================================================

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

func (s *OpenAIGatewayService) observeGrokQuota(in grokQuotaObservationInput) {
	if s != nil {
		s.grokQuotaObserver.observe(in)
	}
}

func (s *GrokQuotaService) observeGrokQuota(in grokQuotaObservationInput) {
	if s != nil {
		s.grokQuotaObserver.observe(in)
	}
}
