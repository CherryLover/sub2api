package service

// =============================================================================
// Grok 额度观测 —— 数据模型与纯函数
// -----------------------------------------------------------------------------
//   上游响应 ──▶ buildGrokQuotaObservation ──▶ GrokQuotaObserver（异步采样 + 批量落库）
//
// 只采集、不决策：本文件的任何产物都不参与调度，只为日后推断窗口长度、
// 重置节奏与按模型的消耗曲线积累原始数据（accounts.extra 只保留最新快照，丢失了时间维度）。
// =============================================================================

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	"github.com/tidwall/gjson"
)

// 观测来源。
const (
	GrokQuotaObservationSourceResponse = "response" // 正常转发的上游响应
	GrokQuotaObservationSourceError    = "error"    // 上游错误响应（4xx/5xx，含无额度头的情况）
	GrokQuotaObservationSourceProbe    = "probe"    // 管理端主动额度探测
)

const (
	grokObservationMaxHeaders        = 40
	grokObservationMaxHeaderValueLen = 256
	grokObservationMaxMessageLen     = 300
)

// grokObservationHeaderKeywords 头名含任一关键字即视为额度相关（覆盖 x-ratelimit-*、retry-after 及非标准 x-* 头）。
var grokObservationHeaderKeywords = []string{
	"ratelimit", "rate-limit", "retry-after", "quota", "limit", "remaining", "reset",
	"usage", "tier", "entitlement", "plan", "subscription", "credit", "billing", "throttl",
}

// grokObservationSensitiveKeywords 头名含任一关键字即丢弃，优先级高于上面的白名单。
var grokObservationSensitiveKeywords = []string{
	"cookie", "auth", "secret", "session", "api-key", "apikey", "password", "signature", "csrf",
}

// GrokQuotaObservation 是 grok_quota_observations 表的一行。
type GrokQuotaObservation struct {
	ID                int64             `json:"id"`
	AccountID         int64             `json:"account_id"`
	Model             string            `json:"model"`
	ObservedAt        time.Time         `json:"observed_at"`
	StatusCode        int               `json:"status_code"`
	RequestsLimit     *int64            `json:"requests_limit"`
	RequestsRemaining *int64            `json:"requests_remaining"`
	TokensLimit       *int64            `json:"tokens_limit"`
	TokensRemaining   *int64            `json:"tokens_remaining"`
	Plan              string            `json:"plan,omitempty"`
	RequestID         string            `json:"request_id,omitempty"` // 与 usage_logs.request_id 同口径，用于关联本次请求的实际消耗
	Headers           map[string]string `json:"headers"`
	Message           string            `json:"message,omitempty"`
	Source            string            `json:"source"`
}

// GrokQuotaObservationFilter 查询条件；零值字段表示不过滤。
type GrokQuotaObservationFilter struct {
	AccountID int64
	Model     string
	Since     *time.Time
	Until     *time.Time
	Limit     int
}

// GrokQuotaObservationRepository 观测流水的持久化接口。
type GrokQuotaObservationRepository interface {
	InsertGrokQuotaObservations(ctx context.Context, rows []GrokQuotaObservation) error
	ListGrokQuotaObservations(ctx context.Context, filter GrokQuotaObservationFilter) ([]GrokQuotaObservation, error)
	DeleteGrokQuotaObservationsBefore(ctx context.Context, cutoff time.Time, batchSize int) (int64, error)
}

// grokQuotaObservationInput 网关侧一次观测的原材料。
type grokQuotaObservationInput struct {
	Account    *Account
	Model      string
	Source     string
	StatusCode int
	Headers    http.Header
	Snapshot   *xai.QuotaSnapshot // 已解析的快照；nil 时从 Headers 现场解析
	Body       []byte             // 仅错误响应携带，用于截取简短错误信息
	RequestID  string             // 由钩子按 usage_logs 口径填充（grokObservationRequestID）
}

// buildGrokQuotaObservation 把原材料压平成一行观测；不可观测（无账号）时返回 false。
func buildGrokQuotaObservation(in grokQuotaObservationInput, now time.Time) (GrokQuotaObservation, bool) {
	if in.Account == nil || in.Account.ID <= 0 {
		return GrokQuotaObservation{}, false
	}
	snapshot := in.Snapshot
	if snapshot == nil {
		snapshot = xai.ParseQuotaHeaders(in.Headers, in.StatusCode)
	}
	obs := GrokQuotaObservation{
		AccountID:  in.Account.ID,
		Model:      resolveGrokObservationModel(in.Model, snapshot),
		ObservedAt: now.UTC(),
		StatusCode: in.StatusCode,
		Plan:       resolveGrokObservationPlan(in.Account, snapshot),
		Headers:    extractGrokObservationHeaders(in.Headers),
		Message:    extractGrokObservationMessage(in.Body),
		Source:     in.Source,
		RequestID:  strings.TrimSpace(in.RequestID),
	}
	applyGrokObservationWindows(&obs, snapshot)
	return obs, true
}

// grokObservationRequestID 取与 usage_logs.request_id 同口径的请求 ID
// （client:<客户端ID> / local:<本地ID>，都没有时退回上游 x-request-id），观测行可直接 JOIN usage_logs。
// 注意：WS 模式的 usage_logs 记的是上游 response id，响应头阶段无从得知，这类行关联不上。
func grokObservationRequestID(ctx context.Context, headers http.Header) string {
	upstream := firstNonEmpty(headers.Get("x-request-id"), headers.Get("xai-request-id"))
	return resolveKnownUsageRequestID(ctx, upstream)
}

func applyGrokObservationWindows(obs *GrokQuotaObservation, snapshot *xai.QuotaSnapshot) {
	if snapshot == nil {
		return
	}
	// 复制指针指向的值：快照随后会被限流逻辑原地改写并写入 accounts.extra。
	if w := snapshot.Requests; w != nil {
		obs.RequestsLimit, obs.RequestsRemaining = cloneInt64Ptr(w.Limit), cloneInt64Ptr(w.Remaining)
	}
	if w := snapshot.Tokens; w != nil {
		obs.TokensLimit, obs.TokensRemaining = cloneInt64Ptr(w.Limit), cloneInt64Ptr(w.Remaining)
	}
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func resolveGrokObservationModel(model string, snapshot *xai.QuotaSnapshot) string {
	if snapshot != nil && strings.TrimSpace(snapshot.Model) != "" {
		return strings.TrimSpace(snapshot.Model)
	}
	// 与 stampGrokQuotaSnapshotForPlan 同一套归一化，保证响应/错误两条路径的 model 键一致。
	if model = strings.TrimSpace(model); model != "" {
		return xai.ResolveGrokTextResponsesModelID(model)
	}
	return ""
}

// resolveGrokObservationPlan 优先取响应头声明的套餐，其次取 4.5 窗口推断出的套餐（快照或账号历史快照）。
func resolveGrokObservationPlan(account *Account, snapshot *xai.QuotaSnapshot) string {
	if snapshot != nil {
		if plan := firstNonEmpty(snapshot.SubscriptionTier, snapshot.PlanFrom45Responses); plan != "" {
			return plan
		}
	}
	prev, _ := grokQuotaSnapshotFromExtra(account.Extra)
	if prev == nil {
		return ""
	}
	return firstNonEmpty(prev.SubscriptionTier, prev.PlanFrom45Responses)
}

// extractGrokObservationHeaders 保留额度相关响应头（小写键、截断值），剔除一切凭据类头。
func extractGrokObservationHeaders(headers http.Header) map[string]string {
	out := make(map[string]string)
	for _, name := range sortedGrokHeaderNames(headers) {
		if len(out) >= grokObservationMaxHeaders {
			break
		}
		lower := strings.ToLower(name)
		if !isGrokQuotaRelatedHeader(lower) {
			continue
		}
		out[lower] = truncateGrokObservationText(strings.Join(headers[name], ", "), grokObservationMaxHeaderValueLen)
	}
	return out
}

func sortedGrokHeaderNames(headers http.Header) []string {
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func isGrokQuotaRelatedHeader(lowerName string) bool {
	return !containsAnyGrokKeyword(lowerName, grokObservationSensitiveKeywords) &&
		containsAnyGrokKeyword(lowerName, grokObservationHeaderKeywords)
}

func containsAnyGrokKeyword(s string, keywords []string) bool {
	for _, keyword := range keywords {
		if strings.Contains(s, keyword) {
			return true
		}
	}
	return false
}

// extractGrokObservationMessage 从错误体中提取简短可读信息：优先 JSON 常见字段，否则原文截断。
func extractGrokObservationMessage(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	if gjson.ValidBytes(body) {
		for _, path := range []string{"error.message", "message", "error", "detail", "code"} {
			if v := gjson.GetBytes(body, path); v.Type == gjson.String && strings.TrimSpace(v.String()) != "" {
				return truncateGrokObservationText(strings.TrimSpace(v.String()), grokObservationMaxMessageLen)
			}
		}
	}
	return truncateGrokObservationText(strings.TrimSpace(string(body)), grokObservationMaxMessageLen)
}

func truncateGrokObservationText(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}
