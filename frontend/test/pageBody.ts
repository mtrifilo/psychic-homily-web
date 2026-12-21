import { Suspense, isValidElement, type JSX, type ReactElement } from 'react'

/**
 * The async body a page route renders under its top-level `<Suspense>`.
 *
 * Such a page returns `<Suspense fallback>{<Body {...props} />}</Suspense>`;
 * server tests assert on what the body returns or throws, so this calls the
 * body component directly with the props the page passed it. Throws when the
 * page does not have that shape, so a test cannot silently assert on the
 * boundary instead of the body.
 */
export function pageBody<P>(page: (props: P) => ReactElement) {
  return async (props: P): Promise<JSX.Element> => {
    const boundary = page(props)
    const body = (boundary.props as { children?: unknown }).children
    if (
      boundary.type !== Suspense ||
      !isValidElement(body) ||
      typeof body.type !== 'function'
    ) {
      throw new Error(
        'pageBody: the page must return <Suspense> wrapping one body component'
      )
    }
    const renderBody = body.type as (bodyProps: unknown) => Promise<JSX.Element>
    return renderBody(body.props)
  }
}
