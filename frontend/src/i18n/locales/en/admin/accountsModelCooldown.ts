// admin.accounts.modelCooldown.* —— model-scoped cooldown (429 / 502 / 529 cool down one account × model only)
export default {
  notice: {
    recovered: 'Recovered',
    wait: 'wait {seconds}s',
    waitDefault: 'default {seconds}s',
    waitUnknown: 'wait unknown',
    until: 'cooling until {time}',
    remaining: '{time} left',
    blockedModels: 'Not schedulable'
  },
  panel: {
    title: 'Throttling',
    subtitle: 'Models currently cooling down; scheduling resumes automatically when the cooldown ends.',
    count: '{count} model(s) cooling down',
    empty: 'No model is cooling down right now.',
    loadFailed: 'Failed to load the account; throttling status unavailable.',
    expand: 'Show {count}',
    collapse: 'Collapse',
    reason: 'Reason',
    waitSource: 'Wait source',
    remaining: 'Remaining'
  },
  source: {
    default: 'default',
    unknown: 'unknown source'
  },
  filterLabel: 'Model cooldown',
  clearAction: 'Clear model cooldown',
  clearSuccess: 'Model cooldown cleared',
  clearFailed: 'Failed to clear model cooldown'
}
