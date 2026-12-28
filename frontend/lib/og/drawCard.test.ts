import { createElement } from 'react'
import { ImageResponse } from 'next/og'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { SLOW_IMAGE_SECONDS, createCardDrawer, drawCard, type DrawerConfig } from './drawCard'
import { isPng } from './test-helpers'

/**
 * The limits run against stand-in threads, so no test needs an image that is
 * slow to draw. Each stand-in counts in shared memory, which a thread that is
 * gone can no longer change.
 */
const OPTIONS = { width: 100, height: 100, fonts: undefined }

const standIn = (body: string) =>
  new URL(
    `data:text/javascript,${encodeURIComponent(`
      import { parentPort, workerData } from 'node:worker_threads'
      const count = new Int32Array(workerData.element.props.shared)
      ${body}
    `)}`
  )

const NEVER_ENDS = standIn('for (;;) Atomics.add(count, 0, 1)')
const THROWS = standIn("throw new Error('cannot draw this')")
const ENDS_EMPTY = standIn('')
/** Takes `ms`, and counts the threads alive at once in [0], their peak in [1]. */
const TAKES_A_WHILE = standIn(`
  const alive = Atomics.add(count, 0, 1) + 1
  if (alive > Atomics.load(count, 1)) Atomics.store(count, 1, alive)
  await new Promise(resolve => setTimeout(resolve, workerData.element.props.ms))
  Atomics.sub(count, 0, 1)
  parentPort.postMessage(new ArrayBuffer(8))
`)

function setup(worker: URL, limits: Partial<DrawerConfig> = {}) {
  const shared = new SharedArrayBuffer(8)
  const draw = createCardDrawer({
    worker,
    limitMs: 5000,
    maxThreads: 2,
    waitMs: 4000,
    ...limits,
  })
  return {
    count: new Int32Array(shared),
    draw: (imageKey = 'https://example.com/a.jpg', ms = 100) =>
      draw(createElement('div', { shared, ms } as object), OPTIONS, imageKey),
  }
}

const pause = (ms: number) => new Promise(resolve => setTimeout(resolve, ms))

afterEach(() => {
  vi.restoreAllMocks()
})

describe('drawCard limits', () => {
  it('stops a draw that never finishes, and the thread with it', async () => {
    const { draw, count } = setup(NEVER_ENDS, { limitMs: 400 })
    const startedAt = performance.now()
    expect(await draw()).toEqual({ status: 'slow' })
    expect(performance.now() - startedAt).toBeLessThan(2000)

    const atStop = count[0]
    expect(atStop).toBeGreaterThan(0)
    await pause(50)
    expect(count[0]).toBe(atStop)
  })

  it('does not try a slow image again until its time is up', async () => {
    const { draw, count } = setup(NEVER_ENDS, { limitMs: 400 })
    await draw('https://example.com/slow.jpg')
    const afterFirst = count[0]

    expect(await draw('https://example.com/slow.jpg')).toEqual({ status: 'slow' })
    expect(count[0]).toBe(afterFirst)

    const later = Date.now() + SLOW_IMAGE_SECONDS * 1000 + 1
    vi.spyOn(Date, 'now').mockReturnValue(later)
    await draw('https://example.com/slow.jpg')
    expect(count[0]).toBeGreaterThan(afterFirst)
  })

  it('answers a draw that throws, or ends without an image, and frees its thread', async () => {
    for (const worker of [THROWS, ENDS_EMPTY]) {
      const { draw } = setup(worker, { maxThreads: 1, waitMs: 0 })
      // The second draw finds the only thread free again.
      expect(await draw()).toMatchObject({ status: 'failed' })
      expect(await draw()).toMatchObject({ status: 'failed' })
    }
  })

  it('never runs more threads than the cap, and draws the ones that waited', async () => {
    const { draw, count } = setup(TAKES_A_WHILE)
    const outcomes = await Promise.all(Array.from({ length: 6 }, () => draw()))
    expect(outcomes.map(o => o.status)).toEqual(Array(6).fill('drawn'))
    expect(count[1]).toBe(2)
  })

  it('gives up waiting for a thread without holding it against the image', async () => {
    const { draw } = setup(TAKES_A_WHILE, { maxThreads: 1, waitMs: 10 })
    const [first, second] = await Promise.all([draw(), draw()])
    expect([first.status, second.status]).toEqual(['drawn', 'busy'])
    expect((await draw()).status).toBe('drawn')
  })

  it('counts the wait for a thread towards the limit', async () => {
    const { draw } = setup(TAKES_A_WHILE, { maxThreads: 1, limitMs: 1000, waitMs: 900 })
    expect((await draw('b', 600)).status).toBe('drawn')
    const [first, second] = await Promise.all([draw('a', 600), draw('b', 600)])
    expect([first.status, second.status]).toEqual(['drawn', 'slow'])
  })
})

describe('drawCard with the real thread', () => {
  it('draws the same picture as next/og on the main thread', async () => {
    const card = createElement(
      'div',
      { style: { display: 'flex', width: '100%', height: '100%', background: '#123456' } },
      [createElement('div', { key: 'a', style: { color: 'white', fontSize: 40 } }, 'A card')]
    )
    const outcome = await drawCard(card, OPTIONS, '')
    if (outcome.status !== 'drawn') throw new Error(JSON.stringify(outcome))
    const png = new Uint8Array(outcome.png)
    expect(isPng(png)).toBe(true)
    expect(png).toEqual(new Uint8Array(await new ImageResponse(card, OPTIONS).arrayBuffer()))
  })
})
