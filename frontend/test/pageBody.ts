import { Suspense, isValidElement, type JSX, type ReactElement } from 'react'

/**
 * The `<Suspense>` a page route renders its body under: the element the page
 * returns, or the first `<Suspense>` reached through host elements (`div`,
 * `main`) that each wrap one child. Throws when there is none, so a test
 * cannot silently assert on a page that awaits outside any boundary.
 */
function pageBoundary<P>(
  page: (props: P) => ReactElement,
  props: P
): ReactElement {
  let element: unknown = page(props)
  while (
    isValidElement(element) &&
    typeof element.type === 'string' &&
    isValidElement((element.props as { children?: unknown }).children)
  ) {
    element = (element.props as { children: unknown }).children
  }
  if (!isValidElement(element) || element.type !== Suspense) {
    throw new Error(
      'pageBody: the page must render its body under a top-level <Suspense>'
    )
  }
  return element
}

/**
 * The async body a page route renders under its top-level `<Suspense>`.
 *
 * Such a page renders `<Suspense fallback>{<Body {...props} />}</Suspense>`;
 * server tests assert on what the body returns or throws, so this calls the
 * body component directly with the props the page passed it. Throws when the
 * page does not have that shape, so a test cannot silently assert on the
 * boundary instead of the body.
 */
export function pageBody<P>(page: (props: P) => ReactElement) {
  return async (props: P): Promise<JSX.Element> => {
    const body = (pageBoundary(page, props).props as { children?: unknown })
      .children
    if (!isValidElement(body) || typeof body.type !== 'function') {
      throw new Error(
        'pageBody: the page must render <Suspense> wrapping one body component'
      )
    }
    const renderBody = body.type as (bodyProps: unknown) => Promise<JSX.Element>
    return renderBody(body.props)
  }
}

/** The fallback of the `<Suspense>` a page route renders its body under. */
export function pageFallback<P>(
  page: (props: P) => ReactElement,
  props: P
): ReactElement {
  const { fallback } = pageBoundary(page, props).props as { fallback?: unknown }
  if (!isValidElement(fallback)) {
    throw new Error('pageFallback: the page boundary has no fallback element')
  }
  return fallback
}

/** Visits every element in a tree, through every element-valued prop. */
function visitElements(
  value: unknown,
  visit: (element: ReactElement, parent: ReactElement | null) => void,
  parent: ReactElement | null = null
): void {
  if (Array.isArray(value)) {
    value.forEach(item => visitElements(item, visit, parent))
    return
  }
  if (!isValidElement(value)) return
  visit(value, parent)
  Object.values(value.props as Record<string, unknown>).forEach(prop =>
    visitElements(prop, visit, value)
  )
}

/**
 * Every `<Suspense>` element in a returned tree, with its fallback and its
 * child, so a test can pin which element an inner boundary wraps and that it
 * reuses the page's spinner.
 */
export function suspenseBoundariesIn(
  tree: unknown
): Array<{ fallback: unknown; child: unknown }> {
  const found: Array<{ fallback: unknown; child: unknown }> = []
  visitElements(tree, element => {
    if (element.type !== Suspense) return
    const { fallback, children } = element.props as {
      fallback?: unknown
      children?: unknown
    }
    found.push({ fallback, child: children })
  })
  return found
}

/**
 * Every async function component ELEMENT in a returned tree, with whether it
 * is the direct child of a `<Suspense>`. Every element-valued prop is walked,
 * not only `children`: a component passed as a prop (a fallback, a slot)
 * renders where it lands as well. Sync components are not called, so an async
 * component that a sync server component renders internally is not seen.
 */
export function asyncComponentsIn(
  tree: unknown
): Array<{ name: string; directlyUnderSuspense: boolean }> {
  const found: Array<{ name: string; directlyUnderSuspense: boolean }> = []
  visitElements(tree, (element, parent) => {
    const { type } = element
    if (typeof type === 'function' && type.constructor.name === 'AsyncFunction') {
      found.push({
        name: type.name,
        directlyUnderSuspense:
          parent?.type === Suspense &&
          (parent.props as { children?: unknown }).children === element,
      })
    }
  })
  return found
}
