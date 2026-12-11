package service

// =============================================================================
// Grok 额度观测采样器 —— 只由 GrokQuotaObserver 的写协程访问，无锁
// -----------------------------------------------------------------------------
//   错误 / 探测 / 非 2xx            → 永远写
//   同 (account, model) 首次出现     → 写
//   距上次写入 ≥ 30s                 → 写
//   limit 变化 / remaining 回升      → 写（窗口重置正是要捕捉的信号）
//   remaining 下降 ≥ max(1, limit/100) → 写
//   其余                              → 丢弃
// 比较基准是「上次写入」而非「上次看到」，缓慢的消耗会累积到阈值后落库。
// =============================================================================

import "time"

const (
	grokObservationSampleInterval = 30 * time.Second
	grokObservationSamplerMaxKeys = 20000 // 防御性上限：账号×模型远小于此，超出直接重置
)

type grokObservationSampleKey struct {
	accountID int64
	model     string
}

type grokObservationSampler struct {
	interval time.Duration
	last     map[grokObservationSampleKey]GrokQuotaObservation
}

func newGrokObservationSampler(interval time.Duration) *grokObservationSampler {
	return &grokObservationSampler{
		interval: interval,
		last:     make(map[grokObservationSampleKey]GrokQuotaObservation),
	}
}

// admit 判定是否落库；命中时同步刷新基准。
func (s *grokObservationSampler) admit(obs GrokQuotaObservation) bool {
	if !s.shouldWrite(obs) {
		return false
	}
	if len(s.last) >= grokObservationSamplerMaxKeys {
		s.last = make(map[grokObservationSampleKey]GrokQuotaObservation)
	}
	s.last[grokObservationSampleKey{obs.AccountID, obs.Model}] = obs
	return true
}

func (s *grokObservationSampler) shouldWrite(obs GrokQuotaObservation) bool {
	if obs.Source != GrokQuotaObservationSourceResponse || obs.StatusCode >= 400 {
		return true
	}
	prev, ok := s.last[grokObservationSampleKey{obs.AccountID, obs.Model}]
	if !ok || obs.ObservedAt.Sub(prev.ObservedAt) >= s.interval {
		return true
	}
	return isGrokQuotaWindowMoved(prev.RequestsLimit, prev.RequestsRemaining, obs.RequestsLimit, obs.RequestsRemaining) ||
		isGrokQuotaWindowMoved(prev.TokensLimit, prev.TokensRemaining, obs.TokensLimit, obs.TokensRemaining)
}

// isGrokQuotaWindowMoved 判断单个维度相对基准是否有值得记录的变化。
func isGrokQuotaWindowMoved(prevLimit, prevRemaining, limit, remaining *int64) bool {
	if !equalInt64Ptr(prevLimit, limit) {
		return true
	}
	if prevRemaining == nil || remaining == nil {
		return prevRemaining != remaining
	}
	delta := *remaining - *prevRemaining
	if delta > 0 {
		return true
	}
	return -delta >= grokObservationMeaningfulDelta(limit)
}

func grokObservationMeaningfulDelta(limit *int64) int64 {
	if limit == nil || *limit < 100 {
		return 1
	}
	return *limit / 100
}

func equalInt64Ptr(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
