import { describe, it, expect, vi } from 'vitest'
import { act, renderHook, waitFor } from '@testing-library/react'
import { useLinkLandingRequest } from './useLinkLandingRequest'

function deferred<T>() {
  let resolve: (value: T) => void = () => {}
  const promise = new Promise<T>(res => {
    resolve = res
  })
  return { promise, resolve }
}

describe('useLinkLandingRequest', () => {
  it('sends nothing for a missing or empty key', () => {
    const send = vi.fn()
    const { result, rerender } = renderHook(
      ({ key }: { key: string | null }) => useLinkLandingRequest(key, send),
      { initialProps: { key: null as string | null } }
    )
    rerender({ key: '' })

    expect(send).not.toHaveBeenCalled()
    expect(result.current.status).toBe('pending')
  })

  it('sends once under StrictMode and reports the answer', async () => {
    const send = vi.fn().mockResolvedValue('signed-in')
    const { result } = renderHook(() => useLinkLandingRequest('token', send), {
      reactStrictMode: true,
    })

    await waitFor(() => {
      expect(result.current).toMatchObject({ status: 'success', data: 'signed-in' })
    })
    expect(send).toHaveBeenCalledTimes(1)
    expect(send).toHaveBeenCalledWith('token')
  })

  it.each([
    ['the old answer first', ['old', 'new']],
    ['the new answer first', ['new', 'old']],
  ] as const)('drops the answer for a key that is no longer current (%s)', async (_name, order) => {
    const answers = { old: deferred<string>(), new: deferred<string>() }
    const send = vi
      .fn()
      .mockReturnValueOnce(answers.old.promise)
      .mockReturnValueOnce(answers.new.promise)
    const { result, rerender } = renderHook(
      ({ key }) => useLinkLandingRequest(key, send),
      { initialProps: { key: 'old' } }
    )

    rerender({ key: 'new' })
    expect(send).toHaveBeenLastCalledWith('new')
    for (const which of order) {
      await act(async () => {
        answers[which].resolve(`${which} answer`)
      })
    }

    expect(result.current).toMatchObject({ status: 'success', data: 'new answer' })
  })

  it('offers retry only after a failure', async () => {
    const answer = deferred<string>()
    const { result } = renderHook(() =>
      useLinkLandingRequest('token', () => answer.promise)
    )
    expect(result.current).not.toHaveProperty('retry')

    await act(async () => {
      answer.resolve('signed-in')
    })
    expect(result.current).toMatchObject({ status: 'success' })
    expect(result.current).not.toHaveProperty('retry')
  })

  it('sends the same key again on retry and reports the new answer', async () => {
    const send = vi
      .fn()
      .mockRejectedValueOnce(new Error('503'))
      .mockResolvedValueOnce('signed-in')
    const { result } = renderHook(() => useLinkLandingRequest('token', send))

    await waitFor(() => {
      expect(result.current.status).toBe('error')
    })

    act(() => {
      const failed = result.current
      if (failed.status === 'error') {
        failed.retry()
      }
    })
    expect(result.current.status).toBe('pending')

    await waitFor(() => {
      expect(result.current).toMatchObject({ status: 'success', data: 'signed-in' })
    })
    expect(send).toHaveBeenCalledTimes(2)
    expect(send).toHaveBeenNthCalledWith(2, 'token')
  })
})
