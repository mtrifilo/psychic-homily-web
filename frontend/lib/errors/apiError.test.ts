import type { DefaultError } from '@tanstack/react-query'
import { describe, expect, expectTypeOf, it } from 'vitest'
import { NO_ANSWER_FAILURES } from '@/test/requestFailures'
import {
  ApiError,
  AuthError,
  AuthErrorCode,
  getErrorStatus,
  getRetryAfterSeconds,
  isApiError,
  type RequestError,
} from './index'

describe('isApiError', () => {
  it('accepts an ApiError', () => {
    expect(isApiError(new ApiError('down', { status: 503 }))).toBe(true)
  })

  it.each([
    ...NO_ANSWER_FAILURES,
    ['an AuthError', new AuthError('no', AuthErrorCode.UNAUTHORIZED, { status: 401 })],
    ['an object shaped like one', { name: 'ApiError', status: 503 }],
    ['nothing', undefined],
  ])('rejects %s', (_label, error) => {
    expect(isApiError(error)).toBe(false)
  })
})

describe('getErrorStatus', () => {
  it('reads the status of either class a refused request throws', () => {
    expect(getErrorStatus(new ApiError('gone', { status: 404 }))).toBe(404)
    expect(
      getErrorStatus(new AuthError('no', AuthErrorCode.UNAUTHORIZED, { status: 403 }))
    ).toBe(403)
  })

  it.each([
    ...NO_ANSWER_FAILURES,
    ['a status that is not a number', { status: '404' }],
    ['a string', '404'],
    ['null', null],
    ['undefined', undefined],
  ])('is undefined for %s', (_label, error) => {
    expect(getErrorStatus(error)).toBeUndefined()
  })
})

describe('getRetryAfterSeconds', () => {
  it('reads the wait a 429 named', () => {
    const error = new ApiError('slow down', { status: 429, retryAfter: 42 })
    expect(getRetryAfterSeconds(error)).toBe(42)
  })

  it.each([undefined, 0, -1, NaN, Infinity])('is undefined for a wait of %s', retryAfter => {
    const error = new ApiError('slow down', { status: 429, retryAfter })
    expect(getRetryAfterSeconds(error)).toBeUndefined()
  })

  it.each(NO_ANSWER_FAILURES)('is undefined for %s', (_label, error) => {
    expect(getRetryAfterSeconds(error)).toBeUndefined()
  })
})

// Checked by tsc, not at run time.
describe('the registered default error', () => {
  it('does not offer response fields before a guard has narrowed it', () => {
    expectTypeOf<DefaultError>().toEqualTypeOf<RequestError>()
    expectTypeOf<DefaultError>().not.toHaveProperty('status')
    expectTypeOf<Extract<DefaultError, ApiError>['status']>().toEqualTypeOf<number>()
  })
})
