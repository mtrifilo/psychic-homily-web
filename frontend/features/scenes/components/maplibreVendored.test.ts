import { describe, it, expect } from 'vitest'
import * as maplibregl from 'maplibre-gl'
import maplibrePackage from 'maplibre-gl/package.json'
import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'
import path from 'node:path'
import './maplibreWorker'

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
 * `public/maplibre/<version>/` (same origin), pointed at via `setWorkerUrl`
 * before any Map is constructed (maplibreWorker.ts). The worker is
 * self-contained: it is the only file copied, so it must import no sibling.
 *
 * This test pins the vendored copy to the INSTALLED package: a maplibre-gl
 * upgrade that forgets to re-vendor fails here instead of shipping a silently
 * dead map. On failure, copy the worker, from `frontend/`:
 *
 *   mkdir -p public/maplibre/<version>
 *   cp node_modules/maplibre-gl/dist/maplibre-gl-worker.mjs public/maplibre/<version>/
 *
 * Keep the previous version's files for one production release: tabs opened
 * before the deploy still ask for them.
 *
 * The two files directly in `public/maplibre/` are 6.0.0's, for those tabs:
 * delete them in the first release after 6.23.1 reaches production.
 */

const FRONTEND_ROOT = path.resolve(__dirname, '../../..')

const WORKER_FILE = 'maplibre-gl-worker.mjs'
const WORKER_URL = `/maplibre/${maplibrePackage.version}/${WORKER_FILE}`
const VENDORED_WORKER = path.join(FRONTEND_ROOT, 'public', WORKER_URL)

function sha256(filePath: string): string {
  return createHash('sha256').update(readFileSync(filePath)).digest('hex')
}

describe('vendored maplibre worker', () => {
  it('is the file the library is pointed at, under the installed version', () => {
    expect(maplibregl.getWorkerUrl()).toBe(WORKER_URL)
  })

  it('is byte-identical to the installed maplibre-gl dist copy', () => {
    const dist = path.join(FRONTEND_ROOT, 'node_modules/maplibre-gl/dist', WORKER_FILE)
    expect(sha256(VENDORED_WORKER), `re-vendor ${WORKER_FILE} (see file doc)`).toBe(sha256(dist))
  })

  it('imports no sibling module, which would not be vendored beside it', () => {
    const source = readFileSync(VENDORED_WORKER, 'utf8')
    expect(source.match(/["'`]\.\/[\w.-]+\.m?js["'`]/g)).toBeNull()
  })
})
