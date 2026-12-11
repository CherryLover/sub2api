// admin.accounts.quotaWindowHistory.* —— 账号 5h / 7d 周期明细页（/admin/quota-windows?account=<id>）
export default {
  title: 'Quota Windows',
  description:
    'Track every 5h / 7d upstream window of this account: peak utilization, requests, tokens and per-model usage, compared across periods.',
  entry: 'Quota windows',
  back: 'Back to accounts',
  refresh: 'Refresh',
  refreshing: 'Refreshing…',
  loading: 'Loading window history…',
  loadError: 'Failed to load window history',
  retry: 'Retry',
  toolbar: {
    account: 'Account',
    window: 'Window',
    window5h: '5 hours',
    window7d: '7 days',
    windowHint: 'Some accounts have no 5-hour limit, only a 7-day limit',
    windowUnavailable: 'This account has no limit for this window',
    accountPlaceholder: 'Select an account',
    accountSearch: 'Search accounts',
    accountsLoadFailed: 'Account list unavailable; only the current account is selectable.'
  },
  noAccounts: {
    title: 'No accounts to inspect',
    description:
      'Quota windows currently cover OpenAI OAuth accounts. Add one and send some traffic to see its periods here.'
  },
  unsupported: {
    title: '"{name}" has no upstream 5h / 7d windows',
    description:
      'Account type {type} is not tracked. Window history currently covers OpenAI OAuth and Anthropic OAuth / Setup Token accounts only.'
  },
  empty: {
    title: 'No window recorded yet',
    description:
      'A period is recorded once the upstream reports utilization for this window. Send a request or refresh the usage column on the accounts page, then check back.'
  },
  trend: {
    title: 'Cross-period trend',
    formula:
      'Full-quota equivalent = period tokens / (peak utilization / 100); only estimated when peak is at least {min}%. A falling line means the same 100% buys fewer tokens. * marks the live period.',
    latestFull: 'Latest settled',
    baseline: 'Median of previous {count}',
    shrinking: 'possible shrink',
    stable: 'within normal range',
    insufficient: 'At least two settled periods with estimates are needed to compare.',
    fullTokens: 'Full-quota equivalent tokens',
    actualTokens: 'Actual tokens',
    requests: 'Requests',
    peak: 'Peak utilization'
  },
  periods: {
    title: 'Periods',
    count: '{count} periods',
    active: 'Live',
    settled: 'Settled',
    pauseTriggered: 'Auto-paused',
    peak: 'Peak utilization',
    last: 'last',
    requests: 'Requests',
    tokens: 'Total tokens',
    fullTokens: '100% equivalent',
    notEstimated: 'Peak too low',
    costSummary: 'Account cost {cost}, user billed {userCost}',
    fullCost: '100% equivalent cost {cost}',
    viewUsage: 'View usage records'
  },
  models: {
    empty: 'No usage in this period.',
    model: 'Model',
    upstreamModel: 'Upstream',
    requests: 'Requests',
    share: 'Share',
    input: 'Input',
    output: 'Output',
    cacheRead: 'Cache read',
    cacheWrite: 'Cache write',
    total: 'Total',
    cost: 'Cost',
    userCost: 'user'
  }
}
