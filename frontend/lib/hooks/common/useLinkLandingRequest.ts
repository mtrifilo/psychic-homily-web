import { useCallback, useEffect, useRef, useState } from 'react'

/**
 * `retry` exists only on a failure: the request may carry a single-use token,
 * and sending it again while the first answer is pending or after it
 * succeeded would spend the token on a request whose answer is dropped.
 */
export type LinkLandingResult<T> =
  | { status: 'pending' }
  | { status: 'success'; data: T }
  | { status: 'error'; error: unknown; retry: () => void }

type SettledResult<T> =
  | { key: string; status: 'success'; data: T }
  | { key: string; status: 'error'; error: unknown }

/** One send of one key; compared by identity to recognise a stale answer. */
type Attempt = { key: string; round: number }

/**
 * Sends the request an emailed link carries (a sign-in token, a verification
 * token, an unsubscribe signature) once per landing, and holds its result.
 *
 * Invariants:
 * - The request goes out once per `key`, and once more per `retry()`. The
 *   sent attempt lives in a ref, which survives StrictMode's mount, unmount,
 *   mount and a hidden Activity being shown again, so neither resends.
 * - The result comes from the promise `send` returns, settled in the effect's
 *   own closure. StrictMode's remount and a hidden Activity both unsubscribe a
 *   TanStack mutation observer after the request starts, and a detached
 *   observer never receives the answer, so neither its state nor a per-call
 *   `mutate` callback can be relied on here.
 * - An answer for anything but the latest attempt (the key changed, or a retry
 *   went out) is dropped, whatever order the answers arrive in.
 *
 * `send` is called with the key it requests for and should build its request
 * from that key alone; its identity may change every render. A null or empty
 * `key` sends nothing and reports pending.
 */
export function useLinkLandingRequest<T>(
  key: string | null,
  send: (key: string) => Promise<T>
): LinkLandingResult<T> {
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
    return { status: 'pending' }
  }
  if (settled.status === 'success') {
    return { status: 'success', data: settled.data }
  }
  return { status: 'error', error: settled.error, retry }
}
