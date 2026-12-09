# 需求与开发交接文档：账号 5h/7d 周期额度追踪 & 错误请求行内详情重构

> **分支**：`wip/quota-window-history-and-error-diagnosis`（基于 `main` / `v0.1.226` 切出）  
> **当前状态**：**需求一（后端）代码与单测初版已落地（尚未经 Go 编译/单测与 Code Review）**；需求一（前端 & 支持范围文档）和需求二（前后端）尚未开始。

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
目前使用记录里的错误请求行内展开（`OpsErrorLogTable.vue` + `RoutingDiagnosisPanel.vue`）不够直观，存在两个核心问题：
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

## 二、当前分支已完成的 WIP 进度（需求 A 后端初版）

在停下交接前，已完成需求 A 后端的代码与单测初版（未跑 `go test` / `golangci-lint`，未做 Code Review）：

### 新增文件
- `backend/migrations/250_account_quota_window_history.sql`：建表 `account_quota_window_history` 与唯一约束/查询索引/活跃期部分索引。
- `backend/migrations/account_quota_window_history_migration_test.go`：迁移文件校验单测。
- `backend/internal/repository/account_quota_window_history_repo.go`：仓储层实现（`UpsertAccountQuotaWindowObservation`、`UpdateAccountQuotaWindowSnapshot`、`ListActiveQuotaWindowHistory`、`ListAccountQuotaWindowHistory`、`GetAccountWindowModelBreakdown`）。
- `backend/internal/repository/account_quota_window_history_repo_test.go`：sqlmock 单元测试。
- `backend/internal/service/account_quota_window_history.go`：平台支持判定（OpenAI OAuth + Anthropic OAuth/SetupToken）、异步水位观测、定时聚合与过期自动封存、实时合并当前期与 100% 满额折算逻辑。
- `backend/internal/service/account_quota_window_history_test.go`：服务层单元测试。
- `backend/internal/handler/admin/account_quota_window_history.go`：新增 `GET /api/v1/admin/accounts/:id/quota-window-history` 接口。
- `backend/internal/handler/admin/account_quota_window_history_test.go`：Handler 单元测试。

### 修改文件
- `backend/internal/server/routes/admin.go`：注册 `/accounts/:id/quota-window-history` 路由。
- `backend/internal/service/account_usage_service.go`：挂载水位观测钩子。
- `backend/internal/service/ratelimit_service.go`：触发自动停调阈值时标记 `pause_triggered`。
- ~~`backend/internal/service/usage_cleanup_service.go`~~：已撤回。定时同步/封存与观测落库改由独立的 `AccountQuotaWindowWorker`（`account_quota_window_worker.go`）承担，经 wire 注册启动/停止；最新结构见 `docs/ACCOUNT_QUOTA_WINDOW_HISTORY.md`。

---

## 三、接手后的建议执行顺序

1. **验证并收尾需求 A（后端 + 文档）**：
   - 在有 Go 1.26.11 环境的机器上运行：
     ```bash
     cd backend
     go build -tags embed ./...
     go test -tags=unit ./migrations/... ./internal/repository/... ./internal/service/... ./internal/handler/admin/...
     golangci-lint run
     ```
   - Review 当前 12 个后端文件（重点核对并发安全、封存缓冲窗口、无 `wire_gen.go` 冲突、`usage_logs` 索引命中）。
   - 补齐 `docs/ACCOUNT_QUOTA_WINDOW_HISTORY.md` 说明文档。
2. **实现需求 A（前端）**：
   - 账号管理页加入口 + 新建周期明细与跨期对比页面（5h/7d 切换、满额折算趋势、每期展开按模型明细 + 跳转使用记录）+ 中英文 i18n + Vitest 单测。
3. **实现需求 B（后端）**：
   - 检查 `backend/internal/service/routing_trace.go`、`backend/internal/handler/ops_error_logger.go`、`openai_gateway_scheduling.go`、`gateway_scheduling.go`：在路由失败和上游失败路径下，补齐**当前分组下全量账号**及其各自未承接原因，并统一错误响应/归因字段。
4. **实现需求 B（前端）**：
   - 重构 `frontend/src/views/admin/ops/components/OpsErrorLogTable.vue` 与 `frontend/src/components/admin/usage/RoutingDiagnosisPanel.vue`，将分组全量账号漏斗/明细表与统一响应归因区域落地，补齐中英文 i18n 与单测。
