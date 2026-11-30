import type { IPRotation } from '@/types'

export function ipRotationDefaults(): IPRotation {
  return { enabled: false, interval_minutes: 30, strategy: 'random' }
}

export function ipRotationPayload(policy: IPRotation): IPRotation | null {
  if (!Number.isInteger(policy.interval_minutes) || policy.interval_minutes < 1 || policy.interval_minutes > 10080 ||
      !['random', 'least_used'].includes(policy.strategy)) return null
  return { ...policy }
}
