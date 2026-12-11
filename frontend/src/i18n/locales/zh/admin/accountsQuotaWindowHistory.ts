// admin.accounts.quotaWindowHistory.* —— 账号 5h / 7d 周期明细页（/admin/quota-windows?account=<id>）
export default {
  title: '周期明细',
  description: '追踪该账号每一期上游 5 小时 / 7 天窗口的峰值利用率、请求数、Token 与按模型用量，跨期对比判断额度是否缩水。',
  entry: '周期明细',
  back: '返回账号管理',
  refresh: '刷新',
  refreshing: '刷新中…',
  loading: '正在加载周期历史…',
  loadError: '周期历史加载失败',
  retry: '重试',
  toolbar: {
    account: '账号',
    window: '窗口',
    window5h: '5 小时',
    window7d: '7 天',
    windowHint: '部分账号没有 5 小时限额，仅有 7 天限额',
    windowUnavailable: '该账号没有此窗口的限额',
    accountPlaceholder: '选择账号',
    accountSearch: '搜索账号名称',
    accountsLoadFailed: '账号列表加载失败，仅可查看当前账号。'
  },
  noAccounts: {
    title: '暂无可查看的账号',
    description: '周期明细目前覆盖 OpenAI OAuth 账号，添加账号并产生用量后即可在这里查看。'
  },
  unsupported: {
    title: '“{name}” 没有上游 5h / 7d 窗口',
    description: '账号类型 {type} 暂不追踪。周期明细目前仅支持 OpenAI OAuth 与 Anthropic OAuth / Setup Token 账号。'
  },
  empty: {
    title: '暂无周期记录',
    description: '上游返回该窗口利用率后才会开始记录。可先发起请求或在账号页刷新用量列，稍后再来查看。'
  },
  trend: {
    title: '跨期对比趋势',
    formula: '满额折算 = 当期 Token ÷ (峰值利用率 ÷ 100)，峰值不低于 {min}% 才估算。折算线下滑说明同样 100% 额度换到的 Token 变少。带 * 的为进行中周期。',
    latestFull: '最新封存期',
    baseline: '此前 {count} 期中位数',
    shrinking: '疑似缩水',
    stable: '处于正常波动',
    insufficient: '至少需要两期带折算值的已封存周期才能对比。',
    fullTokens: '满额折算 Token',
    actualTokens: '实际 Token',
    requests: '请求数',
    peak: '峰值利用率'
  },
  periods: {
    title: '周期记录',
    count: '共 {count} 期',
    active: '进行中',
    settled: '已封存',
    pauseTriggered: '触发暂停',
    peak: '峰值利用率',
    last: '最新',
    requests: '请求数',
    tokens: '总 Token',
    fullTokens: '满额折算',
    notEstimated: '峰值过低',
    costSummary: '账号成本 {cost}，用户计费 {userCost}',
    fullCost: '满额折算成本 {cost}',
    viewUsage: '查看使用记录'
  },
  models: {
    empty: '该周期暂无用量。',
    model: '模型',
    upstreamModel: '上游',
    requests: '请求次数',
    share: '占比',
    input: '输入',
    output: '输出',
    cacheRead: '缓存读',
    cacheWrite: '缓存写',
    total: '总 Token',
    cost: '费用',
    userCost: '用户'
  }
}
