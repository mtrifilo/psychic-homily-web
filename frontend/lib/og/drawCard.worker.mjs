/**
 * Thread body for `drawCard`: draws one card, posts the PNG, ends.
 *
 * Plain JavaScript because Node starts it from disk as it is, outside the
 * bundle. `next/og` is a wrapper that needs Next's request state, so this uses
 * the renderer that wrapper loads. A throw here reaches the parent as the
 * thread's `error` event.
 */
import { parentPort, workerData } from 'node:worker_threads'
import { ImageResponse } from 'next/dist/compiled/@vercel/og/index.node.js'

const { element, options } = workerData
const png = await new ImageResponse(element, options).arrayBuffer()
parentPort.postMessage(png, [png])
