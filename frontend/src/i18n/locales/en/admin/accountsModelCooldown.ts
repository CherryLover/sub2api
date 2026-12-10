// admin.accounts.modelCooldown.* —— model-scoped cooldown (429 / 502 / 529 cool down one account × model only)
export default {
  notice: {
    recovered: 'Recovered',
    wait: 'wait {seconds}s',
    waitDefault: 'default cooldown {seconds}s',
    waitDefaultUnknown: 'default cooldown',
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
    default: 'default cooldown',
    unknown: 'unknown source'
  },
  filterLabel: 'Model cooldown',
  clearAction: 'Clear cooldowns & temp pauses',
  clearConfirmTitle: 'Clear cooldowns & temp pauses',
  clearConfirm:
    'This clears for account "{name}": every model cooldown (429 / 502 / 529), the temporary-unschedulable state (including temp pauses triggered by rules such as 401 invalid credentials), Antigravity quota-scope limits, and resets the OpenAI 403 counter. Error status, manual unschedulable and quota auto-pause are not affected. Continue?',
  clearConfirmButton: 'Clear',
  clearSuccess: 'Cooldowns and temp pauses cleared',
  clearFailed: 'Failed to clear cooldowns and temp pauses'
}
