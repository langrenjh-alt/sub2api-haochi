import { describe, it, expect, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import AccountSchedulingSwitch from '../AccountSchedulingSwitch.vue'
const global = { plugins: [createI18n({ legacy: false, locale: 'en', missingWarn: false, fallbackWarn: false, messages: { en: {} } })] }
describe('manual scheduling intent and effective switch', () => {
 it('shows automatic off and permits explicit manual close', async () => {
  const w = mount(AccountSchedulingSwitch, { props: { account: { schedulable: false, manual_schedulable: true } }, global })
  expect(w.get('[role="switch"]').attributes('aria-checked')).toBe('false')
  expect(w.get<HTMLButtonElement>('[role="switch"]').element.disabled).toBe(true)
  expect(w.text()).toContain('automatic')
  await w.findAll('button')[1].trigger('click')
  expect(w.emitted('change')?.[0]).toEqual([false])
 })
 it('keeps manual off distinguishable and can re-allow monitoring', async () => {
  const w = mount(AccountSchedulingSwitch, { props: { account: { schedulable: false, manual_schedulable: false } }, global })
  expect(w.text()).toContain('manual')
  expect(w.findAll('button')).toHaveLength(1)
  await w.get('[role="switch"]').trigger('click')
  expect(w.emitted('change')?.[0]).toEqual([true])
 })
 it('turns an enabled account into manual off', async () => {
  const w = mount(AccountSchedulingSwitch, { props: { account: { schedulable: true, manual_schedulable: true } }, global })
  await w.get('[role="switch"]').trigger('click')
  expect(w.emitted('change')?.[0]).toEqual([false])
 })
})

describe('Team 5x pause details', () => {
  it.each(['burst', 'sustained'] as const)('shows the active %s pause without changing manual scheduling intent', async rule => {
    vi.useFakeTimers()
    const until = new Date(Date.now() + 5000).toISOString()
    const account = {
      schedulable: false, manual_schedulable: true, rate_limit_monitor_until: until,
      extra: {
        team5x_429_guard: {
          rule, requests: 50, failures: 30, window_seconds: 60, percent: 50,
          triggered_at: new Date().toISOString(), paused_until: until, group_id: 2 as const
        }
      }
    }
    const w = mount(AccountSchedulingSwitch, { props: { account }, global })
    try {
      expect(w.text()).toContain('admin.team5x.guard.' + rule + '_enabled')
      expect(w.get('time').attributes('datetime')).toBe(until)
      await w.findAll('button')[1].trigger('click')
      expect(w.emitted('change')).toEqual([[false]])
      for (const change of [{ manual_schedulable: false }, { rate_limit_monitor_until: null }, { schedulable: true }]) {
        await w.setProps({ account: { ...account, ...change } })
        expect(w.find('time').exists()).toBe(false)
      }
      await w.setProps({ account: { ...account, rate_limit_monitor_until: new Date(Date.now() + 9000).toISOString() } })
      expect(w.find('time').exists()).toBe(true)
      await vi.advanceTimersByTimeAsync(5000)
      expect(w.find('time').exists()).toBe(false)
      expect(w.get<HTMLButtonElement>('[role="switch"]').element.disabled).toBe(true)
      expect(w.emitted('change')).toEqual([[false]])
    } finally {
      w.unmount()
      vi.useRealTimers()
    }
  })
})
