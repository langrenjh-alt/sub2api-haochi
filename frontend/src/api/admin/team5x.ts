import { apiClient } from '../client'

export interface Team5xSnapshot {
  generated_at: number
  group_id: number
  total_accounts: number
  ready_accounts: number
  slots_total: number
  slots_used: number
  slots_free: number
  sampled_accounts: number
  remaining_seats: number
  burn_per_hour: number | null
  window_seconds: number
  eta_seconds: number | null
  exhaust_at: number | null
  replenish_at: number | null
  alert_minutes: number
  status: 'ok' | 'low' | 'empty' | 'warming' | 'incomplete' | 'idle' | 'stale'
  push_enabled: boolean
  last_alert_at: number | null
}

export async function getTeam5xSnapshot(signal: AbortSignal): Promise<Team5xSnapshot> {
  const { data } = await apiClient.get<Team5xSnapshot>('/admin/team5x', { signal, timeout: 10000 })
  return data
}

export interface Team5x429Guard {
  enabled: boolean
  burst_enabled: boolean
  burst_seconds: number
  burst_min_429: number
  burst_percent: number
  sustained_enabled: boolean
  sustained_seconds: number
  sustained_min_requests: number
  sustained_percent: number
  recent_seconds: number
  new_account_grace_enabled?: boolean
  pause_minutes: number
  revision: number
}

const guardPath = '/admin/team5x/429-guard'

export async function getTeam5x429Guard(signal: AbortSignal): Promise<Team5x429Guard> {
  const { data } = await apiClient.get<Team5x429Guard>(guardPath, { signal, timeout: 10000 })
  return data
}

export async function updateTeam5x429Guard(guard: Team5x429Guard, signal: AbortSignal): Promise<Team5x429Guard> {
  const { data } = await apiClient.put<Team5x429Guard>(guardPath, guard, { signal, timeout: 10000 })
  return data
}

export interface Team5xStallGuard {
  enabled: boolean
  threshold: number
  min_samples: number
  consecutive: number
  action: 'pause' | 'deprioritize'
  priority: number
  concurrency: number
}

const stallGuardPath = '/admin/team5x/stall-guard'
export const stallGuardLimits = {
  threshold: 100, min_samples: 100000, consecutive: 20, priority: 999, concurrency: 1000
} as const
const stallGuardFields = Object.keys(stallGuardLimits) as (keyof typeof stallGuardLimits)[]

export function invalidStallGuardField(guard: Team5xStallGuard) {
  return stallGuardFields.find(field =>
    !Number.isInteger(guard[field]) || guard[field] < 1 || guard[field] > stallGuardLimits[field]
  )
}

function readStallGuard(data: Team5xStallGuard): Team5xStallGuard {
  if (typeof data?.enabled !== 'boolean' || !['pause', 'deprioritize'].includes(data.action) || invalidStallGuardField(data)) {
    throw new Error('Invalid Team 5x stall guard settings')
  }
  const { enabled, threshold, min_samples, consecutive, action, priority, concurrency } = data
  return { enabled, threshold, min_samples, consecutive, action, priority, concurrency }
}

export async function getTeam5xStallGuard(signal: AbortSignal): Promise<Team5xStallGuard> {
  const { data } = await apiClient.get<Team5xStallGuard>(stallGuardPath, { signal, timeout: 10000 })
  return readStallGuard(data)
}

export async function updateTeam5xStallGuard(guard: Team5xStallGuard, signal: AbortSignal): Promise<Team5xStallGuard> {
  const { data } = await apiClient.put<Team5xStallGuard>(stallGuardPath, guard, { signal, timeout: 10000 })
  return readStallGuard(data)
}

export async function restoreTeam5xStallGuard(accountId: number): Promise<boolean> {
  const { data } = await apiClient.post<{ restored: boolean }>(`${stallGuardPath}/${accountId}/restore`)
  if (typeof data?.restored !== 'boolean') throw new Error('Invalid Team 5x restore result')
  return data.restored
}
