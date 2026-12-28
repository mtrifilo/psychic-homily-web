import { afterEach, describe, expect, it } from 'vitest'
import { sanitizeReturnTo } from '@/app/auth/auth-redirect-utils'
import {
  asksToReopenDeleteAccount,
  DELETE_ACCOUNT_RETURN_HREF,
  forgetDeleteAccountReturn,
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
