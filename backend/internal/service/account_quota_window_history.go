package service

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"time"
)

const (
	QuotaWindowType5h = "5h"
	QuotaWindowType7d = "7d"

	QuotaWindowStatusActive  = "active"
	QuotaWindowStatusSettled = "settled"

	quotaWindow5hDuration                 = 5 * time.Hour
	quotaWindow7dDuration                 = 7 * 24 * time.Hour
	quotaWindowSettleGracePeriod          = 2 * time.Minute
	quotaWindowObservationTimeout         = 5 * time.Second
	quotaWindowEstimateMinPeakUtilization = 5.0

	defaultQuotaWindowHistoryLimit    = 30
	maxQuotaWindowHistoryLimit        = 100
	defaultQuotaWindowActiveListLimit = 500
)

// AccountQuotaWindowModelBreakdown 表示单个周期窗口内按展示模型+上游模型拆分的用量明细。
type AccountQuotaWindowModelBreakdown struct {
	Model               string  `json:"model"`
	UpstreamModel       string  `json:"upstream_model,omitempty"`
	Requests            int64   `json:"requests"`
	TotalTokens         int64   `json:"total_tokens"`
	InputTokens         int64   `json:"input_tokens"`
	OutputTokens        int64   `json:"output_tokens"`
	CacheReadTokens     int64   `json:"cache_read_tokens"`
	CacheCreationTokens int64   `json:"cache_creation_tokens"`
	Cost                float64 `json:"cost"`
	UserCost            float64 `json:"user_cost"`
}

// AccountQuotaWindowHistoryRecord 表示单期 5h / 7d 窗口的持久化历史与实时合并快照。
type AccountQuotaWindowHistoryRecord struct {
	ID                  int64                              `json:"id"`
	AccountID           int64                              `json:"account_id"`
	Platform            string                             `json:"platform"`
	WindowType          string                             `json:"window_type"`
	WindowStart         time.Time                          `json:"window_start"`
	WindowEnd           time.Time                          `json:"window_end"`
	PeakUtilization     float64                            `json:"peak_utilization"`
	LastUtilization     float64                            `json:"last_utilization"`
	PauseTriggered      bool                               `json:"pause_triggered"`
	TotalRequests       int64                              `json:"total_requests"`
	TotalTokens         int64                              `json:"total_tokens"`
	InputTokens         int64                              `json:"input_tokens"`
	OutputTokens        int64                              `json:"output_tokens"`
	CacheReadTokens     int64                              `json:"cache_read_tokens"`
	CacheCreationTokens int64                              `json:"cache_creation_tokens"`
	TotalCost           float64                            `json:"total_cost"`
	TotalUserCost       float64                            `json:"total_user_cost"`
	ModelBreakdown      []AccountQuotaWindowModelBreakdown `json:"model_breakdown"`
	Status              string                             `json:"status"`
	SettledAt           *time.Time                         `json:"settled_at,omitempty"`
	CreatedAt           time.Time                          `json:"created_at"`
	UpdatedAt           time.Time                          `json:"updated_at"`

	EstimatedFullRequests *float64 `json:"estimated_full_requests"`
	EstimatedFullTokens   *float64 `json:"estimated_full_tokens"`
	EstimatedFullCost     *float64 `json:"estimated_full_cost"`
}

// AccountQuotaWindowObservation 表示一次窗口利用率/停调观测。
type AccountQuotaWindowObservation struct {
	AccountID      int64
	Platform       string
	WindowType     string
	WindowStart    time.Time
	WindowEnd      time.Time
	Utilization    float64
	PauseTriggered bool
}

// AccountQuotaWindowSnapshotUpdate 表示对某条活跃周期记录的聚合快照回写（及可选封存）。
type AccountQuotaWindowSnapshotUpdate struct {
	ID                  int64
	TotalRequests       int64
	TotalTokens         int64
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	TotalCost           float64
	TotalUserCost       float64
	ModelBreakdown      []AccountQuotaWindowModelBreakdown
	Settle              bool
}

// AccountQuotaWindowHistoryResult 为查询接口返回体。
type AccountQuotaWindowHistoryResult struct {
	AccountID        int64                             `json:"account_id"`
	AccountName      string                            `json:"account_name"`
	Platform         string                            `json:"platform"`
	AccountType      string                            `json:"account_type"`
	Supported        bool                              `json:"supported"`
	SupportedWindows []string                          `json:"supported_windows"`
	Items            []AccountQuotaWindowHistoryRecord `json:"items"`
}

// AccountQuotaWindowHistoryStore 定义挂在 UsageLogRepository 上的可选扩展接口。
type AccountQuotaWindowHistoryStore interface {
	UpsertAccountQuotaWindowObservation(ctx context.Context, obs AccountQuotaWindowObservation) error
	UpdateAccountQuotaWindowSnapshot(ctx context.Context, update AccountQuotaWindowSnapshotUpdate) error
	ListActiveQuotaWindowHistory(ctx context.Context, limit int) ([]AccountQuotaWindowHistoryRecord, error)
	ListAccountQuotaWindowHistory(ctx context.Context, accountID int64, windowType string, limit int) ([]AccountQuotaWindowHistoryRecord, error)
	GetAccountWindowModelBreakdown(ctx context.Context, accountID int64, startTime, endTime time.Time) ([]AccountQuotaWindowModelBreakdown, error)
}

// AccountQuotaWindowHistorySettlerStore 定义挂在 UsageCleanupRepository 上的可选扩展接口，
// 供后台定时 worker 刷新活跃窗口并封存过期周期。
type AccountQuotaWindowHistorySettlerStore interface {
	ListActiveQuotaWindowHistory(ctx context.Context, limit int) ([]AccountQuotaWindowHistoryRecord, error)
	GetAccountWindowModelBreakdown(ctx context.Context, accountID int64, startTime, endTime time.Time) ([]AccountQuotaWindowModelBreakdown, error)
	UpdateAccountQuotaWindowSnapshot(ctx context.Context, update AccountQuotaWindowSnapshotUpdate) error
}

// SupportsQuotaWindowHistory 判定账号是否属于首批支持 5h/7d 周期历史追踪的上游类型：
// OpenAI OAuth、Anthropic OAuth / SetupToken。
func SupportsQuotaWindowHistory(account *Account) bool {
	if account == nil {
		return false
	}
	if account.Platform == PlatformOpenAI && account.Type == AccountTypeOAuth {
		return true
	}
	if account.IsAnthropicOAuthOrSetupToken() || account.Type == AccountTypeSetupToken {
		return true
	}
	return false
}

// SupportedQuotaWindows 返回账号支持的窗口类型列表。
func SupportedQuotaWindows(account *Account) []string {
	if !SupportsQuotaWindowHistory(account) {
		return []string{}
	}
	return []string{QuotaWindowType5h, QuotaWindowType7d}
}

// NormalizeQuotaWindowType 校验并归一化 window_type 参数，空串表示全部窗口。
func NormalizeQuotaWindowType(raw string) (string, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	switch trimmed {
	case "", QuotaWindowType5h, QuotaWindowType7d:
		return trimmed, true
	default:
		return "", false
	}
}

func quotaWindowDuration(windowType string) (time.Duration, bool) {
	switch windowType {
	case QuotaWindowType5h:
		return quotaWindow5hDuration, true
	case QuotaWindowType7d:
		return quotaWindow7dDuration, true
	default:
		return 0, false
	}
}

func normalizeQuotaWindowAnchor(windowType string, resetsAt time.Time) (windowStart, windowEnd time.Time, ok bool) {
	dur, valid := quotaWindowDuration(windowType)
	if !valid || resetsAt.IsZero() {
		return time.Time{}, time.Time{}, false
	}
	// 按秒截断，避免上游毫秒级抖动导致同一期产生多条记录。
	windowEnd = resetsAt.UTC().Truncate(time.Second)
	windowStart = windowEnd.Add(-dur)
	return windowStart, windowEnd, true
}

func sanitizeUtilization(val float64) float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0
	}
	return val
}

func buildQuotaWindowObservationsFromUsage(account *Account, usage *UsageInfo, pauseTriggered bool) []AccountQuotaWindowObservation {
	if account == nil || account.ID <= 0 || usage == nil || !SupportsQuotaWindowHistory(account) {
		return nil
	}
	platform := strings.ToLower(strings.TrimSpace(account.Platform))
	observations := make([]AccountQuotaWindowObservation, 0, 2)

	appendWindow := func(windowType string, progress *UsageProgress) {
		if progress == nil || progress.ResetsAt == nil || progress.ResetsAt.IsZero() {
			return
		}
		windowStart, windowEnd, ok := normalizeQuotaWindowAnchor(windowType, *progress.ResetsAt)
		if !ok {
			return
		}
		observations = append(observations, AccountQuotaWindowObservation{
			AccountID:      account.ID,
			Platform:       platform,
			WindowType:     windowType,
			WindowStart:    windowStart,
			WindowEnd:      windowEnd,
			Utilization:    sanitizeUtilization(progress.Utilization),
			PauseTriggered: pauseTriggered,
		})
	}

	appendWindow(QuotaWindowType5h, usage.FiveHour)
	appendWindow(QuotaWindowType7d, usage.SevenDay)
	return observations
}

// ObserveAccountQuotaWindows 非阻塞异步记录账号当前 5h/7d 窗口利用率水位与停调状态。
func (s *AccountUsageService) ObserveAccountQuotaWindows(_ context.Context, account *Account, usage *UsageInfo, pauseTriggered bool) {
	if s == nil {
		return
	}
	ObserveAccountQuotaWindowsAsync(s.usageLogRepo, account, usage, pauseTriggered)
}

// ObserveAccountQuotaWindowsAsync 异步将 UsageInfo 中的 5h/7d 窗口观测写入历史表，绝不阻塞热路径。
func ObserveAccountQuotaWindowsAsync(usageLogRepo UsageLogRepository, account *Account, usage *UsageInfo, pauseTriggered bool) {
	if usageLogRepo == nil {
		return
	}
	store, ok := usageLogRepo.(AccountQuotaWindowHistoryStore)
	if !ok {
		return
	}
	observations := buildQuotaWindowObservationsFromUsage(account, usage, pauseTriggered)
	if len(observations) == 0 {
		return
	}
	dispatchQuotaWindowObservationsAsync(store, observations)
}

// ObserveAccountQuotaWindowPauseAsync 在阈值停调触发时异步记录停调标记与当前水位。
func ObserveAccountQuotaWindowPauseAsync(
	usageLogRepo UsageLogRepository,
	account *Account,
	windowType string,
	resetsAt time.Time,
	utilization float64,
) {
	if usageLogRepo == nil || account == nil || account.ID <= 0 || !SupportsQuotaWindowHistory(account) {
		return
	}
	store, ok := usageLogRepo.(AccountQuotaWindowHistoryStore)
	if !ok {
		return
	}
	normType, valid := NormalizeQuotaWindowType(windowType)
	if !valid || normType == "" {
		return
	}
	windowStart, windowEnd, ok := normalizeQuotaWindowAnchor(normType, resetsAt)
	if !ok {
		return
	}
	obs := AccountQuotaWindowObservation{
		AccountID:      account.ID,
		Platform:       strings.ToLower(strings.TrimSpace(account.Platform)),
		WindowType:     normType,
		WindowStart:    windowStart,
		WindowEnd:      windowEnd,
		Utilization:    sanitizeUtilization(utilization),
		PauseTriggered: true,
	}
	dispatchQuotaWindowObservationsAsync(store, []AccountQuotaWindowObservation{obs})
}

func dispatchQuotaWindowObservationsAsync(store AccountQuotaWindowHistoryStore, observations []AccountQuotaWindowObservation) {
	if store == nil || len(observations) == 0 {
		return
	}
	batch := make([]AccountQuotaWindowObservation, len(observations))
	copy(batch, observations)

	go func(items []AccountQuotaWindowObservation) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Warn("account_quota_window_observation_panic", "panic", rec)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), quotaWindowObservationTimeout)
		defer cancel()
		for _, item := range items {
			if err := store.UpsertAccountQuotaWindowObservation(ctx, item); err != nil {
				slog.Warn("account_quota_window_observation_upsert_failed",
					"account_id", item.AccountID,
					"window_type", item.WindowType,
					"window_end", item.WindowEnd.UTC(),
					"error", err)
			}
		}
	}(batch)
}

// GetAccountQuotaWindowHistory 查询账号 5h/7d 周期历史，对当前活跃窗口实时聚合 usage_logs 合并返回，
// 并为每期计算满额折算估算值。
func (s *AccountUsageService) GetAccountQuotaWindowHistory(
	ctx context.Context,
	account *Account,
	windowType string,
	limit int,
) (*AccountQuotaWindowHistoryResult, error) {
	if account == nil {
		return nil, fmt.Errorf("account is required")
	}
	normWindowType, valid := NormalizeQuotaWindowType(windowType)
	if !valid {
		return nil, fmt.Errorf("invalid window_type: %s", windowType)
	}
	if limit <= 0 {
		limit = defaultQuotaWindowHistoryLimit
	}
	if limit > maxQuotaWindowHistoryLimit {
		limit = maxQuotaWindowHistoryLimit
	}

	supported := SupportsQuotaWindowHistory(account)
	result := &AccountQuotaWindowHistoryResult{
		AccountID:        account.ID,
		AccountName:      account.Name,
		Platform:         account.Platform,
		AccountType:      account.Type,
		Supported:        supported,
		SupportedWindows: SupportedQuotaWindows(account),
		Items:            []AccountQuotaWindowHistoryRecord{},
	}
	if !supported || s == nil || s.usageLogRepo == nil {
		return result, nil
	}

	store, ok := s.usageLogRepo.(AccountQuotaWindowHistoryStore)
	if !ok {
		return result, nil
	}

	records, err := store.ListAccountQuotaWindowHistory(ctx, account.ID, normWindowType, limit)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	merged := s.mergeLiveQuotaWindowHistory(ctx, store, account, normWindowType, records, now, limit)
	result.Items = merged
	return result, nil
}

type quotaWindowKey struct {
	windowType string
	windowEnd  int64
}

func (s *AccountUsageService) mergeLiveQuotaWindowHistory(
	ctx context.Context,
	store AccountQuotaWindowHistoryStore,
	account *Account,
	windowTypeFilter string,
	dbRecords []AccountQuotaWindowHistoryRecord,
	now time.Time,
	limit int,
) []AccountQuotaWindowHistoryRecord {
	items := make([]AccountQuotaWindowHistoryRecord, 0, len(dbRecords)+2)
	indexByKey := make(map[quotaWindowKey]int, len(dbRecords)+2)

	for _, rec := range dbRecords {
		rec.WindowStart = rec.WindowStart.UTC()
		rec.WindowEnd = rec.WindowEnd.UTC().Truncate(time.Second)
		if rec.ModelBreakdown == nil {
			rec.ModelBreakdown = []AccountQuotaWindowModelBreakdown{}
		}
		key := quotaWindowKey{windowType: rec.WindowType, windowEnd: rec.WindowEnd.Unix()}
		indexByKey[key] = len(items)
		items = append(items, rec)
	}

	liveUsage := s.buildLocalQuotaSnapshotForAccount(account, now)
	liveObservations := buildQuotaWindowObservationsFromUsage(account, liveUsage, false)
	for _, obs := range liveObservations {
		if windowTypeFilter != "" && obs.WindowType != windowTypeFilter {
			continue
		}
		// 仅对尚未结束（或仍在缓冲期内）的当前活跃周期做实时补充。
		if !obs.WindowEnd.After(now) {
			continue
		}
		key := quotaWindowKey{windowType: obs.WindowType, windowEnd: obs.WindowEnd.Unix()}
		if idx, exists := indexByKey[key]; exists {
			if items[idx].Status == QuotaWindowStatusActive {
				if obs.Utilization > items[idx].PeakUtilization {
					items[idx].PeakUtilization = obs.Utilization
				}
				items[idx].LastUtilization = obs.Utilization
			}
			continue
		}
		indexByKey[key] = len(items)
		items = append(items, AccountQuotaWindowHistoryRecord{
			AccountID:       obs.AccountID,
			Platform:        obs.Platform,
			WindowType:      obs.WindowType,
			WindowStart:     obs.WindowStart,
			WindowEnd:       obs.WindowEnd,
			PeakUtilization: obs.Utilization,
			LastUtilization: obs.Utilization,
			Status:          QuotaWindowStatusActive,
			ModelBreakdown:  []AccountQuotaWindowModelBreakdown{},
			CreatedAt:       now,
			UpdatedAt:       now,
		})
	}

	// 对处于 active 状态的周期实时从 usage_logs 聚合最新用量与按模型明细。
	for i := range items {
		if items[i].Status != QuotaWindowStatusActive {
			continue
		}
		queryEnd := now
		if items[i].WindowEnd.Before(queryEnd) {
			queryEnd = items[i].WindowEnd
		}
		if !queryEnd.After(items[i].WindowStart) {
			continue
		}
		breakdown, err := store.GetAccountWindowModelBreakdown(ctx, account.ID, items[i].WindowStart, queryEnd)
		if err != nil {
			slog.Warn("account_quota_window_live_breakdown_failed",
				"account_id", account.ID,
				"window_type", items[i].WindowType,
				"window_end", items[i].WindowEnd,
				"error", err)
			continue
		}
		applyModelBreakdownToRecord(&items[i], breakdown)
	}

	sort.Slice(items, func(i, j int) bool {
		if !items[i].WindowEnd.Equal(items[j].WindowEnd) {
			return items[i].WindowEnd.After(items[j].WindowEnd)
		}
		return items[i].WindowType < items[j].WindowType
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}

	for i := range items {
		if items[i].ModelBreakdown == nil {
			items[i].ModelBreakdown = []AccountQuotaWindowModelBreakdown{}
		}
		populateQuotaWindowFullEstimates(&items[i])
	}
	return items
}

// buildLocalQuotaSnapshotForAccount 仅从已加载的 account 内存快照提取当前 5h/7d 窗口信息，
// 不发起任何上游网络探测，确保历史查询低延迟。
func (s *AccountUsageService) buildLocalQuotaSnapshotForAccount(account *Account, now time.Time) *UsageInfo {
	if account == nil {
		return nil
	}
	if account.Platform == PlatformOpenAI && account.Type == AccountTypeOAuth {
		usage := &UsageInfo{UpdatedAt: &now}
		applyExtraToUsage(usage, account.Extra, now)
		return usage
	}
	if account.IsAnthropicOAuthOrSetupToken() || account.Type == AccountTypeSetupToken {
		usage := s.estimateSetupTokenUsage(account)
		usage.SevenDay = buildPassiveUsageWindow(account.Extra, "passive_usage_7d_utilization", "passive_usage_7d_reset")
		return usage
	}
	return nil
}

func applyModelBreakdownToRecord(rec *AccountQuotaWindowHistoryRecord, breakdown []AccountQuotaWindowModelBreakdown) {
	if rec == nil {
		return
	}
	if breakdown == nil {
		breakdown = []AccountQuotaWindowModelBreakdown{}
	}
	var (
		totalRequests       int64
		totalTokens         int64
		inputTokens         int64
		outputTokens        int64
		cacheReadTokens     int64
		cacheCreationTokens int64
		totalCost           float64
		totalUserCost       float64
	)
	for _, item := range breakdown {
		totalRequests += item.Requests
		totalTokens += item.TotalTokens
		inputTokens += item.InputTokens
		outputTokens += item.OutputTokens
		cacheReadTokens += item.CacheReadTokens
		cacheCreationTokens += item.CacheCreationTokens
		totalCost += item.Cost
		totalUserCost += item.UserCost
	}
	rec.TotalRequests = totalRequests
	rec.TotalTokens = totalTokens
	rec.InputTokens = inputTokens
	rec.OutputTokens = outputTokens
	rec.CacheReadTokens = cacheReadTokens
	rec.CacheCreationTokens = cacheCreationTokens
	rec.TotalCost = totalCost
	rec.TotalUserCost = totalUserCost
	rec.ModelBreakdown = breakdown
}

func populateQuotaWindowFullEstimates(rec *AccountQuotaWindowHistoryRecord) {
	if rec == nil {
		return
	}
	if rec.PeakUtilization < quotaWindowEstimateMinPeakUtilization || math.IsNaN(rec.PeakUtilization) || math.IsInf(rec.PeakUtilization, 0) {
		rec.EstimatedFullRequests = nil
		rec.EstimatedFullTokens = nil
		rec.EstimatedFullCost = nil
		return
	}
	ratio := rec.PeakUtilization / 100.0
	if ratio <= 0 {
		rec.EstimatedFullRequests = nil
		rec.EstimatedFullTokens = nil
		rec.EstimatedFullCost = nil
		return
	}
	estRequests := float64(rec.TotalRequests) / ratio
	estTokens := float64(rec.TotalTokens) / ratio
	estCost := rec.TotalCost / ratio
	rec.EstimatedFullRequests = &estRequests
	rec.EstimatedFullTokens = &estTokens
	rec.EstimatedFullCost = &estCost
}

// SettleActiveQuotaWindowHistory 扫描所有 active 状态的周期窗口，刷新聚合用量与模型明细，
// 并将已超过 window_end + 2 分钟缓冲期的记录封存为 settled。
func (s *UsageCleanupService) SettleActiveQuotaWindowHistory(ctx context.Context) (processed int, settled int, err error) {
	if s == nil || s.repo == nil {
		return 0, 0, nil
	}
	store, ok := s.repo.(AccountQuotaWindowHistorySettlerStore)
	if !ok {
		return 0, 0, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return settleActiveQuotaWindowHistoryAt(ctx, store, time.Now().UTC())
}

func settleActiveQuotaWindowHistoryAt(
	ctx context.Context,
	store AccountQuotaWindowHistorySettlerStore,
	now time.Time,
) (processed int, settled int, err error) {
	if store == nil {
		return 0, 0, nil
	}
	records, err := store.ListActiveQuotaWindowHistory(ctx, defaultQuotaWindowActiveListLimit)
	if err != nil {
		return 0, 0, err
	}
	nowUTC := now.UTC()
	for _, rec := range records {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return processed, settled, ctxErr
		}
		windowStart := rec.WindowStart.UTC()
		windowEnd := rec.WindowEnd.UTC()
		queryEnd := nowUTC
		if windowEnd.Before(queryEnd) {
			queryEnd = windowEnd
		}

		var breakdown []AccountQuotaWindowModelBreakdown
		if queryEnd.After(windowStart) {
			breakdown, err = store.GetAccountWindowModelBreakdown(ctx, rec.AccountID, windowStart, queryEnd)
			if err != nil {
				slog.Warn("account_quota_window_settle_breakdown_failed",
					"history_id", rec.ID,
					"account_id", rec.AccountID,
					"window_type", rec.WindowType,
					"error", err)
				continue
			}
		}

		applyModelBreakdownToRecord(&rec, breakdown)
		shouldSettle := !nowUTC.Before(windowEnd.Add(quotaWindowSettleGracePeriod))
		update := AccountQuotaWindowSnapshotUpdate{
			ID:                  rec.ID,
			TotalRequests:       rec.TotalRequests,
			TotalTokens:         rec.TotalTokens,
			InputTokens:         rec.InputTokens,
			OutputTokens:        rec.OutputTokens,
			CacheReadTokens:     rec.CacheReadTokens,
			CacheCreationTokens: rec.CacheCreationTokens,
			TotalCost:           rec.TotalCost,
			TotalUserCost:       rec.TotalUserCost,
			ModelBreakdown:      rec.ModelBreakdown,
			Settle:              shouldSettle,
		}
		if updateErr := store.UpdateAccountQuotaWindowSnapshot(ctx, update); updateErr != nil {
			slog.Warn("account_quota_window_settle_update_failed",
				"history_id", rec.ID,
				"account_id", rec.AccountID,
				"window_type", rec.WindowType,
				"settle", shouldSettle,
				"error", updateErr)
			continue
		}
		processed++
		if shouldSettle {
			settled++
		}
	}
	return processed, settled, nil
}
