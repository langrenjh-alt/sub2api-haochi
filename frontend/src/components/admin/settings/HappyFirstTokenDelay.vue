<template>
  <div class="grid grid-cols-2 gap-x-3 gap-y-2 sm:gap-x-4">
    <label v-for="key in fields" :key="key" class="min-w-0 text-xs text-gray-700 sm:text-sm dark:text-gray-300">
      {{ key === 'min' ? t('admin.settings.happyFirstToken.min') : t('admin.settings.happyFirstToken.max') }}
      <input
        v-model.number="delay[key]"
        class="input mt-1.5 px-3 tabular-nums"
        :class="{ 'input-error': error }"
        type="number" inputmode="decimal" min="0" max="60" step="0.001"
        :aria-invalid="!!error"
        :aria-describedby="descriptionId"
        :data-testid="`happy-delay-${key}`"
      />
    </label>
    <div
      :id="descriptionId"
      class="col-span-2 tabular-nums"
      :class="[
        compact ? 'text-xs' : 'mt-2 rounded-xl bg-gray-50 px-4 py-3 text-sm dark:bg-dark-900/50',
        error ? 'text-red-600 dark:text-red-400' : compact ? 'text-gray-500 dark:text-gray-400' : 'font-medium'
      ]"
      aria-live="polite"
    >
      <template v-if="error">{{ t(`admin.settings.happyFirstToken.${error}`) }}</template>
      <template v-else>
        {{ delay.min === delay.max
          ? t('admin.settings.happyFirstToken.fixed', { seconds: delay.min })
          : t('admin.settings.happyFirstToken.random', { min: delay.min, max: delay.max }) }}
        <p v-if="!compact" class="mt-1 text-xs font-normal text-gray-500 dark:text-gray-400">
          {{ t('admin.settings.happyFirstToken.precision') }}
        </p>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { delayError, type DelaySeconds } from './happyFirstToken'

defineProps<{ compact?: boolean }>()
const { t } = useI18n()
const min = defineModel<DelaySeconds>('min', { required: true })
const max = defineModel<DelaySeconds>('max', { required: true })
const delay = reactive({ min, max })
const fields = ['min', 'max'] as const
const descriptionId = useId()
const error = computed(() => delayError(delay))
</script>
