import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { restoreTeam5xStallGuard, type Team5xStallGuard } from '@/api/admin/team5x'
import zh from '@/i18n/locales/zh/admin/team5x'
import en from '@/i18n/locales/en/admin/team5x'
import zhCommon from '@/i18n/locales/zh/common'
import enCommon from '@/i18n/locales/en/common'
import Team5xView from '@/views/admin/Team5xView.vue'
import Team5xStallGuardSettings from '../Team5xStallGuardSettings.vue'

const { get, put, post } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get, put, post } }))
const endpoint = '/admin/team5x/stall-guard'
const initial: Team5xStallGuard = {
  enabled: true, threshold: 30, min_samples: 50, consecutive: 2, action: 'deprioritize', priority: 2, concurrency: 50
}
const submit = 'button[type="submit"]'
function globalOptions(locale = 'zh') {
  return {
    plugins: [createI18n({ legacy: false, locale, messages: { zh: { admin: zh, ...zhCommon }, en: { admin: en, ...enCommon } } })],
    stubs: { AppLayout: { template: '<div><slot /></div>' }, Icon: true }
  }
}
async function mountSettings(locale?: string) {
  const view = mount(Team5xStallGuardSettings, { global: globalOptions(locale) })
  await flushPromises()
  return view
}

enableAutoUnmount(afterEach)
beforeEach(() => {
  get.mockReset().mockResolvedValue({ data: initial })
  put.mockReset().mockImplementation((_url, data) => Promise.resolve({ data }))
})
afterEach(() => vi.useRealTimers())

describe('Team 5x stall guard', () => {
  it('restores a single account and distinguishes no-op and malformed responses', async () => {
    post.mockResolvedValueOnce({ data: { restored: true } })
      .mockResolvedValueOnce({ data: { restored: false } })
      .mockResolvedValueOnce({ data: {} })
    await expect(restoreTeam5xStallGuard(42)).resolves.toBe(true)
    expect(post).toHaveBeenCalledWith(endpoint + '/42/restore')
    await expect(restoreTeam5xStallGuard(42)).resolves.toBe(false)
    await expect(restoreTeam5xStallGuard(42)).rejects.toThrow()
  })

  it('loads and saves the seven independent fields and keeps the server response', async () => {
    get.mockResolvedValueOnce({ data: { ...initial, unrelated: 'ignored' } })
    const view = await mountSettings()
    expect(get).toHaveBeenCalledWith(endpoint, expect.objectContaining({ timeout: 10000 }))
    expect(view.get('[role="switch"]').attributes('aria-checked')).toBe('true')
    expect(view.get<HTMLInputElement>('input[value="deprioritize"]').element.checked).toBe(true)
    expect(view.findAll<HTMLInputElement>('input[type="number"]').map(el => el.element.value)).toEqual(['30', '50', '2', '2', '50'])
    expect(view.text()).toContain(zh.team5x.stallGuard.scope)
    expect(view.text()).toContain(zh.team5x.stallGuard.deprioritizeHint)
    expect(view.get(submit).attributes('disabled')).toBeDefined()
    const changes = { threshold: 100, min_samples: 100000, consecutive: 20, priority: 999, concurrency: 1000 }
    for (const [key, value] of Object.entries(changes)) {
      await view.get('#stall-guard-' + key).setValue(String(value))
    }
    expect(view.text()).toContain(zh.team5x.stallGuard.unreachable)
    await view.get('[role="switch"]').trigger('click')
    put.mockResolvedValueOnce({ data: { ...initial, enabled: false, priority: 5 } })
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(put).toHaveBeenCalledWith(endpoint, { ...initial, ...changes, enabled: false }, expect.objectContaining({ timeout: 10000 }))
    expect(view.text()).toContain(zhCommon.common.saved)
    expect(view.get<HTMLInputElement>('#stall-guard-priority').element.value).toBe('5')
    expect(view.get(submit).attributes('disabled')).toBeDefined()
    view.unmount()
    expect(get.mock.calls[0][1].signal.aborted).toBe(true)
  })

  it('validates minimums, maximums, missing and fractional numbers before submission', async () => {
    const view = await mountSettings()
    const maxima = { threshold: 100, min_samples: 100000, consecutive: 20, priority: 999, concurrency: 1000 }
    for (const key of Object.keys(maxima) as (keyof typeof maxima)[]) {
      const field = view.get('#stall-guard-' + key)
      for (const value of ['', '0', '1.5', String(maxima[key] + 1)]) {
        await field.setValue(value)
        expect(view.get('[role="alert"]').text()).toContain(zh.team5x.stallGuard[key])
        expect(field.attributes('aria-invalid')).toBe('true')
        expect(view.get(submit).attributes('disabled')).toBeDefined()
        await view.get('form').trigger('submit')
      }
      await field.setValue('1')
      expect(field.attributes('aria-invalid')).toBe('false')
    }
    expect(put).not.toHaveBeenCalled()
    expect(view.get(submit).attributes('disabled')).toBeUndefined()
  })

  it('switches to pause without submitting hidden edits and can switch back', async () => {
    const view = await mountSettings('en')
    await view.get('#stall-guard-priority').setValue('0')
    await view.get('#stall-guard-concurrency').setValue('123')
    await view.get('input[value="pause"]').setValue()
    expect(view.find('#stall-guard-priority').exists()).toBe(false)
    expect(view.find('[role="alert"]').exists()).toBe(false)
    expect(view.text()).toContain(en.team5x.stallGuard.pauseHint)
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(put.mock.calls[0][1]).toEqual({ ...initial, action: 'pause' })
    await view.get('input[value="deprioritize"]').setValue()
    expect(view.get<HTMLInputElement>('#stall-guard-concurrency').element.value).toBe('50')
    await view.get('form').trigger('submit')
    expect(put.mock.calls[1][1]).toEqual(initial)
  })

  it.each([{ enabled: 1 }, { threshold: null }, { action: 'other' }, { consecutive: undefined }, { concurrency: 0 }])(
    'rejects malformed responses (%j) and allows an explicit retry', async changes => {
      get.mockResolvedValueOnce({ data: { ...initial, ...changes } })
      const view = await mountSettings()
      expect(view.get('[role="alert"]').text()).toBe(zh.team5x.stallGuard.loadFailed)
      expect(view.find('form').exists()).toBe(false)
      await view.get('button').trigger('click')
      await flushPromises()
      expect(view.get(submit).attributes('disabled')).toBeDefined()
      expect(put).not.toHaveBeenCalled()
    }
  )

  it('keeps edits on failed saves and retries without overwriting the 429 rules', async () => {
    put.mockRejectedValueOnce(new Error('timeout')).mockResolvedValueOnce({ data: {} })
    const view = await mountSettings()
    await view.get('#stall-guard-threshold').setValue('17')
    for (let i = 0; i < 2; i++) {
      await view.get('form').trigger('submit')
      await flushPromises()
      expect(view.get('[role="alert"]').text()).toBe(zh.team5x.guard.saveFailed)
      expect(view.get<HTMLInputElement>('#stall-guard-threshold').element.value).toBe('17')
      expect(view.get(submit).attributes('disabled')).toBeUndefined()
    }
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(put.mock.calls.every(([url]) => url === endpoint)).toBe(true)
    expect(view.get(submit).attributes('disabled')).toBeDefined()
  })

  it('remains usable when 429 and pool requests fail and preserves drafts on pool refresh', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    get.mockImplementation(url => url === endpoint ? Promise.resolve({ data: initial }) : Promise.reject(new Error('offline')))
    const view = mount(Team5xView, { global: globalOptions() })
    await flushPromises()
    expect(view.text()).toContain(zh.team5x.guard.loadFailed)
    const form = view.getComponent(Team5xStallGuardSettings)
    await form.get('#stall-guard-consecutive').setValue('3')
    await vi.advanceTimersByTimeAsync(30000)
    await flushPromises()
    expect(get.mock.calls.filter(([url]) => url === '/admin/team5x')).toHaveLength(2)
    expect(get.mock.calls.filter(([url]) => url === endpoint)).toHaveLength(1)
    await form.get('form').trigger('submit')
    expect(put.mock.calls[0].slice(0, 2)).toEqual([endpoint, { ...initial, consecutive: 3 }])
  })
})
