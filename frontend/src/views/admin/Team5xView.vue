<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-5 text-gray-900 dark:text-gray-100">
      <header class="flex flex-wrap items-center justify-between gap-3">
        <div class="space-y-1">
          <h1 class="text-xl font-semibold lg:hidden">{{ t('admin.team5x.title') }}</h1>
          <div class="flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-dark-300">
            <template v-if="snapshot">
              <span class="rounded-md bg-gray-100 px-2 py-1 font-medium dark:bg-dark-700">
                {{ t('admin.team5x.group', { id: snapshot.group_id }) }}
              </span>
              <span>{{ t('admin.team5x.updated', { time: time(snapshot.generated_at, true) }) }}</span>
            </template>
            <span>{{ t('admin.team5x.auto') }}</span>
          </div>
        </div>
        <button class="btn btn-secondary gap-2" type="button" :disabled="loading" @click="load">
          <Icon name="refresh" size="sm" :class="{ 'motion-safe:animate-spin': loading }" />
          {{ t('admin.team5x.refresh') }}
        </button>
      </header>

      <section v-if="failed || stale" role="alert" class="card flex items-center gap-3 p-5 text-amber-800 dark:text-amber-300">
        <Icon name="exclamationTriangle" class="shrink-0" />
        {{ failed ? t('admin.team5x.failed') : t('admin.team5x.stale') }}
      </section>
      <p v-else-if="!snapshot" class="card p-6 text-sm" role="status">{{ t('common.loading') }}</p>
      <template v-else>
        <section
          class="card overflow-hidden"
          :class="urgent ? 'border-rose-300 dark:border-rose-800' : ''"
          :role="urgent ? 'alert' : 'status'"
        >
          <div class="grid gap-5 p-5 tabular-nums sm:grid-cols-2 sm:p-6 lg:grid-cols-3">
            <div class="sm:col-span-2 lg:col-span-1">
              <div class="flex flex-wrap items-center gap-2">
                <h2 class="text-sm font-medium">{{ t('admin.team5x.replenish') }}</h2>
                <span class="rounded-full px-2 py-0.5 text-xs font-semibold" :class="statusClass">
                  {{ t('admin.team5x.status.' + state) }}
                </span>
              </div>
              <p class="mt-2 text-2xl font-bold tracking-tight lg:text-3xl" :class="{ 'text-rose-600 dark:text-rose-400': urgent }" data-testid="replenish">
                {{ urgent ? t('admin.team5x.now') : forecast ? time(snapshot.replenish_at) : t('admin.team5x.waiting') }}
              </p>
            </div>
            <div>
              <p class="text-sm text-gray-500 dark:text-dark-300">{{ t('admin.team5x.runway') }}</p>
              <p class="mt-2 text-xl font-semibold sm:text-2xl" data-testid="eta">{{ forecast ? duration(snapshot.eta_seconds) : '—' }}</p>
            </div>
            <div>
              <p class="text-sm text-gray-500 dark:text-dark-300">{{ t('admin.team5x.exhaust') }}</p>
              <p class="mt-2 text-xl font-semibold sm:text-2xl" data-testid="exhaust">{{ forecast ? time(snapshot.exhaust_at) : '—' }}</p>
            </div>
          </div>
          <div class="flex items-center gap-2 px-5 py-3 text-sm sm:px-6" :class="statusClass">
            <Icon class="shrink-0" :name="urgent ? 'exclamationTriangle' : 'clock'" size="sm" />
            {{ t('admin.team5x.' + state, { minutes: snapshot.alert_minutes }) }}
          </div>
        </section>

        <div class="grid gap-5 tabular-nums md:grid-cols-2">
          <section class="card p-5 sm:p-6">
            <h2 class="flex items-center gap-2 font-semibold">
              <Icon name="server" class="text-sky-600 dark:text-sky-400" />{{ t('admin.team5x.concurrency') }}
            </h2>
            <div class="mt-5 flex flex-wrap items-baseline gap-2">
              <span class="text-3xl font-semibold" data-testid="used">{{ snapshot.slots_used }}</span>
              <span class="text-sm text-gray-500 dark:text-dark-300">{{ t('admin.team5x.occupied') }}</span>
              <span class="ml-auto font-medium">{{ percent(occupancy) }}</span>
            </div>
            <div class="my-4 h-2 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700" aria-hidden="true">
              <div class="h-full rounded-full" :class="occupancy !== null && occupancy >= 1 ? 'bg-amber-500' : 'bg-sky-500'" :style="{ width: width(occupancy) }" />
            </div>
            <dl class="metrics">
              <div><dt>{{ t('admin.team5x.capacity') }}</dt><dd>{{ snapshot.slots_total }}</dd></div>
              <div><dt>{{ t('admin.team5x.free') }}</dt><dd>{{ snapshot.slots_free }}</dd></div>
              <div><dt>{{ t('admin.team5x.ready') }}</dt><dd>{{ snapshot.ready_accounts }} / {{ snapshot.total_accounts }}</dd></div>
            </dl>
          </section>

          <section class="card p-5 sm:p-6">
            <h2 class="flex items-center gap-2 font-semibold">
              <Icon name="calendar" class="text-primary-600 dark:text-primary-400" />{{ t('admin.team5x.quota') }}
            </h2>
            <div class="mt-5 flex flex-wrap items-baseline gap-2">
              <span class="text-sm text-gray-500 dark:text-dark-300">{{ t('admin.team5x.remaining') }}</span>
              <span class="text-3xl font-semibold">{{ snapshot.sampled_accounts ? snapshot.remaining_seats.toFixed(2) : '—' }}</span>
              <span class="text-sm text-gray-500 dark:text-dark-300">{{ t('admin.team5x.seats') }}</span>
              <span class="ml-auto font-medium">{{ percent(remaining) }}</span>
            </div>
            <div class="my-4 h-2 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700" aria-hidden="true">
              <div class="h-full rounded-full" :class="urgent ? 'bg-rose-500' : 'bg-primary-500'" :style="{ width: width(remaining) }" />
            </div>
            <dl class="metrics">
              <div>
                <dt>{{ t('admin.team5x.speed') }}</dt>
                <dd>{{ snapshot.burn_per_hour == null ? '—' : t('admin.team5x.perHour', { value: snapshot.burn_per_hour.toFixed(2) }) }}</dd>
              </div>
              <div><dt>{{ t('admin.team5x.window') }}</dt><dd>{{ duration(snapshot.window_seconds) }}</dd></div>
              <div><dt>{{ t('admin.team5x.coverage') }}</dt><dd>{{ snapshot.sampled_accounts }} / {{ snapshot.ready_accounts }}</dd></div>
            </dl>
          </section>
        </div>

        <section class="card flex flex-wrap items-center gap-x-3 gap-y-2 px-5 py-4 text-sm sm:px-6">
          <h2 class="flex items-center gap-2 font-medium"><Icon name="bell" />{{ t('admin.team5x.push') }}</h2>
          <span :class="snapshot.push_enabled ? 'text-primary-700 dark:text-primary-300' : 'text-amber-700 dark:text-amber-300'">
            {{ snapshot.push_enabled ? t('admin.team5x.enabled', { minutes: snapshot.alert_minutes }) : t('admin.team5x.disabled') }}
          </span>
          <span class="text-xs text-gray-500 dark:text-dark-300 sm:ml-auto">
            {{ snapshot.last_alert_at ? t('admin.team5x.lastSent', { time: time(snapshot.last_alert_at) }) : t('admin.team5x.noAlert') }}
          </span>
        </section>
        <p class="text-xs leading-5 text-gray-500 dark:text-dark-300">{{ t('admin.team5x.method') }}</p>
      </template>
      <Team5x429GuardSettings />
      <Team5xStallGuardSettings />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import Team5x429GuardSettings from '@/components/admin/Team5x429GuardSettings.vue'
import Team5xStallGuardSettings from '@/components/admin/Team5xStallGuardSettings.vue'
import { getTeam5xSnapshot, type Team5xSnapshot } from '@/api/admin/team5x'

const { t, locale } = useI18n()
const snapshot = ref<Team5xSnapshot | null>(null)
const failed = ref(false)
const loading = ref(false)
const now = ref(Date.now() / 1000)
const stale = computed(() => {
  const s = snapshot.value
  return s && (s.status === 'stale' || !s.generated_at || now.value - s.generated_at > 100 || s.generated_at - now.value > 60)
})
const state = computed(() => {
  const s = snapshot.value
  if (!s) return 'warming'
  if (s.status === 'ok' && (s.eta_seconds == null || !s.exhaust_at || !s.replenish_at)) return 'incomplete'
  return s.status
})
const urgent = computed(() => state.value === 'low' || state.value === 'empty')
const forecast = computed(() => state.value === 'ok' || state.value === 'low')
const statusClass = computed(() => {
  if (urgent.value) return 'bg-rose-50 text-rose-700 dark:bg-rose-950/40 dark:text-rose-300'
  if (state.value === 'ok') return 'bg-primary-50 text-primary-800 dark:bg-primary-950/40 dark:text-primary-300'
  return 'bg-amber-50 text-amber-800 dark:bg-amber-950/40 dark:text-amber-300'
})
const occupancy = computed(() => snapshot.value?.slots_total ? snapshot.value.slots_used / snapshot.value.slots_total : null)
const remaining = computed(() => snapshot.value?.sampled_accounts ? snapshot.value.remaining_seats / snapshot.value.sampled_accounts : null)
const percent = (value: number | null) => value === null ? '—' : (value * 100).toFixed(1) + '%'
const width = (value: number | null) => Math.min(100, Math.max(0, (value ?? 0) * 100)) + '%'

function time(seconds: number | null, precise = false) {
  if (!seconds) return '—'
  return new Intl.DateTimeFormat(locale.value, {
    timeZone: 'Asia/Shanghai', month: '2-digit', day: '2-digit', hourCycle: 'h23',
    hour: '2-digit', minute: '2-digit', second: precise ? '2-digit' : undefined
  }).format(seconds * 1000)
}

function duration(seconds: number | null) {
  if (seconds == null || seconds <= 0) return '—'
  const minutes = Math.floor(seconds / 60)
  if (!minutes) return t('admin.team5x.underMinute')
  if (minutes < 60) return t('admin.team5x.minutes', { m: minutes })
  return t('admin.team5x.hours', { h: Math.floor(minutes / 60), m: minutes % 60 })
}

const controller = new AbortController()
let timer: number
async function load() {
  now.value = Date.now() / 1000
  if (loading.value) return
  loading.value = true
  try {
    const next = await getTeam5xSnapshot(controller.signal)
    if (!next?.generated_at || !next.status) throw new Error('Invalid Team 5x snapshot')
    snapshot.value = next
    failed.value = false
  } catch {
    snapshot.value = null
    failed.value = true
  } finally {
    now.value = Date.now() / 1000
    loading.value = false
  }
}
function refreshVisible() {
  if (!document.hidden) void load()
}
onMounted(() => {
  void load()
  timer = window.setInterval(refreshVisible, 30000)
  document.addEventListener('visibilitychange', refreshVisible)
})
onBeforeUnmount(() => {
  controller.abort()
  window.clearInterval(timer)
  document.removeEventListener('visibilitychange', refreshVisible)
})
</script>

<style scoped>
.metrics > div {
  @apply flex items-center justify-between gap-3 py-2 text-sm;
}
.metrics dt {
  @apply text-gray-500 dark:text-dark-300;
}
.metrics dd {
  @apply text-right font-medium;
}
</style>
