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

  it('drops the answer for a key that is no longer current', async () => {
    const first = deferred<string>()
    const second = deferred<string>()
    const send = vi
      .fn()
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise)
    const { result, rerender } = renderHook(
      ({ key }) => useLinkLandingRequest(key, send),
      { initialProps: { key: 'old' } }
    )

    rerender({ key: 'new' })
    expect(send).toHaveBeenLastCalledWith('new')
    await act(async () => {
      first.resolve('old answer')
    })
    expect(result.current.status).toBe('pending')

    await act(async () => {
      second.resolve('new answer')
    })
    expect(result.current).toMatchObject({ status: 'success', data: 'new answer' })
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
      result.current.retry()
    })
    expect(result.current.status).toBe('pending')

    await waitFor(() => {
      expect(result.current).toMatchObject({ status: 'success', data: 'signed-in' })
    })
    expect(send).toHaveBeenCalledTimes(2)
    expect(send).toHaveBeenNthCalledWith(2, 'token')
  })
})
