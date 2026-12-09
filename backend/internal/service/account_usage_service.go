package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	httppool "github.com/Wei-Shaw/sub2api/internal/pkg/httpclient"
	openaipkg "github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
)

type UsageLogRepository interface {
	// Create creates a usage log and returns whether it was actually inserted.
	// inserted is false when the insert was skipped due to conflict (idempotent retries).
	Create(ctx context.Context, log *UsageLog) (inserted bool, err error)
	GetByID(ctx context.Context, id int64) (*UsageLog, error)
	Delete(ctx context.Context, id int64) error

	ListByUser(ctx context.Context, userID int64, params pagination.PaginationParams) ([]UsageLog, *pagination.PaginationResult, error)
	ListByAPIKey(ctx context.Context, apiKeyID int64, params pagination.PaginationParams) ([]UsageLog, *pagination.PaginationResult, error)
	ListByAccount(ctx context.Context, accountID int64, params pagination.PaginationParams) ([]UsageLog, *pagination.PaginationResult, error)

	ListByUserAndTimeRange(ctx context.Context, userID int64, startTime, endTime time.Time) ([]UsageLog, *pagination.PaginationResult, error)
	ListByAPIKeyAndTimeRange(ctx context.Context, apiKeyID int64, startTime, endTime time.Time) ([]UsageLog, *pagination.PaginationResult, error)
	ListByAccountAndTimeRange(ctx context.Context, accountID int64, startTime, endTime time.Time) ([]UsageLog, *pagination.PaginationResult, error)
	ListByModelAndTimeRange(ctx context.Context, modelName string, startTime, endTime time.Time) ([]UsageLog, *pagination.PaginationResult, error)

	GetAccountWindowStats(ctx context.Context, accountID int64, startTime time.Time) (*usagestats.AccountStats, error)
	GetAccountTodayStats(ctx context.Context, accountID int64) (*usagestats.AccountStats, error)

	// Admin dashboard stats
	GetDashboardStats(ctx context.Context) (*usagestats.DashboardStats, error)
	GetUsageTrendWithFilters(ctx context.Context, startTime, endTime time.Time, granularity string, userID, apiKeyID, accountID, groupID int64, model string, requestType *int16, stream *bool, billingType *int8) ([]usagestats.TrendDataPoint, error)
	GetModelStatsWithFilters(ctx context.Context, startTime, endTime time.Time, userID, apiKeyID, accountID, groupID int64, requestType *int16, stream *bool, billingType *int8) ([]usagestats.ModelStat, error)
	GetEndpointStatsWithFilters(ctx context.Context, startTime, endTime time.Time, userID, apiKeyID, accountID, groupID int64, model string, requestType *int16, stream *bool, billingType *int8) ([]usagestats.EndpointStat, error)
	GetUpstreamEndpointStatsWithFilters(ctx context.Context, startTime, endTime time.Time, userID, apiKeyID, accountID, groupID int64, model string, requestType *int16, stream *bool, billingType *int8) ([]usagestats.EndpointStat, error)
	GetGroupStatsWithFilters(ctx context.Context, startTime, endTime time.Time, userID, apiKeyID, accountID, groupID int64, requestType *int16, stream *bool, billingType *int8) ([]usagestats.GroupStat, error)
	GetUserBreakdownStats(ctx context.Context, startTime, endTime time.Time, dim usagestats.UserBreakdownDimension, limit int) ([]usagestats.UserBreakdownItem, error)
	GetAPIKeyBreakdownStats(ctx context.Context, startTime, endTime time.Time, dim usagestats.UserBreakdownDimension, limit int) ([]usagestats.APIKeyBreakdownItem, error)
	GetBreakdownModelShares(ctx context.Context, startTime, endTime time.Time, dim usagestats.UserBreakdownDimension, modelDim usagestats.BreakdownModelDimension, ids []int64) (map[int64][]usagestats.BreakdownModelShare, error)
	GetAllGroupUsageSummary(ctx context.Context, todayStart time.Time) ([]usagestats.GroupUsageSummary, error)
	GetAPIKeyUsageTrend(ctx context.Context, startTime, endTime time.Time, granularity string, limit int) ([]usagestats.APIKeyUsageTrendPoint, error)
	GetUserUsageTrend(ctx context.Context, startTime, endTime time.Time, granularity string, limit int) ([]usagestats.UserUsageTrendPoint, error)
	GetUserSpendingRanking(ctx context.Context, startTime, endTime time.Time, limit int) (*usagestats.UserSpendingRankingResponse, error)
	GetBatchUserUsageStats(ctx context.Context, userIDs []int64, startTime, endTime time.Time) (map[int64]*usagestats.BatchUserUsageStats, error)
	GetBatchAPIKeyUsageStats(ctx context.Context, apiKeyIDs []int64, startTime, endTime time.Time) (map[int64]*usagestats.BatchAPIKeyUsageStats, error)

	// User dashboard stats
	GetUserDashboardStats(ctx context.Context, userID int64) (*usagestats.UserDashboardStats, error)
	GetAPIKeyDashboardStats(ctx context.Context, apiKeyID int64) (*usagestats.UserDashboardStats, error)
	GetUserUsageTrendByUserID(ctx context.Context, userID int64, startTime, endTime time.Time, granularity string) ([]usagestats.TrendDataPoint, error)
	GetUserModelStats(ctx context.Context, userID int64, startTime, endTime time.Time) ([]usagestats.ModelStat, error)

	// Admin usage listing/stats
	ListWithFilters(ctx context.Context, params pagination.PaginationParams, filters usagestats.UsageLogFilters) ([]UsageLog, *pagination.PaginationResult, error)
	GetGlobalStats(ctx context.Context, startTime, endTime time.Time) (*usagestats.UsageStats, error)
	GetStatsWithFilters(ctx context.Context, filters usagestats.UsageLogFilters) (*usagestats.UsageStats, error)

	// Account stats
	GetAccountUsageStats(ctx context.Context, accountID int64, startTime, endTime time.Time) (*usagestats.AccountUsageStatsResponse, error)

	// Aggregated stats (optimized)
	GetUserStatsAggregated(ctx context.Context, userID int64, startTime, endTime time.Time) (*usagestats.UsageStats, error)
	GetAPIKeyStatsAggregated(ctx context.Context, apiKeyID int64, startTime, endTime time.Time) (*usagestats.UsageStats, error)
	GetAccountStatsAggregated(ctx context.Context, accountID int64, startTime, endTime time.Time) (*usagestats.UsageStats, error)
	GetModelStatsAggregated(ctx context.Context, modelName string, startTime, endTime time.Time) (*usagestats.UsageStats, error)
	GetDailyStatsAggregated(ctx context.Context, userID int64, startTime, endTime time.Time) ([]map[string]any, error)
}

type accountWindowStatsBatchReader interface {
	GetAccountWindowStatsBatch(ctx context.Context, accountIDs []int64, startTime time.Time) (map[int64]*usagestats.AccountStats, error)
}

type accountWindowStatsRangeBatchReader interface {
	GetAccountWindowStatsByRanges(ctx context.Context, queries []usagestats.AccountWindowRangeQuery) ([]*usagestats.AccountStats, error)
}

type accountAllTimeStatsReader interface {
	GetAccountAllTimeStats(ctx context.Context, accountID int64) (*usagestats.AccountAllTimeStats, error)
}

// windowStatsCacheKey 严格按 (accountID, windowKey) 有界索引，避免滚动窗口产生无界 key。
type windowStatsCacheKey struct {
	accountID int64
	windowKey string
}

// apiUsageCache 缓存从 Anthropic API 获取的使用率数据（utilization, resets_at）
// 同时支持缓存错误响应（负缓存），防止 429 等错误导致的重试风暴
type apiUsageCache struct {
	response  *ClaudeUsageResponse
	err       error // 非 nil 表示缓存的错误（负缓存）
	timestamp time.Time
}

// windowStatsCache 缓存从本地数据库查询的窗口统计（requests, tokens, cost）
// startUnix 与 hasFixedStart 用于在 TTL 内区分固定起点窗口重置与滚动窗口复用。
type windowStatsCache struct {
	stats         *WindowStats
	startUnix     int64
	hasFixedStart bool
	timestamp     time.Time
}

// antigravityUsageCache 缓存 Antigravity 额度数据
type antigravityUsageCache struct {
	usageInfo *UsageInfo
	timestamp time.Time
}

const (
	apiCacheTTL         = 3 * time.Minute
	apiErrorCacheTTL    = 1 * time.Minute        // 负缓存 TTL：429 等错误缓存 1 分钟
	antigravityErrorTTL = 1 * time.Minute        // Antigravity 错误缓存 TTL（可恢复错误）
	apiQueryMaxJitter   = 800 * time.Millisecond // 用量查询最大随机延迟
	windowStatsCacheTTL = 1 * time.Minute
	openAIProbeCacheTTL = 10 * time.Minute
	grokProbeRetryTTL   = 1 * time.Minute
	grokFreeQuotaWindow = 24 * time.Hour
)

// UsageCache 封装账户使用量相关的缓存
type UsageCache struct {
	apiCache          sync.Map           // accountID -> *apiUsageCache
	windowStatsCache  sync.Map           // windowStatsCacheKey{accountID, windowKey} -> *windowStatsCache
	antigravityCache  sync.Map           // accountID -> *antigravityUsageCache
	apiFlight         singleflight.Group // 防止同一账号的并发请求击穿缓存（Anthropic）
	antigravityFlight singleflight.Group // 防止同一 Antigravity 账号的并发请求击穿缓存
	openAIProbeCache  sync.Map           // accountID -> time.Time
	grokProbeCache    sync.Map           // accountID -> last billing probe attempt
}

// NewUsageCache 创建 UsageCache 实例
func NewUsageCache() *UsageCache {
	return &UsageCache{}
}

// WindowStats 窗口期统计
//
// cost: 账号口径费用（total_cost * account_rate_multiplier）
// standard_cost: 标准费用（total_cost，不含倍率）
// user_cost: 用户/API Key 口径费用（actual_cost，受分组倍率影响）
type WindowStats struct {
	Requests            int64      `json:"requests"`
	Tokens              int64      `json:"tokens"`
	InputTokens         int64      `json:"input_tokens,omitempty"`
	OutputTokens        int64      `json:"output_tokens,omitempty"`
	CacheReadTokens     int64      `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens int64      `json:"cache_creation_tokens,omitempty"`
	Cost                float64    `json:"cost"`
	StandardCost        float64    `json:"standard_cost"`
	UserCost            float64    `json:"user_cost"`
	WindowStart         *time.Time `json:"window_start,omitempty"`
	WindowEnd           *time.Time `json:"window_end,omitempty"`
}

// UsageProgress 使用量进度
type UsageProgress struct {
	Utilization      float64      `json:"utilization"`            // 使用率百分比 (0-100+，100表示100%)
	ResetsAt         *time.Time   `json:"resets_at"`              // 重置时间
	RemainingSeconds int          `json:"remaining_seconds"`      // 距重置剩余秒数
	WindowStats      *WindowStats `json:"window_stats,omitempty"` // 窗口期统计（从窗口开始到当前的使用量）
	UsedRequests     int64        `json:"used_requests,omitempty"`
	LimitRequests    int64        `json:"limit_requests,omitempty"`
}

// AntigravityModelQuota Antigravity 单个模型的配额信息
type AntigravityModelQuota struct {
	Utilization int    `json:"utilization"` // 使用率 0-100
	ResetTime   string `json:"reset_time"`  // 重置时间 ISO8601
}

// AntigravityModelDetail Antigravity 单个模型的详细能力信息
type AntigravityModelDetail struct {
	DisplayName        string          `json:"display_name,omitempty"`
	SupportsImages     *bool           `json:"supports_images,omitempty"`
	SupportsThinking   *bool           `json:"supports_thinking,omitempty"`
	ThinkingBudget     *int            `json:"thinking_budget,omitempty"`
	Recommended        *bool           `json:"recommended,omitempty"`
	MaxTokens          *int            `json:"max_tokens,omitempty"`
	MaxOutputTokens    *int            `json:"max_output_tokens,omitempty"`
	SupportedMimeTypes map[string]bool `json:"supported_mime_types,omitempty"`
}

// AICredit 表示 Antigravity 账号的 AI Credits 余额信息。
type AICredit struct {
	CreditType     string  `json:"credit_type,omitempty"`
	Amount         float64 `json:"amount,omitempty"`
	MinimumBalance float64 `json:"minimum_balance,omitempty"`
}

// UsageInfo 账号使用量信息
type UsageInfo struct {
	Source             string         `json:"source,omitempty"`               // "passive" or "active"
	UpdatedAt          *time.Time     `json:"updated_at,omitempty"`           // 更新时间
	FiveHour           *UsageProgress `json:"five_hour"`                      // 5小时窗口
	SevenDay           *UsageProgress `json:"seven_day,omitempty"`            // 7天窗口
	SevenDaySonnet     *UsageProgress `json:"seven_day_sonnet,omitempty"`     // 7天Sonnet窗口
	SevenDayFable      *UsageProgress `json:"seven_day_fable,omitempty"`      // 7天Fable窗口（响应头 7d_oi）
	GeminiSharedDaily  *UsageProgress `json:"gemini_shared_daily,omitempty"`  // Gemini shared pool RPD (Google One / Code Assist)
	GeminiProDaily     *UsageProgress `json:"gemini_pro_daily,omitempty"`     // Gemini Pro 日配额
	GeminiFlashDaily   *UsageProgress `json:"gemini_flash_daily,omitempty"`   // Gemini Flash 日配额
	GeminiSharedMinute *UsageProgress `json:"gemini_shared_minute,omitempty"` // Gemini shared pool RPM (Google One / Code Assist)
	GeminiProMinute    *UsageProgress `json:"gemini_pro_minute,omitempty"`    // Gemini Pro RPM
	GeminiFlashMinute  *UsageProgress `json:"gemini_flash_minute,omitempty"`  // Gemini Flash RPM

	// Antigravity 多模型配额
	AntigravityQuota map[string]*AntigravityModelQuota `json:"antigravity_quota,omitempty"`

	// Grok / xAI 被动额度快照
	GrokRequestQuota       *xai.QuotaWindow `json:"grok_request_quota,omitempty"`
	GrokTokenQuota         *xai.QuotaWindow `json:"grok_token_quota,omitempty"`
	GrokRetryAfterSeconds  *int             `json:"grok_retry_after_seconds,omitempty"`
	GrokEntitlementStatus  string           `json:"grok_entitlement_status,omitempty"`
	GrokQuotaSnapshotState string           `json:"grok_quota_snapshot_state,omitempty"`
	GrokLastQuotaProbeAt   string           `json:"grok_last_quota_probe_at,omitempty"`
	GrokLastHeadersSeenAt  string           `json:"grok_last_headers_seen_at,omitempty"`
	GrokLastStatusCode     int              `json:"grok_last_status_code,omitempty"`
	GrokFreeTokenLimit     int64            `json:"grok_free_token_limit,omitempty"`
	GrokLocalUsage         *WindowStats     `json:"grok_local_usage,omitempty"`
	GrokLocalUsage24h      *WindowStats     `json:"grok_local_usage_24h,omitempty"`
	GrokLocalUsage7d       *WindowStats     `json:"grok_local_usage_7d,omitempty"`
	GrokLocalUsageMonthly  *WindowStats     `json:"grok_local_usage_monthly,omitempty"`
	// ThirtyDay is the official monthly billing window (used/monthlyLimit %).
	ThirtyDay   *UsageProgress      `json:"thirty_day,omitempty"`
	GrokBilling *xai.BillingSummary `json:"grok_billing,omitempty"`

	// Antigravity 账号级信息
	SubscriptionTier    string `json:"subscription_tier,omitempty"`     // 归一化订阅等级: FREE/PRO/ULTRA/UNKNOWN
	SubscriptionTierRaw string `json:"subscription_tier_raw,omitempty"` // 上游原始订阅等级名称

	// Antigravity 模型详细能力信息（与 antigravity_quota 同 key）
	AntigravityQuotaDetails map[string]*AntigravityModelDetail `json:"antigravity_quota_details,omitempty"`

	// Antigravity AI Credits 余额
	AICredits []AICredit `json:"ai_credits,omitempty"`

	// Antigravity 废弃模型转发规则 (old_model_id -> new_model_id)
	ModelForwardingRules map[string]string `json:"model_forwarding_rules,omitempty"`

	// Antigravity 账号是否被上游禁止 (HTTP 403)
	IsForbidden     bool   `json:"is_forbidden,omitempty"`
	ForbiddenReason string `json:"forbidden_reason,omitempty"`
	ForbiddenType   string `json:"forbidden_type,omitempty"` // "validation" / "violation" / "forbidden"
	ValidationURL   string `json:"validation_url,omitempty"` // 验证/申诉链接

	// 状态标记（从 ForbiddenType / HTTP 错误码推导）
	NeedsVerify bool `json:"needs_verify,omitempty"` // 需要人工验证（forbidden_type=validation）
	IsBanned    bool `json:"is_banned,omitempty"`    // 账号被封（forbidden_type=violation）
	NeedsReauth bool `json:"needs_reauth,omitempty"` // token 失效需重新授权（401）

	// 错误码（机器可读）：forbidden / unauthenticated / rate_limited / network_error
	ErrorCode string `json:"error_code,omitempty"`

	// 获取 usage 时的错误信息（降级返回，而非 500）
	Error string `json:"error,omitempty"`
}

// ClaudeUsageWindow Anthropic /api/oauth/usage 返回的单个用量窗口
type ClaudeUsageWindow struct {
	Utilization float64 `json:"utilization"`
	ResetsAt    string  `json:"resets_at"`
}

// ClaudeUsageResponse Anthropic API返回的usage结构
type ClaudeUsageResponse struct {
	FiveHour struct {
		Utilization float64 `json:"utilization"`
		ResetsAt    string  `json:"resets_at"`
	} `json:"five_hour"`
	SevenDay struct {
		Utilization float64 `json:"utilization"`
		ResetsAt    string  `json:"resets_at"`
	} `json:"seven_day"`
	SevenDaySonnet struct {
		Utilization float64 `json:"utilization"`
		ResetsAt    string  `json:"resets_at"`
	} `json:"seven_day_sonnet"`
	// Fable 专属 7d 窗口（对应响应头 7d_oi，claim 名为 seven_day_overage_included，
	// 见 anthropic-ratelimit-unified-representative-claim 头）。上游 usage API
	// 若不下发该字段，GetUsage 会用被动采样数据回填。
	SevenDayOverageIncluded ClaudeUsageWindow `json:"seven_day_overage_included"`
}

// ClaudeUsageFetchOptions 包含获取 Claude 用量数据所需的所有选项
type ClaudeUsageFetchOptions struct {
	AccessToken string                  // OAuth access token
	ProxyURL    string                  // 代理 URL（可选）
	AccountID   int64                   // 账号 ID（用于连接池隔离）
	TLSProfile  *tlsfingerprint.Profile // TLS 指纹 Profile（nil 表示不启用）
	Fingerprint *Fingerprint            // 缓存的指纹信息（User-Agent 等）
}

// ClaudeUsageFetcher fetches usage data from Anthropic OAuth API
type ClaudeUsageFetcher interface {
	FetchUsage(ctx context.Context, accessToken, proxyURL string) (*ClaudeUsageResponse, error)
	// FetchUsageWithOptions 使用完整选项获取用量数据，支持 TLS 指纹和自定义 User-Agent
	FetchUsageWithOptions(ctx context.Context, opts *ClaudeUsageFetchOptions) (*ClaudeUsageResponse, error)
}

// AccountUsageService 账号使用量查询服务
type AccountUsageService struct {
	accountRepo             AccountRepository
	usageLogRepo            UsageLogRepository
	usageFetcher            ClaudeUsageFetcher
	geminiQuotaService      *GeminiQuotaService
	antigravityQuotaFetcher *AntigravityQuotaFetcher
	grokQuotaFetcher        *GrokQuotaFetcher
	grokQuotaService        *GrokQuotaService
	openAIQuotaService      *OpenAIQuotaService
	cache                   *UsageCache
	identityCache           IdentityCache
	tlsFPProfileService     *TLSFingerprintProfileService
	agentIdentityTaskMu     sync.Mutex
	agentIdentityWS         agentIdentityWSConnectionInvalidator

	// openAIModelSelfHealAt 是模型级限流自愈的每账号节流表（accountID -> 上次触发时间）。
	// 单独一张表而不是复用 openAIProbeCache：codex 探针与 /wham/usage 是两条独立的上游
	// 调用，共用时间戳会让其中一条永远拿不到执行机会。零值可用，构造函数无需初始化。
	openAIModelSelfHealAt sync.Map

	// schedulingBlockClearer 由 wire 在 OpenAIGatewayService 构造完成后通过
	// SetSchedulingBlockClearer 注入（同 OpsService.SetAlertRuleEvaluator 的解耦手法）：
	// AccountUsageService 不能直接持有 *OpenAIGatewayService，否则构造期成环。
	// 允许为 nil —— 单测和任何没接线的调用方都必须能安全跑完自愈。
	schedulingBlockClearer AccountSchedulingBlockClearer

	// quotaWindowRepo / quotaWindowWorker 由 ProvideAccountQuotaWindowWorker 通过
	// SetQuotaWindowHistory 回填：前者服务周期历史查询，后者异步记录 5h/7d 水位。均允许为 nil。
	quotaWindowRepo   AccountQuotaWindowHistoryRepository
	quotaWindowWorker *AccountQuotaWindowWorker
}

// AccountSchedulingBlockClearer 由 *OpenAIGatewayService 实现：拆掉某个账号的进程内运行时停调。
//
// 刻意只收敛到"解除"这一个方法（而不是复用 AccountRuntimeBlocker）：用量刷新这条路径永远
// 只负责放行，没有任何理由反过来把账号停掉；把 BlockAccountScheduling 也暴露进来，
// 等于给后来者留了一个可以在 usage 刷新里误封账号的口子。
type AccountSchedulingBlockClearer interface {
	ClearAccountSchedulingBlock(accountID int64)
}

// SetSchedulingBlockClearer 由 wire 注入运行时停调的解除入口（构造期循环依赖的解耦点）。
func (s *AccountUsageService) SetSchedulingBlockClearer(clearer AccountSchedulingBlockClearer) {
	if s == nil {
		return
	}
	s.schedulingBlockClearer = clearer
}

// clearAccountSchedulingBlock 解除进程内运行时停调；未注入时静默跳过。
//
// 注意这里绝不能因为"拿不到网关引用"就让调用方走失败分支：库里的限流此时已经清掉了，
// 自愈在数据层面是成功的，缺的只是内存闸门这一半。
func (s *AccountUsageService) clearAccountSchedulingBlock(accountID int64) {
	if s == nil || s.schedulingBlockClearer == nil || accountID <= 0 {
		return
	}
	s.schedulingBlockClearer.ClearAccountSchedulingBlock(accountID)
}

// NewAccountUsageService 创建AccountUsageService实例
func NewAccountUsageService(
	accountRepo AccountRepository,
	usageLogRepo UsageLogRepository,
	usageFetcher ClaudeUsageFetcher,
	geminiQuotaService *GeminiQuotaService,
	antigravityQuotaFetcher *AntigravityQuotaFetcher,
	grokQuotaFetcher *GrokQuotaFetcher,
	grokQuotaService *GrokQuotaService,
	openAIQuotaService *OpenAIQuotaService,
	cache *UsageCache,
	identityCache IdentityCache,
	tlsFPProfileService *TLSFingerprintProfileService,
) *AccountUsageService {
	return &AccountUsageService{
		accountRepo:             accountRepo,
		usageLogRepo:            usageLogRepo,
		usageFetcher:            usageFetcher,
		geminiQuotaService:      geminiQuotaService,
		antigravityQuotaFetcher: antigravityQuotaFetcher,
		grokQuotaFetcher:        grokQuotaFetcher,
		grokQuotaService:        grokQuotaService,
		openAIQuotaService:      openAIQuotaService,
		cache:                   cache,
		identityCache:           identityCache,
		tlsFPProfileService:     tlsFPProfileService,
	}
}

func supportsAnthropicPassiveUsage(account *Account) bool {
	return account != nil && account.IsAnthropicOAuthOrSetupToken()
}

func batchUsageErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *AccountUsageService) getUsageForAccount(ctx context.Context, account *Account, forceProbe bool) (*UsageInfo, error) {
	return s.getUsageForAccountInternal(ctx, account, forceProbe, true)
}

func (s *AccountUsageService) getUsageForAccountInternal(ctx context.Context, account *Account, forceProbe bool, populateWindowStats bool) (*UsageInfo, error) {
	if account == nil {
		return nil, fmt.Errorf("account is required")
	}
	accountID := account.ID

	// Dedicated UI load-test accounts must remain fully interactive without ever
	// contacting Anthropic with synthetic credentials. Reuse the same persisted
	// passive snapshot that the account table loads on mount.
	if account.IsSyntheticUITest() && account.IsAnthropicOAuthOrSetupToken() {
		return s.getPassiveUsageForAccountInternal(ctx, account, populateWindowStats)
	}

	if account.Platform == PlatformOpenAI && account.Type == AccountTypeOAuth {
		// Usage can come from a stored snapshot even when a probe fails. Neither
		// that nor a working access token proves a rejected refresh token recovered.
		return s.getOpenAIUsageInternal(ctx, account, forceProbe, populateWindowStats)
	}

	if account.Platform == PlatformGemini {
		usage, err := s.getGeminiUsage(ctx, account)
		if err == nil {
			s.tryClearRecoverableAccountError(ctx, account)
		}
		return usage, err
	}

	// Antigravity 平台：使用 AntigravityQuotaFetcher 获取额度
	if account.Platform == PlatformAntigravity {
		usage, err := s.getAntigravityUsage(ctx, account)
		if err == nil {
			s.tryClearRecoverableAccountError(ctx, account)
		}
		return usage, err
	}

	if account.Platform == PlatformGrok {
		usage, err := s.getGrokUsage(ctx, account, forceProbe)
		if err == nil && usage != nil && usage.Error == "" {
			s.tryClearRecoverableAccountError(ctx, account)
		}
		return usage, err
	}

	// 只有oauth类型账号可以通过API获取usage（有profile scope）
	if account.CanGetUsage() {
		var apiResp *ClaudeUsageResponse

		// 1. 检查缓存（成功响应 3 分钟 / 错误响应 1 分钟）
		if cached, ok := s.cache.apiCache.Load(accountID); ok {
			if cache, ok := cached.(*apiUsageCache); ok {
				age := time.Since(cache.timestamp)
				if cache.err != nil && age < apiErrorCacheTTL {
					// 负缓存命中：返回缓存的错误，避免重试风暴
					return nil, cache.err
				}
				if cache.response != nil && age < apiCacheTTL {
					apiResp = cache.response
				}
			}
		}

		// 2. 如果没有有效缓存，通过 singleflight 从 API 获取（防止并发击穿）
		if apiResp == nil {
			// 随机延迟：打散多账号并发请求，避免同一时刻大量相同 TLS 指纹请求
			// 触发上游反滥用检测。延迟范围 0~800ms，仅在缓存未命中时生效。
			jitter := time.Duration(rand.Int64N(int64(apiQueryMaxJitter)))
			select {
			case <-time.After(jitter):
			case <-ctx.Done():
				return nil, ctx.Err()
			}

			flightKey := fmt.Sprintf("usage:%d", accountID)
			result, flightErr, _ := s.cache.apiFlight.Do(flightKey, func() (any, error) {
				// 再次检查缓存（可能在等待 singleflight 期间被其他请求填充）
				if cached, ok := s.cache.apiCache.Load(accountID); ok {
					if cache, ok := cached.(*apiUsageCache); ok {
						age := time.Since(cache.timestamp)
						if cache.err != nil && age < apiErrorCacheTTL {
							return nil, cache.err
						}
						if cache.response != nil && age < apiCacheTTL {
							return cache.response, nil
						}
					}
				}
				resp, fetchErr := s.fetchOAuthUsageRaw(ctx, account)
				if fetchErr != nil {
					// 负缓存：缓存错误响应，防止后续请求重复触发 429
					s.cache.apiCache.Store(accountID, &apiUsageCache{
						err:       fetchErr,
						timestamp: time.Now(),
					})
					return nil, fetchErr
				}
				// 缓存成功响应
				s.cache.apiCache.Store(accountID, &apiUsageCache{
					response:  resp,
					timestamp: time.Now(),
				})
				return resp, nil
			})
			if flightErr != nil {
				return nil, flightErr
			}
			apiResp, _ = result.(*ClaudeUsageResponse)
		}

		// 3. 构建 UsageInfo（每次都重新计算 RemainingSeconds）
		now := time.Now()
		usage := s.buildUsageInfo(apiResp, &now)

		// 4. 上游 usage API 目前不一定下发 Fable 7d 窗口；缺失时回填被动采样
		// （7d_oi 响应头）的数据，避免主动查询后 7d F 进度条丢失，同时让窗口统计一并覆盖它。
		if usage.SevenDayFable == nil {
			usage.SevenDayFable = buildPassiveUsageWindow(account.Extra, "passive_usage_7d_oi_utilization", "passive_usage_7d_oi_reset")
		}

		// 5. 添加窗口统计（有独立缓存，1 分钟；覆盖 5h / 7d / 7d_sonnet / 7d_fable）
		if populateWindowStats {
			s.addWindowStats(ctx, account, usage)
		}

		// 6. 将主动查询结果同步到被动缓存，下次 passive 加载即为最新值
		s.syncActiveToPassive(ctx, account.ID, usage)

		s.observeQuotaWindows(account, usage)
		s.tryClearRecoverableAccountError(ctx, account)
		return usage, nil
	}

	// Setup Token 没有 profile scope，复用响应头采样的窗口数据，不能主动调用 usage API。
	if account.Type == AccountTypeSetupToken {
		if supportsAnthropicPassiveUsage(account) {
			return s.getPassiveUsageForAccountInternal(ctx, account, populateWindowStats)
		}
		usage := s.estimateSetupTokenUsage(account)
		if populateWindowStats {
			s.addWindowStats(ctx, account, usage)
		}
		s.observeQuotaWindows(account, usage)
		return usage, nil
	}

	// API Key账号不支持usage查询
	return nil, fmt.Errorf("account type %s does not support usage query", account.Type)
}

// GetUsage 获取账号使用量
// OAuth账号: 调用Anthropic API获取真实数据（需要profile scope），API响应缓存10分钟，窗口统计缓存1分钟
// Setup Token账号: 返回响应头采样的5h/7d窗口；无5h采样时回退到session_window估算
// API Key账号: 不支持usage查询
func (s *AccountUsageService) GetUsage(ctx context.Context, accountID int64, force ...bool) (*UsageInfo, error) {
	forceProbe := len(force) > 0 && force[0]

	account, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("get account failed: %w", err)
	}

	return s.getUsageForAccount(ctx, account, forceProbe)
}

// GetUsageForAccount 已加载账号的使用量直通入口（配额监控 fetcher 复用，
// 避免缓存未命中时账号被加载两次——每次 GetByID 含 proxies/groups 联查）。
func (s *AccountUsageService) GetUsageForAccount(ctx context.Context, account *Account, force ...bool) (*UsageInfo, error) {
	forceProbe := len(force) > 0 && force[0]
	return s.getUsageForAccount(ctx, account, forceProbe)
}

// GetUsageBatch 批量获取账号使用量。
// Anthropic OAuth/SetupToken 统一走 passive 链路，其他账号复用现有主动查询逻辑。
// 单个账号失败不会中断整批请求，错误会按账号返回。
func (s *AccountUsageService) GetUsageBatch(ctx context.Context, accountIDs []int64, force bool) (map[int64]*UsageInfo, map[int64]string, error) {
	uniqueIDs := make([]int64, 0, len(accountIDs))
	seen := make(map[int64]struct{}, len(accountIDs))
	for _, accountID := range accountIDs {
		if accountID <= 0 {
			continue
		}
		if _, ok := seen[accountID]; ok {
			continue
		}
		seen[accountID] = struct{}{}
		uniqueIDs = append(uniqueIDs, accountID)
	}

	usageByAccount := make(map[int64]*UsageInfo, len(uniqueIDs))
	errorsByAccount := make(map[int64]string)
	if len(uniqueIDs) == 0 {
		return usageByAccount, errorsByAccount, nil
	}

	accounts, err := s.accountRepo.GetByIDs(ctx, uniqueIDs)
	if err != nil {
		return nil, nil, fmt.Errorf("get accounts failed: %w", err)
	}

	accountsByID := make(map[int64]*Account, len(accounts))
	for _, account := range accounts {
		if account == nil {
			continue
		}
		accountsByID[account.ID] = account
	}

	var mu sync.Mutex
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(6)

	for _, accountID := range uniqueIDs {
		id := accountID
		account := accountsByID[id]
		if account == nil {
			errorsByAccount[id] = ErrAccountNotFound.Error()
			continue
		}

		g.Go(func() error {
			var usage *UsageInfo
			var usageErr error
			if supportsAnthropicPassiveUsage(account) {
				usage, usageErr = s.getPassiveUsageForAccountInternal(gctx, account, false)
			} else {
				usage, usageErr = s.getUsageForAccountInternal(gctx, account, force, false)
			}

			mu.Lock()
			defer mu.Unlock()
			if usageErr != nil {
				errorsByAccount[id] = batchUsageErrorMessage(usageErr)
				return nil
			}
			usageByAccount[id] = usage
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return nil, nil, err
	}

	s.populateWindowStatsBatch(ctx, accountsByID, usageByAccount, time.Now())

	return usageByAccount, errorsByAccount, nil
}

// GetPassiveUsage 从 Account.Extra 中的被动采样数据构建 UsageInfo，不调用外部 API。
// 仅适用于 Anthropic OAuth / SetupToken 账号。
func (s *AccountUsageService) GetPassiveUsage(ctx context.Context, accountID int64) (*UsageInfo, error) {
	account, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("get account failed: %w", err)
	}

	return s.getPassiveUsageForAccount(ctx, account)
}

func (s *AccountUsageService) getPassiveUsageForAccount(ctx context.Context, account *Account) (*UsageInfo, error) {
	return s.getPassiveUsageForAccountInternal(ctx, account, true)
}

func (s *AccountUsageService) getPassiveUsageForAccountInternal(ctx context.Context, account *Account, populateWindowStats bool) (*UsageInfo, error) {
	if !supportsAnthropicPassiveUsage(account) {
		return nil, fmt.Errorf("passive usage only supported for Anthropic OAuth/SetupToken accounts")
	}

	// 复用 estimateSetupTokenUsage 构建 5h 窗口（OAuth 和 SetupToken 逻辑一致）
	info := s.estimateSetupTokenUsage(account)
	info.Source = "passive"

	// 设置采样时间
	if raw, ok := account.Extra["passive_usage_sampled_at"]; ok {
		if str, ok := raw.(string); ok {
			if t, err := time.Parse(time.RFC3339, str); err == nil {
				info.UpdatedAt = &t
			}
		}
	}

	// 构建 7d 窗口（从被动采样数据）
	info.SevenDay = buildPassiveUsageWindow(account.Extra, "passive_usage_7d_utilization", "passive_usage_7d_reset")

	// 构建 7d Fable 窗口（从被动采样的 7d_oi 响应头数据）
	info.SevenDayFable = buildPassiveUsageWindow(account.Extra, "passive_usage_7d_oi_utilization", "passive_usage_7d_oi_reset")

	// 添加窗口统计（单账号路径直接填充；批量路径由 GetUsageBatch 统一走单条批量 SQL）
	if populateWindowStats {
		s.addWindowStats(ctx, account, info)
	}
	if account.IsSyntheticUITest() {
		applySyntheticWindowStats(info, account.Extra)
	}

	s.observeQuotaWindows(account, info)
	return info, nil
}

func applySyntheticWindowStats(info *UsageInfo, extra map[string]any) {
	if info == nil || info.FiveHour == nil || len(extra) == 0 {
		return
	}
	raw, ok := extra["synthetic_window_stats"].(map[string]any)
	if !ok {
		return
	}
	info.FiveHour.WindowStats = &WindowStats{
		Requests:     int64(parseExtraInt(raw["requests"])),
		Tokens:       int64(parseExtraInt(raw["tokens"])),
		Cost:         parseExtraFloat64(raw["cost"]),
		StandardCost: parseExtraFloat64(raw["standard_cost"]),
		UserCost:     parseExtraFloat64(raw["user_cost"]),
	}
}

// buildPassiveUsageWindow 从 Extra 中的被动采样数据（utilization 为 0-1 小数、reset 为 Unix 秒）
// 构建用量窗口，无数据时返回 nil。
func buildPassiveUsageWindow(extra map[string]any, utilKey, resetKey string) *UsageProgress {
	util := parseExtraFloat64(extra[utilKey])
	resetRaw := parseExtraFloat64(extra[resetKey])
	if util <= 0 && resetRaw <= 0 {
		return nil
	}
	var resetAt *time.Time
	var remaining int
	if resetRaw > 0 {
		t := time.Unix(int64(resetRaw), 0)
		resetAt = &t
		remaining = int(time.Until(t).Seconds())
		if remaining < 0 {
			remaining = 0
		}
	}
	return &UsageProgress{
		Utilization:      util * 100,
		ResetsAt:         resetAt,
		RemainingSeconds: remaining,
	}
}

// syncActiveToPassive 将主动查询的最新数据回写到 Extra 被动缓存，
// 这样下次被动加载时能看到最新值。
func (s *AccountUsageService) syncActiveToPassive(ctx context.Context, accountID int64, usage *UsageInfo) {
	extraUpdates := make(map[string]any, 4)

	if usage.FiveHour != nil {
		extraUpdates["session_window_utilization"] = usage.FiveHour.Utilization / 100
	}
	if usage.SevenDay != nil {
		extraUpdates["passive_usage_7d_utilization"] = usage.SevenDay.Utilization / 100
		if usage.SevenDay.ResetsAt != nil {
			extraUpdates["passive_usage_7d_reset"] = usage.SevenDay.ResetsAt.Unix()
		}
	}
	if usage.SevenDayFable != nil {
		extraUpdates["passive_usage_7d_oi_utilization"] = usage.SevenDayFable.Utilization / 100
		if usage.SevenDayFable.ResetsAt != nil {
			extraUpdates["passive_usage_7d_oi_reset"] = usage.SevenDayFable.ResetsAt.Unix()
		}
	}

	if len(extraUpdates) > 0 {
		extraUpdates["passive_usage_sampled_at"] = time.Now().UTC().Format(time.RFC3339)
		if err := s.accountRepo.UpdateExtra(ctx, accountID, extraUpdates); err != nil {
			slog.Warn("sync_active_to_passive_failed", "account_id", accountID, "error", err)
		}
	}

	// 5h ResetsAt 必须回写到 SessionWindowEnd column，estimateSetupTokenUsage
	// 读这个字段作为窗口结束时间；只塞 Extra 会让 UI 一直拿到上个窗口的过期时间。
	if usage.FiveHour != nil && usage.FiveHour.ResetsAt != nil {
		if err := s.accountRepo.UpdateSessionWindowEnd(ctx, accountID, *usage.FiveHour.ResetsAt); err != nil {
			slog.Warn("sync_active_to_passive_session_window_end_failed", "account_id", accountID, "error", err)
		}
	}
}

func (s *AccountUsageService) getOpenAIUsage(ctx context.Context, account *Account, force bool) (*UsageInfo, error) {
	return s.getOpenAIUsageInternal(ctx, account, force, true)
}

func (s *AccountUsageService) getOpenAIUsageInternal(ctx context.Context, account *Account, force bool, populateWindowStats bool) (*UsageInfo, error) {
	now := time.Now()
	usage := &UsageInfo{UpdatedAt: &now}

	if account == nil {
		return usage, nil
	}

	applyExtraToUsage(usage, account.Extra, now)

	if (force || shouldRefreshOpenAICodexSnapshot(account, usage, now)) && s.shouldProbeOpenAICodexSnapshot(account.ID, now, force) {
		if account.IsShadow() {
			// Spark shadow accounts fetch usage from /wham/usage (bengalfox channel)
			// via the shared OpenAIQuotaService, which resolves credentials from the
			// parent account.  The result is written to the shadow row's own codex_*
			// Extra keys and immediately reflected in the returned UsageInfo.
			if s.openAIQuotaService != nil {
				if quotaUsage, err := s.openAIQuotaService.QueryUsage(ctx, account.ID); err == nil {
					if updates := buildCodexSparkWindowExtraUpdates(quotaUsage, now); len(updates) > 0 {
						mergeAccountExtra(account, updates)
						s.persistOpenAICodexProbeSnapshot(account.ID, updates)
						if usage.UpdatedAt == nil {
							usage.UpdatedAt = &now
						}
						applyExtraToUsage(usage, account.Extra, now)
					}
				}
			}
		} else {
			// probe 最长 15s。在它飞行期间真实业务请求可能通过 handle429 写入一条正确的
			// 长封锁，而 account 是 probe 之前加载的内存快照、返回后不会重新读库。
			// 先把"我观测到的这一代限流"记下来，自愈只允许清除这一代（条件清除）。
			observedLimitedAt, observedResetAt := copyTimePtr(account.RateLimitedAt), copyTimePtr(account.RateLimitResetAt)
			if updates, err := s.probeOpenAICodexSnapshot(ctx, account); err == nil && len(updates) > 0 {
				mergeAccountExtra(account, updates)
				if usage.UpdatedAt == nil {
					usage.UpdatedAt = &now
				}
				applyExtraToUsage(usage, account.Extra, now)
				// 拿到新鲜快照的唯一时机：顺手做 OpenAI 的 429 自愈（见下方函数注释）。
				// observedLimitedAt/observedResetAt 必须是 probe 发起【之前】的那一代，
				// 见 clearOpenAIRateLimitIfCodexSnapshotHealthy 的丢失更新说明。
				s.clearOpenAIRateLimitIfCodexSnapshotHealthy(ctx, account, usage, updates, observedLimitedAt, observedResetAt)
			}
		}
	}

	// 模型级限流的自愈是另一条独立的链路：上面那条自愈只看 codex 主池的 5h/7d 窗口，
	// 对 accounts.extra.model_rate_limits 一无所知，而模型级限流在此之前**完全没有**
	// 自愈入口（2026-09-11 spark 事故：上游 09-14 就放开了，我们锁到 09-15，中间一直
	// 由我们自己回 503）。判定与写库都在 openai_model_usage_selfheal.go。
	s.refreshOpenAIModelRateLimitSelfHeal(ctx, account, now, force)

	if s.usageLogRepo == nil {
		return usage, nil
	}

	if populateWindowStats {
		s.populateWindowStatsForAccount(ctx, account, usage, now)
	}

	s.observeQuotaWindows(account, usage)
	return usage, nil
}

// copyTimePtr 复制一份可空时间，避免自愈拿到的"观测代际"与账号内存快照共享指针。
func copyTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	copied := *t
	return &copied
}

// OpenAIRateLimitRecoveryRepository 是 OpenAI 自愈用的条件清除原语（AccountRepository 之外的
// 可选接口，与 Grok 的 grokRateLimitRecoveryRepository 同构）。
//
// 导出是刻意的：自愈通过类型断言拿到它，断言失败只会打一条 Debug 就悄悄什么都不做。
// 导出后 repository 侧可以写编译期断言（account_repo_test.go），
// 真实仓库一旦不再满足这个接口就编译失败，而不是让 OpenAI 的 429 自愈静默消失。
type OpenAIRateLimitRecoveryRepository interface {
	ClearOpenAIRateLimitIfObserved(ctx context.Context, id int64, observedLimitedAt, observedResetAt time.Time) (bool, error)
}

// clearOpenAIRateLimitIfCodexSnapshotHealthy 是 OpenAI 平台的 429 自愈路径。
//
// 背景：Anthropic 在响应头 status == "allowed" 时会 ClearRateLimit（ratelimit_service.go），
// Grok 有 ClearRateLimitIfObserved，唯独 OpenAI 此前没有任何"成功后自愈"的入口——
// 一旦 rate_limit_reset_at 被写错（历史上按 7d 窗口误封），账号就只能干等到那个错误的时间点，
// 期间管理页一直显示限流中，即便账号实际完全可用。
//
// shouldRefreshOpenAICodexSnapshot 对 IsRateLimited() 的账号会强制刷新 codex 快照，
// 因此这里正好是拿到"新鲜的上游窗口真值"的时刻：若两个窗口都没耗尽（<100%），
// 说明这次限流标记与套餐额度无关（或对应窗口早已滚动），可以清掉账号级限流状态。
//
// 清库成功后还必须解除进程内的运行时停调（见函数尾部的 clearAccountSchedulingBlock）：
// 429 是"库 + 内存"双写，只清库会把账号留在"后台全绿、网关永不调度"的分裂态。
//
// 三条必须守住的边界（每条都对应一个真实故障模式）：
//
//  1. 【丢失更新】只做条件清除。probe 超时 15s，而 account 是 probe 发起前加载的内存快照，
//     返回后不会重新读库；这中间真实业务请求完全可能通过 handle429 写入一条正确的长封锁。
//     无条件的 ClearRateLimit（裸 UPDATE ... WHERE id）会把它抹掉，账号回池反复撞 429，
//     下次 usage 刷新再抹一次。因此改用 ClearOpenAIRateLimitIfObserved，
//     WHERE 精确匹配 probe 发起前观测到的 (rate_limited_at, rate_limit_reset_at) 这一代；
//     代际已变化时什么都不做。
//
//  2. 【不碰 overload_until】529 过载冷却由 SetOverloaded 独立写入、在 IsSchedulable() 里
//     独立参与判定，与 codex 的 5h/7d used_percent 毫无关系。ClearRateLimit 会顺带
//     ClearOverloadUntil()，把一个仍在过载的账号提前放回调度池；条件清除原语刻意只清
//     rate_limited_at / rate_limit_reset_at。
//
//  3. 【不推翻 body 派生的额度封锁】"额度耗尽"信号可能只出现在响应体的 usage_limit_reached，
//     而 5h/7d header 仍显示 <100%（plan 级 credit 限制、per-model 周限、上游代理改写 header、
//     舍入到 99.9）。这类封锁在 handle429 里被打上 openai_rate_limit_source 标记，
//     自愈必须跳过，否则"封锁→下次 usage 刷新解封→立刻再撞 429"。
//
// 其余防御：
//   - 仅对 PlatformOpenAI 生效，不碰其它平台；
//   - spark 影子（IsShadow）的配额是独立道，其限流状态只由 QueryUsage
//     (/wham/usage codex_bengalfox) 维护，绝不能被 global codex 信号影响，直接跳过。
//     注：getOpenAIUsage 里影子走的是另一条分支，正常到不了这里，此为纵深防御；
//   - 本轮 probe 必须同时给出 codex_5h_used_percent 与 codex_7d_used_percent。
//     mergeAccountExtra 是 merge 不是 replace，只回了一个窗口时另一个窗口会沿用 Extra 里的旧值；
//     再叠加 buildCodexUsageProgressFromExtra 的"窗口已过期 ⇒ Utilization 归零"，
//     一个陈旧且已过期的窗口会被当成"健康的 0%"，从而误清。
func (s *AccountUsageService) clearOpenAIRateLimitIfCodexSnapshotHealthy(
	ctx context.Context,
	account *Account,
	usage *UsageInfo,
	updates map[string]any,
	observedLimitedAt, observedResetAt *time.Time,
) {
	if s == nil || s.accountRepo == nil || account == nil || usage == nil {
		return
	}
	if account.Platform != PlatformOpenAI {
		return
	}
	// spark 影子：global codex 快照不代表其 bengalfox 道的配额，不参与自愈。
	if account.IsShadow() {
		return
	}
	// 只认 probe 发起前观测到的那一代；那时没被限流就没什么可清的。
	if observedLimitedAt == nil || observedResetAt == nil {
		return
	}
	if !account.IsRateLimited() {
		return
	}
	// 本轮快照必须同时带上两个窗口，否则缺失的那个会静默沿用 Extra 旧值。
	if _, ok := updates["codex_5h_used_percent"]; !ok {
		return
	}
	if _, ok := updates["codex_7d_used_percent"]; !ok {
		return
	}
	if usage.FiveHour == nil || usage.SevenDay == nil {
		return
	}
	if usage.FiveHour.Utilization >= 100 || usage.SevenDay.Utilization >= 100 {
		return
	}
	// body 派生的额度封锁：codex 窗口无权推翻它。
	if isOpenAIQuotaDerivedRateLimit(account) {
		slog.Debug("openai_rate_limit_self_heal_skipped",
			"account_id", account.ID,
			"reason", "quota-derived rate limit (usage_limit_reached body), codex window says nothing about it",
			"source", openAIRateLimitSourceFor(account))
		return
	}

	recoveryRepo, ok := s.accountRepo.(OpenAIRateLimitRecoveryRepository)
	if !ok {
		slog.Debug("openai_rate_limit_self_heal_unsupported",
			"account_id", account.ID,
			"reason", "account repository does not implement ClearOpenAIRateLimitIfObserved")
		return
	}

	cleared, err := recoveryRepo.ClearOpenAIRateLimitIfObserved(ctx, account.ID, *observedLimitedAt, *observedResetAt)
	if err != nil {
		slog.Warn("openai_rate_limit_self_heal_failed", "account_id", account.ID, "error", err)
		return
	}
	if !cleared {
		// probe 飞行期间限流代际变了（真实 429 写入了新封锁，或已被别处清除/重新武装）。
		// 保持现状，绝不能退回无条件清除。
		slog.Info("openai_rate_limit_self_heal_generation_changed",
			"account_id", account.ID,
			"observed_rate_limited_at", observedLimitedAt.UTC(),
			"observed_reset_at", observedResetAt.UTC(),
			"reason", "rate limit generation changed while the codex probe was in flight, skipping clear")
		return
	}

	account.RateLimitedAt = nil
	account.RateLimitResetAt = nil

	// 【P0：内存停调必须与库限流同生共死】
	//
	// 线上实证（2026-09-10 11:01:59，公司实例账号 5 与 6）：两个账号在库里干干净净——
	// status=active、schedulable=true、无 rate_limited_at / overload_until / temp_unschedulable、
	// 也没过期——管理页显示一切正常，网关却从那一刻起一个请求都不派给它们。
	//
	// 根因是 429 处理是"双写"：handle429 既 SetRateLimited 落库，又经 BlockAccountScheduling
	// 在 OpenAIGatewayService 里写一条进程内的运行时停调（openaiAccountRuntimeBlockUntil）。
	// 调度前置检查除了看库里的 IsSchedulable()，还要过 isOpenAIAccountRuntimeBlocked() 这道
	// 内存闸门，而这道闸门的到期时间就是那个把账号误封住的 reset_at——正是本函数存在的理由
	// （历史上按 7d 窗口误封，一封就是好几天）。
	//
	// 此处的自愈当时只清了库和调度快照，没碰内存闸门，于是账号进入"库里完全健康 + 内存仍按
	// 错误 reset_at 停调"的分裂态：自愈越成功，后台看着越正常，越没人能看出来它为什么不接
	// 请求，最后只能靠人工点「清除限流」（admin_account.go 的清除路径正是库 +
	// ClearAccountSchedulingBlock 一起做）或者重启容器才能恢复。
	//
	// 所以条件清除一旦真的清掉了库里那一代限流，就必须在同一个成功分支里把内存闸门一起拆掉。
	// 位置刻意放在 UpdateExtra 之前：来源标记清理失败只是留下陈旧元数据，不该连累账号回池。
	s.clearAccountSchedulingBlock(account.ID)

	// 标记必须随限流一起消失，否则会留下误导后续判断的陈旧值。
	if clearUpdates := openAIRateLimitSourceClearUpdates(); len(clearUpdates) > 0 {
		if err := s.accountRepo.UpdateExtra(ctx, account.ID, clearUpdates); err != nil {
			slog.Warn("openai_rate_limit_source_clear_failed", "account_id", account.ID, "error", err)
		} else {
			mergeAccountExtra(account, clearUpdates)
		}
	}
	slog.Info("openai_rate_limit_cleared_by_codex_snapshot",
		"account_id", account.ID,
		"used_5h_percent", usage.FiveHour.Utilization,
		"used_7d_percent", usage.SevenDay.Utilization)
}

func shouldRefreshOpenAICodexSnapshot(account *Account, usage *UsageInfo, now time.Time) bool {
	if account == nil {
		return false
	}
	if usage == nil {
		return true
	}
	if usage.FiveHour == nil || usage.SevenDay == nil {
		return true
	}
	if account.IsRateLimited() {
		return true
	}
	return isOpenAICodexSnapshotStale(account, now)
}

func isOpenAICodexSnapshotStale(account *Account, now time.Time) bool {
	if account == nil || !account.IsOpenAIOAuth() {
		return false
	}
	// 普通账号的 codex 刷新走 probe(/responses 头),要求 WSv2;但 spark 影子走 QueryUsage
	// (/wham/usage body 的 codex_bengalfox),与 WSv2 无关——不能用 WSv2 门控其 staleness,否则首刷后
	// codex_5h/7d 已存在→staleness 恒 false→spark 窗口永久冻结(外审第9轮 P1)。影子改按
	// codex_usage_updated_at TTL 判定;实际查询频率仍由 shouldProbeOpenAICodexSnapshot 的缓存 TTL 节流。
	if !account.IsShadow() && !account.IsOpenAIResponsesWebSocketV2Enabled() {
		return false
	}
	if account.Extra == nil {
		return true
	}
	raw, ok := account.Extra["codex_usage_updated_at"]
	if !ok {
		return true
	}
	ts, err := parseTime(fmt.Sprint(raw))
	if err != nil {
		return true
	}
	return now.Sub(ts) >= openAIProbeCacheTTL
}

func (s *AccountUsageService) shouldProbeOpenAICodexSnapshot(accountID int64, now time.Time, force ...bool) bool {
	if s == nil || s.cache == nil || accountID <= 0 {
		return true
	}
	forceProbe := len(force) > 0 && force[0]
	if !forceProbe {
		if cached, ok := s.cache.openAIProbeCache.Load(accountID); ok {
			if ts, ok := cached.(time.Time); ok && now.Sub(ts) < openAIProbeCacheTTL {
				return false
			}
		}
	}
	s.cache.openAIProbeCache.Store(accountID, now)
	return true
}

func (s *AccountUsageService) probeOpenAICodexSnapshot(ctx context.Context, account *Account) (map[string]any, error) {
	if account == nil || !account.IsOAuth() {
		return nil, nil
	}
	accessToken := ""
	if !account.IsOpenAIAgentIdentity() {
		accessToken = account.GetOpenAIAccessToken()
	}
	if accessToken == "" && !account.IsOpenAIAgentIdentity() {
		return nil, fmt.Errorf("no access token available")
	}
	modelID := openaipkg.CodexUsageProbeModel
	payload := createOpenAITestPayload(modelID, true)
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal openai probe payload: %w", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, chatgptCodexURL, bytes.NewReader(payloadBytes))
	if err != nil {
		return nil, fmt.Errorf("create openai probe request: %w", err)
	}
	req.Host = "chatgpt.com"
	req.Header.Set("Content-Type", "application/json")
	if account.IsOpenAIAgentIdentity() {
		authHeaders, authErr := buildAgentIdentityAuthenticationHeaders(ctx, s.accountRepo, s.agentIdentityWS, &s.agentIdentityTaskMu, account)
		if authErr != nil {
			return nil, fmt.Errorf("build Agent Identity authentication: %w", authErr)
		}
		for key, values := range authHeaders {
			for _, value := range values {
				req.Header.Add(key, value)
			}
		}
	} else {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("OpenAI-Beta", "responses=experimental")
	canonical := resolveCodexOutboundIdentity("")
	req.Header.Set("Originator", canonical.originator)
	req.Header.Set("Version", canonical.version)
	req.Header.Set("User-Agent", canonical.userAgent)
	if s.identityCache != nil {
		if fp, fpErr := s.identityCache.GetFingerprint(reqCtx, account.ID); fpErr == nil && fp != nil && strings.TrimSpace(fp.UserAgent) != "" {
			req.Header.Set("User-Agent", strings.TrimSpace(fp.UserAgent))
		}
	}
	// 与真实转发一致：账号级自定义 UA 同样作为管理员显式配置传入。
	// 上面写进 header 的指纹缓存 UA 只在强制统一被关闭时才参与配对（保持回滚后的历史语义）；
	// 强制统一开启时客户端身份不参与构造，探针与真实转发用同一套规范身份出站。
	enforceCodexIdentityHeadersWithUA(req.Header, account.GetOpenAIUserAgent())
	setOpenAIChatGPTAccountHeaders(req.Header, account)

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	client, err := httppool.GetClient(httppool.Options{
		ProxyURL:              proxyURL,
		Timeout:               15 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("build openai probe client: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openai codex probe request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	updates, err := extractOpenAICodexProbeUpdates(resp)
	if err != nil {
		return nil, err
	}
	if len(updates) > 0 {
		s.persistOpenAICodexProbeSnapshot(account.ID, updates)
		return updates, nil
	}
	return nil, nil
}

func (s *AccountUsageService) persistOpenAICodexProbeSnapshot(accountID int64, updates map[string]any) {
	if s == nil || s.accountRepo == nil || accountID <= 0 {
		return
	}
	if len(updates) == 0 {
		return
	}

	go func() {
		updateCtx, updateCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer updateCancel()
		_ = s.accountRepo.UpdateExtra(updateCtx, accountID, updates)
	}()
}

func extractOpenAICodexProbeUpdates(resp *http.Response) (map[string]any, error) {
	if resp == nil {
		return nil, nil
	}
	if snapshot := ParseCodexRateLimitHeaders(resp.Header); snapshot != nil {
		return buildCodexUsageExtraUpdates(snapshot, time.Now()), nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("openai codex probe returned status %d", resp.StatusCode)
	}
	return nil, nil
}

func mergeAccountExtra(account *Account, updates map[string]any) {
	if account == nil || len(updates) == 0 {
		return
	}
	if account.Extra == nil {
		account.Extra = make(map[string]any, len(updates))
	}
	for k, v := range updates {
		account.Extra[k] = v
	}
}

// applyExtraToUsage rebuilds the codex 5h/7d windows in usage from the
// account's Extra map.  Called after mergeAccountExtra to make the in-memory
// UsageInfo consistent with the just-persisted Extra values.
func applyExtraToUsage(usage *UsageInfo, extra map[string]any, now time.Time) {
	if usage == nil {
		return
	}
	if progress := buildCodexUsageProgressFromExtra(extra, "5h", now); progress != nil {
		usage.FiveHour = progress
	}
	if progress := buildCodexUsageProgressFromExtra(extra, "7d", now); progress != nil {
		usage.SevenDay = progress
	}
}

func (s *AccountUsageService) getGeminiUsage(ctx context.Context, account *Account) (*UsageInfo, error) {
	now := time.Now()
	usage := &UsageInfo{
		UpdatedAt: &now,
	}

	if s.geminiQuotaService == nil || s.usageLogRepo == nil {
		return usage, nil
	}

	quota, ok := s.geminiQuotaService.QuotaForAccount(ctx, account)
	if !ok {
		return usage, nil
	}

	dayStart := geminiDailyWindowStart(now)
	stats, err := s.usageLogRepo.GetModelStatsWithFilters(ctx, dayStart, now, 0, 0, account.ID, 0, nil, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("get gemini usage stats failed: %w", err)
	}

	dayTotals := geminiAggregateUsage(stats)
	dailyResetAt := geminiDailyResetTime(now)

	// Daily window (RPD)
	if quota.SharedRPD > 0 {
		totalReq := dayTotals.ProRequests + dayTotals.FlashRequests
		totalTokens := dayTotals.ProTokens + dayTotals.FlashTokens
		totalCost := dayTotals.ProCost + dayTotals.FlashCost
		usage.GeminiSharedDaily = buildGeminiUsageProgress(totalReq, quota.SharedRPD, dailyResetAt, totalTokens, totalCost, now)
	} else {
		usage.GeminiProDaily = buildGeminiUsageProgress(dayTotals.ProRequests, quota.ProRPD, dailyResetAt, dayTotals.ProTokens, dayTotals.ProCost, now)
		usage.GeminiFlashDaily = buildGeminiUsageProgress(dayTotals.FlashRequests, quota.FlashRPD, dailyResetAt, dayTotals.FlashTokens, dayTotals.FlashCost, now)
	}

	// Minute window (RPM) - fixed-window approximation: current minute [truncate(now), truncate(now)+1m)
	minuteStart := now.Truncate(time.Minute)
	minuteResetAt := minuteStart.Add(time.Minute)
	minuteStats, err := s.usageLogRepo.GetModelStatsWithFilters(ctx, minuteStart, now, 0, 0, account.ID, 0, nil, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("get gemini minute usage stats failed: %w", err)
	}
	minuteTotals := geminiAggregateUsage(minuteStats)

	if quota.SharedRPM > 0 {
		totalReq := minuteTotals.ProRequests + minuteTotals.FlashRequests
		totalTokens := minuteTotals.ProTokens + minuteTotals.FlashTokens
		totalCost := minuteTotals.ProCost + minuteTotals.FlashCost
		usage.GeminiSharedMinute = buildGeminiUsageProgress(totalReq, quota.SharedRPM, minuteResetAt, totalTokens, totalCost, now)
	} else {
		usage.GeminiProMinute = buildGeminiUsageProgress(minuteTotals.ProRequests, quota.ProRPM, minuteResetAt, minuteTotals.ProTokens, minuteTotals.ProCost, now)
		usage.GeminiFlashMinute = buildGeminiUsageProgress(minuteTotals.FlashRequests, quota.FlashRPM, minuteResetAt, minuteTotals.FlashTokens, minuteTotals.FlashCost, now)
	}

	return usage, nil
}

// getAntigravityUsage 获取 Antigravity 账户额度
func (s *AccountUsageService) getAntigravityUsage(ctx context.Context, account *Account) (*UsageInfo, error) {
	if s.antigravityQuotaFetcher == nil || !s.antigravityQuotaFetcher.CanFetch(account) {
		now := time.Now()
		return &UsageInfo{UpdatedAt: &now}, nil
	}

	// 1. 检查缓存
	if cached, ok := s.cache.antigravityCache.Load(account.ID); ok {
		if cache, ok := cached.(*antigravityUsageCache); ok {
			ttl := antigravityCacheTTL(cache.usageInfo)
			if time.Since(cache.timestamp) < ttl {
				usage := cache.usageInfo
				if usage.FiveHour != nil && usage.FiveHour.ResetsAt != nil {
					usage.FiveHour.RemainingSeconds = int(time.Until(*usage.FiveHour.ResetsAt).Seconds())
				}
				return usage, nil
			}
		}
	}

	// 2. singleflight 防止并发击穿
	flightKey := fmt.Sprintf("ag-usage:%d", account.ID)
	result, flightErr, _ := s.cache.antigravityFlight.Do(flightKey, func() (any, error) {
		// 再次检查缓存（等待期间可能已被填充）
		if cached, ok := s.cache.antigravityCache.Load(account.ID); ok {
			if cache, ok := cached.(*antigravityUsageCache); ok {
				ttl := antigravityCacheTTL(cache.usageInfo)
				if time.Since(cache.timestamp) < ttl {
					usage := cache.usageInfo
					// 重新计算 RemainingSeconds，避免返回过时的剩余秒数
					recalcAntigravityRemainingSeconds(usage)
					return usage, nil
				}
			}
		}

		// 使用独立 context，避免调用方 cancel 导致所有共享 flight 的请求失败
		fetchCtx, fetchCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer fetchCancel()

		proxyURL := s.antigravityQuotaFetcher.GetProxyURL(fetchCtx, account)
		fetchResult, err := s.antigravityQuotaFetcher.FetchQuota(fetchCtx, account, proxyURL)
		if err != nil {
			degraded := buildAntigravityDegradedUsage(err)
			enrichUsageWithAccountError(degraded, account)
			s.cache.antigravityCache.Store(account.ID, &antigravityUsageCache{
				usageInfo: degraded,
				timestamp: time.Now(),
			})
			return degraded, nil
		}

		enrichUsageWithAccountError(fetchResult.UsageInfo, account)
		s.cache.antigravityCache.Store(account.ID, &antigravityUsageCache{
			usageInfo: fetchResult.UsageInfo,
			timestamp: time.Now(),
		})
		return fetchResult.UsageInfo, nil
	})

	if flightErr != nil {
		return nil, flightErr
	}
	usage, ok := result.(*UsageInfo)
	if !ok || usage == nil {
		now := time.Now()
		return &UsageInfo{UpdatedAt: &now}, nil
	}
	return usage, nil
}

func (s *AccountUsageService) getGrokUsage(ctx context.Context, account *Account, force bool) (*UsageInfo, error) {
	if s.grokQuotaFetcher == nil {
		now := time.Now()
		return &UsageInfo{UpdatedAt: &now}, nil
	}
	var billingProbeResult *GrokQuotaProbeResult
	if account != nil && account.IsGrokOAuth() && s.grokQuotaService != nil && (force || grokBillingSnapshotNeedsRefresh(account, time.Now())) && s.shouldProbeGrokBilling(account.ID, time.Now(), force) {
		result, err := s.grokQuotaService.ProbeBilling(ctx, account.ID)
		if err == nil && result != nil && result.Billing != nil {
			billingProbeResult = result
			mergeAccountExtra(account, map[string]any{grokBillingExtraKey: result.Billing})
		} else if err != nil && force {
			return nil, err
		}
	}
	usage := s.grokQuotaFetcher.BuildUsageInfo(account)
	if usage.GrokQuotaSnapshotState == "" {
		if usage.ErrorCode == "quota_unknown" {
			usage.GrokQuotaSnapshotState = "unknown_until_first_response"
		} else {
			usage.GrokQuotaSnapshotState = "observed"
		}
	}

	if account != nil {
		if s.usageLogRepo != nil {
			if stats, err := s.usageLogRepo.GetAccountTodayStats(ctx, account.ID); err == nil && stats != nil {
				usage.GrokLocalUsage = windowStatsFromAccountStats(stats)
			}
		}
		if billingProbeResult != nil {
			usage.GrokLocalUsage24h = billingProbeResult.LocalUsage24h
			usage.GrokLocalUsage7d = billingProbeResult.LocalUsage7d
			usage.GrokLocalUsageMonthly = billingProbeResult.LocalUsageMonthly
		} else if s.usageLogRepo != nil {
			usage.GrokLocalUsage24h, usage.GrokLocalUsage7d, usage.GrokLocalUsageMonthly = grokLocalUsageForQuota(
				ctx, s.usageLogRepo, account.ID, usage.GrokBilling, time.Now().UTC(),
			)
		}
		// Attach local window stats to official 7d/30d progress bars.
		if usage.SevenDay != nil && usage.GrokLocalUsage7d != nil {
			usage.SevenDay.WindowStats = usage.GrokLocalUsage7d
		}
		if usage.ThirtyDay != nil && usage.GrokLocalUsageMonthly != nil {
			usage.ThirtyDay.WindowStats = usage.GrokLocalUsageMonthly
		}
	}

	enrichUsageWithAccountError(usage, account)
	return usage, nil
}

func grokLocalUsageForQuota(
	ctx context.Context,
	repo UsageLogRepository,
	accountID int64,
	billing *xai.BillingSummary,
	now time.Time,
) (*WindowStats, *WindowStats, *WindowStats) {
	if grokBillingHasAuthoritativeQuota(billing) {
		weekly, monthly := grokLocalUsageForBilling(ctx, repo, accountID, billing, now)
		return nil, weekly, monthly
	}
	return grokLocalUsage24h(ctx, repo, accountID, now), nil, nil
}

func grokLocalUsage24h(ctx context.Context, repo UsageLogRepository, accountID int64, now time.Time) *WindowStats {
	if repo == nil || accountID <= 0 {
		return nil
	}
	start := now.UTC().Add(-grokFreeQuotaWindow)
	stats, err := repo.GetAccountWindowStats(ctx, accountID, start)
	if err != nil {
		slog.Warn("grok_rolling_24h_usage_query_failed", "account_id", accountID, "window_start", start, "error", err)
		return nil
	}
	return windowStatsFromAccountStats(stats)
}

func grokLocalUsageForBilling(
	ctx context.Context,
	repo UsageLogRepository,
	accountID int64,
	billing *xai.BillingSummary,
	now time.Time,
) (*WindowStats, *WindowStats) {
	var weekly *WindowStats
	var monthly *WindowStats
	if repo == nil || accountID <= 0 {
		return weekly, monthly
	}
	if start, ok := currentGrokBillingWindow(billing, true, now); ok {
		if stats, err := repo.GetAccountWindowStats(ctx, accountID, start); err == nil {
			weekly = windowStatsFromAccountStats(stats)
		} else {
			slog.Warn("grok_window_usage_query_failed", "account_id", accountID, "window_start", start, "error", err)
		}
	}
	if start, ok := currentGrokBillingWindow(billing, false, now); ok {
		if stats, err := repo.GetAccountWindowStats(ctx, accountID, start); err == nil {
			monthly = windowStatsFromAccountStats(stats)
		} else {
			slog.Warn("grok_monthly_usage_query_failed", "account_id", accountID, "window_start", start, "error", err)
		}
	}
	return weekly, monthly
}

func currentGrokBillingWindow(billing *xai.BillingSummary, weekly bool, now time.Time) (time.Time, bool) {
	if billing == nil {
		return time.Time{}, false
	}
	startRaw, endRaw := billing.BillingPeriodStart, billing.BillingPeriodEnd
	if weekly {
		if billing.PeriodType != "weekly" {
			return time.Time{}, false
		}
		startRaw, endRaw = billing.PeriodStart, billing.PeriodEnd
	}
	start, startErr := parseTime(strings.TrimSpace(startRaw))
	end, endErr := parseTime(strings.TrimSpace(endRaw))
	if startErr != nil || endErr != nil || now.Before(start) || !now.Before(end) {
		return time.Time{}, false
	}
	return start, true
}

func grokBillingSnapshotNeedsRefresh(account *Account, now time.Time) bool {
	if account == nil {
		return false
	}
	billing, err := grokBillingSnapshotFromExtra(account.Extra)
	if err != nil || billing == nil || billing.Partial || len(billing.FailedWindows) > 0 {
		return true
	}
	stamp := strings.TrimSpace(billing.UpdatedAt)
	if stamp == "" {
		stamp = strings.TrimSpace(billing.FetchedAt)
	}
	updatedAt, err := parseTime(stamp)
	return err != nil || now.Sub(updatedAt) >= openAIProbeCacheTTL
}

func (s *AccountUsageService) shouldProbeGrokBilling(accountID int64, now time.Time, force bool) bool {
	if force || s == nil || s.cache == nil || accountID <= 0 {
		return true
	}
	if cached, ok := s.cache.grokProbeCache.Load(accountID); ok {
		if ts, ok := cached.(time.Time); ok && now.Sub(ts) < grokProbeRetryTTL {
			return false
		}
	}
	s.cache.grokProbeCache.Store(accountID, now)
	return true
}

// recalcAntigravityRemainingSeconds 重新计算 Antigravity UsageInfo 中各窗口的 RemainingSeconds
// 用于从缓存取出时更新倒计时，避免返回过时的剩余秒数
func recalcAntigravityRemainingSeconds(info *UsageInfo) {
	if info == nil {
		return
	}
	if info.FiveHour != nil && info.FiveHour.ResetsAt != nil {
		remaining := int(time.Until(*info.FiveHour.ResetsAt).Seconds())
		if remaining < 0 {
			remaining = 0
		}
		info.FiveHour.RemainingSeconds = remaining
	}
}

// antigravityCacheTTL 根据 UsageInfo 内容决定缓存 TTL
// 403 forbidden 状态稳定，缓存与成功相同（3 分钟）；
// 其他错误（401/网络）可能快速恢复，缓存 1 分钟。
func antigravityCacheTTL(info *UsageInfo) time.Duration {
	if info == nil {
		return antigravityErrorTTL
	}
	if info.IsForbidden {
		return apiCacheTTL // 封号/验证状态不会很快变
	}
	if info.ErrorCode != "" || info.Error != "" {
		return antigravityErrorTTL
	}
	return apiCacheTTL
}

// buildAntigravityDegradedUsage 从 FetchQuota 错误构建降级 UsageInfo
func buildAntigravityDegradedUsage(err error) *UsageInfo {
	now := time.Now()
	errMsg := fmt.Sprintf("usage API error: %v", err)
	slog.Warn("antigravity usage fetch failed, returning degraded response", "error", err)

	info := &UsageInfo{
		UpdatedAt: &now,
		Error:     errMsg,
	}

	// 从错误信息推断 error_code 和状态标记
	// 错误格式来自 antigravity/client.go: "fetchAvailableModels 失败 (HTTP %d): ..."
	errStr := err.Error()
	switch {
	case strings.Contains(errStr, "HTTP 401") ||
		strings.Contains(errStr, "UNAUTHENTICATED") ||
		strings.Contains(errStr, "invalid_grant"):
		info.ErrorCode = errorCodeUnauthenticated
		info.NeedsReauth = true
	case strings.Contains(errStr, "HTTP 429"):
		info.ErrorCode = errorCodeRateLimited
	default:
		info.ErrorCode = errorCodeNetworkError
	}

	return info
}

// enrichUsageWithAccountError 结合账号错误状态修正 UsageInfo
// 场景 1（成功路径）：FetchAvailableModels 正常返回，但账号已因 403 被标记为 error，
//
//	需要在正常 usage 数据上附加 forbidden/validation 信息。
//
// 场景 2（降级路径）：被封号的账号 OAuth token 失效，FetchAvailableModels 返回 401，
//
//	降级逻辑设置了 needs_reauth，但账号实际是 403 封号/需验证，需覆盖为正确状态。
func enrichUsageWithAccountError(info *UsageInfo, account *Account) {
	if info == nil || account == nil || account.Status != StatusError {
		return
	}
	msg := strings.ToLower(account.ErrorMessage)
	if !strings.Contains(msg, "403") && !strings.Contains(msg, "forbidden") &&
		!strings.Contains(msg, "violation") && !strings.Contains(msg, "validation") {
		return
	}
	fbType := classifyForbiddenType(account.ErrorMessage)
	info.IsForbidden = true
	info.ForbiddenType = fbType
	info.ForbiddenReason = account.ErrorMessage
	info.NeedsVerify = fbType == forbiddenTypeValidation
	info.IsBanned = fbType == forbiddenTypeViolation
	info.ValidationURL = extractValidationURL(account.ErrorMessage)
	info.ErrorCode = errorCodeForbidden
	info.NeedsReauth = false
}

type pendingWindowStatTarget struct {
	accountID     int64
	windowKey     string
	usage         *UsageInfo
	progress      *UsageProgress
	createOnHit   bool
	windowStart   time.Time
	windowEnd     time.Time
	hasFixedStart bool
	cacheKey      windowStatsCacheKey
}

// addWindowStats 为 usage 数据添加所有活跃窗口（5h / 7d / 7d_sonnet / 7d_fable）的精确统计。
// 使用按 (accountID, windowKey) 有界隔离的独立缓存（1 分钟），并在 value 中记录窗口起点以便重置立即失效。
func (s *AccountUsageService) addWindowStats(ctx context.Context, account *Account, usage *UsageInfo) {
	if account == nil || usage == nil {
		return
	}
	s.populateWindowStatsForAccount(ctx, account, usage, time.Now())
}

func (s *AccountUsageService) populateWindowStatsForAccount(ctx context.Context, account *Account, usage *UsageInfo, now time.Time) {
	if account == nil || usage == nil || s.usageLogRepo == nil {
		return
	}
	s.populateWindowStatsBatch(
		ctx,
		map[int64]*Account{account.ID: account},
		map[int64]*UsageInfo{account.ID: usage},
		now,
	)
}

func supportsFiveHourSevenDayWindowStats(account *Account) bool {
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

func resolveFiveHourWindowStart(account *Account, progress *UsageProgress, now time.Time) (time.Time, bool) {
	if account != nil && account.Platform == PlatformOpenAI && account.Type == AccountTypeOAuth {
		if progress != nil && progress.ResetsAt != nil && now.Before(*progress.ResetsAt) {
			return progress.ResetsAt.Add(-5 * time.Hour), true
		}
		return now.Add(-5 * time.Hour), false
	}
	if account != nil && account.SessionWindowStart != nil && account.SessionWindowEnd != nil && now.Before(*account.SessionWindowEnd) {
		return *account.SessionWindowStart, true
	}
	if progress != nil && progress.ResetsAt != nil && now.Before(*progress.ResetsAt) {
		return progress.ResetsAt.Add(-5 * time.Hour), true
	}
	if account != nil {
		return account.GetCurrentWindowStartTime(), true
	}
	return now.Add(-5 * time.Hour), false
}

func resolveSevenDayWindowStart(progress *UsageProgress, now time.Time) (time.Time, bool) {
	if progress != nil && progress.ResetsAt != nil && now.Before(*progress.ResetsAt) {
		return progress.ResetsAt.Add(-7 * 24 * time.Hour), true
	}
	return now.Add(-7 * 24 * time.Hour), false
}

func windowStatsCacheMatches(entry *windowStatsCache, startUnix int64, hasFixedStart bool, now time.Time) bool {
	if entry == nil || entry.stats == nil {
		return false
	}
	if now.Sub(entry.timestamp) >= windowStatsCacheTTL {
		return false
	}
	if hasFixedStart {
		return entry.hasFixedStart && entry.startUnix == startUnix
	}
	// 无 ResetsAt 的滚动窗口在 TTL 内直接复用，避免每秒起点漂移导致永久 cache miss。
	return !entry.hasFixedStart
}

func assignWindowStatsToTarget(t pendingWindowStatTarget, ws *WindowStats) {
	if ws == nil || t.usage == nil {
		return
	}
	progress := t.progress
	if progress == nil && t.createOnHit {
		progress = &UsageProgress{Utilization: 0}
		switch t.windowKey {
		case "5h":
			t.usage.FiveHour = progress
		case "7d":
			t.usage.SevenDay = progress
		}
	}
	if progress != nil {
		progress.WindowStats = ws
	}
}

// populateWindowStatsBatch 统一为单账号或批量账号的 5h / 7d / 7d_sonnet / 7d_fable 窗口填充精确统计。
// 命中 1 分钟缓存的直接返回；所有未命中的窗口合并为单条批量 SQL 查询，避免 N+1。
func (s *AccountUsageService) populateWindowStatsBatch(
	ctx context.Context,
	accountsByID map[int64]*Account,
	usageByAccount map[int64]*UsageInfo,
	now time.Time,
) {
	if s.usageLogRepo == nil || len(usageByAccount) == 0 {
		return
	}

	accountIDs := make([]int64, 0, len(usageByAccount))
	for id := range usageByAccount {
		accountIDs = append(accountIDs, id)
	}
	// 简单插入排序保持小批量 ID 顺序确定性，避免额外依赖。
	for i := 1; i < len(accountIDs); i++ {
		key := accountIDs[i]
		j := i - 1
		for j >= 0 && accountIDs[j] > key {
			accountIDs[j+1] = accountIDs[j]
			j--
		}
		accountIDs[j+1] = key
	}

	misses := make([]pendingWindowStatTarget, 0, len(accountIDs)*2)
	collectTarget := func(accountID int64, windowKey string, usage *UsageInfo, progress *UsageProgress, createOnHit bool, startTime time.Time, hasFixedStart bool) {
		if progress != nil && progress.WindowStats != nil {
			return
		}
		cacheKey := windowStatsCacheKey{
			accountID: accountID,
			windowKey: windowKey,
		}
		startUnix := startTime.UTC().Unix()
		target := pendingWindowStatTarget{
			accountID:     accountID,
			windowKey:     windowKey,
			usage:         usage,
			progress:      progress,
			createOnHit:   createOnHit,
			windowStart:   startTime,
			windowEnd:     now,
			hasFixedStart: hasFixedStart,
			cacheKey:      cacheKey,
		}
		if s.cache != nil {
			if cached, ok := s.cache.windowStatsCache.Load(cacheKey); ok {
				if entry, ok := cached.(*windowStatsCache); ok && windowStatsCacheMatches(entry, startUnix, hasFixedStart, now) {
					assignWindowStatsToTarget(target, entry.stats)
					return
				}
			}
		}
		misses = append(misses, target)
	}

	for _, accountID := range accountIDs {
		usage := usageByAccount[accountID]
		account := accountsByID[accountID]
		if usage == nil || account == nil || !supportsFiveHourSevenDayWindowStats(account) {
			continue
		}

		isOpenAIOAuth := account.Platform == PlatformOpenAI && account.Type == AccountTypeOAuth

		if usage.FiveHour != nil || isOpenAIOAuth {
			start5h, fixed5h := resolveFiveHourWindowStart(account, usage.FiveHour, now)
			collectTarget(accountID, "5h", usage, usage.FiveHour, isOpenAIOAuth, start5h, fixed5h)
		}
		if usage.SevenDay != nil || isOpenAIOAuth {
			start7d, fixed7d := resolveSevenDayWindowStart(usage.SevenDay, now)
			collectTarget(accountID, "7d", usage, usage.SevenDay, isOpenAIOAuth, start7d, fixed7d)
		}
		if usage.SevenDaySonnet != nil {
			startSonnet, fixedSonnet := resolveSevenDayWindowStart(usage.SevenDaySonnet, now)
			collectTarget(accountID, "7d_sonnet", usage, usage.SevenDaySonnet, false, startSonnet, fixedSonnet)
		}
		if usage.SevenDayFable != nil {
			startFable, fixedFable := resolveSevenDayWindowStart(usage.SevenDayFable, now)
			collectTarget(accountID, "7d_fable", usage, usage.SevenDayFable, false, startFable, fixedFable)
		}
	}

	if len(misses) > 0 {
		queries := make([]usagestats.AccountWindowRangeQuery, len(misses))
		for i, target := range misses {
			queries[i] = usagestats.AccountWindowRangeQuery{
				AccountID: target.accountID,
				StartTime: target.windowStart,
				EndTime:   target.windowEnd,
			}
		}

		statsList, err := s.queryAccountWindowStatsByRanges(ctx, queries)
		if err != nil {
			log.Printf("Failed to batch query window stats for %d targets: %v", len(misses), err)
		} else {
			for i, target := range misses {
				if i >= len(statsList) || statsList[i] == nil {
					continue
				}
				ws := windowStatsWithRange(statsList[i], target.windowStart, target.windowEnd)
				assignWindowStatsToTarget(target, ws)
				if s.cache != nil {
					s.cache.windowStatsCache.Store(target.cacheKey, &windowStatsCache{
						stats:         ws,
						startUnix:     target.windowStart.UTC().Unix(),
						hasFixedStart: target.hasFixedStart,
						timestamp:     now,
					})
				}
			}
		}
	}

	for _, accountID := range accountIDs {
		account := accountsByID[accountID]
		usage := usageByAccount[accountID]
		if account != nil && usage != nil && account.IsSyntheticUITest() {
			applySyntheticWindowStats(usage, account.Extra)
		}
	}
}

func (s *AccountUsageService) queryAccountWindowStatsByRanges(
	ctx context.Context,
	queries []usagestats.AccountWindowRangeQuery,
) ([]*usagestats.AccountStats, error) {
	if len(queries) == 0 {
		return nil, nil
	}
	if s.usageLogRepo == nil {
		return make([]*usagestats.AccountStats, len(queries)), nil
	}

	if batchReader, ok := s.usageLogRepo.(accountWindowStatsRangeBatchReader); ok {
		results, err := batchReader.GetAccountWindowStatsByRanges(ctx, queries)
		if err == nil {
			return results, nil
		}
		slog.Warn("account_window_stats_range_batch_fallback", "count", len(queries), "error", err)
	}

	results := make([]*usagestats.AccountStats, len(queries))
	var firstErr error
	for i, q := range queries {
		stats, err := s.usageLogRepo.GetAccountWindowStats(ctx, q.AccountID, q.StartTime)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		results[i] = stats
	}
	if firstErr != nil && len(queries) == 1 {
		return nil, firstErr
	}
	return results, nil
}

// GetTodayStats 获取账号今日统计
func (s *AccountUsageService) GetTodayStats(ctx context.Context, accountID int64) (*WindowStats, error) {
	stats, err := s.usageLogRepo.GetAccountTodayStats(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("get today stats failed: %w", err)
	}

	return windowStatsFromAccountStats(stats), nil
}

// GetTodayStatsBatch 批量获取账号今日统计，优先走批量 SQL，失败时回退单账号查询。
func (s *AccountUsageService) GetTodayStatsBatch(ctx context.Context, accountIDs []int64) (map[int64]*WindowStats, error) {
	uniqueIDs := make([]int64, 0, len(accountIDs))
	seen := make(map[int64]struct{}, len(accountIDs))
	for _, accountID := range accountIDs {
		if accountID <= 0 {
			continue
		}
		if _, exists := seen[accountID]; exists {
			continue
		}
		seen[accountID] = struct{}{}
		uniqueIDs = append(uniqueIDs, accountID)
	}

	result := make(map[int64]*WindowStats, len(uniqueIDs))
	if len(uniqueIDs) == 0 {
		return result, nil
	}

	startTime := timezone.Today()
	if batchReader, ok := s.usageLogRepo.(accountWindowStatsBatchReader); ok {
		statsByAccount, err := batchReader.GetAccountWindowStatsBatch(ctx, uniqueIDs, startTime)
		if err == nil {
			for _, accountID := range uniqueIDs {
				result[accountID] = windowStatsFromAccountStats(statsByAccount[accountID])
			}
			return result, nil
		}
	}

	var mu sync.Mutex
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(8)

	for _, accountID := range uniqueIDs {
		id := accountID
		g.Go(func() error {
			stats, err := s.usageLogRepo.GetAccountWindowStats(gctx, id, startTime)
			if err != nil {
				return nil
			}
			mu.Lock()
			result[id] = windowStatsFromAccountStats(stats)
			mu.Unlock()
			return nil
		})
	}

	_ = g.Wait()

	for _, accountID := range uniqueIDs {
		if _, ok := result[accountID]; !ok {
			result[accountID] = &WindowStats{}
		}
	}
	return result, nil
}

func windowStatsFromAccountStats(stats *usagestats.AccountStats) *WindowStats {
	if stats == nil {
		return &WindowStats{}
	}
	return &WindowStats{
		Requests:            stats.Requests,
		Tokens:              stats.Tokens,
		InputTokens:         stats.InputTokens,
		OutputTokens:        stats.OutputTokens,
		CacheReadTokens:     stats.CacheReadTokens,
		CacheCreationTokens: stats.CacheCreationTokens,
		Cost:                stats.Cost,
		StandardCost:        stats.StandardCost,
		UserCost:            stats.UserCost,
	}
}

func windowStatsWithRange(stats *usagestats.AccountStats, start, end time.Time) *WindowStats {
	ws := windowStatsFromAccountStats(stats)
	if !start.IsZero() {
		s := start.UTC()
		ws.WindowStart = &s
	}
	if !end.IsZero() {
		e := end.UTC()
		ws.WindowEnd = &e
	}
	return ws
}

func buildCodexUsageProgressFromExtra(extra map[string]any, window string, now time.Time) *UsageProgress {
	if len(extra) == 0 {
		return nil
	}

	var (
		usedPercentKey string
		resetAfterKey  string
		resetAtKey     string
	)

	switch window {
	case "5h":
		usedPercentKey = "codex_5h_used_percent"
		resetAfterKey = "codex_5h_reset_after_seconds"
		resetAtKey = "codex_5h_reset_at"
	case "7d":
		usedPercentKey = "codex_7d_used_percent"
		resetAfterKey = "codex_7d_reset_after_seconds"
		resetAtKey = "codex_7d_reset_at"
	default:
		return nil
	}

	usedRaw, ok := extra[usedPercentKey]
	if !ok {
		return nil
	}

	progress := &UsageProgress{Utilization: parseExtraFloat64(usedRaw)}
	if resetAtRaw, ok := extra[resetAtKey]; ok {
		if resetAt, err := parseTime(fmt.Sprint(resetAtRaw)); err == nil {
			progress.ResetsAt = &resetAt
			progress.RemainingSeconds = int(time.Until(resetAt).Seconds())
			if progress.RemainingSeconds < 0 {
				progress.RemainingSeconds = 0
			}
		}
	}
	if progress.ResetsAt == nil {
		if resetAfterSeconds := parseExtraInt(extra[resetAfterKey]); resetAfterSeconds > 0 {
			base := now
			if updatedAtRaw, ok := extra["codex_usage_updated_at"]; ok {
				if updatedAt, err := parseTime(fmt.Sprint(updatedAtRaw)); err == nil {
					base = updatedAt
				}
			}
			resetAt := base.Add(time.Duration(resetAfterSeconds) * time.Second)
			progress.ResetsAt = &resetAt
			progress.RemainingSeconds = int(time.Until(resetAt).Seconds())
			if progress.RemainingSeconds < 0 {
				progress.RemainingSeconds = 0
			}
		}
	}

	// 窗口已过期（resetAt 在 now 之前）→ 额度已重置，归零
	if progress.ResetsAt != nil && !now.Before(*progress.ResetsAt) {
		progress.Utilization = 0
	}

	return progress
}

// buildLocalUsageSnapshotForAccount 仅从本地缓存与 Account.Extra 快照构建窗口元数据，不发起任何外部网络请求。
func (s *AccountUsageService) buildLocalUsageSnapshotForAccount(account *Account, now time.Time) *UsageInfo {
	if account == nil {
		return nil
	}

	if account.Platform == PlatformOpenAI && account.Type == AccountTypeOAuth {
		usage := &UsageInfo{UpdatedAt: &now}
		applyExtraToUsage(usage, account.Extra, now)
		return usage
	}

	if account.IsAnthropicOAuthOrSetupToken() || account.Type == AccountTypeSetupToken {
		if s.cache != nil {
			if cached, ok := s.cache.apiCache.Load(account.ID); ok {
				if entry, ok := cached.(*apiUsageCache); ok && entry != nil && entry.response != nil && now.Sub(entry.timestamp) < apiCacheTTL {
					usage := s.buildUsageInfo(entry.response, &now)
					if usage.SevenDayFable == nil {
						usage.SevenDayFable = buildPassiveUsageWindow(account.Extra, "passive_usage_7d_oi_utilization", "passive_usage_7d_oi_reset")
					}
					return usage
				}
			}
		}

		usage := s.estimateSetupTokenUsage(account)
		usage.SevenDay = buildPassiveUsageWindow(account.Extra, "passive_usage_7d_utilization", "passive_usage_7d_reset")
		usage.SevenDayFable = buildPassiveUsageWindow(account.Extra, "passive_usage_7d_oi_utilization", "passive_usage_7d_oi_reset")
		return usage
	}

	if account.Platform == PlatformGrok && s.grokQuotaFetcher != nil {
		return s.grokQuotaFetcher.BuildUsageInfo(account)
	}

	return nil
}

func buildAccountWindowSummaryFromProgress(
	key string,
	progress *UsageProgress,
	windowStart time.Time,
	windowEnd time.Time,
	now time.Time,
) usagestats.AccountWindowSummary {
	startUTC := windowStart.UTC()
	endUTC := windowEnd.UTC()
	summary := usagestats.AccountWindowSummary{
		Key:         key,
		WindowStart: &startUTC,
		WindowEnd:   &endUTC,
	}
	if progress != nil {
		util := progress.Utilization
		summary.Utilization = &util
		if progress.ResetsAt != nil {
			resetsUTC := progress.ResetsAt.UTC()
			summary.ResetsAt = &resetsUTC
			if now.Before(resetsUTC) {
				summary.Active = true
				remaining := int(resetsUTC.Sub(now).Seconds())
				if remaining < 0 {
					remaining = 0
				}
				summary.RemainingSeconds = remaining
			}
		}
	}
	return summary
}

func (s *AccountUsageService) buildAccountWindowsSummary(
	ctx context.Context,
	accountID int64,
	account *Account,
	startTime, endTime, now time.Time,
) []usagestats.AccountWindowSummary {
	windows := make([]usagestats.AccountWindowSummary, 0, 6)
	queries := make([]usagestats.AccountWindowRangeQuery, 0, 6)

	appendWindow := func(summary usagestats.AccountWindowSummary, qStart, qEnd time.Time) {
		windows = append(windows, summary)
		queries = append(queries, usagestats.AccountWindowRangeQuery{
			AccountID: accountID,
			StartTime: qStart,
			EndTime:   qEnd,
		})
	}

	if account != nil {
		snapshot := s.buildLocalUsageSnapshotForAccount(account, now)
		if supportsFiveHourSevenDayWindowStats(account) {
			var fiveHour, sevenDay, sevenDaySonnet, sevenDayFable *UsageProgress
			if snapshot != nil {
				fiveHour = snapshot.FiveHour
				sevenDay = snapshot.SevenDay
				sevenDaySonnet = snapshot.SevenDaySonnet
				sevenDayFable = snapshot.SevenDayFable
			}

			start5h, _ := resolveFiveHourWindowStart(account, fiveHour, now)
			appendWindow(buildAccountWindowSummaryFromProgress("5h", fiveHour, start5h, now, now), start5h, now)

			start7d, _ := resolveSevenDayWindowStart(sevenDay, now)
			appendWindow(buildAccountWindowSummaryFromProgress("7d", sevenDay, start7d, now, now), start7d, now)

			if sevenDaySonnet != nil {
				startSonnet, _ := resolveSevenDayWindowStart(sevenDaySonnet, now)
				appendWindow(buildAccountWindowSummaryFromProgress("7d_sonnet", sevenDaySonnet, startSonnet, now, now), startSonnet, now)
			}
			if sevenDayFable != nil {
				startFable, _ := resolveSevenDayWindowStart(sevenDayFable, now)
				appendWindow(buildAccountWindowSummaryFromProgress("7d_fable", sevenDayFable, startFable, now, now), startFable, now)
			}
		} else if snapshot != nil && snapshot.SevenDay != nil {
			start7d, _ := resolveSevenDayWindowStart(snapshot.SevenDay, now)
			appendWindow(buildAccountWindowSummaryFromProgress("7d", snapshot.SevenDay, start7d, now, now), start7d, now)
		}
	}

	todayStart := timezone.Today()
	todayStartUTC := todayStart.UTC()
	nowUTC := now.UTC()
	appendWindow(usagestats.AccountWindowSummary{
		Key:         "today",
		Active:      true,
		WindowStart: &todayStartUTC,
		WindowEnd:   &nowUTC,
	}, todayStart, now)

	rangeStartUTC := startTime.UTC()
	rangeEndUTC := endTime.UTC()
	appendWindow(usagestats.AccountWindowSummary{
		Key:         "30d",
		Active:      true,
		WindowStart: &rangeStartUTC,
		WindowEnd:   &rangeEndUTC,
	}, startTime, endTime)

	statsList, err := s.queryAccountWindowStatsByRanges(ctx, queries)
	if err != nil {
		slog.Warn("account_windows_summary_query_failed", "account_id", accountID, "error", err)
		return windows
	}

	for i := range windows {
		if i >= len(statsList) || statsList[i] == nil {
			continue
		}
		st := statsList[i]
		windows[i].Requests = st.Requests
		windows[i].Tokens = st.Tokens
		windows[i].InputTokens = st.InputTokens
		windows[i].OutputTokens = st.OutputTokens
		windows[i].CacheReadTokens = st.CacheReadTokens
		windows[i].CacheCreationTokens = st.CacheCreationTokens
		windows[i].Cost = st.Cost
		windows[i].UserCost = st.UserCost
		windows[i].StandardCost = st.StandardCost
	}

	return windows
}

func (s *AccountUsageService) GetAccountUsageStats(ctx context.Context, accountID int64, startTime, endTime time.Time) (*usagestats.AccountUsageStatsResponse, error) {
	stats, err := s.usageLogRepo.GetAccountUsageStats(ctx, accountID, startTime, endTime)
	if err != nil {
		return nil, fmt.Errorf("get account usage stats failed: %w", err)
	}
	if stats == nil {
		return nil, nil
	}

	var account *Account
	if s.accountRepo != nil {
		loaded, loadErr := s.accountRepo.GetByID(ctx, accountID)
		if loadErr != nil {
			slog.Warn("account_usage_stats_load_account_failed", "account_id", accountID, "error", loadErr)
		} else {
			account = loaded
		}
	}

	now := time.Now()
	stats.Windows = s.buildAccountWindowsSummary(ctx, accountID, account, startTime, endTime, now)

	if allTimeReader, ok := s.usageLogRepo.(accountAllTimeStatsReader); ok {
		allTime, allTimeErr := allTimeReader.GetAccountAllTimeStats(ctx, accountID)
		if allTimeErr != nil {
			slog.Warn("account_usage_stats_all_time_failed", "account_id", accountID, "error", allTimeErr)
		} else if allTime != nil {
			if account != nil && !account.CreatedAt.IsZero() {
				createdUTC := account.CreatedAt.UTC()
				allTime.AccountCreatedAt = &createdUTC
			}
			stats.AllTime = allTime
		}
	}

	return stats, nil
}

// fetchOAuthUsageRaw 从 Anthropic API 获取原始响应（不构建 UsageInfo）
// 如果账号开启了 TLS 指纹，则使用 TLS 指纹伪装
// 如果有缓存的 Fingerprint，则使用缓存的 User-Agent 等信息
func (s *AccountUsageService) fetchOAuthUsageRaw(ctx context.Context, account *Account) (*ClaudeUsageResponse, error) {
	accessToken := account.GetCredential("access_token")
	if accessToken == "" {
		return nil, fmt.Errorf("no access token available")
	}

	var proxyURL string
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}

	// 构建完整的选项
	opts := &ClaudeUsageFetchOptions{
		AccessToken: accessToken,
		ProxyURL:    proxyURL,
		AccountID:   account.ID,
		TLSProfile:  s.tlsFPProfileService.ResolveTLSProfile(account),
	}

	// 尝试获取缓存的 Fingerprint（包含 User-Agent 等信息）
	if s.identityCache != nil {
		if fp, err := s.identityCache.GetFingerprint(ctx, account.ID); err == nil && fp != nil {
			opts.Fingerprint = fp
		}
	}

	return s.usageFetcher.FetchUsageWithOptions(ctx, opts)
}

// parseTime 尝试多种格式解析时间
func parseTime(s string) (time.Time, error) {
	formats := []string{
		time.RFC3339,
		time.RFC3339Nano,
		"2006-01-02T15:04:05Z",
		"2006-01-02T15:04:05.000Z",
	}
	for _, format := range formats {
		if t, err := time.Parse(format, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unable to parse time: %s", s)
}

func (s *AccountUsageService) tryClearRecoverableAccountError(ctx context.Context, account *Account) {
	if account == nil || account.Status != StatusError {
		return
	}

	msg := strings.ToLower(strings.TrimSpace(account.ErrorMessage))
	if msg == "" {
		return
	}

	if !strings.Contains(msg, "token refresh failed") &&
		!strings.Contains(msg, "invalid_client") &&
		!strings.Contains(msg, "missing_project_id") &&
		!strings.Contains(msg, "unauthenticated") {
		return
	}

	if err := s.accountRepo.ClearError(ctx, account.ID); err != nil {
		log.Printf("[usage] failed to clear recoverable account error for account %d: %v", account.ID, err)
		return
	}

	account.Status = StatusActive
	account.ErrorMessage = ""
}

// buildUsageInfo 构建UsageInfo
func (s *AccountUsageService) buildUsageInfo(resp *ClaudeUsageResponse, updatedAt *time.Time) *UsageInfo {
	info := &UsageInfo{
		UpdatedAt: updatedAt,
	}

	// 5小时窗口 - 始终创建对象（即使 ResetsAt 为空）
	info.FiveHour = &UsageProgress{
		Utilization: resp.FiveHour.Utilization,
	}
	if resp.FiveHour.ResetsAt != "" {
		if fiveHourReset, err := parseTime(resp.FiveHour.ResetsAt); err == nil {
			info.FiveHour.ResetsAt = &fiveHourReset
			info.FiveHour.RemainingSeconds = int(time.Until(fiveHourReset).Seconds())
		} else {
			log.Printf("Failed to parse FiveHour.ResetsAt: %s, error: %v", resp.FiveHour.ResetsAt, err)
		}
	}

	// 7天窗口
	if resp.SevenDay.ResetsAt != "" {
		if sevenDayReset, err := parseTime(resp.SevenDay.ResetsAt); err == nil {
			info.SevenDay = &UsageProgress{
				Utilization:      resp.SevenDay.Utilization,
				ResetsAt:         &sevenDayReset,
				RemainingSeconds: int(time.Until(sevenDayReset).Seconds()),
			}
		} else {
			log.Printf("Failed to parse SevenDay.ResetsAt: %s, error: %v", resp.SevenDay.ResetsAt, err)
			info.SevenDay = &UsageProgress{
				Utilization: resp.SevenDay.Utilization,
			}
		}
	}

	// 7天Sonnet窗口
	if resp.SevenDaySonnet.ResetsAt != "" {
		if sonnetReset, err := parseTime(resp.SevenDaySonnet.ResetsAt); err == nil {
			info.SevenDaySonnet = &UsageProgress{
				Utilization:      resp.SevenDaySonnet.Utilization,
				ResetsAt:         &sonnetReset,
				RemainingSeconds: int(time.Until(sonnetReset).Seconds()),
			}
		} else {
			log.Printf("Failed to parse SevenDaySonnet.ResetsAt: %s, error: %v", resp.SevenDaySonnet.ResetsAt, err)
			info.SevenDaySonnet = &UsageProgress{
				Utilization: resp.SevenDaySonnet.Utilization,
			}
		}
	}

	// 7天Fable窗口（响应头 7d_oi 对应的窗口）
	if fable := resp.SevenDayOverageIncluded; fable.ResetsAt != "" {
		if fableReset, err := parseTime(fable.ResetsAt); err == nil {
			info.SevenDayFable = &UsageProgress{
				Utilization:      fable.Utilization,
				ResetsAt:         &fableReset,
				RemainingSeconds: int(time.Until(fableReset).Seconds()),
			}
		} else {
			log.Printf("Failed to parse SevenDayFable.ResetsAt: %s, error: %v", fable.ResetsAt, err)
			info.SevenDayFable = &UsageProgress{
				Utilization: fable.Utilization,
			}
		}
	}

	return info
}

// estimateSetupTokenUsage 根据session_window推算Setup Token账号的使用量
func (s *AccountUsageService) estimateSetupTokenUsage(account *Account) *UsageInfo {
	info := &UsageInfo{}

	// 如果有session_window信息
	if account.SessionWindowEnd != nil {
		remaining := int(time.Until(*account.SessionWindowEnd).Seconds())
		if remaining < 0 {
			remaining = 0
		}

		// 优先使用响应头中存储的真实 utilization 值（0-1 小数，转为 0-100 百分比）
		var utilization float64
		var found bool
		if stored, ok := account.Extra["session_window_utilization"]; ok {
			switch v := stored.(type) {
			case float64:
				utilization = v * 100
				found = true
			case json.Number:
				if f, err := v.Float64(); err == nil {
					utilization = f * 100
					found = true
				}
			}
		}

		// 如果没有存储的 utilization，回退到状态估算
		if !found {
			switch account.SessionWindowStatus {
			case "rejected":
				utilization = 100.0
			case "allowed_warning":
				utilization = 80.0
			}
		}

		info.FiveHour = &UsageProgress{
			Utilization:      utilization,
			ResetsAt:         account.SessionWindowEnd,
			RemainingSeconds: remaining,
		}

		// 窗口已过期（resetAt 在 now 之前）→ 额度已重置，归零；
		// 与 Codex 分支 buildCodexUsageProgressFromExtra 保持一致，避免
		// UI 在 active poll 没回写 SessionWindowEnd 时渲染矛盾状态。
		if info.FiveHour.ResetsAt != nil && !time.Now().Before(*info.FiveHour.ResetsAt) {
			info.FiveHour.Utilization = 0
			info.FiveHour.ResetsAt = nil
			info.FiveHour.RemainingSeconds = 0
		}
	} else {
		// 没有窗口信息，返回空数据
		info.FiveHour = &UsageProgress{
			Utilization:      0,
			RemainingSeconds: 0,
		}
	}

	return info
}

func buildGeminiUsageProgress(used, limit int64, resetAt time.Time, tokens int64, cost float64, now time.Time) *UsageProgress {
	// limit <= 0 means "no local quota window" (unknown or unlimited).
	if limit <= 0 {
		return nil
	}
	utilization := (float64(used) / float64(limit)) * 100
	remainingSeconds := int(resetAt.Sub(now).Seconds())
	if remainingSeconds < 0 {
		remainingSeconds = 0
	}
	resetCopy := resetAt
	return &UsageProgress{
		Utilization:      utilization,
		ResetsAt:         &resetCopy,
		RemainingSeconds: remainingSeconds,
		UsedRequests:     used,
		LimitRequests:    limit,
		WindowStats: &WindowStats{
			Requests: used,
			Tokens:   tokens,
			Cost:     cost,
		},
	}
}

// GetAccountWindowStats 获取账号在指定时间窗口内的使用统计
// 用于账号列表页面显示当前窗口费用
func (s *AccountUsageService) GetAccountWindowStats(ctx context.Context, accountID int64, startTime time.Time) (*usagestats.AccountStats, error) {
	return s.usageLogRepo.GetAccountWindowStats(ctx, accountID, startTime)
}
