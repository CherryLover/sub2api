// admin.accounts.modelCooldown.* —— model-scoped cooldown (429 / 502 / 529 cool down one account × model only)
export default {
  notice: {
    recovered: 'Recovered',
    remaining: '{time} left',
    more: '+{n} more model(s)'
  },
  panel: {
    title: 'Throttling',
    subtitle: 'Latest upstream 429 rate limit / 502 overload per model in the last 24h; cooling ones are highlighted and resume automatically.',
    count: '{count} model(s) · {active} cooling',
    empty: 'No model hit an upstream rate limit or overload in the last 24h.',
    loadFailed: 'Failed to load the account; throttling status unavailable.',
    expand: 'Show {count}',
    collapse: 'Collapse',
    reason: 'Upstream error',
    wait: 'Cooldown',
    when: 'When',
    state: 'State'
  },
  // Cooldown wording (utils/cooldownText.ts): upstream error · upstream suggestion · applied cooldown
  text: {
    rateLimit: 'Upstream {code} rate limited',
    overload: 'Upstream {code} overloaded',
    status: 'Upstream {code}',
    appliedUpstream: 'cooling {n}s as upstream asked',
    suggested: 'upstream suggested {n}s',
    suggestedIgnored: 'upstream suggested {n}s (not applied)',
    actual: 'actual cooldown {n}s',
    defaultFor: 'default cooldown {n}s',
    defaultUnknown: 'default cooldown',
    cooldownFor: 'cooldown {n}s',
    ago: '{time} ago'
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
