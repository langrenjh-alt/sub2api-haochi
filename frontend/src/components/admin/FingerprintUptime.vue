<template>
  <div v-if="tracks?.length" class="mt-1.5 space-y-2">
    <div v-for="track in tracks" :key="track.group_id + ':' + track.model" class="min-w-32">
      <div class="flex items-baseline justify-between gap-2 text-xs" :title="track.group_name + ' · ' + track.model">
        <span class="max-w-48 truncate font-mono text-gray-700 dark:text-dark-200">{{ track.model }}</span>
        <span v-if="track.held" class="font-medium text-red-700 dark:text-red-300">{{ t(base + 'held') }}</span>
      </div>
      <div class="flex h-3 items-stretch gap-px" role="img" :aria-label="trackLabel(track)">
        <span v-for="i in (24 - track.history.length)" :key="'empty' + i" class="w-1 rounded-sm bg-gray-200 dark:bg-dark-600" />
        <span v-for="(p, i) in track.history" :key="i" class="w-1 rounded-sm" :class="colors[p.status]" :title="pointLabel(p)" />
      </div>
      <div class="text-[11px] text-gray-600 dark:text-dark-300" :title="trackLabel(track)">
        {{ track.group_name }} · {{ track.history.length ? t(base + track.history[track.history.length - 1].status) : t(base + 'pending') }}
      </div>
      <details v-if="track.history.length" class="max-w-60 text-[11px] text-gray-600 dark:text-dark-300">
        <summary class="cursor-pointer">{{ t(base + 'history') }}</summary>
        <ol class="mt-1 space-y-1"><li v-for="(p, i) in [...track.history].reverse()" :key="i">{{ pointLabel(p) }}</li></ol>
      </details>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { FingerprintPoint, FingerprintTrack } from '@/types'
defineProps<{ tracks?: FingerprintTrack[] }>()
const { t, te, locale } = useI18n()
const base = 'admin.groups.fingerprint.'
const colors = { pass: 'bg-emerald-600 dark:bg-emerald-400', fail: 'bg-red-600 dark:bg-red-400', unknown: 'bg-amber-500 dark:bg-amber-300' }
function pointLabel(p: FingerprintPoint) {
  const key = base + 'reason.' + p.reason
  const reason = te(key) ? t(key) : p.reason.replace(/^http_/, 'HTTP ')
  return [new Date(p.at).toLocaleString(locale.value), t(base + p.status), reason, p.attempts != null ? t(base + 'attempts', { count: p.attempts }) : '', p.prediction,
    p.confidence == null ? '' : (p.confidence * 100).toFixed(1) + '%'].filter(Boolean).join(' · ')
}
function trackLabel(track: FingerprintTrack) {
  return [t(base + 'title'), track.group_name, track.model, track.history.length ? pointLabel(track.history[track.history.length - 1]) : t(base + 'pending')].join(' · ')
}
</script>
