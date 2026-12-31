import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderHook } from '@testing-library/react'

const { replace, nav } = vi.hoisted(() => ({
  replace: vi.fn(),
  nav: { params: new URLSearchParams() },
}))
vi.mock('next/navigation', () => ({
  useRouter: () => ({ replace }),
  useSearchParams: () => nav.params,
}))

import { useLastPageRedirect, useListPage } from './useListPage'

const pageOf = (search: string, maxPage?: number) => {
  nav.params = new URLSearchParams(search)
  return renderHook(() => useListPage('/list', maxPage)).result.current
}

describe('useListPage', () => {
  it.each([
    ['', 1],
    ['page=', 1],
    ['page=abc', 1],
    ['page=0', 1],
    ['page=-4', 1],
    ['page=3', 3],
  ])('reads %j as page %i', (search, page) => {
    expect(pageOf(search)).toMatchObject({ page, offset: (page - 1) * 50 })
  })

  it('reads a page past the bound as the bound', () => {
    expect(pageOf('page=999', 201)).toMatchObject({ page: 201, offset: 10_000 })
    // Never an offset the API answers 422 to.
    expect(String(pageOf('page=99999999999999999999').offset)).toMatch(/^\d+$/)
  })

  it('links every other page with the params on screen, and page one bare', () => {
    const { pageHref } = pageOf('tag=doom&page=3')
    expect(pageHref(4)).toBe('/list?tag=doom&page=4')
    expect(pageHref(1)).toBe('/list?tag=doom')
  })
})

describe('useLastPageRedirect', () => {
  beforeEach(() => replace.mockClear())
  const href = (page: number) => `/list?page=${page}`
  const redirect = (page: number, total?: number, isPlaceholderData = false) =>
    renderHook(() =>
      useLastPageRedirect(
        page,
        { data: total === undefined ? undefined : { total }, isPlaceholderData },
        href
      )
    ).result.current

  it('sends a page past the end to the last one', () => {
    expect(redirect(9, 124)).toBe(true)
    expect(replace).toHaveBeenCalledExactlyOnceWith('/list?page=3', { scroll: false })
  })

  it('sends any later page of an empty list to page one', () => {
    expect(redirect(2, 0)).toBe(true)
    expect(replace).toHaveBeenCalledExactlyOnceWith('/list?page=1', { scroll: false })
  })

  it.each([
    [3, 124],
    [1, 0],
    [9, undefined],
  ])('leaves page %s of %s rows alone', (page, total) => {
    expect(redirect(page, total)).toBe(false)
    expect(replace).not.toHaveBeenCalled()
  })

  it('holds until the last page has been read, not only until its address is set', () => {
    type Props = { page: number; isPlaceholderData: boolean }
    const { result, rerender } = renderHook(
      ({ page, isPlaceholderData }: Props) =>
        useLastPageRedirect(page, { data: { total: 124 }, isPlaceholderData }, href),
      { initialProps: { page: 9, isPlaceholderData: false } }
    )
    expect(result.current).toBe(true)
    // Page 3 is on its way; the rows on screen are still page 9's none.
    rerender({ page: 3, isPlaceholderData: true })
    expect(result.current).toBe(true)
    rerender({ page: 3, isPlaceholderData: false })
    expect(result.current).toBe(false)
    // An ordinary page change afterwards is no correction.
    rerender({ page: 2, isPlaceholderData: true })
    expect(result.current).toBe(false)
  })

  it("never acts on another query's total", () => {
    expect(redirect(9, 124, true)).toBe(false)
    expect(replace).not.toHaveBeenCalled()
  })
})
