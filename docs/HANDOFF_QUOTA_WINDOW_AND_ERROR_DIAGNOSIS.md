# 需求与开发交接文档：账号 5h/7d 周期额度追踪 & 错误请求行内详情重构

> **分支**：需求 A / 需求 B / 安全依赖升级分别在 `wip/qwh-*`、`wip/diag-*` 开发，集成于 `wip/fixup`（基于 `main` / `v0.1.226`）  
> **当前状态**：**需求 A、需求 B 前后端均已完成实现**，单测齐全，经 GitHub Actions（CI + Security Scan）验证；前后端契约见第二节

---

## 一、我们要做什么（完整需求说明）

### 需求 A：账号 5h / 7d 周期额度历史持久化与按模型明细追踪

**背景痛点**  
开启 95% 额度自动暂停后，希望在账号管理页面能长期追踪每个账号在 **5 小时（5h）** 和 **7 天（7d）** 窗口内各个模型的请求次数与 Token 消耗。由于窗口重置后历史周期的起止时间和上游峰值利用率会被覆盖，因此需要把**每一期的窗口明细持久化到数据库**，方便跨期对比判断**上游是否暗降额度**。

**范围与要求**
1. **首批支持的账号类型**：所有带 5h / 7d 窗口的上游账号——**OpenAI OAuth**、**Anthropic OAuth / SetupToken**。
2. **文档说明**：需要整理一份面向用户/维护者的说明文档（建议 `docs/ACCOUNT_QUOTA_WINDOW_HISTORY.md`），明确说明支持的上游账号类型、暂不支持的类型、数据统计与封存口径、满额折算（100%）估算公式。
3. **数据库持久化（每期 1 条，轻量可长期留存）**：
   - 表 `account_quota_window_history`，按 `(account_id, window_type, window_end)` 唯一约束。
   - 记录周期起止时间（`window_start` / `window_end`）、峰值利用率（`peak_utilization`）、最新利用率（`last_utilization`）、是否触发过自动暂停（`pause_triggered`）、状态（`active` 进行中 / `settled` 已结束封存）。
   - 记录该期总请求数、总 Token（含输入 / 输出 / 缓读 / 缓写 4 类细分）、账号成本、用户计费，以及按模型拆分的 `model_breakdown JSONB`（模型名、上游模型、请求次数、4 类 Token / 总 Token、费用）。
4. **前端页面与入口**：
   - 在账号管理页面（如账号行操作菜单或 5h/7d 进度条旁）增加「周期明细 / 额度追踪」入口，进入专门的周期明细页面。
   - 支持顶部切换账号、切换 `5 小时` / `7 天` 窗口。
   - 展示**跨期对比趋势**（总请求数 / 总 Token / **折算满额 100% 等效 Token**，一眼看出上游是否缩水）。
   - 展示**每期周期记录列表**（当前期实时 + 历史已封存各期）；点击/展开任一期可看该期**按模型拆分明细表**（模型、请求次数、占比、入/出/缓读/缓写/总 Token、费用），并支持一键跳转到该时间段的使用记录。

---

### 需求 B：使用记录「错误请求」行内展开详情重构与响应内容统一

**背景痛点**  
改造前使用记录里的错误请求行内展开（`OpsErrorLogTable.vue` + 原 `components/admin/usage/RoutingDiagnosisPanel.vue`）不够直观，存在两个核心问题：
1. **看不到当前分组下的完整账号筛查全貌**：请求报错时往往只能看到尝试了某一个账号，看不到“当前分组下一共有哪些账号、为什么其他账号没有被请求”。
2. **响应内容展示不统一**：到底是触发了限流（429 / 配额 / 并发），还是上游本身异常（502 / 500 / 超时），或是网关选号失败（503），目前不同错误类型的展示字段和区域不一致。

**目标改造**
1. **在错误详情中完整呈现分组选号全貌**（需后端补全分组全量账号快照，前端结构化呈现）：
   - **当前分组下面一共有哪些账号**（全量清单，不只是进内存候选的子集）
   - **哪些是可以承接这个请求的**
   - **哪些是我们最后去尝试的**
   - **为什么只有一部分可以请求，每个账号不可承接的具体原因是什么**（如 `status=error`、`schedulable=false`、限流、过载、临时停调、`quota_auto_pause_5h/7d`、模型不支持、并发满等 + 预计恢复时间）
   - **最后的请求情况**（尝试顺序、各次结果、耗时、最终结局）
2. **统一响应内容与错误归因区域**：
   - 无论触发的是限流、上游服务故障、客户端错误还是网关路由失败，均在**固定位置、统一视觉结构**下展示：
     - 统一归因标签（上游限流 / 上游异常 / 网关选号失败 / 客户端请求错误）
     - 状态码（客户端状态码 & 上游状态码）
     - 标准化错误摘要（明确指出触发了什么规则或上游返回了什么）
     - 原始响应内容 / 上游错误体（统一格式展示 + 一键复制）

---

## 二、实现落点（已完成）

### 需求 A：周期额度历史

**后端**
- `backend/migrations/250_account_quota_window_history.sql`：建表 `account_quota_window_history`；唯一约束 `(account_id, window_type, window_end)` 兼作按账号倒序查询的索引（原冗余的 `idx_account_quota_window_history_lookup` 已删除），另有活跃期部分索引 `idx_account_quota_window_history_active`。
- `backend/internal/repository/account_quota_window_history_repo.go`：唯一仓储——容忍度 upsert、快照回写/封存、游标分页、`usage_logs` 聚合。
- `backend/internal/service/account_quota_window_history.go`：平台支持判定（OpenAI OAuth + Anthropic OAuth/SetupToken）与领域模型。
- `backend/internal/service/account_quota_window_observe.go`：用量刷新时的水位观测钩子（`account_usage_service.go` 挂载；`ratelimit_service.go` 触发自动停调时标记 `pause_triggered`）。
- `backend/internal/service/account_quota_window_worker.go`：`AccountQuotaWindowWorker` 独立 worker，是该表的唯一写入者，负责观测落库、定时聚合与过期封存，经 wire 注册启停。**不再挂在 `usage_cleanup_service.go` 上**（初版曾在此挂定时任务，已撤回）。
- `backend/internal/service/account_quota_window_query.go`：查询侧——合并实时当前期、100% 满额折算。
- `backend/internal/handler/admin/account_quota_window_history.go` + `routes/admin.go`：`GET /api/v1/admin/accounts/:id/quota-window-history`。

**前端**
- `frontend/src/features/quota-window-history/`：`QuotaWindowHistoryView.vue`（页面）、`quotaWindowHistory.ts`（纯函数）、`entry.ts`（入口判定）、`components/`（工具栏、趋势图、周期条目、按模型明细表、指标块）。
- 入口：`components/admin/account/AccountActionMenu.vue` + `views/admin/AccountsView.vue`；路由 `router/index.ts`；API `api/admin/accounts.ts`；类型 `types/quotaWindowHistory.ts`；i18n `locales/{zh,en}/admin/accountsQuotaWindowHistory.ts`。
- 使用说明见 `docs/ACCOUNT_QUOTA_WINDOW_HISTORY.md`。

### 需求 B：错误请求诊断

契约：`routing_diagnosis` 新增 `summary` / `group_accounts` / `attempts[].error_kind|upstream_message`；错误日志列表与详情新增读取时计算的 `attribution`。

**后端**
- `backend/internal/service/routing_group_snapshot.go`：分组全量账号快照纯函数（stage + reason + 恢复时间 + 关联尝试），`summary.eligible` = eligible+tried+chosen，`summary.tried` = tried+chosen。进池账号沿用调度原因码（`capacity_full` 改写为 `concurrency_full`），状态正常但本次未评估的为 `not_evaluated`。
- `backend/internal/service/ops_routing_group_snapshot.go`：取数并叠加到失败请求的诊断上。
- `backend/internal/service/routing_attempt_error.go`、`handler/routing_trace_hooks.go`、`routing_trace.go`、`routing_observer.go`：尝试的 `error_kind` 与上游消息。
- `backend/internal/service/ops_error_attribution.go`：归因规则表（category + rule + summary + raw_response），`ops_service.go` 在列表/详情读取时附加；列表 raw 只有上游错误消息兜底，完整响应体只在详情接口。

**前端**
- `frontend/src/components/admin/errorDiagnosis/`（`RoutingDiagnosisPanel.vue` 已从 `components/admin/usage/` 移到此处）：
  - `ErrorDiagnosisPanel.vue`：行内展开入口，先用列表行渲染，挂载后调详情接口 `getRequestErrorDetail` 取完整 raw_response 覆盖，失败则保留列表数据。
  - `ErrorAttributionCard.vue` + `RawResponseBlock.vue`：统一归因区；中文界面直接显示后端 summary，其他语言由 category + rule 本地化标题、只显示 summary 冒号后的错误正文。
  - `RoutingDiagnosisPanel.vue` + `RoutingGroupAccountsTable.vue` + `RoutingAttemptsTimeline.vue`：漏斗、分组账号明细（原因 chip 配色，`not_evaluated` / `not_selected` 中性灰且不计入问题账号）、尝试时间线。
- 纯函数：`utils/errorDiagnosis.ts`（归因解析、规则码表 `ATTRIBUTION_RULES`、summary 本地化、账号明细与漏斗回退口径与后端一致）、`utils/routingLabels.ts`（原因码文案/配色，`capacity_full` 归一为 `concurrency_full`）。
- 挂载点：`views/admin/ops/components/OpsErrorLogTable.vue`（`inline-diagnosis`，由 `views/admin/UsageView.vue` 使用）。
- i18n：`locales/{zh,en}/admin/opsErrorDiagnosis.ts`（`admin.ops.errorDiagnosis.*`）、`locales/{zh,en}/admin/routing.ts`。

### 安全依赖升级
- `backend/go.mod`、`frontend/package.json` / `pnpm-lock.yaml`（dompurify、vue-i18n 等）；`.github/audit-exceptions.yml` 移除已不需要的豁免。

## 三、后续可选事项

- 部署前确认 250 号迁移尚未在任何环境执行过（它在合入 main 前被修改过）。
- 观察生产数据中 `not_evaluated` 账号的占比；若粘性会话场景过多，可考虑在快照里补充评估信息。
