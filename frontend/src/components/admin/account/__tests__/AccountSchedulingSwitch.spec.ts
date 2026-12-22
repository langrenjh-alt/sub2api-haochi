import { describe, it, expect, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh/admin/accounts'
import en from '@/i18n/locales/en/admin/accounts'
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

describe('Team 5x stall stops', () => {
  const marker = { group_id: 2 as const, hits: 7, total: 20, triggered_at: '2026-12-22T04:54:47Z' }
  const account = { schedulable: false, manual_schedulable: false, extra: { team5x_stall_guard: marker } }

  it.each(['zh', 'en'] as const)('shows the recorded evidence and permits manual recovery in %s', async locale => {
    const messages = { zh: { admin: zh }, en: { admin: en } }
    const i18n = createI18n({ legacy: false, locale, messages })
    const labels = messages[locale].admin.accounts.schedulingControl
    const w = mount(AccountSchedulingSwitch, { props: { account }, global: { plugins: [i18n] } })
    const toggle = w.get<HTMLButtonElement>('[role="switch"]')
    expect(toggle.element.disabled).toBe(false)
    expect(toggle.attributes('aria-checked')).toBe('false')
    expect(toggle.attributes('title')).toBe(labels.stallResumeHint)
    expect(w.text()).toContain(labels.stallStopped)
    expect(w.text()).toContain('35.0% · 7 / 20')
    expect(w.get('time').attributes('datetime')).toBe(marker.triggered_at)
    await toggle.trigger('click')
    expect(w.emitted('change')).toEqual([[true]])
    await w.setProps({ busy: true })
    expect(toggle.element.disabled).toBe(true)
    w.unmount()
  })

  it('ignores invalid, superseded and below-threshold stops', async () => {
    const w = mount(AccountSchedulingSwitch, { props: { account }, global })
    expect(w.find('time').exists()).toBe(true)
    for (const change of [
      { hits: 6 }, { total: 19 }, { hits: 21 }, { hits: 7.5 }, { total: NaN }, { triggered_at: 'bad' },
      { resumed_at: marker.triggered_at }, { manual_off_at: marker.triggered_at }
    ]) {
      await w.setProps({ account: { ...account, extra: { team5x_stall_guard: { ...marker, ...change } } } })
      expect(w.find('time').exists()).toBe(false)
      expect(w.text()).toContain('schedulingControl.manual')
    }
    for (const change of [{ schedulable: true }, { manual_schedulable: true }, { manual_schedulable: undefined }]) {
      await w.setProps({ account: { ...account, ...change } })
      expect(w.find('time').exists()).toBe(false)
    }
    w.unmount()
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
