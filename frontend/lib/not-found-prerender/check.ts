/**
 * The policy half of the post-build not-found gate.
 *
 * Vercel answers every missing URL with the document `next build` prerendered
 * for `/_not-found`, as a static file: nothing runs to complete it. A part of
 * that document that waits for a request (a cookie read, an uncached fetch
 * under a Suspense boundary) makes the prerender a partial shell. The build
 * still exits 0 and a local server completes the shell, but on Vercel the page
 * is blank.
 *
 * Next records what a shell still waits for as `postponed` in the route's
 * `.meta` file. The landmarks are checked in the HTML as well, so the gate does
 * not pass unchecked if an upgrade moves that field. The manifest's
 * `renderingMode` cannot be used: it says the route may be partial, not that
 * this prerender is.
 *
 * The page's heading is matched as an element's whole text: its bare words are
 * also in the document's inline data, which stays when the body is empty.
 */
const REQUIRED = ['<header', '<main', '<footer', '>Page not found<']

/** The slice of `_not-found.meta` this check reads. */
export interface RouteMetaLike {
  postponed?: unknown
}

/** Why Vercel would serve an incomplete not-found page, or null. */
export function notFoundPrerenderProblem(meta: RouteMetaLike, html: string): string | null {
  const missing = REQUIRED.filter(part => !html.includes(part))
  if (meta.postponed === undefined && missing.length === 0) return null
  const reason = missing.length > 0 ? `its HTML has no ${missing.join(', ')}` : 'part of it is postponed until a request'
  return [
    `Not-found prerender check FAILED: the prerendered /_not-found is incomplete: ${reason}.`,
    '',
    'Vercel serves that file as it is, so every missing page would be broken or blank.',
    'Look for a component of app/global-not-found.tsx (AppDocument, SiteFrame and',
    'what they render) that reads cookies, headers or uncached data. If only the',
    'heading is missing, NotFoundSlot no longer matches the segment Next renders.',
  ].join('\n')
}
