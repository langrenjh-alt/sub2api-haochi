import type { HappyFirstTokenSettings } from '@/api/admin/settings'

export type DelaySeconds = number | ''
interface DelayRange {
  min: DelaySeconds
  max: DelaySeconds
}

interface HappyRule extends DelayRange {
  enabled: boolean
}

export interface HappyFirstTokenForm extends HappyRule {
  early_ack: boolean
  delta_mode: boolean
  group_overrides: Array<HappyRule & {
    group_id: number
    early_ack: boolean | null
    delta_mode: boolean | null
  }>
}

function seconds(rule?: { min_delay_ms: number; max_delay_ms: number }) {
  return { min: (rule?.min_delay_ms ?? 1200) / 1000, max: (rule?.max_delay_ms ?? 2500) / 1000 }
}

export function happyFirstTokenForm(settings?: HappyFirstTokenSettings): HappyFirstTokenForm {
  return {
    ...seconds(settings),
    enabled: settings?.enabled ?? false,
    early_ack: settings?.early_ack ?? false,
    delta_mode: settings?.delta_mode ?? false,
    group_overrides: (settings?.group_overrides ?? []).map(group => ({
      ...seconds(group),
      group_id: group.group_id,
      enabled: group.enabled,
      early_ack: group.early_ack ?? null,
      delta_mode: group.delta_mode ?? null
    }))
  }
}

function validDelay(value: DelaySeconds): value is number {
  return value !== '' && value >= 0 && value <= 60 && Math.round(value * 1000) / 1000 === value
}

export function delayError({ min, max }: DelayRange) {
  if (!validDelay(min) || !validDelay(max)) return 'invalidDelay'
  return min > max ? 'invalidOrder' : null
}

export function happyFirstTokenPayload(form: HappyFirstTokenForm): HappyFirstTokenSettings | null {
  if ([form, ...form.group_overrides].some(delayError)) return null
  function milliseconds({ enabled, min, max }: HappyRule) {
    return { enabled, min_delay_ms: Math.round(Number(min) * 1000), max_delay_ms: Math.round(Number(max) * 1000) }
  }
  return {
    ...milliseconds(form),
    early_ack: form.early_ack,
    delta_mode: form.delta_mode,
    group_overrides: form.group_overrides.map(group => ({
      ...milliseconds(group),
      group_id: group.group_id,
      early_ack: group.early_ack,
      delta_mode: group.delta_mode
    }))
  }
}
