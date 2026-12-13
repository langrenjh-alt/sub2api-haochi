<template>
 <div v-if="states?.length" class="min-w-[10rem] space-y-2 text-xs">
  <div v-for="s in states" :key="s.group_id" class="space-y-0.5">
   <div class="font-medium text-gray-700 dark:text-dark-200">{{ s.group_name }}</div>
   <div :class="paused(s) ? 'text-red-600 dark:text-red-400' : 'text-gray-600 dark:text-dark-300'">
    {{ s.permanent ? t('admin.groups.rateLimitMonitor.permanent') : paused(s) ? t('admin.groups.rateLimitMonitor.paused') : t('admin.groups.rateLimitMonitor.monitoring') }}
   </div>
   <div class="text-gray-600 dark:text-dark-300">{{ t('admin.groups.rateLimitMonitor.count', { minutes: s.window_minutes, count: s.count >= s.threshold ? '≥' + s.count : s.count, threshold: s.threshold }) }}</div>
   <div v-if="!s.permanent && paused(s)">{{ t('admin.groups.rateLimitMonitor.until', { time: formatDateTime(s.paused_until!) }) }}</div>
   <div v-if="s.last_error_at" class="text-gray-500 dark:text-dark-400">{{ t('admin.groups.rateLimitMonitor.last', { time: formatDateTime(s.last_error_at) }) }}</div>
  </div>
  <button class="btn btn-secondary btn-sm" type="button" :disabled="resetting" @click="$emit('reset')">{{ t('admin.groups.rateLimitMonitor.reset') }}</button>
 </div>
 <span v-else class="text-xs text-gray-500 dark:text-dark-400">{{ t('admin.groups.rateLimitMonitor.off') }}</span>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { RateLimitMonitorState } from '@/types'
import { formatDateTime } from '@/utils/format'
const props = defineProps<{ states?: RateLimitMonitorState[]; resetting?: boolean; now: number }>()
defineEmits<{ reset: [] }>()
const { t } = useI18n()
// Parent clock also drives the table's other cooldowns.
function paused(s: RateLimitMonitorState) { return s.permanent || (!!s.paused_until && Date.parse(s.paused_until) > props.now) }
</script>
