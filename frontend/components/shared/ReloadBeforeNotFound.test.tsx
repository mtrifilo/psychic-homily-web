import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useInsertionEffect } from 'react'
import { act, render, screen } from '@testing-library/react'
import { renderToString } from 'react-dom/server'
import { hydrateRoot } from 'react-dom/client'
import { ReloadBeforeNotFound } from './ReloadBeforeNotFound'
import { reloadPage } from './pageReload'

vi.mock('./pageReload', () => ({ reloadPage: vi.fn() }))

const notFound = (
  <ReloadBeforeNotFound>
    <p>Page not found</p>
  </ReloadBeforeNotFound>
)

/** The document was loaded at `path`; the current URL is set separately. */
function documentLoadedAt(path: string | null): void {
  vi.spyOn(performance, 'getEntriesByType').mockReturnValue(
    path === null
      ? []
      : ([{ name: `http://localhost${path}` }] as unknown as PerformanceEntryList)
  )
}

function currentPath(path: string): void {
  window.history.replaceState(null, '', path)
}

describe('ReloadBeforeNotFound', () => {
  beforeEach(() => {
    vi.mocked(reloadPage).mockClear()
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('reloads when a client-side navigation reached the not-found', () => {
    // The not-found may be a replay from the router cache of a render taken
    // while the backend was failing, such as a full prefetch.
    documentLoadedAt('/artists')
    currentPath('/artists/one')

    render(notFound)

    expect(reloadPage).toHaveBeenCalledTimes(1)
    expect(screen.queryByText('Page not found')).not.toBeInTheDocument()
  })

  it('shows not found without reloading on the page the reload loaded', () => {
    documentLoadedAt('/artists/one')
    currentPath('/artists/one')

    render(notFound)

    expect(reloadPage).not.toHaveBeenCalled()
    expect(screen.getByText('Page not found')).toBeInTheDocument()
  })

  it('shows not found without reloading when the browser is offline', () => {
    documentLoadedAt('/artists')
    currentPath('/artists/one')
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false)

    render(notFound)

    expect(reloadPage).not.toHaveBeenCalled()
    expect(screen.getByText('Page not found')).toBeInTheDocument()
  })

  it('shows not found without reloading when there is no navigation entry', () => {
    documentLoadedAt(null)
    currentPath('/artists/one')

    render(notFound)

    expect(reloadPage).not.toHaveBeenCalled()
    expect(screen.getByText('Page not found')).toBeInTheDocument()
  })

  it('does not reload when a page loaded at this path hydrates server HTML', async () => {
    // Hydration renders the server snapshot (the spinner) first; the
    // decision must still see that the document was loaded here.
    documentLoadedAt('/artists/one')
    currentPath('/artists/one')
    const container = document.createElement('div')
    container.innerHTML = renderToString(notFound)
    document.body.appendChild(container)

    const root = await act(async () => hydrateRoot(container, notFound))

    try {
      expect(reloadPage).not.toHaveBeenCalled()
      expect(container.textContent).toContain('Page not found')
    } finally {
      act(() => root.unmount())
      container.remove()
    }
  })

  it('decides from the URL after the navigation commits, not during its render', () => {
    // A client-side navigation renders the not-found while the URL is still
    // the previous page's; the router moves the URL at commit.
    documentLoadedAt('/artists')
    currentPath('/artists')
    function MovesUrlAtCommit() {
      useInsertionEffect(() => currentPath('/artists/one'), [])
      return null
    }

    const notFoundRenders = vi.fn()
    function NotFoundText() {
      notFoundRenders()
      return <p>Page not found</p>
    }

    render(
      <>
        <MovesUrlAtCommit />
        <ReloadBeforeNotFound>
          <NotFoundText />
        </ReloadBeforeNotFound>
      </>
    )

    expect(reloadPage).toHaveBeenCalledTimes(1)
    expect(notFoundRenders).not.toHaveBeenCalled()
  })

  it('server-renders a spinner, not the not-found text', () => {
    const html = renderToString(notFound)

    expect(html).toContain('animate-spin')
    expect(html).not.toContain('Page not found')
  })
})
