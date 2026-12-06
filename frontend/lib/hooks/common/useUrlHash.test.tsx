import { describe, it, expect, afterEach, beforeEach, vi } from 'vitest'
import { render, renderHook, screen, act } from '@testing-library/react'
import { Activity, createElement, useInsertionEffect } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { useUrlHash, GRAPH_HASH } from './useUrlHash'

/**
 * Set `window.location.hash` and fire the `hashchange` event the hook
 * subscribes to. jsdom updates `location.hash` synchronously but does NOT
 * auto-dispatch `hashchange`, so we dispatch it ourselves.
 */
function setHash(hash: string): void {
  window.location.hash = hash
  window.dispatchEvent(new HashChangeEvent('hashchange'))
}

describe('useUrlHash', () => {
  afterEach(() => {
    // Reset the shared jsdom location between tests so hash state doesn't leak.
    window.location.hash = ''
  })

  it('returns "" on the server (getServerSnapshot)', () => {
    // useSyncExternalStore calls getServerSnapshot during server rendering.
    // renderToStaticMarkup exercises that path without touching jsdom's
    // window.location, so the "" server snapshot is what gets serialized.
    function Probe() {
      return createElement('span', null, `[${useUrlHash()}]`)
    }
    const html = renderToStaticMarkup(createElement(Probe))
    expect(html).toBe('<span>[]</span>')
  })

  it('reads the current hash on the client (getSnapshot)', () => {
    window.location.hash = GRAPH_HASH
    const { result } = renderHook(() => useUrlHash())
    expect(result.current).toBe(GRAPH_HASH)
  })

  it('updates the value when a hashchange event fires', () => {
    const { result } = renderHook(() => useUrlHash())
    expect(result.current).toBe('')

    act(() => {
      setHash(GRAPH_HASH)
    })
    expect(result.current).toBe(GRAPH_HASH)

    act(() => {
      setHash('#other')
    })
    expect(result.current).toBe('#other')
  })

  it('reads a fragment written without an event in the commit that shows a hidden tree again', () => {
    // The app router writes the address with pushState, which fires no
    // hashchange, in an insertion effect of the commit that shows the
    // destination page. A page React kept hidden subscribes again in that
    // same commit, after the write.
    function AddressWriter({ url }: { url: string }) {
      useInsertionEffect(() => {
        window.history.pushState(null, '', url)
      }, [url])
      return null
    }
    function Probe() {
      return <span data-testid="hash">{useUrlHash()}</span>
    }
    const tree = (url: string, mode: 'visible' | 'hidden') => (
      <>
        <AddressWriter url={url} />
        <Activity mode={mode}>
          <Probe />
        </Activity>
      </>
    )

    const { rerender } = render(tree('/inbox#row-1', 'visible'))
    expect(screen.getByTestId('hash')).toHaveTextContent('#row-1')

    rerender(tree('/', 'hidden'))
    rerender(tree('/inbox#row-2', 'visible'))
    expect(screen.getByTestId('hash')).toHaveTextContent('#row-2')

    // The same fragment as the last visit: the tree rendered in between with
    // the address that has no fragment, so React sees no change unless the
    // hook reads again.
    rerender(tree('/', 'hidden'))
    rerender(tree('/inbox#row-2', 'visible'))
    expect(screen.getByTestId('hash')).toHaveTextContent('#row-2')

    window.history.replaceState(null, '', '/')
  })

  describe('with the Navigation API', () => {
    // jsdom has no Navigation API; an EventTarget stands in for
    // `window.navigation`, which is all the hook touches.
    let navigation: EventTarget
    beforeEach(() => {
      navigation = new EventTarget()
      Object.defineProperty(window, 'navigation', {
        value: navigation,
        configurable: true,
      })
    })
    afterEach(() => {
      Reflect.deleteProperty(window, 'navigation')
      window.history.replaceState(null, '', '/')
    })

    it('reads a fragment written by pushState while it stays on screen', async () => {
      window.history.replaceState(null, '', '/venues/x')
      const { result } = renderHook(() => useUrlHash())
      expect(result.current).toBe('')

      // A link to the same page with only a new fragment: the router pushes
      // the address and fires no hashchange.
      await act(async () => {
        window.history.pushState(null, '', '/venues/x#added-2026-11-19')
        navigation.dispatchEvent(new Event('currententrychange'))
      })
      expect(result.current).toBe('#added-2026-11-19')
    })

    it('schedules nothing from inside the insertion effect that pushes', async () => {
      // The router pushes from an insertion effect, and the browser fires
      // currententrychange inside pushState.
      function Pusher({ url }: { url: string | null }) {
        useInsertionEffect(() => {
          if (url === null) return
          window.history.pushState(null, '', url)
          navigation.dispatchEvent(new Event('currententrychange'))
        }, [url])
        return null
      }
      function Probe() {
        return <span data-testid="hash">{useUrlHash()}</span>
      }
      const errors = vi.spyOn(console, 'error').mockImplementation(() => {})
      try {
        window.history.replaceState(null, '', '/venues/x')
        const { rerender } = render(
          <>
            <Pusher url={null} />
            <Probe />
          </>
        )
        await act(async () => {
          rerender(
            <>
              <Pusher url="/venues/x#added-2026-11-19" />
              <Probe />
            </>
          )
        })
        expect(screen.getByTestId('hash')).toHaveTextContent('#added-2026-11-19')
        expect(errors).not.toHaveBeenCalled()
      } finally {
        errors.mockRestore()
      }
    })

    it('removes the currententrychange listener on unmount', () => {
      const added = vi.spyOn(navigation, 'addEventListener')
      const removed = vi.spyOn(navigation, 'removeEventListener')
      const { unmount } = renderHook(() => useUrlHash())
      const listener = added.mock.calls.find(
        ([type]) => type === 'currententrychange'
      )?.[1]
      expect(listener).toBeDefined()
      unmount()
      expect(removed).toHaveBeenCalledWith('currententrychange', listener)
    })
  })

  it('removes the hashchange listener on unmount', () => {
    const { result, unmount } = renderHook(() => useUrlHash())

    act(() => {
      setHash(GRAPH_HASH)
    })
    expect(result.current).toBe(GRAPH_HASH)

    unmount()

    // After unmount the listener is gone, so a later hashchange must not
    // re-render the hook. The last value the hook reported stays put.
    act(() => {
      setHash('#after-unmount')
    })
    expect(result.current).toBe(GRAPH_HASH)
  })
})
