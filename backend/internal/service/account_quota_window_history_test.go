package service

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func newQuotaWindowQueryService(repo AccountQuotaWindowHistoryRepository) *AccountUsageService {
	svc := NewAccountUsageService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	svc.SetQuotaWindowHistory(repo, nil)
	return svc
}

func TestSupportsQuotaWindowHistory(t *testing.T) {
	require.False(t, SupportsQuotaWindowHistory(nil))
	require.True(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth}))
	require.True(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformAnthropic, Type: AccountTypeOAuth}))
	require.True(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformAnthropic, Type: AccountTypeSetupToken}))
	require.False(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformOpenAI, Type: AccountTypeSetupToken}))
	require.False(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}))
	require.False(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey}))
	require.False(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformGemini, Type: AccountTypeOAuth}))
	require.False(t, SupportsQuotaWindowHistory(&Account{Platform: PlatformAntigravity, Type: AccountTypeOAuth}))
}

func TestNormalizeQuotaWindowType(t *testing.T) {
	for raw, want := range map[string]string{"": "", " 5H ": QuotaWindowType5h, "7d": QuotaWindowType7d} {
		got, ok := NormalizeQuotaWindowType(raw)
		require.True(t, ok, raw)
		require.Equal(t, want, got)
	}
	for _, raw := range []string{"30d", "7d_oi", "quota"} {
		_, ok := NormalizeQuotaWindowType(raw)
		require.False(t, ok, raw)
	}
}

func TestBuildQuotaWindowObservations(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	reset5h := time.Date(2026, 12, 9, 15, 0, 0, 500_000_000, time.UTC)
	reset7d := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	stale := now.Add(-time.Minute)
	account := &Account{ID: 12, Platform: PlatformOpenAI, Type: AccountTypeOAuth}

	got := buildQuotaWindowObservations(account, &UsageInfo{
		FiveHour: &UsageProgress{Utilization: 64.2, ResetsAt: &reset5h},
		SevenDay: &UsageProgress{Utilization: math.NaN(), ResetsAt: &reset7d},
	}, now)
	require.Len(t, got, 2)
	require.Equal(t, AccountQuotaWindowObservation{
		AccountID: 12, Platform: "openai", WindowType: QuotaWindowType5h,
		WindowStart: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC),
		WindowEnd:   time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC),
		Utilization: 64.2,
	}, got[0])
	require.Equal(t, time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), got[1].WindowStart)
	require.Zero(t, got[1].Utilization)

	staleOnly := &UsageInfo{FiveHour: &UsageProgress{Utilization: 99, ResetsAt: &stale}}
	require.Empty(t, buildQuotaWindowObservations(account, staleOnly, now))
	require.Empty(t, buildQuotaWindowObservations(account, nil, now))
	apiKey := &Account{ID: 13, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	require.Empty(t, buildQuotaWindowObservations(apiKey, &UsageInfo{FiveHour: &UsageProgress{ResetsAt: &reset5h}}, now))
}

func TestPopulateQuotaWindowFullEstimates(t *testing.T) {
	rec := &AccountQuotaWindowHistoryRecord{PeakUtilization: 80}
	rec.TotalRequests, rec.TotalTokens, rec.TotalCost = 40, 80000, 4
	populateQuotaWindowFullEstimates(rec)
	require.InDelta(t, 50, *rec.EstimatedFullRequests, 1e-9)
	require.InDelta(t, 100000, *rec.EstimatedFullTokens, 1e-9)
	require.InDelta(t, 5, *rec.EstimatedFullCost, 1e-9)

	for _, peak := range []float64{4.99, 0, -1, math.NaN(), math.Inf(1)} {
		rec.PeakUtilization = peak
		populateQuotaWindowFullEstimates(rec)
		require.Nil(t, rec.EstimatedFullRequests, peak)
		require.Nil(t, rec.EstimatedFullTokens, peak)
		require.Nil(t, rec.EstimatedFullCost, peak)
	}
}

func TestAccountQuotaWindowHistoryRecord_JSONContract(t *testing.T) {
	raw, err := json.Marshal(AccountQuotaWindowHistoryRecord{ModelBreakdown: []AccountQuotaWindowModelBreakdown{}})
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(raw, &fields))
	for _, key := range []string{
		"id", "account_id", "platform", "window_type", "window_start", "window_end",
		"peak_utilization", "last_utilization", "pause_triggered",
		"total_requests", "total_tokens", "input_tokens", "output_tokens",
		"cache_read_tokens", "cache_creation_tokens", "total_cost", "total_user_cost",
		"model_breakdown", "status", "created_at", "updated_at",
		"estimated_full_requests", "estimated_full_tokens", "estimated_full_cost",
	} {
		require.Contains(t, fields, key)
	}
	require.NotContains(t, fields, "settled_at")
	require.NotContains(t, fields, "AccountQuotaWindowUsageTotals")
	require.Len(t, fields, 24)
}

func liveAnthropicAccount(liveStart, liveEnd *time.Time) *Account {
	return &Account{
		ID:                 7,
		Name:               "claude-oauth-1",
		Platform:           PlatformAnthropic,
		Type:               AccountTypeOAuth,
		SessionWindowStart: liveStart,
		SessionWindowEnd:   liveEnd,
		Extra:              map[string]any{"session_window_utilization": 0.5},
	}
}

func TestGetAccountQuotaWindowHistory_AppendsLiveWindowAndEstimates(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	pastEnd := now.Add(-6 * time.Hour)
	liveEnd := now.Add(2 * time.Hour)
	liveStart := liveEnd.Add(-5 * time.Hour)

	repo := newQuotaWindowRepoStub()
	past := AccountQuotaWindowHistoryRecord{
		ID: 100, AccountID: 7, Platform: PlatformAnthropic, WindowType: QuotaWindowType5h,
		WindowStart: pastEnd.Add(-5 * time.Hour), WindowEnd: pastEnd, PeakUtilization: 4, LastUtilization: 4,
		Status: QuotaWindowStatusSettled,
	}
	past.TotalRequests, past.TotalTokens, past.TotalCost = 10, 20000, 1
	repo.historyRows = []AccountQuotaWindowHistoryRecord{past}
	repo.breakdowns[liveStart.Format(time.RFC3339)] = []AccountQuotaWindowModelBreakdown{
		{Model: "claude-opus-4-6", Requests: 25, TotalTokens: 100000, InputTokens: 60000, OutputTokens: 40000, Cost: 5, UserCost: 6},
	}

	res, err := newQuotaWindowQueryService(repo).GetAccountQuotaWindowHistory(context.Background(), liveAnthropicAccount(&liveStart, &liveEnd), QuotaWindowType5h, 30)
	require.NoError(t, err)
	require.True(t, res.Supported)
	require.Equal(t, []string{QuotaWindowType5h, QuotaWindowType7d}, res.SupportedWindows)
	require.Len(t, res.Items, 2)

	live := res.Items[0]
	require.Zero(t, live.ID)
	require.Equal(t, QuotaWindowStatusActive, live.Status)
	require.InDelta(t, 50, live.PeakUtilization, 1e-6)
	require.Equal(t, int64(25), live.TotalRequests)
	require.InDelta(t, 50, *live.EstimatedFullRequests, 1e-6)
	require.InDelta(t, 200000, *live.EstimatedFullTokens, 1e-6)
	require.InDelta(t, 10, *live.EstimatedFullCost, 1e-6)

	require.Equal(t, QuotaWindowStatusSettled, res.Items[1].Status)
	require.NotNil(t, res.Items[1].ModelBreakdown)
	require.Nil(t, res.Items[1].EstimatedFullTokens)
}

func TestGetAccountQuotaWindowHistory_MergesDriftedActiveWindow(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	liveEnd := now.Add(2 * time.Hour)
	liveStart := liveEnd.Add(-5 * time.Hour)
	storedEnd := liveEnd.Add(time.Second) // 库内锚点与实时锚点相差 1 秒，仍属同一期
	storedStart := storedEnd.Add(-5 * time.Hour)

	repo := newQuotaWindowRepoStub()
	repo.historyRows = []AccountQuotaWindowHistoryRecord{{
		ID: 200, AccountID: 7, Platform: PlatformAnthropic, WindowType: QuotaWindowType5h,
		WindowStart: storedStart, WindowEnd: storedEnd, PeakUtilization: 60, LastUtilization: 60,
		Status: QuotaWindowStatusActive,
	}}
	repo.breakdowns[storedStart.Format(time.RFC3339)] = []AccountQuotaWindowModelBreakdown{
		{Model: "claude-sonnet-4-6", Requests: 30, TotalTokens: 60000, Cost: 3},
	}

	res, err := newQuotaWindowQueryService(repo).GetAccountQuotaWindowHistory(context.Background(), liveAnthropicAccount(&liveStart, &liveEnd), "", 0)
	require.NoError(t, err)
	require.Len(t, res.Items, 1)
	item := res.Items[0]
	require.Equal(t, int64(200), item.ID)
	require.InDelta(t, 60, item.PeakUtilization, 1e-9)
	require.InDelta(t, 50, item.LastUtilization, 1e-9)
	require.Equal(t, int64(30), item.TotalRequests)
	require.InDelta(t, 100000, *item.EstimatedFullTokens, 1e-6)
}

func TestGetAccountQuotaWindowHistory_UnsupportedAndInvalidInput(t *testing.T) {
	svc := newQuotaWindowQueryService(newQuotaWindowRepoStub())

	res, err := svc.GetAccountQuotaWindowHistory(context.Background(), &Account{ID: 9, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, "", 30)
	require.NoError(t, err)
	require.False(t, res.Supported)
	require.Empty(t, res.SupportedWindows)
	require.NotNil(t, res.Items)
	require.Empty(t, res.Items)

	_, err = svc.GetAccountQuotaWindowHistory(context.Background(), &Account{ID: 9}, "30d", 30)
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	_, err = svc.GetAccountQuotaWindowHistory(context.Background(), nil, "", 30)
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
}

func TestClampQuotaWindowHistoryLimit(t *testing.T) {
	require.Equal(t, defaultQuotaWindowHistoryLimit, clampQuotaWindowHistoryLimit(0))
	require.Equal(t, 20, clampQuotaWindowHistoryLimit(20))
	require.Equal(t, maxQuotaWindowHistoryLimit, clampQuotaWindowHistoryLimit(1000))
}
