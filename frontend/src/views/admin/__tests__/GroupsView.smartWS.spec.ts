import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { AdminGroup } from '@/types'
import GroupsView from '@/views/admin/GroupsView.vue'
import { adminAPI } from '@/api/admin'

const {
  listGroups,
  duplicateGroup,
  updateGroup,
  getModelAllowlistCandidates,
  getUsageSummary,
  getCapacitySummary,
  getLiveCapability,
  showSuccess,
  showError
} = vi.hoisted(() => ({
  listGroups: vi.fn(),
  duplicateGroup: vi.fn(),
  updateGroup: vi.fn(),
  getModelAllowlistCandidates: vi.fn(),
  getUsageSummary: vi.fn(),
  getCapacitySummary: vi.fn(),
  getLiveCapability: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn()
}))

const authState = vi.hoisted(() => ({ isSimpleMode: false }))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    groups: {
      list: listGroups,
      duplicate: duplicateGroup,
      getModelAllowlistCandidates,
      getUsageSummary,
      getCapacitySummary,
      getLiveCapability,
      getSmartWS: vi.fn(),
      updateSmartWS: vi.fn(),
      getAll: vi.fn(),
      create: vi.fn(),
      update: updateGroup,
      delete: vi.fn(),
      updateSortOrder: vi.fn()
    },
    accounts: {
      list: vi.fn(),
      getById: vi.fn()
    }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showSuccess, showError })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => authState
}))

vi.mock('@/stores/onboarding', () => ({
  useOnboardingStore: () => ({
    isCurrentStep: vi.fn(() => false),
    nextStep: vi.fn()
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key })
  }
})

const sourceGroup: AdminGroup = {
  id: 42,
  name: 'Primary',
  description: null,
  platform: 'openai',
  rate_multiplier: 1,
  rpm_limit: 0,
  is_exclusive: false,
  status: 'active',
  subscription_type: 'standard',
  daily_limit_usd: null,
  weekly_limit_usd: null,
  monthly_limit_usd: null,
  allow_image_generation: false,
  allow_batch_image_generation: false,
  image_rate_independent: false,
  image_rate_multiplier: 1,
  batch_image_discount_multiplier: 0.5,
  batch_image_hold_multiplier: 0.6,
  image_price_1k: null,
  image_price_2k: null,
  image_price_4k: null,
  video_rate_independent: false,
  video_rate_multiplier: 1,
  video_price_480p: null,
  video_price_720p: null,
  video_price_1080p: null,
  web_search_price_per_call: null,
  peak_rate_enabled: false,
  peak_start: '',
  peak_end: '',
  peak_rate_multiplier: 1,
  claude_code_only: false,
  fallback_group_id: null,
  fallback_group_id_on_invalid_request: null,
  allow_messages_dispatch: false,
  default_mapped_model: '',
  messages_dispatch_model_config: undefined,
  require_oauth_only: false,
  require_privacy_set: false,
  created_at: '2026-07-16T00:00:00Z',
  updated_at: '2026-07-16T00:00:00Z',
  model_routing: null,
  model_routing_enabled: false,
  mcp_xml_inject: true,
  supported_model_scopes: [],
  account_count: 1,
  active_account_count: 1,
  rate_limited_account_count: 0,
  model_allowlist: undefined,
  sort_order: 10
}

const AppLayoutStub = defineComponent({
  template: '<main><slot /></main>'
})

const TablePageLayoutStub = defineComponent({
  template: '<section><slot name="filters" /><slot name="table" /><slot name="pagination" /></section>'
})

const DataTableStub = defineComponent({
  props: {
    data: { type: Array, default: () => [] },
    columns: { type: Array, default: () => [] },
    loading: { type: Boolean, default: false }
  },
  template: '<div><div v-for="row in data" :key="row.id"><slot name="cell-ip_rotation" :row="row" /><slot name="cell-actions" :row="row" /></div></div>'
})

const BaseDialogStub = defineComponent({
  props: {
    show: { type: Boolean, default: false }
  },
  template: '<div v-if="show"><slot /><slot name="footer" /></div>'
})

function mountView() {
  return mount(GroupsView, {
    global: {
      stubs: {
        AppLayout: AppLayoutStub,
        TablePageLayout: TablePageLayoutStub,
        DataTable: DataTableStub,
        Pagination: true,
        BaseDialog: BaseDialogStub,
        ConfirmDialog: true,
        EmptyState: true,
        Select: true,
        PlatformIcon: true,
        Icon: true,
        GroupCapacityBadge: true,
        GroupRateMultipliersModal: true,
        GroupRPMOverridesModal: true,
        VueDraggable: true
      }
    }
  })
}

describe('GroupsView duplicate action', () => {
  beforeEach(() => {
    authState.isSimpleMode = false
    localStorage.clear()
    vi.spyOn(console, 'error').mockImplementation(() => {})
    for (const fn of [
      listGroups,
      duplicateGroup,
      updateGroup,
      getModelAllowlistCandidates,
      getUsageSummary,
      getCapacitySummary,
      getLiveCapability,
      showSuccess,
      showError
    ]) {
      fn.mockReset()
    }

    listGroups.mockResolvedValue({
      items: [sourceGroup],
      total: 1,
      page: 1,
      page_size: 20,
      pages: 1
    })
    duplicateGroup.mockResolvedValue({
      ...sourceGroup,
      id: 43,
      name: 'Primary (Copy)',
      status: 'inactive'
    })
    getModelAllowlistCandidates.mockResolvedValue([])
    getUsageSummary.mockResolvedValue([])
    getCapacitySummary.mockResolvedValue([])
    getLiveCapability.mockResolvedValue({ supported: false })
    updateGroup.mockResolvedValue(sourceGroup)
    vi.mocked(adminAPI.groups.getSmartWS).mockReset().mockResolvedValue({ enabled: false, revision: 0 })
    vi.mocked(adminAPI.groups.updateSmartWS).mockReset().mockResolvedValue({ enabled: true, revision: 1 })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })


  it('reads and saves SmartWS from the group editor and shows the stored value on reopen', async () => {
    const wrapper = mountView()
    await flushPromises()
    await wrapper.findAll('button').find(b => b.text() === 'common.edit')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="group-smart-ws"]').exists()).toBe(true)
    expect(adminAPI.groups.getSmartWS).toHaveBeenCalledWith(42, expect.any(Object))
    const toggle = wrapper.get('[data-testid="smart-ws-toggle"]')
    expect(toggle.attributes('aria-checked')).toBe('false')
    await toggle.trigger('click')
    expect(adminAPI.groups.updateSmartWS).not.toHaveBeenCalled()
    await wrapper.get('#edit-group-form').trigger('submit')
    await flushPromises()
    expect(adminAPI.groups.updateSmartWS).toHaveBeenCalledWith(42, { enabled: true, revision: 0 })
    expect(showSuccess).toHaveBeenCalledWith('admin.groups.groupUpdated')
    expect(wrapper.find('#edit-group-form').exists()).toBe(false)
    vi.mocked(adminAPI.groups.getSmartWS).mockResolvedValue({ enabled: true, revision: 1 })
    await wrapper.findAll('button').find(b => b.text() === 'common.edit')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="smart-ws-toggle"]').attributes('aria-checked')).toBe('true')
    wrapper.unmount()
  })

  it('leaves default-off untouched when only ordinary group fields are saved', async () => {
    const wrapper = mountView(); await flushPromises()
    await wrapper.findAll('button').find(b => b.text() === 'common.edit')!.trigger('click'); await flushPromises()
    await wrapper.get('#edit-group-form').trigger('submit'); await flushPromises()
    expect(updateGroup).toHaveBeenCalledTimes(1)
    expect(adminAPI.groups.updateSmartWS).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('keeps the editor open and reports a partial save when SmartWS persistence fails', async () => {
    vi.mocked(adminAPI.groups.updateSmartWS).mockRejectedValue({ status: 503, message: 'settings unavailable' })
    const wrapper = mountView(); await flushPromises()
    await wrapper.findAll('button').find(b => b.text() === 'common.edit')!.trigger('click'); await flushPromises()
    await wrapper.get('[data-testid="smart-ws-toggle"]').trigger('click')
    await wrapper.get('#edit-group-form').trigger('submit'); await flushPromises()
    expect(updateGroup).toHaveBeenCalledTimes(1)
    expect(showSuccess).not.toHaveBeenCalled()
    expect(showError).toHaveBeenCalledWith('admin.groups.smartWS.partialSave')
    expect(wrapper.find('#edit-group-form').exists()).toBe(true)
    expect(wrapper.text()).toContain('settings unavailable')
    wrapper.unmount()
  })

  it('does not write SmartWS if the ordinary group update failed', async () => {
    updateGroup.mockRejectedValue({ message: 'group update failed' })
    const wrapper = mountView(); await flushPromises()
    await wrapper.findAll('button').find(b => b.text() === 'common.edit')!.trigger('click'); await flushPromises()
    await wrapper.get('[data-testid="smart-ws-toggle"]').trigger('click')
    await wrapper.get('#edit-group-form').trigger('submit'); await flushPromises()
    expect(adminAPI.groups.updateSmartWS).not.toHaveBeenCalled()
    expect(wrapper.get('[data-testid="smart-ws-toggle"]').attributes('aria-checked')).toBe('true')
    wrapper.unmount()
  })
})
