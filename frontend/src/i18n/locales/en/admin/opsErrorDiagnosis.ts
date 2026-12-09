// Usage records → error requests inline expansion: attribution card / group routing overview / attempt timeline.
// Mounted under admin.ops.errorDiagnosis (imported by ops.ts); reason codes reuse admin.routing.*.
export default {
  attributionTitle: 'Error attribution',
  derivedHint: 'No attribution from backend, inferred from legacy fields',
  clientStatus: 'Client',
  upstreamStatus: 'Upstream',
  rule: 'Matched rule',
  requestId: 'Request ID',
  categories: {
    upstream_rate_limit: 'Upstream rate limited',
    upstream_error: 'Upstream failure',
    gateway_no_account: 'Gateway routing failed',
    client_error: 'Client request error',
    internal: 'Internal error'
  },
  rules: {
    // client_error
    invalid_request: 'Invalid request',
    unauthorized: 'Client unauthorized (401)',
    payment_required: 'Payment required (402)',
    forbidden: 'Client forbidden (403)',
    not_found: 'Not found (404)',
    request_too_large: 'Request too large (413)',
    client_rate_limit: 'Client rate limited (429)',
    // gateway_no_account
    no_available_account: 'No available account',
    quota_auto_pause_5h: 'Account auto-paused near 5h quota',
    quota_auto_pause_7d: 'Account auto-paused near 7d quota',
    // upstream_rate_limit
    upstream_429: 'Upstream returned 429',
    upstream_overloaded: 'Upstream overloaded',
    upstream_quota: 'Upstream quota exhausted',
    concurrency_full: 'Concurrency full',
    // upstream_error
    upstream_timeout: 'Upstream timed out',
    upstream_network: 'Upstream network error',
    upstream_auth: 'Upstream credential invalid or forbidden (401/403)',
    upstream_payment_required: 'Upstream balance or billing issue (402)',
    upstream_not_found: 'Upstream model or endpoint not found (404)',
    upstream_4xx: 'Other upstream 4xx',
    upstream_5xx: 'Upstream returned 5xx',
    upstream_error: 'Upstream error',
    // internal
    internal_error: 'Gateway internal error'
  },
  detail: {
    loading: 'Loading full details (group accounts / raw response)…',
    failed: 'Failed to load details; showing the list summary',
    retry: 'Retry'
  },
  raw: {
    title: 'Raw response',
    copy: 'Copy',
    copied: 'Raw response copied',
    expand: 'Expand all',
    collapse: 'Collapse',
    empty: 'No raw response'
  },
  funnel: {
    title: 'Group routing overview',
    total: '{n} accounts in group',
    inPool: 'In pool {n}',
    eligible: 'Eligible {n}',
    tried: 'Tried {n}'
  },
  stages: {
    not_in_pool: 'Not in pool',
    rejected: 'Rejected',
    eligible: 'Eligible',
    tried: 'Tried, failed',
    chosen: 'Served'
  },
  accounts: {
    title: 'Group accounts',
    account: 'Account',
    platform: 'Platform',
    stage: 'Stage',
    reason: 'Why not eligible',
    recover: 'Recovers',
    load: 'Load',
    attempts: 'Attempts',
    onlyProblems: 'Problem accounts only ({n})',
    showAll: 'Show all {n}',
    fromCandidates: 'Legacy record only has the candidate pool; accounts outside it are not shown',
    partial: 'Partial snapshot: healthy accounts omitted (one full snapshot per group every 30 seconds)',
    partialEmpty: 'Healthy accounts omitted'
  },
  recover: {
    passed: 'Recovery time passed',
    inMinutes: 'in {n} min',
    inHours: 'in ~{n} h',
    inDays: 'in ~{n} d'
  },
  errorKinds: {
    rate_limit: 'Rate limit',
    upstream_error: 'Upstream error',
    network: 'Network error',
    timeout: 'Timeout'
  },
  timeline: {
    title: 'Attempt timeline',
    final: 'Final outcome',
    finalStatus: 'Returned {status} to client'
  }
}
