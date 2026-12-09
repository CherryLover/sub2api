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
    upstream_429: 'Upstream returned 429',
    upstream_5xx: 'Upstream returned 5xx',
    upstream_timeout: 'Upstream timed out',
    upstream_network: 'Upstream network error',
    no_available_account: 'No available account',
    invalid_request: 'Invalid request',
    concurrency_full: 'Concurrency full'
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
    fromCandidates: 'Legacy record only has the candidate pool; accounts outside it are not shown'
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
