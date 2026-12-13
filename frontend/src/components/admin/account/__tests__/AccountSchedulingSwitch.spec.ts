import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import AccountSchedulingSwitch from '../AccountSchedulingSwitch.vue'
const global = { plugins: [createI18n({ legacy: false, locale: 'en', missingWarn: false, fallbackWarn: false, messages: { en: {} } })] }
describe('manual scheduling intent and effective switch', () => {
 it('shows automatic off and permits explicit manual close', async () => {
  const w = mount(AccountSchedulingSwitch, { props: { account: { schedulable: false, manual_schedulable: true } }, global })
  expect(w.get('[role="switch"]').attributes('aria-checked')).toBe('false')
  expect(w.get<HTMLButtonElement>('[role="switch"]').element.disabled).toBe(true)
  expect(w.text()).toContain('automatic')
  await w.findAll('button')[1].trigger('click')
  expect(w.emitted('change')?.[0]).toEqual([false])
 })
 it('keeps manual off distinguishable and can re-allow monitoring', async () => {
  const w = mount(AccountSchedulingSwitch, { props: { account: { schedulable: false, manual_schedulable: false } }, global })
  expect(w.text()).toContain('manual')
  expect(w.findAll('button')).toHaveLength(1)
  await w.get('[role="switch"]').trigger('click')
  expect(w.emitted('change')?.[0]).toEqual([true])
 })
 it('turns an enabled account into manual off', async () => {
  const w = mount(AccountSchedulingSwitch, { props: { account: { schedulable: true, manual_schedulable: true } }, global })
  await w.get('[role="switch"]').trigger('click')
  expect(w.emitted('change')?.[0]).toEqual([false])
 })
})
