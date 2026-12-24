/**
 * The policy half of the post-build not-found gate.
 *
 * Vercel answers every missing URL with the document `next build` prerendered
 * for `/_not-found`, as a static file: nothing runs to complete it. A part of
 * that document that waits for a request (a cookie read, an uncached fetch
 * under a Suspense boundary) makes the prerender a partial shell, the build
 * still exits 0, a local server completes the shell, and on Vercel the page is
 * blank. The manifest's `renderingMode` is where the difference shows.
 *
 * Fails closed: a renamed route or field reads as "not static", so a Next
 * upgrade that moves either breaks the build instead of passing unchecked.
 */
export const NOT_FOUND_ROUTE = '/_not-found'

/** The slice of `prerender-manifest.json` this check reads. */
export interface PrerenderManifestLike {
  routes?: Record<string, { renderingMode?: string } | undefined> | null
}

/** Why Vercel would serve an incomplete not-found page, or null. */
export function notFoundPrerenderProblem(manifest: PrerenderManifestLike): string | null {
  const entry = manifest.routes?.[NOT_FOUND_ROUTE]
  if (entry?.renderingMode === 'STATIC') return null
  const found = entry ? `renderingMode is "${entry.renderingMode}"` : 'it has no prerender-manifest entry'
  return [
    `Not-found prerender check FAILED: ${NOT_FOUND_ROUTE} must be fully static, but ${found}.`,
    '',
    'Vercel serves that prerender as it is, so every missing page would be blank.',
    'Look for a component of app/global-not-found.tsx (AppDocument, SiteFrame and',
    'what they render) that reads cookies, headers or uncached data.',
  ].join('\n')
}
