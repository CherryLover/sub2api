package service

// =============================================================================
// GrokQuotaObserver —— grok_quota_observations 的唯一写入者
// -----------------------------------------------------------------------------
//   Observe (请求路径)  : 构建观测 → 非阻塞投递有界队列；满则丢弃计数，绝不阻塞或失败请求
//   write loop          : 单协程采样 → 攒批（200 条或 2s）→ 一条多值 INSERT
//   cleanup loop        : 每日分批删除 30 天前的数据
//   List                : 管理端只读查询
// 生命周期：wire 构造即 Start，provideCleanup 中 Stop（退出前冲刷剩余批次）。
// =============================================================================

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	grokObservationQueueSize           = 4096
	grokObservationBatchSize           = 200
	grokObservationFlushInterval       = 2 * time.Second
	grokObservationWriteTimeout        = 5 * time.Second
	grokObservationRetention           = 30 * 24 * time.Hour
	grokObservationCleanupInterval     = 24 * time.Hour
	grokObservationCleanupInitialDelay = 10 * time.Minute
	grokObservationCleanupTimeout      = 10 * time.Minute
	grokObservationCleanupBatchSize    = 5000

	GrokQuotaObservationDefaultLimit = 500
	GrokQuotaObservationMaxLimit     = 5000
)

// GrokQuotaObserver 异步采集 Grok 额度观测并提供只读查询。
type GrokQuotaObserver struct {
	repo    GrokQuotaObservationRepository
	queue   chan GrokQuotaObservation
	sampler *grokObservationSampler // 仅 write loop 访问
	dropped atomic.Int64

	flushInterval       time.Duration
	cleanupInterval     time.Duration
	cleanupInitialDelay time.Duration

	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	startOnce sync.Once
	stopOnce  sync.Once
}

// NewGrokQuotaObserver 创建 observer；repo 为 nil 时 Start 为空操作，Observe 仍安全。
func NewGrokQuotaObserver(repo GrokQuotaObservationRepository) *GrokQuotaObserver {
	ctx, cancel := context.WithCancel(context.Background())
	return &GrokQuotaObserver{
		repo:                repo,
		queue:               make(chan GrokQuotaObservation, grokObservationQueueSize),
		sampler:             newGrokObservationSampler(grokObservationSampleInterval),
		flushInterval:       grokObservationFlushInterval,
		cleanupInterval:     grokObservationCleanupInterval,
		cleanupInitialDelay: grokObservationCleanupInitialDelay,
		ctx:                 ctx,
		cancel:              cancel,
	}
}

// Start 启动写入与清理两个后台协程（幂等）。
func (o *GrokQuotaObserver) Start() {
	if o == nil || o.repo == nil {
		return
	}
	o.startOnce.Do(func() {
		o.wg.Add(2)
		go o.runWriteLoop()
		go o.runCleanupLoop()
	})
}

// Stop 取消后台协程并等待退出（幂等，未 Start 时也安全）。
func (o *GrokQuotaObserver) Stop() {
	if o == nil {
		return
	}
	o.stopOnce.Do(func() {
		o.cancel()
		o.wg.Wait()
	})
}

// observe 网关钩子：构建并投递一条观测。nil receiver 安全。
func (o *GrokQuotaObserver) observe(in grokQuotaObservationInput) {
	if o == nil {
		return
	}
	if obs, ok := buildGrokQuotaObservation(in, time.Now()); ok {
		o.enqueue(obs)
	}
}

// enqueue 非阻塞投递；队列满时丢弃并计数，下次冲刷时汇总告警。
func (o *GrokQuotaObserver) enqueue(obs GrokQuotaObservation) {
	select {
	case o.queue <- obs:
	default:
		o.dropped.Add(1)
	}
}

// -----------------------------------------------------------------------------
// write loop
// -----------------------------------------------------------------------------

func (o *GrokQuotaObserver) runWriteLoop() {
	defer o.wg.Done()
	ticker := time.NewTicker(o.flushInterval)
	defer ticker.Stop()
	batch := make([]GrokQuotaObservation, 0, grokObservationBatchSize)
	for {
		select {
		case <-o.ctx.Done():
			o.flush(o.drainQueue(batch))
			return
		case obs := <-o.queue:
			batch = o.collect(batch, obs)
		case <-ticker.C:
			batch = o.flush(batch)
		}
	}
}

func (o *GrokQuotaObserver) collect(batch []GrokQuotaObservation, obs GrokQuotaObservation) []GrokQuotaObservation {
	if !o.sampler.admit(obs) {
		return batch
	}
	batch = append(batch, obs)
	if len(batch) >= grokObservationBatchSize {
		return o.flush(batch)
	}
	return batch
}

// drainQueue 退出前把队列里剩余的观测收进批次（仍经过采样）。
func (o *GrokQuotaObserver) drainQueue(batch []GrokQuotaObservation) []GrokQuotaObservation {
	for {
		select {
		case obs := <-o.queue:
			batch = o.collect(batch, obs)
		default:
			return batch
		}
	}
}

// flush 写入一批并返回清空后的切片；失败只记日志，观测数据允许丢失。
func (o *GrokQuotaObserver) flush(batch []GrokQuotaObservation) []GrokQuotaObservation {
	defer recoverGrokObserverPanic("flush")
	if dropped := o.dropped.Swap(0); dropped > 0 {
		slog.Warn("grok_quota_observations_dropped", "count", dropped)
	}
	if len(batch) == 0 {
		return batch
	}
	// 用独立 ctx：Stop 取消 o.ctx 后仍要把最后一批写完。
	ctx, cancel := context.WithTimeout(context.Background(), grokObservationWriteTimeout)
	defer cancel()
	if err := o.repo.InsertGrokQuotaObservations(ctx, batch); err != nil {
		slog.Warn("grok_quota_observations_insert_failed", "rows", len(batch), "error", err)
	}
	return batch[:0]
}

// -----------------------------------------------------------------------------
// cleanup loop
// -----------------------------------------------------------------------------

func (o *GrokQuotaObserver) runCleanupLoop() {
	defer o.wg.Done()
	timer := time.NewTimer(o.cleanupInitialDelay)
	defer timer.Stop()
	for {
		select {
		case <-o.ctx.Done():
			return
		case <-timer.C:
			o.runCleanupPass(time.Now())
			timer.Reset(o.cleanupInterval)
		}
	}
}

func (o *GrokQuotaObserver) runCleanupPass(now time.Time) {
	defer recoverGrokObserverPanic("cleanup")
	ctx, cancel := context.WithTimeout(o.ctx, grokObservationCleanupTimeout)
	defer cancel()
	deleted, err := o.repo.DeleteGrokQuotaObservationsBefore(ctx, now.Add(-grokObservationRetention), grokObservationCleanupBatchSize)
	if err != nil && !errors.Is(err, context.Canceled) {
		slog.Warn("grok_quota_observations_cleanup_failed", "deleted", deleted, "error", err)
		return
	}
	if deleted > 0 {
		slog.Info("grok_quota_observations_cleanup", "deleted", deleted)
	}
}

func recoverGrokObserverPanic(stage string) {
	if rec := recover(); rec != nil {
		slog.Error("grok_quota_observer_panic", "stage", stage, "panic", rec)
	}
}

// -----------------------------------------------------------------------------
// query
// -----------------------------------------------------------------------------

// List 按 observed_at 倒序返回观测；Limit 为 0 取默认值，超出上限截断。
func (o *GrokQuotaObserver) List(ctx context.Context, filter GrokQuotaObservationFilter) ([]GrokQuotaObservation, error) {
	if o == nil || o.repo == nil {
		return nil, infraerrors.ServiceUnavailable("GROK_QUOTA_OBSERVATIONS_UNAVAILABLE", "grok quota observations unavailable")
	}
	if filter.Since != nil && filter.Until != nil && !filter.Since.Before(*filter.Until) {
		return nil, infraerrors.BadRequest("GROK_QUOTA_OBSERVATIONS_INVALID_RANGE", "since must be earlier than until")
	}
	filter.Limit = clampGrokObservationLimit(filter.Limit)
	rows, err := o.repo.ListGrokQuotaObservations(ctx, filter)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []GrokQuotaObservation{}
	}
	return rows, nil
}

func clampGrokObservationLimit(limit int) int {
	if limit <= 0 {
		return GrokQuotaObservationDefaultLimit
	}
	return min(limit, GrokQuotaObservationMaxLimit)
}
