'use client'

import { useTransition } from 'react'
import { usePathname, useRouter, useSearchParams } from 'next/navigation'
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
  const router = useRouter()
  const pathname = usePathname()
  const searchParams = useSearchParams()
  const [isNavigating, startTransition] = useTransition()

  /**
   * Writes filters, an empty value removing its param, and starts on page one.
   * `replace` is for typing, where each pause must not add a step to Back.
   */
  const setFilters = (
    filters: Record<string, string>,
    { replace = false }: { replace?: boolean } = {}
  ) => {
    const next = new URLSearchParams(searchParams.toString())
    for (const [name, value] of Object.entries(filters)) {
      if (value) next.set(name, value)
      else next.delete(name)
    }
    const href = listPageHref(next, 1, pathname)
    startTransition(() => {
      if (replace) router.replace(href, { scroll: false })
      else router.push(href, { scroll: false })
    })
  }

  return { ...useListPage(pathname), searchParams, setFilters, isNavigating }
}
