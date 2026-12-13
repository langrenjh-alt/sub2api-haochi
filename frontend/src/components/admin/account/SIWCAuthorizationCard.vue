<template>
  <section class="space-y-3 rounded-lg border border-gray-200 p-4 dark:border-dark-600">
    <div class="flex items-start justify-between gap-3">
      <div>
        <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('admin.accounts.siwc.title') }}
        </h4>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.siwc.hint') }}
        </p>
      </div>
      <span
        class="shrink-0 rounded-full px-2 py-0.5 text-xs font-medium"
        :class="statusClass"
      >
        {{ statusLabel }}
      </span>
    </div>

    <p v-if="error" class="rounded bg-red-50 px-3 py-2 text-xs text-red-700 dark:bg-red-950/40 dark:text-red-300">
      {{ error }}
    </p>

    <div v-if="status" class="grid grid-cols-2 gap-x-4 gap-y-1 text-xs text-gray-600 dark:text-gray-300">
      <div v-if="status.email">
        <span class="text-gray-400">{{ t('admin.accounts.siwc.email') }}:</span> {{ status.email }}
      </div>
      <div v-if="status.client_id">
        <span class="text-gray-400">{{ t('admin.accounts.siwc.clientId') }}:</span>
        <span class="font-mono">{{ status.client_id }}</span>
      </div>
      <div v-if="status.expires_at">
        <span class="text-gray-400">{{ t('admin.accounts.siwc.expiresAt') }}:</span>
        {{ formatTime(status.expires_at) }}
      </div>
      <div v-if="status.last_refresh_at">
        <span class="text-gray-400">{{ t('admin.accounts.siwc.lastRefresh') }}:</span>
        {{ formatTime(status.last_refresh_at) }}
      </div>
    </div>
    <p v-if="status?.last_error" class="text-xs text-amber-600 dark:text-amber-400">
      {{ status.last_error }}
    </p>

    <div v-if="!status?.authorized" class="space-y-2">
      <button type="button" class="btn btn-primary btn-sm" :disabled="loading" @click="startAuth">
        {{ loading ? t('admin.accounts.siwc.working') : t('admin.accounts.siwc.start') }}
      </button>

      <div v-if="authUrl" class="space-y-2 rounded bg-gray-50 p-3 dark:bg-dark-700">
        <p class="text-xs text-gray-600 dark:text-gray-300">
          {{ t('admin.accounts.siwc.openLinkHint') }}
        </p>
        <div class="flex flex-wrap gap-2">
          <button type="button" class="btn btn-secondary btn-sm" @click="openAuthUrl">
            {{ t('admin.accounts.siwc.openLink') }}
          </button>
          <button type="button" class="btn btn-secondary btn-sm" @click="copyAuthUrl">
            {{ copied ? t('admin.accounts.siwc.copied') : t('admin.accounts.siwc.copyLink') }}
          </button>
        </div>
        <p class="text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.siwc.callbackHint', { redirect: redirectUri }) }}
        </p>
        <textarea
          v-model="callbackInput"
          rows="3"
          class="input w-full font-mono text-xs"
          :placeholder="t('admin.accounts.siwc.callbackPlaceholder')"
        ></textarea>
        <button
          type="button"
          class="btn btn-primary btn-sm"
          :disabled="loading || !callbackInput.trim()"
          @click="completeAuth"
        >
          {{ loading ? t('admin.accounts.siwc.working') : t('admin.accounts.siwc.complete') }}
        </button>
      </div>

      <div class="space-y-2 rounded border border-dashed border-gray-300 p-3 dark:border-dark-600">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <p class="text-xs font-medium text-gray-700 dark:text-gray-200">
            {{ t('admin.accounts.siwc.autoTitle') }}
          </p>
          <div class="flex gap-1">
            <button
              type="button"
              class="rounded px-2 py-1 text-xs"
              :class="
                autoMode === 'password'
                  ? 'bg-primary-600 text-white'
                  : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
              "
              @click="autoMode = 'password'"
            >
              {{ t('admin.accounts.siwc.autoPasswordMode') }}
            </button>
            <button
              type="button"
              class="rounded px-2 py-1 text-xs"
              :class="
                autoMode === 'cookie'
                  ? 'bg-primary-600 text-white'
                  : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
              "
              @click="autoMode = 'cookie'"
            >
              {{ t('admin.accounts.siwc.autoCookieMode') }}
            </button>
          </div>
        </div>
        <p class="text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.siwc.autoHint') }}
        </p>
        <template v-if="autoMode === 'password'">
          <input v-model="autoForm.email" class="input w-full text-xs" :placeholder="t('admin.accounts.siwc.autoEmail')" />
          <input
            v-model="autoForm.password"
            type="password"
            class="input w-full text-xs"
            :placeholder="t('admin.accounts.siwc.autoPassword')"
          />
          <input
            v-model="autoForm.totp_secret"
            class="input w-full text-xs"
            :placeholder="t('admin.accounts.siwc.autoTotp')"
          />
          <input
            v-model="autoForm.workspace"
            class="input w-full text-xs"
            :placeholder="t('admin.accounts.siwc.autoWorkspace')"
          />
        </template>
        <template v-else>
          <textarea
            v-model="autoForm.cookies"
            rows="5"
            class="input w-full font-mono text-xs"
            :placeholder="t('admin.accounts.siwc.autoCookiesPlaceholder')"
          ></textarea>
        </template>
        <button type="button" class="btn btn-primary btn-sm" :disabled="autoWorking" @click="runAuto">
          {{ autoWorking ? t('admin.accounts.siwc.autoWorking') : t('admin.accounts.siwc.autoStart') }}
        </button>
        <p v-if="autoError" class="text-xs text-red-600 dark:text-red-400">{{ autoError }}</p>
      </div>
    </div>

    <div v-else class="flex flex-wrap gap-2">
      <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="refreshToken">
        {{ t('admin.accounts.siwc.refresh') }}
      </button>
      <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="probe">
        {{ t('admin.accounts.siwc.probe') }}
      </button>
      <button type="button" class="btn btn-danger btn-sm" :disabled="loading" @click="revoke">
        {{ t('admin.accounts.siwc.revoke') }}
      </button>
    </div>

    <p v-if="probeCount !== null" class="text-xs text-gray-500 dark:text-gray-400">
      {{ t('admin.accounts.siwc.probeResult', { count: probeCount }) }}
    </p>
  </section>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { SIWCStatus } from '@/api/admin/accounts'
import type { Account } from '@/types'
import { useAppStore } from '@/stores/app'

const props = defineProps<{ account: Account | null }>()
const { t } = useI18n()
const appStore = useAppStore()

const status = ref<SIWCStatus | null>(null)
const loading = ref(false)
const error = ref('')
const authUrl = ref('')
const sessionId = ref('')
const redirectUri = ref('')
const callbackInput = ref('')
const copied = ref(false)
const probeCount = ref<number | null>(null)

const statusLabel = computed(() => {
  const s = status.value
  if (!s) return t('admin.accounts.siwc.statusUnknown')
  if (s.authorized) return t('admin.accounts.siwc.statusAuthorized')
  if (s.needs_reauthorize) return t('admin.accounts.siwc.statusReauth')
  if (s.status === 'pending') return t('admin.accounts.siwc.statusPending')
  return t('admin.accounts.siwc.statusUnauthorized')
})

const statusClass = computed(() => {
  if (status.value?.authorized) return 'bg-green-100 text-green-700 dark:bg-green-900/40 dark:text-green-300'
  if (status.value?.needs_reauthorize) return 'bg-amber-100 text-amber-700 dark:bg-amber-900/40 dark:text-amber-300'
  return 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
})

const formatTime = (value: string) => {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}

const resetLocal = () => {
  error.value = ''
  authUrl.value = ''
  sessionId.value = ''
  callbackInput.value = ''
  copied.value = false
  probeCount.value = null
}

const loadStatus = async () => {
  if (!props.account || props.account.platform !== 'openai' || props.account.type !== 'oauth') {
    status.value = null
    return
  }
  try {
    status.value = await adminAPI.accounts.getSIWCStatus(props.account.id)
  } catch (err: any) {
    status.value = null
    error.value = err?.response?.data?.message || err?.message || String(err)
  }
}

watch(
  () => props.account?.id,
  () => {
    resetLocal()
    void loadStatus()
  },
  { immediate: true }
)

const startAuth = async () => {
  if (!props.account) return
  loading.value = true
  error.value = ''
  try {
    const result = await adminAPI.accounts.authorizeSIWC(props.account.id)
    authUrl.value = result.auth_url
    sessionId.value = result.session_id
    redirectUri.value = result.redirect_uri
    window.open(result.auth_url, '_blank', 'noopener,noreferrer')
  } catch (err: any) {
    error.value = err?.response?.data?.error?.message || err?.message || String(err)
  } finally {
    loading.value = false
  }
}

const copyAuthUrl = async () => {
  try {
    await navigator.clipboard.writeText(authUrl.value)
    copied.value = true
  } catch {
    copied.value = false
  }
}

const openAuthUrl = () => {
  if (authUrl.value) window.open(authUrl.value, '_blank', 'noopener,noreferrer')
}

const completeAuth = async () => {
  if (!props.account || !sessionId.value) return
  loading.value = true
  error.value = ''
  try {
    status.value = await adminAPI.accounts.exchangeSIWC(props.account.id, {
      session_id: sessionId.value,
      callback_url: callbackInput.value.trim()
    })
    appStore.showSuccess(t('admin.accounts.siwc.authorized'))
    authUrl.value = ''
    sessionId.value = ''
    callbackInput.value = ''
  } catch (err: any) {
    error.value =
      err?.response?.data?.error?.message ||
      err?.response?.data?.message ||
      err?.message ||
      String(err)
  } finally {
    loading.value = false
  }
}

const autoMode = ref<'password' | 'cookie'>('password')
const autoWorking = ref(false)
const autoError = ref('')
const autoForm = reactive({
  email: '',
  password: '',
  totp_secret: '',
  workspace: '',
  cookies: ''
})

const runAuto = async () => {
  if (!props.account) return
  autoWorking.value = true
  autoError.value = ''
  try {
    let cookies: unknown
    if (autoMode.value === 'cookie') {
      const text = autoForm.cookies.trim()
      if (!text) throw new Error(t('admin.accounts.siwc.autoCookiesRequired'))
      try {
        cookies = JSON.parse(text)
      } catch {
        throw new Error(t('admin.accounts.siwc.autoCookiesInvalid'))
      }
    }
    status.value = await adminAPI.accounts.autoAuthorizeSIWC(props.account.id, {
      mode: autoMode.value,
      email: autoForm.email.trim() || undefined,
      password: autoForm.password || undefined,
      totp_secret: autoForm.totp_secret.trim() || undefined,
      workspace: autoForm.workspace.trim() || undefined,
      cookies
    })
    appStore.showSuccess(t('admin.accounts.siwc.autoSuccess'))
  } catch (err: any) {
    autoError.value =
      err?.response?.data?.error?.message ||
      err?.response?.data?.message ||
      err?.message ||
      String(err)
  } finally {
    autoWorking.value = false
  }
}

const refreshToken = async () => {
  if (!props.account) return
  loading.value = true
  error.value = ''
  try {
    status.value = await adminAPI.accounts.refreshSIWC(props.account.id)
    appStore.showSuccess(t('admin.accounts.siwc.refreshed'))
  } catch (err: any) {
    error.value = err?.response?.data?.message || err?.message || String(err)
  } finally {
    loading.value = false
  }
}

const probe = async () => {
  if (!props.account) return
  loading.value = true
  error.value = ''
  try {
    const result = await adminAPI.accounts.probeSIWC(props.account.id)
    status.value = result.status
    probeCount.value = result.count
  } catch (err: any) {
    error.value = err?.response?.data?.error?.message || err?.message || String(err)
  } finally {
    loading.value = false
  }
}

const revoke = async () => {
  if (!props.account) return
  loading.value = true
  error.value = ''
  try {
    await adminAPI.accounts.revokeSIWC(props.account.id)
    await loadStatus()
    appStore.showSuccess(t('admin.accounts.siwc.revoked'))
  } catch (err: any) {
    error.value = err?.response?.data?.message || err?.message || String(err)
  } finally {
    loading.value = false
  }
}
</script>
