import {describe,it,expect} from 'vitest'
import {usageLifecycleLabel,usageLifecycleHint} from '../usageLifecycle'
describe('usage lifecycle',()=>{it('never fabricates numeric usage or removes requests',()=>{
 expect(usageLifecycleLabel({input_tokens:0,output_tokens:0})).toBe('未报告有效用量')
 expect(usageLifecycleLabel({input_tokens:10,output_tokens:0})).toBe('')
 expect(usageLifecycleLabel({cache_read_tokens:100})).toBe('')
 expect(usageLifecycleLabel({image_count:1})).toBe('')
 const r={usage_settlement:{status:'settled' as const,round_id:'round_test',part:1,duration_ms:100,summary_request_id:'client:final'}}
 expect(usageLifecycleLabel(r)).toBe('已计入本轮汇总');expect(usageLifecycleHint(r)).toContain('client:final')
 expect(usageLifecycleLabel({...r,usage_settlement:{...r.usage_settlement,status:'unknown'}})).toBe('用量未知')
})})
