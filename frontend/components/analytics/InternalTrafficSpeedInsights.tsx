'use client'

import { SpeedInsights } from '@vercel/speed-insights/next'
import { isInternalTraffic } from '@/lib/analytics/internalTraffic'

/**
 * Vercel Speed Insights without internal traffic. A client component because
 * the document that renders it is a server component, which cannot pass the
 * filter function.
 */
export default function InternalTrafficSpeedInsights() {
  return (
    <SpeedInsights
      beforeSend={event => (isInternalTraffic() ? null : event)}
    />
  )
}
