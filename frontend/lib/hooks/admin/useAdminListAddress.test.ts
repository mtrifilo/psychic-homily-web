import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { renderHook } from '@testing-library/react'

const { nav } = vi.hoisted(() => ({ nav: { pathname: '' } }))
vi.mock('next/navigation', () => ({
  useRouter: () => ({}),
  usePathname: () => nav.pathname,
  useSearchParams: () => new URLSearchParams(window.location.search),
}))

import { useAdminListAddress } from './useAdminListAddress'

const at = (href: string) => {
  History.prototype.replaceState.call(window.history, null, '', href)
  nav.pathname = window.location.pathname
  return renderHook(() => useAdminListAddress()).result.current
}

describe('useAdminListAddress', () => {
  let push: ReturnType<typeof vi.spyOn>
  let replace: ReturnType<typeof vi.spyOn>
  beforeEach(() => {
    push = vi.spyOn(window.history, 'pushState')
    replace = vi.spyOn(window.history, 'replaceState')
  })
  afterEach(() => {
    vi.restoreAllMocks()
    window.history.replaceState(null, '', '/')
  })

  it.each([
    ['the console', '/admin?tab=users&page=3', '/admin?tab=users&page=4', '/admin?tab=users&venue=9'],
    ['its own route', '/admin/users?page=3', '/admin/users?page=4', '/admin/users?venue=9'],
  ])('stays inside %s', (_, href, nextPage, filtered) => {
    const address = at(href)
    expect(address).toMatchObject({ page: 3, offset: 100 })
    expect(address.pageHref(4)).toBe(nextPage)

    address.setFilters({ venue: '9' })
    expect(push).toHaveBeenCalledExactlyOnceWith(null, '', filtered)
  })

  it('leaves the filters it was not given and removes the empty ones', () => {
    at('/admin/x?source=user&venue=9&page=2').setFilters({ venue: '' })
    expect(push).toHaveBeenCalledExactlyOnceWith(null, '', '/admin/x?source=user')
  })

  it('adds up changes made before the page renders again', () => {
    const address = at('/admin?tab=pending-shows')
    address.setFilters({ source: 'user' })
    address.setFilters({ venue: '9' })
    expect(push).toHaveBeenLastCalledWith(null, '', '/admin?tab=pending-shows&source=user&venue=9')
  })

  it('replaces the address when asked, so typing adds no step to Back', () => {
    at('/admin?tab=releases&page=2').setFilters({ search: 'kid' }, { replace: true })
    expect(replace).toHaveBeenCalledExactlyOnceWith(null, '', '/admin?tab=releases&search=kid')
    expect(push).not.toHaveBeenCalled()
  })

  it('writes nothing once another page is in the address', () => {
    const address = at('/admin?tab=releases')
    History.prototype.replaceState.call(window.history, null, '', '/artists')
    address.setFilters({ search: 'kid' }, { replace: true })
    expect(replace).not.toHaveBeenCalled()
  })
})
