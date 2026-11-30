import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import IPRotationFields from '../IPRotationFields.vue'
import IPRotationControl from '../IPRotationControl.vue'
import { ipRotationDefaults, ipRotationPayload } from '@/views/admin/groupIPRotation'

const global = { plugins: [createI18n({ legacy: false, locale: 'en', missingWarn: false, fallbackWarn: false, messages: { en: {} } })] }
describe('group IP rotation', () => {
  it('defaults off and edits interval and strategy without mutating its input', async () => {
    const initial = ipRotationDefaults()
    const wrapper = mount(IPRotationFields, { props: { modelValue: initial, prefix: 'rotation' }, global })
    expect(wrapper.find('input').exists()).toBe(false)
    await wrapper.get('#rotation-toggle').trigger('click')
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([{ ...initial, enabled: true }])
    await wrapper.setProps({ modelValue: { ...initial, enabled: true } })
    await wrapper.get('#rotation-interval').setValue('17')
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([{ ...initial, enabled: true, interval_minutes: 17 }])
    await wrapper.get('#rotation-strategy').setValue('least_used')
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([{ ...initial, enabled: true, strategy: 'least_used' }])
    expect(initial).toEqual({ enabled: false, interval_minutes: 30, strategy: 'random' })
  })

  it('validates finite integral minutes and strategy on enabled and disabled policies', () => {
    const initial = ipRotationDefaults()
    expect(ipRotationPayload({ ...initial, interval_minutes: 10080, strategy: 'least_used' })).toEqual({ ...initial, interval_minutes: 10080, strategy: 'least_used' })
    for (const minutes of [0, -1, 1.5, 10081, NaN, Infinity]) {
      expect(ipRotationPayload({ ...initial, interval_minutes: minutes })).toBeNull()
      expect(ipRotationPayload({ ...initial, enabled: true, interval_minutes: minutes })).toBeNull()
    }
    expect(ipRotationPayload({ ...initial, strategy: 'other' as never })).toBeNull()
    expect(ipRotationDefaults()).not.toBe(ipRotationDefaults())
  })

  it('saves full policies directly from the list and disables changes while saving', async () => {
    const initial = { ...ipRotationDefaults(), enabled: true, interval_minutes: 9, strategy: 'least_used' as const }
    const wrapper = mount(IPRotationControl, { props: { modelValue: initial, prefix: 'cell', groupName: 'Alpha', pending: false }, global })
    const toggle = wrapper.get('#cell-toggle')
    expect(toggle.attributes('aria-label')).toContain('Alpha')
    await toggle.trigger('click')
    expect(wrapper.emitted('save')?.at(-1)).toEqual([{ ...initial, enabled: false }])
    await wrapper.get('#cell-settings-interval').setValue('15')
    await wrapper.get('#cell-settings-strategy').setValue('random')
    await wrapper.get('details button').trigger('click')
    expect(wrapper.emitted('save')?.at(-1)).toEqual([{ ...initial, interval_minutes: 15, strategy: 'random' }])
    await wrapper.setProps({ pending: true })
    expect(toggle.attributes('disabled')).toBeDefined()
    expect(wrapper.get('details button').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[role="status"]').text()).toBe('admin.groups.ipRotation.saving')
  })
})
