import { describe, it, expect, vi, beforeEach } from 'vitest'
import { Activity, createContext, use, useSyncExternalStore } from 'react'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { renderWithProviders } from '@/test/utils'
import { clientWithAppDefaults, deferred } from '@/test/inflightOrdering'
import type { ArtistGraph, ArtistGraphNode } from '../types'

// The state the graph dialog keeps while the center moves: the breadcrumb
// trail, the resolved slugs and the spoken announcement. The router is an
// in-memory history and the queries are the real ones over a hand-settled API,
// so back, forward, late answers and reopening behave as they do on the page.
// As in the app, the search params reach the page through a context, so a page
// the router keeps hidden renders with the address of the page in front of it.

const nav = vi.hoisted(() => {
  let entries: string[] = ['']
  let index = 0
  const listeners = new Set<() => void>()
  const notify = () => listeners.forEach(listener => listener())
  return {
    reset(search: string) {
      entries = [search]
      index = 0
    },
    push(url: string) {
      entries = [...entries.slice(0, index + 1), url.split('?')[1] ?? '']
      index = entries.length - 1
      notify()
    },
    go(delta: number) {
      index += delta
      notify()
    },
    subscribe(listener: () => void) {
      listeners.add(listener)
      return () => {
        listeners.delete(listener)
      }
    },
    search: () => entries[index],
  }
})
const AddressContext = createContext('')
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: nav.push, replace: nav.push }),
  usePathname: () => '/artists/a1',
  useSearchParams: () => new URLSearchParams(use(AddressContext)),
}))

const api = vi.hoisted(() => ({
  requests: [] as string[],
  held: new Map<string, Promise<void>>(),
  respond: (() => undefined) as (path: string) => unknown,
}))
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  apiRequest: async (url: string) => {
    const path = url.slice(url.indexOf('/artists/'))
    api.requests.push(path)
    await api.held.get(path)
    return api.respond(path)
  },
}))

interface CanvasProps {
  data: ArtistGraph
  onRecenter: (node: { id: number; slug: string; name: string }) => void
}
let canvas: CanvasProps
vi.mock('./ArtistGraph', () => ({
  ArtistGraphVisualization: (props: CanvasProps) => {
    canvas = props
    return <div data-testid="canvas">{props.data.center.name}</div>
  },
}))
vi.mock('@/features/auth', () => ({
  useIsAuthenticated: () => ({ user: null, isAuthenticated: false }),
}))

import { ArtistGraphDialog } from './RelatedArtists'

const artist = (id: number): ArtistGraphNode => ({
  id,
  name: `Artist ${id}`,
  slug: `a${id}`,
  upcoming_show_count: 0,
})

function graphOf(centerId: number): ArtistGraph {
  const neighbours = [1, 2, 3, 4].filter(id => id !== centerId)
  return {
    center: artist(centerId),
    nodes: neighbours.map(artist),
    links: neighbours.map(id => ({
      source_id: centerId,
      target_id: id,
      type: 'similar',
      score: 0.5,
      votes_up: 0,
      votes_down: 0,
    })),
    user_votes: {},
  }
}

/** Hold one path's answer; the returned function lets it through. */
function hold(path: string) {
  const { promise, resolve } = deferred<void>()
  api.held.set(path, promise)
  return () => act(async () => resolve())
}

function Page({ open, hidden = false }: { open: boolean; hidden?: boolean }) {
  return (
    <AddressContext value={useSyncExternalStore(nav.subscribe, nav.search)}>
      <Activity mode={hidden ? 'hidden' : 'visible'}>
        <ArtistGraphDialog
          artistId={1}
          artistSlug="a1"
          artistName="Artist 1"
          open={open}
          onOpenChange={() => {}}
        />
      </Activity>
    </AddressContext>
  )
}

function openDialog(search = '') {
  nav.reset(search)
  // The app's own cache times: a visited slug is only free to return to
  // because its answer outlives the visit.
  const queryClient = clientWithAppDefaults()
  const view = renderWithProviders(<Page open />, { queryClient })
  return {
    setOpen: (open: boolean) => view.rerender(<Page open={open} />),
    setHidden: (hidden: boolean) => view.rerender(<Page open hidden={hidden} />),
  }
}

const centeredOn = (id: number) =>
  waitFor(() =>
    expect(screen.getByTestId('canvas')).toHaveTextContent(`Artist ${id}`),
  )
const recenter = async (id: number) => {
  act(() => canvas.onRecenter(artist(id)))
  await centeredOn(id)
}
const go = async (delta: number, id: number) => {
  act(() => nav.go(delta))
  await centeredOn(id)
}
const chips = () => {
  const bar = screen.queryByRole('navigation', { name: 'Graph traversal history' })
  return bar
    ? within(bar).getAllByTitle(/^Re-center on/).map(chip => chip.textContent)
    : []
}
const centerMessage = (id: number) =>
  `Graph now centered on Artist ${id}. 3 related artists shown.`

beforeEach(() => {
  api.requests.length = 0
  api.held.clear()
  api.respond = path => {
    const graph = path.match(/^\/artists\/(\d+)\/graph/)
    if (graph) return graphOf(Number(graph[1]))
    // Like the API, answers a slug or a number with the same artist.
    return artist(Number(path.match(/^\/artists\/a?(\d+)$/)![1]))
  }
})

describe('graph dialog breadcrumb trail', () => {
  it('drops the artists after the one browser back lands on, for good', async () => {
    openDialog()
    await centeredOn(1)
    await recenter(2)
    await recenter(3)
    await recenter(4)
    expect(chips()).toEqual(['Artist 1', 'Artist 2', 'Artist 3'])

    await go(-1, 3)
    expect(chips()).toEqual(['Artist 1', 'Artist 2'])

    // Forward does not bring back what the step back dropped.
    await go(1, 4)
    expect(chips()).toEqual(['Artist 1', 'Artist 2'])
  })

  it('clears the trail when back reaches the page artist', async () => {
    openDialog()
    await centeredOn(1)
    await recenter(2)
    await recenter(3)
    await go(-2, 1)
    expect(chips()).toEqual([])

    await go(2, 3)
    expect(chips()).toEqual(['Artist 1'])
  })

  it('keeps the trail when the dialog is closed and reopened', async () => {
    const { setOpen } = openDialog()
    await centeredOn(1)
    await recenter(2)
    await recenter(3)

    setOpen(false)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    setOpen(true)
    await centeredOn(3)
    expect(chips()).toEqual(['Artist 1', 'Artist 2'])
  })

  it('trims on reopening when the address moved back while closed', async () => {
    const { setOpen } = openDialog()
    await centeredOn(1)
    await recenter(2)
    await recenter(3)
    await recenter(4)

    setOpen(false)
    act(() => nav.go(-1))
    setOpen(true)
    await centeredOn(3)
    expect(chips()).toEqual(['Artist 1', 'Artist 2'])
  })
})

describe('graph dialog on a page the reader left and came back to', () => {
  it('keeps the trail', async () => {
    const { setHidden } = openDialog()
    await centeredOn(1)
    await recenter(2)
    await recenter(3)

    setHidden(true)
    act(() => nav.push('/artists/a9'))
    act(() => nav.go(-1))
    setHidden(false)
    await centeredOn(3)
    expect(chips()).toEqual(['Artist 1', 'Artist 2'])
  })
})

describe('graph dialog center from the address', () => {
  it('waits for a late slug answer and asks for the slug only once', async () => {
    const releaseArtist = hold('/artists/a2')
    openDialog('center=a2')
    expect(screen.queryByTestId('canvas')).not.toBeInTheDocument()
    expect(api.requests).toEqual(['/artists/a2'])

    await releaseArtist()
    await centeredOn(2)
    expect(chips()).toEqual(['Artist 1'])

    await recenter(3)
    act(() => nav.go(-1))
    // The return is immediate: no loader between the two centers.
    expect(screen.getByTestId('canvas')).toHaveTextContent('Artist 2')
    expect(api.requests).toEqual([
      '/artists/a2',
      '/artists/2/graph',
      '/artists/3/graph',
    ])
  })

  it('returns by breadcrumb at once to a center the address named by number', async () => {
    openDialog('center=2')
    await centeredOn(2)
    await recenter(3)

    fireEvent.click(screen.getByTitle('Re-center on Artist 2'))
    expect(screen.getByTestId('canvas')).toHaveTextContent('Artist 2')
    expect(api.requests).not.toContain('/artists/a2')
  })

  it('never asks for the slug of a clicked artist, even after reopening', async () => {
    const { setOpen } = openDialog()
    await centeredOn(1)
    await recenter(2)
    setOpen(false)
    setOpen(true)
    await centeredOn(2)
    expect(api.requests).toEqual(['/artists/1/graph', '/artists/2/graph'])
  })
})

describe('graph dialog center announcement', () => {
  const liveRegion = () => document.querySelector('[aria-live="polite"][aria-atomic="true"]')!

  it('speaks each new center only once its graph has arrived', async () => {
    openDialog()
    await centeredOn(1)
    expect(liveRegion()).toHaveTextContent(centerMessage(1))

    const releaseGraph = hold('/artists/2/graph')
    act(() => canvas.onRecenter(artist(2)))
    expect(screen.queryByText(centerMessage(2))).not.toBeInTheDocument()
    await releaseGraph()
    await centeredOn(2)
    expect(liveRegion()).toHaveTextContent(centerMessage(2))
  })

  it('keeps the filter message, center and trail when a filter refetches', async () => {
    openDialog()
    await centeredOn(1)
    await recenter(2)
    await recenter(3)

    fireEvent.click(screen.getByRole('button', { name: 'Festival co-lineup' }))
    await waitFor(() =>
      expect(api.requests.at(-1)).toMatch(/^\/artists\/3\/graph\?types=/),
    )
    await centeredOn(3)
    expect(liveRegion()).toHaveTextContent('Festival co-lineup connections shown.')
    expect(chips()).toEqual(['Artist 1', 'Artist 2'])
  })

  it('writes the message into a region already on the page, as screen readers need', async () => {
    const changed: Node[] = []
    const observer = new MutationObserver(records => {
      for (const record of records) changed.push(record.target)
    })
    observer.observe(document.body, {
      childList: true,
      characterData: true,
      subtree: true,
    })
    openDialog()
    await centeredOn(1)
    await waitFor(() => expect(changed).toContain(liveRegion()))
    observer.disconnect()
  })
})
