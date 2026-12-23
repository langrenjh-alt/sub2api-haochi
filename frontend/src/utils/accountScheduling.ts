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
  const row = { ...previous, ...updated }
  if (previous.schedulable || !updated.schedulable) return row

  // A confirmed resume clears the hold on the retained tracks, not their test history.
  if (!updated.fingerprint_tracks && previous.fingerprint_tracks?.some(track => track.held)) {
    row.fingerprint_tracks = previous.fingerprint_tracks.map(track => track.held ? { ...track, held: false } : track)
  }
  if (!updated.rate_limit_monitor_states && previous.rate_limit_monitor_states) {
    const now = Date.now()
    row.rate_limit_monitor_states = previous.rate_limit_monitor_states.map(state =>
      state.permanent || (state.paused_until && Date.parse(state.paused_until) > now)
        ? { ...state, permanent: false, paused_until: null }
        : state
    )
  }
  if (updated.rate_limit_monitor_until === undefined) row.rate_limit_monitor_until = null
  if (updated.rate_limit_monitor_permanent === undefined) row.rate_limit_monitor_permanent = false
  return row
}
