import { apiClient } from '../client'
export type TrafficDirection = 'both' | 'rx' | 'tx'
export type TrafficGranularity = '5m' | 'hour' | 'day'
export interface TrafficBucket {
 start: number; end: number; rx_bytes: number | null; tx_bytes: number | null
 covered_seconds: number; expected_seconds: number
 state: 'complete' | 'partial' | 'missing'; current: boolean
}
export interface NetworkTraffic {
 start: number; end: number; generated_at: number; granularity: TrafficGranularity
 direction: TrafficDirection; bucket_timezone: string; buckets: TrafficBucket[]
 summary: TrafficBucket; unavailable_days: string[]
}
export interface TrafficQuery { start: number; end: number; granularity: TrafficGranularity; direction: TrafficDirection }
export async function getNetworkTraffic(params: TrafficQuery): Promise<NetworkTraffic> {
 const { data } = await apiClient.get<NetworkTraffic>('/admin/network-traffic', { params })
 return data
}
