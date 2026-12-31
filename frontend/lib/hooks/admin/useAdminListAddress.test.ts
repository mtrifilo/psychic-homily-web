import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, renderHook } from '@testing-library/react'

const { push, nav } = vi.hoisted(() => ({
  push: vi.fn(),
  nav: { pathname: '', params: new URLSearchParams() },
}))
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push }),
  usePathname: () => nav.pathname,
  useSearchParams: () => nav.params,
}))

import { useAdminListAddress } from './useAdminListAddress'

const at = (pathname: string, params: string) => {
  nav.pathname = pathname
  nav.params = new URLSearchParams(params)
  return renderHook(() => useAdminListAddress()).result.current
}

describe('useAdminListAddress', () => {
  beforeEach(() => push.mockClear())

  it.each([
    ['the console', '/admin', 'tab=users&page=3', '/admin?tab=users&page=4', '/admin?tab=users&venue=9'],
    ['its own route', '/admin/users', 'page=3', '/admin/users?page=4', '/admin/users?venue=9'],
  ])('stays inside %s', (_, pathname, params, nextPage, filtered) => {
    const address = at(pathname, params)
    expect(address).toMatchObject({ page: 3, offset: 100 })
    expect(address.pageHref(4)).toBe(nextPage)

    act(() => address.setFilters({ venue: '9' }))
    expect(push).toHaveBeenCalledExactlyOnceWith(filtered, { scroll: false })
  })

  it('leaves the filters it was not given and removes the empty ones', () => {
    const address = at('/admin/x', 'source=user&venue=9&page=2')
    act(() => address.setFilters({ venue: '' }))
    expect(push).toHaveBeenCalledExactlyOnceWith('/admin/x?source=user', { scroll: false })
  })
})
