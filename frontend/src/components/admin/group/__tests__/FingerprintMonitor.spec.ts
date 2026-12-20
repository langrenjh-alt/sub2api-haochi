import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import FingerprintMonitorFields from '../FingerprintMonitorFields.vue'
import FingerprintUptime from '../../FingerprintUptime.vue'
import { fingerprintDefaults, fingerprintPayload } from '@/views/admin/groupFingerprint'
import zhAdmin from '@/i18n/locales/zh/admin/overview'
import type { FingerprintTrack } from '@/types'

const global = { plugins: [createI18n({ legacy: false, locale: 'en', missingWarn: false, fallbackWarn: false, messages: { en: { admin: { groups: { fingerprint: { attempts: 'Attempt {count}/3' } } } } } })] }
describe('group fingerprint monitoring', () => {
  it('edits interval, model selection and enforcement independently', async () => {
    const init = fingerprintDefaults()
    const wrapper = mount(FingerprintMonitorFields, { props: { modelValue: init, prefix: 'test' }, global })
    expect(wrapper.find('textarea').exists()).toBe(false)
    await wrapper.get('#test-toggle').trigger('click')
    const enabled = { ...init, enabled: true }
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual([enabled])
    await wrapper.setProps({ modelValue: enabled })
    expect(wrapper.get<HTMLTextAreaElement>('textarea').element.value).toBe('gpt-6-astra\ngpt-6.1-sol\ngpt-6.2-sol\ngpt-6.2-astra\ngpt-6.3-astra')
    expect(fingerprintPayload(enabled)).toEqual(enabled)
    await wrapper.get('textarea').setValue('gpt-6-astra, custom-model')
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([{ ...enabled, models: ['gpt-6-astra', ' custom-model'] }])
    await wrapper.get('#test-interval').setValue('17')
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([{ ...enabled, interval_minutes: 17 }])
    await wrapper.get('#test-pause').trigger('click')
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([{ ...enabled, pause_on_failure: true }])
    expect(init.enabled).toBe(false)
  })
  it('rejects bad policies and strips empty trailing lines before submission', () => {
    const policy = { ...fingerprintDefaults(), enabled: true }
    expect(fingerprintPayload({ ...policy, models: [' gpt-6.3-astra ', ''] })?.models).toEqual(['gpt-6.3-astra'])
    for (const n of [0, 2.5, 1441]) expect(fingerprintPayload({ ...policy, interval_minutes: n })).toBeNull()
    for (const m of [[], ['a', 'a'], ['a b']]) expect(fingerprintPayload({ ...policy, models: m })).toBeNull()
    expect(fingerprintDefaults().models).not.toBe(fingerprintDefaults().models)
  })
  it('shows the first mismatch as red and degraded even when pausing is off', () => {
    const track: FingerprintTrack = { group_id: 7, group_name: 'A', model: 'expected', held: false, history: [
      { at: '2026-11-26T09:00:00Z', status: 'fail', reason: 'mismatch', attempts: 1, prediction: 'gpt-5.6-luna', confidence: 1 }
    ] }
    const wrapper = mount(FingerprintUptime, { props: { tracks: [track] }, global: { plugins: [
      createI18n({ legacy: false, locale: 'zh', messages: { zh: { admin: zhAdmin } } })
    ] } })
    expect(wrapper.get('[role="img"] .bg-red-600').attributes('title')).toContain('降智')
    expect(wrapper.text()).toContain('A · 降智')
    expect(wrapper.text()).toContain('100.0%')
  })
  it('shows pending, latest decision, independent holds and accessible time history', () => {
    const track: FingerprintTrack = { group_id: 7, group_name: 'Alpha', model: 'gpt-6-astra', held: true, history: [
      { at: '2026-11-08T01:00:00Z', status: 'fail', reason: 'mismatch', attempts: 2, prediction: 'another', confidence: 0.98 },
      { at: '2026-11-08T01:10:00Z', status: 'unknown', reason: 'http_429' }
    ] }
    const wrapper = mount(FingerprintUptime, { props: { tracks: [track, { ...track, model: 'gpt-6.1-sol', held: false, history: [] }] }, global })
    expect(wrapper.findAll('[role="img"]')).toHaveLength(2)
    expect(wrapper.findAll('[role="img"]')[0].findAll('span')).toHaveLength(24)
    expect(wrapper.text()).toContain('held')
    expect(wrapper.text()).toContain('HTTP 429')
    expect(wrapper.text()).toContain('98.0%')
    expect(wrapper.text()).toContain('Attempt 2/3')
    expect(wrapper.text()).toContain('pending')
  })
  it('keeps fingerprint scheduling separate from candy comparisons on the same model', async () => {
    const fp: FingerprintTrack = { group_id: 2, group_name: 'team5x', model: 'gpt-6.3-astra', held: true, history: [
      { at: '2026-12-21T01:00:00Z', status: 'fail', reason: 'mismatch', confidence: 0.98 }
    ] }
    const candy: FingerprintTrack = { ...fp, mode: 'candy', held: false, history: [] }
    const wrapper = mount(FingerprintUptime, { props: { tracks: [fp, candy] }, global: { plugins: [
      createI18n({ legacy: false, locale: 'zh', messages: { zh: { admin: zhAdmin } } })
    ] } })
    expect(wrapper.text()).toContain('team5x · 指纹 · 降智')
    expect(wrapper.text()).toContain('糖果题 · 等待首次检测')
    expect(wrapper.text()).toContain('98.0%')
    const compared: FingerprintTrack = { ...candy, history: [
      { mode: 'candy', at: '2026-12-21T01:03:00Z', status: 'fail', reason: 'candy_29', attempts: 1, confidence: 0, prediction: 'unused' },
      { mode: 'candy', at: '2026-12-21T01:06:00Z', status: 'unknown', reason: 'http_429' },
      { mode: 'candy', at: '2026-12-21T01:09:00Z', status: 'pass', reason: 'candy_21' }
    ] }
    await wrapper.setProps({ tracks: [compared, fp] })
    const [comparison, fingerprint] = wrapper.findAll('[role="img"]')
    expect(comparison.findAll('span')).toHaveLength(24)
    expect(fingerprint.findAll('span')).toHaveLength(24)
    expect(wrapper.text()).toContain('糖果题 · 答 21 · 通过')
    expect(comparison.attributes('aria-label')).toContain('仅对照')
    expect(comparison.get('.bg-emerald-600').attributes('title')).toContain('答 21')
    expect(comparison.get('.bg-amber-500').attributes('title')).toContain('HTTP 429')
    const wrong = comparison.get('.bg-red-600').attributes('title')
    expect(wrong).toContain('答 29 · 未通过')
    expect(wrong).toContain('不影响调度')
    expect(wrong).not.toMatch(/%|unused|降智|尝试/)
    expect(comparison.element.parentElement?.textContent).not.toContain('已暂停调度')
    expect(fingerprint.element.parentElement?.textContent).toContain('已暂停调度')
  })
})
