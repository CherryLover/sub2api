package service

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/util/logredact"
)

// opsModelErrorMessageMaxRunes 是账号明细里「最近一次上游错误摘要」的长度上限。
const opsModelErrorMessageMaxRunes = 200

// ============================================================================
// 原始聚合行 → 一模型一行
// ----------------------------------------------------------------------------
// 仓储给的是 (模型, 账号, 状态码) 粒度的计数，这里折叠两层：
//   模型行   = 所有账号计数之和 + 无可用账号计数
//   账号明细 = 该账号在该模型下各状态码计数
// ============================================================================

type opsModelAccountKey struct {
	model     string
	accountID int64
}

type opsModelErrorBuilder struct {
	models   map[string]*OpsModelErrorItem
	accounts map[opsModelAccountKey]*OpsModelErrorAccount
}

// buildOpsModelErrorItems 把原始行折叠成按错误总数倒序的模型列表。
func buildOpsModelErrorItems(rows *OpsModelErrorRows) []*OpsModelErrorItem {
	b := &opsModelErrorBuilder{
		models:   make(map[string]*OpsModelErrorItem),
		accounts: make(map[opsModelAccountKey]*OpsModelErrorAccount),
	}
	for _, r := range rows.Statuses {
		b.addStatus(r)
	}
	for _, r := range rows.Lasts {
		b.addLast(r)
	}
	for _, r := range rows.NoAccount {
		b.addNoAccount(r)
	}
	return b.items()
}

func (b *opsModelErrorBuilder) model(name string) *OpsModelErrorItem {
	item := b.models[name]
	if item == nil {
		item = &OpsModelErrorItem{Model: name, Accounts: []*OpsModelErrorAccount{}}
		b.models[name] = item
	}
	return item
}

func (b *opsModelErrorBuilder) account(item *OpsModelErrorItem, accountID int64) *OpsModelErrorAccount {
	key := opsModelAccountKey{model: item.Model, accountID: accountID}
	acc := b.accounts[key]
	if acc == nil {
		acc = &OpsModelErrorAccount{AccountID: accountID, StatusCounts: map[int]int64{}}
		b.accounts[key] = acc
		item.Accounts = append(item.Accounts, acc)
	}
	return acc
}

func (b *opsModelErrorBuilder) addStatus(r OpsModelErrorStatusRow) {
	item := b.model(r.Model)
	acc := b.account(item, r.AccountID)
	acc.StatusCounts[r.StatusCode] += r.Count
	acc.Total += r.Count
	if r.LastAt.After(acc.LastAt) {
		acc.LastAt = r.LastAt.UTC()
	}
	item.Total += r.Count
	*opsModelStatusBucket(item, r.StatusCode) += r.Count
	item.LastAt = laterOpsTime(item.LastAt, r.LastAt)
}

// addLast 只给已有计数的账号挂摘要：两条语句之间落进的新行宁可不显示，也不凭空造账号。
func (b *opsModelErrorBuilder) addLast(r OpsModelErrorLastRow) {
	acc := b.accounts[opsModelAccountKey{model: r.Model, accountID: r.AccountID}]
	if acc != nil {
		acc.LastMessage = sanitizeOpsModelErrorMessage(r.Message)
	}
}

func (b *opsModelErrorBuilder) addNoAccount(r OpsModelNoAccountRow) {
	item := b.model(r.Model)
	item.NoAccountCount += r.Count
	item.LastAt = laterOpsTime(item.LastAt, r.LastAt)
}

func (b *opsModelErrorBuilder) items() []*OpsModelErrorItem {
	out := make([]*OpsModelErrorItem, 0, len(b.models))
	for _, item := range b.models {
		item.AccountCount = len(item.Accounts)
		sort.SliceStable(item.Accounts, func(i, j int) bool {
			if item.Accounts[i].Total != item.Accounts[j].Total {
				return item.Accounts[i].Total > item.Accounts[j].Total
			}
			return item.Accounts[i].AccountID < item.Accounts[j].AccountID
		})
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool { return opsModelErrorItemLess(out[i], out[j]) })
	return out
}

// opsModelErrorItemLess：错误总数倒序 → 无可用账号倒序 → 模型名正序（保证稳定）。
func opsModelErrorItemLess(a, b *OpsModelErrorItem) bool {
	if a.Total != b.Total {
		return a.Total > b.Total
	}
	if a.NoAccountCount != b.NoAccountCount {
		return a.NoAccountCount > b.NoAccountCount
	}
	return a.Model < b.Model
}

// opsModelStatusBucket 把状态码分到 429 / 5xx / 其他 三档之一。
func opsModelStatusBucket(item *OpsModelErrorItem, code int) *int64 {
	switch {
	case code == http.StatusTooManyRequests:
		return &item.Count429
	case code >= 500:
		return &item.Count5xx
	default:
		return &item.CountOther
	}
}

func laterOpsTime(cur *time.Time, t time.Time) *time.Time {
	if t.IsZero() || (cur != nil && !t.After(*cur)) {
		return cur
	}
	v := t.UTC()
	return &v
}

// sanitizeOpsModelErrorMessage：先脱敏再截断（反过来可能把密钥截成半截漏过正则），
// 折叠空白成单行，最后截到 200 字。
func sanitizeOpsModelErrorMessage(raw string) string {
	msg := redactOpsAttemptText(logredact.RedactText(raw))
	msg = strings.Join(strings.Fields(msg), " ")
	runes := []rune(msg)
	if len(runes) <= opsModelErrorMessageMaxRunes {
		return msg
	}
	return string(runes[:opsModelErrorMessageMaxRunes])
}

// ============================================================================
// 账号信息与当前冷却
// ----------------------------------------------------------------------------
// 账号名 / 平台 / extra.model_rate_limits 一次 GetByIDs 取回。
// 取账号失败只降级（缺名字、缺冷却），不让整张错误汇总表跟着挂掉。
// ============================================================================

func (s *OpsService) enrichOpsModelErrorAccounts(ctx context.Context, models []*OpsModelErrorItem, now time.Time) {
	ids := collectOpsModelErrorAccountIDs(models)
	if s.accountRepo == nil || len(ids) == 0 {
		return
	}
	accounts, err := s.accountRepo.GetByIDs(ctx, ids)
	if err != nil {
		slog.Warn("ops_model_error_summary_accounts_failed", "count", len(ids), "error", err)
		return
	}
	byID := make(map[int64]*Account, len(accounts))
	for _, a := range accounts {
		if a != nil {
			byID[a.ID] = a
		}
	}
	for _, item := range models {
		for _, acc := range item.Accounts {
			applyOpsModelErrorAccount(ctx, acc, byID[acc.AccountID], item.Model, now)
		}
	}
}

func collectOpsModelErrorAccountIDs(models []*OpsModelErrorItem) []int64 {
	seen := make(map[int64]struct{})
	ids := make([]int64, 0)
	for _, item := range models {
		for _, acc := range item.Accounts {
			if _, dup := seen[acc.AccountID]; !dup {
				seen[acc.AccountID] = struct{}{}
				ids = append(ids, acc.AccountID)
			}
		}
	}
	return ids
}

// applyOpsModelErrorAccount 填账号名、平台与该模型的冷却；账号已删除时保持空值。
func applyOpsModelErrorAccount(ctx context.Context, acc *OpsModelErrorAccount, a *Account, model string, now time.Time) {
	if a == nil {
		return
	}
	acc.AccountName = a.Name
	acc.Platform = a.Platform
	if until := modelCooldownUntil(ctx, a, model, now); until != nil {
		acc.CoolingDown = true
		acc.CooldownUntil = until
	}
}

// modelCooldownUntil 返回该账号上该模型仍在生效的冷却截止时间（取所有相关 scope 的最晚值）。
// scope 推导与调度器完全一致（modelRateLimitKeysForRequest），所以「这里显示冷却中」
// 等价于「调度器此刻不会把该模型派给这个账号」。
func modelCooldownUntil(ctx context.Context, a *Account, model string, now time.Time) *time.Time {
	var latest *time.Time
	for _, key := range a.modelRateLimitKeysForRequest(ctx, model) {
		resetAt := a.modelRateLimitResetAt(key)
		if resetAt != nil && resetAt.After(now) && (latest == nil || resetAt.After(*latest)) {
			latest = resetAt
		}
	}
	if latest == nil {
		return nil
	}
	v := latest.UTC()
	return &v
}
