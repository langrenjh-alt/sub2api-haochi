import type { TrafficBucket } from '@/api/admin/networkTraffic'
export function formatTrafficBytes(value: number | null | undefined): string {
 if (value == null || !Number.isFinite(value)) return '—'
 const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
 const index = value > 0 ? Math.min(Math.floor(Math.log(value) / Math.log(1024)), units.length - 1) : 0
 return `${(value / 1024 ** index).toLocaleString(undefined, { maximumFractionDigits: index === 0 ? 0 : 2 })} ${units[index]}`
}
export function trafficCoverage(bucket: TrafficBucket): number {
 return bucket.expected_seconds > 0 ? Math.min(100, bucket.covered_seconds / bucket.expected_seconds * 100) : 0
}
export function localDateTimeInput(date: Date): string {
 const offset = date.getTimezoneOffset() * 60000
 return new Date(date.getTime() - offset).toISOString().slice(0, 16)
}
export function trafficRange(preset: string, start: string, end: string, now = Date.now()): { start: number; end: number } | null {
 const finish = preset === 'custom' ? new Date(end).getTime() : now
 const begin = preset === 'custom' ? new Date(start).getTime() : finish - ({ '1h': 3600, '24h': 86400, '7d': 604800, '30d': 2592000 }[preset] ?? 86400) * 1000
 if (!Number.isFinite(begin) || !Number.isFinite(finish) || begin < 0 || finish <= begin || finish > now + 300000 || finish - begin > 31 * 86400000) return null
 return { start: Math.floor(begin / 1000), end: Math.floor(finish / 1000) }
}
