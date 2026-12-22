<template>
  <dl
    class="grid min-w-[8.75rem] grid-cols-[1fr_auto] items-center gap-x-2 gap-y-0.5 whitespace-nowrap text-xs"
    :aria-busy="loading"
  >
    <template v-for="row in rows" :key="row.key">
      <dt class="text-left text-gray-500 dark:text-gray-400">
        <HelpTooltip
          class="!ml-0" :content="error || row.hint"
          :width-class="row.key === 'stall' ? 'w-80 max-w-[calc(100vw-1rem)]' : undefined"
        >
          <template #trigger="{ id, open, close }">
            <button
              type="button"
              class="inline-flex cursor-help items-center gap-0.5 rounded-sm hover:text-primary-600 focus-visible:ring-2 focus-visible:ring-primary-500 dark:hover:text-primary-400"
              :aria-describedby="id"
              @focus="open"
              @click.stop="open"
              @blur="close"
            >
              {{ row.label }}
              <Icon v-if="row.key !== 'tps'" name="infoCircle" size="xs" aria-hidden="true" />
            </button>
          </template>
          <template v-if="row.key === 'stall' && !error" #default>
            <p class="mb-1 font-semibold" :class="stall.titleColor">
              {{ t('admin.accounts.metrics.stallTitle', { rate: row.value }) }}
            </p>
            <p class="whitespace-pre-line tabular-nums">{{ row.hint }}</p>
            <p class="mt-1 text-gray-200">{{ t('admin.accounts.metrics.stallDefinition') }}</p>
            <p class="mt-1 text-gray-200">{{ t('admin.accounts.metrics.stallGuard') }}</p>
            <p v-if="stallGuard?.enabled" class="mt-1 text-gray-200">
              {{ t('admin.accounts.metrics.stallRule', {
                minimum: stallGuard.min_samples, threshold: stallGuard.threshold, checks: stallGuard.consecutive,
                action: t('admin.accounts.metrics.' + stallGuard.action)
              }) }}
            </p>
            <p v-else-if="stallGuard" class="mt-1 text-gray-200">{{ t('admin.accounts.metrics.stallDisabled') }}</p>
          </template>
        </HelpTooltip>
      </dt>
      <dd class="text-right font-mono font-medium tabular-nums" :class="row.color">
        <span
          v-if="loading && !metrics"
          class="ml-auto block h-3 w-12 animate-pulse rounded bg-gray-200 dark:bg-gray-700"
        ></span>
        <template v-else>{{ row.value }}</template>
      </dd>
    </template>
  </dl>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import Icon from '@/components/icons/Icon.vue'
import type { AccountErrorCounts, AccountMetrics } from '@/types'
import type { Team5xStallGuard } from '@/api/admin/team5x'
import { getStallRate } from '@/utils/accountScheduling'

const props = defineProps<{
  metrics?: AccountMetrics | null
  showStall?: boolean
  stallGuard?: Team5xStallGuard | null
  loading?: boolean
  error?: string | null
}>()
const { t } = useI18n()

const green = 'text-emerald-600 dark:text-emerald-400'
const amber = 'text-amber-600 dark:text-amber-400'
const orange = 'text-orange-600 dark:text-orange-400'
const red = 'text-red-600 dark:text-red-400'
const missing = { value: '—', color: 'text-gray-400 dark:text-gray-500' }

function average(value: number | null | undefined, unit: string, low: number, high: number) {
  if (value == null || !Number.isFinite(value) || value < 0 || (unit === '%' && value > 100)) {
    return missing
  }
  return {
    value: value.toFixed(1) + unit,
    color: value >= high ? green : value >= low ? amber : red
  }
}

function errorRate(counts: AccountErrorCounts | null | undefined, period: string) {
  const hint = period + ' ' + t('admin.accounts.metrics.errorRateHint')
  if (
    !counts || !Number.isSafeInteger(counts.total) || !Number.isSafeInteger(counts.failed) ||
    counts.total <= 0 || counts.failed < 0 || counts.failed > counts.total
  ) {
    return { ...missing, hint: hint + ' ' + t('admin.accounts.metrics.unavailable') }
  }
  const { failed, total } = counts
  const rate = (failed / total) * 100
  return {
    value: rate.toFixed(1) + '%',
    color: rate >= 20 ? red : rate >= 10 ? orange : rate >= 5 ? amber : green,
    hint: hint + ' ' + t('admin.accounts.metrics.samples', { failed, total })
  }
}

const stall = computed(() => {
  const stats = props.error ? null : props.metrics?.stall_10m
  const rule = props.stallGuard?.enabled ? props.stallGuard : null
  const rate = stats && getStallRate(stats.hits, stats.total, rule?.threshold)
  if (!stats || !rate) {
    return { ...missing, titleColor: 'text-gray-300', hint: t('admin.accounts.metrics.unavailable') }
  }
  const { hits, total, last_at, median_tail_ms } = stats
  const lines = [t('admin.accounts.metrics.stallSamples', { hits, total })]
  if (hits > 0) {
    const last = last_at ? Date.parse(last_at) : NaN
    if (Number.isFinite(last)) {
      const time = new Date(last).toLocaleTimeString('en-GB', { timeZone: 'Asia/Shanghai', hourCycle: 'h23' })
      lines.push(t('admin.accounts.metrics.stallLast', { time }))
    }
    if (median_tail_ms != null && Number.isFinite(median_tail_ms) && median_tail_ms >= 0) {
      lines.push(t('admin.accounts.metrics.stallMedian', { seconds: (median_tail_ms / 1000).toFixed(3) }))
    }
  }
  // Preserve the 20-sample display floor unless a rule can act on fewer samples.
  const minimum = Math.min(20, rule?.min_samples ?? 20)
  if (total < minimum) {
    lines.push(t('admin.accounts.metrics.stallInsufficient', { minimum }))
    return { ...missing, titleColor: 'text-gray-300', hint: lines.join('\n') }
  }
  const { value, warn } = rate
  const critical = rule && total >= rule.min_samples && rate.aboveThreshold
  const badge = ' justify-self-end rounded px-1 -mr-1 font-semibold'
  return {
    value,
    color: critical ? red + badge + ' bg-red-50 dark:bg-red-900/30'
      : warn ? amber + badge + ' bg-amber-50 dark:bg-amber-900/30' : green,
    titleColor: critical ? 'text-red-300' : warn ? 'text-amber-300' : 'text-emerald-300',
    hint: lines.join('\n')
  }
})

const rows = computed(() => {
  const metrics = props.error ? null : props.metrics
  const result = [
    {
      key: 'tps',
      label: t('admin.accounts.metrics.avgTps'),
      hint: t('admin.accounts.metrics.avgTpsHint'),
      ...average(metrics?.avg_tps, ' t/s', 10, 30)
    },
    {
      key: 'cache',
      label: t('admin.accounts.metrics.cacheHit'),
      hint: t('admin.accounts.metrics.cacheHitHint'),
      ...average(metrics?.cache_hit_pct, '%', 40, 70)
    },
    {
      key: 'errors5m',
      label: t('admin.accounts.metrics.errors5m'),
      ...errorRate(metrics?.errors_5m, t('admin.accounts.metrics.errors5mHint'))
    },
    {
      key: 'errorsToday',
      label: t('admin.accounts.metrics.errorsToday'),
      ...errorRate(metrics?.errors_today, t('admin.accounts.metrics.errorsTodayHint'))
    }
  ]
  if (props.showStall || props.metrics?.stall_10m != null) {
    result.push({ key: 'stall', label: t('admin.accounts.metrics.stallRate'), ...stall.value })
  }
  return result
})
</script>
