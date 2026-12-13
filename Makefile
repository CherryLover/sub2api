.PHONY: build build-backend build-frontend test test-backend test-frontend test-frontend-critical

# vitest 把这些条目当「文件名过滤词」用：指向已删文件的条目不会报错，只是
# 静默少跑一个文件。裁剪期间这里一度有 5 条指向已删除的测试，覆盖面无声缩水，
# 因此 test-frontend-critical 增加了存在性校验，见下方。
FRONTEND_CRITICAL_VITEST := \
	src/components/admin/account/__tests__/AccountActionMenu.position.spec.ts \
	src/components/admin/account/__tests__/AccountActionMenu.spark_shadow.spec.ts \
	src/components/admin/account/__tests__/AccountActionMenu.stateExpiry.spec.ts \
	src/views/admin/__tests__/AccountsView.runtimeBlocks.spec.ts \
	src/views/admin/__tests__/ProxiesView.credentials.spec.ts \
	src/i18n/__tests__/localeKeyCompleteness.spec.ts \
	src/api/__tests__/client.spec.ts \
	src/api/__tests__/tokenRefresh.spec.ts \
	src/api/__tests__/channelMonitorV2.spec.ts \
	src/router/__tests__/guards.spec.ts \
	src/router/__tests__/feature-access.spec.ts \
	src/__tests__/integration/navigation.spec.ts \
	src/components/user/profile/__tests__/ProfileInfoCard.spec.ts \
	src/views/admin/__tests__/SettingsView.spec.ts \
	src/views/admin/settings/__tests__/BarkNotifySettingsCard.spec.ts \
	src/views/admin/settings/__tests__/ErrorDigestSettingsCard.spec.ts \
	src/views/admin/settings/__tests__/AccountUsageAlertRulesCard.spec.ts \
	src/components/account/__tests__/QuotaLimitCard.weeklyNaturalWeek.spec.ts \
	src/views/admin/__tests__/GroupsView.columnSettings.spec.ts \
	src/views/user/__tests__/KeysView.spec.ts \
	src/components/keys/__tests__/EndpointPopover.spec.ts \
	src/views/admin/__tests__/ApiKeysView.spec.ts \
	src/components/admin/user/__tests__/UserApiKeysModal.spec.ts \
	src/components/admin/usage/__tests__/UsageTable.spec.ts \
	src/views/admin/__tests__/UsageView.spec.ts \
	src/components/account/__tests__/AccountCapacityCell.spec.ts \
	src/components/admin/account/__tests__/AccountLoadDrawer.spec.ts \
	src/views/__tests__/KeyUsageView.spec.ts \
	src/features/channel-monitor-v2/__tests__/designSystem.structure.spec.ts \
	src/features/channel-monitor-v2/__tests__/monitorFormat.spec.ts \
	src/features/channel-monitor-v2/__tests__/monitorZoom.spec.ts \
	src/features/quota-window-history/__tests__/quotaWindowHistory.spec.ts \
	src/components/admin/errorDiagnosis/__tests__/RoutingMscTables.spec.ts \
	src/utils/__tests__/errorDiagnosisChecks.spec.ts \
	src/features/quota-window-history/__tests__/QuotaWindowHistoryView.spec.ts \
	src/features/quota-window-history/__tests__/ModelErrorSummaryView.spec.ts \
	src/features/quota-window-history/__tests__/modelErrorSummary.spec.ts \
	src/router/__tests__/quotaWindowsRoute.spec.ts \
	src/components/account/__tests__/AccountCooldownNotice.spec.ts \
	src/components/account/__tests__/AccountStatusIndicator.expiry.spec.ts \
	src/utils/__tests__/modelCooldown.spec.ts \
	src/utils/__tests__/cooldownTime.spec.ts \
	src/utils/__tests__/cooldownText.spec.ts

# 一键编译前后端
build: build-backend build-frontend

# 编译后端（复用 backend/Makefile）
build-backend:
	@$(MAKE) -C backend build

# 编译前端（需要已安装依赖）
build-frontend:
	@pnpm --dir frontend run build

# 运行测试（后端 + 前端）
test: test-backend test-frontend

test-backend:
	@$(MAKE) -C backend test

test-frontend:
	@pnpm --dir frontend run lint:check
	@pnpm --dir frontend run typecheck
	@$(MAKE) test-frontend-critical

test-frontend-critical:
	@for f in $(FRONTEND_CRITICAL_VITEST); do \
		[ -f "frontend/$$f" ] || { echo "FRONTEND_CRITICAL_VITEST 指向不存在的文件: $$f"; exit 1; }; \
	done
	@pnpm --dir frontend exec vitest run $(FRONTEND_CRITICAL_VITEST)
