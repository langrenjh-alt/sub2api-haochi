import type { Account } from '@/types'

// The scheduling endpoint returns the account DTO, not every list-only monitor
// projection. Keep the visible historical tracks/status while applying its
// authoritative effective switch and manual intent.
export function mergeSchedulingUpdate(previous: Account, updated: Account): Account {
  return { ...previous, ...updated }
}
