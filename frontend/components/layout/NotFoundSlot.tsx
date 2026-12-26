'use client'

import type { ReactNode } from 'react'
import { useSelectedLayoutSegment } from 'next/navigation'

/** The route Next gives a URL that matches no other. */
const NOT_FOUND_SEGMENT = '/_not-found'

/**
 * The page part of the not-found document: `notFound` while the URL matches no
 * route, and `children` once a client-side navigation leaves it.
 *
 * Next puts `app/global-not-found.tsx` in the root layout's place, so a link
 * from the missing page to a real one keeps the document and only swaps the
 * layout's `children`. Without that slot the URL changes and the 404 stays.
 */
export function NotFoundSlot({ notFound, children }: { notFound: ReactNode; children: ReactNode }) {
  return useSelectedLayoutSegment() === NOT_FOUND_SEGMENT ? notFound : children
}
