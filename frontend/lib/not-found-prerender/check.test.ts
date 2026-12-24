import { describe, expect, it } from 'vitest'
import { NOT_FOUND_ROUTE, notFoundPrerenderProblem } from './check'

describe('notFoundPrerenderProblem', () => {
  it('passes a fully static not-found page', () => {
    expect(notFoundPrerenderProblem({ routes: { [NOT_FOUND_ROUTE]: { renderingMode: 'STATIC' } } })).toBeNull()
  })

  it.each([
    ['a partial shell', { routes: { [NOT_FOUND_ROUTE]: { renderingMode: 'PARTIALLY_STATIC' } } }, 'PARTIALLY_STATIC'],
    ['a manifest without the route', { routes: { '/': { renderingMode: 'STATIC' } } }, 'no prerender-manifest entry'],
    ['a manifest without routes', {}, 'no prerender-manifest entry'],
    ['a renamed field', { routes: { [NOT_FOUND_ROUTE]: {} } }, 'renderingMode is "undefined"'],
  ])('refuses %s', (_what, manifest, reason) => {
    expect(notFoundPrerenderProblem(manifest)).toContain(reason)
  })
})
