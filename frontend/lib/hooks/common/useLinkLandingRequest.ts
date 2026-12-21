import { useCallback, useEffect, useRef, useState } from 'react'

export type LinkLandingResult<T> =
  | { status: 'pending' }
  | { status: 'success'; data: T }
  | { status: 'error'; error: unknown }

type SettledResult<T> = { key: string } & Exclude<
  LinkLandingResult<T>,
  { status: 'pending' }
>

/** One send of one key; compared by identity to recognise a stale answer. */
type Attempt = { key: string; round: number }

/**
 * Sends the request an emailed link carries (a sign-in token, a verification
 * token, an unsubscribe signature) once per landing, and holds its result.
 *
 * Invariants:
 * - The request goes out once per `key` (and once more per `retry()`). The
 *   sent attempt lives in a ref, which survives StrictMode's mount, unmount,
 *   mount and a hidden Activity being shown again, so neither resends a
 *   single-use token.
 * - The result is read from the promise `send` returns, in the effect's own
 *   closure, never from a TanStack mutation observer or a per-call `mutate`
 *   callback. Both of those teardowns unsubscribe the observer after the
 *   request starts, and a detached observer never hears the answer, which
 *   left these pages on their spinner.
 * - An answer for anything but the latest attempt (the key changed, or a retry
 *   went out) is dropped.
 *
 * `send` is called with the key it requests for; its identity may change
 * every render. A null or empty `key` sends nothing and reports pending.
 */
export function useLinkLandingRequest<T>(
  key: string | null,
  send: (key: string) => Promise<T>
): LinkLandingResult<T> & { retry: () => void } {
  const [settled, setSettled] = useState<SettledResult<T> | null>(null)
  const [round, setRound] = useState(0)
  const sentRef = useRef<Attempt | null>(null)

  useEffect(() => {
    if (!key) {
      return
    }
    const last = sentRef.current
    if (last && last.key === key && last.round === round) {
      return
    }
    const attempt: Attempt = { key, round }
    sentRef.current = attempt
    send(key).then(
      data => {
        if (sentRef.current === attempt) {
          setSettled({ key, status: 'success', data })
        }
      },
      (error: unknown) => {
        if (sentRef.current === attempt) {
          setSettled({ key, status: 'error', error })
        }
      }
    )
  }, [key, round, send])

  const retry = useCallback(() => {
    setSettled(null)
    setRound(r => r + 1)
  }, [])

  if (settled === null || settled.key !== key) {
    return { status: 'pending', retry }
  }
  if (settled.status === 'success') {
    return { status: 'success', data: settled.data, retry }
  }
  return { status: 'error', error: settled.error, retry }
}
