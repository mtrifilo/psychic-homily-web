import type { Metadata, Viewport } from 'next'
import { Suspense } from 'react'
import { AppDocument } from '@/components/layout/AppDocument'
import { AuthHydrator } from '@/components/layout/AuthHydrator'
import { SiteFrame } from '@/components/layout/SiteFrame'
import { SITE_DESCRIPTION } from '@/lib/seo/siteMetadata'
import { appViewport } from '@/lib/seo/viewport'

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
    <AppDocument>
      {/* AuthHydrator seeds the profile cache AND mounts the
          session-scoped providers inside its HydrationBoundary, so
          the server render sees the real signed-in / signed-out tree
          instead of a loading shell. AppDocument's providers stay outside
          it on purpose: consent (and the cookie banner) must not wait on
          the profile prefetch. */}
      <Suspense fallback={null}>
        <AuthHydrator>
          <SiteFrame>{children}</SiteFrame>
        </AuthHydrator>
      </Suspense>
    </AppDocument>
  )
}
