import { afterEach, describe, expect, it, vi } from 'vitest'
import { sanitizeReturnTo } from '@/app/auth/auth-redirect-utils'
import {
  asksToReopenDeleteAccount,
  DELETE_ACCOUNT_RETURN_HREF,
  DELETE_ACCOUNT_RETURN_KEY,
  forgetDeleteAccountReturn,
  rememberDeleteAccountReturn,
  takeDeleteAccountReturn,
} from './delete-account-return'

const asks = (search: string) =>
  asksToReopenDeleteAccount(new URLSearchParams(search))

afterEach(() => window.history.replaceState(null, '', '/'))

describe('the address that reopens the delete dialog', () => {
  it('survives the auth page and asks for the dialog', () => {
    expect(sanitizeReturnTo(DELETE_ACCOUNT_RETURN_HREF)).toBe(
      DELETE_ACCOUNT_RETURN_HREF
    )
    expect(asks(DELETE_ACCOUNT_RETURN_HREF.split('?')[1])).toBe(true)
  })

  it('is asked for by nothing else', () => {
    expect(asks('tab=settings')).toBe(false)
    expect(asks('reopen=')).toBe(false)
    expect(asks('reopen=delete-account-now')).toBe(false)
  })

  it('is forgotten without touching the rest of the address', () => {
    window.history.replaceState(null, '', `${DELETE_ACCOUNT_RETURN_HREF}#api`)

    forgetDeleteAccountReturn()

    expect(window.location.pathname + window.location.search).toBe(
      '/profile?tab=settings'
    )
    expect(window.location.hash).toBe('#api')
  })
})

describe('the record of who left to sign in again', () => {
  afterEach(() => {
    vi.useRealTimers()
    window.sessionStorage.clear()
  })

  it('names the account once', () => {
    expect(takeDeleteAccountReturn()).toBeNull()

    rememberDeleteAccountReturn(7)
    expect(takeDeleteAccountReturn()).toBe(7)
    expect(takeDeleteAccountReturn()).toBeNull()
  })

  it('lapses after ten minutes', () => {
    vi.useFakeTimers()
    rememberDeleteAccountReturn(7)
    vi.advanceTimersByTime(10 * 60 * 1000 - 1)
    expect(takeDeleteAccountReturn()).toBe(7)

    rememberDeleteAccountReturn(7)
    vi.advanceTimersByTime(10 * 60 * 1000)
    expect(takeDeleteAccountReturn()).toBeNull()
  })

  it.each(['not json', 'null', '{}', '{"accountId":"7","expires":9e15}'])(
    'reads %s as no record',
    stored => {
      window.sessionStorage.setItem(DELETE_ACCOUNT_RETURN_KEY, stored)
      expect(takeDeleteAccountReturn()).toBeNull()
    }
  )
})
