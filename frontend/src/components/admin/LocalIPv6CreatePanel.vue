<template>
  <form class="space-y-4" @submit.prevent="create">
    <div class="rounded-xl border border-primary-200 bg-primary-50 p-4 text-sm dark:border-primary-800 dark:bg-primary-900/20">
      <p class="font-medium text-gray-900 dark:text-gray-100">{{ t('admin.proxies.localIPv6.fixedTitle') }}</p>
      <p class="mt-1 text-gray-600 dark:text-gray-300">{{ t('admin.proxies.localIPv6.description') }}</p>
      <p v-if="status?.enabled" class="mt-2 break-all font-mono text-xs">{{ status.prefix }} · {{ status.entries }} {{ t('admin.proxies.localIPv6.managed') }}</p>
    </div>
    <p v-if="loading" role="status" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
    <p v-else-if="!status?.enabled" role="alert" class="text-sm text-amber-700 dark:text-amber-300">{{ t('admin.proxies.localIPv6.unavailable') }}</p>
    <div>
      <label for="local-ipv6-address" class="input-label">{{ t('admin.proxies.localIPv6.addressOptional') }}</label>
      <input id="local-ipv6-address" v-model="address" class="input font-mono" type="text" autocomplete="off" :disabled="busy" :aria-invalid="Boolean(address && !validAddress)" aria-describedby="local-ipv6-address-help" />
      <p id="local-ipv6-address-help" class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.proxies.localIPv6.addressHint') }}</p>
    </div>
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
      <div>
        <label for="local-ipv6-count" class="input-label">{{ t('admin.proxies.localIPv6.count') }}</label>
        <input id="local-ipv6-count" v-model.number="count" class="input" type="number" min="1" max="10000" step="1" :disabled="busy || Boolean(address.trim())" />
      </div>
      <div>
        <label for="local-ipv6-name" class="input-label">{{ t('admin.proxies.localIPv6.namePrefix') }}</label>
        <input id="local-ipv6-name" v-model="namePrefix" class="input" type="text" maxlength="40" :disabled="busy" />
      </div>
    </div>
    <p v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
    <div v-if="busy || completed" class="space-y-2" role="status" aria-live="polite" aria-atomic="true">
      <p class="text-sm">{{ t('admin.proxies.localIPv6.progress', { done: completed, total: requested }) }}</p>
      <progress class="h-2 w-full" :max="requested || 1" :value="completed" />
    </div>
    <div class="flex flex-wrap items-center justify-between gap-3">
      <p class="max-w-sm text-xs text-gray-500 dark:text-gray-400">{{ t('admin.proxies.localIPv6.createHint') }}</p>
      <button v-if="busy" class="btn btn-secondary" type="button" :disabled="cancelled" @click="cancelled = true">{{ t('admin.proxies.localIPv6.stopAfterBatch') }}</button>
      <button v-else class="btn btn-primary" type="submit" :disabled="!canSubmit">{{ t('admin.proxies.localIPv6.create') }}</button>
    </div>
  </form>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { create as createProxy, createLocalIPv6Batch, localIPv6Status, type LocalIPv6Status } from '@/api/admin/proxies'
import { isIPv6Literal } from '@/views/admin/proxiesLocalIPv6'

const emit = defineEmits<{ created: [count: number]; busy: [value: boolean] }>()
const { t } = useI18n()
const status = ref<LocalIPv6Status | null>(null)
const loading = ref(true)
const busy = ref(false)
const cancelled = ref(false)
const address = ref('')
const count = ref<number | string>(1)
const namePrefix = ref('')
const error = ref('')
const completed = ref(0)
const requested = ref(0)
const validAddress = computed(() => !address.value.trim() || isIPv6Literal(address.value.trim()))
const canSubmit = computed(() => status.value?.enabled && !busy.value && validAddress.value && (address.value.trim() || (Number.isInteger(count.value) && Number(count.value) >= 1 && Number(count.value) <= 10000)))
const errorMessage = (e: unknown) => (e as { response?: { data?: { message?: string; detail?: string } }; message?: string }).response?.data?.message || (e as Error).message || t('admin.proxies.failedToCreate')

onMounted(async () => {
  try { status.value = await localIPv6Status() } catch (e) { error.value = errorMessage(e) } finally { loading.value = false }
})

async function create() {
  if (!canSubmit.value) return
  busy.value = true; emit('busy', true); cancelled.value = false; completed.value = 0; error.value = ''
  requested.value = address.value.trim() ? 1 : Number(count.value)
  try {
    if (address.value.trim()) {
      await createManagedAddress()
      completed.value = 1
    } else {
      while (completed.value < requested.value && !cancelled.value) {
        const size = Math.min(status.value?.max_batch || 200, requested.value - completed.value)
        const items = await createLocalIPv6Batch(size, namePrefix.value.trim(), crypto.randomUUID())
        completed.value += items.length
        if (items.length !== size) throw new Error(t('admin.proxies.localIPv6.partial'))
      }
    }
    if (completed.value) emit('created', completed.value)
  } catch (e) {
    error.value = `${errorMessage(e)} (${completed.value}/${requested.value})`
  } finally { busy.value = false; emit('busy', false) }
}
async function createManagedAddress() {
  await createProxy({ name: `${namePrefix.value.trim() || t('admin.proxies.localIPv6.title')} ${address.value.trim()}`, kind: 'local_ipv6', local_ipv6_address: address.value.trim(), protocol: 'http', host: '', port: 0 })
}
</script>
