<template>
  <section class="card space-y-4 p-5 sm:p-6" :aria-busy="busy" aria-labelledby="team5x-guard-title">
    <div class="flex items-center justify-between gap-4">
      <h2 id="team5x-guard-title" class="flex items-center gap-2 font-semibold">
        <Icon name="shield" class="shrink-0 text-primary-600 dark:text-primary-400" />
        {{ t('admin.team5x.guard.title') }}
      </h2>
      <Toggle v-if="draft" v-model="draft.enabled" :disabled="locked" aria-labelledby="team5x-guard-title" />
    </div>
    <p v-if="phase === 'loading'" role="status" class="text-sm">{{ t('common.loading') }}</p>
    <div v-else-if="!draft" class="flex flex-wrap items-center gap-3">
      <p role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t('admin.team5x.guard.loadFailed') }}</p>
      <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t('common.tryAgain') }}</button>
    </div>
    <form v-else class="space-y-4" novalidate @submit.prevent="save">
      <p class="text-sm leading-6 text-gray-600 dark:text-dark-200">{{ t('admin.team5x.guard.scope') }}</p>
      <fieldset
        v-for="rule in rules" :key="rule.toggle" :disabled="locked" :aria-labelledby="rule.toggle"
        class="min-w-0 space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-600"
      >
        <div class="flex items-center justify-between gap-3">
          <h3 :id="rule.toggle" class="text-sm font-semibold">{{ t('admin.team5x.guard.' + rule.toggle) }}</h3>
          <Toggle v-model="draft[rule.toggle]" :aria-labelledby="rule.toggle" />
        </div>
        <div class="grid grid-cols-2 items-end gap-3 sm:grid-cols-4">
          <div v-for="field in rule.fields" :key="field">
            <label :for="'guard-' + field" class="input-label">{{ t('admin.team5x.guard.' + field) }}</label>
            <input
              :id="'guard-' + field" v-model.number="draft[field]" class="input" :class="{ 'input-error': invalidField === field }"
              type="number" inputmode="numeric" step="1" required :min="limits[field][0]" :max="maximum(field, draft)"
              :aria-invalid="invalidField === field" :aria-describedby="invalidField === field ? 'guard-error' : undefined"
            />
          </div>
        </div>
        <p class="text-xs leading-5 text-gray-500 dark:text-dark-300">{{ t('admin.team5x.guard.' + rule.hint) }}</p>
      </fieldset>
      <div class="space-y-2 rounded-xl border border-gray-200 p-4 dark:border-dark-600">
        <div class="flex items-center justify-between gap-3">
          <h3 id="new_account_grace_enabled" class="text-sm font-semibold">{{ t('admin.team5x.guard.new_account_grace_enabled') }}</h3>
          <Toggle
            v-model="draft.new_account_grace_enabled" :disabled="locked"
            aria-labelledby="new_account_grace_enabled" aria-describedby="guard-grace-hint"
          />
        </div>
        <p id="guard-grace-hint" class="text-xs leading-5 text-gray-500 dark:text-dark-300">{{ t('admin.team5x.guard.graceHint') }}</p>
      </div>
      <div class="flex flex-wrap items-center gap-4">
        <div>
          <label for="guard-pause_minutes" class="input-label">{{ t('admin.team5x.guard.pause_minutes') }}</label>
          <input
            id="guard-pause_minutes" v-model.number="draft.pause_minutes" class="input" :class="{ 'input-error': invalidField === 'pause_minutes' }"
            type="number" inputmode="numeric" step="1" required :min="limits.pause_minutes[0]" :max="limits.pause_minutes[1]"
            :disabled="locked" :aria-invalid="invalidField === 'pause_minutes'"
            :aria-describedby="invalidField === 'pause_minutes' ? 'guard-error' : undefined"
          />
        </div>
        <p class="min-w-44 flex-1 text-xs leading-5 text-gray-500 dark:text-dark-300">{{ t('admin.team5x.guard.expiry') }}</p>
      </div>
      <div class="flex flex-wrap items-center gap-3">
        <p v-if="invalidField" id="guard-error" role="alert" class="text-sm text-red-600 dark:text-red-400">
          {{ t('admin.team5x.guard.invalid', {
            field: t('admin.team5x.guard.' + invalidField), min: limits[invalidField][0], max: maximum(invalidField, draft)
          }) }}
        </p>
        <p v-else-if="noRule" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t('admin.team5x.guard.noRule') }}</p>
        <template v-else-if="phase === 'conflict'">
          <p role="alert" class="text-sm text-amber-700 dark:text-amber-300">{{ t('admin.team5x.guard.conflict') }}</p>
          <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t('admin.team5x.guard.reload') }}</button>
        </template>
        <p v-else-if="phase === 'saveFailed'" role="alert" class="text-sm text-red-600 dark:text-red-400">
          {{ t('admin.team5x.guard.saveFailed') }}
        </p>
        <p v-else-if="dirty || phase === 'saved'" role="status" class="text-sm text-gray-600 dark:text-dark-200">
          {{ dirty ? t('admin.team5x.guard.unsaved') : t('common.saved') }}
        </p>
        <button class="btn btn-primary ml-auto" type="submit" :disabled="!canSave">
          {{ phase === 'saving' ? t('common.saving') : t('admin.team5x.guard.save') }}
        </button>
      </div>
    </form>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import { getTeam5x429Guard, updateTeam5x429Guard, type Team5x429Guard } from '@/api/admin/team5x'

const { t } = useI18n()
const limits = {
  burst_seconds: [10, 600], burst_min_429: [1, 10000], burst_percent: [1, 99],
  sustained_seconds: [10, 600], sustained_min_requests: [1, 10000], sustained_percent: [1, 99],
  recent_seconds: [5, 600], pause_minutes: [1, 1440]
} as const
type Field = keyof typeof limits
const fields = Object.keys(limits) as Field[]
const rules = [
  { toggle: 'burst_enabled', fields: ['burst_seconds', 'burst_min_429', 'burst_percent'], hint: 'burstHint' },
  { toggle: 'sustained_enabled', fields: ['sustained_seconds', 'sustained_min_requests', 'sustained_percent', 'recent_seconds'], hint: 'sustainedHint' }
] as const

function maximum(field: Field, guard: Team5x429Guard) {
  return field === 'recent_seconds' ? guard.sustained_seconds : limits[field][1]
}
function firstInvalid(guard: Team5x429Guard) {
  return fields.find(key => !Number.isInteger(guard[key]) || guard[key] < limits[key][0] || guard[key] > maximum(key, guard))
}
function missingRule(guard: Team5x429Guard) {
  return guard.enabled && !guard.burst_enabled && !guard.sustained_enabled
}

const controller = new AbortController()
const draft = ref<Required<Team5x429Guard> | null>(null)
const stored = ref<Required<Team5x429Guard> | null>(null)
const phase = ref<'loading' | 'ready' | 'saving' | 'saved' | 'saveFailed' | 'conflict' | 'loadFailed'>('loading')
const busy = computed(() => phase.value === 'loading' || phase.value === 'saving')
const locked = computed(() => busy.value || phase.value === 'conflict')
const invalidField = computed(() => draft.value && firstInvalid(draft.value))
const noRule = computed(() => draft.value && missingRule(draft.value))
const dirty = computed(() => JSON.stringify(draft.value) !== JSON.stringify(stored.value))
const canSave = computed(() => !locked.value && dirty.value && !invalidField.value && !noRule.value)

function applySettings(value: Team5x429Guard) {
  const grace = value?.new_account_grace_enabled
  if (!value || typeof value.enabled !== 'boolean' || rules.some(rule => typeof value[rule.toggle] !== 'boolean') ||
    (grace !== undefined && typeof grace !== 'boolean') ||
    !Number.isSafeInteger(value.revision) || value.revision < 0 || firstInvalid(value) || missingRule(value)) {
    throw new Error('Invalid Team 5x guard settings')
  }
  stored.value = { ...value, new_account_grace_enabled: grace ?? false }
  draft.value = { ...stored.value }
}

async function load() {
  phase.value = 'loading'
  draft.value = null
  try {
    applySettings(await getTeam5x429Guard(controller.signal))
    phase.value = 'ready'
  } catch {
    phase.value = 'loadFailed'
  }
}

async function save() {
  if (!draft.value || !canSave.value) return
  phase.value = 'saving'
  try {
    const updated = await updateTeam5x429Guard({ ...draft.value }, controller.signal)
    if (updated.revision <= draft.value.revision) throw new Error('Stale Team 5x guard revision')
    applySettings(updated)
    phase.value = 'saved'
  } catch (error) {
    const failure = error as { status?: number; response?: { status?: number } }
    phase.value = (failure?.status ?? failure?.response?.status) === 409 ? 'conflict' : 'saveFailed'
  }
}

onMounted(load)
onBeforeUnmount(() => controller.abort())
</script>
