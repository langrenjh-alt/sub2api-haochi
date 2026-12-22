<template>
  <div class="flex flex-wrap items-center gap-2">
    <button type="button" role="switch" :aria-checked="account.schedulable"
      :aria-label="t('admin.accounts.schedulable')" :disabled="busy || automatic"
      :aria-describedby="stallGuard ? stallReasonId : undefined"
      :title="switchTitle"
      class="relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50 dark:focus:ring-offset-dark-800"
      :class="account.schedulable ? 'bg-primary-500 hover:bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'"
      @click="$emit('change', !account.schedulable)">
      <span class="pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out" :class="account.schedulable ? 'translate-x-4' : 'translate-x-0'" />
    </button>
    <template v-if="automatic">
      <span class="text-xs text-amber-700 dark:text-amber-300">
        {{ t('admin.accounts.schedulingControl.automatic') }}
        <template v-if="guard">
          <span class="block">Team 5x · 429 · {{ t('admin.team5x.guard.' + guard.rule + '_enabled') }}</span>
          <time class="block" :datetime="guard.paused_until">
            {{ t('admin.team5x.guard.until', { time: formatDateTime(guard.paused_until) }) }}
          </time>
        </template>
      </span>
      <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="$emit('change', false)">{{ t('admin.accounts.schedulingControl.manualOff') }}</button>
    </template>
    <span v-else-if="!account.schedulable && (!stallGuard || deprioritized)" class="text-xs text-gray-600 dark:text-dark-300">{{ t('admin.accounts.schedulingControl.manual') }}</span>
    <span
      v-if="stallGuard" :id="stallReasonId" class="text-xs"
      :class="deprioritized ? 'text-amber-700 dark:text-amber-300' : 'text-red-700 dark:text-red-300'"
      :title="stallRuleHint"
    >
      {{ t(deprioritized ? 'admin.accounts.schedulingControl.stallDeprioritized' : 'admin.accounts.schedulingControl.stallStopped') }}
      <span v-if="deprioritized && stallGuard.priority != null && stallGuard.concurrency != null" class="block tabular-nums">
        {{ t('admin.accounts.schedulingControl.stallLimits', { priority: stallGuard.priority, concurrency: stallGuard.concurrency }) }}
      </span>
      <span class="block tabular-nums">{{ stallGuard.rate }} · {{ stallGuard.hits }} / {{ stallGuard.total }}</span>
      <time class="block" :datetime="stallGuard.triggered_at">{{ formatDateTime(stallGuard.triggered_at) }}</time>
    </span>
    <button
      v-if="deprioritized" type="button" class="btn btn-secondary btn-sm" :disabled="busy"
      :aria-describedby="stallReasonId" :title="t('admin.accounts.schedulingControl.stallRestoreHint')" @click="$emit('restore')"
    >{{ t('admin.accounts.schedulingControl.stallRestore') }}</button>
  </div>
</template>
<script setup lang="ts">
import { computed, shallowRef, useId, watchEffect } from 'vue'
import { getStallRate } from '@/utils/accountScheduling'
import { formatDateTime } from '@/utils/format'
import { useI18n } from 'vue-i18n'
import type { Account } from '@/types'
const props = defineProps<{ account: Pick<Account, 'schedulable' | 'manual_schedulable' | 'extra' | 'rate_limit_monitor_until'>; busy?: boolean }>()
defineEmits<{ change: [value: boolean]; restore: [] }>()
const { t } = useI18n()
const automatic = computed(() => !props.account.schedulable && props.account.manual_schedulable === true)
const stallReasonId = useId()
const stallGuard = computed(() => {
  const { schedulable, manual_schedulable, extra } = props.account
  const hold = extra?.team5x_stall_guard
  if (hold?.group_id !== 2 || hold.resumed_at != null || hold.hits <= 0 ||
    typeof hold.triggered_at !== 'string' || !Number.isFinite(Date.parse(hold.triggered_at))) return null
  // An active priority reduction is independent of manual and temporary scheduling holds.
  if (hold.action !== 'deprioritize' && (
    (hold.action != null && hold.action !== 'pause') ||
    schedulable !== false || manual_schedulable !== false || hold.manual_off_at != null
  )) return null
  const rate = getStallRate(hold.hits, hold.total, hold.threshold)
  return rate && { ...hold, rate: rate.value }
})
const deprioritized = computed(() => stallGuard.value?.action === 'deprioritize')
const stallRuleHint = computed(() => {
  const hold = stallGuard.value
  if (!hold || hold.threshold == null || hold.min_samples == null || hold.consecutive == null) return undefined
  return t('admin.accounts.schedulingControl.stallRule', {
    threshold: hold.threshold, minimum: hold.min_samples, checks: hold.consecutive
  })
})
const switchTitle = computed(() => {
  if (automatic.value) return t('admin.accounts.schedulingControl.automaticHint')
  if (stallGuard.value && !deprioritized.value) return t('admin.accounts.schedulingControl.stallResumeHint')
  return props.account.schedulable ? t('admin.accounts.schedulableEnabled') : t('admin.accounts.schedulableDisabled')
})

const guard = shallowRef<NonNullable<Account['extra']>['team5x_429_guard']>()
watchEffect(onCleanup => {
  guard.value = undefined
  const hold = props.account.extra?.team5x_429_guard
  if (!automatic.value || hold?.group_id !== 2 || !props.account.rate_limit_monitor_until ||
    (hold.rule !== 'burst' && hold.rule !== 'sustained')) return
  const remaining = Math.min(Date.parse(props.account.rate_limit_monitor_until), Date.parse(hold.paused_until)) - Date.now()
  if (!(remaining > 0)) return
  guard.value = hold
  const expiry = window.setTimeout(() => { guard.value = undefined }, remaining)
  onCleanup(() => window.clearTimeout(expiry))
})
</script>
