import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import { hydrateRoot } from 'react-dom/client'
import { renderToString } from 'react-dom/server'
import { RELOAD_COOLDOWN_MS, ReloadBeforeNotFound } from './ReloadBeforeNotFound'
import { reloadPage } from './pageReload'

vi.mock('./pageReload', () => ({ reloadPage: vi.fn() }))

const notFound = (
  <ReloadBeforeNotFound>
    <p>Page not found</p>
  </ReloadBeforeNotFound>
)

describe('ReloadBeforeNotFound', () => {
  beforeEach(() => {
    sessionStorage.clear()
    vi.mocked(reloadPage).mockClear()
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(Date.UTC(2026, 11, 22, 12))
    window.history.replaceState(null, '', '/artists/one')
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('reloads the page instead of showing not found the first time', () => {
    // The not-found result may be a replay from the router cache of a render
    // taken while the backend was failing, such as a full prefetch.
    render(notFound)

    expect(reloadPage).toHaveBeenCalledTimes(1)
    expect(screen.queryByText('Page not found')).not.toBeInTheDocument()
  })

  it('shows not found when the reloaded page is not found again', () => {
    render(notFound).unmount()
    vi.mocked(reloadPage).mockClear()

    render(notFound)

    expect(reloadPage).not.toHaveBeenCalled()
    expect(screen.getByText('Page not found')).toBeInTheDocument()
  })

  it('reloads again once the cooldown has passed', () => {
    render(notFound).unmount()
    vi.mocked(reloadPage).mockClear()
    vi.setSystemTime(Date.now() + RELOAD_COOLDOWN_MS)

    render(notFound)

    expect(reloadPage).toHaveBeenCalledTimes(1)
  })

  it('reloads for a different path within the cooldown', () => {
    render(notFound).unmount()
    vi.mocked(reloadPage).mockClear()
    window.history.replaceState(null, '', '/artists/two')

    render(notFound)

    expect(reloadPage).toHaveBeenCalledTimes(1)
  })

  it('shows not found without reloading when session storage fails', () => {
    const getItem = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('storage disabled')
    })

    render(notFound)

    expect(reloadPage).not.toHaveBeenCalled()
    expect(screen.getByText('Page not found')).toBeInTheDocument()
    getItem.mockRestore()
  })

  it('shows not found without reloading when the reload cannot be recorded', () => {
    const setItem = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('quota exceeded')
    })

    render(notFound)

    expect(reloadPage).not.toHaveBeenCalled()
    expect(screen.getByText('Page not found')).toBeInTheDocument()
    setItem.mockRestore()
  })

  it('keeps showing not found when it re-renders after the cooldown', () => {
    render(notFound).unmount()
    vi.mocked(reloadPage).mockClear()
    const { rerender } = render(notFound)
    vi.setSystemTime(Date.now() + RELOAD_COOLDOWN_MS + 1000)

    rerender(
      <ReloadBeforeNotFound>
        <p>Page not found</p>
      </ReloadBeforeNotFound>
    )

    expect(reloadPage).not.toHaveBeenCalled()
    expect(screen.getByText('Page not found')).toBeInTheDocument()
  })

  it('does not reload again when the reloaded page hydrates server HTML', async () => {
    // The reloaded document's server HTML is the spinner; hydration renders
    // that first, and the decision must still see the recorded reload.
    render(notFound).unmount()
    vi.mocked(reloadPage).mockClear()
    const container = document.createElement('div')
    container.innerHTML = renderToString(notFound)
    document.body.appendChild(container)

    await act(async () => {
      hydrateRoot(container, notFound)
    })

    expect(reloadPage).not.toHaveBeenCalled()
    expect(container.textContent).toContain('Page not found')
    container.remove()
  })

  it('server-renders a spinner, not the not-found text', () => {
    const html = renderToString(notFound)

    expect(html).toContain('animate-spin')
    expect(html).not.toContain('Page not found')
  })
})
