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
