import { beforeEach, describe, expect, it, vi } from 'vitest'
import { getSmartWS, updateSmartWS } from '../groups'
const { get, put } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get, put } }))
describe('group SmartWS API', () => {
  beforeEach(() => { get.mockReset(); put.mockReset() })
  it('reads the policy with a cancellable request', async () => {
    const controller = new AbortController(); get.mockResolvedValue({ data: { enabled: false, revision: 0 } })
    expect(await getSmartWS(12, { signal: controller.signal })).toEqual({ enabled: false, revision: 0 })
    expect(get).toHaveBeenCalledWith('/admin/groups/12/smart-ws', { signal: controller.signal })
  })
  it('persists false and the supplied revision without coercion', async () => {
    put.mockResolvedValue({ data: { enabled: false, revision: 9 } })
    expect(await updateSmartWS(12, { enabled: false, revision: 8 })).toEqual({ enabled: false, revision: 9 })
    expect(put).toHaveBeenCalledWith('/admin/groups/12/smart-ws', { enabled: false, revision: 8 })
  })
  it('preserves a conflict for the editor to resolve', async () => {
    const conflict = { status: 409, reason: 'GROUP_SMART_WS_CONFLICT' }; put.mockRejectedValue(conflict)
    await expect(updateSmartWS(12, { enabled: true, revision: 0 })).rejects.toBe(conflict)
    expect(put).toHaveBeenCalledTimes(1)
  })
})
