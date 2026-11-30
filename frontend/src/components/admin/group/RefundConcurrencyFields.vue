<template>
  <section class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-700">
    <div class="flex items-center justify-between gap-4">
      <label :id="`${idPrefix}-label`" :for="`${idPrefix}-toggle`" class="input-label mb-0">
        {{ t('admin.groups.refundConcurrency.enable') }}
      </label>
      <Toggle
        :id="`${idPrefix}-toggle`"
        :model-value="enabled"
        :aria-labelledby="`${idPrefix}-label`"
        :aria-describedby="`${idPrefix}-hint`"
        @update:model-value="$emit('update:enabled', $event)"
      />
    </div>
    <p :id="`${idPrefix}-hint`" class="input-hint">
      {{ t('admin.groups.refundConcurrency.hint') }}
    </p>
    <div v-if="enabled" class="space-y-2">
      <label :for="`${idPrefix}-percent`" class="input-label">
        {{ t('admin.groups.refundConcurrency.sharedPercent') }}
      </label>
      <div class="flex items-center gap-2">
        <input
          :id="`${idPrefix}-percent`"
          :value="percent"
          type="number"
          min="1"
          max="100"
          step="1"
          required
          class="input w-28"
          :aria-invalid="!valid"
          :aria-describedby="`${idPrefix}-summary`"
          @input="updatePercent"
        />
        <span aria-hidden="true">%</span>
      </div>
      <p :id="`${idPrefix}-summary`" class="input-hint" aria-live="polite">
        {{ valid ? t('admin.groups.refundConcurrency.summary', { shared: percent, reserved: 100 - Number(percent) }) : t('admin.groups.refundConcurrency.invalidPercent') }}
      </p>
      <p class="input-hint">{{ t('admin.groups.refundConcurrency.rounding') }}</p>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import { isValidRefundConcurrencyPercent } from '@/views/admin/groupsRefundConcurrency'

const props = defineProps<{ enabled: boolean; percent: number | string; idPrefix: string }>()
const emit = defineEmits<{
  'update:enabled': [value: boolean]
  'update:percent': [value: number | string]
}>()
const { t } = useI18n()
const valid = computed(() => isValidRefundConcurrencyPercent(props.percent))
function updatePercent(event: Event) {
  const input = event.target as HTMLInputElement
  emit('update:percent', input.value === '' ? '' : input.valueAsNumber)
}
</script>
