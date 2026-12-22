import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import type { Team5x429Guard } from '@/api/admin/team5x'
import zh from '@/i18n/locales/zh/admin/team5x'
import en from '@/i18n/locales/en/admin/team5x'
import zhCommon from '@/i18n/locales/zh/common'
import enCommon from '@/i18n/locales/en/common'
import Team5xView from '@/views/admin/Team5xView.vue'
import Team5x429GuardSettings from '../Team5x429GuardSettings.vue'

const { get, put } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get, put } }))
const endpoint = '/admin/team5x/429-guard'
const initial: Team5x429Guard = {
  enabled: true, burst_enabled: true, burst_seconds: 60, burst_min_429: 30, burst_percent: 50,
  sustained_enabled: true, sustained_seconds: 300, sustained_min_requests: 20, sustained_percent: 50,
  recent_seconds: 60, new_account_grace_enabled: false, pause_minutes: 5, revision: 0
}
const submit = 'button[type="submit"]'
const grace = '[aria-labelledby="new_account_grace_enabled"][role="switch"]'
function globalOptions(locale = 'zh') {
  return {
    plugins: [createI18n({ legacy: false, locale, messages: { zh: { admin: zh, ...zhCommon }, en: { admin: en, ...enCommon } } })],
    stubs: { AppLayout: { template: '<div><slot /></div>' }, Icon: true }
  }
}
async function mountSettings(locale?: string) {
  const view = mount(Team5x429GuardSettings, { global: globalOptions(locale) })
  await flushPromises()
  return view
}

enableAutoUnmount(afterEach)
beforeEach(() => {
  get.mockReset().mockResolvedValue({ data: initial })
  put.mockReset().mockImplementation((_url, data) => Promise.resolve({ data: { ...data, revision: data.revision + 1 } }))
})
afterEach(() => vi.useRealTimers())

describe('Team 5x account auto-pause rules', () => {
  it('defaults a missing grace period to off and saves the switch with both rules', async () => {
    const legacy = { ...initial }
    delete legacy.new_account_grace_enabled
    get.mockResolvedValueOnce({ data: legacy })
    const view = await mountSettings()
    expect(view.get(grace).attributes('aria-checked')).toBe('false')
    expect(view.get('#guard-grace-hint').text()).toBe(zh.team5x.guard.graceHint)
    expect(view.get(submit).attributes('disabled')).toBeDefined()
    await view.get(grace).trigger('click')
    expect(view.get(submit).attributes('disabled')).toBeUndefined()
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(put.mock.calls[0][1]).toEqual({ ...initial, new_account_grace_enabled: true })
    expect(view.get(grace).attributes('aria-checked')).toBe('true')
    expect(view.get(submit).attributes('disabled')).toBeDefined()
    await view.get(grace).trigger('click')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(put.mock.calls[1][1]).toEqual({ ...initial, revision: 1 })
    expect(view.get(grace).attributes('aria-checked')).toBe('false')
  })

  it.each([null, 1, 'false'])('rejects a malformed grace period flag (%j)', async value => {
    get.mockResolvedValueOnce({ data: { ...initial, new_account_grace_enabled: value } })
    const view = await mountSettings()
    expect(view.get('[role="alert"]').text()).toBe(zh.team5x.guard.loadFailed)
    expect(view.find('form').exists()).toBe(false)
  })

  it('uses the admin endpoint, saves both rules together and uses the returned revision on the next edit', async () => {
    const view = await mountSettings()
    expect(get).toHaveBeenCalledWith(endpoint, expect.objectContaining({ timeout: 10000 }))
    expect(view.get(submit).attributes('disabled')).toBeDefined()
    expect(view.text()).toContain(zh.team5x.guard.expiry)
    const change = {
      burst_seconds: 10, burst_min_429: 10000, burst_percent: 1,
      sustained_seconds: 600, sustained_min_requests: 1, sustained_percent: 99, recent_seconds: 600, pause_minutes: 1440
    }
    for (const [field, value] of Object.entries(change)) await view.get('#guard-' + field).setValue(String(value))
    await view.get('[aria-labelledby="burst_enabled"][role="switch"]').trigger('click')
    const expected = { ...initial, ...change, burst_enabled: false }
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(put).toHaveBeenCalledWith(endpoint, expected, expect.objectContaining({ timeout: 10000 }))
    expect(view.text()).toContain(zhCommon.common.saved)
    expect(view.get(submit).attributes('disabled')).toBeDefined()
    await view.get('#guard-recent_seconds').setValue('5')
    await view.get('form').trigger('submit')
    expect(put.mock.calls[1][1]).toEqual({ ...expected, recent_seconds: 5, revision: 1 })
    view.unmount()
    expect(get.mock.calls[0][1].signal.aborted).toBe(true)
  })

  it('blocks missing, fractional and out-of-range values, including a recent window larger than the sustained window', async () => {
    const view = await mountSettings()
    for (const [key, value] of [
      ['burst_seconds', '9'], ['burst_min_429', ''], ['burst_percent', '100'],
      ['sustained_seconds', '601'], ['sustained_min_requests', '10001'], ['sustained_percent', '0'],
      ['recent_seconds', '4'], ['recent_seconds', '301'], ['pause_minutes', '0'], ['pause_minutes', '1441'], ['pause_minutes', '1.5']
    ] as const) {
      const field = view.get('#guard-' + key)
      await field.setValue(value)
      expect(view.get('[role="alert"]').text()).toContain(zh.team5x.guard[key])
      expect(field.attributes('aria-invalid')).toBe('true')
      expect(view.get(submit).attributes('disabled')).toBeDefined()
      await view.get('form').trigger('submit')
      await field.setValue(String(initial[key]))
    }
    expect(put).not.toHaveBeenCalled()
  })

  it('requires a rule only while the master switch is on', async () => {
    get.mockResolvedValueOnce({ data: { ...initial, new_account_grace_enabled: true } })
    const view = await mountSettings('en')
    expect(view.get(grace).attributes('aria-checked')).toBe('true')
    expect(view.get('#guard-grace-hint').text()).toBe(en.team5x.guard.graceHint)
    const [master, burst, sustained] = view.findAll('[role="switch"]')
    await burst.trigger('click')
    await sustained.trigger('click')
    expect(view.get('[role="alert"]').text()).toBe(en.team5x.guard.noRule)
    await view.get('form').trigger('submit')
    expect(put).not.toHaveBeenCalled()
    await master.trigger('click')
    await view.get('form').trigger('submit')
    expect(put.mock.calls[0][1]).toEqual({
      ...initial, enabled: false, burst_enabled: false, sustained_enabled: false, new_account_grace_enabled: true
    })
  })

  it('locks stale edits on a conflict until the administrator reloads the current settings', async () => {
    put.mockRejectedValueOnce({ status: 409 })
    const view = await mountSettings()
    await view.get('#guard-pause_minutes').setValue('8')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(view.get('[role="alert"]').text()).toBe(zh.team5x.guard.conflict)
    expect(view.get(grace).attributes('disabled')).toBeDefined()
    await view.get('form').trigger('submit')
    expect(put).toHaveBeenCalledTimes(1)
    get.mockResolvedValueOnce({ data: { ...initial, pause_minutes: 11, revision: 4 } })
    await view.get('form button.btn-secondary').trigger('click')
    await flushPromises()
    expect(view.get<HTMLInputElement>('#guard-pause_minutes').element.value).toBe('11')
    await view.get('#guard-pause_minutes').setValue('9')
    await view.get('form').trigger('submit')
    expect(put.mock.calls[1][1].revision).toBe(4)
  })

  it('rejects incomplete settings and preserves the draft when saving fails', async () => {
    get.mockResolvedValueOnce({ data: { ...initial, revision: undefined } })
    const view = await mountSettings()
    expect(view.find('form').exists()).toBe(false)
    expect(view.get('[role="alert"]').text()).toBe(zh.team5x.guard.loadFailed)
    await view.get('button').trigger('click')
    await flushPromises()
    put.mockRejectedValueOnce(new Error('timeout'))
    await view.get('#guard-pause_minutes').setValue('10')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(view.get('[role="alert"]').text()).toBe(zh.team5x.guard.saveFailed)
    expect(view.get<HTMLInputElement>('#guard-pause_minutes').element.value).toBe('10')
    expect(view.get(submit).attributes('disabled')).toBeUndefined()
  })

  it('keeps settings usable when the forecast is unavailable and does not replace edits on automatic refresh', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    get.mockImplementation(url => url === endpoint ? Promise.resolve({ data: initial }) : Promise.reject(new Error('offline')))
    const view = mount(Team5xView, { global: globalOptions() })
    await flushPromises()
    expect(view.text()).toContain(zh.team5x.failed)
    await view.get('#guard-pause_minutes').setValue('23')
    await vi.advanceTimersByTimeAsync(30000)
    await flushPromises()
    expect(get.mock.calls.filter(([url]) => url === '/admin/team5x')).toHaveLength(2)
    expect(get.mock.calls.filter(([url]) => url === endpoint)).toHaveLength(1)
    expect(view.get<HTMLInputElement>('#guard-pause_minutes').element.value).toBe('23')
    expect(put).not.toHaveBeenCalled()
  })
})
