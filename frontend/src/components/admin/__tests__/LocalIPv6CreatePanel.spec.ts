import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import Panel from '../LocalIPv6CreatePanel.vue'
import { isIPv6Literal } from '@/views/admin/proxiesLocalIPv6'
const mocks = vi.hoisted(() => ({ status: vi.fn(), batch: vi.fn(), create: vi.fn() }))
vi.mock('@/api/admin/proxies', () => ({ localIPv6Status: mocks.status, createLocalIPv6Batch: mocks.batch, create: mocks.create }))
const render = () => mount(Panel, { global: { plugins: [createI18n({ legacy: false, locale: 'en', missingWarn: false, fallbackWarn: false, messages: { en: {} } })] } })
beforeEach(() => { vi.clearAllMocks(); mocks.status.mockResolvedValue({ enabled: true, prefix: '2604:2dc0:14d:9a00::/56', entries: 0, max_batch: 200 }); mocks.batch.mockImplementation(async (n: number) => Array.from({ length: n }, (_, id) => ({ id }))); mocks.create.mockResolvedValue({ id: 1 }) })
describe('local IPv6 creation', () => {
 it('creates 10000 in bounded batches and emits progress completion', async () => {
  const w = render(); await flushPromises(); await w.get('#local-ipv6-count').setValue(10000); await w.get('form').trigger('submit'); await flushPromises()
  expect(mocks.batch).toHaveBeenCalledTimes(50); expect(mocks.batch.mock.calls.every(c => c[0] === 200)).toBe(true)
  expect(new Set(mocks.batch.mock.calls.map(c => c[2])).size).toBe(50); expect(w.emitted('created')).toEqual([[10000]]); expect(w.emitted('busy')).toEqual([[true], [false]])
 })
 it('creates exactly one explicitly supplied IPv6', async () => {
  const w = render(); await flushPromises(); await w.get('#local-ipv6-count').setValue(10000); await w.get('#local-ipv6-address').setValue('2604:2dc0:14d:9a09::12'); await w.get('form').trigger('submit'); await flushPromises()
  expect(mocks.batch).not.toHaveBeenCalled(); expect(mocks.create).toHaveBeenCalledWith(expect.objectContaining({ kind: 'local_ipv6', local_ipv6_address: '2604:2dc0:14d:9a09::12' })); expect(w.emitted('created')).toEqual([[1]])
 })
 it('stops and preserves completed count on a failed batch', async () => {
  mocks.batch.mockResolvedValueOnce(Array(200).fill({})).mockRejectedValueOnce(new Error('test failure'))
  const w = render(); await flushPromises(); await w.get('#local-ipv6-count').setValue(500); await w.get('form').trigger('submit'); await flushPromises()
  expect(mocks.batch).toHaveBeenCalledTimes(2); expect(w.get('[role=alert]').text()).toContain('200/500'); expect(w.emitted('created')).toBeUndefined()
 })
 it('blocks invalid addresses and unavailable agent', async () => {
  const w = render(); await flushPromises(); await w.get('#local-ipv6-address').setValue('127.0.0.1'); expect(w.get('button[type=submit]').attributes('disabled')).toBeDefined()
  mocks.status.mockResolvedValue({ enabled: false }); const off = render(); await flushPromises(); expect(off.get('button[type=submit]').attributes('disabled')).toBeDefined()
 })
 it('rejects mapped IPv4, zones, CIDRs and endpoint syntax', () => {
  for (const a of ['::ffff:192.0.2.1', '::ffff:c000:201', 'fe80::1%eth0', '2604::1/64', '[2604::1]:443', 'abc']) expect(isIPv6Literal(a)).toBe(false)
  expect(isIPv6Literal('2604:2dc0:14d:9a09::1234')).toBe(true)
 })
})
