package service

import (
	"context"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// ============================================================================
// 按模型汇总的上游错误（周期明细页「按模型汇总」视图）
// ----------------------------------------------------------------------------
// 统计口径（仓储 SQL 与这里必须一致，改一处要同步另一处）：
//
//   - 数据源：ops_error_logs，时间窗 [since, until)，默认 24h，最长 7d（超出截到 7d）。
//   - 模型：COALESCE(NULLIF(requested_model, ''), model)，即客户端请求的模型名；
//     与 model_rate_limits 的 scope 推导入口（modelCooldownScope）同源。
//   - 账号明细只收「带 account_id 的上游错误」：
//     account_id 非空、模型非空、非 count_tokens、
//     error_phase 不是 request / auth / routing（本地鉴权、本地限流、调度失败），
//     且客户端或上游状态码 >= 400（换号兜住的上游失败也算）。
//   - 状态码分档：上游状态码 >= 400 时取上游码，否则取客户端码。
//     429 → count_429；>= 500（含 529）→ count_5xx；其余 4xx → count_other。
//   - 「无可用账号」单独计数：account_id 为空且 error_phase = routing 的行，
//     不进账号明细，也不进 total。
// ============================================================================

const (
	opsModelErrorDefaultRange = 24 * time.Hour
	opsModelErrorMaxRange     = 7 * 24 * time.Hour
)

// OpsModelErrorSummaryFilter 是接口入参（since/until 为零值表示用默认）。
type OpsModelErrorSummaryFilter struct {
	Since    time.Time
	Until    time.Time
	Platform string
	GroupID  *int64
}

// OpsModelErrorStatusRow 是 (模型, 账号, 状态码) 一档的计数。
type OpsModelErrorStatusRow struct {
	Model      string
	AccountID  int64
	StatusCode int
	Count      int64
	LastAt     time.Time
}

// OpsModelErrorLastRow 是 (模型, 账号) 最近一行错误的上游报错原文（未脱敏）。
type OpsModelErrorLastRow struct {
	Model     string
	AccountID int64
	At        time.Time
	Message   string
}

// OpsModelNoAccountRow 是某模型「无可用账号」的计数。
type OpsModelNoAccountRow struct {
	Model  string
	Count  int64
	LastAt time.Time
}

// OpsModelErrorRows 是仓储一次取回的原始聚合行。
// Truncated 表示某条查询触发了 LIMIT 防护，结果不完整。
type OpsModelErrorRows struct {
	Statuses  []OpsModelErrorStatusRow
	Lasts     []OpsModelErrorLastRow
	NoAccount []OpsModelNoAccountRow
	Truncated bool
}

// OpsModelErrorSummaryReader 是可选的 OpsRepository 能力（理由同 OpsAccountErrorSummaryReader：
// 不加进 OpsRepository 接口，避免所有测试替身一起编译失败）。
type OpsModelErrorSummaryReader interface {
	GetModelErrorRows(ctx context.Context, f *OpsModelErrorSummaryFilter) (*OpsModelErrorRows, error)
}

// OpsModelErrorAccount 是某模型下一个账号的明细。
type OpsModelErrorAccount struct {
	AccountID     int64         `json:"account_id"`
	AccountName   string        `json:"account_name"`
	Platform      string        `json:"platform"`
	Total         int64         `json:"total"`
	StatusCounts  map[int]int64 `json:"status_counts"`
	LastAt        time.Time     `json:"last_at"`
	LastMessage   string        `json:"last_message"`
	CoolingDown   bool          `json:"cooling_down"`
	CooldownUntil *time.Time    `json:"cooldown_until,omitempty"`
}

// OpsModelErrorItem 是一模型一行的汇总。
type OpsModelErrorItem struct {
	Model          string                  `json:"model"`
	Total          int64                   `json:"total"`
	AccountCount   int                     `json:"account_count"`
	Count429       int64                   `json:"count_429"`
	Count5xx       int64                   `json:"count_5xx"`
	CountOther     int64                   `json:"count_other"`
	NoAccountCount int64                   `json:"no_account_count"`
	LastAt         *time.Time              `json:"last_at"`
	Accounts       []*OpsModelErrorAccount `json:"accounts"`
}

// OpsModelErrorSummary 是接口返回体。
type OpsModelErrorSummary struct {
	Since     time.Time            `json:"since"`
	Until     time.Time            `json:"until"`
	Truncated bool                 `json:"truncated"`
	Models    []*OpsModelErrorItem `json:"models"`
}

// GetModelErrorSummary 按模型汇总时间窗内的上游错误，并附账号明细与当前冷却。
func (s *OpsService) GetModelErrorSummary(ctx context.Context, f OpsModelErrorSummaryFilter) (*OpsModelErrorSummary, error) {
	if err := s.RequireMonitoringEnabled(ctx); err != nil {
		return nil, err
	}
	reader, ok := s.opsRepo.(OpsModelErrorSummaryReader)
	if !ok {
		return nil, infraerrors.ServiceUnavailable("OPS_REPO_UNAVAILABLE", "Model error summary unavailable")
	}
	now := time.Now().UTC()
	if err := normalizeOpsModelErrorFilter(&f, now); err != nil {
		return nil, err
	}
	rows, err := reader.GetModelErrorRows(ctx, &f)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = &OpsModelErrorRows{}
	}
	models := buildOpsModelErrorItems(rows)
	s.enrichOpsModelErrorAccounts(ctx, models, now)
	return &OpsModelErrorSummary{Since: f.Since, Until: f.Until, Truncated: rows.Truncated, Models: models}, nil
}

// normalizeOpsModelErrorFilter 补默认时间窗并把跨度截到 7d（截 since，保留 until）。
func normalizeOpsModelErrorFilter(f *OpsModelErrorSummaryFilter, now time.Time) error {
	if f.Until.IsZero() || f.Until.After(now) {
		f.Until = now
	}
	if f.Since.IsZero() {
		f.Since = f.Until.Add(-opsModelErrorDefaultRange)
	}
	f.Since, f.Until = f.Since.UTC(), f.Until.UTC()
	if !f.Since.Before(f.Until) {
		return infraerrors.BadRequest("INVALID_TIME_RANGE", "since must be before until")
	}
	if f.Until.Sub(f.Since) > opsModelErrorMaxRange {
		f.Since = f.Until.Add(-opsModelErrorMaxRange)
	}
	if f.GroupID != nil && *f.GroupID <= 0 {
		f.GroupID = nil
	}
	return nil
}
