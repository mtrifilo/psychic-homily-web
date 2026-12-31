'use client'

import { useMemo } from 'react'
import Link from 'next/link'
import { useSearchParams } from 'next/navigation'
import { buildCitiesParam } from '@/components/filters/cityParamsFormat'
import { LoadingSpinner } from '@/components/shared'
import { ListPagination } from '@/components/shared/ListPagination'
import { LIST_PAGE_SIZE, navCurrentClass, navLinkClass } from '@/components/shared/paginationChrome'
import { Button } from '@/components/ui/button'
import { useHomeShowCitySelection } from '@/features/shows/hooks/useHomeShowCitySelection'
import { useLastPageRedirect, useListPage } from '@/lib/hooks/common/useListPage'
import { pluralize } from '@/lib/pagedList'
import { cn } from '@/lib/utils'
import { useLabelNearCounts, useLabels } from '../hooks/useLabels'
import { LABEL_ORDERS, labelOrderHref, parseLabelSort } from '../labelList'
import type { LabelListItem, LabelSort } from '../types'
import { LabelListTable } from './LabelListTable'
import { LabelSearch } from './LabelSearch'

const NO_LABELS: LabelListItem[] = []

/**
 * The labels, most upcoming shows first, 50 to a page.
 *
 * The rows come from the server render. How many of a label's shows are near
 * the visitor is known only in the browser, so it is a second read that fills
 * in; until it answers, or when it fails, the rows say nothing about it.
 */
export function LabelList() {
  // See LABEL_LIST_FIRST_SCREEN_DEFEATING_PARAMS before reading another param.
  const sort = parseLabelSort(useSearchParams().get('sort'))
  const { page, offset, pageHref } = useListPage('/labels')

  const list = useLabels({
    sort,
    includeUpcoming: true,
    limit: LIST_PAGE_SIZE,
    offset,
  })
  const { data, isLoading, isFetching, isPlaceholderData, error, refetch } = list
  const pastTheEnd = useLastPageRedirect(page, list, pageHref)
  const labels = data?.labels ?? NO_LABELS

  const selection = useHomeShowCitySelection({ geoForSignedIn: true })
  const nearCities = selection.isSettled ? selection.effectiveCities : []
  const near = useLabelNearCounts({
    labelIds: labels.map(label => label.id),
    cities: buildCitiesParam(nearCities),
  })
  const nearCounts = useMemo(
    () => new Map(near.data?.counts.map(row => [row.label_id, row.show_count])),
    [near.data]
  )

  if ((isLoading && !data) || pastTheEnd) {
    return (
      <div className="flex justify-center items-center py-12">
        <LoadingSpinner />
      </div>
    )
  }

  // An error replaces the list only when nothing on screen answers the current
  // query: a failed revalidation of rows already shown keeps them.
  if (error && (!data || isPlaceholderData)) {
    return (
      <div className="text-center py-12 text-destructive">
        <p>Failed to load labels. Please try again later.</p>
        <Button variant="outline" className="mt-4" onClick={() => refetch()}>
          Retry
        </Button>
      </div>
    )
  }

  // The site and the API deploy separately: an API without paging answers with
  // every label and no total.
  const total = data?.total ?? labels.length

  return (
    <section>
      <div className="flex flex-wrap items-center gap-x-4 text-[13px] leading-[18px] sm:mb-4">
        <LabelSearch />
        <p className="py-[13px] text-muted-foreground sm:py-0" data-testid="label-count">
          {pluralize(total, 'label', 'labels')}
        </p>
        <LabelOrder current={sort} />
      </div>

      {/* Dim only while the rows answer a different query than the one awaited.
          Server-seeded rows revalidate on the first commit and are current. */}
      <div
        data-testid="label-rows"
        className={cn(
          'transition-opacity duration-75',
          isFetching && isPlaceholderData && 'opacity-60'
        )}
      >
        {labels.length === 0 ? (
          <p className="py-12 text-center text-muted-foreground">
            No labels available at this time.
          </p>
        ) : (
          <LabelListTable labels={labels} nearCounts={nearCounts} nearCities={nearCities} />
        )}
        <ListPagination
          page={page}
          total={total}
          pageHref={pageHref}
          ariaLabel="Labels pagination"
          previousLabel="Previous"
          nextLabel="Next"
        />
      </div>
    </section>
  )
}

/** Two links rather than a menu, so each order has an address of its own. */
function LabelOrder({ current }: { current: LabelSort }) {
  return (
    <nav aria-label="Label order" className="ml-auto flex items-baseline gap-1.5 whitespace-nowrap">
      <span className="text-muted-foreground">Order:</span>
      {LABEL_ORDERS.map(({ sort, text }, i) => (
        <span key={sort} className="flex items-baseline gap-1.5">
          {i > 0 && (
            <span aria-hidden="true" className="text-muted-foreground">
              ·
            </span>
          )}
          <Link
            href={labelOrderHref(sort)}
            scroll={false}
            aria-current={sort === current ? 'true' : undefined}
            className={cn(navLinkClass, 'py-[13px] sm:py-0', sort === current && navCurrentClass)}
          >
            {text}
          </Link>
        </span>
      ))}
    </nav>
  )
}
