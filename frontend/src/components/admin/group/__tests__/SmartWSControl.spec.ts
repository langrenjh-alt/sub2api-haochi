import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import SmartWSControl from '../SmartWSControl.vue'

const { getSmartWS, updateSmartWS } = vi.hoisted(() => ({ getSmartWS: vi.fn(), updateSmartWS: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { groups: { getSmartWS, updateSmartWS } } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const create = () => mount(SmartWSControl, { props: { groupId: 42 } })
type Control = { save: () => Promise<boolean> }
const save = (wrapper: ReturnType<typeof create>) => (wrapper.vm as unknown as Control).save()
function deferred<T>() { let resolve!: (value: T) => void; let reject!: (reason: unknown) => void; const promise = new Promise<T>((a, b) => { resolve = a; reject = b }); return { promise, resolve, reject } }

describe('SmartWSControl', () => {
  beforeEach(() => {
    getSmartWS.mockReset().mockResolvedValue({ enabled: false, revision: 0 })
    updateSmartWS.mockReset().mockResolvedValue({ enabled: true, revision: 1 })
  })

  it('shows loading rather than pretending the stored value is off', async () => {
    const read = deferred<{ enabled: boolean; revision: number }>(); getSmartWS.mockReturnValue(read.promise)
    const wrapper = create(); await wrapper.vm.$nextTick()
    expect(wrapper.get('[role="switch"]').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('admin.groups.smartWS.loading')
    expect(wrapper.text()).not.toContain('admin.groups.smartWS.savedDisabled')
    read.resolve({ enabled: true, revision: 4 }); await flushPromises()
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('true')
    expect(wrapper.text()).toContain('admin.groups.smartWS.savedEnabled')
    expect(updateSmartWS).not.toHaveBeenCalled(); wrapper.unmount()
  })

  it('keeps unchanged default-off without creating a settings row', async () => {
    const wrapper = create(); await flushPromises()
    expect(await save(wrapper)).toBe(true)
    expect(updateSmartWS).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('admin.groups.smartWS.savedDisabled'); wrapper.unmount()
  })

  it('marks edits unsaved and sends the exact revision only on save', async () => {
    getSmartWS.mockResolvedValue({ enabled: false, revision: 8 }); updateSmartWS.mockResolvedValue({ enabled: true, revision: 9 })
    const wrapper = create(); await flushPromises(); await wrapper.get('[role="switch"]').trigger('click')
    expect(wrapper.text()).toContain('admin.groups.smartWS.unsaved'); expect(updateSmartWS).not.toHaveBeenCalled()
    expect(await save(wrapper)).toBe(true)
    expect(updateSmartWS).toHaveBeenCalledWith(42, { enabled: true, revision: 8 })
    expect(wrapper.text()).toContain('admin.groups.smartWS.savedEnabled'); wrapper.unmount()
  })

  it('saves false when disabling a previously enabled policy', async () => {
    getSmartWS.mockResolvedValue({ enabled: true, revision: 3 }); updateSmartWS.mockResolvedValue({ enabled: false, revision: 4 })
    const wrapper = create(); await flushPromises(); await wrapper.get('[role="switch"]').trigger('click'); expect(await save(wrapper)).toBe(true)
    expect(updateSmartWS).toHaveBeenCalledWith(42, { enabled: false, revision: 3 }); wrapper.unmount()
  })

  it('deduplicates pending saves and displays saving feedback', async () => {
    const write = deferred<{ enabled: boolean; revision: number }>(); updateSmartWS.mockReturnValue(write.promise)
    const wrapper = create(); await flushPromises(); await wrapper.get('[role="switch"]').trigger('click')
    const first = save(wrapper); const second = save(wrapper); await wrapper.vm.$nextTick()
    expect(first).toBe(second); expect(updateSmartWS).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[role="switch"]').attributes('disabled')).toBeDefined(); expect(wrapper.text()).toContain('admin.groups.smartWS.saving')
    write.resolve({ enabled: true, revision: 1 }); expect(await first).toBe(true); await flushPromises(); wrapper.unmount()
  })

  it('keeps failed reads unknown and permits an explicit retry', async () => {
    getSmartWS.mockRejectedValueOnce({ status: 503, message: 'read unavailable' }).mockResolvedValue({ enabled: true, revision: 2 })
    const wrapper = create(); await flushPromises()
    expect(wrapper.text()).toContain('read unavailable'); expect(wrapper.text()).toContain('admin.groups.smartWS.loadFailed')
    expect(wrapper.get('[role="switch"]').attributes('disabled')).toBeDefined(); expect(await save(wrapper)).toBe(false)
    await wrapper.get('[data-testid="smart-ws-reload"]').trigger('click'); await flushPromises()
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('true'); expect(updateSmartWS).not.toHaveBeenCalled(); wrapper.unmount()
  })

  it('retains the desired value and reports a failed save without a success state', async () => {
    updateSmartWS.mockRejectedValue({ status: 503, message: 'write unavailable' })
    const wrapper = create(); await flushPromises(); await wrapper.get('[role="switch"]').trigger('click')
    expect(await save(wrapper)).toBe(false); await flushPromises()
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('true')
    expect(wrapper.text()).toContain('write unavailable'); expect(wrapper.text()).toContain('admin.groups.smartWS.saveFailed'); wrapper.unmount()
  })

  it('reloads a 409 conflict and never silently overwrites the other administrator', async () => {
    getSmartWS.mockResolvedValueOnce({ enabled: false, revision: 0 }).mockResolvedValue({ enabled: true, revision: 7 })
    updateSmartWS.mockRejectedValueOnce({ status: 409 }).mockResolvedValue({ enabled: false, revision: 8 })
    const wrapper = create(); await flushPromises(); await wrapper.get('[role="switch"]').trigger('click')
    expect(await save(wrapper)).toBe(false); await flushPromises()
    expect(getSmartWS).toHaveBeenCalledTimes(2); expect(updateSmartWS).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('admin.groups.smartWS.conflict')
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('true')
    await wrapper.get('[role="switch"]').trigger('click'); expect(await save(wrapper)).toBe(true)
    expect(updateSmartWS).toHaveBeenLastCalledWith(42, { enabled: false, revision: 7 }); wrapper.unmount()
  })

  it('does not use a stale response after switching groups', async () => {
    const old = deferred<{ enabled: boolean; revision: number }>(); getSmartWS.mockReturnValueOnce(old.promise).mockResolvedValue({ enabled: false, revision: 2 })
    const wrapper = create(); const signal = getSmartWS.mock.calls[0][1].signal as AbortSignal
    await wrapper.setProps({ groupId: 99 }); await flushPromises(); old.resolve({ enabled: true, revision: 90 }); await flushPromises()
    expect(signal.aborted).toBe(true); expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('false')
    updateSmartWS.mockResolvedValue({ enabled: true, revision: 3 }); await wrapper.get('[role="switch"]').trigger('click'); expect(await save(wrapper)).toBe(true)
    expect(updateSmartWS).toHaveBeenCalledWith(99, { enabled: true, revision: 2 }); wrapper.unmount()
  })

  it('aborts a read when the editor is closed', async () => {
    const read = deferred<{ enabled: boolean; revision: number }>(); getSmartWS.mockReturnValue(read.promise)
    const wrapper = create(); const signal = getSmartWS.mock.calls[0][1].signal as AbortSignal
    wrapper.unmount(); expect(signal.aborted).toBe(true); read.resolve({ enabled: true, revision: 1 }); await flushPromises(); expect(updateSmartWS).not.toHaveBeenCalled()
  })

  it.each([{ enabled: 'false', revision: 0 }, { enabled: false, revision: -1 }, { enabled: false, revision: 0.5 }])('rejects malformed read values instead of assuming off: %j', async value => {
    getSmartWS.mockResolvedValue(value); const wrapper = create(); await flushPromises()
    expect(wrapper.text()).toContain('admin.groups.smartWS.invalidResponse'); expect(await save(wrapper)).toBe(false); expect(updateSmartWS).not.toHaveBeenCalled(); wrapper.unmount()
  })

  it('does not mark an invalid write response as saved', async () => {
    updateSmartWS.mockResolvedValue({ enabled: false, revision: 1 }); const wrapper = create(); await flushPromises(); await wrapper.get('[role="switch"]').trigger('click')
    expect(await save(wrapper)).toBe(false); expect(wrapper.text()).toContain('admin.groups.smartWS.invalidResponse'); wrapper.unmount()
  })

  it('keeps the control disabled during the parent group submission', async () => {
    const wrapper = create(); await flushPromises(); await wrapper.setProps({ disabled: true })
    expect(wrapper.get('[role="switch"]').attributes('disabled')).toBeDefined(); expect(wrapper.get('label').attributes('for')).toBe(wrapper.get('[role="switch"]').attributes('id')); wrapper.unmount()
  })
})
