// 使用记录 → 错误请求行内展开：统一归因区 / 分组选号全貌 / 尝试路径。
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
    // client_error
    invalid_request: '请求参数不合法',
    unauthorized: '客户端未认证（401）',
    payment_required: '余额不足（402）',
    forbidden: '客户端无权限（403）',
    not_found: '资源不存在（404）',
    request_too_large: '请求体过大（413）',
    client_rate_limit: '客户端被限流（429）',
    // gateway_no_account
    no_available_account: '没有可用账号',
    quota_auto_pause_5h: '5h 额度快用完，账号自动暂停',
    quota_auto_pause_7d: '7d 额度快用完，账号自动暂停',
    // upstream_rate_limit
    upstream_429: '上游返回 429',
    upstream_overloaded: '上游过载',
    upstream_quota: '上游额度不足',
    concurrency_full: '并发已满',
    // upstream_error
    upstream_timeout: '上游超时',
    upstream_network: '上游网络错误',
    upstream_auth: '上游凭证失效或无权限（401/403）',
    upstream_payment_required: '上游余额或计费问题（402）',
    upstream_not_found: '上游模型或接口不存在（404）',
    upstream_4xx: '其余上游 4xx',
    upstream_5xx: '上游返回 5xx',
    upstream_error: '上游错误',
    // internal
    internal_error: '网关内部错误'
  },
  detail: {
    loading: '正在加载完整详情（分组账号明细 / 原始响应）…',
    failed: '详情加载失败，当前显示的是列表摘要',
    retry: '重试'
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
    title: '分组账号',
    account: '账号 / 平台',
    status: '状态正常',
    quotaLimited: '有额度限制',
    quotaOk: '额度充足',
    model: '支持该模型',
    cooldown: '模型冷却',
    slot: '空位',
    stage: '阶段 / 原因',
    coolingCount: '冷却中 {n}',
    waiting: '网关排队 {n}',
    queued: '排队 {n}',
    checksInferred: '旧记录没有逐项检查，✓ / ✗ 按选号阶段与原因推断，— 表示未知',
    onlyProblems: '只看问题账号（{n}）',
    showAll: '显示全部 {n} 个',
    fromCandidates: '旧数据只记录了候选池，未进池的账号不可见',
    partial: '本条为部分快照，健康账号已省略（同一分组 30 秒内仅保存一份完整快照）',
    partialEmpty: '健康账号已省略'
  },
  checks: {
    status: { yes: '账号状态正常（status={detail}）', no: '账号状态异常或不可调度（status={detail}）', unknown: '旧记录未记录账号状态' },
    quotaLimited: { yes: '配置了额度窗口 / 自动暂停阈值', no: '未配置额度限制', unknown: '旧记录未记录额度配置' },
    quotaOk: { yes: '未超过任何额度阈值', no: '已超过额度阈值，自动暂停', unknown: '旧记录未记录额度情况' },
    model: { yes: '支持模型 {detail}', no: '不支持模型 {detail}', unknown: '旧记录未记录模型支持情况' },
    cooldown: { yes: '模型 {detail} 未在冷却', no: '模型 {detail} 正在冷却', unknown: '旧记录未记录模型冷却' },
    slot: { yes: '有空闲并发', no: '并发已满', unknown: '旧记录未记录并发' }
  },
  cooldown: {
    remaining: '剩 {time}',
    expired: '冷却已结束',
    wait: '等待 {n}s',
    status: '上游 {code}',
    overloaded: '上游 {code} 过载'
  },
  waitSource: {
    header: '响应头 {name}',
    body: '响应体 {name}',
    default: '上游未给等待时间，按默认冷却',
    defaultFor: '上游未给等待时间，默认冷却 {n}s'
  },
  headers: {
    title: '上游响应头（{n}）',
    show: '响应头（{n}）',
    hide: '收起',
    copy: '复制',
    copied: '响应头已复制'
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
  attempts: {
    title: '尝试路径',
    attempt: '#',
    account: '账号',
    status: '上游状态',
    kind: '错误类型',
    message: '上游消息',
    wait: '等待（来源）',
    cooldown: '模型冷却',
    next: '下一步',
    duration: '耗时',
    headers: '响应头',
    final: '最终结局',
    finalStatus: '返回客户端 {status}'
  }
}
