import { afterEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh/admin/accounts'
import en from '@/i18n/locales/en/admin/accounts'
import type { AccountMetrics } from '@/types'
import type { Team5xStallGuard } from '@/api/admin/team5x'
import AccountMetricsCell from '../AccountMetricsCell.vue'

enableAutoUnmount(afterEach)

const example = {
  avg_tps: 27.41,
  cache_hit_pct: 63.7,
  errors_5m: { failed: 3, total: 13 },
  errors_today: { failed: 4, total: 23 }
}

const stallGuard: Team5xStallGuard = {
  enabled: true, threshold: 40, min_samples: 50, consecutive: 3, action: 'deprioritize', priority: 2, concurrency: 50
}
function mountCell(metrics?: AccountMetrics | null, locale = 'zh', rule?: Team5xStallGuard) {
  const i18n = createI18n({ legacy: false, locale, messages: { zh: { admin: zh }, en: { admin: en } } })
  return mount(AccountMetricsCell, { attachTo: document.body, props: { metrics, stallGuard: rule }, global: { plugins: [i18n] } })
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

  it('appends the 10-minute stall rate with match details on hover and click', async () => {
    const wrapper = mountCell({
      ...example,
      stall_10m: { total: 373, hits: 97, last_at: '2026-12-22T04:54:47Z', median_tail_ms: 152 }
    }, 'zh', stallGuard)
    expect(wrapper.findAll('dt').map(node => node.text())).toEqual(['平均 TPS', '平均缓存', '5分错误率', '总错误率', '疑似憋字率'])
    expect(wrapper.findAll('dd').map(node => node.text())).toEqual(['27.4 t/s', '63.7%', '23.1%', '17.4%', '26.0%'])
    const button = wrapper.findAll('dt button')[4]
    const tip = document.getElementById(button.attributes('aria-describedby'))!
    await wrapper.findAll('dt .group')[4].trigger('mouseenter')
    expect(tip.style.display).not.toBe('none')
    for (const detail of [
      '近 10 分钟', '26.0%', '97 / 373', '12:54:47', '北京时间 UTC+8', '0.152 秒',
      '含保护期', '只属于 Team 5x（分组 #2）', '至少 50 条', '超过 40%', '连续 3 次', '降低优先级并限制并发',
      '首次导入 9L9 后前 10 分钟', '手动恢复后只计新请求'
    ]) {
      expect(tip.textContent).toContain(detail)
    }
    await wrapper.findAll('dt .group')[4].trigger('mouseleave')
    expect(tip.style.display).toBe('none')
    await button.trigger('click')
    expect(tip.style.display).not.toBe('none')
  })

  it.each([
    [19, 19, '—', 'gray-400'],
    [20, 0, '0.0%', 'emerald-600'],
    [20, 4, '20.0%', 'emerald-600'],
    [26, 5, '19.2%', 'emerald-600'],
    [25, 5, '20.0%', 'amber-600'],
    [20, 6, '30.0%', 'amber-600'],
    [1003, 301, '>30%', 'red-600'],
    [20, 7, '35.0%', 'red-600'],
    [20, 10, '50.0%', 'red-600']
  ] as const)('colors the stall rate for %i samples with %i hits', (total, hits, display, color) => {
    const wrapper = mountCell({ stall_10m: { total, hits } }, 'zh', { ...stallGuard, threshold: 30, min_samples: 20 })
    const rate = wrapper.findAll('dd')[4]
    expect(rate.text()).toBe(display)
    expect(rate.classes()).toContain('text-' + color)
  })

  it('uses the configured minimum and strict percentage, with no fixed red threshold when disabled or unavailable', async () => {
    const wrapper = mountCell({ stall_10m: { total: 50, hits: 20 } }, 'zh', stallGuard)
    const red = () => wrapper.findAll('dd')[4].classes().includes('text-red-600')
    expect(red()).toBe(false)
    await wrapper.setProps({ metrics: { stall_10m: { total: 50, hits: 21 } } })
    expect(red()).toBe(true)
    await wrapper.setProps({ metrics: { stall_10m: { total: 49, hits: 21 } } })
    expect(red()).toBe(false)
    await wrapper.setProps({ stallGuard: { ...stallGuard, enabled: false } })
    expect(red()).toBe(false)
    expect(document.body.textContent).toContain(zh.accounts.metrics.stallDisabled)
    await wrapper.setProps({ stallGuard: null })
    expect(red()).toBe(false)
    expect(document.body.textContent).not.toContain('超过 30%')
    await wrapper.setProps({ metrics: { stall_10m: { total: 5, hits: 1 } }, stallGuard: { ...stallGuard, min_samples: 5, threshold: 10 } })
    expect(red()).toBe(true)
    expect(wrapper.findAll('dd')[4].text()).toBe('20.0%')
  })

  it('keeps small sample counts visible and omits invalid hit details', () => {
    const wrapper = mountCell({
      stall_10m: { total: 9, hits: 8, last_at: 'bad date', median_tail_ms: -1 }
    }, 'en', { ...stallGuard, action: 'pause' })
    expect(wrapper.findAll('dt')[4].text()).toBe('Suspected stalls')
    expect(document.body.textContent).toContain('8 / 9 requests matched')
    expect(document.body.textContent).toContain('At least 20 samples')
    expect(document.body.textContent).toContain('exclusively to Team 5x')
    expect(document.body.textContent).toContain('above 40%')
    expect(document.body.textContent).toContain('stop scheduling')
    expect(document.body.textContent).toContain('first import into 9L9')
    expect(document.body.textContent).toContain('only new requests count')
    expect(document.body.textContent).not.toContain('Last match')
    expect(document.body.textContent).not.toContain('Median time')
  })

  it('shows a placeholder on eligible accounts when stall metrics are absent or invalid', async () => {
    const wrapper = mountCell({ stall_10m: null })
    expect(wrapper.findAll('dd')).toHaveLength(4)
    await wrapper.setProps({ showStall: true })
    expect(wrapper.findAll('dd')[4].text()).toBe('—')
    await wrapper.setProps({ metrics: { stall_10m: { total: 20, hits: 21 } } })
    expect(wrapper.findAll('dd')[4].text()).toBe('—')
    await wrapper.setProps({ metrics: { stall_10m: { total: 20, hits: 9 } }, error: 'Failed' })
    expect(wrapper.findAll('dd')[4].text()).toBe('—')
    expect(document.body.textContent).not.toContain('9 / 20')
  })
})
