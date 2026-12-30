import React, { Activity } from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { NotificationLogEntry } from '@/features/notifications'

// ─── Mocks ─────────────────────────────────────────────

const mockUseNotificationInbox = vi.fn()
const mockMarkReadMutate = vi.fn()
const mockRefetch = vi.fn()
const mockUseMarkRead = vi.fn(() => ({
  mutate: mockMarkReadMutate,
  isPending: false,
  isError: false,
  error: null as Error | null,
}))
const mockAuthContext = vi.fn(
  (): {
    authStatus: 'pending' | 'anonymous' | 'authenticated'
    user: { id: number }
    isLoading?: boolean
  } => ({ authStatus: 'authenticated', user: { id: 1 } })
)
const mockRedirect = vi.fn()

vi.mock('@/lib/context/AuthContext', async () => {
  const { deriveMockAuthSignals } = await import('@/test/authFixture')
  return { useAuthContext: () => deriveMockAuthSignals(mockAuthContext()) }
})

vi.mock('next/navigation', async importOriginal => ({
  ...(await importOriginal<object>()),
  redirect: (...args: unknown[]) => mockRedirect(...args),
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
  usePathname: () => '/notifications',
}))

vi.mock('@/features/notifications/hooks', async importOriginal => ({
  ...(await importOriginal<object>()),
  useNotificationInbox: () => mockUseNotificationInbox(),
  useMarkNotificationsRead: () => mockUseMarkRead(),
}))

import NotificationInboxPage from './page'

function commentEntry(
  overrides: Partial<NotificationLogEntry> = {}
): NotificationLogEntry {
  return {
    id: 1,
    entity_type: 'comment_reply',
    entity_id: 100,
    channel: 'in_app',
    sent_at: new Date(Date.now() - 5 * 60 * 1000).toISOString(),
    read_at: null,
    commenter_name: 'alice',
    comment_excerpt: 'reply body',
    comment_url: 'https://example.com/shows/x#comment-100',
    comment_entity_type: 'show',
    comment_entity_id: 1,
    comment_entity_name: 'A Show',
    ...overrides,
  }
}

function mockData(
  notifications: NotificationLogEntry[],
  unread_count: number
) {
  mockUseNotificationInbox.mockReturnValue({
    data: { notifications, unread_count },
    isLoading: false,
    isLoadingError: false,
    error: null,
    refetch: mockRefetch,
  })
}

describe('NotificationInboxPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockAuthContext.mockReturnValue({
      authStatus: 'authenticated',
      user: { id: 1 },
    })
  })

  it('mounting the page marks NOTHING read (PSY-1513 policy reversal)', () => {
    mockData([commentEntry()], 1)
    render(<NotificationInboxPage />)
    expect(screen.getByText('alice')).toBeInTheDocument()
    expect(mockMarkReadMutate).not.toHaveBeenCalled()
  })

  it('shows the numeric unread count next to the title', () => {
    mockData([commentEntry()], 4)
    render(<NotificationInboxPage />)
    expect(screen.getByText('4 unread')).toBeInTheDocument()
  })

  // The subhead is an INVENTORY of what lands here, so it goes stale whenever
  // a new alert type starts delivering into this inbox. PSY-1896 did exactly
  // that for artist show alerts, and the line still listed only custom-alert
  // matches. Untested copy is how that survived.
  describe('the subhead inventory', () => {
    beforeEach(() => mockData([commentEntry()], 0))

    it('names the follow-driven alerts that reach this inbox', () => {
      render(<NotificationInboxPage />)

      expect(
        screen.getByText(
          /Comment replies, mentions, shows from artists and scenes you follow, and matches from your custom alerts/i
        )
      ).toBeInTheDocument()
    })

    it('drops comment replies and mentions while no comment feature is on', () => {
      vi.stubEnv('NEXT_PUBLIC_DISCUSSIONS_ENABLED', '')
      vi.stubEnv('NEXT_PUBLIC_FIELD_NOTES_ENABLED', '')
      try {
        render(<NotificationInboxPage />)
        expect(
          screen.getByText(
            /^Shows from artists and scenes you follow, and matches from your custom alerts\.$/
          )
        ).toBeInTheDocument()
      } finally {
        vi.unstubAllEnvs()
      }
    })

    it('no longer lists custom alerts as the only source of show matches', () => {
      render(<NotificationInboxPage />)

      expect(
        screen.queryByText(
          /^Comment replies, mentions, and matches from your custom alerts\.$/i
        )
      ).toBeNull()
    })
  })

  // Decision 12's rename, on the surface that links to the manager.
  it('labels the manager link with the renamed vocabulary', () => {
    mockData([commentEntry()], 0)
    render(<NotificationInboxPage />)

    expect(
      screen.getByRole('link', { name: 'Custom alerts' })
    ).toHaveAttribute('href', '/settings/notification-filters')
    expect(screen.queryByText('Manage filters')).toBeNull()
  })

  it('defaults to the unread view: unread rows first, read rows under EARLIER, dimmed', () => {
    const readRow = commentEntry({
      id: 2,
      commenter_name: 'bob',
      read_at: new Date().toISOString(),
    })
    mockData([readRow, commentEntry()], 1)
    render(<NotificationInboxPage />)
    expect(screen.getByText('Earlier')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /bob/i })).toHaveClass('opacity-60')
    expect(screen.getByRole('link', { name: /alice/i })).not.toHaveClass(
      'opacity-60'
    )
  })

  it('[all] shows the interleaved history without the EARLIER section', async () => {
    const readRow = commentEntry({
      id: 2,
      commenter_name: 'bob',
      read_at: new Date().toISOString(),
    })
    mockData([readRow, commentEntry()], 1)
    const user = userEvent.setup()
    render(<NotificationInboxPage />)
    await user.click(screen.getByRole('button', { name: /show all/i }))
    expect(screen.queryByText('Earlier')).not.toBeInTheDocument()
    expect(screen.getByText('bob')).toBeInTheDocument()
    expect(screen.getByText('alice')).toBeInTheDocument()
  })

  it('clicking a row fires a scoped mark-read with that row id', async () => {
    const entry = commentEntry()
    mockData([entry], 1)
    const user = userEvent.setup()
    render(<NotificationInboxPage />)
    await user.click(screen.getByRole('link', { name: /alice/i }))
    expect(mockMarkReadMutate).toHaveBeenCalledWith([entry.id])
  })

  it('the [mark read] affordance fires a scoped mark-read', async () => {
    const entry = commentEntry()
    mockData([entry], 1)
    const user = userEvent.setup()
    render(<NotificationInboxPage />)
    await user.click(screen.getByRole('button', { name: '[mark read]' }))
    expect(mockMarkReadMutate).toHaveBeenCalledWith([entry.id])
  })

  describe('arrival from a notificationArrivalHref link', () => {
    function venueAlert(id: number, shows: number): NotificationLogEntry {
      return {
        id,
        entity_type: 'venue_show_alert',
        entity_id: 500,
        channel: 'in_app',
        sent_at: new Date(Date.now() - 60 * 60 * 1000).toISOString(),
        read_at: null,
        alert_venue_name: `Venue ${id}`,
        alert_venue_url: `/venues/venue-${id}`,
        alert_show_timezone: 'America/Phoenix',
        alert_show_count: shows,
        alert_shows: Array.from({ length: shows }, (_, i) => ({
          id: id * 1000 + i,
          title: `Show ${i + 1}`,
          event_date: new Date(Date.UTC(2027, 0, 28 + i, 3)).toISOString(),
          url: `/shows/${id}-${i + 1}`,
        })),
      }
    }

    function controlFor(venue: string) {
      const row = screen.getByRole('link', { name: venue }).closest('li')!
      return within(row).getByRole('button', { name: /^\[Show / })
    }

    afterEach(() => {
      window.history.replaceState(null, '', '/')
    })

    it('opens the named alert and puts focus on its row, marking nothing read', () => {
      window.history.replaceState(null, '', '/notifications#notification-9')
      mockData([venueAlert(8, 11), venueAlert(9, 11)], 2)
      render(<NotificationInboxPage />)

      expect(controlFor('Venue 9')).toHaveAttribute('aria-expanded', 'true')
      expect(controlFor('Venue 8')).toHaveAttribute('aria-expanded', 'false')
      expect(document.activeElement).toBe(
        screen.getByRole('link', { name: 'Venue 9' }).closest('li')
      )
      expect(mockMarkReadMutate).not.toHaveBeenCalled()
    })

    it('brings the alert to the reader once: a view switch or a move to the read group does not pull the page or focus back', async () => {
      const scrollIntoView = vi.mocked(Element.prototype.scrollIntoView)
      scrollIntoView.mockClear()
      window.history.replaceState(null, '', '/notifications#notification-9')
      mockData([venueAlert(9, 11)], 1)
      const user = userEvent.setup()
      const { rerender } = render(<NotificationInboxPage />)
      expect(scrollIntoView).toHaveBeenCalledTimes(1)

      // [all] renders a different list, so the row mounts again.
      const allView = screen.getByRole('button', {
        name: 'Show all notifications interleaved',
      })
      await user.click(allView)
      expect(document.activeElement).toBe(allView)

      // Marked read, the row moves to the Earlier group's list.
      await user.click(
        screen.getByRole('button', { name: 'Show unread notifications first' })
      )
      mockData([{ ...venueAlert(9, 11), read_at: new Date().toISOString() }], 0)
      rerender(<NotificationInboxPage />)
      expect(screen.getByText('Earlier')).toBeInTheDocument()
      expect(controlFor('Venue 9')).toHaveAttribute('aria-expanded', 'true')
      expect(document.activeElement).toBe(
        screen.getByRole('button', { name: 'Show unread notifications first' })
      )
      expect(scrollIntoView).toHaveBeenCalledTimes(1)
    })

    it('without the Navigation API, treats a return to the hidden page as an arrival and brings the alert again', async () => {
      const scrollIntoView = vi.mocked(Element.prototype.scrollIntoView)
      scrollIntoView.mockClear()
      window.history.replaceState(null, '', '/notifications#notification-9')
      mockData([venueAlert(9, 11)], 1)
      const user = userEvent.setup()
      const page = (mode: 'visible' | 'hidden') => (
        <Activity mode={mode}>
          <NotificationInboxPage />
        </Activity>
      )
      const { rerender } = render(page('visible'))
      expect(scrollIntoView).toHaveBeenCalledTimes(1)
      await user.click(controlFor('Venue 9'))
      expect(controlFor('Venue 9')).toHaveAttribute('aria-expanded', 'false')

      // Next keeps the page mounted but hidden while the reader is elsewhere.
      rerender(page('hidden'))
      rerender(page('visible'))

      expect(scrollIntoView).toHaveBeenCalledTimes(2)
      expect(controlFor('Venue 9')).toHaveAttribute('aria-expanded', 'true')
      expect(document.activeElement).toBe(
        screen.getByRole('link', { name: 'Venue 9' }).closest('li')
      )
    })

    it('keeps a list open when its row is marked read and moves to the Earlier group', async () => {
      mockData([venueAlert(8, 11)], 1)
      const user = userEvent.setup()
      const { rerender } = render(<NotificationInboxPage />)
      await user.click(controlFor('Venue 8'))
      expect(controlFor('Venue 8')).toHaveAttribute('aria-expanded', 'true')

      mockData([{ ...venueAlert(8, 11), read_at: new Date().toISOString() }], 0)
      rerender(<NotificationInboxPage />)

      expect(screen.getByText('Earlier')).toBeInTheDocument()
      expect(controlFor('Venue 8')).toHaveAttribute('aria-expanded', 'true')
    })

    it('keeps the arrival list closed when the reader closed it and the row moves to the Earlier group', async () => {
      window.history.replaceState(null, '', '/notifications#notification-9')
      mockData([venueAlert(9, 11)], 1)
      const user = userEvent.setup()
      const { rerender } = render(<NotificationInboxPage />)
      await user.click(controlFor('Venue 9'))
      expect(controlFor('Venue 9')).toHaveAttribute('aria-expanded', 'false')

      mockData([{ ...venueAlert(9, 11), read_at: new Date().toISOString() }], 0)
      rerender(<NotificationInboxPage />)

      expect(screen.getByText('Earlier')).toBeInTheDocument()
      expect(controlFor('Venue 9')).toHaveAttribute('aria-expanded', 'false')
    })

    it('keeps a list as the reader left it when the view switches', async () => {
      mockData([venueAlert(8, 11)], 1)
      const user = userEvent.setup()
      render(<NotificationInboxPage />)
      await user.click(controlFor('Venue 8'))

      await user.click(
        screen.getByRole('button', { name: 'Show all notifications interleaved' })
      )

      expect(controlFor('Venue 8')).toHaveAttribute('aria-expanded', 'true')
    })

    describe('in a browser that names its history entries', () => {
      // `window.navigation` is an EventTarget in every browser that has it.
      const setHistoryEntry = (key: string) => {
        Object.defineProperty(window, 'navigation', {
          configurable: true,
          value: Object.assign(new EventTarget(), { currentEntry: { key } }),
        })
      }
      const hiddenThenShown = (mode: 'visible' | 'hidden') => (
        <Activity mode={mode}>
          <NotificationInboxPage />
        </Activity>
      )

      afterEach(() => {
        Reflect.deleteProperty(window, 'navigation')
      })

      it('leaves the page as the reader left it on back or forward to the same history entry', async () => {
        const scrollIntoView = vi.mocked(Element.prototype.scrollIntoView)
        scrollIntoView.mockClear()
        window.history.replaceState(null, '', '/notifications#notification-9')
        setHistoryEntry('entry-a')
        mockData([venueAlert(9, 11)], 1)
        const user = userEvent.setup()
        const { rerender } = render(hiddenThenShown('visible'))
        expect(scrollIntoView).toHaveBeenCalledTimes(1)
        await user.click(controlFor('Venue 9'))
        expect(controlFor('Venue 9')).toHaveAttribute('aria-expanded', 'false')

        rerender(hiddenThenShown('hidden'))
        rerender(hiddenThenShown('visible'))

        expect(scrollIntoView).toHaveBeenCalledTimes(1)
        expect(controlFor('Venue 9')).toHaveAttribute('aria-expanded', 'false')
        expect(document.activeElement).not.toBe(
          screen.getByRole('link', { name: 'Venue 9' }).closest('li')
        )
      })

      it('brings the alert again when the same link makes a new history entry', async () => {
        const scrollIntoView = vi.mocked(Element.prototype.scrollIntoView)
        scrollIntoView.mockClear()
        window.history.replaceState(null, '', '/notifications#notification-9')
        setHistoryEntry('entry-a')
        mockData([venueAlert(9, 11)], 1)
        const user = userEvent.setup()
        const { rerender } = render(hiddenThenShown('visible'))
        expect(scrollIntoView).toHaveBeenCalledTimes(1)
        await user.click(controlFor('Venue 9'))
        expect(controlFor('Venue 9')).toHaveAttribute('aria-expanded', 'false')

        rerender(hiddenThenShown('hidden'))
        setHistoryEntry('entry-b')
        rerender(hiddenThenShown('visible'))

        expect(scrollIntoView).toHaveBeenCalledTimes(2)
        expect(controlFor('Venue 9')).toHaveAttribute('aria-expanded', 'true')
        expect(document.activeElement).toBe(
          screen.getByRole('link', { name: 'Venue 9' }).closest('li')
        )
      })

      it('remembers every history entry it brought an alert on, so back and forward between two alerts bring neither again', () => {
        const scrollIntoView = vi.mocked(Element.prototype.scrollIntoView)
        scrollIntoView.mockClear()
        const visit = (url: string, historyEntry: string) => {
          rerender(hiddenThenShown('hidden'))
          window.history.replaceState(null, '', url)
          setHistoryEntry(historyEntry)
          rerender(hiddenThenShown('visible'))
        }
        window.history.replaceState(null, '', '/notifications#notification-9')
        setHistoryEntry('entry-a')
        mockData([venueAlert(9, 11), venueAlert(12, 11)], 2)
        const { rerender } = render(hiddenThenShown('visible'))
        expect(scrollIntoView).toHaveBeenCalledTimes(1)

        visit('/notifications#notification-12', 'entry-b')
        expect(scrollIntoView).toHaveBeenCalledTimes(2)
        expect(document.activeElement).toBe(
          screen.getByRole('link', { name: 'Venue 12' }).closest('li')
        )

        visit('/notifications#notification-9', 'entry-a')
        visit('/notifications#notification-12', 'entry-b')
        expect(scrollIntoView).toHaveBeenCalledTimes(2)
      })

      it('lets the address decide when a hidden page is shown with the arrival row of its last render', () => {
        const scrollIntoView = vi.mocked(Element.prototype.scrollIntoView)
        scrollIntoView.mockClear()
        window.history.replaceState(null, '', '/notifications#notification-9')
        setHistoryEntry('entry-a')
        mockData([venueAlert(9, 11), venueAlert(12, 11)], 2)
        // One element for every render, so showing the page again does not
        // render it first: row 9's effect runs while row 9 is still the
        // arrival row, and only then does the page read the new address.
        const inbox = <NotificationInboxPage />
        const { rerender } = render(<Activity mode="visible">{inbox}</Activity>)
        expect(scrollIntoView).toHaveBeenCalledTimes(1)

        rerender(<Activity mode="hidden">{inbox}</Activity>)
        window.history.replaceState(null, '', '/notifications#notification-12')
        setHistoryEntry('entry-b')
        rerender(<Activity mode="visible">{inbox}</Activity>)

        expect(scrollIntoView).toHaveBeenCalledTimes(2)
        expect(scrollIntoView.mock.contexts[1]).toBe(
          screen.getByRole('link', { name: 'Venue 12' }).closest('li')
        )
        expect(document.activeElement).toBe(
          screen.getByRole('link', { name: 'Venue 12' }).closest('li')
        )
      })

      it('does not bring the alert again when the row remounts on the same history entry', async () => {
        const scrollIntoView = vi.mocked(Element.prototype.scrollIntoView)
        scrollIntoView.mockClear()
        window.history.replaceState(null, '', '/notifications#notification-9')
        setHistoryEntry('entry-a')
        mockData([venueAlert(9, 11)], 1)
        const user = userEvent.setup()
        render(<NotificationInboxPage />)
        expect(scrollIntoView).toHaveBeenCalledTimes(1)

        const allView = screen.getByRole('button', {
          name: 'Show all notifications interleaved',
        })
        await user.click(allView)

        expect(scrollIntoView).toHaveBeenCalledTimes(1)
        expect(document.activeElement).toBe(allView)
      })
    })

    it('renders as it would without the link when the alert is not among the loaded rows', () => {
      window.history.replaceState(null, '', '/notifications#notification-404')
      mockData([venueAlert(8, 11)], 1)
      render(<NotificationInboxPage />)

      expect(controlFor('Venue 8')).toHaveAttribute('aria-expanded', 'false')
      expect(document.activeElement).toBe(document.body)
    })

    it('asks once for fresh rows when the named alert is not among the loaded ones, then brings it', () => {
      const scrollIntoView = vi.mocked(Element.prototype.scrollIntoView)
      scrollIntoView.mockClear()
      window.history.replaceState(null, '', '/notifications#notification-9')
      mockData([venueAlert(8, 11)], 1)
      const { rerender } = render(<NotificationInboxPage />)
      expect(mockRefetch).toHaveBeenCalledTimes(1)
      expect(mockRefetch).toHaveBeenCalledWith({ cancelRefetch: false })

      rerender(<NotificationInboxPage />)
      expect(mockRefetch).toHaveBeenCalledTimes(1)
      expect(scrollIntoView).not.toHaveBeenCalled()

      mockData([venueAlert(9, 11), venueAlert(8, 11)], 2)
      rerender(<NotificationInboxPage />)
      expect(mockRefetch).toHaveBeenCalledTimes(1)
      expect(document.activeElement).toBe(
        screen.getByRole('link', { name: 'Venue 9' }).closest('li')
      )
      expect(controlFor('Venue 9')).toHaveAttribute('aria-expanded', 'true')
    })

    it('does not ask again when the page is hidden and shown with the alert still missing', () => {
      window.history.replaceState(null, '', '/notifications#notification-9')
      mockData([venueAlert(8, 11)], 1)
      const page = (mode: 'visible' | 'hidden') => (
        <Activity mode={mode}>
          <NotificationInboxPage />
        </Activity>
      )
      const { rerender } = render(page('visible'))
      expect(mockRefetch).toHaveBeenCalledTimes(1)

      rerender(page('hidden'))
      rerender(page('visible'))

      expect(mockRefetch).toHaveBeenCalledTimes(1)
    })

    it('asks for nothing extra when the named alert is loaded, or when no alert is named', () => {
      window.history.replaceState(null, '', '/notifications#notification-9')
      mockData([venueAlert(9, 11)], 1)
      const { unmount } = render(<NotificationInboxPage />)
      unmount()
      window.history.replaceState(null, '', '/notifications')
      render(<NotificationInboxPage />)

      expect(mockRefetch).not.toHaveBeenCalled()
    })
  })

  it('[Catch up] fires mark-all (no ids)', async () => {
    mockData([commentEntry()], 1)
    const user = userEvent.setup()
    render(<NotificationInboxPage />)
    await user.click(screen.getByRole('button', { name: /catch up/i }))
    expect(mockMarkReadMutate).toHaveBeenCalledWith(undefined)
  })

  it('hides [Catch up] when there is nothing unread', () => {
    mockData([commentEntry({ read_at: new Date().toISOString() })], 0)
    render(<NotificationInboxPage />)
    expect(
      screen.queryByRole('button', { name: /catch up/i })
    ).not.toBeInTheDocument()
  })

  it('shows the caught-up empty state in the unread view when everything is read', () => {
    mockData([commentEntry({ read_at: new Date().toISOString() })], 0)
    render(<NotificationInboxPage />)
    expect(screen.getByText(/all caught up/i)).toBeInTheDocument()
    expect(screen.getByText('Earlier')).toBeInTheDocument()
  })

  it('does not claim to be caught up while the unread rows are older than the loaded ones', () => {
    mockData([commentEntry({ read_at: new Date().toISOString() })], 2)
    render(<NotificationInboxPage />)
    expect(screen.queryByText(/all caught up/i)).not.toBeInTheDocument()
    expect(screen.getByText('Earlier')).toBeInTheDocument()
  })

  // Two empty states, told apart by whether any row exists at all.
  describe('empty states', () => {
    it('shows the never-received state with follow links when nothing has arrived', () => {
      mockData([], 0)
      render(<NotificationInboxPage />)

      expect(screen.getByText('Nothing has arrived yet.')).toBeInTheDocument()
      expect(screen.getByRole('link', { name: 'artists' })).toHaveAttribute(
        'href',
        '/artists'
      )
      expect(screen.queryByText(/all caught up/i)).not.toBeInTheDocument()
    })

    it('keeps the never-received state in the [all] view', async () => {
      mockData([], 0)
      const user = userEvent.setup()
      render(<NotificationInboxPage />)

      await user.click(screen.getByRole('button', { name: /show all/i }))

      expect(screen.getByText('Nothing has arrived yet.')).toBeInTheDocument()
      expect(screen.queryByText(/all caught up/i)).not.toBeInTheDocument()
    })

    it('keeps the caught-up line, without the follow links, when everything is read', () => {
      mockData([commentEntry({ read_at: new Date().toISOString() })], 0)
      render(<NotificationInboxPage />)

      expect(screen.getByText(/all caught up/i)).toBeInTheDocument()
      expect(
        screen.queryByText('Nothing has arrived yet.')
      ).not.toBeInTheDocument()
      expect(
        screen.queryByRole('link', { name: 'artists' })
      ).not.toBeInTheDocument()
    })

    it('shows neither empty state while the first load is in flight', () => {
      mockUseNotificationInbox.mockReturnValue({
        data: undefined,
        isLoading: true,
        isLoadingError: false,
        error: null,
      })
      render(<NotificationInboxPage />)

      expect(
        screen.queryByText('Nothing has arrived yet.')
      ).not.toBeInTheDocument()
      expect(screen.queryByText(/all caught up/i)).not.toBeInTheDocument()
    })

    it('claims nothing about history when the load failed', () => {
      mockUseNotificationInbox.mockReturnValue({
        data: undefined,
        isLoading: false,
        isLoadingError: true,
        error: new Error('boom'),
      })
      render(<NotificationInboxPage />)

      expect(
        screen.getByText(/couldn't load your notifications/i)
      ).toBeInTheDocument()
      expect(
        screen.queryByText('Nothing has arrived yet.')
      ).not.toBeInTheDocument()
    })
  })

  it('surfaces mark-read mutation errors inline', () => {
    mockData([commentEntry()], 1)
    mockUseMarkRead.mockReturnValue({
      mutate: mockMarkReadMutate,
      isPending: false,
      isError: true,
      error: new Error('boom'),
    })
    render(<NotificationInboxPage />)
    expect(
      screen.getByText(/couldn't mark notifications read/i)
    ).toBeInTheDocument()
  })

  it('redirects a settled-anonymous viewer to /auth with a returnTo', () => {
    mockAuthContext.mockReturnValue({
      authStatus: 'anonymous',
      user: null as never,
    })
    mockUseNotificationInbox.mockReturnValue({
      data: undefined,
      isLoading: false,
      isError: false,
      error: null,
    })
    render(<NotificationInboxPage />)
    expect(mockRedirect).toHaveBeenCalledWith(
      '/auth?returnTo=%2Fnotifications'
    )
  })

  it('does not redirect while auth is unsettled', () => {
    // 'pending' is a signed-in viewer whose profile has not arrived as often
    // as it is anyone else, and this guard cannot tell them apart.
    mockAuthContext.mockReturnValue({
      // TERMINAL pending: `isLoading` false while the status is still
      // unsettled, which is the window an `isLoading` gate cannot see.
      authStatus: 'pending',
      user: null as never,
      isLoading: false,
    })
    mockUseNotificationInbox.mockReturnValue({
      data: undefined,
      isLoading: false,
      isError: false,
      error: null,
    })
    render(<NotificationInboxPage />)
    expect(mockRedirect).not.toHaveBeenCalled()
    expect(
      screen.queryByRole('heading', { name: /Notifications/ })
    ).not.toBeInTheDocument()
  })
})
