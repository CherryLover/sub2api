//go:build unit

package service

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func schedulerExpiryPending(w *schedulerExpiryWaker) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.timers)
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
	require.False(t, w.schedule(1, time.Now().Add(time.Hour), func() {}))
	require.Zero(t, schedulerExpiryPending(&w))
}

func TestSchedulerExpiryWakerFiresOnceForLatestArm(t *testing.T) {
	var w schedulerExpiryWaker
	w.open()
	defer w.close()

	var stale, fresh atomic.Int32
	require.True(t, w.schedule(1, time.Now().Add(time.Hour), func() { stale.Add(1) }))
	require.True(t, w.schedule(1, time.Now().Add(20*time.Millisecond), func() { fresh.Add(1) }), "re-arm replaces the old timer")
	require.Equal(t, 1, schedulerExpiryPending(&w), "one timer per account")

	require.Eventually(t, func() bool { return fresh.Load() == 1 }, 2*time.Second, 5*time.Millisecond)
	require.Zero(t, stale.Load())
	require.Zero(t, schedulerExpiryPending(&w), "fired timer releases its slot")
}

func TestSchedulerExpiryWakerCloseStopsPending(t *testing.T) {
	var w schedulerExpiryWaker
	w.open()
	var fired atomic.Int32
	require.True(t, w.schedule(1, time.Now().Add(30*time.Millisecond), func() { fired.Add(1) }))
	w.close()
	time.Sleep(80 * time.Millisecond)
	require.Zero(t, fired.Load())
	require.False(t, w.schedule(2, time.Now().Add(time.Millisecond), func() { fired.Add(1) }))
}

func TestSchedulerExpiryWakerIsBounded(t *testing.T) {
	var w schedulerExpiryWaker
	w.open()
	defer w.close()
	far := time.Now().Add(time.Hour)
	for id := int64(1); id <= schedulerExpiryWakeMaxTimers; id++ {
		require.True(t, w.schedule(id, far, func() {}))
	}
	require.False(t, w.schedule(schedulerExpiryWakeMaxTimers+1, far, func() {}), "full: fall back to the periodic full rebuild")
	require.True(t, w.schedule(1, far.Add(time.Second), func() {}), "re-arming an existing account still works")
}

func TestSchedulerSnapshotServiceArmsExpiryOnlyWhenStarted(t *testing.T) {
	until := time.Now().Add(time.Hour)
	account := &Account{ID: 29, RateLimitResetAt: &until}

	idle := &SchedulerSnapshotService{}
	idle.scheduleExpiryRebuild(account)
	require.Zero(t, schedulerExpiryPending(&idle.expiryWaker))

	running := &SchedulerSnapshotService{}
	running.expiryWaker.open()
	defer running.expiryWaker.close()
	running.scheduleExpiryRebuild(account)
	require.Equal(t, 1, schedulerExpiryPending(&running.expiryWaker))
	require.True(t, running.expiryWaker.timers[29].at.Equal(until.Add(schedulerExpiryWakeSlack)))
}
