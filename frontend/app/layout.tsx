import type { Metadata, Viewport } from 'next'
import { Golos_Text, Hanken_Grotesk, Schibsted_Grotesk } from 'next/font/google'
import { Suspense } from 'react'
import './globals.css'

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
import { ThemeProvider } from '@/components/layout/theme-provider'
import { Providers } from '@/components/layout/providers'
import Footer from '@/components/layout/Footer'
import { CookieConsentBanner } from '@/components/layout/CookieConsentBanner'
import { PostHogProvider } from '@/components/layout/PostHogProvider'
import { PostHogIdentify } from '@/components/layout/PostHogIdentify'
import { AppShell } from '@/components/layout/AppShell'
import { AuthHydrator } from '@/components/layout/AuthHydrator'
import { ClickReplayScript } from '@/components/layout/ClickReplayScript'
import { PrePaintScript } from '@/components/layout/PrePaintScript'
import { CookieConsentProvider } from '@/lib/context/CookieConsentContext'
import { JsonLd } from '@/components/seo/JsonLd'
import { generateOrganizationSchema } from '@/lib/seo/jsonld'
import { SITE_DESCRIPTION } from '@/lib/seo/siteMetadata'
import { appViewport } from '@/lib/seo/viewport'
import InternalTrafficAnalytics from '@/components/analytics/InternalTrafficAnalytics'
import VisitorActionLinks from '@/components/analytics/VisitorActionLinks'
import { SpeedInsights } from '@vercel/speed-insights/next'

// Defined in lib/seo/viewport.ts so it is unit-testable — see the comment there
// for why viewport-fit=cover is load-bearing.
export const viewport: Viewport = appViewport

export const metadata: Metadata = {
  metadataBase: new URL('https://psychichomily.com'),
  title: {
    default: 'Psychic Homily',
    template: '%s | Psychic Homily',
  },
  description: SITE_DESCRIPTION,
  openGraph: {
    type: 'website',
    locale: 'en_US',
    siteName: 'Psychic Homily',
    images: [{ url: '/og-image.jpg', width: 1200, height: 630, alt: 'Psychic Homily' }],
  },
  twitter: {
    card: 'summary_large_image',
    images: ['/og-image.jpg'],
  },
  robots: {
    index: true,
    follow: true,
    'max-snippet': -1,
    'max-image-preview': 'large' as const,
    'max-video-preview': -1,
  },
}

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode
}>) {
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
                {/* AuthHydrator seeds the profile cache AND mounts the
                    session-scoped providers inside its HydrationBoundary, so
                    the server render sees the real signed-in / signed-out tree
                    instead of a loading shell. PostHogProvider stays outside it
                    on purpose: consent (and the banner below) must not wait on
                    the profile prefetch. */}
                <Suspense fallback={null}>
                  <AuthHydrator>
                    <PostHogIdentify />
                    <AppShell>
                      <main id="main-content" className="flex-1">{children}</main>
                      <Footer />
                    </AppShell>
                  </AuthHydrator>
                </Suspense>
                <CookieConsentBanner />
                <InternalTrafficAnalytics />
                <VisitorActionLinks />
                <SpeedInsights />
              </PostHogProvider>
            </CookieConsentProvider>
          </ThemeProvider>
        </Providers>
      </body>
    </html>
  )
}
