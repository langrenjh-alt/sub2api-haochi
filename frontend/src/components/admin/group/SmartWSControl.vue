<template>
  <section class="rounded-xl border border-gray-200 p-4 dark:border-dark-600" data-testid="group-smart-ws" :aria-busy="busy">
    <div class="flex items-start justify-between gap-4">
      <div class="min-w-0">
        <label :for="toggleId" class="text-sm font-medium text-gray-900 dark:text-gray-100">{{ t('admin.groups.smartWS.title') }}</label>
        <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.groups.smartWS.hint') }}</p>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.groups.smartWS.saveHint') }}</p>
      </div>
      <div class="flex min-h-11 min-w-11 shrink-0 items-center justify-center">
        <Toggle :id="toggleId" :model-value="draft" :disabled="disabled || busy || !loaded" :aria-label="t('admin.groups.smartWS.title')" :aria-describedby="statusId" class="disabled:cursor-not-allowed disabled:opacity-50" data-testid="smart-ws-toggle" @update:model-value="changeDraft" />
      </div>
    </div>
    <div class="mt-2 flex flex-wrap items-center justify-between gap-2">
      <p :id="statusId" role="status" aria-live="polite" aria-atomic="true" class="text-xs" :class="hasError ? 'text-red-600 dark:text-red-400' : 'text-gray-600 dark:text-gray-300'" data-testid="smart-ws-status">{{ statusText }}</p>
      <button type="button" class="min-h-11 rounded px-2 text-xs text-primary-600 hover:text-primary-700 focus:outline-none focus:ring-2 focus:ring-primary-500 disabled:cursor-not-allowed disabled:opacity-50 dark:text-primary-400" :disabled="disabled || busy" data-testid="smart-ws-reload" @click="load()">{{ t('admin.groups.smartWS.reload') }}</button>
    </div>
    <p v-if="errorMessage" role="alert" class="mt-1 text-xs text-red-600 dark:text-red-400">{{ errorMessage }}</p>
    <p v-if="dirty && !busy" class="mt-1 text-xs text-amber-700 dark:text-amber-300">{{ t('admin.groups.smartWS.reloadHint') }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import { adminAPI } from '@/api/admin'
import { extractApiErrorMessage } from '@/utils/apiError'
import type { GroupSmartWSPolicy } from '@/api/admin/groups'

const props = withDefaults(defineProps<{ groupId: number; disabled?: boolean }>(), { disabled: false })
const emit = defineEmits<{ (event: 'busy-change', value: boolean): void }>()
const { t } = useI18n()
const draft = ref(false)
const stored = ref<boolean | null>(null)
const revision = ref<number | null>(null)
const loading = ref(false)
const saving = ref(false)
const phase = ref<'ready' | 'loadError' | 'saveError' | 'conflict'>('ready')
const errorMessage = ref('')
let epoch = 0
let controller: AbortController | undefined
let saveJob: Promise<boolean> | undefined
const loaded = computed(() => stored.value !== null && revision.value !== null)
const dirty = computed(() => loaded.value && draft.value !== stored.value)
const busy = computed(() => loading.value || saving.value)
const hasError = computed(() => phase.value === 'loadError' || phase.value === 'saveError')
const toggleId = computed(() => `edit-smart-ws-${props.groupId}`)
const statusId = computed(() => `${toggleId.value}-status`)
const statusText = computed(() => {
  if (loading.value) return t('admin.groups.smartWS.loading')
  if (saving.value) return t('admin.groups.smartWS.saving')
  if (phase.value === 'loadError') return t('admin.groups.smartWS.loadFailed')
  if (phase.value === 'saveError') return t('admin.groups.smartWS.saveFailed')
  if (phase.value === 'conflict') return t('admin.groups.smartWS.conflict')
  if (dirty.value) return t('admin.groups.smartWS.unsaved')
  return t(stored.value ? 'admin.groups.smartWS.savedEnabled' : 'admin.groups.smartWS.savedDisabled')
})
watch(busy, value => emit('busy-change', value), { immediate: true, flush: 'sync' })

function validPolicy(value: GroupSmartWSPolicy): boolean {
  return value != null && typeof value.enabled === 'boolean' && Number.isSafeInteger(value.revision) && value.revision >= 0
}

async function load(conflict = false): Promise<boolean> {
  const generation = ++epoch
  const groupId = props.groupId
  controller?.abort()
  controller = new AbortController()
  stored.value = null
  revision.value = null
  draft.value = false
  errorMessage.value = ''
  phase.value = 'ready'
  saving.value = false
  loading.value = true
  try {
    const value = await adminAPI.groups.getSmartWS(groupId, { signal: controller.signal })
    if (generation !== epoch) return false
    if (!validPolicy(value)) throw new Error(t('admin.groups.smartWS.invalidResponse'))
    stored.value = value.enabled
    draft.value = value.enabled
    revision.value = value.revision
    phase.value = conflict ? 'conflict' : 'ready'
    return true
  } catch (error) {
    if (generation !== epoch) return false
    phase.value = 'loadError'
    errorMessage.value = extractApiErrorMessage(error, t('admin.groups.smartWS.loadFailed'))
    return false
  } finally {
    if (generation === epoch) loading.value = false
  }
}

function changeDraft(value: boolean) {
  if (props.disabled || busy.value || !loaded.value) return
  draft.value = value
  phase.value = 'ready'
  errorMessage.value = ''
}

function save(): Promise<boolean> {
  if (saveJob) return saveJob
  if (loading.value || !loaded.value) return Promise.resolve(false)
  if (!dirty.value) return Promise.resolve(true)
  const generation = epoch
  const groupId = props.groupId
  const desired = draft.value
  const expectedRevision = revision.value!
  saving.value = true
  errorMessage.value = ''
  const task = (async () => {
    try {
      const value = await adminAPI.groups.updateSmartWS(groupId, { enabled: desired, revision: expectedRevision })
      if (generation !== epoch) return false
      if (!validPolicy(value) || value.enabled !== desired || value.revision <= expectedRevision) throw new Error(t('admin.groups.smartWS.invalidResponse'))
      stored.value = value.enabled
      draft.value = value.enabled
      revision.value = value.revision
      phase.value = 'ready'
      return true
    } catch (error) {
      if (generation !== epoch) return false
      const failure = error as { status?: number; response?: { status?: number } }
      if ((failure?.status ?? failure?.response?.status) === 409) {
        await load(true)
      } else {
        phase.value = 'saveError'
        errorMessage.value = extractApiErrorMessage(error, t('admin.groups.smartWS.saveFailed'))
      }
      return false
    } finally {
      if (generation === epoch) saving.value = false
    }
  })()
  saveJob = task
  void task.finally(() => { if (saveJob === task) saveJob = undefined })
  return task
}

watch(() => props.groupId, () => { saveJob = undefined; void load() }, { immediate: true })
onBeforeUnmount(() => { epoch++; controller?.abort(); emit('busy-change', false) })
defineExpose({ save, reload: load })
</script>
