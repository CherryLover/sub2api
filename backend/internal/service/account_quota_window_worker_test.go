package service

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// quotaWindowRepoStub 是 AccountQuotaWindowHistoryRepository 的内存实现，供 worker / 查询测试共用。
type quotaWindowRepoStub struct {
	mu           sync.Mutex
	observations []AccountQuotaWindowObservation
	updates      []AccountQuotaWindowSnapshotUpdate
	activeRows   []AccountQuotaWindowHistoryRecord
	historyRows  []AccountQuotaWindowHistoryRecord
	breakdowns   map[string][]AccountQuotaWindowModelBreakdown
	breakdownErr map[int64]error
	activeCursor []int64
	upsertPanics int
	written      chan struct{}
	updated      chan struct{}
}

func newQuotaWindowRepoStub() *quotaWindowRepoStub {
	return &quotaWindowRepoStub{
		breakdowns:   map[string][]AccountQuotaWindowModelBreakdown{},
		breakdownErr: map[int64]error{},
		written:      make(chan struct{}, 16),
		updated:      make(chan struct{}, 16),
	}
}

func signalQuotaWindowStub(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func waitQuotaWindowSignal(t *testing.T, ch chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for quota window stub signal")
	}
}

func (s *quotaWindowRepoStub) UpsertAccountQuotaWindowObservation(_ context.Context, obs AccountQuotaWindowObservation) error {
	s.mu.Lock()
	shouldPanic := s.upsertPanics > 0
	if shouldPanic {
		s.upsertPanics--
	} else {
		s.observations = append(s.observations, obs)
	}
	s.mu.Unlock()
	if shouldPanic {
		panic("upsert boom")
	}
	signalQuotaWindowStub(s.written)
	return nil
}

func (s *quotaWindowRepoStub) UpdateAccountQuotaWindowSnapshot(_ context.Context, update AccountQuotaWindowSnapshotUpdate) error {
	s.mu.Lock()
	s.updates = append(s.updates, update)
	s.mu.Unlock()
	signalQuotaWindowStub(s.updated)
	return nil
}

func (s *quotaWindowRepoStub) ListActiveQuotaWindowHistory(_ context.Context, afterID int64, limit int) ([]AccountQuotaWindowHistoryRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.activeCursor = append(s.activeCursor, afterID)
	out := make([]AccountQuotaWindowHistoryRecord, 0, limit)
	for _, row := range s.activeRows {
		if row.ID > afterID && len(out) < limit {
			out = append(out, row)
		}
	}
	return out, nil
}

func (s *quotaWindowRepoStub) ListAccountQuotaWindowHistory(_ context.Context, _ int64, windowType string, _ int) ([]AccountQuotaWindowHistoryRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AccountQuotaWindowHistoryRecord, 0, len(s.historyRows))
	for _, row := range s.historyRows {
		if windowType == "" || row.WindowType == windowType {
			out = append(out, row)
		}
	}
	return out, nil
}

func (s *quotaWindowRepoStub) GetAccountWindowModelBreakdown(_ context.Context, accountID int64, startTime, _ time.Time) ([]AccountQuotaWindowModelBreakdown, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.breakdownErr[accountID]; err != nil {
		return nil, err
	}
	return s.breakdowns[startTime.UTC().Format(time.RFC3339)], nil
}

func (s *quotaWindowRepoStub) snapshotObservations() []AccountQuotaWindowObservation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]AccountQuotaWindowObservation(nil), s.observations...)
}

func newStartedQuotaWindowWorker(t *testing.T, repo *quotaWindowRepoStub) *AccountQuotaWindowWorker {
	t.Helper()
	worker := NewAccountQuotaWindowWorker(repo)
	worker.initialDelay = time.Hour
	worker.Start()
	t.Cleanup(worker.Stop)
	return worker
}

func TestAccountQuotaWindowWorker_WritesAndSkipsRedundantObservations(t *testing.T) {
	repo := newQuotaWindowRepoStub()
	worker := newStartedQuotaWindowWorker(t, repo)
	end := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	base := AccountQuotaWindowObservation{AccountID: 1, WindowType: QuotaWindowType5h, WindowEnd: end, Utilization: 40}
	drifted := base
	drifted.WindowEnd = end.Add(time.Second) // 同一期内的锚点抖动
	raised := base
	raised.Utilization = 55

	worker.Enqueue(base, drifted, raised)
	waitQuotaWindowSignal(t, repo.written)
	waitQuotaWindowSignal(t, repo.written)

	got := repo.snapshotObservations()
	require.Len(t, got, 2)
	require.InDelta(t, 40, got[0].Utilization, 1e-9)
	require.InDelta(t, 55, got[1].Utilization, 1e-9)
}

func TestAccountQuotaWindowWorker_ObservePauseAlwaysMarksPause(t *testing.T) {
	repo := newQuotaWindowRepoStub()
	worker := newStartedQuotaWindowWorker(t, repo)
	account := &Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	resetsAt := time.Now().UTC().Add(2 * time.Hour)

	worker.Enqueue(buildQuotaWindowObservations(account, &UsageInfo{
		FiveHour: &UsageProgress{Utilization: 96, ResetsAt: &resetsAt},
	}, time.Now().UTC())...)
	worker.ObservePause(account, QuotaWindowType5h, resetsAt, 96)
	worker.ObservePause(account, "7d_oi", resetsAt, 96) // 未知窗口类型直接忽略
	waitQuotaWindowSignal(t, repo.written)
	waitQuotaWindowSignal(t, repo.written)

	got := repo.snapshotObservations()
	require.Len(t, got, 2)
	require.False(t, got[0].PauseTriggered)
	require.True(t, got[1].PauseTriggered)
	require.Equal(t, PlatformOpenAI, got[1].Platform)
}

func TestAccountQuotaWindowWorker_RecoversFromPanic(t *testing.T) {
	repo := newQuotaWindowRepoStub()
	repo.upsertPanics = 1
	worker := newStartedQuotaWindowWorker(t, repo)
	end := time.Now().UTC().Add(time.Hour)

	worker.Enqueue(
		AccountQuotaWindowObservation{AccountID: 1, WindowType: QuotaWindowType5h, WindowEnd: end, Utilization: 10},
		AccountQuotaWindowObservation{AccountID: 2, WindowType: QuotaWindowType5h, WindowEnd: end, Utilization: 20},
	)
	waitQuotaWindowSignal(t, repo.written)

	got := repo.snapshotObservations()
	require.Len(t, got, 1)
	require.Equal(t, int64(2), got[0].AccountID)
}

func TestAccountQuotaWindowWorker_EnqueueDropsWhenQueueFull(t *testing.T) {
	worker := NewAccountQuotaWindowWorker(newQuotaWindowRepoStub())
	worker.queue = make(chan AccountQuotaWindowObservation, 1)

	worker.Enqueue(AccountQuotaWindowObservation{AccountID: 1}, AccountQuotaWindowObservation{AccountID: 2}, AccountQuotaWindowObservation{AccountID: 3})

	require.Equal(t, int64(2), worker.dropped.Load())
	worker.logSettlePass(quotaWindowSettleResult{}, nil)
	require.Zero(t, worker.dropped.Load())
}

func TestAccountQuotaWindowWorker_LifecycleIsNilAndIdempotentSafe(t *testing.T) {
	var nilWorker *AccountQuotaWindowWorker
	require.NotPanics(t, func() {
		nilWorker.Start()
		nilWorker.Enqueue(AccountQuotaWindowObservation{AccountID: 1})
		nilWorker.ObservePause(&Account{ID: 1}, QuotaWindowType5h, time.Now(), 1)
		nilWorker.Stop()
	})

	unstarted := NewAccountQuotaWindowWorker(newQuotaWindowRepoStub())
	require.NotPanics(t, func() {
		unstarted.Stop()
		unstarted.Stop()
		unstarted.Enqueue(AccountQuotaWindowObservation{AccountID: 1})
	})

	noRepo := NewAccountQuotaWindowWorker(nil)
	noRepo.Start()
	noRepo.Stop()
}

func TestAccountQuotaWindowWorker_SettleLoopRunsAfterInitialDelay(t *testing.T) {
	repo := newQuotaWindowRepoStub()
	end := time.Now().UTC().Add(-time.Hour)
	repo.activeRows = []AccountQuotaWindowHistoryRecord{
		{ID: 1, AccountID: 5, WindowType: QuotaWindowType5h, WindowStart: end.Add(-5 * time.Hour), WindowEnd: end, Status: QuotaWindowStatusActive},
	}
	worker := NewAccountQuotaWindowWorker(repo)
	worker.initialDelay = time.Millisecond
	worker.Start()
	t.Cleanup(worker.Stop)

	waitQuotaWindowSignal(t, repo.updated)

	repo.mu.Lock()
	defer repo.mu.Unlock()
	require.True(t, repo.updates[0].Settle)
	require.Equal(t, int64(1), repo.updates[0].ID)
}

func TestSettleActiveQuotaWindows_GracePeriodAndTotals(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 5, 0, 0, time.UTC)
	expiredEnd := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) // 已过 5m > 2m 缓冲 -> 封存
	inGraceEnd := time.Date(2026, 12, 9, 10, 4, 0, 0, time.UTC) // 仅过 1m -> 只刷新
	activeEnd := time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)  // 未到期 -> 只刷新

	repo := newQuotaWindowRepoStub()
	for i, end := range []time.Time{expiredEnd, inGraceEnd, activeEnd} {
		start := end.Add(-5 * time.Hour)
		repo.activeRows = append(repo.activeRows, AccountQuotaWindowHistoryRecord{
			ID: int64(i + 1), AccountID: 10, WindowType: QuotaWindowType5h, WindowStart: start, WindowEnd: end, Status: QuotaWindowStatusActive,
		})
		repo.breakdowns[start.Format(time.RFC3339)] = []AccountQuotaWindowModelBreakdown{
			{Model: "gpt-5", Requests: 20, TotalTokens: 40000, InputTokens: 25000, OutputTokens: 15000, Cost: 2.0, UserCost: 2.4},
			{Model: "gpt-5-mini", Requests: 5, TotalTokens: 1000, CacheReadTokens: 1000, Cost: 0.1, UserCost: 0.2},
		}
	}

	result, err := settleActiveQuotaWindows(context.Background(), repo, now)
	require.NoError(t, err)
	require.Equal(t, quotaWindowSettleResult{Processed: 3, Settled: 1}, result)

	require.Len(t, repo.updates, 3)
	require.True(t, repo.updates[0].Settle)
	require.False(t, repo.updates[1].Settle)
	require.False(t, repo.updates[2].Settle)
	totals := repo.updates[0].Totals
	require.Equal(t, int64(25), totals.TotalRequests)
	require.Equal(t, int64(41000), totals.TotalTokens)
	require.Equal(t, int64(1000), totals.CacheReadTokens)
	require.InDelta(t, 2.1, totals.TotalCost, 1e-9)
	require.InDelta(t, 2.6, totals.TotalUserCost, 1e-9)
	require.Len(t, repo.updates[0].ModelBreakdown, 2)
}

func TestSettleActiveQuotaWindows_PaginatesAndSkipsFailedRows(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	end := now.Add(-time.Hour)
	repo := newQuotaWindowRepoStub()
	total := quotaWindowSettlePageSize*2 + 5
	for i := 1; i <= total; i++ {
		repo.activeRows = append(repo.activeRows, AccountQuotaWindowHistoryRecord{
			ID: int64(i), AccountID: int64(i), WindowType: QuotaWindowType5h, WindowStart: end.Add(-5 * time.Hour), WindowEnd: end, Status: QuotaWindowStatusActive,
		})
	}
	repo.breakdownErr[7] = errors.New("db down")

	result, err := settleActiveQuotaWindows(context.Background(), repo, now)
	require.NoError(t, err)
	require.Equal(t, total-1, result.Processed)
	require.Equal(t, total-1, result.Settled)
	require.Equal(t, []int64{0, quotaWindowSettlePageSize, quotaWindowSettlePageSize * 2}, repo.activeCursor)

	ids := make([]int64, 0, len(repo.updates))
	for _, u := range repo.updates {
		ids = append(ids, u.ID)
	}
	require.True(t, sort.SliceIsSorted(ids, func(i, j int) bool { return ids[i] < ids[j] }))
	require.NotContains(t, ids, int64(7))
}

func TestSettleActiveQuotaWindows_StopsOnCanceledContext(t *testing.T) {
	repo := newQuotaWindowRepoStub()
	repo.activeRows = []AccountQuotaWindowHistoryRecord{{ID: 1, AccountID: 1, WindowType: QuotaWindowType5h, Status: QuotaWindowStatusActive}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := settleActiveQuotaWindows(ctx, repo, time.Now().UTC())
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, result.Processed)
	require.Empty(t, repo.updates)
}
