import { Suspense } from 'react'
import { PageLoadingFallback } from '@/components/shared/PageLoadingFallback'
import { RequestDetail } from '@/features/requests/components'

interface RequestPageProps {
  params: Promise<{ id: string }>
}

export const metadata = {
  title: 'Request',
  description: 'View request details',
}

/**
 * The page stays synchronous and its body streams under a boundary of its own,
 * so a client navigation shows the spinner at once; Next 16.5's dev navigation
 * check reports any await above that boundary. The body awaits everything
 * itself and returns no async server component, so its content streams as one
 * segment. `app/page-loading-fallback-routes.test.tsx` pins the shape.
 */
export default function RequestPage({ params }: RequestPageProps) {
  return (
    <Suspense fallback={<PageLoadingFallback />}>
      <RequestPageBody params={params} />
    </Suspense>
  )
}

async function RequestPageBody({ params }: RequestPageProps) {
  const { id } = await params
  const requestId = parseInt(id, 10)

  if (isNaN(requestId) || requestId <= 0) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <div className="text-center">
          <h1 className="text-2xl font-bold mb-2">Invalid Request</h1>
          <p className="text-muted-foreground">
            The request could not be found.
          </p>
        </div>
      </div>
    )
  }

  return (
    <Suspense fallback={<PageLoadingFallback />}>
      <RequestDetail requestId={requestId} />
    </Suspense>
  )
}
