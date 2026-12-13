import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import RateLimitMonitorFields from '../RateLimitMonitorFields.vue'
import RateLimitMonitorStatus from '../../RateLimitMonitorStatus.vue'
import { rateLimitMonitorDefaults, rateLimitMonitorPayload } from '@/views/admin/groupRateLimitMonitor'
const global = { plugins: [createI18n({ legacy: false, locale: 'en', missingWarn: false, fallbackWarn: false, messages: { en: {} } })] }
describe('429 monitor', () => {
 it('defaults off and supports count-only, permanent and timed holds', () => {
  expect(rateLimitMonitorDefaults().enabled).toBe(false)
  for (const n of [-1, 0, 20]) expect(rateLimitMonitorPayload({ ...rateLimitMonitorDefaults(), enabled: true, pause_minutes: n })?.pause_minutes).toBe(n)
  for (const n of [-2, 1.2, NaN, 525601]) expect(rateLimitMonitorPayload({ ...rateLimitMonitorDefaults(), enabled: true, pause_minutes: n })).toBeNull()
  expect(rateLimitMonitorPayload({ ...rateLimitMonitorDefaults(), enabled: true, threshold: 0 })).toBeNull()
  expect(rateLimitMonitorPayload({ ...rateLimitMonitorDefaults(), enabled: true, window_minutes: 0 })).toBeNull()
 })
 it('edits all three values without mutating the parent', async () => {
  const policy = { ...rateLimitMonitorDefaults(), enabled: true }
  const w = mount(RateLimitMonitorFields, { props: { modelValue: policy, prefix: 'r' }, global })
  for (const [k, n] of [['window_minutes', 5], ['threshold', 7], ['pause_minutes', -1]] as const) {
   await w.get('#r-' + k).setValue(String(n))
   expect(w.emitted('update:modelValue')?.at(-1)).toEqual([{ ...policy, [k]: n }])
  }
  expect(policy.pause_minutes).toBe(10)
 })
 it('shows separate group states, expiry and reset', async () => {
  const base = { group_id: 1, group_name: 'Alpha', window_minutes: 10, threshold: 3, pause_minutes: -1, count: 3, last_error_at: null, triggered_at: null, paused_until: null, permanent: true }
  const w = mount(RateLimitMonitorStatus, { props: { now: Date.now(), states: [base, { ...base, group_id: 2, group_name: 'Beta', permanent: false }] }, global })
  expect(w.text()).toContain('Alpha'); expect(w.text()).toContain('Beta'); expect(w.text()).toContain('permanent');expect(w.text()).toContain('monitoring')
  await w.get('button').trigger('click');expect(w.emitted('reset')).toHaveLength(1)
  await w.setProps({ states: [] });expect(w.text()).toContain('off')
 })
})
