/**
 * Post-`next build` gate: refuse to ship a not-found page Vercel would serve
 * incomplete. Chained in the `build` npm script, which is also Vercel's
 * `buildCommand`, so a failure here fails the deploy. The policy is ./check.ts.
 *
 *   bun run lib/not-found-prerender/cli.ts
 */
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { notFoundPrerenderProblem, type RouteMetaLike } from './check'

const PRERENDER = join(import.meta.dirname, '..', '..', '.next', 'server', 'app', '_not-found')

// An unreadable artifact throws, which fails the build: it is never a skip.
const meta = JSON.parse(readFileSync(`${PRERENDER}.meta`, 'utf8')) as RouteMetaLike
const problem = notFoundPrerenderProblem(meta, readFileSync(`${PRERENDER}.html`, 'utf8'))
if (problem) {
  console.error(`\n${problem}\n`)
  process.exit(1)
}
console.log('Not-found prerender check OK: /_not-found is complete.')
