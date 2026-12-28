import { getErrorStatus, getRetryAfterSeconds } from '@/lib/errors'

/**
 * The sentence every password-confirming surface opens its throttle line with.
 *
 * It is one exported value rather than a per-surface string because one budget
 * meters the password-confirming surfaces: a person can be refused on one by
 * traffic they sent to another, so a sentence naming the surface it appears on
 * would name the wrong cause. Set a password meters on a counter of its own
 * and uses the same sentence, which names no surface. A complete sentence, terminal
 * punctuation included and no trailing space, since the formatter appends a
 * second sentence after it.
 */
export const PASSWORD_CONFIRM_THROTTLED_SENTENCE = 'Too many password attempts.'

/**
 * Copy for one password-confirming surface: the line shown when a failure
 * carries no message of its own.
 */
interface PasswordConfirmErrorCopy {
  fallback: string
  /** Replaces the throttle sentence for a request that carries no password. */
  throttled?: string
}

/**
 * Turn a failed password-confirming request into one line a person can act on.
 *
 * The 429 branch is the one this exists for: the raw limiter body reads as a
 * server complaint rather than as "slow down, your password is fine".
 *
 * The seconds branch is the usual one. The headerless branch covers a 429 that
 * arrives without a usable `Retry-After`.
 *
 * Either way the number is the whole window the limiter names, not the time
 * left in the current one, and it does not tick down.
 */
export function formatPasswordConfirmError(
  error: unknown,
  copy: PasswordConfirmErrorCopy
): string {
  if (getErrorStatus(error) === 429) {
    const throttled = copy.throttled ?? PASSWORD_CONFIRM_THROTTLED_SENTENCE
    const retryAfter = getRetryAfterSeconds(error)
    if (retryAfter !== undefined) {
      return `${throttled} Try again in ${retryAfter}s.`
    }
    return `${throttled} Try again in a minute.`
  }
  return (error instanceof Error && error.message) || copy.fallback
}
