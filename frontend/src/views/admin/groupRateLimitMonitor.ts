import type { RateLimitMonitor } from '@/types'
export function rateLimitMonitorDefaults(): RateLimitMonitor {
 return { enabled: false, window_minutes: 10, threshold: 3, pause_minutes: 10 }
}
export function rateLimitMonitorPayload(p: RateLimitMonitor): RateLimitMonitor | null {
 if (!Number.isInteger(p.window_minutes) || p.window_minutes < 1 || p.window_minutes > 10080 ||
     !Number.isInteger(p.threshold) || p.threshold < 1 || p.threshold > 10000 ||
     !Number.isInteger(p.pause_minutes) || p.pause_minutes < -1 || p.pause_minutes > 525600) {
  return p.enabled ? null : rateLimitMonitorDefaults()
 }
 return { ...p }
}
