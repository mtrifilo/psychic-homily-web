/**
 * Post-`next build` gate: refuse to ship a not-found page Vercel would serve
 * incomplete. Chained in the `build` npm script, which is also Vercel's
 * `buildCommand`, so a failure here fails the deploy. The policy is ./check.ts.
 *
 *   bun run lib/not-found-prerender/cli.ts
 */
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { NOT_FOUND_ROUTE, notFoundPrerenderProblem, type PrerenderManifestLike } from './check'

const MANIFEST_PATH = join(import.meta.dirname, '..', '..', '.next', 'prerender-manifest.json')

// An unreadable manifest throws, which fails the build: it is never a skip.
const manifest = JSON.parse(readFileSync(MANIFEST_PATH, 'utf8')) as PrerenderManifestLike
const problem = notFoundPrerenderProblem(manifest)
if (problem) {
  console.error(`\n${problem}\n`)
  process.exit(1)
}
console.log(`Not-found prerender check OK: ${NOT_FOUND_ROUTE} is fully static.`)
