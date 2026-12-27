export {
  AuthError,
  AuthErrorCode,
  isAuthError,
  isDefinitiveUnauthenticated,
  isReauthRequired,
  isAccountRecoverable,
  isAccountInactive,
  isPasswordAlreadySet,
  isServerSideFailure,
  getAuthErrorMessage,
  REAUTH_REQUIRED_MESSAGE,
  PASSWORD_ALREADY_SET_MESSAGE,
  type AuthErrorCodeType,
} from './authErrors'

export {
  ShowError,
  ShowErrorCode,
  isShowError,
  getShowErrorMessage,
  type ShowErrorCodeType,
} from './showErrors'

export {
  ApiError,
  isApiError,
  getErrorStatus,
  getRetryAfterSeconds,
  type RequestError,
} from './apiError'

export { isAbortError, isNotAllowedError, isTimeoutError } from './abortErrors'
