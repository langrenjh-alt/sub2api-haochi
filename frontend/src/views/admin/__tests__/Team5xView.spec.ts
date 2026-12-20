import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh/admin/team5x'
import type { Team5xSnapshot } from '@/api/admin/team5x'
import Team5xView from '../Team5xView.vue'

const { get } = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get } }))

const now = Date.UTC(2026, 11, 19, 16, 5) / 1000
function mockSnapshot(overrides: Partial<Team5xSnapshot> = {}) {
  const data: Team5xSnapshot = {
    generated_at: now, group_id: 2, total_accounts: 120, ready_accounts: 12,
    slots_total: 640, slots_used: 240, slots_free: 400,
    sampled_accounts: 12, remaining_seats: 6.6, burn_per_hour: 4.4, window_seconds: 900,
    eta_seconds: 5400, exhaust_at: now + 5400, replenish_at: now + 3600,
    alert_minutes: 30, status: 'ok', push_enabled: true, last_alert_at: null,
    ...overrides
  }
  get.mockResolvedValue({ data })
}
function mountView() {
  return shallowMount(Team5xView, {
    global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { admin: zh, common: { loading: '加载中' } } } })],
      stubs: { AppLayout: { template: '<div><slot /></div>' } }
    }
  })
}

let wrapper: ReturnType<typeof mountView>
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
  vi.setSystemTime(now * 1000)
  get.mockReset()
  mockSnapshot()
})
afterEach(() => {
  wrapper.unmount()
  vi.useRealTimers()
})

describe('Team 5x administrator forecast', () => {
  it('uses the admin API and keeps slot occupancy separate from the seven-day equivalent', async () => {
    wrapper = mountView()
    await flushPromises()
    expect(get).toHaveBeenCalledWith('/admin/team5x', expect.objectContaining({ timeout: 10000 }))
    for (const value of ['240', '640', '400', '37.5%', '6.60', '55.0%', '4.40', '12 / 120', '12 / 12']) {
      expect(wrapper.text()).toContain(value)
    }
    expect(wrapper.get('[data-testid="replenish"]').text()).toContain('01:05')
    expect(wrapper.get('[data-testid="exhaust"]').text()).toContain('01:35')
    expect(wrapper.get('[data-testid="eta"]').text()).toContain('1 小时 30 分钟')
  })

  it('refreshes after 30 seconds, announces a low forecast and stops when unmounted', async () => {
    wrapper = mountView()
    await flushPromises()
    mockSnapshot({ status: 'low', eta_seconds: 1800, exhaust_at: now + 1800, replenish_at: now, last_alert_at: now })
    await vi.advanceTimersByTimeAsync(30000)
    await flushPromises()
    expect(get).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[role="alert"]').text()).toContain('立即补号')
    expect(wrapper.text()).toContain('最近推送')
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(30000)
    expect(get).toHaveBeenCalledTimes(2)
    expect(get.mock.calls[1][1].signal.aborted).toBe(true)
  })

  it.each(['warming', 'incomplete', 'idle', 'empty'] as const)('hides an unreliable forecast when %s', async status => {
    mockSnapshot({ status, eta_seconds: null, exhaust_at: null, replenish_at: null, burn_per_hour: null, push_enabled: false })
    wrapper = mountView()
    await flushPromises()
    expect(wrapper.get('[data-testid="eta"]').text()).toBe('—')
    expect(wrapper.get('[data-testid="exhaust"]').text()).toBe('—')
    expect(wrapper.text()).toContain(zh.team5x.status[status])
    expect(wrapper.text()).toContain('未启用')
    expect(wrapper.find('[role="alert"]').exists()).toBe(status === 'empty')
  })

  it('removes old figures on errors and rejects stale samples with or without an explicit flag', async () => {
    wrapper = mountView()
    await flushPromises()
    get.mockRejectedValueOnce(new Error('timeout'))
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('未能获取')
    expect(wrapper.find('[data-testid="eta"]').exists()).toBe(false)
    for (const stale of [{ generated_at: now - 101 }, { status: 'stale' } as const]) {
      mockSnapshot(stale)
      await wrapper.get('button').trigger('click')
      await flushPromises()
      expect(wrapper.get('[role="alert"]').text()).toContain('采集已中断')
      expect(wrapper.find('[data-testid="used"]').exists()).toBe(false)
    }
  })
})
