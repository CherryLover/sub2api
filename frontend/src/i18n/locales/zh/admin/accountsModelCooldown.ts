// admin.accounts.modelCooldown.* —— 模型级冷却（429 / 502 / 529 只冷却 账号 × 模型）
export default {
  notice: {
    recovered: '已恢复',
    wait: '等待 {seconds}s',
    waitDefault: '默认冷却 {seconds}s',
    waitDefaultUnknown: '默认冷却',
    waitUnknown: '等待未知',
    until: '冷却至 {time}',
    remaining: '剩 {time}',
    blockedModels: '不可调度'
  },
  panel: {
    title: '限流情况',
    subtitle: '当前处于冷却中的模型；冷却到期后自动恢复调度。',
    count: '{count} 个模型冷却中',
    empty: '当前没有模型处于冷却。',
    loadFailed: '账号信息加载失败，无法显示限流情况。',
    expand: '展开 {count} 条',
    collapse: '收起',
    reason: '原因',
    waitSource: '等待来源',
    remaining: '剩余'
  },
  source: {
    default: '默认冷却',
    unknown: '未知来源'
  },
  filterLabel: '模型冷却中',
  clearAction: '清除冷却与临时停调',
  clearConfirmTitle: '清除冷却与临时停调',
  clearConfirm:
    '将清除账号「{name}」的：全部模型冷却（429 / 502 / 529）、临时不可调度（包括 401 凭证失效等规则触发的临时停调）、Antigravity 配额作用域限流，并重置 OpenAI 403 计数。账号错误状态、手动停调度与额度暂停不受影响。确定继续？',
  clearConfirmButton: '确认清除',
  clearSuccess: '已清除冷却与临时停调',
  clearFailed: '清除冷却与临时停调失败'
}
