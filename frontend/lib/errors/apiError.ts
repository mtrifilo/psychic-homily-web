import type { AuthError } from './authErrors'

interface ApiErrorOptions {
  status: number
  statusText?: string
  requestId?: string
  errorCode?: string
  details?: unknown
  retryAfter?: number
}

/**
 * The server answered, and the answer was not usable: a non-OK status other
 * than 401 and 403 (those are {@link AuthError}), or a 2xx whose body is not
 * JSON. Thrown by `apiRequest` only for a response that arrived, so `status`
 * is always present. A request that got no answer is never one of these.
 */
export class ApiError extends Error {
  readonly status: number
  readonly statusText?: string
  readonly requestId?: string
  readonly errorCode?: string
  readonly details?: unknown
  /**
   * Seconds until the client may retry. Populated from the `Retry-After`
   * response header per RFC 7231 §7.1.3 (currently only an integer-second
   * Retry-After is parsed; HTTP-date variants are ignored), so the value is
   * always a whole number. Read it through {@link getRetryAfterSeconds}.
   */
  readonly retryAfter?: number

  constructor(message: string, options: ApiErrorOptions) {
    super(message)
    this.name = 'ApiError'
    this.status = options.status
    this.statusText = options.statusText
    this.requestId = options.requestId
    this.errorCode = options.errorCode
    this.details = options.details
    this.retryAfter = options.retryAfter
  }
}

/**
 * What a query or mutation can fail with, registered as TanStack Query's
 * default error type in `lib/queryClient.ts`.
 *
 * `Error` is a member because `apiRequest` rethrows a network failure or an
 * abort as it is, and hooks throw errors of their own. It keeps `status` and
 * the other response fields unreadable until a guard has narrowed the value.
 */
export type RequestError = ApiError | AuthError | Error

/**
 * Whether a thrown value is an {@link ApiError}. False for a 401 or 403, which
 * is an {@link AuthError}: ask {@link getErrorStatus} when only the status
 * matters.
 */
export function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError
}

/**
 * The HTTP status a failure carries, whichever error class carries it, or
 * undefined when it carries none (a network failure, an abort, a bug).
 */
export function getErrorStatus(error: unknown): number | undefined {
  if (typeof error !== 'object' || error === null) return undefined
  if (!('status' in error)) return undefined
  return typeof error.status === 'number' ? error.status : undefined
}

/**
 * The wait a rate-limited response named, in seconds, or undefined when the
 * failure named no usable one. Only an {@link ApiError} carries a wait, so an
 * object merely shaped like a 429 has none.
 */
export function getRetryAfterSeconds(error: unknown): number | undefined {
  if (!isApiError(error)) return undefined
  const seconds = error.retryAfter
  if (seconds === undefined || !Number.isFinite(seconds) || seconds <= 0) {
    return undefined
  }
  return seconds
}
