import type { Account } from '@/types'

// Live metrics use the current rule. Saved evidence uses the threshold at the time it triggered.
export function getStallRate(hits: number, total: number, threshold?: number) {
  if (!Number.isSafeInteger(total) || !Number.isSafeInteger(hits) || total < 0 || hits < 0 || hits > total) {
    return null
  }
  const rate = total ? (hits / total) * 100 : 0
  const aboveThreshold = threshold != null && hits * 100 > total * threshold
  const rounded = rate.toFixed(1)
  return {
    value: aboveThreshold && Number(rounded) === threshold ? `>${threshold}%` : rounded + '%',
    aboveThreshold,
    warn: hits >= 5 && rate >= 20
  }
}

// The scheduling endpoint returns the account DTO, not every list-only monitor
// projection. Keep the visible historical tracks/status while applying its
// authoritative effective switch and manual intent.
export function mergeSchedulingUpdate(previous: Account, updated: Account): Account {
  return { ...previous, ...updated }
}
