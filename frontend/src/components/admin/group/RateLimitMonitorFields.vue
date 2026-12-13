<template>
 <section class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-700">
  <div class="flex items-center justify-between gap-4">
   <label :for="prefix + '-toggle'" class="input-label mb-0">{{ t('admin.groups.rateLimitMonitor.title') }}</label>
   <Toggle :id="prefix + '-toggle'" :aria-label="t('admin.groups.rateLimitMonitor.title')"
    :model-value="modelValue.enabled" @update:model-value="patch({ enabled: $event })" />
  </div>
  <template v-if="modelValue.enabled">
   <p class="text-xs text-gray-600 dark:text-dark-300">{{ t('admin.groups.rateLimitMonitor.hint') }}</p>
   <div class="grid gap-3 sm:grid-cols-3">
    <div v-for="field in fields" :key="field.key">
     <label :for="prefix + '-' + field.key" class="input-label">{{ t('admin.groups.rateLimitMonitor.' + field.key) }}</label>
     <input :id="prefix + '-' + field.key" class="input" type="number" required :min="field.min" :max="field.max" step="1"
      :value="modelValue[field.key]" @input="patch({ [field.key]: Number(($event.target as HTMLInputElement).value) })" />
    </div>
   </div>
   <p class="text-xs text-gray-600 dark:text-dark-300">{{ t('admin.groups.rateLimitMonitor.pauseHint') }}</p>
  </template>
 </section>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import type { RateLimitMonitor } from '@/types'
const props = defineProps<{ modelValue: RateLimitMonitor; prefix: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: RateLimitMonitor] }>()
const { t } = useI18n()
const fields = [
 { key: 'window_minutes', min: 1, max: 10080 },
 { key: 'threshold', min: 1, max: 10000 },
 { key: 'pause_minutes', min: -1, max: 525600 }
] as const
function patch(value: Partial<RateLimitMonitor>) { emit('update:modelValue', { ...props.modelValue, ...value }) }
</script>
