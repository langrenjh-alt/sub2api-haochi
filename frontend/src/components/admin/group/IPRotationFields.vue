<template>
  <section class="space-y-3" :class="showToggle ? 'border-t border-gray-200 pt-4 dark:border-dark-700' : ''">
    <div v-if="showToggle" class="flex items-center justify-between gap-4">
      <label :for="prefix + '-toggle'" class="input-label mb-0">{{ t('admin.groups.ipRotation.title') }}</label>
      <Toggle :id="prefix + '-toggle'" :aria-label="t('admin.groups.ipRotation.title')"
        :model-value="modelValue.enabled" :disabled="disabled" @update:model-value="patch({ enabled: $event })" />
    </div>
    <template v-if="modelValue.enabled || !showToggle">
      <p class="text-xs text-gray-600 dark:text-dark-300">{{ t('admin.groups.ipRotation.hint') }}</p>
      <div class="grid gap-3 sm:grid-cols-2">
        <div>
          <label :for="prefix + '-interval'" class="input-label">{{ t('admin.groups.ipRotation.interval') }}</label>
          <input :id="prefix + '-interval'" class="input" type="number" required min="1" max="10080" step="1"
            :disabled="disabled" :aria-describedby="prefix + '-interval-hint'"
            :value="modelValue.interval_minutes" @input="patch({ interval_minutes: Number(($event.target as HTMLInputElement).value) })" />
          <p :id="prefix + '-interval-hint'" class="mt-1 text-xs text-gray-500 dark:text-dark-300">{{ t('admin.groups.ipRotation.intervalHint') }}</p>
        </div>
        <div>
          <label :for="prefix + '-strategy'" class="input-label">{{ t('admin.groups.ipRotation.strategy') }}</label>
          <select :id="prefix + '-strategy'" class="input" :disabled="disabled" :value="modelValue.strategy"
            :aria-describedby="prefix + '-strategy-hint'"
            @change="patch({ strategy: ($event.target as HTMLSelectElement).value as IPRotation['strategy'] })">
            <option value="random">{{ t('admin.groups.ipRotation.random') }}</option>
            <option value="least_used">{{ t('admin.groups.ipRotation.leastUsed') }}</option>
          </select>
          <p :id="prefix + '-strategy-hint'" class="mt-1 text-xs text-gray-500 dark:text-dark-300">{{ t('admin.groups.ipRotation.leastUsedHint') }}</p>
        </div>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import type { IPRotation } from '@/types'
const props = withDefaults(defineProps<{ modelValue: IPRotation; prefix: string; showToggle?: boolean; disabled?: boolean }>(), {
  showToggle: true, disabled: false,
})
const emit = defineEmits<{ 'update:modelValue': [value: IPRotation] }>()
const { t } = useI18n()
function patch(value: Partial<IPRotation>) { emit('update:modelValue', { ...props.modelValue, ...value }) }
</script>
