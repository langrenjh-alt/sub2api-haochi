import { describe, expect, it } from 'vitest'
import type { Account } from '@/types'
import { mergeSchedulingUpdate } from '../accountScheduling'

describe('scheduling response merge', () => {
  it('clears only active monitor pauses after resume and preserves real upstream limits', () => {
    const future = new Date(Date.now() + 60_000).toISOString()
    const timed = { group_id: 2, permanent: false, paused_until: future, count: 31 }
    const permanent = { group_id: 3, permanent: true, paused_until: null, count: 65 }
    const past = { group_id: 4, permanent: false, paused_until: '2020-01-01T00:00:00Z', count: 4 }
    const previous = {
      id: 1, schedulable: false, manual_schedulable: false, rate_limit_monitor_until: future,
      rate_limit_monitor_permanent: true, rate_limit_monitor_states: [timed, permanent, past], rate_limit_reset_at: future
    } as unknown as Account
    const updated = { id: 1, schedulable: true, manual_schedulable: true } as Account
    const result = mergeSchedulingUpdate(previous, updated)
    expect(result.rate_limit_monitor_states).toEqual([
      { ...timed, paused_until: null }, { ...permanent, permanent: false }, past
    ])
    expect(result.rate_limit_monitor_until).toBeNull()
    expect(result.rate_limit_monitor_permanent).toBe(false)
    expect(result.rate_limit_reset_at).toBe(future)
    expect(timed.paused_until).toBe(future)
    expect(permanent.permanent).toBe(true)
  })

  it('retains holds if resume is blocked and defers to any fresh server projections', () => {
    const previous = { id: 1, schedulable: false, manual_schedulable: true,
      fingerprint_tracks: [{ group_id: 2, held: true, history: [] }] } as unknown as Account
    const blocked = { id: 1, schedulable: false, manual_schedulable: true } as Account
    expect(mergeSchedulingUpdate(previous, blocked).fingerprint_tracks).toBe(previous.fingerprint_tracks)
    const refreshed = { ...blocked, schedulable: true, fingerprint_tracks: [], rate_limit_monitor_states: [] }
    expect(mergeSchedulingUpdate(previous, refreshed).fingerprint_tracks).toEqual([])
  })

  it('keeps historical monitor projections when manually closing an automatic pause', () => {
    const previous = { id: 1, schedulable: false, manual_schedulable: true,
      fingerprint_tracks: [{ group_id: 2, history: [{ status: 'fail' }] }],
      rate_limit_monitor_states: [{ paused: true }] } as unknown as Account
    const updated = { id: 1, schedulable: false, manual_schedulable: false } as Account
    const result = mergeSchedulingUpdate(previous, updated)
    expect(result.fingerprint_tracks).toBe(previous.fingerprint_tracks)
    expect(result.rate_limit_monitor_states).toBe(previous.rate_limit_monitor_states)
    expect(result.manual_schedulable).toBe(false)
    expect(result.schedulable).toBe(false)
    expect(previous.manual_schedulable).toBe(true)
  })
})
