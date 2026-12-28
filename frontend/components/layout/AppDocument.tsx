import { Golos_Text, Hanken_Grotesk, Schibsted_Grotesk } from 'next/font/google'
import '@/app/globals.css'
import InternalTrafficAnalytics from '@/components/analytics/InternalTrafficAnalytics'
import InternalTrafficSpeedInsights from '@/components/analytics/InternalTrafficSpeedInsights'
import VisitorActionLinks from '@/components/analytics/VisitorActionLinks'
import { ClickReplayScript } from '@/components/layout/ClickReplayScript'
import { CookieConsentBanner } from '@/components/layout/CookieConsentBanner'
import { PostHogProvider } from '@/components/layout/PostHogProvider'
import { PrePaintScript } from '@/components/layout/PrePaintScript'
import { Providers } from '@/components/layout/providers'
import { ThemeProvider } from '@/components/layout/theme-provider'
import { JsonLd } from '@/components/seo/JsonLd'
import { CookieConsentProvider } from '@/lib/context/CookieConsentContext'
import { generateOrganizationSchema } from '@/lib/seo/jsonld'

/* The next/font variable classes MUST sit on <html>, not <body>: Tailwind's
 * preflight sets `font-family: var(--default-font-family, ...)` on html, and the
 * theme maps that default to these variables. Defined on body they are invalid
 * at the root, the page falls back to the system sans, and canvas code that reads
 * document.documentElement sees nothing.
 *
 * Three-tier editorial type system: Hanken Grotesk for display and headings,
 * Schibsted Grotesk for body and UI, Golos Text for the data tier (counts, times,
 * prices, dates). Variable fonts, so no weight list. `subsets` only chooses which
 * files are preloaded; every subset the family has is still served through
 * unicode-range. Golos Text ships no italic. */
const hankenGrotesk = Hanken_Grotesk({
  subsets: ['latin', 'latin-ext'],
  variable: '--font-hanken',
  display: 'swap',
})

const schibstedGrotesk = Schibsted_Grotesk({
  subsets: ['latin', 'latin-ext'],
  variable: '--font-schibsted',
  display: 'swap',
})

const golosText = Golos_Text({
  subsets: ['latin', 'latin-ext'],
  variable: '--font-golos',
  display: 'swap',
})

/**
 * The HTML document and every provider that does not depend on the viewer.
 * `children` is the part that does: the root layout streams it behind the
 * session read, and `app/global-not-found.tsx` prerenders it whole. Nothing
 * here may read the request, or the not-found page stops being a complete
 * static file.
 */
export function AppDocument({ children }: { children: React.ReactNode }) {
  return (
    <html
      lang="en"
      suppressHydrationWarning
      className={`${hankenGrotesk.variable} ${schibstedGrotesk.variable} ${golosText.variable}`}
    >
      <head>
        {/* First script in the document: it must already be listening during
            the window where controls are painted but not yet interactive. */}
        <ClickReplayScript />
        {/* In <head> so it has run before the body is parsed: the nav layout
            is chosen before first paint. */}
        <PrePaintScript />
        <link rel="preconnect" href="https://api.psychichomily.com" crossOrigin="anonymous" />
        <link rel="dns-prefetch" href="//api.psychichomily.com" />
        <link rel="dns-prefetch" href="//open.spotify.com" />
        <link rel="dns-prefetch" href="//bandcamp.com" />
        <JsonLd data={generateOrganizationSchema()} />
      </head>
      <body
        className="antialiased"
      >
        <Providers>
          <ThemeProvider
            attribute="class"
            defaultTheme="system"
            enableSystem
            disableTransitionOnChange
          >
            <CookieConsentProvider>
              <PostHogProvider>
                {children}
                <CookieConsentBanner />
                <InternalTrafficAnalytics />
                <VisitorActionLinks />
                <InternalTrafficSpeedInsights />
              </PostHogProvider>
            </CookieConsentProvider>
          </ThemeProvider>
        </Providers>
      </body>
    </html>
  )
}
