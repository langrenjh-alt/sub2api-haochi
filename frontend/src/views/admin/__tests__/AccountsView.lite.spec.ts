import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DOMWrapper, flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'

import AccountsView from '../AccountsView.vue'
import AccountActionMenu from '@/components/admin/account/AccountActionMenu.vue'

const { getTeam5xStallGuard, restoreTeam5xStallGuard } = vi.hoisted(() => ({
  getTeam5xStallGuard: vi.fn(), restoreTeam5xStallGuard: vi.fn()
}))
vi.mock('@/api/admin/team5x', () => ({ getTeam5xStallGuard, restoreTeam5xStallGuard }))

const {
  listAccounts,
  listWithEtag,
  getById,
  getBatchTodayStats,
  getBatchUsage,
  getUpstreamBillingProbeSettings,
  getAllProxies,
  getAllGroups,
  refreshCredentials,
  previewUpstreamGroup,
  updateAccount,
  setSchedulable,
  showError,
  showWarning
} = vi.hoisted(() => ({
  listAccounts: vi.fn(),
  listWithEtag: vi.fn(),
  getById: vi.fn(),
  getBatchTodayStats: vi.fn(),
  getBatchUsage: vi.fn(),
  getUpstreamBillingProbeSettings: vi.fn(),
  getAllProxies: vi.fn(),
  getAllGroups: vi.fn(),
  refreshCredentials: vi.fn(),
  previewUpstreamGroup: vi.fn(),
  updateAccount: vi.fn(),
  setSchedulable: vi.fn(),
  showError: vi.fn(),
  showWarning: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      list: listAccounts,
      getById,
      listWithEtag,
      getBatchTodayStats,
      getBatchUsage,
      getUpstreamBillingProbeSettings,
      delete: vi.fn(),
      batchClearError: vi.fn(),
      batchRefresh: vi.fn(),
      setSchedulable,
      refreshCredentials,
      previewUpstreamGroup,
      update: updateAccount
    },
    proxies: { getAllWithCount: getAllProxies },
    groups: { getAll: getAllGroups }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError, showWarning, showSuccess: vi.fn(), showInfo: vi.fn() })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ token: 'test-token', isSimpleMode: false })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return { ...actual, useI18n: () => ({ t: (key: string) => key }) }
})

const DataTableStub = defineComponent({
  props: { data: { type: Array, default: () => [] }, columns: Array, loading: Boolean },
  template: `
    <div>
      <template v-if="!loading"><div v-for="row in data" :key="row.id" :data-account-name="row.name">
        <slot name="cell-name" :row="row" :value="row.name" />
        <slot name="cell-groups" :row="row" />
        <slot name="cell-status" :row="row" />
        <slot name="cell-schedulable" :row="row" />
        <slot v-if="columns.some(col => col.key === 'account_metrics')" name="cell-account_metrics" :row="row" />
        <slot name="cell-usage" :row="row" />
        <slot name="cell-actions" :row="row" />
      </div></template>
    </div>
  `
})

const AccountGroupsCellStub = defineComponent({
  props: { groups: { type: Array, default: () => [] } },
  template: '<span data-test="account-groups">{{ groups.map(group => group.name).join(",") }}</span>'
})

const EditAccountModalStub = defineComponent({
  props: { show: Boolean, account: { type: Object, default: null }, proxies: Array },
  template: '<div data-test="edit-account">{{ show ? account?.name : "" }}</div>'
})

const AccountTestModalStub = defineComponent({
  props: { show: Boolean, account: { type: Object, default: null } },
  template: '<div data-test="test-account">{{ show ? account?.name : "" }}</div>'
})

const AccountStatsModalStub = defineComponent({
  props: { show: Boolean, account: { type: Object, default: null } },
  template: '<div data-test="stats-account">{{ show ? account?.name : "" }}</div>'
})

function mountView(stubActionMenu = true, realUsageCell = false) {
  return mount(AccountsView, {
    attachTo: document.body,
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>' },
        DataTable: DataTableStub,
        AccountTableActions: { template: `<div><button data-test="manual-refresh" @click="$emit('refresh')">refresh</button><button data-test="open-create" @click="$emit('create')">create</button><slot name="after" /></div>` },
        AccountTableFilters: true,
        AccountBulkActionsBar: true,
        Pagination: true,
        ConfirmDialog: true,
        AccountActionMenu: stubActionMenu,
        ImportDataModal: true,
        ReAuthAccountModal: true,
        AccountTestModal: AccountTestModalStub,
        AccountStatsModal: AccountStatsModalStub,
        ScheduledTestsPanel: true,
        SyncFromCrsModal: true,
        TempUnschedStatusModal: true,
        ErrorPassthroughRulesModal: true,
        TLSFingerprintProfilesModal: true,
        CreateAccountModal: true,
        EditAccountModal: EditAccountModalStub,
        BulkEditAccountModal: true,
        PlatformTypeBadge: true,
        AccountCapacityCell: true,
        AccountStatusIndicator: true,
        FingerprintUptime: { props: ['tracks'], template: '<div data-test="uptime">{{ JSON.stringify(tracks) }}</div>' },
        AccountTodayStatsCell: true,
        AccountGroupsCell: AccountGroupsCellStub,
        AccountUsageCell: !realUsageCell,
        UpstreamBillingRateCell: true,
        HelpTooltip: true,
        Icon: true,
        Teleport: stubActionMenu
      }
    }
  })
}

const listRow = {
  id: 42,
  name: 'compact row',
  platform: 'openai',
  type: 'oauth',
  status: 'active',
  schedulable: true,
  concurrency: 2,
  priority: 1,
  group_ids: [7],
  extra: {},
  credentials: {}
}

const fullAccount = {
  ...listRow,
  groups: [{ id: 7, name: 'codex', platform: 'openai' }],
  account_groups: [{ account_id: 42, group_id: 7 }],
  credentials: { api_key: 'redacted' },
  extra: { detail_only: true }
}

describe('admin AccountsView lite account list', () => {
  beforeEach(() => {
    localStorage.clear()
    listAccounts.mockReset().mockResolvedValue({ items: [listRow], total: 1, page: 1, page_size: 20, pages: 1 })
    listWithEtag.mockReset().mockResolvedValue({ notModified: true, etag: 'compact-etag', data: null })
    getById.mockReset().mockResolvedValue(fullAccount)
    getBatchTodayStats.mockReset().mockResolvedValue({ stats: {} })
    getTeam5xStallGuard.mockReset().mockResolvedValue({
      enabled: true, threshold: 10, min_samples: 5, consecutive: 2, action: 'deprioritize', priority: 2, concurrency: 50
    })
    restoreTeam5xStallGuard.mockReset().mockResolvedValue(true)
    getBatchUsage.mockReset().mockResolvedValue({ usage: { '42': { five_hour: { utilization: 21 }, seven_day: { utilization: 31 } } }, errors: {} })
    getUpstreamBillingProbeSettings.mockReset().mockResolvedValue({ enabled: true })
    getAllProxies.mockReset().mockResolvedValue([])
    getAllGroups.mockReset().mockResolvedValue([{ id: 7, name: 'codex', platform: 'openai' }])
    refreshCredentials.mockReset()
    setSchedulable.mockReset()
    showError.mockReset()
    showWarning.mockReset()
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('shows metrics by default and shares a single batch when enabling the other stats columns', async () => {
    getBatchTodayStats.mockResolvedValue({ stats: { '42': { metrics: { avg_tps: 27.4 } } } })
    const wrapper = mountView()
    await flushPromises()
    const columnKeys = () => (wrapper.getComponent(DataTableStub).props('columns') as { key: string }[]).map(col => col.key)
    expect(columnKeys()).toContain('account_metrics')
    expect(columnKeys()).not.toContain('today_stats')
    expect(wrapper.get('dd').text()).toBe('27.4 t/s')
    await wrapper.get('button[title="admin.accounts.moreActions"]').trigger('click')
    const toggle = (label: string) => wrapper.findAll('button')
      .find(button => button.text() === 'admin.accounts.columns.' + label)!.trigger('click')
    await toggle('todayStats')
    expect(columnKeys()[columnKeys().indexOf('today_stats') + 1]).toBe('account_metrics')
    await toggle('accountMetrics')
    expect(columnKeys()).not.toContain('account_metrics')
    expect(JSON.parse(localStorage.getItem('account-hidden-columns')!)).toContain('account_metrics')
    await toggle('accountMetrics')
    await flushPromises()
    expect(getBatchTodayStats).toHaveBeenCalledTimes(1)
    expect(getBatchTodayStats).toHaveBeenCalledWith([42])
    wrapper.unmount()
  })

  it('reserves the fifth metric for OpenAI accounts in group 2 before samples arrive', async () => {
    const items = [
      listRow,
      { ...listRow, id: 43, name: 'team', group_ids: [7, 2] },
      { ...listRow, id: 44, name: 'other', group_ids: [2], platform: 'anthropic' }
    ]
    listAccounts.mockResolvedValueOnce({ items, total: 3, page: 1, page_size: 20, pages: 1 })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.get('[data-account-name="compact row"]').findAll('dd')).toHaveLength(4)
    expect(wrapper.get('[data-account-name="other"]').findAll('dd')).toHaveLength(4)
    expect(wrapper.get('[data-account-name="team"]').findAll('dd')[4].text()).toBe('—')
    expect(getTeam5xStallGuard).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('loads the current stall rule once per batch and still shows raw metrics if the rule is unavailable', async () => {
    const row = { ...listRow, group_ids: [2] }
    const items = [row, { ...row, id: 43, name: 'another' }]
    listAccounts.mockResolvedValue({ items, total: 2, page: 1, page_size: 20, pages: 1 })
    const stats = { metrics: { stall_10m: { total: 20, hits: 3 } } }
    getBatchTodayStats.mockImplementation(async () => ({ stats: { '42': stats, '43': stats } }))
    const wrapper = mountView()
    await flushPromises()
    expect(getTeam5xStallGuard).toHaveBeenCalledTimes(1)
    expect(wrapper.findAll('dd.text-red-600').map(cell => cell.text())).toEqual(['15.0%', '15.0%'])
    getTeam5xStallGuard.mockRejectedValueOnce(new Error('offline'))
    await wrapper.get('[data-test="manual-refresh"]').trigger('click')
    await flushPromises()
    expect(getTeam5xStallGuard).toHaveBeenCalledTimes(2)
    expect(wrapper.findAll('dd.text-red-600')).toHaveLength(0)
    expect(wrapper.findAll('dd')[4].text()).toBe('15.0%')
    wrapper.unmount()
  })

  it('requests manual resume only when turning a row on and removes its stale hold without losing history', async () => {
    const track = { group_id: 7, held: true, history: [{ status: 'unknown', reason: 'upstream_error' }] }
    const row = { ...listRow, schedulable: false, manual_schedulable: true, fingerprint_tracks: [track] }
    listAccounts.mockResolvedValueOnce({ items: [row], total: 1, page: 1, page_size: 20, pages: 1 })
    setSchedulable.mockResolvedValueOnce({ ...listRow, manual_schedulable: true })
      .mockResolvedValueOnce({ ...listRow, schedulable: false, manual_schedulable: false })
    const wrapper = mountView()
    await flushPromises()
    const toggle = wrapper.get('[data-account-name] [role="switch"]')
    await toggle.trigger('click')
    await flushPromises()
    expect(setSchedulable).toHaveBeenNthCalledWith(1, 42, true, { manualResume: true })
    expect(toggle.attributes('aria-checked')).toBe('true')
    expect(JSON.parse(wrapper.get('[data-test="uptime"]').text())).toEqual([{ ...track, held: false }])
    expect(showWarning).not.toHaveBeenCalled()
    await toggle.trigger('click')
    await flushPromises()
    expect(setSchedulable).toHaveBeenNthCalledWith(2, 42, false)
    expect(toggle.attributes('aria-checked')).toBe('false')
    wrapper.unmount()
  })

  it('keeps a blocked account off and explains that it cannot accept requests', async () => {
    const row = { ...listRow, schedulable: false, manual_schedulable: false }
    listAccounts.mockResolvedValueOnce({ items: [row], total: 1, page: 1, page_size: 20, pages: 1 })
    setSchedulable.mockResolvedValueOnce({ ...row, manual_schedulable: true, status: 'error' })
    const wrapper = mountView()
    await flushPromises()
    const toggle = wrapper.get('[data-account-name] [role="switch"]')
    await toggle.trigger('click')
    await flushPromises()
    expect(setSchedulable).toHaveBeenCalledWith(42, true, { manualResume: true })
    expect(toggle.attributes('aria-checked')).toBe('false')
    expect(showWarning).toHaveBeenCalledWith('admin.accounts.schedulingControl.resumeBlocked')
    wrapper.unmount()
  })

  it('restores a priority reduction through its own endpoint, preserving the manual scheduling switch on failure', async () => {
    const marker = {
      group_id: 2, action: 'deprioritize', priority: 2, concurrency: 50,
      hits: 23, total: 55, triggered_at: '2026-12-22T04:54:47Z'
    }
    const row = { ...listRow, group_ids: [2], manual_schedulable: true, extra: { team5x_stall_guard: marker } }
    listAccounts.mockResolvedValueOnce({ items: [row], total: 1, page: 1, page_size: 20, pages: 1 })
    const wrapper = mountView()
    await flushPromises()
    const restore = wrapper.get('button[title="admin.accounts.schedulingControl.stallRestoreHint"]')
    restoreTeam5xStallGuard.mockRejectedValueOnce(new Error('timeout'))
    await restore.trigger('click')
    await flushPromises()
    expect(showError).toHaveBeenCalledWith('admin.accounts.schedulingControl.stallRestoreFailed')
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('true')
    expect(listAccounts).toHaveBeenCalledTimes(1)
    await restore.trigger('click')
    await flushPromises()
    expect(restoreTeam5xStallGuard).toHaveBeenCalledWith(42)
    expect(listAccounts).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).not.toContain('schedulingControl.stallRestore')
    wrapper.unmount()
  })

  it('loads only when the first column using today stats becomes visible', async () => {
    localStorage.setItem('account-hidden-columns', JSON.stringify(['today_stats', 'usage', 'account_metrics']))
    const wrapper = mountView()
    await flushPromises()
    expect(getBatchTodayStats).not.toHaveBeenCalled()
    await wrapper.get('button[title="admin.accounts.moreActions"]').trigger('click')
    await wrapper.findAll('button').find(button => button.text() === 'admin.accounts.columns.accountMetrics')!.trigger('click')
    await flushPromises()
    expect(getBatchTodayStats).toHaveBeenCalledTimes(1)
    expect(wrapper.findAll('dd').map(node => node.text())).toEqual(['—', '—', '—', '—'])
    wrapper.unmount()
  })

  it('refreshes metrics even on a 304 list, then clears stale values on manual batch failure', async () => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    vi.spyOn(console, 'error').mockImplementation(() => {})
    localStorage.setItem('account-hidden-columns', JSON.stringify(['today_stats', 'usage']))
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    getBatchTodayStats
      .mockResolvedValueOnce({ stats: { '42': { metrics: { avg_tps: 27.4 } } } })
      .mockResolvedValueOnce({ stats: { '42': { metrics: { avg_tps: 35 } } } })
      .mockRejectedValueOnce(new Error('offline'))
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.get('dd').text()).toBe('27.4 t/s')
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(wrapper.get('dd').text()).toBe('35.0 t/s')
    await wrapper.get('[data-test="manual-refresh"]').trigger('click')
    await flushPromises()
    expect(getBatchTodayStats).toHaveBeenCalledTimes(3)
    expect(wrapper.get('dd').text()).toBe('—')
    wrapper.unmount()
  })

  it('deduplicates pending requests and ignores late results from another page', async () => {
    let finish!: (value: unknown) => void
    getBatchTodayStats.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
      .mockResolvedValueOnce({ stats: { '77': { metrics: { avg_tps: 32 } } } })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.get('dl').attributes('aria-busy')).toBe('true')
    await wrapper.get('[data-test="manual-refresh"]').trigger('click')
    await flushPromises()
    expect(getBatchTodayStats).toHaveBeenCalledTimes(1)
    listAccounts.mockResolvedValueOnce({ items: [{ ...listRow, id: 77 }], total: 1, page: 1, page_size: 20, pages: 1 })
    await wrapper.get('[data-test="manual-refresh"]').trigger('click')
    await flushPromises()
    expect(getBatchTodayStats).toHaveBeenLastCalledWith([77])
    finish({ stats: { '42': { metrics: { avg_tps: 27.4 } } } })
    await flushPromises()
    expect(wrapper.get('dd').text()).toBe('32.0 t/s')
    wrapper.unmount()
  })

  it('preserves uptime through partial account updates but accepts authoritative clears', async () => {
    const tracks = [{ group_id: 7, group_name: 'codex', model: 'gpt-6.2-sol', held: false,
      history: [{ at: '2026-11-26T12:00:00Z', status: 'fail', reason: 'mismatch' }] }]
    listAccounts.mockResolvedValue({ items: [{ ...listRow, fingerprint_tracks: tracks }], total: 1, page: 1, page_size: 20, pages: 1 })
    const wrapper = mountView()
    await flushPromises()
    const expectHistory = () => expect(wrapper.get('[data-test="uptime"]').text()).toContain('mismatch')
    expectHistory()
    // Editing, credential refresh, reset/recovery all call this shared patch path.
    wrapper.findComponent(EditAccountModalStub).vm.$emit('updated', { ...fullAccount, name: 'edited' })
    await flushPromises()
    expectHistory()
    wrapper.findComponent(EditAccountModalStub).vm.$emit('updated', { ...fullAccount, fingerprint_tracks: [] })
    await flushPromises()
    expect(wrapper.get('[data-test="uptime"]').text()).toBe('[]')
    wrapper.findComponent(EditAccountModalStub).vm.$emit('updated', { ...fullAccount, fingerprint_tracks: tracks })
    await flushPromises()
    expectHistory()
    wrapper.findComponent(EditAccountModalStub).vm.$emit('updated', { ...fullAccount, group_ids: [] })
    await flushPromises()
    expect(wrapper.get('[data-test="uptime"]').text()).toBe('[]')
    wrapper.findComponent(EditAccountModalStub).vm.$emit('updated', { ...fullAccount, fingerprint_tracks: tracks })
    await flushPromises()
    expectHistory()
    // A full list response without tracks is authoritative (disabled/deleted group).
    listAccounts.mockResolvedValue({ items: [listRow], total: 1, page: 1, page_size: 20, pages: 1 })
    await wrapper.get('[data-test="manual-refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="uptime"]').text()).not.toContain('mismatch')
    wrapper.unmount()
  })

  it('loads proxies with account counts and passes them to create and edit modals', async () => {
    const proxies = [
      { id: 1, name: 'Unused proxy', account_count: 0 },
      { id: 2, name: 'Shared proxy', account_count: 7 }
    ]
    getAllProxies.mockResolvedValue(proxies)
    const wrapper = mountView()
    await flushPromises()

    expect(getAllProxies).toHaveBeenCalledTimes(1)
    expect(wrapper.findComponent({ name: 'CreateAccountModal' }).props('proxies')).toEqual(proxies)
    expect(wrapper.findComponent(EditAccountModalStub).props('proxies')).toEqual(proxies)
    wrapper.unmount()
  })

  it('reloads proxy account counts each time the create dialog opens and keeps them on failure', async () => {
    const initial = [{ id: 2, name: 'Shared proxy', account_count: 7 }]
    const refreshed = [{ id: 2, name: 'Shared proxy', account_count: 8 }]
    getAllProxies.mockResolvedValueOnce(initial).mockResolvedValueOnce(refreshed).mockRejectedValueOnce(new Error('offline'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const wrapper = mountView()
    await flushPromises()
    const createModal = () => wrapper.findComponent({ name: 'CreateAccountModal' })
    expect(createModal().props('proxies')).toEqual(initial)

    await wrapper.get('[data-test="open-create"]').trigger('click')
    await flushPromises()
    expect(getAllProxies).toHaveBeenCalledTimes(2)
    expect(createModal().props('proxies')).toEqual(refreshed)

    createModal().vm.$emit('close')
    await flushPromises()
    expect(getAllProxies).toHaveBeenCalledTimes(2)

    await wrapper.get('[data-test="open-create"]').trigger('click')
    await flushPromises()
    expect(getAllProxies).toHaveBeenCalledTimes(3)
    expect(createModal().props('proxies')).toEqual(refreshed)
    wrapper.unmount()
  })

  it('applies an older proxy response when a newer refresh fails, but never lets it overwrite a newer one', async () => {
    type ProxyList = Array<{ id: number; name: string; account_count: number }>
    const deferred = () => {
      let resolve!: (value: ProxyList) => void
      let reject!: (reason: Error) => void
      const promise = new Promise<ProxyList>((res, rej) => { resolve = res; reject = rej })
      return { promise, resolve, reject }
    }
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const createModal = (wrapper: ReturnType<typeof mountView>) => wrapper.findComponent({ name: 'CreateAccountModal' })

    // Mount request is slow; the dialog-open request fails first.
    const mountLoad = deferred()
    const openLoad = deferred()
    getAllProxies.mockReturnValueOnce(mountLoad.promise).mockReturnValueOnce(openLoad.promise)
    let wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="open-create"]').trigger('click')
    openLoad.reject(new Error('offline'))
    await flushPromises()
    mountLoad.resolve([{ id: 1, name: 'Shared proxy', account_count: 3 }])
    await flushPromises()
    expect(createModal(wrapper).props('proxies')).toEqual([{ id: 1, name: 'Shared proxy', account_count: 3 }])
    wrapper.unmount()

    // Mount request is slow; the dialog-open request succeeds first with newer counts.
    const slowMount = deferred()
    const fastOpen = deferred()
    getAllProxies.mockReset().mockReturnValueOnce(slowMount.promise).mockReturnValueOnce(fastOpen.promise)
    wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="open-create"]').trigger('click')
    fastOpen.resolve([{ id: 1, name: 'Shared proxy', account_count: 4 }])
    await flushPromises()
    slowMount.resolve([{ id: 1, name: 'Shared proxy', account_count: 3 }])
    await flushPromises()
    expect(createModal(wrapper).props('proxies')).toEqual([{ id: 1, name: 'Shared proxy', account_count: 4 }])
    wrapper.unmount()
  })

  it('refreshes proxy account counts after accounts are created while the dialog stays open', async () => {
    const before = [{ id: 2, name: 'Shared proxy', account_count: 7 }]
    const after = [{ id: 2, name: 'Shared proxy', account_count: 9 }]
    getAllProxies.mockResolvedValueOnce(before).mockResolvedValueOnce(before).mockResolvedValueOnce(after)
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="open-create"]').trigger('click')
    await flushPromises()
    const createModal = wrapper.findComponent({ name: 'CreateAccountModal' })
    expect(createModal.props('proxies')).toEqual(before)

    createModal.vm.$emit('created')
    await flushPromises()
    expect(getAllProxies).toHaveBeenCalledTimes(3)
    expect(createModal.props('proxies')).toEqual(after)
    wrapper.unmount()
  })

  it('syncs the selected row without clearing notes missing from the upstream', async () => {
    const account = { ...listRow, type: 'apikey', notes: 'local notes' }
    listAccounts.mockResolvedValue({ items: [account], total: 1, page: 1, page_size: 20, pages: 1 })
    previewUpstreamGroup.mockResolvedValueOnce({}).mockResolvedValueOnce({ name: 'New group' })
    updateAccount.mockReset().mockResolvedValue({ ...account, name: 'New group' })
    const wrapper = mountView()
    await flushPromises()
    const sync = wrapper.get('button[aria-label="admin.accounts.upstreamBilling.saveGroup"]')
    await sync.trigger('click')
    await flushPromises()
    expect(updateAccount).not.toHaveBeenCalled()
    await sync.trigger('click')
    await flushPromises()
    expect(previewUpstreamGroup).toHaveBeenLastCalledWith({ account_id: account.id })
    expect(updateAccount).toHaveBeenCalledWith(account.id, { name: 'New group' })
    expect(wrapper.find('[data-account-name="New group"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it.each([
    ['anthropic', 'oauth'], ['anthropic', 'setup-token'], ['gemini', 'oauth']
  ])('updates %s %s usage on auto-refresh without force or unrelated probes', async (platform, type) => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    vi.spyOn(window, 'matchMedia').mockImplementation(() => ({
      matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn()
    }) as unknown as MediaQueryList)
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    const account = { ...listRow, platform, type }
    listAccounts.mockResolvedValue({ items: [account], total: 1, page: 1, page_size: 20, pages: 1 })
    const wrapper = mountView(true, true)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    expect(getBatchUsage).toHaveBeenCalledTimes(1)
    expect(getBatchUsage).toHaveBeenCalledWith([42], false)

    const next = { ...account, extra: { session_window_utilization: 0.44, passive_usage_7d_utilization: 0.54 }, last_used_at: platform === 'gemini' ? '2026-11-16T10:00:00Z' : null }
    getBatchUsage.mockResolvedValue({ usage: { '42': { five_hour: { utilization: 44 }, seven_day: { utilization: 54 } } }, errors: {} })
    listWithEtag.mockResolvedValue({ notModified: false, etag: 'new', data: { items: [next], total: 1, pages: 1 } })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(getBatchUsage).toHaveBeenCalledTimes(2)
    expect(getBatchUsage).toHaveBeenLastCalledWith([42], false)
    const cell = wrapper.findComponent({ name: 'AccountUsageCell' })
    expect(cell.props('account').last_used_at).toBe(next.last_used_at)
    expect(cell.props('batchedUsage').seven_day.utilization).toBe(54)
    cell.props('requestBatchedUsage')(cell.props('account'))
    await vi.advanceTimersByTimeAsync(1)
    expect(getBatchUsage).toHaveBeenCalledTimes(2)

    listWithEtag.mockResolvedValue({ notModified: false, etag: 'unrelated', data: { items: [{ ...next, updated_at: 'new', current_concurrency: 2, extra: { ...next.extra, unrelated: true } }], total: 1, pages: 1 } })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(getBatchUsage).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('keeps lite=1 on the initial list request', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(listAccounts).toHaveBeenCalledWith(
      1,
      20,
      expect.objectContaining({ lite: '1' }),
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
    wrapper.unmount()
  })

  it('keeps existing rows mounted and busy while a manual list refresh is pending', async () => {
    const wrapper = mountView()
    await flushPromises()
    const row = wrapper.get('[data-account-name="compact row"]').element
    let finish: (value: unknown) => void = () => {}
    listAccounts.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await wrapper.get('[data-test="manual-refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.getComponent(DataTableStub).props('loading')).toBe(false)
    expect(wrapper.get('[data-account-name="compact row"]').element).toBe(row)
    expect(wrapper.find('[aria-busy="true"]').attributes()).toHaveProperty('inert')
    finish({ items: [{ ...listRow, name: 'updated row' }], total: 1, page: 1, page_size: 20, pages: 1 })
    await flushPromises()
    expect(wrapper.get('[data-account-name="updated row"]').element).toBe(row)
    expect(wrapper.find('[aria-busy="true"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('still shows initial loading when no rows are available', async () => {
    let finish: (value: unknown) => void = () => {}
    listAccounts.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.getComponent(DataTableStub).props('loading')).toBe(true)
    finish({ items: [listRow], total: 1, page: 1, page_size: 20, pages: 1 })
    await flushPromises()
    wrapper.unmount()
  })

  it('maps group_ids through the group catalog for the table cell', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.get('[data-test="account-groups"]').text()).toBe('codex')
    wrapper.unmount()
  })

  it('keeps the action menu open during internal scrolling but closes it on table scrolling', async () => {
    const wrapper = mountView(false)
    await flushPromises()

    const trigger = wrapper.findAll('button').find(button => button.text() === 'common.more')!
    await trigger.trigger('click')
    const menu = new DOMWrapper(document.body.querySelector('.action-menu-content')!)
    menu.element.dispatchEvent(new Event('scroll'))
    await flushPromises()
    expect(wrapper.findComponent(AccountActionMenu).props('show')).toBe(true)

    menu.get('button').element.dispatchEvent(new Event('scroll'))
    await flushPromises()
    expect(wrapper.findComponent(AccountActionMenu).props('show')).toBe(true)

    wrapper.getComponent(DataTableStub).element.dispatchEvent(new Event('scroll'))
    await flushPromises()
    expect(wrapper.findComponent(AccountActionMenu).props('show')).toBe(false)
    wrapper.unmount()
  })

  it('refreshes a stall stop when only the saved reason changes', async () => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    const marker = { group_id: 2, hits: 7, total: 20, triggered_at: '2026-12-22T04:54:47Z' }
    const row = { ...listRow, group_ids: [2], schedulable: false, manual_schedulable: false }
    listAccounts.mockResolvedValueOnce({ items: [{ ...row, extra: { team5x_stall_guard: marker } }], total: 1, page: 1, page_size: 20, pages: 1 })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('35.0% · 7 / 20')
    const next = { ...row, extra: { team5x_stall_guard: { ...marker, manual_off_at: '2026-12-22T04:55:00Z' } } }
    listWithEtag.mockResolvedValueOnce({ notModified: false, etag: 'new', data: { items: [next], total: 1, pages: 1 } })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(wrapper.text()).not.toContain('35.0% · 7 / 20')
    expect(wrapper.text()).toContain('schedulingControl.manual')
    wrapper.unmount()
  })

  it('keeps lite=1 on automatic ETag refreshes', async () => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    const wrapper = mountView()
    await flushPromises()

    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()

    expect(listWithEtag).toHaveBeenCalledWith(
      1,
      20,
      expect.objectContaining({ lite: '1' }),
      expect.objectContaining({ etag: null })
    )
    wrapper.unmount()
  })

  it('loads the full account by id before opening edit, test, and stats actions', async () => {
    const wrapper = mountView()
    await flushPromises()

    const editButton = wrapper.findAll('button').find(button => button.text().includes('common.edit'))
    expect(editButton).toBeTruthy()
    await editButton!.trigger('click')
    await flushPromises()
    expect(getById).toHaveBeenCalledWith(42)
    expect(wrapper.get('[data-test="edit-account"]').text()).toBe('compact row')

    const menu = wrapper.findComponent(AccountActionMenu)
    menu.vm.$emit('test', listRow)
    await flushPromises()
    expect(getById).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-test="test-account"]').text()).toBe('compact row')

    menu.vm.$emit('stats', listRow)
    await flushPromises()
    expect(getById).toHaveBeenCalledTimes(3)
    expect(wrapper.get('[data-test="stats-account"]').text()).toBe('compact row')
    wrapper.unmount()
  })

  it('shows the warning and patches the account after a partial Antigravity refresh', async () => {
    refreshCredentials.mockResolvedValue({
      account: { ...fullAccount, name: 'refreshed account' },
      message: 'Token refreshed, but project_id is temporarily unavailable',
      warning: 'missing_project_id_temporary'
    })
    const wrapper = mountView(false)
    await flushPromises()

    wrapper.findComponent(AccountActionMenu).vm.$emit('refresh-token', listRow)
    await flushPromises()

    expect(refreshCredentials).toHaveBeenCalledWith(42)
    expect(wrapper.get('[data-account-name]').attributes('data-account-name')).toBe('refreshed account')
    expect(showWarning).toHaveBeenCalledWith('Token refreshed, but project_id is temporarily unavailable')
    wrapper.unmount()
  })

  it('shows an error and keeps the modal closed when detail loading fails', async () => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    getById.mockRejectedValueOnce(new Error('detail failed'))
    const wrapper = mountView()
    await flushPromises()

    const editButton = wrapper.findAll('button').find(button => button.text().includes('common.edit'))
    await editButton!.trigger('click')
    await flushPromises()

    expect(showError).toHaveBeenCalledWith('detail failed')
    expect(wrapper.get('[data-test="edit-account"]').text()).toBe('')
    consoleError.mockRestore()
    wrapper.unmount()
  })
})
