import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { ref } from 'vue'
import NetworkTrafficView from '../NetworkTrafficView.vue'
import { formatTrafficBytes, trafficCoverage, trafficRange } from '../networkTrafficModel'
import type { NetworkTraffic, TrafficBucket } from '@/api/admin/networkTraffic'
const { getNetworkTraffic } = vi.hoisted(() => ({ getNetworkTraffic: vi.fn() }))
vi.mock('@/api/admin/networkTraffic', () => ({ getNetworkTraffic }))
vi.mock('vue-i18n', async () => ({ ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'), useI18n: () => ({ t: (key: string) => key, locale: ref('en') }) }))
vi.mock('vue-chartjs', () => ({ Line: { name: 'Line', props: ['data', 'options'], template: '<div class="line-chart" />' } }))
const now = Math.floor(Date.now() / 300000) * 300
const bucket = (state: TrafficBucket['state'], value: number | null): TrafficBucket => ({ start: now-300, end: now, rx_bytes: value, tx_bytes: value, covered_seconds: state==='complete'?300:state==='partial'?60:0, expected_seconds: 300, state, current: state==='partial' })
const response = (state: TrafficBucket['state'] = 'partial'): NetworkTraffic => ({ start: now-900, end: now+300, generated_at: now, granularity: 'hour', direction: 'both', bucket_timezone: 'UTC', buckets: [bucket('complete', 1024), {...bucket('missing', null), start:now}, {...bucket('partial',2048),start:now+300}], summary: bucket(state,state==='missing'?null:3072), unavailable_days: [] })
let wrapper: ReturnType<typeof shallowMount>
const mountView = () => shallowMount(NetworkTrafficView, { global: { stubs: { AppLayout: { template: '<div><slot /></div>' } } } })
beforeEach(() => { vi.clearAllMocks(); getNetworkTraffic.mockResolvedValue(response()) })
afterEach(() => wrapper?.unmount())
describe('network traffic administrator view', () => {
 it('shows observed totals and explicit partial/current coverage', async () => { wrapper=mountView(); await flushPromises(); expect(wrapper.find('[data-testid="total-rx"]').text()).toBe('3 KiB'); expect(wrapper.find('[data-testid="coverage-notice"]').text()).toContain('admin.networkTraffic.missingNotice'); expect(wrapper.find('[data-testid="traffic-chart"]').exists()).toBe(true) })
 it('retains null chart gaps instead of zero filling', async () => { wrapper=mountView(); await flushPromises(); const chart=wrapper.findComponent({name:'Line'}); expect(chart.props('data').datasets[0].data[1]).toBeNull(); expect(wrapper.text()).toContain('—') })
 it('changes direction and granularity through the authenticated admin API', async () => { wrapper=mountView(); await flushPromises(); await wrapper.find('[data-testid="direction"]').setValue('tx'); await flushPromises(); expect(getNetworkTraffic).toHaveBeenLastCalledWith(expect.objectContaining({direction:'tx'})); expect(wrapper.find('[data-testid="total-rx"]').exists()).toBe(false); await wrapper.find('[data-testid="granularity"]').setValue('day'); await flushPromises(); expect(getNetworkTraffic).toHaveBeenLastCalledWith(expect.objectContaining({granularity:'day'})) })
 it('shows missing history and API errors, not fabricated zero traffic', async () => { getNetworkTraffic.mockResolvedValue(response('missing')); wrapper=mountView(); await flushPromises(); expect(wrapper.find('[data-testid="empty"]').exists()).toBe(true); expect(wrapper.find('[data-testid="total-rx"]').text()).toBe('—'); getNetworkTraffic.mockRejectedValue(new Error('403')); await wrapper.find('header button').trigger('click'); await flushPromises(); expect(wrapper.find('[role="alert"]').exists()).toBe(true) })
 it('supports custom dates without issuing invalid requests', async () => { wrapper=mountView(); await flushPromises(); await wrapper.find('[data-testid="range"]').setValue('custom'); await wrapper.find('[data-testid="custom-start"]').setValue('2026-12-15T12:00'); await wrapper.find('[data-testid="custom-end"]').setValue('2026-12-14T12:00'); await wrapper.find('section button').trigger('click'); await flushPromises(); expect(getNetworkTraffic).toHaveBeenCalledTimes(1); expect(wrapper.find('[role="alert"]').text()).toContain('invalidRange') })
})
describe('traffic model', () => {
 it('distinguishes missing, measured zero and IEC byte units',()=>{expect(formatTrafficBytes(null)).toBe('—');expect(formatTrafficBytes(0)).toBe('0 B');expect(formatTrafficBytes(1024)).toBe('1 KiB')})
 it('reports coverage only for expected elapsed time',()=>{expect(trafficCoverage(bucket('partial',1))).toBe(20);expect(trafficCoverage({...bucket('missing',null),expected_seconds:0})).toBe(0)})
 it('rejects reversed and oversized custom windows',()=>{expect(trafficRange('custom','bad','bad')).toBeNull();expect(trafficRange('custom','2020-01-01','2026-01-01')).toBeNull();expect(trafficRange('1h','','',1800000000000)).toEqual({start:1799996400,end:1800000000})})
})
