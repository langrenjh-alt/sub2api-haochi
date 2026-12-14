<template>
  <div class="mt-2 border-t border-gray-100 pt-2 text-xs dark:border-dark-700">
    <button type="button" data-test="go-usage" class="font-medium text-primary-600 hover:underline disabled:opacity-60 dark:text-primary-400" :disabled="busy" @click="refresh">
      {{ t(busy ? 'admin.riskControl.goLoading' : 'admin.riskControl.goUsage') }}
    </button>
    <p v-if="failed" role="alert" class="mt-1 text-amber-700 dark:text-amber-300">{{ t('admin.riskControl.goFailure') }}</p>
    <div v-if="usage" class="mt-2 space-y-2" aria-live="polite">
      <div v-for="meter in meters" :key="meter">
        <div class="flex flex-wrap justify-between gap-1">
          <span class="font-medium">{{ t('admin.riskControl.goMeters.' + meter) }}</span>
          <span :class="usage[meter].status === 'rate-limited' ? 'text-red-600 dark:text-red-400' : ''">
            {{ t('admin.riskControl.goLeft', { n: 100 - usage[meter].percent }) }}
            {{ usage[meter].status === 'rate-limited' ? t('admin.riskControl.goLimited') : '' }}
          </span>
        </div>
        <progress class="my-1 block h-1.5 w-full accent-primary-500" :aria-label="t('admin.riskControl.goMeters.' + meter)" :value="100 - usage[meter].percent" max="100" />
        <div class="text-gray-500 dark:text-gray-400">{{ t('admin.riskControl.goReset', { time: new Date(usage[meter].resets_at).toLocaleString() }) }}</div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { ReviewUsage } from '@/api/admin/riskControl'

const props = defineProps<{ keyHash: string }>()
const { t } = useI18n()
const meters = ['rolling', 'weekly', 'monthly'] as const
const busy = ref(false)
const failed = ref(false)
const usage = ref<ReviewUsage>()

async function refresh() {
  if (busy.value) return
  busy.value = true
  failed.value = false
  usage.value = undefined
  try {
    usage.value = await adminAPI.riskControl.reviewUsage(props.keyHash)
  } catch {
    failed.value = true
  } finally {
    busy.value = false
  }
}
</script>
