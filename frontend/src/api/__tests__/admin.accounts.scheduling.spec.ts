import { describe, expect, it, vi } from 'vitest'
import { setSchedulable } from '@/api/admin/accounts'

const { post } = vi.hoisted(() => ({ post: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { post } }))

describe('account scheduling API', () => {
  it('opts in to clearing monitor pauses only for an explicit manual resume', async () => {
    post.mockResolvedValue({ data: { id: 42, schedulable: false } })
    const path = '/admin/accounts/42/schedulable'
    await setSchedulable(42, true)
    expect(post).toHaveBeenLastCalledWith(path, { schedulable: true })
    await setSchedulable(42, false, { manualResume: true })
    expect(post).toHaveBeenLastCalledWith(path, { schedulable: false })
    const result = await setSchedulable(42, true, { manualResume: true })
    expect(post).toHaveBeenLastCalledWith(path, { schedulable: true, manual_resume: true })
    expect(result.schedulable).toBe(false)
  })
})
