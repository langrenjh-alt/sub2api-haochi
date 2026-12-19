<template>
 <AppLayout>
  <div class="mx-auto max-w-7xl space-y-5 p-4 sm:p-6">
   <header class="flex flex-wrap items-start justify-between gap-3">
    <div><h1 class="text-2xl font-semibold text-gray-900 dark:text-white">{{ t('admin.networkTraffic.title') }}</h1><p class="mt-1 max-w-3xl text-sm text-gray-500 dark:text-gray-400">{{ t('admin.networkTraffic.description') }}</p></div>
    <button class="btn btn-primary" :disabled="loading" @click="load">{{ loading ? t('common.loading') : t('admin.networkTraffic.refresh') }}</button>
   </header>
   <section class="card grid gap-4 p-4 sm:grid-cols-3" :aria-label="t('admin.networkTraffic.filters')">
    <label class="space-y-1 text-sm"><span>{{ t('admin.networkTraffic.range') }}</span><select v-model="preset" class="input" data-testid="range" @change="changePreset"><option v-for="p in presets" :key="p" :value="p">{{ t(`admin.networkTraffic.ranges.${p}`) }}</option></select></label>
    <label class="space-y-1 text-sm"><span>{{ t('admin.networkTraffic.direction') }}</span><select v-model="direction" class="input" data-testid="direction" @change="load"><option value="both">{{ t('admin.networkTraffic.both') }}</option><option value="rx">{{ t('admin.networkTraffic.rx') }}</option><option value="tx">{{ t('admin.networkTraffic.tx') }}</option></select></label>
    <label class="space-y-1 text-sm"><span>{{ t('admin.networkTraffic.granularity') }}</span><select v-model="granularity" class="input" data-testid="granularity" @change="load"><option value="5m">{{ t('admin.networkTraffic.fiveMinutes') }}</option><option value="hour">{{ t('admin.networkTraffic.hour') }}</option><option value="day">{{ t('admin.networkTraffic.day') }}</option></select></label>
    <template v-if="preset === 'custom'"><label class="text-sm">{{ t('admin.networkTraffic.start') }}<input v-model="customStart" class="input mt-1" type="datetime-local" data-testid="custom-start" /></label><label class="text-sm">{{ t('admin.networkTraffic.end') }}<input v-model="customEnd" class="input mt-1" type="datetime-local" data-testid="custom-end" /></label><button class="btn btn-secondary self-end" :disabled="loading" @click="load">{{ t('admin.networkTraffic.apply') }}</button></template>
    <p class="text-xs text-gray-500 dark:text-gray-400 sm:col-span-3">{{ t('admin.networkTraffic.timezone', { timezone }) }}</p>
   </section>
   <div v-if="error" role="alert" class="rounded-xl border border-red-200 bg-red-50 p-4 text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300">{{ error }}</div>
   <div v-if="loading" role="status" class="py-8 text-center text-gray-500">{{ t('common.loading') }}</div>
   <template v-else-if="data">
    <div class="grid gap-4 sm:grid-cols-3">
     <article v-if="direction !== 'tx'" class="card border-t-4 border-t-sky-500 p-5"><p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.networkTraffic.rx') }}</p><p class="mt-2 text-3xl font-semibold tabular-nums text-sky-600 dark:text-sky-400" data-testid="total-rx">{{ formatTrafficBytes(data.summary.rx_bytes) }}</p><p class="mt-2 text-xs text-gray-500">{{ t('admin.networkTraffic.observedOnly') }}</p></article>
     <article v-if="direction !== 'rx'" class="card border-t-4 border-t-violet-500 p-5"><p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.networkTraffic.tx') }}</p><p class="mt-2 text-3xl font-semibold tabular-nums text-violet-600 dark:text-violet-400" data-testid="total-tx">{{ formatTrafficBytes(data.summary.tx_bytes) }}</p><p class="mt-2 text-xs text-gray-500">{{ t('admin.networkTraffic.observedOnly') }}</p></article>
     <article class="card p-5"><p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.networkTraffic.coverage') }}</p><p class="mt-2 text-3xl font-semibold tabular-nums text-gray-900 dark:text-white">{{ trafficCoverage(data.summary).toFixed(1) }}%</p><p class="mt-2 text-xs text-gray-500">{{ t('admin.networkTraffic.seconds', { covered: data.summary.covered_seconds, expected: data.summary.expected_seconds }) }}</p></article>
    </div>
    <div v-if="data.summary.state !== 'complete' || data.summary.current" class="rounded-xl border border-amber-200 bg-amber-50 p-4 text-sm text-amber-800 dark:border-amber-800 dark:bg-amber-950/20 dark:text-amber-200" data-testid="coverage-notice"><strong>{{ t(`admin.networkTraffic.states.${data.summary.state}`) }}</strong> · {{ t('admin.networkTraffic.missingNotice') }} <span v-if="data.summary.current">{{ t('admin.networkTraffic.currentNotice') }}</span></div>
    <section class="card p-4 sm:p-6">
     <div class="mb-4 flex flex-wrap justify-between gap-2"><h2 class="font-semibold text-gray-900 dark:text-white">{{ t('admin.networkTraffic.chartTitle') }}</h2><p class="text-xs text-gray-500">{{ formatTime(data.start) }} — {{ formatTime(data.end) }}</p></div>
     <p v-if="data.summary.state === 'missing'" class="py-16 text-center text-gray-500" data-testid="empty">{{ t('admin.networkTraffic.empty') }}</p>
     <div v-else class="h-72 sm:h-96" data-testid="traffic-chart"><Line :data="chartData" :options="chartOptions" :aria-label="t('admin.networkTraffic.chartTitle')" /></div>
     <p class="mt-4 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.networkTraffic.chartNote') }}</p>
    </section>
    <section class="card overflow-hidden"><h2 class="p-4 font-semibold text-gray-900 dark:text-white">{{ t('admin.networkTraffic.recentBuckets') }}</h2><div class="overflow-x-auto"><table class="w-full text-left text-sm"><thead class="bg-gray-50 text-xs text-gray-500 dark:bg-dark-800"><tr><th class="px-4 py-3">{{ t('admin.networkTraffic.time') }}</th><th v-if="direction !== 'tx'" class="px-4 py-3">{{ t('admin.networkTraffic.rx') }}</th><th v-if="direction !== 'rx'" class="px-4 py-3">{{ t('admin.networkTraffic.tx') }}</th><th class="px-4 py-3">{{ t('admin.networkTraffic.coverage') }}</th><th class="px-4 py-3">{{ t('admin.networkTraffic.state') }}</th></tr></thead><tbody class="divide-y divide-gray-100 dark:divide-dark-700"><tr v-for="bucket in recentBuckets" :key="bucket.start"><td class="whitespace-nowrap px-4 py-3">{{ formatTime(bucket.start) }}</td><td v-if="direction !== 'tx'" class="px-4 py-3 tabular-nums">{{ formatTrafficBytes(bucket.rx_bytes) }}</td><td v-if="direction !== 'rx'" class="px-4 py-3 tabular-nums">{{ formatTrafficBytes(bucket.tx_bytes) }}</td><td class="px-4 py-3 tabular-nums">{{ trafficCoverage(bucket).toFixed(1) }}%</td><td class="whitespace-nowrap px-4 py-3"><span :class="bucket.state === 'complete' ? 'text-emerald-600 dark:text-emerald-400' : 'text-amber-600 dark:text-amber-400'">{{ t(`admin.networkTraffic.states.${bucket.state}`) }}</span><span v-if="bucket.current" class="ml-2 text-xs text-gray-500">{{ t('admin.networkTraffic.current') }}</span></td></tr></tbody></table></div></section>
    <p class="text-xs text-gray-500">{{ t('admin.networkTraffic.updated', { time: formatTime(data.generated_at) }) }}</p>
   </template>
  </div>
 </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Line } from 'vue-chartjs'
import { Chart as ChartJS, CategoryScale, LinearScale, PointElement, LineElement, Tooltip, Legend, Filler, type ChartOptions } from 'chart.js'
import AppLayout from '@/components/layout/AppLayout.vue'
import { getNetworkTraffic, type NetworkTraffic, type TrafficDirection, type TrafficGranularity } from '@/api/admin/networkTraffic'
import { formatTrafficBytes, trafficCoverage, localDateTimeInput, trafficRange } from './networkTrafficModel'
ChartJS.register(CategoryScale, LinearScale, PointElement, LineElement, Tooltip, Legend, Filler)
const { t, locale } = useI18n()
const presets = ['1h', '24h', '7d', '30d', 'custom']
const preset = ref('24h'), direction = ref<TrafficDirection>('both'), granularity = ref<TrafficGranularity>('hour')
const customStart = ref(localDateTimeInput(new Date(Date.now() - 86400000))), customEnd = ref(localDateTimeInput(new Date()))
const data = ref<NetworkTraffic | null>(null), loading = ref(false), error = ref(''), dark = ref(false)
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone
let generation = 0, observer: MutationObserver | undefined
const formatTime = (seconds: number) => new Date(seconds * 1000).toLocaleString(locale.value, { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false })
const recentBuckets = computed(() => data.value ? [...data.value.buckets].reverse().slice(0, 48) : [])
const chartData = computed(() => ({ labels: data.value?.buckets.map(b => formatTime(b.start)) ?? [], datasets: (['rx', 'tx'] as const).filter(d => direction.value === 'both' || direction.value === d).map(d => ({ label: t(`admin.networkTraffic.${d}`), data: data.value?.buckets.map(b => b[`${d}_bytes`]) ?? [], borderColor: d === 'rx' ? '#0ea5e9' : '#8b5cf6', backgroundColor: d === 'rx' ? '#0ea5e91a' : '#8b5cf61a', pointRadius: (data.value?.buckets.length ?? 0) > 400 ? 0 : 2, pointBackgroundColor: data.value?.buckets.map(b => b.state === 'partial' ? '#f59e0b' : d === 'rx' ? '#0ea5e9' : '#8b5cf6'), borderWidth: 2, fill: true, spanGaps: false, tension: 0.15 })) }))
const chartOptions = computed<ChartOptions<'line'>>(() => ({ responsive: true, maintainAspectRatio: false, animation: false, interaction: { mode: 'index', intersect: false }, plugins: { legend: { labels: { color: dark.value ? '#cbd5e1' : '#475569' } }, tooltip: { callbacks: { label: item => `${item.dataset.label}: ${formatTrafficBytes(item.parsed.y)}`, afterBody: items => { const b = data.value?.buckets[items[0]?.dataIndex ?? -1]; return b ? `${t('admin.networkTraffic.coverage')}: ${trafficCoverage(b).toFixed(1)}% · ${t(`admin.networkTraffic.states.${b.state}`)}${b.current ? ' · ' + t('admin.networkTraffic.current') : ''}` : '' } } } }, scales: { x: { ticks: { color: dark.value ? '#94a3b8' : '#64748b', maxTicksLimit: 8 }, grid: { display: false } }, y: { beginAtZero: true, ticks: { color: dark.value ? '#94a3b8' : '#64748b', callback: value => formatTrafficBytes(Number(value)) }, grid: { color: dark.value ? '#33415555' : '#e2e8f080' } } } }))
async function load() {
 const id = ++generation, range = trafficRange(preset.value, customStart.value, customEnd.value)
 error.value = ''
 if (!range) { loading.value = false; data.value = null; error.value = t('admin.networkTraffic.invalidRange'); return }
 loading.value = true
 try { const next = await getNetworkTraffic({ ...range, granularity: granularity.value, direction: direction.value }); if (id === generation) data.value = next }
 catch { if (id === generation) { data.value = null; error.value = t('admin.networkTraffic.loadFailed') } }
 finally { if (id === generation) loading.value = false }
}
function changePreset() { if (preset.value === '1h') granularity.value = '5m'; else if (preset.value === '30d') granularity.value = 'day'; else granularity.value = 'hour'; if (preset.value !== 'custom') void load() }
onMounted(() => { dark.value = document.documentElement.classList.contains('dark'); observer = new MutationObserver(() => { dark.value = document.documentElement.classList.contains('dark') }); observer.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] }); void load() })
onBeforeUnmount(() => { generation++; observer?.disconnect() })
</script>
