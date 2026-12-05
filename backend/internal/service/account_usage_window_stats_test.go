package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

type windowRangeUsageLogRepoStub struct {
	usageBatchLogRepoStub

	mu                 sync.Mutex
	rangeBatchCalls    int
	singleWindowCalls  int
	lastRangeQueries   []usagestats.AccountWindowRangeQuery
	rangeResponder     func(queries []usagestats.AccountWindowRangeQuery) []*usagestats.AccountStats
	accountUsageStats  *usagestats.AccountUsageStatsResponse
	allTimeStats       *usagestats.AccountAllTimeStats
	allTimeStatsCalled int
}

var (
	_ UsageLogRepository                  = (*windowRangeUsageLogRepoStub)(nil)
	_ accountWindowStatsRangeBatchReader  = (*windowRangeUsageLogRepoStub)(nil)
	_ accountAllTimeStatsReader           = (*windowRangeUsageLogRepoStub)(nil)
)

func (r *windowRangeUsageLogRepoStub) GetAccountWindowStats(ctx context.Context, accountID int64, startTime time.Time) (*usagestats.AccountStats, error) {
	r.mu.Lock()
	r.singleWindowCalls++
	r.mu.Unlock()
	return &usagestats.AccountStats{}, nil
}

func (r *windowRangeUsageLogRepoStub) GetAccountWindowStatsByRanges(_ context.Context, queries []usagestats.AccountWindowRangeQuery) ([]*usagestats.AccountStats, error) {
	r.mu.Lock()
	r.rangeBatchCalls++
	copied := make([]usagestats.AccountWindowRangeQuery, len(queries))
	copy(copied, queries)
	r.lastRangeQueries = copied
	responder := r.rangeResponder
	r.mu.Unlock()

	if responder != nil {
		return responder(copied), nil
	}
	res := make([]*usagestats.AccountStats, len(copied))
	for i := range res {
		res[i] = &usagestats.AccountStats{}
	}
	return res, nil
}

func (r *windowRangeUsageLogRepoStub) GetAccountUsageStats(_ context.Context, _ int64, _, _ time.Time) (*usagestats.AccountUsageStatsResponse, error) {
	if r.accountUsageStats != nil {
		copied := *r.accountUsageStats
		return &copied, nil
	}
	return &usagestats.AccountUsageStatsResponse{
		History:           []usagestats.AccountUsageHistory{},
		Models:            []usagestats.ModelStat{},
		Endpoints:         []usagestats.EndpointStat{},
		UpstreamEndpoints: []usagestats.EndpointStat{},
	}, nil
}

func (r *windowRangeUsageLogRepoStub) GetAccountAllTimeStats(_ context.Context, _ int64) (*usagestats.AccountAllTimeStats, error) {
	r.mu.Lock()
	r.allTimeStatsCalled++
	st := r.allTimeStats
	r.mu.Unlock()
	if st == nil {
		return &usagestats.AccountAllTimeStats{}, nil
	}
	copied := *st
	return &copied, nil
}

type stubClaudeUsageFetcher struct {
	resp *ClaudeUsageResponse
	err  error
}

func (f *stubClaudeUsageFetcher) FetchUsage(_ context.Context, _, _ string) (*ClaudeUsageResponse, error) {
	return f.resp, f.err
}

func (f *stubClaudeUsageFetcher) FetchUsageWithOptions(_ context.Context, _ *ClaudeUsageFetchOptions) (*ClaudeUsageResponse, error) {
	return f.resp, f.err
}

type windowStatsTestAccountRepo struct {
	stubOpenAIAccountRepo
}

func (r *windowStatsTestAccountRepo) UpdateSessionWindowEnd(context.Context, int64, time.Time) error {
	return nil
}

func TestAccountUsageService_GetUsageBatch_Populates5h7dAndFableWithoutNPlusOne(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC().Truncate(time.Second)
	anthropic5hStart := now.Add(-2 * time.Hour)
	anthropic5hEnd := now.Add(3 * time.Hour)
	anthropic7dReset := now.Add(4 * 24 * time.Hour)
	anthropicFableReset := now.Add(5 * 24 * time.Hour)
	openai5hReset := now.Add(2 * time.Hour)
	openai7dReset := now.Add(6 * 24 * time.Hour)

	accountRepo := &stubOpenAIAccountRepo{
		accounts: []Account{
			{
				ID:                 8001,
				Platform:           PlatformAnthropic,
				Type:               AccountTypeOAuth,
				SessionWindowStart: &anthropic5hStart,
				SessionWindowEnd:   &anthropic5hEnd,
				Extra: map[string]any{
					"session_window_utilization":      0.42,
					"passive_usage_7d_utilization":    0.65,
					"passive_usage_7d_reset":          float64(anthropic7dReset.Unix()),
					"passive_usage_7d_oi_utilization": 0.28,
					"passive_usage_7d_oi_reset":       float64(anthropicFableReset.Unix()),
				},
			},
			{
				ID:       8002,
				Platform: PlatformOpenAI,
				Type:     AccountTypeOAuth,
				Extra: map[string]any{
					"codex_usage_updated_at":  now.Format(time.RFC3339),
					"codex_5h_used_percent":   19.5,
					"codex_5h_reset_at":       openai5hReset.Format(time.RFC3339),
					"codex_7d_used_percent":   44.0,
					"codex_7d_reset_at":       openai7dReset.Format(time.RFC3339),
					"workspace_id":            "org-batch",
					"chatgpt_account_id":      "acct-batch",
					"openai_snapshot_version": "test",
				},
			},
		},
	}

	usageLogRepo := &windowRangeUsageLogRepoStub{
		rangeResponder: func(queries []usagestats.AccountWindowRangeQuery) []*usagestats.AccountStats {
			out := make([]*usagestats.AccountStats, len(queries))
			for i, q := range queries {
				req := int64((i + 1) * 10)
				out[i] = &usagestats.AccountStats{
					Requests:            req,
					Tokens:              req * 1000,
					InputTokens:         req * 500,
					OutputTokens:        req * 300,
					CacheReadTokens:     req * 150,
					CacheCreationTokens: req * 50,
					Cost:                float64(req) * 0.1,
					StandardCost:        float64(req) * 0.08,
					UserCost:            float64(req) * 0.12,
				}
				_ = q
			}
			return out
		},
	}

	svc := &AccountUsageService{
		accountRepo:  accountRepo,
		usageLogRepo: usageLogRepo,
		cache:        NewUsageCache(),
	}

	usageByAccount, errsByAccount, err := svc.GetUsageBatch(context.Background(), []int64{8001, 8002}, false)
	require.NoError(t, err)
	require.Empty(t, errsByAccount)

	// 必须只走 1 条批量 SQL，不能出现 N+1 单条查询。
	require.Equal(t, 1, usageLogRepo.rangeBatchCalls)
	require.Equal(t, 0, usageLogRepo.singleWindowCalls)
	// 账号 8001 有 5h/7d/7d_fable 共 3 个窗口，账号 8002 有 5h/7d 共 2 个窗口，总计 5 个区间。
	require.Len(t, usageLogRepo.lastRangeQueries, 5)

	u1 := usageByAccount[8001]
	require.NotNil(t, u1)
	require.NotNil(t, u1.FiveHour)
	require.NotNil(t, u1.FiveHour.WindowStats)
	require.Equal(t, int64(10), u1.FiveHour.WindowStats.Requests)
	require.Equal(t, int64(5000), u1.FiveHour.WindowStats.InputTokens)
	require.NotNil(t, u1.FiveHour.WindowStats.WindowStart)
	require.True(t, u1.FiveHour.WindowStats.WindowStart.Equal(anthropic5hStart))
	require.NotNil(t, u1.FiveHour.WindowStats.WindowEnd)

	require.NotNil(t, u1.SevenDay)
	require.NotNil(t, u1.SevenDay.WindowStats)
	require.Equal(t, int64(20), u1.SevenDay.WindowStats.Requests)
	require.NotNil(t, u1.SevenDay.WindowStats.WindowStart)
	require.True(t, u1.SevenDay.WindowStats.WindowStart.Equal(anthropic7dReset.Add(-7*24*time.Hour)))

	require.NotNil(t, u1.SevenDayFable)
	require.NotNil(t, u1.SevenDayFable.WindowStats)
	require.Equal(t, int64(30), u1.SevenDayFable.WindowStats.Requests)
	require.NotNil(t, u1.SevenDayFable.WindowStats.WindowStart)
	require.True(t, u1.SevenDayFable.WindowStats.WindowStart.Equal(anthropicFableReset.Add(-7*24*time.Hour)))

	u2 := usageByAccount[8002]
	require.NotNil(t, u2)
	require.NotNil(t, u2.FiveHour)
	require.NotNil(t, u2.FiveHour.WindowStats)
	require.Equal(t, int64(40), u2.FiveHour.WindowStats.Requests)
	require.NotNil(t, u2.FiveHour.WindowStats.WindowStart)
	require.True(t, u2.FiveHour.WindowStats.WindowStart.Equal(openai5hReset.Add(-5*time.Hour)))

	require.NotNil(t, u2.SevenDay)
	require.NotNil(t, u2.SevenDay.WindowStats)
	require.Equal(t, int64(50), u2.SevenDay.WindowStats.Requests)
	require.NotNil(t, u2.SevenDay.WindowStats.WindowStart)
	require.True(t, u2.SevenDay.WindowStats.WindowStart.Equal(openai7dReset.Add(-7*24*time.Hour)))
}

func TestAccountUsageService_GetUsage_AnthropicOAuth_PopulatesAllActiveWindows(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC().Truncate(time.Second)
	reset5h := now.Add(3 * time.Hour)
	reset7d := now.Add(5 * 24 * time.Hour)
	resetSonnet := now.Add(4 * 24 * time.Hour)
	resetFable := now.Add(6 * 24 * time.Hour)

	accountRepo := &windowStatsTestAccountRepo{
		stubOpenAIAccountRepo: stubOpenAIAccountRepo{
			accounts: []Account{
				{
					ID:          8101,
					Platform:    PlatformAnthropic,
					Type:        AccountTypeOAuth,
					Credentials: map[string]any{"access_token": "tok-test"},
					Extra: map[string]any{
						"passive_usage_7d_oi_utilization": 0.35,
						"passive_usage_7d_oi_reset":       float64(resetFable.Unix()),
					},
				},
			},
		},
	}

	var apiResp ClaudeUsageResponse
	apiResp.FiveHour.Utilization = 22
	apiResp.FiveHour.ResetsAt = reset5h.Format(time.RFC3339)
	apiResp.SevenDay.Utilization = 55
	apiResp.SevenDay.ResetsAt = reset7d.Format(time.RFC3339)
	apiResp.SevenDaySonnet.Utilization = 41
	apiResp.SevenDaySonnet.ResetsAt = resetSonnet.Format(time.RFC3339)

	usageLogRepo := &windowRangeUsageLogRepoStub{
		rangeResponder: func(queries []usagestats.AccountWindowRangeQuery) []*usagestats.AccountStats {
			out := make([]*usagestats.AccountStats, len(queries))
			for i := range queries {
				out[i] = &usagestats.AccountStats{
					Requests: int64(100 + i),
					Tokens:   int64(10000 + i),
					Cost:     float64(i + 1),
				}
			}
			return out
		},
	}

	cache := NewUsageCache()
	// 预热 API 缓存跳过 jitter 与外部 HTTP 调用，专注验证 4 窗口统计填充逻辑。
	cache.apiCache.Store(int64(8101), &apiUsageCache{
		response:  &apiResp,
		timestamp: time.Now(),
	})

	svc := &AccountUsageService{
		accountRepo:  accountRepo,
		usageLogRepo: usageLogRepo,
		usageFetcher: &stubClaudeUsageFetcher{resp: &apiResp},
		cache:        cache,
	}

	usage, err := svc.GetUsage(context.Background(), 8101)
	require.NoError(t, err)
	require.NotNil(t, usage)

	require.Equal(t, 1, usageLogRepo.rangeBatchCalls)
	require.Equal(t, 0, usageLogRepo.singleWindowCalls)
	require.Len(t, usageLogRepo.lastRangeQueries, 4)

	require.NotNil(t, usage.FiveHour.WindowStats)
	require.Equal(t, int64(100), usage.FiveHour.WindowStats.Requests)
	require.NotNil(t, usage.SevenDay.WindowStats)
	require.Equal(t, int64(101), usage.SevenDay.WindowStats.Requests)
	require.NotNil(t, usage.SevenDaySonnet.WindowStats)
	require.Equal(t, int64(102), usage.SevenDaySonnet.WindowStats.Requests)
	require.NotNil(t, usage.SevenDayFable.WindowStats)
	require.Equal(t, int64(103), usage.SevenDayFable.WindowStats.Requests)
}

func TestAccountUsageService_GetUsage_OpenAIEmptyWindowsFallback(t *testing.T) {
	t.Parallel()

	accountRepo := &stubOpenAIAccountRepo{
		accounts: []Account{
			{
				ID:       8201,
				Platform: PlatformOpenAI,
				Type:     AccountTypeOAuth,
				Extra:    map[string]any{},
			},
		},
	}
	usageLogRepo := &windowRangeUsageLogRepoStub{}
	cache := NewUsageCache()
	// 节流探针避免发起外部网络请求
	cache.openAIProbeCache.Store(int64(8201), time.Now())

	svc := &AccountUsageService{
		accountRepo:  accountRepo,
		usageLogRepo: usageLogRepo,
		cache:        cache,
	}

	usage, err := svc.GetUsage(context.Background(), 8201)
	require.NoError(t, err)
	require.NotNil(t, usage)
	require.NotNil(t, usage.FiveHour)
	require.NotNil(t, usage.FiveHour.WindowStats)
	require.Equal(t, int64(0), usage.FiveHour.WindowStats.Requests)
	require.NotNil(t, usage.FiveHour.WindowStats.WindowStart)
	require.NotNil(t, usage.SevenDay)
	require.NotNil(t, usage.SevenDay.WindowStats)
	require.Equal(t, int64(0), usage.SevenDay.WindowStats.Requests)
	require.NotNil(t, usage.SevenDay.WindowStats.WindowStart)
}

func TestAccountUsageService_GetAccountUsageStats_WindowsAndAllTime(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC().Truncate(time.Second)
	createdAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	firstUsedAt := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	lastUsedAt := now.Add(-10 * time.Minute)
	reset5h := now.Add(2 * time.Hour)
	reset7d := now.Add(5 * 24 * time.Hour)
	resetFable := now.Add(6 * 24 * time.Hour)

	accountRepo := &stubOpenAIAccountRepo{
		accounts: []Account{
			{
				ID:               9001,
				Platform:         PlatformAnthropic,
				Type:             AccountTypeOAuth,
				CreatedAt:        createdAt,
				SessionWindowEnd: &reset5h,
				Extra: map[string]any{
					"session_window_utilization":      0.33,
					"passive_usage_7d_utilization":    0.72,
					"passive_usage_7d_reset":          float64(reset7d.Unix()),
					"passive_usage_7d_oi_utilization": 0.15,
					"passive_usage_7d_oi_reset":       float64(resetFable.Unix()),
				},
			},
		},
	}

	usageLogRepo := &windowRangeUsageLogRepoStub{
		accountUsageStats: &usagestats.AccountUsageStatsResponse{
			History: []usagestats.AccountUsageHistory{
				{Date: "2026-09-10", Label: "09/10", Requests: 50, Tokens: 50000, Cost: 5.0, ActualCost: 6.0, UserCost: 7.5},
			},
			Summary: usagestats.AccountUsageSummary{
				Days:           30,
				ActualDaysUsed: 1,
				TotalRequests:  50,
				TotalTokens:    50000,
			},
			Models:            []usagestats.ModelStat{},
			Endpoints:         []usagestats.EndpointStat{},
			UpstreamEndpoints: []usagestats.EndpointStat{},
		},
		allTimeStats: &usagestats.AccountAllTimeStats{
			TotalRequests:       1234,
			TotalTokens:         9876543,
			InputTokens:         5000000,
			OutputTokens:        3000000,
			CacheReadTokens:     1500000,
			CacheCreationTokens: 376543,
			TotalCost:           120.5,
			TotalUserCost:       150.0,
			TotalStandardCost:   100.0,
			ActualDaysUsed:      42,
			FirstUsedAt:         &firstUsedAt,
			LastUsedAt:          &lastUsedAt,
		},
		rangeResponder: func(queries []usagestats.AccountWindowRangeQuery) []*usagestats.AccountStats {
			out := make([]*usagestats.AccountStats, len(queries))
			for i := range queries {
				out[i] = &usagestats.AccountStats{
					Requests:            int64((i + 1) * 5),
					Tokens:              int64((i + 1) * 500),
					InputTokens:         int64((i + 1) * 200),
					OutputTokens:        int64((i + 1) * 150),
					CacheReadTokens:     int64((i + 1) * 100),
					CacheCreationTokens: int64((i + 1) * 50),
					Cost:                float64(i+1) * 1.1,
					UserCost:            float64(i+1) * 1.5,
					StandardCost:        float64(i+1) * 1.0,
				}
			}
			return out
		},
	}

	svc := &AccountUsageService{
		accountRepo:  accountRepo,
		usageLogRepo: usageLogRepo,
		cache:        NewUsageCache(),
	}

	start30d := now.AddDate(0, 0, -29)
	end30d := now.AddDate(0, 0, 1)
	resp, err := svc.GetAccountUsageStats(context.Background(), 9001, start30d, end30d)
	require.NoError(t, err)
	require.NotNil(t, resp)

	// 原有 30 天字段保持完全向后兼容
	require.Len(t, resp.History, 1)
	require.Equal(t, int64(50), resp.Summary.TotalRequests)

	// windows 统一记录：5h, 7d, 7d_fable, today, 30d
	require.Equal(t, 1, usageLogRepo.rangeBatchCalls)
	require.Len(t, resp.Windows, 5)
	require.Equal(t, "5h", resp.Windows[0].Key)
	require.True(t, resp.Windows[0].Active)
	require.NotNil(t, resp.Windows[0].Utilization)
	require.InDelta(t, 33.0, *resp.Windows[0].Utilization, 1e-9)
	require.Equal(t, int64(5), resp.Windows[0].Requests)
	require.Equal(t, int64(200), resp.Windows[0].InputTokens)

	require.Equal(t, "7d", resp.Windows[1].Key)
	require.True(t, resp.Windows[1].Active)
	require.NotNil(t, resp.Windows[1].Utilization)
	require.InDelta(t, 72.0, *resp.Windows[1].Utilization, 1e-9)
	require.Equal(t, int64(10), resp.Windows[1].Requests)

	require.Equal(t, "7d_fable", resp.Windows[2].Key)
	require.True(t, resp.Windows[2].Active)
	require.Equal(t, int64(15), resp.Windows[2].Requests)

	require.Equal(t, "today", resp.Windows[3].Key)
	require.True(t, resp.Windows[3].Active)
	require.Equal(t, int64(20), resp.Windows[3].Requests)

	require.Equal(t, "30d", resp.Windows[4].Key)
	require.True(t, resp.Windows[4].Active)
	require.Equal(t, int64(25), resp.Windows[4].Requests)

	// all_time 总体累计数据
	require.Equal(t, 1, usageLogRepo.allTimeStatsCalled)
	require.NotNil(t, resp.AllTime)
	require.Equal(t, int64(1234), resp.AllTime.TotalRequests)
	require.Equal(t, int64(9876543), resp.AllTime.TotalTokens)
	require.Equal(t, 42, resp.AllTime.ActualDaysUsed)
	require.NotNil(t, resp.AllTime.AccountCreatedAt)
	require.True(t, resp.AllTime.AccountCreatedAt.Equal(createdAt))
	require.NotNil(t, resp.AllTime.FirstUsedAt)
	require.True(t, resp.AllTime.FirstUsedAt.Equal(firstUsedAt))
	require.NotNil(t, resp.AllTime.LastUsedAt)
	require.True(t, resp.AllTime.LastUsedAt.Equal(lastUsedAt))
}

func TestAccountUsageService_GetAccountUsageStats_APIKeyAccountOnlyTodayAnd30d(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC().Truncate(time.Second)
	createdAt := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)

	accountRepo := &stubOpenAIAccountRepo{
		accounts: []Account{
			{
				ID:        9002,
				Platform:  PlatformOpenAI,
				Type:      AccountTypeAPIKey,
				CreatedAt: createdAt,
			},
		},
	}
	usageLogRepo := &windowRangeUsageLogRepoStub{}

	svc := &AccountUsageService{
		accountRepo:  accountRepo,
		usageLogRepo: usageLogRepo,
		cache:        NewUsageCache(),
	}

	resp, err := svc.GetAccountUsageStats(context.Background(), 9002, now.AddDate(0, 0, -29), now.AddDate(0, 0, 1))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Len(t, resp.Windows, 2)
	require.Equal(t, "today", resp.Windows[0].Key)
	require.Equal(t, "30d", resp.Windows[1].Key)
	require.NotNil(t, resp.AllTime)
	require.Equal(t, int64(0), resp.AllTime.TotalRequests)
	require.Nil(t, resp.AllTime.FirstUsedAt)
	require.Nil(t, resp.AllTime.LastUsedAt)
	require.NotNil(t, resp.AllTime.AccountCreatedAt)
	require.True(t, resp.AllTime.AccountCreatedAt.Equal(createdAt))
}

func TestAccountUsageService_WindowStatsCache_IsolationRollingAndReset(t *testing.T) {
	t.Parallel()

	countCacheKeys := func(cache *UsageCache) int {
		n := 0
		cache.windowStatsCache.Range(func(_, _ any) bool {
			n++
			return true
		})
		return n
	}

	t.Run("rolling window reuses cache within TTL with bounded keys", func(t *testing.T) {
		t.Parallel()

		baseNow := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
		account := &Account{
			ID:       9101,
			Platform: PlatformOpenAI,
			Type:     AccountTypeOAuth,
		}
		usageLogRepo := &windowRangeUsageLogRepoStub{
			rangeResponder: func(queries []usagestats.AccountWindowRangeQuery) []*usagestats.AccountStats {
				out := make([]*usagestats.AccountStats, len(queries))
				for i := range queries {
					out[i] = &usagestats.AccountStats{Requests: int64(10 + i)}
				}
				return out
			},
		}
		cache := NewUsageCache()
		svc := &AccountUsageService{usageLogRepo: usageLogRepo, cache: cache}

		u1 := &UsageInfo{}
		svc.populateWindowStatsForAccount(context.Background(), account, u1, baseNow)
		require.Equal(t, 1, usageLogRepo.rangeBatchCalls)
		require.Equal(t, 2, countCacheKeys(cache))
		require.Equal(t, int64(10), u1.FiveHour.WindowStats.Requests)
		require.Equal(t, int64(11), u1.SevenDay.WindowStats.Requests)

		// 10 秒后（TTL 内）再次查询无 ResetsAt 的滚动窗口：应命中缓存，不再查 DB，且 key 数仍为 2。
		u2 := &UsageInfo{}
		svc.populateWindowStatsForAccount(context.Background(), account, u2, baseNow.Add(10*time.Second))
		require.Equal(t, 1, usageLogRepo.rangeBatchCalls)
		require.Equal(t, 2, countCacheKeys(cache))
		require.Equal(t, int64(10), u2.FiveHour.WindowStats.Requests)
		require.Equal(t, int64(11), u2.SevenDay.WindowStats.Requests)
	})

	t.Run("fixed window invalidates immediately on reset and overwrites same key", func(t *testing.T) {
		t.Parallel()

		baseNow := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
		reset5hFirst := baseNow.Add(2 * time.Hour)
		reset5hNext := baseNow.Add(5 * time.Hour)
		reset7d := baseNow.Add(4 * 24 * time.Hour)

		account := &Account{
			ID:       9102,
			Platform: PlatformOpenAI,
			Type:     AccountTypeOAuth,
		}
		callCount := 0
		usageLogRepo := &windowRangeUsageLogRepoStub{
			rangeResponder: func(queries []usagestats.AccountWindowRangeQuery) []*usagestats.AccountStats {
				callCount++
				out := make([]*usagestats.AccountStats, len(queries))
				for i := range queries {
					out[i] = &usagestats.AccountStats{Requests: int64(callCount*100 + i)}
				}
				return out
			},
		}
		cache := NewUsageCache()
		svc := &AccountUsageService{usageLogRepo: usageLogRepo, cache: cache}

		u1 := &UsageInfo{
			FiveHour: &UsageProgress{Utilization: 40, ResetsAt: &reset5hFirst},
			SevenDay: &UsageProgress{Utilization: 60, ResetsAt: &reset7d},
		}
		svc.populateWindowStatsForAccount(context.Background(), account, u1, baseNow)
		require.Equal(t, 1, usageLogRepo.rangeBatchCalls)
		require.Equal(t, 2, countCacheKeys(cache))
		require.Equal(t, int64(100), u1.FiveHour.WindowStats.Requests)
		require.Equal(t, int64(101), u1.SevenDay.WindowStats.Requests)

		// 10 秒后（TTL 内）仅 5h 窗口重置（ResetsAt 变化），7d 窗口未变：
		// 5h 必须立即 miss 并重新查 DB，7d 复用缓存，且覆盖同一个 key 使总数保持 2。
		u2 := &UsageInfo{
			FiveHour: &UsageProgress{Utilization: 5, ResetsAt: &reset5hNext},
			SevenDay: &UsageProgress{Utilization: 60, ResetsAt: &reset7d},
		}
		svc.populateWindowStatsForAccount(context.Background(), account, u2, baseNow.Add(10*time.Second))
		require.Equal(t, 2, usageLogRepo.rangeBatchCalls)
		require.Len(t, usageLogRepo.lastRangeQueries, 1)
		require.Equal(t, 2, countCacheKeys(cache))
		require.Equal(t, int64(200), u2.FiveHour.WindowStats.Requests)
		require.Equal(t, int64(101), u2.SevenDay.WindowStats.Requests)
	})
}
