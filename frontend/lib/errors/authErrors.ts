/**
 * Auth Error Types
 *
 * Typed error classes for authentication-related errors.
 * These match the error codes returned by the backend.
 */

import { getErrorStatus } from './apiError'
import { USER_EXISTS_MESSAGE, VALIDATION_FAILED_MESSAGE } from './authRefusalCopy'

/**
 * Auth error codes (must match backend/internal/errors/auth.go)
 */
export const AuthErrorCode = {
  INVALID_CREDENTIALS: 'INVALID_CREDENTIALS',
  USER_NOT_FOUND: 'USER_NOT_FOUND',
  TOKEN_EXPIRED: 'TOKEN_EXPIRED',
  TOKEN_INVALID: 'TOKEN_INVALID',
  TOKEN_MISSING: 'TOKEN_MISSING',
  SERVICE_UNAVAILABLE: 'SERVICE_UNAVAILABLE',
  USER_EXISTS: 'USER_EXISTS',
  VALIDATION_FAILED: 'VALIDATION_FAILED',
  UNAUTHORIZED: 'UNAUTHORIZED',
  UNKNOWN: 'UNKNOWN',
  /**
   * A credential mint (API token, CLI token, passkey, password), or deleting an
   * account that has no password, refused because the session did not
   * authenticate recently enough. The session is still
   * valid and the caller is still the owner, so the remedy is a fresh sign-in,
   * never a sign-out or a permission message.
   */
  REAUTH_REQUIRED: 'REAUTH_REQUIRED',
  /**
   * An OAuth sign-in that would create an account arrived without Terms of
   * Service and Privacy Policy consent, or with no recorded consent at all.
   * A missing age confirmation is a separate backend code.
   */
  TERMS_ACCEPTANCE_REQUIRED: 'TERMS_ACCEPTANCE_REQUIRED',
  /**
   * An account creation refused for its age: a date of birth under the
   * minimum age, or a browser already refused for one (a day-long marker),
   * on any sign-up path. Password registration and passkey signup/begin also
   * answer it for a request with no date of birth, which only a client that
   * predates the date-of-birth field sends.
   */
  AGE_CONFIRMATION_REQUIRED: 'AGE_CONFIRMATION_REQUIRED',
  /**
   * The sign-up step's pending sign-up is expired, already used, or not this
   * browser's. The step says the same thing for all three.
   */
  OAUTH_SIGNUP_EXPIRED: 'OAUTH_SIGNUP_EXPIRED',
  /**
   * Not a refusal: the Google sign-in's verified address belongs to an
   * account, and the identity waits as a pending link until the person proves
   * that account by its password or its mailbox. The auth page opens the Sign
   * in tab's collision state for it.
   */
  OAUTH_LINK_PENDING: 'OAUTH_LINK_PENDING',
  /**
   * The pending link is expired, already used, or not this browser's. The
   * collision state says the same thing for all three.
   */
  OAUTH_LINK_PENDING_EXPIRED: 'OAUTH_LINK_PENDING_EXPIRED',
  /**
   * A provider sign-in refused because the address belongs to an account the
   * identity is not attached to, where no proof of that account is offered.
   */
  OAUTH_LINK_REFUSED: 'OAUTH_LINK_REFUSED',
  /**
   * Not a refusal: the person declined at Google's consent screen. Only
   * Google's decline carries it, so the auth page's line for it names Google.
   */
  OAUTH_CANCELLED: 'OAUTH_CANCELLED',
  /**
   * An OAuth start or callback refused by its per-IP rate limit, which counts
   * over one minute.
   */
  RATE_LIMITED: 'RATE_LIMITED',
  /** The provider identity is already attached to another account. */
  OAUTH_IDENTITY_IN_USE: 'OAUTH_IDENTITY_IN_USE',
  /** The account already holds a different identity from the provider. */
  OAUTH_PROVIDER_ALREADY_LINKED: 'OAUTH_PROVIDER_ALREADY_LINKED',
  /** The account exists but may no longer sign in (deactivated or deleted). */
  ACCOUNT_INACTIVE: 'ACCOUNT_INACTIVE',
  /**
   * A sign-in refused because the account was deleted and is still inside its
   * recovery window. The remedy is account recovery, never support.
   */
  ACCOUNT_RECOVERABLE: 'ACCOUNT_RECOVERABLE',
  /**
   * Setting a first password found the account already holding one, set from
   * another tab or device. Changing it goes through Change password.
   */
  PASSWORD_ALREADY_SET: 'PASSWORD_ALREADY_SET',
  /**
   * An emailed link that no longer works: expired, already used, or minted
   * before the account changed. The remedy is a new link.
   */
  INVALID_TOKEN: 'INVALID_TOKEN',
} as const

export type AuthErrorCodeType =
  (typeof AuthErrorCode)[keyof typeof AuthErrorCode]

/**
 * Options for creating an AuthError
 */
interface AuthErrorOptions {
  requestId?: string
  status?: number
  cause?: Error
}

/**
 * AuthError class for authentication-related errors
 *
 * Provides typed error handling with error codes, request IDs,
 * and helper methods for checking error types.
 */
export class AuthError extends Error {
  /** Error code for programmatic handling */
  readonly code: AuthErrorCodeType

  /** Request ID for debugging and correlation with backend logs */
  readonly requestId?: string

  /** HTTP status code */
  readonly status?: number

  /** Original error that caused this error */
  readonly cause?: Error

  constructor(
    message: string,
    code: AuthErrorCodeType,
    options?: AuthErrorOptions
  ) {
    super(message)
    this.name = 'AuthError'
    this.code = code
    this.requestId = options?.requestId
    this.status = options?.status
    this.cause = options?.cause

    // Maintain proper stack trace in V8 engines
    if (Error.captureStackTrace) {
      Error.captureStackTrace(this, AuthError)
    }
  }

  /**
   * Check if this is a token expiration error
   */
  get isExpired(): boolean {
    return this.code === AuthErrorCode.TOKEN_EXPIRED
  }

  /**
   * Check if this is an invalid credentials error
   */
  get isInvalidCredentials(): boolean {
    return this.code === AuthErrorCode.INVALID_CREDENTIALS
  }

  /**
   * Check if this is a token missing error
   */
  get isTokenMissing(): boolean {
    return this.code === AuthErrorCode.TOKEN_MISSING
  }

  /**
   * Check if this is a service unavailable error
   */
  get isServiceUnavailable(): boolean {
    return this.code === AuthErrorCode.SERVICE_UNAVAILABLE
  }

  /**
   * Check if this is a user exists error
   */
  get isUserExists(): boolean {
    return this.code === AuthErrorCode.USER_EXISTS
  }

  /**
   * Check if the user should be redirected to login
   */
  get shouldRedirectToLogin(): boolean {
    return (
      this.isExpired ||
      this.isTokenMissing ||
      this.code === AuthErrorCode.TOKEN_INVALID
    )
  }

  /**
   * Create an AuthError from an API response
   */
  static fromResponse(response: {
    message?: string
    error_code?: string
    request_id?: string
    status?: number
  }): AuthError {
    const code = (response.error_code as AuthErrorCodeType) || 'UNKNOWN'
    const message = response.message || 'An authentication error occurred'

    return new AuthError(message, code, {
      requestId: response.request_id,
      status: response.status,
    })
  }

  /**
   * Create an AuthError from an unknown error
   */
  static fromUnknown(error: unknown, requestId?: string): AuthError {
    if (error instanceof AuthError) {
      return error
    }

    if (error instanceof Error) {
      // Check if it's an API error with additional properties
      const apiError = error as Error & {
        status?: number
        details?: { error_code?: string; request_id?: string }
      }

      const code =
        (apiError.details?.error_code as AuthErrorCodeType) ||
        AuthErrorCode.UNKNOWN
      const errorRequestId = apiError.details?.request_id || requestId

      return new AuthError(error.message, code, {
        requestId: errorRequestId,
        status: apiError.status,
        cause: error,
      })
    }

    return new AuthError(String(error), AuthErrorCode.UNKNOWN, {
      requestId,
    })
  }
}

/**
 * Type guard to check if an error is an AuthError
 */
export function isAuthError(error: unknown): error is AuthError {
  return error instanceof AuthError
}

/**
 * Copy for the re-authentication refusal, in one place because every surface
 * whose credential operation is gated on a recent sign-in renders it: the
 * API-token dialog, the CLI-token card, the passkey card, the set-password
 * card, and the delete-account dialog.
 *
 * It names the remedy rather than the rule, names no particular operation so
 * that Set password and Add a passkey read as truly as Create token, and it is
 * authored here rather than taken from the response so the words are the
 * frontend's own.
 */
export const REAUTH_REQUIRED_MESSAGE =
  'For security, sign in again before making this change.'

/**
 * Copy for the already-set refusal on the Settings password card, keyed on the
 * code rather than taken from the response so the words are the frontend's
 * own. The backend's message for the code says the same thing.
 */
export const PASSWORD_ALREADY_SET_MESSAGE =
  'This account already has a password. Reload the page to change it.'

/** Did setting a first password find one already set? */
export function isPasswordAlreadySet(error: unknown): boolean {
  return isAuthError(error) && error.code === AuthErrorCode.PASSWORD_ALREADY_SET
}

/**
 * Does this failure mean the account is fine but the sign-in is too old?
 */
export function isReauthRequired(error: unknown): boolean {
  return isAuthError(error) && error.code === AuthErrorCode.REAUTH_REQUIRED
}

/**
 * Was this sign-in refused because the account was deleted and can still be
 * recovered?
 */
export function isAccountRecoverable(error: unknown): boolean {
  return isAuthError(error) && error.code === AuthErrorCode.ACCOUNT_RECOVERABLE
}

/**
 * Was this sign-in refused because the account may no longer sign in?
 */
export function isAccountInactive(error: unknown): boolean {
  return isAuthError(error) && error.code === AuthErrorCode.ACCOUNT_INACTIVE
}

/**
 * Did an emailed link's request fail on the server or in transit, rather than
 * being refused? The link pages' hooks raise a body-encoded refusal (an
 * expired or used link, a closed account) with a sub-500 status, a 5xx comes
 * back with its status, and a network failure carries none. A new link cannot
 * fix the last two, so a page offers a retry of the same link for them.
 */
export function isServerSideFailure(error: unknown): boolean {
  const status = getErrorStatus(error)
  return status === undefined || status >= 500
}

/**
 * Get a user-friendly message for an error code
 */
export function getAuthErrorMessage(code: AuthErrorCodeType): string {
  switch (code) {
    case AuthErrorCode.INVALID_CREDENTIALS:
      return 'Invalid email or password'
    case AuthErrorCode.TOKEN_EXPIRED:
      return 'Your session has expired. Please log in again.'
    case AuthErrorCode.TOKEN_INVALID:
      return 'Invalid authentication token'
    case AuthErrorCode.TOKEN_MISSING:
      return 'Authentication required'
    case AuthErrorCode.SERVICE_UNAVAILABLE:
      return 'Service temporarily unavailable. Please try again.'
    case AuthErrorCode.USER_EXISTS:
      return USER_EXISTS_MESSAGE
    case AuthErrorCode.VALIDATION_FAILED:
      return VALIDATION_FAILED_MESSAGE
    case AuthErrorCode.UNAUTHORIZED:
      return 'You are not authorized to perform this action'
    case AuthErrorCode.REAUTH_REQUIRED:
      return REAUTH_REQUIRED_MESSAGE
    default:
      return 'An error occurred'
  }
}

/**
 * Is this failure the backend ANSWERING "there is no valid session", as opposed
 * to failing to answer at all?
 *
 * One definition, deliberately, because three had already grown and they
 * disagreed. The SSR profile prefetch classified on raw HTTP status, the auth
 * context classified on `AuthError` code, and `useProfile`'s retry policy
 * classified on code plus 403, so the same bodyless 401 could be read as
 * "definitely logged out" in one place and "keep retrying" in another. That
 * matters more than it sounds: a failure read as an ANSWER settles a viewer's
 * auth state, and settling it wrongly is what lets a gate act on a viewer it
 * has misidentified.
 *
 * Status is the primary signal and the code is the fallback, not the reverse.
 * `apiRequest` builds `code = errorBody.error_code || UNAUTHORIZED`, and
 * `shouldRedirectToLogin` recognizes only the three token codes, so a 401 from
 * an edge proxy, an HTML error page, or a future handler would otherwise read
 * as indefinite and strand a genuinely anonymous viewer as "unknown" forever.
 *
 * Takes the raw parts rather than an `AuthError` so the server-side prefetch,
 * which has a `Response` and a parsed body but no `AuthError`, can call the
 * same function instead of keeping its own copy.
 */
export function isDefinitiveUnauthenticated(
  status: number | undefined,
  code: string | undefined
): boolean {
  // 401 only. 403 is deliberately NOT here: it means authenticated but
  // forbidden, which is a different answer, and this backend never emits it on
  // /auth/profile (that route's JWT middleware writes 401 exclusively). A 403
  // reaching this function therefore comes from infrastructure (an edge rule,
  // a WAF, a platform protection page), and reading it as "no session" would
  // settle a signed-in viewer to anonymous on a proxy misconfiguration. Where
  // a 403 should stop a RETRY, the caller tests that separately: whether to
  // retry and who the viewer is are different questions.
  if (status === 401) return true

  // Any other status is not an answer about identity, whatever the body says.
  // `apiRequest` copies an unrecognized error body wholesale into `details`, so
  // a 403 / 404 / 429 forwarded by a proxy or WAF can arrive carrying a token
  // code; promoting those would settle a signed-in viewer as anonymous on an
  // infrastructure fault.
  if (status !== undefined) return false

  // No status to go on (a raw error object, or a thrown value from a layer that
  // does not attach one): the token codes are the only remaining evidence, and
  // this backend emits them only alongside a 401.
  return (
    code === AuthErrorCode.TOKEN_EXPIRED ||
    code === AuthErrorCode.TOKEN_MISSING ||
    code === AuthErrorCode.TOKEN_INVALID
  )
}

export default AuthError
