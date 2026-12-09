package service

// =============================================================================
// 账号周期额度历史 —— 读取侧
// -----------------------------------------------------------------------------
//   已持久化历史 ──┐
//                  ├─ 按 (window_type, window_end±容忍度) 合并 ─ active 期实时聚合 usage_logs
//   账号内存快照 ──┘                                          └─ 排序截断 ─ 满额折算
// 查询绝不发起上游探测，只读本地快照与数据库，保证低延迟。
// =============================================================================

import (
	"context"
	"log/slog"
	"math"
	"sort"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	defaultQuotaWindowHistoryLimit = 30
	maxQuotaWindowHistoryLimit     = 100

	// 峰值利用率低于该值时折算误差过大（分母过小），不给出满额估算。
	quotaWindowEstimateMinPeakUtilization = 5.0
)

// GetAccountQuotaWindowHistory 查询账号 5h/7d 周期历史：合并当前期实时用量，并为每期计算满额折算。
func (s *AccountUsageService) GetAccountQuotaWindowHistory(
	ctx context.Context,
	account *Account,
	windowType string,
	limit int,
) (*AccountQuotaWindowHistoryResult, error) {
	if account == nil {
		return nil, infraerrors.BadRequest("ACCOUNT_REQUIRED", "account is required")
	}
	normWindowType, valid := NormalizeQuotaWindowType(windowType)
	if !valid {
		return nil, infraerrors.BadRequest("INVALID_QUOTA_WINDOW_TYPE", "window_type must be one of: 5h, 7d")
	}
	result := newQuotaWindowHistoryResult(account)
	if !result.Supported || s == nil {
		return result, nil
	}
	repo := s.loadQuotaWindowDeps().repo
	if repo == nil {
		return result, nil
	}
	limit = clampQuotaWindowHistoryLimit(limit)
	stored, err := repo.ListAccountQuotaWindowHistory(ctx, account.ID, normWindowType, limit)
	if err != nil {
		return nil, err
	}
	result.Items = s.mergeLiveQuotaWindows(ctx, account, normWindowType, stored, limit)
	return result, nil
}

func newQuotaWindowHistoryResult(account *Account) *AccountQuotaWindowHistoryResult {
	return &AccountQuotaWindowHistoryResult{
		AccountID:        account.ID,
		AccountName:      account.Name,
		Platform:         account.Platform,
		AccountType:      account.Type,
		Supported:        SupportsQuotaWindowHistory(account),
		SupportedWindows: SupportedQuotaWindows(account),
		Items:            []AccountQuotaWindowHistoryRecord{},
	}
}

func clampQuotaWindowHistoryLimit(limit int) int {
	if limit <= 0 {
		return defaultQuotaWindowHistoryLimit
	}
	return min(limit, maxQuotaWindowHistoryLimit)
}

func (s *AccountUsageService) mergeLiveQuotaWindows(
	ctx context.Context,
	account *Account,
	windowTypeFilter string,
	stored []AccountQuotaWindowHistoryRecord,
	limit int,
) []AccountQuotaWindowHistoryRecord {
	now := time.Now().UTC()
	items := normalizeStoredQuotaWindows(stored)
	live := buildQuotaWindowObservations(account, s.buildLocalQuotaSnapshotForAccount(account, now), now)
	items = mergeQuotaWindowObservations(items, filterQuotaWindowObservations(live, windowTypeFilter), now)
	s.refreshActiveQuotaWindowUsage(ctx, items, now)
	return finalizeQuotaWindowItems(items, limit)
}

// buildLocalQuotaSnapshotForAccount 仅从已加载的 account 内存快照提取当前 5h/7d 窗口信息，
// 不发起任何上游网络探测。
func (s *AccountUsageService) buildLocalQuotaSnapshotForAccount(account *Account, now time.Time) *UsageInfo {
	if account.IsOpenAIOAuth() {
		usage := &UsageInfo{UpdatedAt: &now}
		applyExtraToUsage(usage, account.Extra, now)
		return usage
	}
	if account.IsAnthropicOAuthOrSetupToken() {
		usage := s.estimateSetupTokenUsage(account)
		usage.SevenDay = buildPassiveUsageWindow(account.Extra, "passive_usage_7d_utilization", "passive_usage_7d_reset")
		return usage
	}
	return nil
}

func normalizeStoredQuotaWindows(stored []AccountQuotaWindowHistoryRecord) []AccountQuotaWindowHistoryRecord {
	items := make([]AccountQuotaWindowHistoryRecord, 0, len(stored)+2)
	for _, rec := range stored {
		rec.WindowStart = rec.WindowStart.UTC()
		rec.WindowEnd = rec.WindowEnd.UTC()
		if rec.ModelBreakdown == nil {
			rec.ModelBreakdown = []AccountQuotaWindowModelBreakdown{}
		}
		items = append(items, rec)
	}
	return items
}

func filterQuotaWindowObservations(observations []AccountQuotaWindowObservation, windowType string) []AccountQuotaWindowObservation {
	if windowType == "" {
		return observations
	}
	filtered := make([]AccountQuotaWindowObservation, 0, len(observations))
	for _, obs := range observations {
		if obs.WindowType == windowType {
			filtered = append(filtered, obs)
		}
	}
	return filtered
}

// mergeQuotaWindowObservations 把实时观测并入已持久化记录：命中同一期则刷新水位，否则补一条 active 记录。
func mergeQuotaWindowObservations(
	items []AccountQuotaWindowHistoryRecord,
	observations []AccountQuotaWindowObservation,
	now time.Time,
) []AccountQuotaWindowHistoryRecord {
	for _, obs := range observations {
		if idx := findQuotaWindowIndex(items, obs.WindowType, obs.WindowEnd); idx >= 0 {
			applyLiveUtilization(&items[idx], obs.Utilization)
			continue
		}
		items = append(items, newLiveQuotaWindowRecord(obs, now))
	}
	return items
}

func findQuotaWindowIndex(items []AccountQuotaWindowHistoryRecord, windowType string, windowEnd time.Time) int {
	for i := range items {
		if items[i].WindowType == windowType && isSameQuotaWindowEnd(items[i].WindowEnd, windowEnd) {
			return i
		}
	}
	return -1
}

func applyLiveUtilization(rec *AccountQuotaWindowHistoryRecord, utilization float64) {
	if rec.Status != QuotaWindowStatusActive {
		return
	}
	rec.PeakUtilization = math.Max(rec.PeakUtilization, utilization)
	rec.LastUtilization = utilization
}

func newLiveQuotaWindowRecord(obs AccountQuotaWindowObservation, now time.Time) AccountQuotaWindowHistoryRecord {
	return AccountQuotaWindowHistoryRecord{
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
	}
}

// refreshActiveQuotaWindowUsage 对 active 期实时聚合 usage_logs；单期失败只记日志并保留库内快照。
func (s *AccountUsageService) refreshActiveQuotaWindowUsage(ctx context.Context, items []AccountQuotaWindowHistoryRecord, now time.Time) {
	repo := s.loadQuotaWindowDeps().repo
	for i := range items {
		if items[i].Status != QuotaWindowStatusActive {
			continue
		}
		breakdown, err := fetchQuotaWindowBreakdown(ctx, repo, &items[i], now)
		if err != nil {
			slog.Warn("account_quota_window_live_breakdown_failed",
				"account_id", items[i].AccountID,
				"window_type", items[i].WindowType,
				"window_end", items[i].WindowEnd,
				"error", err)
			continue
		}
		items[i].AccountQuotaWindowUsageTotals = sumQuotaWindowBreakdown(breakdown)
		items[i].ModelBreakdown = breakdown
	}
}

// finalizeQuotaWindowItems 按 window_end 降序（同刻 5h 在前）排序、截断并计算满额折算。
func finalizeQuotaWindowItems(items []AccountQuotaWindowHistoryRecord, limit int) []AccountQuotaWindowHistoryRecord {
	sort.SliceStable(items, func(i, j int) bool {
		if !items[i].WindowEnd.Equal(items[j].WindowEnd) {
			return items[i].WindowEnd.After(items[j].WindowEnd)
		}
		return items[i].WindowType < items[j].WindowType
	})
	if len(items) > limit {
		items = items[:limit]
	}
	for i := range items {
		populateQuotaWindowFullEstimates(&items[i])
	}
	return items
}

// populateQuotaWindowFullEstimates 满额折算：estimated_full_x = x / (peak_utilization / 100)。
func populateQuotaWindowFullEstimates(rec *AccountQuotaWindowHistoryRecord) {
	rec.EstimatedFullRequests, rec.EstimatedFullTokens, rec.EstimatedFullCost = nil, nil, nil
	peak := sanitizeUtilization(rec.PeakUtilization)
	if peak < quotaWindowEstimateMinPeakUtilization {
		return
	}
	ratio := peak / 100
	rec.EstimatedFullRequests = quotaWindowEstimate(float64(rec.TotalRequests), ratio)
	rec.EstimatedFullTokens = quotaWindowEstimate(float64(rec.TotalTokens), ratio)
	rec.EstimatedFullCost = quotaWindowEstimate(rec.TotalCost, ratio)
}

func quotaWindowEstimate(value, ratio float64) *float64 {
	estimate := value / ratio
	return &estimate
}
