// admin.accounts.modelCooldown.* —— 模型级冷却（429 / 502 / 529 只冷却 账号 × 模型）
export default {
  notice: {
    recovered: '已恢复',
    remaining: '剩 {time}',
    more: '+{n} 个模型',
    open: '{n} 个模型冷却中，查看限流情况'
  },
  panel: {
    title: '限流情况',
    subtitle: '近 24 小时各模型最近一次上游 429 限流 / 502 过载；冷却中的高亮，到期后自动恢复调度。',
    count: '{count} 个模型 · {active} 个冷却中',
    empty: '近 24 小时没有模型触发上游限流或过载。',
    loadFailed: '账号信息加载失败，无法显示限流情况。',
    columns: {
      model: '模型',
      statusCode: '状态码',
      upstreamError: '上游错误',
      suggested: '上游建议等待',
      actual: '实际冷却',
      triggeredAt: '触发时间',
      resetAt: '恢复时间',
      state: '状态'
    },
    noSuggestion: '上游未给出',
    notApplied: '{n}s（未采用）',
    defaultCooldown: '默认冷却',
    defaultSeconds: '默认 {n}s',
    cooling: '冷却中 · 剩 {time}',
    recovered: '已恢复'
  },
  // 冷却文案（utils/cooldownText.ts）：上游错误 · 上游建议 · 实际冷却
  text: {
    rateLimit: '上游 {code} 限流',
    overload: '上游 {code} 过载',
    status: '上游 {code}',
    appliedUpstream: '按上游 {n}s 冷却',
    suggested: '上游建议 {n}s',
    suggestedIgnored: '上游建议 {n}s（未采用）',
    actual: '实际冷却 {n}s',
    defaultFor: '默认冷却 {n}s',
    defaultUnknown: '默认冷却',
    cooldownFor: '冷却 {n}s',
    ago: '{time}前'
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
