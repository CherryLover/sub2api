package service

import (
	"context"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// ============================================================================
// 调度快照的到期唤醒
// ----------------------------------------------------------------------------
// 分桶重建走 ListSchedulableByGroupIDAndPlatform 一类查询，它们在 SQL 里就把
// 处于时间窗内的账号滤掉（rate_limit_reset_at / overload_until /
// temp_unschedulable_until > NOW()）。写入这些列时有 outbox 事件触发重建，
// 到期时却没有任何事件——账号从分桶里「隐身」，直到下一次与它无关的事件或
// 全量重建（默认 300s）才回来。
//
// 事故 144151：g2 11:15:06.576 被 5s 限流 → outbox 重建把它踢出分桶；
// 11:15:11.6 到期后分桶没人刷新，11:15:17 的选号池里仍然没有它。
//
// 修复——到点把账号当作一次 account_changed 重新处理（重读、重建所在分桶；
// 仍被封锁则顺延下一次）：
//
//	挂表   账号事件（单个 / 批量）   ──► scheduleExpiryRebuild
//	       全量重建（含启动）之前   ──► armWindowedAccounts：列出所有带未来
//	                                     时间窗的账号逐个挂表（重建 SQL 看不见它们）
//	到点   定时器回调只在锁内登记 due 并戳一下 wake 通道，不做任何 I/O
//	处理   outbox worker 协程收到 wake ──► processExpiryWakeups ──► handleAccountEvent
//
// 处理与 outbox 事件在同一个协程里串行：不会用旧读数覆盖 worker 刚写入的新
// 状态；Stop 关闭 waker 后回调全部失效，worker 受 wg 管理，停机后不再有重建。
//
// 每账号至多一个定时器，总数有上限。满员时被拒账号里最早的到期点另挂一个
// 「溢出定时器」，到点请求一次全量重建——全量重建前的挂表会把它们重新纳入。
//
// 模型级冷却（extra.model_rate_limits）不在 SQL 里过滤，选号时现场判定，
// 天然不会陈旧，无需唤醒。
// ============================================================================

const (
	schedulerExpiryWakeSlack     = 250 * time.Millisecond // 越过到期点，保证 SQL 的 <= NOW() 已成立
	schedulerExpiryWakeTimeout   = 10 * time.Second
	schedulerExpiryWakeRetry     = time.Second // 重建失败后的重试间隔
	schedulerExpiryWakeMaxTimers = 4096
)

// schedulerExpiryWaker keeps at most one wake-up timer per account. The zero
// value is inert: it arms nothing until open (Start calls it only when the
// outbox worker that consumes wake-ups runs), so services driven directly in
// tests never fire stray rebuilds.
type schedulerExpiryWaker struct {
	mu       sync.Mutex
	active   bool
	timers   map[int64]*schedulerExpiryTimer
	overflow *schedulerExpiryTimer // 满员后被拒账号中最早的到期点
	due      map[int64]struct{}
	dueFull  bool
	wake     chan struct{}
}

type schedulerExpiryTimer struct {
	at    time.Time
	timer *time.Timer
}

// open lets schedule arm timers.
func (w *schedulerExpiryWaker) open() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.active = true
	if w.wake == nil {
		w.wake = make(chan struct{}, 1)
	}
}

// close stops every pending timer and drops pending work; later schedule
// calls and late timer callbacks are no-ops.
func (w *schedulerExpiryWaker) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.active = false
	for id, t := range w.timers {
		t.timer.Stop()
		delete(w.timers, id)
	}
	if w.overflow != nil {
		w.overflow.timer.Stop()
		w.overflow = nil
	}
	w.due, w.dueFull = nil, false
}

func (w *schedulerExpiryWaker) isActive() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.active
}

// wakeC signals that take has work; nil (blocks forever) before open.
func (w *schedulerExpiryWaker) wakeC() <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.wake
}

// schedule arms a wake-up for accountID at at, replacing one armed for a
// different instant. When the waker is full the account is covered by the
// overflow timer instead, which requests a full rebuild.
func (w *schedulerExpiryWaker) schedule(accountID int64, at time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.active {
		return
	}
	cur, exists := w.timers[accountID]
	if exists && cur.at.Equal(at) {
		return
	}
	if !exists && len(w.timers) >= schedulerExpiryWakeMaxTimers {
		w.armOverflowLocked(at)
		return
	}
	if exists {
		cur.timer.Stop()
	}
	if w.timers == nil {
		w.timers = make(map[int64]*schedulerExpiryTimer)
	}
	entry := &schedulerExpiryTimer{at: at}
	entry.timer = time.AfterFunc(time.Until(at), func() { w.fire(accountID, entry) })
	w.timers[accountID] = entry
}

// armOverflowLocked keeps one timer at the earliest rejected expiry.
func (w *schedulerExpiryWaker) armOverflowLocked(at time.Time) {
	if w.overflow != nil && !at.Before(w.overflow.at) {
		return
	}
	if w.overflow != nil {
		w.overflow.timer.Stop()
	}
	entry := &schedulerExpiryTimer{at: at}
	entry.timer = time.AfterFunc(time.Until(at), func() { w.fireOverflow(entry) })
	w.overflow = entry
}

// fire moves accountID to the due set if entry is still the armed timer.
func (w *schedulerExpiryWaker) fire(accountID int64, entry *schedulerExpiryTimer) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.active || w.timers[accountID] != entry {
		return
	}
	delete(w.timers, accountID)
	if w.due == nil {
		w.due = make(map[int64]struct{})
	}
	w.due[accountID] = struct{}{}
	w.signalLocked()
}

func (w *schedulerExpiryWaker) fireOverflow(entry *schedulerExpiryTimer) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.active || w.overflow != entry {
		return
	}
	w.overflow = nil
	w.dueFull = true
	w.signalLocked()
}

func (w *schedulerExpiryWaker) signalLocked() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// take hands the pending work to the worker and resets it.
func (w *schedulerExpiryWaker) take() (ids []int64, fullRebuild bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id := range w.due {
		ids = append(ids, id)
	}
	fullRebuild = w.dueFull
	w.due, w.dueFull = nil, false
	return ids, fullRebuild
}

// schedulerSnapshotNextExpiry is the earliest future instant at which a
// SQL-filtered time window of a ends; false when none is pending.
func schedulerSnapshotNextExpiry(a *Account, now time.Time) (time.Time, bool) {
	var next time.Time
	for _, until := range []*time.Time{a.RateLimitResetAt, a.OverloadUntil, a.TempUnschedulableUntil} {
		if until != nil && until.After(now) && (next.IsZero() || until.Before(next)) {
			next = *until
		}
	}
	return next, !next.IsZero()
}

// scheduleExpiryRebuild arms a re-check of account for when its earliest
// time window ends, so the buckets it was filtered out of pick it up again.
func (s *SchedulerSnapshotService) scheduleExpiryRebuild(account *Account) {
	if s == nil || account == nil || account.ID <= 0 {
		return
	}
	if until, ok := schedulerSnapshotNextExpiry(account, time.Now()); ok {
		s.expiryWaker.schedule(account.ID, until.Add(schedulerExpiryWakeSlack))
	}
}

// armWindowedAccounts arms every enabled account currently inside a time
// window. Full rebuilds call it first: their SQL cannot see those accounts,
// and listing before the rebuild leaves no gap for a window that ends in
// between.
func (s *SchedulerSnapshotService) armWindowedAccounts() {
	if s == nil || s.accountRepo == nil || !s.expiryWaker.isActive() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), schedulerExpiryWakeTimeout)
	defer cancel()
	platforms := schedulerSnapshotPlatforms()
	accounts, err := s.accountRepo.ListModelAvailabilityCandidates(ctx, nil, platforms[:], true)
	if err != nil {
		logger.LegacyPrintf("service.scheduler_snapshot", "[Scheduler] expiry arm on full rebuild failed: %v", err)
		return
	}
	for i := range accounts {
		s.scheduleExpiryRebuild(&accounts[i])
	}
}

// processExpiryWakeups runs on the outbox worker goroutine, serialized with
// outbox events: it replays account_changed for every due account and runs
// the full rebuild the overflow timer asked for.
func (s *SchedulerSnapshotService) processExpiryWakeups() {
	ids, fullRebuild := s.expiryWaker.take()
	if fullRebuild {
		if err := s.triggerFullRebuild("expiry_overflow"); err != nil {
			logger.LegacyPrintf("service.scheduler_snapshot", "[Scheduler] expiry overflow full rebuild failed: %v", err)
		}
	}
	seen := make(map[batchSeenKey]struct{})
	for _, id := range ids {
		s.rebuildExpiredAccount(id, seen)
	}
}

// rebuildExpiredAccount replays an account_changed event for id; a failure
// is retried shortly through the same serialized path.
func (s *SchedulerSnapshotService) rebuildExpiredAccount(id int64, seen map[batchSeenKey]struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), schedulerExpiryWakeTimeout)
	defer cancel()
	if err := s.handleAccountEvent(ctx, &id, nil, seen); err != nil {
		logger.LegacyPrintf("service.scheduler_snapshot", "[Scheduler] expiry rebuild failed: account=%d err=%v", id, err)
		s.expiryWaker.schedule(id, time.Now().Add(schedulerExpiryWakeRetry))
	}
}
