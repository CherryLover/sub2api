//go:build unit

package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func schedulerExpiryPending(w *schedulerExpiryWaker) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.timers)
}

// waitExpiryWake blocks until the waker signals work, or fails the test.
func waitExpiryWake(t *testing.T, w *schedulerExpiryWaker) {
	t.Helper()
	select {
	case <-w.wakeC():
	case <-time.After(2 * time.Second):
		t.Fatal("expiry waker never signalled")
	}
}

// expiryRepoStub serves the windowed-account listing and per-account reads.
type expiryRepoStub struct {
	AccountRepository
	mu       sync.Mutex
	windowed []Account
	listErr  error
	reads    []int64
	readErr  error
}

func (r *expiryRepoStub) ListModelAvailabilityCandidates(_ context.Context, groupID *int64, _ []string, includeGrouped bool) ([]Account, error) {
	if groupID != nil || !includeGrouped {
		return nil, errors.New("expiry arm must scan every account")
	}
	return r.windowed, r.listErr
}

func (r *expiryRepoStub) GetByID(_ context.Context, id int64) (*Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads = append(r.reads, id)
	if r.readErr != nil {
		return nil, r.readErr
	}
	return &Account{ID: id}, nil
}

func (r *expiryRepoStub) readIDs() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int64(nil), r.reads...)
}

func TestSchedulerSnapshotNextExpiryPicksEarliestFutureWindow(t *testing.T) {
	now := time.Date(2026, 12, 10, 3, 15, 6, 0, time.UTC)
	past := now.Add(-time.Second)
	rate := now.Add(5 * time.Second)
	temp := now.Add(3 * time.Second)
	overload := now.Add(time.Minute)

	next, ok := schedulerSnapshotNextExpiry(&Account{RateLimitResetAt: &rate, TempUnschedulableUntil: &temp, OverloadUntil: &overload}, now)
	require.True(t, ok)
	require.Equal(t, temp, next)

	_, ok = schedulerSnapshotNextExpiry(&Account{RateLimitResetAt: &past}, now)
	require.False(t, ok, "an expired window needs no wake-up")
	_, ok = schedulerSnapshotNextExpiry(&Account{}, now)
	require.False(t, ok)
}

func TestSchedulerExpiryWakerInertUntilOpen(t *testing.T) {
	var w schedulerExpiryWaker
	w.schedule(1, time.Now().Add(time.Hour))
	require.Zero(t, schedulerExpiryPending(&w))
	require.Nil(t, w.wakeC())
}

// ---------------------------------------------------------------------------
// (a) 全量重建（含启动）前挂表
// ---------------------------------------------------------------------------

func TestSchedulerFullRebuildArmsWindowedAccountsFirst(t *testing.T) {
	future := time.Now().Add(time.Hour)
	past := time.Now().Add(-time.Hour)
	repo := &expiryRepoStub{windowed: []Account{
		{ID: 1, TempUnschedulableUntil: &future},
		{ID: 2, TempUnschedulableUntil: &past},
		{ID: 3},
	}}
	svc := &SchedulerSnapshotService{accountRepo: repo}
	svc.expiryWaker.open()
	defer svc.expiryWaker.close()

	armedBeforeRun := -1
	require.NoError(t, svc.coalesceFullRebuild(func() error {
		armedBeforeRun = schedulerExpiryPending(&svc.expiryWaker)
		return nil
	}))
	require.Equal(t, 1, armedBeforeRun, "listing precedes the rebuild query, leaving no gap")
	require.True(t, svc.expiryWaker.timers[1].at.Equal(future.Add(schedulerExpiryWakeSlack)))
}

func TestSchedulerFullRebuildArmSkippedWhenInactiveOrFailing(t *testing.T) {
	svc := &SchedulerSnapshotService{accountRepo: &expiryRepoStub{listErr: errors.New("boom")}}
	svc.armWindowedAccounts() // inactive: must not even query
	svc.expiryWaker.open()
	defer svc.expiryWaker.close()
	svc.armWindowedAccounts()
	require.Zero(t, schedulerExpiryPending(&svc.expiryWaker))
}

// ---------------------------------------------------------------------------
// (b) 到点只登记，由 worker 串行处理
// ---------------------------------------------------------------------------

func TestSchedulerExpiryFireDefersWorkToWorker(t *testing.T) {
	repo := &expiryRepoStub{}
	svc := &SchedulerSnapshotService{accountRepo: repo}
	svc.expiryWaker.open()
	defer svc.expiryWaker.close()

	svc.expiryWaker.schedule(29, time.Now().Add(10*time.Millisecond))
	waitExpiryWake(t, &svc.expiryWaker)
	require.Empty(t, repo.readIDs(), "the timer callback itself performs no I/O")
	require.Zero(t, schedulerExpiryPending(&svc.expiryWaker))

	svc.processExpiryWakeups()
	require.Equal(t, []int64{29}, repo.readIDs())
	ids, full := svc.expiryWaker.take()
	require.Empty(t, ids, "processing drains the due set")
	require.False(t, full)
}

func TestSchedulerExpiryRearmReplacesAndRetriesOnFailure(t *testing.T) {
	repo := &expiryRepoStub{readErr: errors.New("db down")}
	svc := &SchedulerSnapshotService{accountRepo: repo}
	svc.expiryWaker.open()
	defer svc.expiryWaker.close()

	svc.expiryWaker.schedule(1, time.Now().Add(time.Hour))
	svc.expiryWaker.schedule(1, time.Now().Add(10*time.Millisecond))
	require.Equal(t, 1, schedulerExpiryPending(&svc.expiryWaker), "one timer per account")
	waitExpiryWake(t, &svc.expiryWaker)

	svc.processExpiryWakeups()
	require.Equal(t, []int64{1}, repo.readIDs())
	require.Equal(t, 1, schedulerExpiryPending(&svc.expiryWaker), "failed rebuild re-arms a retry")
}

// ---------------------------------------------------------------------------
// (c) Stop 之后回调失效
// ---------------------------------------------------------------------------

func TestSchedulerExpiryCallbacksAfterCloseAreNoops(t *testing.T) {
	var w schedulerExpiryWaker
	w.open()
	w.schedule(1, time.Now().Add(20*time.Millisecond))
	wake := w.wakeC()
	w.close()
	time.Sleep(60 * time.Millisecond)

	select {
	case <-wake:
		t.Fatal("closed waker must not signal")
	default:
	}
	ids, full := w.take()
	require.Empty(t, ids)
	require.False(t, full)
	w.schedule(2, time.Now())
	require.Zero(t, schedulerExpiryPending(&w), "schedule after close is a no-op")
}

func TestSchedulerSnapshotServiceStopsExpiryWithWorker(t *testing.T) {
	svc := &SchedulerSnapshotService{stopCh: make(chan struct{})}
	svc.expiryWaker.open()
	svc.expiryWaker.schedule(1, time.Now().Add(time.Hour))
	svc.Stop()
	require.False(t, svc.expiryWaker.isActive())
	require.Zero(t, schedulerExpiryPending(&svc.expiryWaker))
}

// ---------------------------------------------------------------------------
// (d) 满员回退：溢出定时器请求全量重建
// ---------------------------------------------------------------------------

func TestSchedulerExpiryOverflowRequestsFullRebuild(t *testing.T) {
	var w schedulerExpiryWaker
	w.open()
	defer w.close()
	far := time.Now().Add(time.Hour)
	for id := int64(1); id <= schedulerExpiryWakeMaxTimers; id++ {
		w.schedule(id, far)
	}
	w.schedule(schedulerExpiryWakeMaxTimers+1, far.Add(time.Hour))
	w.schedule(schedulerExpiryWakeMaxTimers+2, time.Now().Add(10*time.Millisecond))
	require.Equal(t, schedulerExpiryWakeMaxTimers, schedulerExpiryPending(&w), "bounded")
	w.schedule(1, far.Add(time.Second))
	require.Equal(t, schedulerExpiryWakeMaxTimers, schedulerExpiryPending(&w), "re-arming an existing account still works")

	waitExpiryWake(t, &w)
	ids, full := w.take()
	require.Empty(t, ids)
	require.True(t, full, "earliest rejected expiry triggers the full-rebuild fallback")
}

type expiryCacheStub struct {
	SchedulerCache
	err error
}

func (c expiryCacheStub) ListBuckets(context.Context) ([]SchedulerBucket, error) { return nil, c.err }

func TestSchedulerExpiryOverflowRunsFullRebuild(t *testing.T) {
	listErr := errors.New("bucket registry down")
	svc := &SchedulerSnapshotService{cache: expiryCacheStub{err: listErr}}
	svc.expiryWaker.open()
	defer svc.expiryWaker.close()
	svc.expiryWaker.mu.Lock()
	svc.expiryWaker.dueFull = true
	svc.expiryWaker.mu.Unlock()

	svc.processExpiryWakeups()
	require.Equal(t, uint64(1), svc.fullRebuildCompleted, "overflow ran one full rebuild")
	require.ErrorIs(t, svc.fullRebuildLastErr, listErr)
}
