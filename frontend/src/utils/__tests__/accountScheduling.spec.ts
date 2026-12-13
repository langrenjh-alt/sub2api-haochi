import { describe, expect, it } from 'vitest'
import type { Account } from '@/types'
import { mergeSchedulingUpdate } from '../accountScheduling'

describe('scheduling response merge', () => {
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
