import { Suspense } from 'react'
import { Metadata } from 'next'
import * as Sentry from '@sentry/nextjs'
import RadioShowDetail from './_components/RadioShowDetail'
import { PageLoadingFallback } from '@/components/shared/PageLoadingFallback'
import { API_BASE_URL } from '@/lib/api-base'
import { reportServerFetchFailure } from '@/lib/ssr/reportServerFetchFailure'
import { serverReadHeaders } from '@/lib/ssr/serverReadHeaders'

interface ShowPageProps {
  params: Promise<{ 'station-slug': string; 'show-slug': string }>
}

interface RadioShowData {
  name: string
  slug?: string
  station_name: string
  station_slug?: string
  host_name?: string | null
  description?: string | null
}

async function getRadioShow(slug: string): Promise<RadioShowData | null> {
  try {
    const res = await fetch(`${API_BASE_URL}/radio-shows/${encodeURIComponent(slug)}`, {
      headers: serverReadHeaders(),
      next: { revalidate: 3600 },
    })
    if (res.ok) {
      return res.json()
    }
    reportServerFetchFailure({
      response: res,
      service: 'radio-show-page',
      pathFamily: '/radio-shows/{slug}',
      notFoundIsAnswer: true,
      context: { slug },
    })
  } catch (error) {
    Sentry.captureException(error, {
      level: 'error',
      tags: { service: 'radio-show-page' },
      extra: { slug },
    })
  }
  return null
}

export async function generateMetadata({ params }: ShowPageProps): Promise<Metadata> {
  const { 'station-slug': stationSlug, 'show-slug': showSlug } = await params
  const show = await getRadioShow(showSlug)

  if (show) {
    const description = show.description
      ? show.description.slice(0, 155) + (show.description.length > 155 ? '...' : '')
      : `${show.name} on ${show.station_name}${show.host_name ? `, hosted by ${show.host_name}` : ''}`
    const title = `${show.name} — ${show.station_name}`

    return {
      title,
      description,
      alternates: {
        canonical: `https://psychichomily.com/radio/${stationSlug}/${showSlug}`,
      },
      openGraph: {
        title,
        description,
        type: 'website',
        url: `/radio/${stationSlug}/${showSlug}`,
      },
    }
  }

  return {
    title: 'Radio Show',
    description: 'View radio show details, episodes, and playlists',
  }
}

/**
 * The page stays synchronous and its body streams under a boundary of its own,
 * so a client navigation shows the spinner at once; Next 16.5's dev navigation
 * check reports any await above that boundary. The body awaits everything
 * itself and returns no async server component, so its content streams as one
 * segment. `app/page-loading-fallback-routes.test.tsx` pins the shape.
 */
export default function ShowPage({ params }: ShowPageProps) {
  return (
    <Suspense fallback={<PageLoadingFallback />}>
      <ShowPageBody params={params} />
    </Suspense>
  )
}

async function ShowPageBody({ params }: ShowPageProps) {
  const { 'station-slug': stationSlug, 'show-slug': showSlug } = await params
  return <RadioShowDetail stationSlug={stationSlug} showSlug={showSlug} />
}
