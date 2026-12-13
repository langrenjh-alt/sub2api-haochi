import type { UsageLog } from '@/types'
export const usageLifecycleLabel = (r: Partial<UsageLog> & {video_count?: number}): string => {
 const state = r.usage_settlement?.status
 if (state === 'settled') return '已计入本轮汇总'
 if (state === 'pending') return '待结算'
 if (state === 'unknown') return '用量未知'
 if (![r.input_tokens,r.output_tokens,r.cache_read_tokens,r.cache_creation_tokens,r.image_count,r.image_output_tokens,r.image_input_tokens,r.video_count].some(v => (v ?? 0) > 0)) return '未报告有效用量'
 return ''
}
export const usageLifecycleHint = (r: Partial<UsageLog> & {video_count?: number}): string => r.usage_settlement?.summary_request_id
 ? `已包含在汇总记录 ${r.usage_settlement.summary_request_id}，本条不重复计费`
 : r.usage_settlement?.reason ? `用量来源未完成：${r.usage_settlement.reason}`
 : '请求记录保留；尚未报告用量不等于实际消耗为零'
