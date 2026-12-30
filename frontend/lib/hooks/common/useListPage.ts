'use client'

import { useEffect, useState } from 'react'
import { useRouter, useSearchParams } from 'next/navigation'
import { LIST_PAGE_SIZE, listPageHref } from '@/components/shared/paginationChrome'

/** Keeps the offset of a hand-typed page number one the APIs can parse. */
const MAX_PAGE = 100_000

/**
 * The page a `?page=` list is on, and the address of every other one.
 *
 * Input that is no page number reads as page one. `maxPage` is for an endpoint
 * that refuses offsets past a bound: a page beyond it is read as `maxPage`,
 * whose answer then sends the visitor to the real last page
 * (`useLastPageRedirect`).
 */
export function useListPage(basePath: string, maxPage: number = MAX_PAGE) {
  const searchParams = useSearchParams()
  const parsed = parseInt(searchParams.get('page') ?? '', 10)
  const page = Number.isFinite(parsed) ? Math.min(Math.max(1, parsed), maxPage) : 1
  return {
    page,
    offset: (page - 1) * LIST_PAGE_SIZE,
    pageHref: (target: number) => listPageHref(searchParams, target, basePath),
  }
}

/**
 * Sends a page past the end of its list to the last real page, and says while
 * it does so that the empty answer on screen is not the list's.
 *
 * Reads the list's query, so a total that still answers another page or filter
 * (placeholder data) never moves the visitor; null while the list on screen
 * does not page. `replace`, because the visitor never chose the address being
 * corrected and Back must not lead to it.
 */
export function useLastPageRedirect(
  page: number,
  query: { data?: { total: number }; isPlaceholderData: boolean } | null,
  pageHref: (page: number) => string
): boolean {
  const router = useRouter()
  const total = query?.isPlaceholderData ? undefined : query?.data?.total
  const lastPage = Math.max(1, Math.ceil((total ?? 0) / LIST_PAGE_SIZE))
  const pastTheEnd = total !== undefined && page > lastPage
  // The empty answer goes on as the last page's placeholder until that page
  // is read, so the correction lasts until the query answers for itself.
  const [correcting, setCorrecting] = useState(false)
  if (pastTheEnd && !correcting) setCorrecting(true)
  if (correcting && !pastTheEnd && !query?.isPlaceholderData) setCorrecting(false)
  const lastPageHref = pageHref(lastPage)
  useEffect(() => {
    if (pastTheEnd) router.replace(lastPageHref, { scroll: false })
  }, [pastTheEnd, lastPageHref, router])
  return pastTheEnd || (correcting && Boolean(query?.isPlaceholderData))
}
