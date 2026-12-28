/**
 * Post-`next build` gate: refuse to ship a not-found page Vercel would serve
 * incomplete. Chained in the `build` npm script, which is also Vercel's
 * `buildCommand`, so a failure here fails the deploy. The policy is ./check.ts.
 *
 *   bun run lib/not-found-prerender/cli.ts
 */
import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { prerenderedFiles } from '@/lib/prerendered-file'
import { notFoundPrerenderProblem, type RouteMetaLike } from './check'

const BUILD_DIR = join(import.meta.dirname, '..', '..', '.next')
const candidates = prerenderedFiles('/_not-found', 'APP_PAGE', '/_not-found/page').map(file =>
  join(BUILD_DIR, file)
)
const PRERENDER = candidates.find(file => existsSync(`${file}.meta`)) ?? candidates[0]

// An unreadable artifact throws, which fails the build: it is never a skip.
const meta = JSON.parse(readFileSync(`${PRERENDER}.meta`, 'utf8')) as RouteMetaLike
const problem = notFoundPrerenderProblem(meta, readFileSync(`${PRERENDER}.html`, 'utf8'))
if (problem) {
  console.error(`\n${problem}\n`)
  process.exit(1)
}
console.log('Not-found prerender check OK: /_not-found is complete.')
