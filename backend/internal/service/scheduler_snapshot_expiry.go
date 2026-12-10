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
// 修复：处理账号事件时，若账号带着未来到期的时间窗，按最早的到期时刻挂一个
// 定时器，到点把该账号当作一次 account_changed 重新处理（重读、重建所在
// 分桶；仍被封锁则顺延下一次）。每账号至多一个定时器，总数有上限，超出时
// 退回全量重建兜底；进程重启丢失的定时器由启动时的全量重建覆盖。
//
// 模型级冷却（extra.model_rate_limits）不在 SQL 里过滤，选号时现场判定，
// 天然不会陈旧，无需唤醒。
// ============================================================================

const (
	schedulerExpiryWakeSlack     = 250 * time.Millisecond // 越过到期点，保证 SQL 的 <= NOW() 已成立
	schedulerExpiryWakeTimeout   = 10 * time.Second
	schedulerExpiryWakeMaxTimers = 4096
)

// schedulerExpiryWaker keeps at most one wake-up timer per account. The zero
// value is inert: it arms nothing until open (called by Start), so services
// driven directly in tests never fire stray rebuilds.
type schedulerExpiryWaker struct {
	mu     sync.Mutex
	timers map[int64]*schedulerExpiryTimer
	active bool
}

type schedulerExpiryTimer struct {
	at    time.Time
	timer *time.Timer
}

// schedule arms fire for accountID at at, replacing a timer armed for a
// different instant. Returns false when the waker is inactive or full.
func (w *schedulerExpiryWaker) schedule(accountID int64, at time.Time, fire func()) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	cur, exists := w.timers[accountID]
	if exists && cur.at.Equal(at) {
		return true
	}
	if !w.active || (!exists && len(w.timers) >= schedulerExpiryWakeMaxTimers) {
		return false
	}
	if exists {
		cur.timer.Stop()
	}
	if w.timers == nil {
		w.timers = make(map[int64]*schedulerExpiryTimer)
	}
	entry := &schedulerExpiryTimer{at: at}
	entry.timer = time.AfterFunc(time.Until(at), func() {
		if w.release(accountID, entry) {
			fire()
		}
	})
	w.timers[accountID] = entry
	return true
}

// release drops the entry if it is still the armed one; false when it was
// replaced or the waker closed meanwhile.
func (w *schedulerExpiryWaker) release(accountID int64, entry *schedulerExpiryTimer) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	cur, ok := w.timers[accountID]
	if !ok || cur != entry || !w.active {
		return false
	}
	delete(w.timers, accountID)
	return true
}

// open lets schedule arm timers.
func (w *schedulerExpiryWaker) open() {
	w.mu.Lock()
	w.active = true
	w.mu.Unlock()
}

// close stops every pending timer; later schedule calls are no-ops.
func (w *schedulerExpiryWaker) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.active = false
	for id, t := range w.timers {
		t.timer.Stop()
		delete(w.timers, id)
	}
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
	until, ok := schedulerSnapshotNextExpiry(account, time.Now())
	if !ok {
		return
	}
	id := account.ID
	_ = s.expiryWaker.schedule(id, until.Add(schedulerExpiryWakeSlack), func() { s.rebuildExpiredAccount(id) })
}

// rebuildExpiredAccount replays an account_changed event for id.
func (s *SchedulerSnapshotService) rebuildExpiredAccount(id int64) {
	ctx, cancel := context.WithTimeout(context.Background(), schedulerExpiryWakeTimeout)
	defer cancel()
	if err := s.handleAccountEvent(ctx, &id, nil, make(map[batchSeenKey]struct{})); err != nil {
		logger.LegacyPrintf("service.scheduler_snapshot", "[Scheduler] expiry rebuild failed: account=%d err=%v", id, err)
	}
}
