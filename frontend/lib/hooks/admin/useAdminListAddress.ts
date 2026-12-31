'use client'

import { useTransition } from 'react'
import { usePathname, useRouter, useSearchParams } from 'next/navigation'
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

  /** Writes filters, an empty value removing its param, and starts on page one. */
  const setFilters = (filters: Record<string, string>) => {
    const next = new URLSearchParams(searchParams.toString())
    next.delete('page')
    for (const [name, value] of Object.entries(filters)) {
      if (value) next.set(name, value)
      else next.delete(name)
    }
    const query = next.toString()
    startTransition(() => {
      router.push(query ? `${pathname}?${query}` : pathname, { scroll: false })
    })
  }

  return { ...useListPage(pathname), searchParams, setFilters, isNavigating }
}
