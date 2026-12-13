<template>
  <section class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-700">
    <div class="flex items-center justify-between gap-4">
      <label :for="prefix + '-toggle'" class="input-label mb-0">{{ t('admin.groups.fingerprint.title') }}</label>
      <Toggle :id="prefix + '-toggle'" :aria-label="t('admin.groups.fingerprint.title')"
        :model-value="modelValue.enabled" @update:model-value="patch({ enabled: $event })" />
    </div>
    <template v-if="modelValue.enabled">
      <p class="text-xs text-gray-600 dark:text-dark-300">{{ t('admin.groups.fingerprint.hint') }}</p>
      <div class="grid gap-3 sm:grid-cols-[10rem_1fr]">
        <div>
          <label :for="prefix + '-interval'" class="input-label">{{ t('admin.groups.fingerprint.interval') }}</label>
          <input :id="prefix + '-interval'" class="input" type="number" required min="1" max="1440" step="1"
            :value="modelValue.interval_minutes" @input="patch({ interval_minutes: Number(($event.target as HTMLInputElement).value) })" />
        </div>
        <div>
          <label :for="prefix + '-models'" class="input-label">{{ t('admin.groups.fingerprint.models') }}</label>
          <textarea :id="prefix + '-models'" class="input font-mono text-sm" rows="5" required spellcheck="false"
            :value="modelValue.models.join('\n')" @input="patch({ models: ($event.target as HTMLTextAreaElement).value.split(/[\n,，]/) })" />
        </div>
      </div>
      <div class="flex items-center justify-between gap-4">
        <label :for="prefix + '-pause'" class="input-label mb-0">{{ t('admin.groups.fingerprint.pause') }}</label>
        <Toggle :id="prefix + '-pause'" :aria-label="t('admin.groups.fingerprint.pause')" :model-value="modelValue.pause_on_failure"
          @update:model-value="patch({ pause_on_failure: $event })" />
      </div>
      <p class="text-xs text-gray-600 dark:text-dark-300">{{ t('admin.groups.fingerprint.pauseHint') }}</p>
    </template>
  </section>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import type { FingerprintMonitor } from '@/types'
const props = defineProps<{ modelValue: FingerprintMonitor; prefix: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: FingerprintMonitor] }>()
const { t } = useI18n()
function patch(value: Partial<FingerprintMonitor>) { emit('update:modelValue', { ...props.modelValue, ...value }) }
</script>
