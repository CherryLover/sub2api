package service

// =============================================================================
// 账号 5h / 7d 周期额度历史 —— 领域模型与公共契约
// -----------------------------------------------------------------------------
//   account_quota_window_history.go  领域类型、仓储契约、支持判定、窗口锚点（本文件）
//   account_quota_window_observe.go  写入侧：从用量快照/停调事件生成观测并投递 worker
//   account_quota_window_worker.go   写入侧：观测落库 + 定时聚合同步与过期封存
//   account_quota_window_query.go    读取侧：历史列表、当前期实时合并、满额折算
// =============================================================================

import (
	"context"
	"math"
	"strings"
	"time"
)

const (
	QuotaWindowType5h = "5h"
	QuotaWindowType7d = "7d"

	QuotaWindowStatusActive  = "active"
	QuotaWindowStatusSettled = "settled"

	// QuotaWindowAnchorTolerance 同一期窗口 window_end 的抖动容忍度。
	// OpenAI 的 reset_at 由「响应时刻 + reset_after_seconds」推算，每次观测漂移 1~2 秒；
	// 容忍度内的观测视为同一期，避免一期被拆成多条记录。远小于 5h，不会误并相邻两期。
	QuotaWindowAnchorTolerance = 2 * time.Minute

	quotaWindow5hDuration = 5 * time.Hour
	quotaWindow7dDuration = 7 * 24 * time.Hour
)

// -----------------------------------------------------------------------------
// 领域类型
// -----------------------------------------------------------------------------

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

// AccountQuotaWindowUsageTotals 是一期窗口的用量汇总。
// 以匿名字段嵌入 AccountQuotaWindowHistoryRecord，JSON 字段平铺在记录上。
type AccountQuotaWindowUsageTotals struct {
	TotalRequests       int64   `json:"total_requests"`
	TotalTokens         int64   `json:"total_tokens"`
	InputTokens         int64   `json:"input_tokens"`
	OutputTokens        int64   `json:"output_tokens"`
	CacheReadTokens     int64   `json:"cache_read_tokens"`
	CacheCreationTokens int64   `json:"cache_creation_tokens"`
	TotalCost           float64 `json:"total_cost"`
	TotalUserCost       float64 `json:"total_user_cost"`
}

// AccountQuotaWindowHistoryRecord 表示单期 5h / 7d 窗口的持久化历史与实时合并快照。
type AccountQuotaWindowHistoryRecord struct {
	ID              int64     `json:"id"`
	AccountID       int64     `json:"account_id"`
	Platform        string    `json:"platform"`
	WindowType      string    `json:"window_type"`
	WindowStart     time.Time `json:"window_start"`
	WindowEnd       time.Time `json:"window_end"`
	PeakUtilization float64   `json:"peak_utilization"`
	LastUtilization float64   `json:"last_utilization"`
	PauseTriggered  bool      `json:"pause_triggered"`

	AccountQuotaWindowUsageTotals
	ModelBreakdown []AccountQuotaWindowModelBreakdown `json:"model_breakdown"`

	Status    string     `json:"status"`
	SettledAt *time.Time `json:"settled_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`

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
	ID             int64
	Totals         AccountQuotaWindowUsageTotals
	ModelBreakdown []AccountQuotaWindowModelBreakdown
	Settle         bool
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

// QuotaWindowCursor 是封存扫描的键集游标；零值表示从头开始。
type QuotaWindowCursor struct {
	WindowEnd time.Time
	ID        int64
}

// AccountQuotaWindowHistoryRepository 周期历史表 + usage_logs 聚合的数据访问契约。
type AccountQuotaWindowHistoryRepository interface {
	// UpsertAccountQuotaWindowObservation 按 (account_id, window_type, window_end±容忍度) 幂等写入水位；
	// 已封存的周期不再被改写。
	UpsertAccountQuotaWindowObservation(ctx context.Context, obs AccountQuotaWindowObservation) error
	// UpdateAccountQuotaWindowSnapshot 回写聚合快照，Settle=true 时同时封存；仅作用于 active 记录。
	UpdateAccountQuotaWindowSnapshot(ctx context.Context, update AccountQuotaWindowSnapshotUpdate) error
	// ListDueQuotaWindowHistory 列出 window_end <= dueBefore 的 active 记录，
	// 按 (window_end, id) 升序、严格位于 after 之后（键集游标）。
	ListDueQuotaWindowHistory(ctx context.Context, dueBefore time.Time, after QuotaWindowCursor, limit int) ([]AccountQuotaWindowHistoryRecord, error)
	// ListAccountQuotaWindowHistory 列出账号历史（windowType 为空表示全部），按 window_end 降序。
	ListAccountQuotaWindowHistory(ctx context.Context, accountID int64, windowType string, limit int) ([]AccountQuotaWindowHistoryRecord, error)
	// GetAccountWindowModelBreakdown 聚合 usage_logs 中 [startTime, endTime) 的按模型用量。
	GetAccountWindowModelBreakdown(ctx context.Context, accountID int64, startTime, endTime time.Time) ([]AccountQuotaWindowModelBreakdown, error)
}

// -----------------------------------------------------------------------------
// 支持判定
// -----------------------------------------------------------------------------

// SupportsQuotaWindowHistory 判定账号是否属于首批支持 5h/7d 周期历史追踪的上游类型：
// OpenAI OAuth、Anthropic OAuth / SetupToken。
func SupportsQuotaWindowHistory(account *Account) bool {
	if account == nil {
		return false
	}
	return account.IsOpenAIOAuth() || account.IsAnthropicOAuthOrSetupToken()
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
	if trimmed == "" {
		return "", true
	}
	_, ok := quotaWindowDuration(trimmed)
	return trimmed, ok
}

// -----------------------------------------------------------------------------
// 窗口锚点与汇总
// -----------------------------------------------------------------------------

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

// normalizeQuotaWindowAnchor 以 reset 时刻为锚点（按秒截断）反推本期起止。
func normalizeQuotaWindowAnchor(windowType string, resetsAt time.Time) (windowStart, windowEnd time.Time, ok bool) {
	dur, valid := quotaWindowDuration(windowType)
	if !valid || resetsAt.IsZero() {
		return time.Time{}, time.Time{}, false
	}
	windowEnd = resetsAt.UTC().Truncate(time.Second)
	return windowEnd.Add(-dur), windowEnd, true
}

// isSameQuotaWindowEnd 判断两个 window_end 是否落在同一期（容忍度内）。
func isSameQuotaWindowEnd(a, b time.Time) bool {
	diff := a.Sub(b)
	return diff <= QuotaWindowAnchorTolerance && diff >= -QuotaWindowAnchorTolerance
}

func sanitizeUtilization(val float64) float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0
	}
	return val
}

func sumQuotaWindowBreakdown(items []AccountQuotaWindowModelBreakdown) AccountQuotaWindowUsageTotals {
	var totals AccountQuotaWindowUsageTotals
	for _, item := range items {
		totals.TotalRequests += item.Requests
		totals.TotalTokens += item.TotalTokens
		totals.InputTokens += item.InputTokens
		totals.OutputTokens += item.OutputTokens
		totals.CacheReadTokens += item.CacheReadTokens
		totals.CacheCreationTokens += item.CacheCreationTokens
		totals.TotalCost += item.Cost
		totals.TotalUserCost += item.UserCost
	}
	return totals
}

// fetchQuotaWindowBreakdown 聚合 [window_start, min(window_end, now)) 的按模型用量；
// 窗口尚未开始时返回空集，结果永不为 nil。
func fetchQuotaWindowBreakdown(
	ctx context.Context,
	repo AccountQuotaWindowHistoryRepository,
	rec *AccountQuotaWindowHistoryRecord,
	now time.Time,
) ([]AccountQuotaWindowModelBreakdown, error) {
	start, end := rec.WindowStart.UTC(), rec.WindowEnd.UTC()
	if now.Before(end) {
		end = now
	}
	if !end.After(start) {
		return []AccountQuotaWindowModelBreakdown{}, nil
	}
	items, err := repo.GetAccountWindowModelBreakdown(ctx, rec.AccountID, start, end)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []AccountQuotaWindowModelBreakdown{}
	}
	return items, nil
}
