<template>
  <section class="card space-y-4 p-5 sm:p-6" :aria-busy="busy" aria-labelledby="team5x-stall-guard-title">
    <div class="flex items-center justify-between gap-4">
      <h2 id="team5x-stall-guard-title" class="flex items-center gap-2 font-semibold">
        <Icon name="shield" class="shrink-0 text-primary-600 dark:text-primary-400" />
        {{ t('admin.team5x.stallGuard.title') }}
      </h2>
      <Toggle v-if="draft" v-model="draft.enabled" :disabled="busy" aria-labelledby="team5x-stall-guard-title" />
    </div>
    <p v-if="phase === 'loading'" role="status" class="text-sm">{{ t('common.loading') }}</p>
    <div v-else-if="!draft" class="flex flex-wrap items-center gap-3">
      <p role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t('admin.team5x.stallGuard.loadFailed') }}</p>
      <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t('common.tryAgain') }}</button>
    </div>
    <form v-else class="space-y-4" novalidate @submit.prevent="save">
      <p class="text-sm leading-6 text-gray-600 dark:text-dark-200">{{ t('admin.team5x.stallGuard.scope') }}</p>
      <fieldset
        v-for="section in sections" :key="section.key" :aria-labelledby="'stall-guard-' + section.key"
        class="min-w-0 space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-600"
      >
        <h3 :id="'stall-guard-' + section.key" class="text-sm font-semibold">{{ t('admin.team5x.stallGuard.' + section.key) }}</h3>
        <div v-if="section.key === 'action'" class="flex flex-wrap gap-x-5 gap-y-2">
          <label v-for="action in ['pause', 'deprioritize']" :key="action" class="inline-flex items-center gap-2 text-sm">
            <input v-model="draft.action" type="radio" name="stall-action" :value="action" :disabled="busy" />
            {{ t('admin.team5x.stallGuard.' + action) }}
          </label>
        </div>
        <div v-if="section.key === 'conditions' || draft.action === 'deprioritize'" class="grid items-end gap-3 sm:grid-cols-3">
          <div v-for="field in section.fields" :key="field">
            <label :for="'stall-guard-' + field" class="input-label">{{ t('admin.team5x.stallGuard.' + field) }}</label>
            <input
              :id="'stall-guard-' + field" v-model.number="draft[field]" class="input" :class="{ 'input-error': invalidField === field }"
              type="number" inputmode="numeric" step="1" required min="1" :max="stallGuardLimits[field]" :disabled="busy"
              :aria-invalid="invalidField === field" :aria-describedby="invalidField === field ? 'stall-guard-error' : 'stall-guard-hint-' + section.key"
            />
          </div>
        </div>
        <p :id="'stall-guard-hint-' + section.key" class="text-xs leading-5 text-gray-500 dark:text-dark-300">
          {{ t('admin.team5x.stallGuard.' + (section.key === 'conditions' ? 'hint' : draft.action + 'Hint')) }}
        </p>
        <p v-if="section.key === 'conditions' && draft.threshold === 100" role="status" class="text-xs text-amber-700 dark:text-amber-300">
          {{ t('admin.team5x.stallGuard.unreachable') }}
        </p>
      </fieldset>
      <p class="text-xs leading-5 text-gray-500 dark:text-dark-300">{{ t('admin.team5x.stallGuard.resume') }}</p>
      <div class="flex flex-wrap items-center gap-3">
        <p v-if="invalidField" id="stall-guard-error" role="alert" class="text-sm text-red-600 dark:text-red-400">
          {{ t('admin.team5x.guard.invalid', {
            field: t('admin.team5x.stallGuard.' + invalidField), min: 1, max: stallGuardLimits[invalidField]
          }) }}
        </p>
        <p v-else-if="phase === 'saveFailed'" role="alert" class="text-sm text-red-600 dark:text-red-400">
          {{ t('admin.team5x.guard.saveFailed') }}
        </p>
        <p v-else-if="dirty || phase === 'saved'" role="status" class="text-sm text-gray-600 dark:text-dark-200">
          {{ dirty ? t('admin.team5x.guard.unsaved') : t('common.saved') }}
        </p>
        <button class="btn btn-primary ml-auto" type="submit" :disabled="!canSave">
          {{ phase === 'saving' ? t('common.saving') : t('admin.team5x.stallGuard.save') }}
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
import {
  getTeam5xStallGuard, invalidStallGuardField, stallGuardLimits,
  updateTeam5xStallGuard, type Team5xStallGuard
} from '@/api/admin/team5x'

const { t } = useI18n()
const sections = [
  { key: 'conditions', fields: ['threshold', 'min_samples', 'consecutive'] },
  { key: 'action', fields: ['priority', 'concurrency'] }
] as const
const controller = new AbortController()
const draft = ref<Team5xStallGuard | null>(null)
const stored = ref<Team5xStallGuard | null>(null)
const phase = ref<'loading' | 'ready' | 'saving' | 'saved' | 'saveFailed' | 'loadFailed'>('loading')
const busy = computed(() => phase.value === 'loading' || phase.value === 'saving')
// A pause must never save hidden edits to the priority or concurrency limits.
const submission = computed(() => {
  if (!draft.value || !stored.value) return null
  return draft.value.action === 'deprioritize' ? draft.value : {
    ...draft.value, priority: stored.value.priority, concurrency: stored.value.concurrency
  }
})
const invalidField = computed(() => submission.value && invalidStallGuardField(submission.value))
const dirty = computed(() => JSON.stringify(submission.value) !== JSON.stringify(stored.value))
const canSave = computed(() => !busy.value && dirty.value && !invalidField.value)

async function load() {
  phase.value = 'loading'
  try {
    stored.value = await getTeam5xStallGuard(controller.signal)
    draft.value = { ...stored.value }
    phase.value = 'ready'
  } catch {
    phase.value = 'loadFailed'
  }
}

async function save() {
  if (!submission.value || !canSave.value) return
  phase.value = 'saving'
  try {
    stored.value = await updateTeam5xStallGuard({ ...submission.value }, controller.signal)
    draft.value = { ...stored.value }
    phase.value = 'saved'
  } catch {
    phase.value = 'saveFailed'
  }
}

onMounted(load)
onBeforeUnmount(() => controller.abort())
</script>
