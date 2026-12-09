package service

// =============================================================================
// AccountQuotaWindowWorker —— 账号周期额度历史的唯一写入者
// -----------------------------------------------------------------------------
//   observe loop : 有界队列 → 单协程顺序 upsert（同进程内无写竞争、去重、超时、recover）
//   settle  loop : 每 10 分钟按 window_end 升序只扫「已过 window_end + 15 分钟缓冲期」的
//                  active 记录，回写 usage_logs 聚合快照并封存为 settled（缓冲期吸收异步
//                  落库的迟到日志）。未到期的 active 期不碰：查询接口会实时聚合。
// 生命周期：wire 构造即 Start，provideCleanup 中 Stop（取消 ctx 并等待两个协程退出）。
// =============================================================================

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

const (
	quotaWindowQueueSize          = 1024
	quotaWindowWriteTimeout       = 5 * time.Second
	quotaWindowSettleInterval     = 10 * time.Minute
	quotaWindowSettleInitialDelay = time.Minute
	quotaWindowSettlePassTimeout  = 5 * time.Minute
	quotaWindowSettleGracePeriod  = 15 * time.Minute
	quotaWindowSettlePageSize     = 200
	quotaWindowSettleMaxPages     = 50

	quotaWindowLogComponent = "service.account_quota_window"
)

// quotaWindowSeriesKey 标识一个账号的一条窗口序列（5h 或 7d）。
type quotaWindowSeriesKey struct {
	accountID  int64
	windowType string
}

// AccountQuotaWindowWorker 负责周期历史的观测落库与定时聚合封存。
type AccountQuotaWindowWorker struct {
	repo         AccountQuotaWindowHistoryRepository
	queue        chan AccountQuotaWindowObservation
	lastWritten  map[quotaWindowSeriesKey]AccountQuotaWindowObservation // 仅 observe loop 访问
	dropped      atomic.Int64
	interval     time.Duration
	initialDelay time.Duration

	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	startOnce sync.Once
	stopOnce  sync.Once
}

// NewAccountQuotaWindowWorker 创建 worker；repo 为 nil 时 Start 为空操作，Enqueue 仍安全。
func NewAccountQuotaWindowWorker(repo AccountQuotaWindowHistoryRepository) *AccountQuotaWindowWorker {
	ctx, cancel := context.WithCancel(context.Background())
	return &AccountQuotaWindowWorker{
		repo:         repo,
		queue:        make(chan AccountQuotaWindowObservation, quotaWindowQueueSize),
		lastWritten:  make(map[quotaWindowSeriesKey]AccountQuotaWindowObservation),
		interval:     quotaWindowSettleInterval,
		initialDelay: quotaWindowSettleInitialDelay,
		ctx:          ctx,
		cancel:       cancel,
	}
}

// Start 启动观测落库与定时封存两个后台协程（幂等）。
func (w *AccountQuotaWindowWorker) Start() {
	if w == nil || w.repo == nil {
		return
	}
	w.startOnce.Do(func() {
		w.wg.Add(2)
		go w.runObserveLoop()
		go w.runSettleLoop()
		logger.LegacyPrintf(quotaWindowLogComponent, "[AccountQuotaWindowWorker] started (settle_interval=%s initial_delay=%s)", w.interval, w.initialDelay)
	})
}

// Stop 取消后台协程并等待其退出（幂等，未 Start 时也安全）。
func (w *AccountQuotaWindowWorker) Stop() {
	if w == nil {
		return
	}
	w.stopOnce.Do(func() {
		w.cancel()
		w.wg.Wait()
		logger.LegacyPrintf(quotaWindowLogComponent, "[AccountQuotaWindowWorker] stopped")
	})
}

// Enqueue 非阻塞投递观测；队列满时丢弃并计数，下一轮封存时汇总告警。
func (w *AccountQuotaWindowWorker) Enqueue(observations ...AccountQuotaWindowObservation) {
	if w == nil {
		return
	}
	for _, obs := range observations {
		select {
		case w.queue <- obs:
		default:
			w.dropped.Add(1)
		}
	}
}

// -----------------------------------------------------------------------------
// observe loop
// -----------------------------------------------------------------------------

func (w *AccountQuotaWindowWorker) runObserveLoop() {
	defer w.wg.Done()
	for {
		select {
		case <-w.ctx.Done():
			return
		case obs := <-w.queue:
			w.writeObservation(obs)
		}
	}
}

func (w *AccountQuotaWindowWorker) writeObservation(obs AccountQuotaWindowObservation) {
	defer recoverQuotaWindowPanic("observe")
	if w.isRedundantObservation(obs) {
		return
	}
	ctx, cancel := context.WithTimeout(w.ctx, quotaWindowWriteTimeout)
	defer cancel()
	if err := w.repo.UpsertAccountQuotaWindowObservation(ctx, obs); err != nil {
		slog.Warn("account_quota_window_observation_upsert_failed",
			"account_id", obs.AccountID,
			"window_type", obs.WindowType,
			"window_end", obs.WindowEnd,
			"error", err)
		return
	}
	w.lastWritten[quotaWindowSeriesKey{obs.AccountID, obs.WindowType}] = obs
}

// isRedundantObservation 与上次成功写入相比，同一期、水位不变且没有新增停调标记时跳过，
// 避免账号列表批量刷新带来无意义的写放大。
func (w *AccountQuotaWindowWorker) isRedundantObservation(obs AccountQuotaWindowObservation) bool {
	prev, ok := w.lastWritten[quotaWindowSeriesKey{obs.AccountID, obs.WindowType}]
	if !ok || !isSameQuotaWindowEnd(prev.WindowEnd, obs.WindowEnd) {
		return false
	}
	return prev.Utilization == obs.Utilization && (prev.PauseTriggered || !obs.PauseTriggered)
}

// -----------------------------------------------------------------------------
// settle loop
// -----------------------------------------------------------------------------

func (w *AccountQuotaWindowWorker) runSettleLoop() {
	defer w.wg.Done()
	timer := time.NewTimer(w.initialDelay)
	defer timer.Stop()
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-timer.C:
			w.runSettlePass()
			timer.Reset(w.interval)
		}
	}
}

func (w *AccountQuotaWindowWorker) runSettlePass() {
	defer recoverQuotaWindowPanic("settle")
	ctx, cancel := context.WithTimeout(w.ctx, quotaWindowSettlePassTimeout)
	defer cancel()
	result, err := settleActiveQuotaWindows(ctx, w.repo, time.Now().UTC())
	w.logSettlePass(result, err)
}

func (w *AccountQuotaWindowWorker) logSettlePass(result quotaWindowSettleResult, err error) {
	if dropped := w.dropped.Swap(0); dropped > 0 {
		slog.Warn("account_quota_window_observations_dropped", "count", dropped)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		logger.LegacyPrintf(quotaWindowLogComponent, "[AccountQuotaWindowWorker] settle pass failed: processed=%d settled=%d err=%v", result.Processed, result.Settled, err)
		return
	}
	if result.Settled > 0 {
		logger.LegacyPrintf(quotaWindowLogComponent, "[AccountQuotaWindowWorker] settled expired windows: processed=%d settled=%d", result.Processed, result.Settled)
	}
}

func recoverQuotaWindowPanic(stage string) {
	if rec := recover(); rec != nil {
		slog.Error("account_quota_window_worker_panic", "stage", stage, "panic", rec)
	}
}

// -----------------------------------------------------------------------------
// 聚合同步与封存（纯函数，便于单测注入 now）
// -----------------------------------------------------------------------------

type quotaWindowSettleResult struct {
	Processed int // 扫描到的到期行
	Settled   int // 成功封存的行
}

// settleActiveQuotaWindows 以 (window_end, id) 键集游标扫描已到期的 active 记录并逐条封存。
// 封存失败的行留在原位，游标越过它，下一轮再试，不会卡住后面的记录。
func settleActiveQuotaWindows(ctx context.Context, repo AccountQuotaWindowHistoryRepository, now time.Time) (quotaWindowSettleResult, error) {
	var total quotaWindowSettleResult
	var cursor QuotaWindowCursor
	dueBefore := now.Add(-quotaWindowSettleGracePeriod)
	for page := 0; page < quotaWindowSettleMaxPages; page++ {
		rows, err := repo.ListDueQuotaWindowHistory(ctx, dueBefore, cursor, quotaWindowSettlePageSize)
		if err != nil {
			return total, err
		}
		pageResult, err := settleQuotaWindowRows(ctx, repo, rows, now)
		total.Processed += pageResult.Processed
		total.Settled += pageResult.Settled
		if err != nil || len(rows) < quotaWindowSettlePageSize {
			return total, err
		}
		last := rows[len(rows)-1]
		cursor = QuotaWindowCursor{WindowEnd: last.WindowEnd, ID: last.ID}
	}
	return total, nil
}

func settleQuotaWindowRows(
	ctx context.Context,
	repo AccountQuotaWindowHistoryRepository,
	rows []AccountQuotaWindowHistoryRecord,
	now time.Time,
) (quotaWindowSettleResult, error) {
	var result quotaWindowSettleResult
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.Processed++
		if settleQuotaWindowRow(ctx, repo, &rows[i], now) {
			result.Settled++
		}
	}
	return result, nil
}

// settleQuotaWindowRow 聚合并封存一条到期记录；失败只记日志，留待下一轮重试（回写是幂等的）。
func settleQuotaWindowRow(
	ctx context.Context,
	repo AccountQuotaWindowHistoryRepository,
	rec *AccountQuotaWindowHistoryRecord,
	now time.Time,
) bool {
	if !isQuotaWindowSettleDue(rec.WindowEnd, now) {
		return false // 防御：仓储只返回到期行；未到期的期由查询接口实时聚合
	}
	breakdown, err := fetchQuotaWindowBreakdown(ctx, repo, rec, now)
	if err != nil {
		logQuotaWindowSettleFailure("breakdown", rec, err)
		return false
	}
	update := AccountQuotaWindowSnapshotUpdate{
		ID:             rec.ID,
		Totals:         sumQuotaWindowBreakdown(breakdown),
		ModelBreakdown: breakdown,
		Settle:         true,
	}
	if err := repo.UpdateAccountQuotaWindowSnapshot(ctx, update); err != nil {
		logQuotaWindowSettleFailure("update", rec, err)
		return false
	}
	return true
}

// isQuotaWindowSettleDue 窗口结束且超过缓冲期才封存，给异步写入的 usage_logs 留出落库时间。
func isQuotaWindowSettleDue(windowEnd, now time.Time) bool {
	return !now.Before(windowEnd.Add(quotaWindowSettleGracePeriod))
}

func logQuotaWindowSettleFailure(stage string, rec *AccountQuotaWindowHistoryRecord, err error) {
	slog.Warn("account_quota_window_settle_failed",
		"stage", stage,
		"history_id", rec.ID,
		"account_id", rec.AccountID,
		"window_type", rec.WindowType,
		"error", err)
}
