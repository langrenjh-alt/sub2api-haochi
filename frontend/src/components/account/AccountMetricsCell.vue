<template>
  <dl
    class="grid min-w-[8.75rem] grid-cols-[1fr_auto] items-center gap-x-2 gap-y-0.5 whitespace-nowrap text-xs"
    :aria-busy="loading"
  >
    <template v-for="row in rows" :key="row.key">
      <dt class="text-left text-gray-500 dark:text-gray-400">
        <HelpTooltip class="!ml-0" :content="error || row.hint">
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

const props = defineProps<{
  metrics?: AccountMetrics | null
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

const rows = computed(() => {
  const metrics = props.error ? null : props.metrics
  return [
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
})
</script>
