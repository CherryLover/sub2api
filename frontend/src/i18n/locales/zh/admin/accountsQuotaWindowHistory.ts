// admin.accounts.quotaWindowHistory.* —— 周期明细页（/admin/quota-windows）：按账号 ?account=<id> / 按模型汇总 ?view=models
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
  },
  views: {
    label: '视图',
    accounts: '按账号',
    models: '按模型汇总'
  },
  modelSummary: {
    title: '按模型汇总上游错误',
    description: '一模型一行，展开可看到这个模型在哪些账号上出错（429 / 5xx 等）以及当前是否在冷却。只统计已落到账号的上游错误；调度阶段「无可用账号」单独计数。',
    range: '时间范围',
    range1h: '1 小时',
    range6h: '6 小时',
    range24h: '24 小时',
    range7d: '7 天',
    platform: '平台',
    allPlatforms: '全部平台',
    loading: '正在汇总各模型的上游错误…',
    loadError: '模型错误汇总加载失败',
    truncated: '数据量过大，结果已截断，仅显示错误最多的组合。可缩短时间范围或按平台筛选。',
    empty: {
      title: '该时间范围内没有上游错误',
      description: '可以切换更长的时间范围，或换一个平台再看看。'
    },
    count: '共 {count} 个模型',
    columns: {
      model: '模型',
      total: '错误总数',
      accounts: '账号数',
      count429: '429',
      count5xx: '5xx',
      countOther: '其他',
      noAccount: '无可用账号',
      lastAt: '最近发生'
    },
    expand: '展开账号明细',
    collapse: '收起账号明细',
    noAccountOnly: '只有调度阶段的「无可用账号」，没有落到具体账号的错误。',
    noAccountHint: '调度时没有可用账号（未落到任何账号），不计入错误总数',
    accounts: {
      account: '账号',
      platform: '平台',
      statusCodes: '状态码',
      lastAt: '最近时间',
      lastError: '最近错误',
      cooldown: '冷却状态',
      deleted: '已删除账号 #{id}',
      viewAccount: '查看该账号的周期明细',
      cooling: '冷却中 · 剩 {time}',
      notCooling: '未冷却'
    }
  }
}
