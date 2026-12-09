// 使用记录 → 错误请求行内展开：统一归因区 / 分组选号全貌 / 尝试时间线。
// 挂在 admin.ops.errorDiagnosis 下（由 ops.ts 引入），与 admin.routing.* 的原因码文案配合使用。
export default {
  attributionTitle: '错误归因',
  derivedHint: '后端未下发归因，按旧字段推断',
  clientStatus: '客户端',
  upstreamStatus: '上游',
  rule: '命中规则',
  requestId: '请求 ID',
  categories: {
    upstream_rate_limit: '上游限流',
    upstream_error: '上游异常',
    gateway_no_account: '网关选号失败',
    client_error: '客户端请求错误',
    internal: '内部错误'
  },
  rules: {
    upstream_429: '上游返回 429',
    upstream_5xx: '上游返回 5xx',
    upstream_timeout: '上游超时',
    upstream_network: '上游网络错误',
    no_available_account: '没有可用账号',
    invalid_request: '请求参数不合法',
    concurrency_full: '并发已满'
  },
  raw: {
    title: '原始响应',
    copy: '复制',
    copied: '原始响应已复制',
    expand: '展开全部',
    collapse: '收起',
    empty: '没有原始响应内容'
  },
  funnel: {
    title: '分组选号全貌',
    total: '分组 {n} 个账号',
    inPool: '进池 {n}',
    eligible: '可承接 {n}',
    tried: '尝试 {n}'
  },
  stages: {
    not_in_pool: '未进池',
    rejected: '被拒',
    eligible: '可承接',
    tried: '尝试失败',
    chosen: '承接'
  },
  accounts: {
    title: '分组账号明细',
    account: '账号',
    platform: '平台',
    stage: '阶段',
    reason: '不可承接原因',
    recover: '预计恢复',
    load: '负载',
    attempts: '关联尝试',
    onlyProblems: '只看问题账号（{n}）',
    showAll: '显示全部 {n} 个',
    fromCandidates: '旧数据只记录了候选池，未进池的账号不可见'
  },
  recover: {
    passed: '已到恢复时间',
    inMinutes: '{n} 分钟后',
    inHours: '约 {n} 小时后',
    inDays: '约 {n} 天后'
  },
  errorKinds: {
    rate_limit: '限流',
    upstream_error: '上游错误',
    network: '网络错误',
    timeout: '超时'
  },
  timeline: {
    title: '尝试时间线',
    final: '最终结局',
    finalStatus: '返回客户端 {status}'
  }
}
