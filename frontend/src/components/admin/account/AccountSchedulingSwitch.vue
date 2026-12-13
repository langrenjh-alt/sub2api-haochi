<template>
  <div class="flex flex-wrap items-center gap-2">
    <button type="button" role="switch" :aria-checked="account.schedulable"
      :aria-label="t('admin.accounts.schedulable')" :disabled="busy || automatic"
      :title="automatic ? t('admin.accounts.schedulingControl.automaticHint') : account.schedulable ? t('admin.accounts.schedulableEnabled') : t('admin.accounts.schedulableDisabled')"
      class="relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50 dark:focus:ring-offset-dark-800"
      :class="account.schedulable ? 'bg-primary-500 hover:bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'"
      @click="$emit('change', !account.schedulable)">
      <span class="pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out" :class="account.schedulable ? 'translate-x-4' : 'translate-x-0'" />
    </button>
    <template v-if="automatic">
      <span class="text-xs text-amber-700 dark:text-amber-300">{{ t('admin.accounts.schedulingControl.automatic') }}</span>
      <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="$emit('change', false)">{{ t('admin.accounts.schedulingControl.manualOff') }}</button>
    </template>
    <span v-else-if="!account.schedulable" class="text-xs text-gray-600 dark:text-dark-300">{{ t('admin.accounts.schedulingControl.manual') }}</span>
  </div>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Account } from '@/types'
const props = defineProps<{ account: Pick<Account, 'schedulable' | 'manual_schedulable'>; busy?: boolean }>()
defineEmits<{ change: [value: boolean] }>()
const { t } = useI18n()
const automatic = computed(() => !props.account.schedulable && props.account.manual_schedulable === true)
</script>
