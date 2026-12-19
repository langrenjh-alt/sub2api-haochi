import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import ProxiesView from '../ProxiesView.vue'

const { list, getAllWithCount } = vi.hoisted(() => ({ list: vi.fn(), getAllWithCount: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { proxies: { list, getAllWithCount } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn() }) }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))

const pending = { id: 1, name: 'new IPv6', kind: 'local_ipv6', status: 'active', readiness_status: 'pending', readiness_attempts: 1, readiness_last_error: 'timeout', latency_status: 'failed' }
const response = (items: unknown[]) => ({ items, total: items.length, pages: 1 })
const mountView = () => shallowMount(ProxiesView, {
  global: { stubs: {
    AppLayout: { template: '<div><slot /></div>' },
    TablePageLayout: { template: '<div><slot name="table" /></div>' },
    DataTable: { props: ['data'], template: '<div><div v-for="row in data" :key="row.id"><slot name="cell-status" :row="row" :value="row.status" /><slot name="cell-latency" :row="row" /></div></div>' }
  } }
})
let wrapper: ReturnType<typeof mountView>
beforeEach(() => {
  vi.useFakeTimers()
  vi.clearAllMocks()
  getAllWithCount.mockResolvedValue([])
  list.mockResolvedValue(response([pending]))
})
afterEach(() => { wrapper?.unmount(); vi.useRealTimers() })

describe('local IPv6 pending readiness', () => {
  it('shows pending/retry rather than failed after the first timeout', async () => {
    wrapper = mountView(); await flushPromises()
    expect(wrapper.find('[data-testid="ipv6-pending"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('admin.proxies.localIPv6.retrying')
    expect(wrapper.text()).not.toContain('admin.proxies.latencyFailed')
  })
  it('refreshes pending state to ready without resetting the page and stops polling', async () => {
    wrapper = mountView(); await flushPromises()
    list.mockResolvedValue(response([{ ...pending, readiness_status: 'ready', latency_status: undefined }]))
    await vi.advanceTimersByTimeAsync(10000); await flushPromises()
    expect(wrapper.find('[data-testid="ipv6-ready"]').exists()).toBe(true)
    expect(list).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(20000)
    expect(list).toHaveBeenCalledTimes(2)
  })
  it('does not relabel legacy existing proxies or poll them', async () => {
    list.mockResolvedValue(response([{ ...pending, readiness_status: '' }]))
    wrapper = mountView(); await flushPromises()
    expect(wrapper.find('[data-testid="ipv6-pending"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('admin.accounts.status.active')
    await vi.advanceTimersByTimeAsync(20000)
    expect(list).toHaveBeenCalledTimes(1)
  })
  it('does not let an older timeout override a newer readiness success', async () => {
    list.mockResolvedValue(response([{ ...pending, readiness_status: 'ready', readiness_ready_at: '2026-12-15T00:00:01Z', latency_checked_at: '2026-12-15T00:00:00Z' }]))
    wrapper = mountView(); await flushPromises()
    expect(wrapper.text()).toContain('admin.proxies.localIPv6.verified')
    expect(wrapper.text()).not.toContain('admin.proxies.latencyFailed')
  })
  it('shows disabled pending as paused without polling', async () => {
    list.mockResolvedValue(response([{ ...pending, status: 'inactive' }]))
    wrapper = mountView(); await flushPromises()
    expect(wrapper.text()).toContain('admin.proxies.localIPv6.paused')
    await vi.advanceTimersByTimeAsync(20000)
    expect(list).toHaveBeenCalledTimes(1)
  })
  it('cancels the pending refresh timer on unmount', async () => {
    wrapper = mountView(); await flushPromises(); wrapper.unmount()
    await vi.advanceTimersByTimeAsync(20000)
    expect(list).toHaveBeenCalledTimes(1)
  })
})
