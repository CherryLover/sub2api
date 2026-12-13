// admin.accounts.quotaWindowHistory.* —— 周期明细页（/admin/quota-windows）：按账号 ?account=<id> / 按模型汇总 ?view=models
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
  },
  views: {
    label: 'View',
    accounts: 'By account',
    models: 'By model'
  },
  modelSummary: {
    title: 'Upstream errors by model',
    description: 'One row per model. Expand a row to see which accounts failed for that model (429 / 5xx etc.) and whether they are cooling down. Only upstream errors attributed to an account are counted; routing-stage "no available account" errors are counted separately.',
    range: 'Time range',
    range1h: '1 hour',
    range6h: '6 hours',
    range24h: '24 hours',
    range7d: '7 days',
    platform: 'Platform',
    allPlatforms: 'All platforms',
    loading: 'Aggregating upstream errors by model…',
    loadError: 'Failed to load the model error summary',
    truncated: 'Too much data: results were truncated to the noisiest combinations. Narrow the time range or filter by platform.',
    empty: {
      title: 'No upstream errors in this time range',
      description: 'Try a longer time range or a different platform.'
    },
    count: '{count} models',
    columns: {
      model: 'Model',
      total: 'Errors',
      accounts: 'Accounts',
      count429: '429',
      count5xx: '5xx',
      countOther: 'Other',
      noAccount: 'No account',
      lastAt: 'Last seen'
    },
    expand: 'Show account details',
    collapse: 'Hide account details',
    noAccountOnly: 'Only routing-stage "no available account" errors; none reached a specific account.',
    noAccountHint: 'No schedulable account at routing time (not attributed to any account); excluded from the error total',
    accounts: {
      account: 'Account',
      platform: 'Platform',
      statusCodes: 'Status codes',
      lastAt: 'Last seen',
      lastError: 'Last error',
      cooldown: 'Cooldown',
      deleted: 'Deleted account #{id}',
      viewAccount: 'Open quota windows of this account',
      cooling: 'Cooling · {time} left',
      notCooling: 'Not cooling'
    }
  }
}
