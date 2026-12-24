import type { Metadata } from 'next'
import { AppDocument } from '@/components/layout/AppDocument'
import { PrerenderedPathname } from '@/components/layout/PrerenderedPathname'
import { SiteFrame } from '@/components/layout/SiteFrame'
import { SessionProviders } from '@/components/layout/providers'
import { SITE_TITLE_SUFFIX } from '@/lib/seo/entitySnippets'
import { metadata as siteMetadata } from './layout'
import NotFound, { metadata as notFoundMetadata } from './not-found'

export { viewport } from './layout'

// No layout applies its title template here. `robots` is left to Next, which
// marks every 404 noindex; the site's `index, follow` would contradict it.
export const metadata: Metadata = {
  ...siteMetadata,
  ...notFoundMetadata,
  title: `${notFoundMetadata.title}${SITE_TITLE_SUFFIX}`,
  robots: undefined,
}

/**
 * The document for a URL that matches no route, which includes every path
 * `proxy.ts` rewrites as missing. Next prerenders it once at build time and
 * Vercel serves that file as it is, with status 404 and without running the
 * server, so a part that waits for a request would never arrive and would
 * leave the page blank. Nothing here may read cookies, headers or uncached
 * data; `next build` must list `/_not-found` as static.
 *
 * That rules out `<AuthHydrator>`: the header starts out as it does for a
 * viewer who is not known yet, and the profile read in the browser settles it.
 *
 * `app/not-found.tsx` still renders inside the root layout when a page of a
 * matched route calls `notFound()`.
 */
export default function GlobalNotFound() {
  return (
    <AppDocument>
      <PrerenderedPathname>
        <SessionProviders>
          <SiteFrame>
            <NotFound />
          </SiteFrame>
        </SessionProviders>
      </PrerenderedPathname>
    </AppDocument>
  )
}
