/* ==========================================================================
 * 冷却时间的唯一实现：解析 / 剩余 / 秒级倒计时
 * --------------------------------------------------------------------------
 * 账号页（modelCooldown）与错误诊断（errorDiagnosisChecks）共用。
 * 冷却常只有几秒，分钟级的 format.ts#formatCountdown 会显示成 0m，故另立此处。
 * ========================================================================== */

/** ISO 时间 → 毫秒；无效返回 NaN（与任何数比较均为 false，天然“不在未来”） */
export function parseMs(value: string | null | undefined): number {
  const ts = Date.parse(value ?? '')
  return Number.isFinite(ts) ? ts : Number.NaN
}

/** 剩余毫秒；时间无效返回 null，已过返回 ≤0 */
export function remainingMs(iso: string | null | undefined, now: number): number | null {
  const ts = parseMs(iso)
  return Number.isFinite(ts) ? ts - now : null
}

const pad = (n: number) => String(n).padStart(2, '0')

/** 秒级倒计时：1d 2h / 1h 02m / 4m 05s / 12s；≤0 或无效 → 0s */
export function formatRemaining(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '0s'
  const total = Math.ceil(ms / 1000)
  const d = Math.floor(total / 86400)
  const h = Math.floor((total % 86400) / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  if (d > 0) return `${d}d ${h}h`
  if (h > 0) return `${h}h ${pad(m)}m`
  return m > 0 ? `${m}m ${pad(s)}s` : `${s}s`
}
