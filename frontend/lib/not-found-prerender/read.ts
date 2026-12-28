import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { hasContent, prerenderedFiles } from '@/lib/prerendered-file'
import type { RouteMetaLike } from './check'

/**
 * The not-found page this build prerendered. Throws when no place holds it
 * whole, which fails the build: a missing artifact is never a skip.
 */
export function readNotFoundPrerender(buildDir: string): { meta: RouteMetaLike; html: string } {
  const places = prerenderedFiles('/_not-found', 'APP_PAGE', '/_not-found/page')
  const place = places.find(
    file => hasContent(buildDir, `${file}.meta`) && hasContent(buildDir, `${file}.html`)
  )
  if (place === undefined) {
    throw new Error(
      `Not-found prerender check FAILED: no prerendered /_not-found in .next at ${places.join(' or ')}`
    )
  }
  return {
    meta: JSON.parse(readFileSync(join(buildDir, `${place}.meta`), 'utf8')) as RouteMetaLike,
    html: readFileSync(join(buildDir, `${place}.html`), 'utf8'),
  }
}
