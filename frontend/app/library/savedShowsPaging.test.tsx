import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, waitFor } from '@testing-library/react'
import { onlineManager } from '@tanstack/react-query'
import { renderWithProviders, screen, within } from '@/test/utils'
import { buttonsNamed } from '@/test/buttonsNamed'
import { deferred } from '@/test/inflightOrdering'

// The page over the real saved-shows hooks and a list held by a fake server,
// so what "Load more" asks for and what the rows show are checked together.

const mockApiRequest = vi.fn()

vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))
vi.mock('next/navigation', () => ({
  usePathname: () => '/library',
  useRouter: () => ({ replace: vi.fn() }),
  useSearchParams: () => new URLSearchParams(),
  redirect: vi.fn(),
}))
vi.mock('@/lib/context/AuthContext', async () => {
  const { deriveMockAuthSignals } = await import('@/test/authFixture')
  return {
    useAuthContext: () =>
      deriveMockAuthSignals({
        authStatus: 'authenticated',
        user: { id: '1', email: 'alice@example.com', is_admin: false },
      }),
  }
})
vi.mock('@/features/collections/components/saved-shows-calendar/SavedShowsCalendarLink', () => ({
  SavedShowsCalendarLink: () => null,
}))
vi.mock('@/features/library', async importOriginal => ({
  ...(await importOriginal<typeof import('@/features/library')>()),
  LibraryTasteSidebar: () => null,
}))

import LibraryPage from './page'

type TimeFilter = 'upcoming' | 'past'
let saved: Record<TimeFilter, number[]>
let answerPage: (offset: number) => Promise<unknown> | undefined

const range = (count: number) =>
  Array.from({ length: count }, (_, index) => index + 1)

function savedShow(id: number) {
  return {
    id,
    title: `Artist ${id}`,
    slug: `show-${id}`,
    event_date: '2027-07-20T03:00:00Z',
    saved_at: '2026-07-10T12:00:00Z',
    city: 'Phoenix',
    state: 'AZ',
    artists: [{ id, name: `Artist ${id}`, slug: `artist-${id}` }],
    venues: [
      { id: 1, name: 'Hall', slug: 'hall', city: 'Phoenix', state: 'AZ', timezone: 'America/Phoenix' },
    ],
  }
}

async function handleRequest(url: string, init?: RequestInit): Promise<unknown> {
  const { pathname, searchParams } = new URL(url, 'http://test')
  if (init?.method === 'DELETE') {
    const removed = Number(pathname.split('/').pop())
    saved.upcoming = saved.upcoming.filter(id => id !== removed)
    return { success: true }
  }
  if (pathname.endsWith('/saved-shows') && searchParams.has('time_filter')) {
    const offset = Number(searchParams.get('offset'))
    const limit = Number(searchParams.get('limit'))
    await answerPage(offset)
    const ids = saved[searchParams.get('time_filter') as TimeFilter]
    return { shows: ids.slice(offset, offset + limit).map(savedShow), total: ids.length, limit, offset }
  }
  return {}
}

type SectionName = 'Upcoming' | 'Past'
// Rows and controls are read off the elements, not by role: see buttonsNamed.
function section(name: SectionName = 'Upcoming'): HTMLElement {
  const found = [...document.querySelectorAll<HTMLElement>('section[aria-labelledby]')].find(
    el => document.getElementById(el.getAttribute('aria-labelledby')!)?.textContent === name
  )
  if (!found) throw new Error(`no section labelled ${name}`)
  return found
}
const upcoming = () => within(section())
const rows = (name?: SectionName) => [...section(name).querySelectorAll('article')]
const rowNames = (name?: SectionName) => rows(name).map(row => row.getAttribute('aria-label'))
const rowCount = (name?: SectionName) => rows(name).length
const hasButton = (label: string) => buttonsNamed(section(), label).length > 0
function button(label: string, name?: SectionName): HTMLButtonElement {
  const found = buttonsNamed(section(name), label)
  if (found.length !== 1) throw new Error(`${found.length} buttons named ${label}`)
  return found[0]
}
const unsaveFirst = () =>
  fireEvent.click(buttonsNamed(section(), 'Remove from saved shows')[0])
const listRequests = () =>
  mockApiRequest.mock.calls
    .map(([url]) => String(url))
    .filter(url => url.includes('time_filter=upcoming'))

async function renderLibrary() {
  renderWithProviders(<LibraryPage />)
  await waitFor(() => expect(rowCount()).toBeGreaterThan(0))
  if (hasButton('Load more')) {
    await loadMoreReady()
  }
}

const loadMoreReady = () =>
  waitFor(() =>
    expect(button('Load more').getAttribute('aria-disabled')).toBeNull()
  )

async function loadMoreTo(count: number) {
  await loadMoreReady()
  fireEvent.click(button('Load more'))
  await waitFor(() => expect(rowCount()).toBe(count))
}

describe('Library saved shows, a page at a time', () => {
  beforeEach(() => {
    window.localStorage.removeItem('ph-library-view')
    saved = { upcoming: range(137), past: [] }
    answerPage = () => undefined
    mockApiRequest.mockReset()
    mockApiRequest.mockImplementation(handleRequest)
  })

  it('opens on four rows and appends a page per press until the list ends', async () => {
    await renderLibrary()
    expect(rowCount()).toBe(4)
    expect(upcoming().getByText('Showing 4 of 137')).toBeTruthy()
    expect(hasButton('Show fewer')).toBe(false)
    expect(listRequests()).toHaveLength(1)

    await loadMoreTo(50)
    expect(upcoming().getByText('Showing 50 of 137')).toBeTruthy()
    expect(button('Show fewer')).toBeTruthy()
    expect(listRequests()).toHaveLength(2)

    await loadMoreTo(100)
    await loadMoreTo(137)
    expect(hasButton('Load more')).toBe(false)
    expect(upcoming().queryByText(/^Showing/)).toBeNull()
    expect(button('Show fewer')).toBeTruthy()
  })

  it('returns to four rows, then shows loaded rows again without a request', async () => {
    await renderLibrary()
    await loadMoreTo(50)
    fireEvent.click(button('Show fewer'))
    expect(rowCount()).toBe(4)
    expect(document.activeElement).toBe(button('Load more'))
    expect(upcoming().getByText('Showing 4 of 137')).toBeTruthy()

    await loadMoreTo(50)
    expect(listRequests()).toHaveLength(2)
  })

  it('reopens on the loaded rows after an unsave, without a request', async () => {
    await renderLibrary()
    await loadMoreTo(50)
    unsaveFirst()
    await waitFor(() => expect(rowCount()).toBe(49))
    fireEvent.click(button('Show fewer'))
    await loadMoreReady()
    await loadMoreTo(49)
    expect(listRequests()).toHaveLength(2)
  })

  it('exposes the list, its rows and its controls by role', async () => {
    const page = deferred<void>()
    saved.upcoming = range(6)
    await renderLibrary()
    const region = within(screen.getByRole('region', { name: 'Upcoming' }))
    expect(region.getAllByRole('article')).toEqual(rows())
    expect(region.getByRole('article', { name: 'Artist 1' })).toBe(rows()[0])
    expect(region.getAllByRole('button', { name: 'Remove from saved shows' })).toHaveLength(4)

    answerPage = () => page.promise
    fireEvent.click(region.getByRole('button', { name: 'Load more' }))
    expect(await region.findByRole('button', { name: 'Loading…' })).toBeTruthy()
    page.resolve()
    expect(await region.findByRole('button', { name: 'Show fewer' })).toBeTruthy()
    expect(region.queryByRole('button', { name: 'Load more' })).toBeNull()
  })

  it('has no footer for four shows or fewer', async () => {
    saved.upcoming = range(4)
    await renderLibrary()
    expect(hasButton('Load more')).toBe(false)
    expect(upcoming().queryByText(/^Showing/)).toBeNull()
  })

  it('reads Loading… while a page loads and takes no second press', async () => {
    const page = deferred<void>()
    await renderLibrary()
    answerPage = () => page.promise
    button('Load more').focus()
    fireEvent.click(button('Load more'))

    await waitFor(() => expect(button('Loading…')).toBeTruthy())
    expect(button('Loading…').getAttribute('aria-disabled')).toBe('true')
    expect(document.activeElement).toBe(button('Loading…'))
    expect(rowCount()).toBe(4)
    fireEvent.click(button('Loading…'))
    expect(listRequests()).toHaveLength(2)

    page.resolve()
    await waitFor(() => expect(rowCount()).toBe(50))
    expect(listRequests()).toHaveLength(2)
    expect(document.activeElement?.closest('article')).toBe(
      rows()[4]
    )
  })

  it('keeps the count and drops Show fewer while an opened list loads', async () => {
    const page = deferred<void>()
    await renderLibrary()
    await loadMoreTo(50)
    answerPage = () => page.promise
    fireEvent.click(button('Load more'))
    await waitFor(() => expect(button('Loading…')).toBeTruthy())
    expect(upcoming().getByText('Showing 50 of 137')).toBeTruthy()
    expect(hasButton('Show fewer')).toBe(false)
    page.resolve()
    await waitFor(() => expect(rowCount()).toBe(100))
  })

  it('leaves focus alone when the visitor moved on during the load', async () => {
    const page = deferred<void>()
    await renderLibrary()
    answerPage = () => page.promise
    fireEvent.click(button('Load more'))
    await waitFor(() => expect(button('Loading…')).toBeTruthy())
    const tab = screen.getByRole('tab', { name: /^Shows/ })
    tab.focus()
    page.resolve()
    await waitFor(() => expect(rowCount()).toBe(50))
    expect(document.activeElement).toBe(tab)
  })

  it('keeps the rows when a page fails and retries only that page', async () => {
    await renderLibrary()
    await loadMoreTo(50)
    answerPage = () => Promise.reject(new Error('offline'))
    fireEvent.click(button('Load more'))

    const message = await upcoming().findByText("Couldn't load more. Try again.")
    expect(hasButton('Show fewer')).toBe(false)
    expect(upcoming().queryByText(/^Showing/)).toBeNull()
    expect(message.getAttribute('role')).toBe('status')
    expect(rowCount()).toBe(50)
    expect(screen.queryByText(/Failed to load your shows/)).toBeNull()

    answerPage = () => undefined
    const before = listRequests().length
    await loadMoreTo(100)
    expect(listRequests().slice(before)).toEqual([
      expect.stringContaining('limit=50&offset=50'),
    ])
  })

  it('neither skips nor repeats a row after an unsave from the first page', async () => {
    await renderLibrary()
    await loadMoreTo(50)
    fireEvent.click(
      buttonsNamed(rows()[1], 'Remove from saved shows')[0]
    )
    await waitFor(() => expect(rowCount()).toBe(49))
    expect(upcoming().getByText('Showing 49 of 136')).toBeTruthy()

    await loadMoreReady()
    await loadMoreTo(99)
    expect(rowNames()).toEqual(
      range(100)
        .filter(id => id !== 2)
        .map(id => `Artist ${id}`)
    )
  })

  it('shows a show once when the list moved between two pages', async () => {
    await renderLibrary()
    saved.upcoming = [500, ...saved.upcoming]
    await loadMoreTo(50)
    expect(rowNames()).toContain('Artist 500')
    expect(rowNames().filter(name => name === 'Artist 4')).toHaveLength(1)
  })

  it('picks up the row an unsave in another tab moved past the next page', async () => {
    await renderLibrary()
    await loadMoreTo(50)
    saved.upcoming = saved.upcoming.filter(id => id !== 10)
    fireEvent.click(button('Load more'))
    await waitFor(() => {
      expect(rowNames()).toEqual(
        range(101)
          .filter(id => id !== 10)
          .map(id => `Artist ${id}`)
      )
    })
  })

  it('says so when a page is asked for offline', async () => {
    await renderLibrary()
    answerPage = () => Promise.reject(new Error('offline'))
    onlineManager.setOnline(false)
    try {
      fireEvent.click(button('Load more'))
      expect(
        await upcoming().findByText("Couldn't load more. Try again.")
      ).toBeTruthy()
    } finally {
      onlineManager.setOnline(true)
    }
  })

  it('reads both lists again when a show moved between them', async () => {
    saved.past = [300, 301]
    await renderLibrary()
    await loadMoreTo(50)
    saved.upcoming = saved.upcoming.filter(id => id !== 1)
    saved.past = [1, 300, 301]
    fireEvent.click(button('Load more'))
    await waitFor(() => expect(rowNames('Past')).toContain('Artist 1'))
    await waitFor(() => expect(rowNames()).not.toContain('Artist 1'))
  })

  it.each([
    [5, 'no footer', null],
    [10, 'the footer', 'Showing 4 of 9'],
  ])('refills the first view after an unsave from %i shows, with %s', async (count, _, label) => {
    saved.upcoming = range(count)
    await renderLibrary()
    unsaveFirst()
    await waitFor(() =>
      expect(rowNames()).toContain('Artist 5')
    )
    expect(rowCount()).toBe(4)
    expect(upcoming().queryByText(/^Showing/)?.textContent ?? null).toBe(label)
  })

  it('asks once when the server counts shows it does not return', async () => {
    await renderLibrary()
    mockApiRequest.mockImplementation(async (url: string, init?: RequestInit) =>
      init?.method === 'DELETE'
        ? { success: true }
        : { shows: [], total: 136, limit: 47, offset: 3 }
    )
    unsaveFirst()
    await waitFor(() => expect(listRequests()).toHaveLength(2))
    await loadMoreReady()
    await new Promise(resolve => setTimeout(resolve, 50))
    expect(listRequests()).toHaveLength(2)
  })

  it('pages and closes the Past list on its own', async () => {
    saved.past = range(62).map(id => id + 200)
    await renderLibrary()
    await loadMoreReady()
    expect(within(section('Past')).getByText('Showing 4 of 62')).toBeTruthy()
    fireEvent.click(button('Load more', 'Past'))
    await waitFor(() => expect(rowCount('Past')).toBe(50))
    expect(rowCount()).toBe(4)
    fireEvent.click(button('Show fewer', 'Past'))
    expect(rowCount('Past')).toBe(4)
  })

  it('offers a retry when the refill after an unsave fails', async () => {
    await renderLibrary()
    answerPage = () => Promise.reject(new Error('offline'))
    unsaveFirst()
    expect(
      await upcoming().findByText("Couldn't load more. Try again.")
    ).toBeTruthy()
    expect(rowCount()).toBe(3)
    answerPage = () => undefined
    await loadMoreTo(50)
  })

  it('reads as empty once the last show is unsaved', async () => {
    saved = { upcoming: [1], past: [200] }
    await renderLibrary()
    fireEvent.click(button('Remove from saved shows'))
    expect(
      await upcoming().findByText('No upcoming saved shows.')
    ).toBeTruthy()
    expect(hasButton('Load more')).toBe(false)
  })

  it('puts the same footer under the wall', async () => {
    await renderLibrary()
    fireEvent.click(screen.getByRole('radio', { name: 'Wall view' }))
    await waitFor(() => expect(screen.getByTestId('library-wall-grid')).toBeTruthy())
    expect(upcoming().getByText('Showing 4 of 137')).toBeTruthy()
    await loadMoreTo(50)
    expect(screen.getAllByTestId('library-wall-tile')).toHaveLength(50)
    fireEvent.click(button('Show fewer'))
    expect(screen.getAllByTestId('library-wall-tile')).toHaveLength(4)
  })
})
