import { describe, it, expect, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh/admin/accounts'
import en from '@/i18n/locales/en/admin/accounts'
import AccountSchedulingSwitch from '../AccountSchedulingSwitch.vue'
const global = { plugins: [createI18n({ legacy: false, locale: 'en', missingWarn: false, fallbackWarn: false, messages: { en: {} } })] }
describe('manual scheduling intent and effective switch', () => {
 it('allows manual resume or explicit manual close while automatically paused, unless busy', async () => {
  const w = mount(AccountSchedulingSwitch, { props: { account: { schedulable: false, manual_schedulable: true } }, global })
  const toggle = w.get<HTMLButtonElement>('[role="switch"]')
  expect(toggle.attributes('aria-checked')).toBe('false')
  expect(toggle.element.disabled).toBe(false)
  expect(w.text()).toContain('automatic')
  await toggle.trigger('click')
  await w.findAll('button')[1].trigger('click')
  expect(w.emitted('change')).toEqual([[true], [false]])
  await w.setProps({ busy: true })
  expect(toggle.element.disabled).toBe(true)
  expect(w.get<HTMLButtonElement>('button.btn-secondary').element.disabled).toBe(true)
  w.unmount()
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

  it('shows recorded stop evidence below the old fixed cutoffs, even if a rounded rate equals its threshold', async () => {
    const evidence = { ...marker, hits: 2, total: 10, threshold: 15, min_samples: 5, consecutive: 3, action: 'pause' as const }
    const w = mount(AccountSchedulingSwitch, { props: { account: { ...account, extra: { team5x_stall_guard: evidence } } }, global })
    expect(w.text()).toContain('20.0% · 2 / 10')
    await w.setProps({ account: { ...account, extra: { team5x_stall_guard: { ...evidence, hits: 151, total: 1006 } } } })
    expect(w.text()).toContain('>15% · 151 / 1006')
    expect(w.findAll('button')).toHaveLength(1)
    w.unmount()
  })

  it.each(['zh', 'en'] as const)('restores only the priority reduction without bypassing other holds in %s', async locale => {
    const messages = { zh: { admin: zh }, en: { admin: en } }
    const i18n = createI18n({ legacy: false, locale, messages })
    const labels = messages[locale].admin.accounts.schedulingControl
    const evidence = { ...marker, action: 'deprioritize' as const, priority: 3, concurrency: 18, threshold: 25, min_samples: 10, consecutive: 2 }
    const extra = { team5x_stall_guard: evidence }
    const active = { schedulable: true, manual_schedulable: true, extra }
    const w = mount(AccountSchedulingSwitch, { props: { account: active }, global: { plugins: [i18n] } })
    expect(w.text()).toContain(labels.stallDeprioritized)
    expect(w.text()).toContain('18')
    expect(w.get('span[title]').attributes('title')).toContain('25%')
    const toggle = w.get('[role="switch"]')
    expect(toggle.attributes('aria-checked')).toBe('true')
    expect(toggle.attributes('title')).toBe(messages[locale].admin.accounts.schedulableEnabled)
    const restore = w.get('button.btn-secondary')
    expect(restore.text()).toBe(labels.stallRestore)
    await restore.trigger('click')
    expect(w.emitted('restore')).toHaveLength(1)
    expect(w.emitted('change')).toBeUndefined()
    await w.setProps({ account: { ...active, schedulable: false } })
    expect(w.text()).toContain(labels.automatic)
    expect(w.text()).toContain(labels.stallRestore)
    expect(toggle.attributes('disabled')).toBeUndefined()
    expect(toggle.attributes('title')).toBe(labels.automaticHint)
    await w.setProps({ account: { ...account, extra } })
    expect(w.text()).toContain(labels.manual)
    expect(w.text()).toContain(labels.stallRestore)
    await w.setProps({ busy: true })
    expect(w.get('button.btn-secondary').attributes('disabled')).toBeDefined()
    await w.setProps({ account: { ...active, extra: { team5x_stall_guard: { ...evidence, resumed_at: marker.triggered_at } } } })
    expect(w.text()).not.toContain(labels.stallRestore)
    expect(w.text()).not.toContain(labels.stallDeprioritized)
    w.unmount()
  })

  it('ignores invalid and superseded stops', async () => {
    const w = mount(AccountSchedulingSwitch, { props: { account }, global })
    expect(w.find('time').exists()).toBe(true)
    for (const change of [
      { hits: 0 }, { total: 0 }, { hits: 21 }, { hits: 7.5 }, { total: NaN }, { triggered_at: 'bad' },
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
      await w.get('[role="switch"]').trigger('click')
      expect(w.emitted('change')).toEqual([[true]])
      for (const change of [{ manual_schedulable: false }, { rate_limit_monitor_until: null }, { schedulable: true }]) {
        await w.setProps({ account: { ...account, ...change } })
        expect(w.find('time').exists()).toBe(false)
      }
      await w.setProps({ account: { ...account, rate_limit_monitor_until: new Date(Date.now() + 9000).toISOString() } })
      expect(w.find('time').exists()).toBe(true)
      await vi.advanceTimersByTimeAsync(5000)
      expect(w.find('time').exists()).toBe(false)
      expect(w.get<HTMLButtonElement>('[role="switch"]').element.disabled).toBe(false)
      expect(w.emitted('change')).toEqual([[true]])
    } finally {
      w.unmount()
      vi.useRealTimers()
    }
  })
})
