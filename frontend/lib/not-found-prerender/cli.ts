/**
 * Post-`next build` gate: refuse to ship a not-found page Vercel would serve
 * incomplete. Chained in the `build` npm script, which is also Vercel's
 * `buildCommand`, so a failure here fails the deploy. The policy is ./check.ts.
 *
 *   bun run lib/not-found-prerender/cli.ts
 */
import { join } from 'node:path'
import { notFoundPrerenderProblem } from './check'
import { readNotFoundPrerender } from './read'

const { meta, html } = readNotFoundPrerender(join(import.meta.dirname, '..', '..', '.next'))
const problem = notFoundPrerenderProblem(meta, html)
if (problem) {
  console.error(`\n${problem}\n`)
  process.exit(1)
}
console.log('Not-found prerender check OK: /_not-found is complete.')
