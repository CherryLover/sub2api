package service

// =============================================================================
// 账号周期额度历史 —— 写入侧：观测生成与投递
// -----------------------------------------------------------------------------
// 热路径（用量查询、阈值停调）只负责把 UsageInfo / 停调决策翻译成观测并非阻塞
// 投递给 AccountQuotaWindowWorker；落库、去重、超时、panic 防护全部由 worker 承担。
// =============================================================================

import (
	"strings"
	"time"
)

// quotaWindowDeps 是 wire 回填的周期历史依赖，作为一个不可变快照整体原子发布。
type quotaWindowDeps struct {
	repo   AccountQuotaWindowHistoryRepository
	worker *AccountQuotaWindowWorker
}

// SetQuotaWindowHistory 注入周期历史仓储与 worker（由 wire 在 worker 构造时回填，允许为 nil）。
func (s *AccountUsageService) SetQuotaWindowHistory(repo AccountQuotaWindowHistoryRepository, worker *AccountQuotaWindowWorker) {
	if s == nil {
		return
	}
	s.quotaWindow.Store(&quotaWindowDeps{repo: repo, worker: worker})
}

// loadQuotaWindowDeps 返回当前依赖快照；未回填时为零值（功能关闭）。
func (s *AccountUsageService) loadQuotaWindowDeps() quotaWindowDeps {
	if d := s.quotaWindow.Load(); d != nil {
		return *d
	}
	return quotaWindowDeps{}
}

// SetQuotaWindowWorker 注入周期历史 worker，用于阈值停调时记录 pause_triggered（允许为 nil）。
func (s *RateLimitService) SetQuotaWindowWorker(worker *AccountQuotaWindowWorker) {
	if s == nil {
		return
	}
	s.quotaWindowWorker.Store(worker)
}

// observeQuotaWindows 把账号当前 5h/7d 水位投递给周期历史 worker，绝不阻塞调用方。
func (s *AccountUsageService) observeQuotaWindows(account *Account, usage *UsageInfo) {
	if s == nil {
		return
	}
	// Enqueue 对 nil worker 是空操作。
	s.loadQuotaWindowDeps().worker.Enqueue(buildQuotaWindowObservations(account, usage, time.Now().UTC())...)
}

// ObservePause 记录一次阈值停调：标记该期 pause_triggered 并刷新水位。
func (w *AccountQuotaWindowWorker) ObservePause(account *Account, windowType string, resetsAt time.Time, utilization float64) {
	if w == nil {
		return
	}
	obs, ok := newQuotaWindowObservation(account, windowType, resetsAt, utilization, time.Now().UTC())
	if !ok {
		return
	}
	obs.PauseTriggered = true
	w.Enqueue(obs)
}

// buildQuotaWindowObservations 把 UsageInfo 中的 5h / 7d 进度翻译为观测，仅保留尚未结束的窗口。
func buildQuotaWindowObservations(account *Account, usage *UsageInfo, now time.Time) []AccountQuotaWindowObservation {
	if usage == nil {
		return nil
	}
	windows := []struct {
		windowType string
		progress   *UsageProgress
	}{
		{QuotaWindowType5h, usage.FiveHour},
		{QuotaWindowType7d, usage.SevenDay},
	}
	observations := make([]AccountQuotaWindowObservation, 0, len(windows))
	for _, win := range windows {
		if win.progress == nil || win.progress.ResetsAt == nil {
			continue
		}
		obs, ok := newQuotaWindowObservation(account, win.windowType, *win.progress.ResetsAt, win.progress.Utilization, now)
		if ok {
			observations = append(observations, obs)
		}
	}
	return observations
}

// newQuotaWindowObservation 是观测的唯一构造入口：账号不支持、窗口类型未知、
// 或窗口已结束（陈旧快照）时返回 false。
func newQuotaWindowObservation(
	account *Account,
	windowType string,
	resetsAt time.Time,
	utilization float64,
	now time.Time,
) (AccountQuotaWindowObservation, bool) {
	if account == nil || account.ID <= 0 || !SupportsQuotaWindowHistory(account) {
		return AccountQuotaWindowObservation{}, false
	}
	windowStart, windowEnd, ok := normalizeQuotaWindowAnchor(windowType, resetsAt)
	if !ok || !windowEnd.After(now) {
		return AccountQuotaWindowObservation{}, false
	}
	return AccountQuotaWindowObservation{
		AccountID:   account.ID,
		Platform:    strings.ToLower(strings.TrimSpace(account.Platform)),
		WindowType:  windowType,
		WindowStart: windowStart,
		WindowEnd:   windowEnd,
		Utilization: sanitizeUtilization(utilization),
	}, true
}
