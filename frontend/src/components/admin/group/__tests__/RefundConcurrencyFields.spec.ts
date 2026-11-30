import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import RefundConcurrencyFields from '../RefundConcurrencyFields.vue'
import { isValidRefundConcurrencyPercent } from '@/views/admin/groupsRefundConcurrency'

describe('RefundConcurrencyFields', () => {
  it('hides configuration while disabled and exposes a labelled switch', async () => {
    const wrapper = mount(RefundConcurrencyFields, {
      props: { enabled: false, percent: 90, idPrefix: 'refund' },
      global: { plugins: [createI18n({ legacy: false, locale: 'en', missingWarn: false })] }
    })
    expect(wrapper.find('input').exists()).toBe(false)
    const toggle = wrapper.get('[role="switch"]')
    expect(toggle.attributes('aria-checked')).toBe('false')
    expect(toggle.attributes('aria-labelledby')).toBe('refund-label')
    await toggle.trigger('click')
    expect(wrapper.emitted('update:enabled')).toEqual([[true]])
    await wrapper.setProps({ enabled: true })
    expect(wrapper.get<HTMLInputElement>('input').element.value).toBe('90')
    await wrapper.get('input').setValue('75')
    expect(wrapper.emitted('update:percent')).toEqual([[75]])
    await wrapper.setProps({ percent: '' })
    expect(wrapper.get('input').attributes('aria-invalid')).toBe('true')
    wrapper.unmount()
  })
  it('validates integer percentages without coercing blanks or strings', () => {
    for (const value of [0, -1, 101, 90.5, '', '90', null, NaN, Infinity]) {
      expect(isValidRefundConcurrencyPercent(value)).toBe(false)
    }
    for (const value of [1, 75, 90, 100]) expect(isValidRefundConcurrencyPercent(value)).toBe(true)
  })
})
