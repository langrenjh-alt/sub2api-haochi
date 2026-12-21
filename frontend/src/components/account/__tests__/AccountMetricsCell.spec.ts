import { afterEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh/admin/accounts'
import en from '@/i18n/locales/en/admin/accounts'
import type { AccountMetrics } from '@/types'
import AccountMetricsCell from '../AccountMetricsCell.vue'

enableAutoUnmount(afterEach)

const example = {
  avg_tps: 27.41,
  cache_hit_pct: 63.7,
  errors_5m: { failed: 3, total: 13 },
  errors_today: { failed: 4, total: 23 }
}

function mountCell(metrics?: AccountMetrics | null, locale = 'zh') {
  const i18n = createI18n({ legacy: false, locale, messages: { zh: { admin: zh }, en: { admin: en } } })
  return mount(AccountMetricsCell, { attachTo: document.body, props: { metrics }, global: { plugins: [i18n] } })
}

describe('AccountMetricsCell', () => {
  it('renders the four metrics in order with one decimal and matching severity colors', () => {
    const wrapper = mountCell(example)
    expect(wrapper.findAll('dt').map(node => node.text())).toEqual(['平均 TPS', '平均缓存', '5分错误率', '总错误率'])
    expect(wrapper.findAll('dt svg')).toHaveLength(3)
    const values = wrapper.findAll('dd')
    expect(values.map(node => node.text())).toEqual(['27.4 t/s', '63.7%', '23.1%', '17.4%'])
    for (const [index, color] of ['amber', 'amber', 'red', 'orange'].entries()) {
      expect(values[index].classes()).toEqual(expect.arrayContaining([
        'text-right', 'font-mono', 'text-' + color + '-600', 'dark:text-' + color + '-400'
      ]))
    }
  })

  it('distinguishes zero from unavailable, invalid and unmonitored samples', async () => {
    const wrapper = mountCell()
    const values = () => wrapper.findAll('dd').map(node => node.text())
    expect(values()).toEqual(['—', '—', '—', '—'])
    await wrapper.setProps({ metrics: { avg_tps: null, cache_hit_pct: 0, errors_5m: { failed: 0, total: 1 }, errors_today: null } })
    expect(values()).toEqual(['—', '0.0%', '0.0%', '—'])
    expect(wrapper.findAll('dd')[2].classes()).toContain('text-emerald-600')
    await wrapper.setProps({ metrics: {
      avg_tps: NaN, cache_hit_pct: 101, errors_5m: { failed: 0, total: 0 }, errors_today: { failed: 2, total: 1 }
    } })
    expect(values()).toEqual(['—', '—', '—', '—'])
    expect(wrapper.find('.text-red-600').exists()).toBe(false)
    await wrapper.setProps({ metrics: null, loading: true })
    expect(wrapper.findAll('.animate-pulse')).toHaveLength(4)
    await wrapper.setProps({ metrics: example, error: 'Failed', loading: false })
    expect(values()).toEqual(['—', '—', '—', '—'])
  })

  it('describes the formulas and both sample windows on hover and keyboard focus', async () => {
    const wrapper = mountCell(example)
    const buttons = wrapper.findAll('button')
    const tips = buttons.map(button => document.getElementById(button.attributes('aria-describedby'))!)
    expect(new Set(tips).size).toBe(4)
    expect(tips[0].textContent).toContain('首个 Token')
    expect(tips[1].textContent).toContain('缓存创建')
    expect(tips[2].textContent).toContain('最近 5 分钟')
    expect(tips[2].textContent).toContain('3 / 13')
    expect(tips[3].textContent).toContain('今日零点')
    expect(tips[3].textContent).toContain('4 / 23')
    expect(tips[3].textContent).toContain('本地排队')
    await wrapper.findAll('dt .group')[1].trigger('mouseenter')
    expect(tips[1].style.display).not.toBe('none')
    await wrapper.findAll('dt .group')[1].trigger('mouseleave')
    expect(tips[1].style.display).toBe('none')
    await buttons[2].trigger('focus')
    expect(tips[2].style.display).not.toBe('none')
    await buttons[2].trigger('keydown', { key: 'Escape' })
    expect(tips[2].style.display).toBe('none')
    await buttons[3].trigger('focus')
    await buttons[3].trigger('blur')
    expect(tips[3].style.display).toBe('none')
  })

  it('localizes sample counts and handles thresholds in both directions', () => {
    const wrapper = mountCell({
      avg_tps: 30, cache_hit_pct: 70, errors_5m: { failed: 1, total: 20 }, errors_today: { failed: 1, total: 5 }
    }, 'en')
    expect(wrapper.findAll('dd.text-emerald-600')).toHaveLength(2)
    expect(wrapper.get('dd.text-amber-600').text()).toBe('5.0%')
    expect(wrapper.get('dd.text-red-600').text()).toBe('20.0%')
    expect(document.body.textContent).toContain('1 failed out of 20')
  })
})
