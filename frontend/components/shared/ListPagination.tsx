'use client'

import { Pagination, type PaginationProps } from './Pagination'
import { clampToPageCount, LIST_PAGE_SIZE } from './paginationChrome'

type ListPaginationProps = Pick<
  PaginationProps,
  'pageHref' | 'ariaLabel' | 'previousLabel' | 'nextLabel'
> & {
  page: number
  /** Rows across every page. Renders nothing when they fit on one. */
  total: number
}

/** The shared pager under a public list that pages by `?page=` (`useListPage`). */
export function ListPagination({ page, total, ...props }: ListPaginationProps) {
  const totalPages = Math.ceil(total / LIST_PAGE_SIZE)
  const end = clampToPageCount(page, totalPages) * LIST_PAGE_SIZE
  return (
    <Pagination
      currentPage={page}
      totalPages={totalPages}
      captionRange={{ start: end - LIST_PAGE_SIZE + 1, end: Math.min(end, total), total }}
      onNavigate={() => window.scrollTo({ top: 0, behavior: 'smooth' })}
      className="mt-1 sm:mt-3"
      {...props}
    />
  )
}
