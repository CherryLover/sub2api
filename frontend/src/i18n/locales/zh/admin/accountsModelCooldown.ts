// admin.accounts.modelCooldown.* —— 模型级冷却（429 / 502 / 529 只冷却 账号 × 模型）
export default {
  notice: {
    recovered: '已恢复',
    wait: '等待 {seconds}s',
    waitDefault: '默认 {seconds}s',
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
    default: '默认值',
    unknown: '未知来源'
  },
  filterLabel: '模型冷却中',
  clearAction: '清除模型冷却',
  clearSuccess: '已清除模型冷却',
  clearFailed: '清除模型冷却失败'
}
