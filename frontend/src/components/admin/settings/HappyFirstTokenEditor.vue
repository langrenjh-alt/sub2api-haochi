<template>
  <section ref="container" class="space-y-4" data-testid="happy-first-token">
    <div class="divide-y divide-gray-100 rounded-xl border border-gray-200 dark:divide-dark-700 dark:border-dark-600">
      <header class="px-4 py-4 sm:px-5">
        <h3 class="font-semibold">{{ t('admin.settings.happyFirstToken.global') }}</h3>
        <p class="hint">{{ t('admin.settings.happyFirstToken.globalHint') }}</p>
      </header>
      <div class="switch-row px-4 py-4 sm:px-5">
        <div class="contents sm:block">
          <label for="happy-enabled" class="font-medium">{{ t('admin.settings.happyFirstToken.enabled') }}</label>
          <p class="hint">{{ t('admin.settings.happyFirstToken.scope') }}</p>
        </div>
        <Toggle id="happy-enabled" v-model="form.enabled" data-testid="happy-enabled" />
      </div>
      <div class="space-y-5 p-4 sm:p-5">
        <div v-for="flag in flags" :key="flag.key" class="switch-row">
          <div class="contents min-w-0 sm:block">
            <label :for="`happy-${flag.key}`" class="font-medium">{{ flag.label }}</label>
            <p class="hint">{{ flag.hint }}</p>
          </div>
          <Toggle :id="`happy-${flag.key}`" v-model="form[flag.key]" :data-testid="`happy-${flag.key}`" />
        </div>
        <div>
          <div class="mb-4 flex items-start justify-between gap-3">
            <div>
              <h4 class="font-medium">{{ t('admin.settings.happyFirstToken.timing') }}</h4>
              <p class="hint">{{ t('admin.settings.happyFirstToken.timingHint') }}</p>
            </div>
            <span
              class="shrink-0 rounded-full px-3 py-1 text-xs font-medium"
              :class="form.enabled
                ? 'bg-primary-50 text-primary-700 dark:bg-primary-900/40 dark:text-primary-300'
                : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'"
            >{{ form.enabled ? t('common.enabled') : t('common.disabled') }}</span>
          </div>
          <HappyFirstTokenDelay v-model:min="form.min" v-model:max="form.max" />
        </div>
      </div>
    </div>
    <div class="divide-y divide-gray-100 rounded-xl border border-gray-200 dark:divide-dark-700 dark:border-dark-600">
      <header class="flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:justify-between sm:px-5">
        <div>
          <h3 class="font-semibold">{{ t('admin.settings.happyFirstToken.groups') }}</h3>
          <p class="hint">{{ t('admin.settings.happyFirstToken.groupsHint') }}</p>
        </div>
        <Select
          v-if="availableGroups.length"
          class="min-w-0 sm:w-56 sm:shrink-0"
          :model-value="null"
          :options="availableGroups"
          :aria-label="t('admin.settings.happyFirstToken.add')"
          searchable
          data-testid="happy-add-group"
          @update:model-value="addGroup"
        >
          <template #selected>
            <span class="flex items-center gap-2 text-primary-700 dark:text-primary-300">
              <Icon name="plus" size="sm" /> {{ t('admin.settings.happyFirstToken.add') }}
            </span>
          </template>
        </Select>
        <span v-else class="text-xs text-gray-500 sm:shrink-0 dark:text-gray-400">
          {{ groups.length ? t('admin.settings.happyFirstToken.allAdded') : t('common.noGroupsAvailable') }}
        </span>
      </header>
      <fieldset
        v-for="(group, index) in form.group_overrides"
        :key="group.group_id"
        :aria-label="groupLabel(group.group_id)"
        class="min-w-0 space-y-3 p-4 sm:px-5"
        :data-testid="`happy-group-${group.group_id}`"
      >
        <div class="flex items-center justify-between gap-2">
          <div class="flex min-w-0 items-center gap-3">
            <Toggle
              v-model="group.enabled"
              :aria-label="t('admin.settings.happyFirstToken.groupEnabled', { group: groupLabel(group.group_id) })"
              data-testid="happy-group-enabled"
            />
            <span class="break-words text-sm font-semibold [overflow-wrap:anywhere]">{{ groupLabel(group.group_id) }}</span>
          </div>
          <button
            class="inline-flex shrink-0 items-center gap-1 rounded-lg px-2 py-2 text-xs text-gray-500 hover:bg-red-50 hover:text-red-600 dark:text-gray-400 dark:hover:bg-red-950/40 dark:hover:text-red-400"
            type="button"
            data-testid="happy-remove-group"
            :aria-label="t('admin.settings.happyFirstToken.remove', { group: groupLabel(group.group_id) })"
            @click="form.group_overrides.splice(index, 1)"
          >
            <Icon name="trash" size="sm" /> {{ t('common.remove') }}
          </button>
        </div>
        <div class="grid gap-3 xl:grid-cols-2 xl:gap-4">
          <HappyFirstTokenDelay v-model:min="group.min" v-model:max="group.max" compact />
          <div class="grid gap-3 sm:grid-cols-2">
            <label v-for="flag in flags" :key="flag.key" class="min-w-0 text-sm text-gray-700 dark:text-gray-300">
              {{ flag.label }}
              <span class="relative mt-1.5 block">
                <select v-model="group[flag.key]" :data-testid="`happy-group-${flag.key}`" class="input appearance-none pl-3 pr-8">
                  <option :value="null">{{ t('admin.settings.happyFirstToken.inherit', { state: form[flag.key] ? t('common.enabled') : t('common.disabled') }) }}</option>
                  <option :value="true">{{ t('common.active') }}</option>
                  <option :value="false">{{ t('common.inactive') }}</option>
                </select>
                <Icon name="chevronDown" size="sm" class="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-gray-400" />
              </span>
            </label>
          </div>
        </div>
      </fieldset>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import HappyFirstTokenDelay from './HappyFirstTokenDelay.vue'
import type { HappyFirstTokenForm } from './happyFirstToken'

const { t } = useI18n()
const props = defineProps<{ groups: { id: number; name: string }[] }>()
const form = defineModel<HappyFirstTokenForm>({ required: true })
const container = ref<HTMLElement>()
const flags = computed(() => [
  { key: 'early_ack', label: t('admin.settings.happyFirstToken.earlyAck'), hint: t('admin.settings.happyFirstToken.earlyAckHint') },
  { key: 'delta_mode', label: t('admin.settings.happyFirstToken.deltaMode'), hint: t('admin.settings.happyFirstToken.deltaModeHint') }
] as const)

const groupNames = computed(() => new Map(props.groups.map(g => [g.id, g.name])))
function groupLabel(id: number) {
  return `${groupNames.value.get(id) ?? t('admin.settings.happyFirstToken.unavailable')} · #${id}`
}

const availableGroups = computed(() => {
  const used = new Set(form.value.group_overrides.map(group => group.group_id))
  return props.groups.filter(g => !used.has(g.id)).map(g => ({ value: g.id, label: groupLabel(g.id) }))
})

function addGroup(value: unknown) {
  const id = Number(value)
  if (!availableGroups.value.some(group => group.value === id)) return
  const { min, max, enabled } = form.value
  form.value.group_overrides.unshift({ group_id: id, enabled, min, max, early_ack: null, delta_mode: null })
}

function focusInvalid() {
  container.value?.querySelector<HTMLInputElement>('input[aria-invalid="true"]')?.focus()
}
defineExpose({ focusInvalid })
</script>

<style scoped>
.switch-row {
  @apply grid grid-cols-[1fr_auto] items-center gap-x-4 gap-y-1 text-sm sm:flex sm:justify-between;
}
.hint {
  @apply col-span-2 row-start-2 mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400;
}
</style>
