import type { FingerprintMonitor } from '@/types'

export function fingerprintDefaults(): FingerprintMonitor {
  return {
    enabled: false,
    interval_minutes: 10,
    models: ['gpt-6-astra', 'gpt-6.1-sol', 'gpt-6.2-sol', 'gpt-6.2-astra', 'gpt-6.3-astra'],
    pause_on_failure: false
  }
}

export function fingerprintPayload(policy: FingerprintMonitor): FingerprintMonitor | null {
  const models = policy.models.map(m => m.trim()).filter(Boolean)
  if (!Number.isInteger(policy.interval_minutes) || policy.interval_minutes < 1 || policy.interval_minutes > 1440 ||
      models.length < 1 || models.length > 8 || new Set(models).size !== models.length ||
      models.some(m => !/^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$/.test(m))) {
    return policy.enabled ? null : fingerprintDefaults()
  }
  return { ...policy, models }
}
