import type { Account } from '@/types'

// The live metric and the saved stop reason use different samples but the same thresholds.
export function getStallRate(hits: number, total: number) {
  if (!Number.isSafeInteger(total) || !Number.isSafeInteger(hits) || total < 0 || hits < 0 || hits > total) {
    return null
  }
  if (total < 20) return { value: null, critical: false, warn: false }
  const rate = (hits / total) * 100
  const critical = rate > 30
  const rounded = rate.toFixed(1)
  return {
    value: critical && rounded === '30.0' ? '>30%' : rounded + '%',
    critical,
    warn: hits >= 5 && rate >= 20
  }
}

// The scheduling endpoint returns the account DTO, not every list-only monitor
// projection. Keep the visible historical tracks/status while applying its
// authoritative effective switch and manual intent.
export function mergeSchedulingUpdate(previous: Account, updated: Account): Account {
  return { ...previous, ...updated }
}
