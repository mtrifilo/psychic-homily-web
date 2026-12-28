import { describe, it, expect } from 'vitest'
import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'
import path from 'node:path'

/**
 * Guard for the vendored MapLibre worker.
 *
 * maplibre-gl v6's default worker resolution is broken under Turbopack:
 * `import.meta.url` gets rewritten to a `file://…node_modules…` path, so the
 * library finds no worker URL. The failure mode is a SILENT PERMANENT HANG:
 * the raster basemap renders, but GeoJSON sources never parse, no dots appear,
 * `idle` never fires, and zero errors log.
 *
 * The fix is a byte-identical copy of the dist worker served from
 * `public/maplibre/` (same origin, unhashed name), pointed at via
 * `setWorkerUrl` before any Map is constructed (maplibreWorker.ts). The worker
 * is self-contained: it is the only file copied, so it must import no sibling.
 *
 * This test pins the vendored copy to the INSTALLED package: a maplibre-gl
 * upgrade that forgets to re-vendor fails here instead of shipping a silently
 * dead map. On failure, re-copy, from `frontend/`:
 *
 *   cp node_modules/maplibre-gl/dist/maplibre-gl-worker.mjs public/maplibre/
 */

const FRONTEND_ROOT = path.resolve(__dirname, '../../..')

const WORKER_FILE = 'maplibre-gl-worker.mjs'
const VENDORED_WORKER = path.join(FRONTEND_ROOT, 'public/maplibre', WORKER_FILE)

function sha256(filePath: string): string {
  return createHash('sha256').update(readFileSync(filePath)).digest('hex')
}

describe('vendored maplibre worker', () => {
  it('is byte-identical to the installed maplibre-gl dist copy', () => {
    const dist = path.join(FRONTEND_ROOT, 'node_modules/maplibre-gl/dist', WORKER_FILE)
    expect(sha256(VENDORED_WORKER), `re-vendor ${WORKER_FILE} (see file doc)`).toBe(sha256(dist))
  })

  it('imports no sibling module, which would not be vendored beside it', () => {
    const source = readFileSync(VENDORED_WORKER, 'utf8')
    expect(source.match(/["'`]\.\/[\w.-]+\.m?js["'`]/g)).toBeNull()
  })
})
