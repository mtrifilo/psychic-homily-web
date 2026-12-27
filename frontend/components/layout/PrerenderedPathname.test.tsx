import { act } from 'react'
import { hydrateRoot } from 'react-dom/client'
import { renderToString } from 'react-dom/server'
import { usePathname } from 'next/navigation'
import { PathnameContext } from 'next/dist/shared/lib/hooks-client-context.shared-runtime'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PrerenderedPathname } from './PrerenderedPathname'

// The global test setup replaces next/navigation; this file is about the real
// hook reading the context.
vi.unmock('next/navigation')

function Shell() {
  const pathname = usePathname()
  return (
    <>
      {!pathname.startsWith('/admin') && <nav>rail</nav>}
      <a href={`/auth?returnTo=${pathname}`}>sign in</a>
    </>
  )
}

const documentAt = (pathname: string) => (
  <PathnameContext.Provider value={pathname}>
    <PrerenderedPathname>
      <Shell />
    </PrerenderedPathname>
  </PathnameContext.Provider>
)

describe('PrerenderedPathname', () => {
  afterEach(() => {
    document.body.innerHTML = ''
  })

  it.each([
    ['/artists/nobody', 'rail'],
    ['/admin/nothing', undefined],
  ])('hydrates the one prerendered document at %s, then shows that path', async (requested, rail) => {
    const container = document.createElement('div')
    document.body.append(container)
    container.innerHTML = renderToString(documentAt('/_not-found'))
    const serverLink = container.querySelector('a')
    const recovered = vi.fn()

    const root = await act(async () =>
      hydrateRoot(container, documentAt(requested), { onRecoverableError: recovered })
    )

    expect(recovered).not.toHaveBeenCalled()
    expect(container.querySelector('a')).toBe(serverLink)
    expect(serverLink?.getAttribute('href')).toBe(`/auth?returnTo=${requested}`)
    expect(container.querySelector('nav')?.textContent).toBe(rail)
    await act(async () => root.unmount())
  })
})
