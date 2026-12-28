import { join } from 'node:path'
import { Worker } from 'node:worker_threads'
import type { ReactNode } from 'react'
import type { OgFont } from './brand'

/**
 * Draws a card that holds someone else's image, under a hard time limit.
 *
 * The renderer decodes synchronously, so nothing on its own thread can stop a
 * malformed image that takes long to draw, and every request in the process
 * waits with it. A thread of its own can be stopped from outside, whatever the
 * file holds. Cards without a submitted image do not need this.
 *
 * MEMORY is bounded by the pixel cap in `remoteImage.ts` times `MAX_THREADS`,
 * not here: a worker's `resourceLimits` cover the JS heap only, and the decoder
 * works in WebAssembly memory, which is outside it.
 */

/**
 * From the call to the finished image: waiting, thread start and drawing.
 *
 * Measured on Vercel, where a draw takes about six times as long as on a laptop:
 * a flyer takes 0.6 to 0.9 s alone and up to 2.2 s when several are asked for
 * at once. Too low a limit costs good shows their flyer for `SLOW_CARD_SECONDS`.
 */
export const DRAW_LIMIT_MS = 4000

/** Threads at once in one server process. */
const MAX_THREADS = 2

/**
 * How long a draw may wait for a thread, out of `DRAW_LIMIT_MS`. Longer than
 * one ordinary draw, or a third card asked for at the same time never gets one.
 */
const WAIT_LIMIT_MS = 1500

/**
 * Draws that may wait at once. Each holds a whole flyer in memory, and one
 * further back than this would not get a thread within `WAIT_LIMIT_MS`.
 */
const MAX_WAITING = 8

/**
 * How long a card that hit the limit is not tried again.
 *
 * The response cache cannot do this alone: it is keyed on the whole URL, so a
 * changed query string would buy another full-length draw of the same file. Five
 * minutes, because a slow cold start can put a good flyer here too.
 */
export const SLOW_CARD_SECONDS = 300

/** Bounds the memory of slow cards; the oldest goes first. */
const MAX_SLOW_CARDS = 200

export interface DrawOptions {
  width: number
  height: number
  fonts: OgFont[] | undefined
}

export type DrawOutcome =
  /** `ms` is what the limit is measured against, waiting included. */
  | { status: 'drawn'; png: ArrayBuffer; ms: number }
  /** Stopped at the limit, now or lately; not tried again for `retryInSeconds`. */
  | { status: 'slow'; retryInSeconds: number }
  /** No thread in time, or too many waiting; says nothing about this card. */
  | { status: 'busy' }
  | { status: 'failed'; error: unknown }

export interface DrawerConfig {
  worker: string | URL
  limitMs: number
  maxThreads: number
  /** Below `limitMs`, or a draw could start with no time left. */
  waitMs: number
  maxWaiting: number
}

/**
 * `cardKey` is what a slow draw is remembered by. It must name the CARD, not
 * the image alone: anyone can put another show's image on a card of their own.
 */
export type DrawCard = (
  card: ReactNode,
  options: DrawOptions,
  cardKey: string
) => Promise<DrawOutcome>

export function createCardDrawer({
  worker,
  limitMs,
  maxThreads,
  waitMs,
  maxWaiting,
}: DrawerConfig): DrawCard {
  let running = 0
  const waiting: Array<() => void> = []
  const slowUntil = new Map<string, number>()

  function takeThread(): Promise<boolean> {
    if (running < maxThreads) {
      running++
      return Promise.resolve(true)
    }
    if (waiting.length >= maxWaiting) return Promise.resolve(false)
    return new Promise(resolve => {
      const start = () => {
        clearTimeout(timer)
        running++
        resolve(true)
      }
      const timer = setTimeout(() => {
        waiting.splice(waiting.indexOf(start), 1)
        resolve(false)
      }, waitMs)
      waiting.push(start)
    })
  }

  function returnThread(): void {
    running--
    waiting.shift()?.()
  }

  function rememberSlow(cardKey: string): void {
    slowUntil.delete(cardKey)
    slowUntil.set(cardKey, Date.now() + SLOW_CARD_SECONDS * 1000)
    if (slowUntil.size > MAX_SLOW_CARDS) {
      const oldest = slowUntil.keys().next()
      if (!oldest.done) slowUntil.delete(oldest.value)
    }
  }

  return async function drawCard(card, options, cardKey) {
    const retryInSeconds = Math.ceil(((slowUntil.get(cardKey) ?? 0) - Date.now()) / 1000)
    if (retryInSeconds > 0) return { status: 'slow', retryInSeconds }

    const startedAt = performance.now()
    if (!(await takeThread())) return { status: 'busy' }
    try {
      const outcome = await runThread(
        worker,
        { element: toPlainElement(card), options },
        startedAt,
        limitMs
      )
      if (outcome.status === 'slow') rememberSlow(cardKey)
      return outcome
    } catch (error) {
      return { status: 'failed', error }
    } finally {
      returnThread()
    }
  }
}

/** Settles only once the thread is gone, so a returned thread is a free one. */
async function runThread(
  worker: string | URL,
  workerData: unknown,
  startedAt: number,
  limitMs: number
): Promise<DrawOutcome> {
  // No environment: nothing the renderer needs is in it, and this thread is the
  // one place that parses a stranger's file.
  const thread = new Worker(worker, { workerData, env: {}, execArgv: [] })
  const elapsed = () => performance.now() - startedAt
  let timer: ReturnType<typeof setTimeout> | undefined
  try {
    return await new Promise<DrawOutcome>(resolve => {
      // One turn later than the timer: after a blocked main thread, a picture
      // that arrived in time is still in the queue behind it.
      timer = setTimeout(
        () => setImmediate(() => resolve({ status: 'slow', retryInSeconds: SLOW_CARD_SECONDS })),
        limitMs - elapsed()
      )
      thread.on('message', (png: ArrayBuffer) => resolve({ status: 'drawn', png, ms: elapsed() }))
      // Stays attached after the promise settles: an `error` event without a
      // listener would take the whole server process down.
      thread.on('error', error => resolve({ status: 'failed', error }))
      thread.on('exit', code =>
        resolve({ status: 'failed', error: new Error(`card thread ended early (${code})`) })
      )
    })
  } finally {
    clearTimeout(timer)
    await thread.terminate()
  }
}

/**
 * The card's element tree without what a thread cannot receive.
 *
 * A React element carries a symbol, which structured cloning refuses. The
 * renderer reads only `type` and `props`.
 */
function toPlainElement(node: ReactNode): unknown {
  if (Array.isArray(node)) return node.map(toPlainElement)
  if (node === null || typeof node !== 'object') return node
  const { type, props } = node as { type: unknown; props: { children?: ReactNode } }
  if (typeof type !== 'string') throw new Error('A card drawn in a thread takes HTML elements only')
  return { type, props: { ...props, children: toPlainElement(props.children) } }
}

/**
 * Relative to the app root for the reason `loadBrandFonts` gives.
 * `outputFileTracingIncludes` in `next.config.ts` ships the file.
 */
const WORKER_PATH = join(process.cwd(), 'lib/og/drawCard.worker.mjs')

export const drawCard = createCardDrawer({
  worker: WORKER_PATH,
  limitMs: DRAW_LIMIT_MS,
  maxThreads: MAX_THREADS,
  waitMs: WAIT_LIMIT_MS,
  maxWaiting: MAX_WAITING,
})
