<template>
  <div class="min-w-40 space-y-1.5" :aria-busy="pending">
    <div class="flex items-center gap-2">
      <Toggle :id="prefix + '-toggle'" :aria-label="t('admin.groups.ipRotation.title') + ' · ' + groupName"
        :model-value="modelValue.enabled" :disabled="pending" :class="{ 'opacity-50': pending }"
        @update:model-value="emit('save', { ...modelValue, enabled: $event })" />
      <span class="text-xs text-gray-500 dark:text-dark-300">{{ modelValue.enabled ? t('common.enabled') : t('common.disabled') }}</span>
    </div>
    <p class="text-xs text-gray-500 dark:text-dark-300">{{ t('admin.groups.ipRotation.summary', {
      minutes: modelValue.interval_minutes, strategy: t('admin.groups.ipRotation.' + (modelValue.strategy === 'least_used' ? 'leastUsed' : 'random')),
    }) }}</p>
    <details @toggle="resetDraft">
      <summary class="w-fit cursor-pointer rounded text-xs text-primary-600 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 dark:text-primary-400">
        {{ t('admin.groups.ipRotation.settings') }}
      </summary>
      <div class="mt-2 w-72 max-w-full space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <IPRotationFields v-model="draft" :prefix="prefix + '-settings'" :show-toggle="false" :disabled="pending" />
        <button type="button" class="btn btn-secondary text-xs" :disabled="pending" @click="emit('save', { ...draft, enabled: modelValue.enabled })">
          {{ pending ? t('admin.groups.ipRotation.saving') : t('admin.groups.ipRotation.save') }}
        </button>
      </div>
    </details>
    <span v-if="pending" role="status" class="text-xs text-gray-500">{{ t('admin.groups.ipRotation.saving') }}</span>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import IPRotationFields from './IPRotationFields.vue'
import type { IPRotation } from '@/types'
const props = defineProps<{ modelValue: IPRotation; prefix: string; groupName: string; pending: boolean }>()
const emit = defineEmits<{ save: [value: IPRotation] }>()
const { t } = useI18n()
const draft = ref({ ...props.modelValue })
function resetDraft() { draft.value = { ...props.modelValue } }
watch(() => props.modelValue, resetDraft, { deep: true })
</script>
