import { describe, it, expect, vi } from 'vitest'
import { Suspense, type ReactElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'

vi.mock('@/features/requests/components', () => ({
  RequestDetail: (): null => null,
}))

import RequestPage from './page'
import { RequestDetail } from '@/features/requests/components'
import { PageLoadingFallback } from '@/components/shared/PageLoadingFallback'
import { pageBody } from '@/test/pageBody'

const RequestPageBody = pageBody(RequestPage)

const params = (id: string) => Promise.resolve({ id })

describe('requests/[id] page', () => {
  it('streams the body under a boundary whose fallback is the page spinner', () => {
    const route = RequestPage({ params: params('7') })

    expect(route.type).toBe(Suspense)
    const { fallback } = route.props as { fallback: ReactElement }
    expect(renderToStaticMarkup(fallback)).toBe(
      renderToStaticMarkup(<PageLoadingFallback />)
    )
  })

  it('hands a valid id to the request detail under its own boundary', async () => {
    const body = await RequestPageBody({ params: params('7') })

    expect(body.type).toBe(Suspense)
    const detail = (body.props as { children: ReactElement }).children
    expect(detail.type).toBe(RequestDetail)
    expect(detail.props).toEqual({ requestId: 7 })
  })

  it.each(['abc', '0', '-3'])('answers the id %p as an invalid request', async id => {
    const body = await RequestPageBody({ params: params(id) })

    expect(renderToStaticMarkup(body)).toContain('Invalid Request')
  })
})
