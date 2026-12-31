'use client'

import { usePathname, useSearchParams } from 'next/navigation'
import { listPageHref } from '@/components/shared/paginationChrome'
import { useListPage } from '../common/useListPage'

/**
 * The page and filters of an admin list, kept in the address.
 *
 * An admin section renders inside the console (`/admin?tab=<section>`) and at
 * a route of its own (`/admin/<section>`), so every address built here keeps
 * the current path and every param it does not own, `tab` first of all.
 */
export function useAdminListAddress() {
  const pathname = usePathname()
  const searchParams = useSearchParams()

  /**
   * Writes the given filters, an empty value removing its param, and starts on
   * page one. `replace` is for typing, where each pause must not add a step to
   * Back.
   *
   * The history API and the address bar, not the router and the rendered
   * params: the write is done when this returns, so quick changes add up and
   * none lands late over another navigation.
   */
  const setFilters = (
    filters: Record<string, string | undefined>,
    { replace = false }: { replace?: boolean } = {}
  ) => {
    // Hiding a page that was left can blur its search box, which writes.
    if (window.location.pathname !== pathname) return
    const params = new URLSearchParams(window.location.search)
    for (const [name, value] of Object.entries(filters)) {
      if (value) params.set(name, value)
      else params.delete(name)
    }
    const href = listPageHref(params, 1, pathname)
    if (href === pathname + window.location.search) return
    if (replace) window.history.replaceState(null, '', href)
    else window.history.pushState(null, '', href)
  }

  return { ...useListPage(pathname), searchParams, setFilters }
}
