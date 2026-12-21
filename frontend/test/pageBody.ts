import type { ReactElement } from 'react'

/**
 * The async body a page route renders under its top-level `<Suspense>`.
 *
 * Such a page returns `<Suspense fallback>{<Body {...props} />}</Suspense>`;
 * server tests assert on what the body returns or throws, so this calls the
 * body component directly with the props the page passed it.
 */
export function pageBody<P>(page: (props: P) => ReactElement) {
  return async (props: P): Promise<React.JSX.Element> => {
    const boundary = page(props)
    const body = (boundary.props as { children: ReactElement }).children
    const renderBody = body.type as (bodyProps: unknown) => Promise<React.JSX.Element>
    return renderBody(body.props)
  }
}
