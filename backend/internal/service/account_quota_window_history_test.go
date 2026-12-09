package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type quotaWindowHistoryRepoStub struct {
	UsageLogRepository

	mu           sync.Mutex
	observations []AccountQuotaWindowObservation
	updates      []AccountQuotaWindowSnapshotUpdate
	activeRows   []AccountQuotaWindowHistoryRecord
	historyRows  []AccountQuotaWindowHistoryRecord
	breakdowns   map[string][]AccountQuotaWindowModelBreakdown
	obsDoneCh    chan struct{}
}

func (s *quotaWindowHistoryRepoStub) UpsertAccountQuotaWindowObservation(_ context.Context, obs AccountQuotaWindowObservation) error {
	s.mu.Lock()
	s.observations = append(s.observations, obs)
	ch := s.obsDoneCh
	s.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return nil
}

func (s *quotaWindowHistoryRepoStub) UpdateAccountQuotaWindowSnapshot(_ context.Context, update AccountQuotaWindowSnapshotUpdate) error {
	s.mu.Lock()
	s.updates = append(s.updates, update)
	s.mu.Unlock()
	return nil
}

func (s *quotaWindowHistoryRepoStub) ListActiveQuotaWindowHistory(_ context.Context, _ int) ([]AccountQuotaWindowHistoryRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AccountQuotaWindowHistoryRecord, len(s.activeRows))
	copy(out, s.activeRows)
	return out, nil
}

func (s *quotaWindowHistoryRepoStub) ListAccountQuotaWindowHistory(_ context.Context, _ int64, windowType string, _ int) ([]AccountQuotaWindowHistoryRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AccountQuotaWindowHistoryRecord, 0, len(s.historyRows))
	for _, row := range s.historyRows {
		if windowType != "" && row.WindowType != windowType {
			continue
		}
		out = append(out, row)
	}
	return out, nil
}

func (s *quotaWindowHistoryRepoStub) GetAccountWindowModelBreakdown(_ context.Context, _ int64, startTime, _ time.Time) ([]AccountQuotaWindowModelBreakdown, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.breakdowns == nil {
		return []AccountQuotaWindowModelBreakdown{}, nil
	}
	key := startTime.UTC().Format(time.RFC3339)
	if items, ok := s.breakdowns[key]; ok {
		return items, nil
	}
	return []AccountQuotaWindowModelBreakdown{}, nil
}

type quotaWindowCleanupRepoStub struct {
	UsageCleanupRepository
	inner *quotaWindowHistoryRepoStub
}

func (s *quotaWindowCleanupRepoStub) ListActiveQuotaWindowHistory(ctx context.Context, limit int) ([]AccountQuotaWindowHistoryRecord, error) {
	return s.inner.ListActiveQuotaWindowHistory(ctx, limit)
}

func (s *quotaWindowCleanupRepoStub) GetAccountWindowModelBreakdown(ctx context.Context, accountID int64, startTime, endTime time.Time) ([]AccountQuotaWindowModelBreakdown, error) {
	return s.inner.GetAccountWindowModelBreakdown(ctx, accountID, startTime, endTime)
}

func (s *quotaWindowCleanupRepoStub) UpdateAccountQuotaWindowSnapshot(ctx context.Context, update AccountQuotaWindowSnapshotUpdate) error {
	return s.inner.UpdateAccountQuotaWindowSnapshot(ctx, update)
}

func TestSupportsQuotaWindowHistory(t *testing.T) {
	require.False(t, SupportsQuotaWindowHistory(nil))
	require.True(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth}))
	require.True(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformAnthropic, Type: AccountTypeOAuth}))
	require.True(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformAnthropic, Type: AccountTypeSetupToken}))
	require.False(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}))
	require.False(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey}))
	require.False(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformGemini, Type: AccountTypeOAuth}))
	require.False(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformAntigravity, Type: AccountTypeOAuth}))
}

func TestObserveAccountQuotaWindowsAsync(t *testing.T) {
	repo := &quotaWindowHistoryRepoStub{
		obsDoneCh: make(chan struct{}, 4),
	}
	svc := NewAccountUsageService(nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	reset5h := time.Date(2026, 12, 9, 15, 0, 0, 500_000_000, time.UTC)
	reset7d := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	account := &Account{ID: 12, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	usage := &UsageInfo{
		FiveHour: &UsageProgress{Utilization: 64.2, ResetsAt: &reset5h},
		SevenDay: &UsageProgress{Utilization: 41.5, ResetsAt: &reset7d},
	}

	svc.ObserveAccountQuotaWindows(context.Background(), account, usage, false)

	for i := 0; i < 2; i++ {
		select {
		case <-repo.obsDoneCh:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for observation %d", i+1)
		}
	}

	repo.mu.Lock()
	defer repo.mu.Unlock()
	require.Len(t, repo.observations, 2)
	require.Equal(t, QuotaWindowType5h, repo.observations[0].WindowType)
	require.Equal(t, time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC), repo.observations[0].WindowEnd)
	require.Equal(t, time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC), repo.observations[0].WindowStart)
	require.InDelta(t, 64.2, repo.observations[0].Utilization, 1e-9)
	require.False(t, repo.observations[0].PauseTriggered)

	require.Equal(t, QuotaWindowType7d, repo.observations[1].WindowType)
	require.Equal(t, time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), repo.observations[1].WindowStart)
	require.InDelta(t, 41.5, repo.observations[1].Utilization, 1e-9)
}

func TestSettleActiveQuotaWindowHistoryAt_GracePeriodAndSettle(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 5, 0, 0, time.UTC)
	expiredEnd := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)   // 超过 2m 缓冲 -> 应封存
	inGraceEnd := time.Date(2026, 12, 9, 10, 4, 0, 0, time.UTC)   // 仅过 1m -> 刷新快照但不封存
	activeEnd := time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)    // 未到期 -> 刷新快照但不封存

	expiredStart := expiredEnd.Add(-5 * time.Hour)
	inGraceStart := inGraceEnd.Add(-5 * time.Hour)
	activeStart := activeEnd.Add(-5 * time.Hour)

	inner := &quotaWindowHistoryRepoStub{
		activeRows: []AccountQuotaWindowHistoryRecord{
			{ID: 1, AccountID: 10, Platform: PlatformOpenAI, WindowType: QuotaWindowType5h, WindowStart: expiredStart, WindowEnd: expiredEnd, Status: QuotaWindowStatusActive},
			{ID: 2, AccountID: 10, Platform: PlatformOpenAI, WindowType: QuotaWindowType5h, WindowStart: inGraceStart, WindowEnd: inGraceEnd, Status: QuotaWindowStatusActive},
			{ID: 3, AccountID: 10, Platform: PlatformOpenAI, WindowType: QuotaWindowType5h, WindowStart: activeStart, WindowEnd: activeEnd, Status: QuotaWindowStatusActive},
		},
		breakdowns: map[string][]AccountQuotaWindowModelBreakdown{
			expiredStart.Format(time.RFC3339): {
				{Model: "gpt-5", Requests: 20, TotalTokens: 40000, InputTokens: 25000, OutputTokens: 15000, Cost: 2.0, UserCost: 2.4},
			},
			inGraceStart.Format(time.RFC3339): {
				{Model: "gpt-5", Requests: 5, TotalTokens: 10000, InputTokens: 6000, OutputTokens: 4000, Cost: 0.5, UserCost: 0.6},
			},
			activeStart.Format(time.RFC3339): {
				{Model: "gpt-5", Requests: 3, TotalTokens: 6000, InputTokens: 4000, OutputTokens: 2000, Cost: 0.3, UserCost: 0.36},
			},
		},
	}

	cleanupRepo := &quotaWindowCleanupRepoStub{inner: inner}
	processed, settled, err := settleActiveQuotaWindowHistoryAt(context.Background(), cleanupRepo, now)
	require.NoError(t, err)
	require.Equal(t, 3, processed)
	require.Equal(t, 1, settled)

	require.Len(t, inner.updates, 3)
	require.Equal(t, int64(1), inner.updates[0].ID)
	require.True(t, inner.updates[0].Settle)
	require.Equal(t, int64(20), inner.updates[0].TotalRequests)
	require.Equal(t, int64(40000), inner.updates[0].TotalTokens)

	require.Equal(t, int64(2), inner.updates[1].ID)
	require.False(t, inner.updates[1].Settle)

	require.Equal(t, int64(3), inner.updates[2].ID)
	require.False(t, inner.updates[2].Settle)
}

func TestGetAccountQuotaWindowHistory_LiveMergeAndFullEstimates(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	pastEnd := now.Add(-6 * time.Hour)
	pastStart := pastEnd.Add(-5 * time.Hour)
	liveEnd := now.Add(2 * time.Hour)
	liveStart := liveEnd.Add(-5 * time.Hour)

	repo := &quotaWindowHistoryRepoStub{
		historyRows: []AccountQuotaWindowHistoryRecord{
			{
				ID:              100,
				AccountID:       7,
				Platform:        PlatformAnthropic,
				WindowType:      QuotaWindowType5h,
				WindowStart:     pastStart,
				WindowEnd:       pastEnd,
				PeakUtilization: 4.0, // < 5 -> 满额折算应为 nil
				LastUtilization: 4.0,
				TotalRequests:   10,
				TotalTokens:     20000,
				TotalCost:       1.0,
				Status:          QuotaWindowStatusSettled,
				ModelBreakdown:  []AccountQuotaWindowModelBreakdown{{Model: "claude-sonnet-4-6", Requests: 10, TotalTokens: 20000, Cost: 1.0}},
			},
		},
		breakdowns: map[string][]AccountQuotaWindowModelBreakdown{
			liveStart.Format(time.RFC3339): {
				{Model: "claude-opus-4-6", Requests: 25, TotalTokens: 100000, InputTokens: 60000, OutputTokens: 40000, Cost: 5.0, UserCost: 6.0},
			},
		},
	}

	svc := NewAccountUsageService(nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	account := &Account{
		ID:                 7,
		Name:               "claude-oauth-1",
		Platform:           PlatformAnthropic,
		Type:               AccountTypeOAuth,
		SessionWindowStart: &liveStart,
		SessionWindowEnd:   &liveEnd,
		Extra: map[string]any{
			"session_window_utilization": 0.5, // 50%
		},
	}

	res, err := svc.GetAccountQuotaWindowHistory(context.Background(), account, QuotaWindowType5h, 30)
	require.NoError(t, err)
	require.True(t, res.Supported)
	require.Equal(t, []string{QuotaWindowType5h, QuotaWindowType7d}, res.SupportedWindows)
	require.Len(t, res.Items, 2)

	// 第一条应为当前活跃期（window_end 更大），实时聚合 + 满额折算（50% -> x2）
	live := res.Items[0]
	require.Equal(t, QuotaWindowStatusActive, live.Status)
	require.InDelta(t, 50.0, live.PeakUtilization, 1e-6)
	require.Equal(t, int64(25), live.TotalRequests)
	require.Equal(t, int64(100000), live.TotalTokens)
	require.NotNil(t, live.EstimatedFullRequests)
	require.InDelta(t, 50.0, *live.EstimatedFullRequests, 1e-6)
	require.NotNil(t, live.EstimatedFullTokens)
	require.InDelta(t, 200000.0, *live.EstimatedFullTokens, 1e-6)
	require.NotNil(t, live.EstimatedFullCost)
	require.InDelta(t, 10.0, *live.EstimatedFullCost, 1e-6)

	// 第二条为历史封存期，PeakUtilization=4 < 5 -> 折算字段均为 nil
	past := res.Items[1]
	require.Equal(t, QuotaWindowStatusSettled, past.Status)
	require.Nil(t, past.EstimatedFullRequests)
	require.Nil(t, past.EstimatedFullTokens)
	require.Nil(t, past.EstimatedFullCost)
}

func TestGetAccountQuotaWindowHistory_UnsupportedAccount(t *testing.T) {
	svc := NewAccountUsageService(nil, &quotaWindowHistoryRepoStub{}, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	account := &Account{
		ID:       9,
		Name:     "openai-apikey",
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
	}

	res, err := svc.GetAccountQuotaWindowHistory(context.Background(), account, "", 30)
	require.NoError(t, err)
	require.False(t, res.Supported)
	require.Empty(t, res.SupportedWindows)
	require.Empty(t, res.Items)
}
