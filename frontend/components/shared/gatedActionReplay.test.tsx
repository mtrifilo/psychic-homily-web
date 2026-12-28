import type { ReactElement } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { AuthStatus } from '@/lib/context/AuthContext'
import { ApiError } from '@/lib/errors'
import { createWrapper } from '@/test/utils'
import type { VenueWithShowCount } from '@/features/venues/types'
import type { ShowResponse } from '@/features/shows/types'

// Every gated control, from a signed-out press to what the viewer finds on
// coming back signed in. The controls and their data hooks are real; only the
// network, the viewer and the router are stood in for.

const PAGE = '/shows/quiet-meridian'
let pathname = PAGE
const push = vi.fn()
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push, replace: vi.fn(), prefetch: vi.fn() }),
  usePathname: () => pathname,
}))
vi.mock('next/link', () => import('@/test/mocks/nextLink'))

let authStatus: AuthStatus = 'anonymous'
vi.mock('@/lib/context/AuthContext', async () => {
  const { deriveMockAuthSignals } = await import('@/test/authFixture')
  return {
    useAuthContext: () =>
      deriveMockAuthSignals({
        authStatus,
        user: authStatus === 'authenticated' ? { id: '42' } : null,
      }),
  }
})

const { apiRequest } = vi.hoisted(() => ({ apiRequest: vi.fn() }))
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<object>()),
  apiRequest: (...args: unknown[]) => apiRequest(...args),
}))

// The collection page's other sections, which have nothing to finish.
vi.mock('@/features/comments', () => ({ CommentThread: () => null }))
vi.mock('@/features/tags', () => ({ EntityTagList: () => null }))
vi.mock('@/features/collections/components/CollectionGraph', () => ({
  CollectionGraph: () => null,
}))

vi.mock('@/features/collections/components/CreateCollectionDrawer', () => ({
  useCreateCollectionDrawer: () => ({ openCreateDrawer: vi.fn() }),
}))

import { PendingActionTrip } from '@/components/layout/PendingActionTrip'
import { SaveButton } from './SaveButton'
import { ReleaseSaveButton } from './ReleaseSaveButton'
import { FollowButton } from './FollowButton'
import { AddToCollectionButton } from './AddToCollectionButton'
import { UserFollowButton } from '@/features/profile/components/UserFollowButton'
import { NotifyMeButton } from '@/features/notifications/components/NotifyMeButton'
import { ShowCard } from '@/features/shows/components/ShowCard'
import { ReportShowButton } from '@/features/shows/components/ReportShowButton'
import { VenuePanel } from '@/features/scenes/components/VenuePanel'
import { CollectionDetail } from '@/features/collections/components/CollectionDetail'

/** Whether the account that signs in already has what the press asks for. */
let has = false
/** The server's answer to every write while set. */
let refusal: Error | null = null

const VENUE = {
  id: 7,
  slug: 'the-copper-room',
  name: 'The Copper Room',
  city: 'Phoenix',
  state: 'AZ',
  timezone: 'America/Phoenix',
  verified: true,
  upcoming_show_count: 0,
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-07-23T00:00:00Z',
} as VenueWithShowCount

function read(path: string): unknown {
  const mine = authStatus === 'authenticated' && has
  if (path === '/shows/7/saves' || path === '/releases/7/saves') {
    return { save_count: 1, is_saved: mine }
  }
  if (path.endsWith('/followers')) {
    return { follower_count: 1, is_following: mine }
  }
  if (path === '/me/notification-filters') {
    return {
      filters: mine
        ? [{ id: 1, is_active: true, source: 'managed', label_ids: [7] }]
        : [],
    }
  }
  if (path === '/shows/7/my-report') {
    return { report: mine ? { id: 1, report_type: 'cancelled' } : null }
  }
  if (path === '/collections/desert-nights') {
    return {
      id: 7,
      slug: 'desert-nights',
      title: 'Desert Nights',
      creator_id: 9,
      creator_name: 'someone',
      is_public: true,
      items: [],
      like_count: 1,
      user_likes_this: mine,
      contributor_count: 1,
    }
  }
  if (path === '/saved-shows') return { shows: [], total: 5 }
  if (path === '/venues/7/shows') return { shows: [], venue_id: 7, total: 0 }
  if (path.startsWith('/me/collections') || path.startsWith('/collections')) {
    return { collections: [], total: 0 }
  }
  return {}
}

interface GatedControl {
  name: string
  element: ReactElement
  /** The pressable control in its not-yet state. */
  press: () => HTMLElement
  /** The one write a finished press sends. */
  write: string
  done: string
  failed: string
}

const button = (name: RegExp) => () => screen.getByRole('button', { name })

const CONTROLS: GatedControl[] = [
  {
    name: 'Save on a show',
    element: <SaveButton showId={7} variant="bracket" />,
    press: button(/save/i),
    write: 'POST /saved-shows/7',
    done: 'Saved. Find it in your Library.',
    failed: "Couldn't save this show.",
  },
  {
    name: 'Save on a release',
    element: <ReleaseSaveButton releaseId={7} variant="bracket" />,
    press: button(/save/i),
    write: 'POST /saved-releases/7',
    done: 'Saved. Find it in your Library.',
    failed: "Couldn't save this release.",
  },
  {
    name: 'Follow, as a bracket',
    element: (
      <FollowButton
        entityType="artists"
        entityId={7}
        entityName="Quiet Meridian"
        variant="bracket"
      />
    ),
    press: button(/follow/i),
    write: 'POST /artists/7/follow',
    done: 'Following Quiet Meridian.',
    failed: "Couldn't follow Quiet Meridian.",
  },
  {
    name: 'Follow, as a button',
    element: (
      <FollowButton
        entityType="venues"
        entityId={7}
        entityName="The Copper Room"
      />
    ),
    press: button(/follow/i),
    write: 'POST /venues/7/follow',
    done: 'Following The Copper Room.',
    failed: "Couldn't follow The Copper Room.",
  },
  {
    name: 'Follow, compact, on a scene',
    element: (
      <FollowButton
        entityType="scenes"
        entityId="phoenix-az"
        entityName="Phoenix, AZ"
        compact
      />
    ),
    press: button(/follow/i),
    write: 'POST /scenes/phoenix-az/follow',
    done: 'Following Phoenix, AZ.',
    failed: "Couldn't follow Phoenix, AZ.",
  },
  {
    name: 'Follow on a profile',
    element: <UserFollowButton username="alice" />,
    press: button(/follow/i),
    write: 'POST /users/alice/follow',
    done: 'Following alice.',
    failed: "Couldn't follow alice.",
  },
  {
    name: 'Notify me, as a bracket in a page\'s own words',
    element: (
      <NotifyMeButton
        entityType="label"
        entityId={7}
        entityName="Small Hours"
        variant="bracket"
        bracketLabel="Alert me to shows"
        bracketActiveLabel="Alerts on"
        noun="alerts"
      />
    ),
    press: button(/alert me to shows/i),
    write: 'POST /me/notification-filters/quick',
    done: 'Alerts on for Small Hours.',
    failed: "Couldn't turn on alerts for Small Hours.",
  },
  {
    name: 'Notify me, as a button',
    element: (
      <NotifyMeButton entityType="label" entityId={7} entityName="Small Hours" />
    ),
    press: button(/notify me/i),
    write: 'POST /me/notification-filters/quick',
    done: 'Notifications on for Small Hours.',
    failed: "Couldn't turn on notifications for Small Hours.",
  },
  {
    name: 'Like on a collection',
    element: <CollectionDetail slug="desert-nights" />,
    press: () => screen.getByTestId('collection-like-button'),
    write: 'POST /collections/desert-nights/like',
    done: 'Liked Desert Nights.',
    failed: "Couldn't like Desert Nights.",
  },
  {
    name: 'Confirm info on a venue',
    element: <VenuePanel venue={VENUE} onClose={() => {}} />,
    press: () => screen.getByTestId('venue-panel-confirm'),
    write: 'POST /venues/7/confirm',
    done: "You confirmed The Copper Room's info is current.",
    failed: "Couldn't confirm The Copper Room's info.",
  },
]

/** Every write sent, as "METHOD /path". */
function writes(): string[] {
  return apiRequest.mock.calls
    .map(([url, options]) => {
      const method = (options as { method?: string } | undefined)?.method
      return `${method ?? 'GET'} ${pathOf(url as string)}`
    })
    .filter(call => !call.startsWith('GET') && !call.endsWith('/batch'))
}

function pathOf(url: string): string {
  return new URL(url, 'http://site.test').pathname.replace(/^\/api(?=\/)/, '')
}

/** Settles on a page, under the root layout that every page shares. */
function visit(path: string, status: AuthStatus, page: ReactElement | null) {
  pathname = path
  authStatus = status
  return render(
    <>
      <PendingActionTrip />
      {page}
    </>,
    { wrapper: createWrapper() }
  )
}

/** Presses the control signed out. Returns the walk to `/auth`. */
async function pressSignedOut(
  control: Pick<GatedControl, 'element' | 'press'>,
  path = PAGE
) {
  const { unmount } = visit(path, 'anonymous', control.element)
  await waitFor(() => expect(control.press()).toBeEnabled())
  await userEvent.click(control.press())
  return () => {
    unmount()
    visit('/auth', 'anonymous', null).unmount()
  }
}

async function comeBackSignedIn(control: Pick<GatedControl, 'element'>) {
  apiRequest.mockClear()
  const rendered = visit(PAGE, 'authenticated', control.element)
  await act(async () => {})
  return rendered
}

beforeEach(() => {
  vi.clearAllMocks()
  window.sessionStorage.clear()
  has = false
  refusal = null
  apiRequest.mockImplementation(
    async (url: string, options?: { method?: string }) => {
      const method = options?.method ?? 'GET'
      const path = pathOf(url)
      if (method === 'GET') return read(path)
      if (refusal) throw refusal
      has = true
      return { success: true, like_count: 2, user_likes_this: true }
    }
  )
})

describe.each(CONTROLS)('$name', control => {
  it('is finished once on return, and says so', async () => {
    ;(await pressSignedOut(control))()
    expect(push).toHaveBeenCalledWith(expect.stringMatching(/^\/auth\?/))
    expect(writes()).toEqual([])

    const { unmount } = await comeBackSignedIn(control)
    expect(await screen.findByTestId('gated-action-done')).toHaveTextContent(
      control.done
    )
    expect(writes()).toEqual([control.write])

    unmount()
    await comeBackSignedIn(control)
    expect(writes()).toEqual([])
  })

  it('is not undone for an account that already has it', async () => {
    ;(await pressSignedOut(control))()
    // A confirmation is not in any read, so repeating it is all the control
    // can do; the server keeps the first.
    const known = control.write !== 'POST /venues/7/confirm'
    has = true
    await comeBackSignedIn(control)

    expect(await screen.findByTestId('gated-action-done')).toHaveTextContent(
      control.done
    )
    expect(writes()).toEqual(known ? [] : [control.write])
  })

  it('shows a refusal once, the rate limiter included, and tries again when asked', async () => {
    ;(await pressSignedOut(control))()
    refusal = new ApiError('Too many requests', { status: 429 })
    await comeBackSignedIn(control)

    const note = await screen.findByTestId('gated-action-failed')
    expect(note).toHaveAttribute('role', 'alert')
    expect(note).toHaveTextContent(control.failed)
    expect(screen.getAllByRole('alert')).toEqual([note])
    expect(writes()).toEqual([control.write])

    refusal = null
    const pressable = control.press()
    await userEvent.click(within(note).getByRole('button', { name: 'Try again' }))
    expect(await screen.findByTestId('gated-action-done')).toHaveTextContent(
      control.done
    )
    expect(writes()).toEqual([control.write, control.write])
    // The Try again that had focus is gone; the keyboard's place is not.
    await waitFor(() => expect(pressable).toHaveFocus())
  })
})

describe('a press that was given up', () => {
  const control = CONTROLS[0]

  it.each([
    ['came back signed out', PAGE, 'anonymous'],
    ['went elsewhere signed out', '/shows', 'anonymous'],
    ['signed in and landed elsewhere', '/library', 'authenticated'],
  ] as const)(
    'is not finished by a later sign-in for a viewer who %s',
    async (_, path, status) => {
      ;(await pressSignedOut(control))()
      visit(path, status, null).unmount()
      visit('/auth', 'anonymous', null).unmount()

      await comeBackSignedIn(control)
      expect(writes()).toEqual([])
      expect(screen.queryByTestId('gated-action-done')).toBeNull()
    }
  )
})

describe('Save on a signed-out home row', () => {
  const show = {
    id: 7,
    slug: 'quiet-meridian',
    title: 'Quiet Meridian',
    event_date: '2027-01-15T03:00:00Z',
    status: 'approved',
    venues: [],
    artists: [],
  } as unknown as ShowResponse
  const row = {
    element: (
      <ShowCard
        show={show}
        isAdmin={false}
        saveData={{ save_count: 1, is_saved: false }}
        saveReturnPath={PAGE}
      />
    ),
    press: () => screen.getAllByRole('button', { name: /save/i })[0],
  }

  it("is finished once, on the show's own page", async () => {
    ;(await pressSignedOut(row, '/'))()
    expect(push).toHaveBeenCalledWith(
      `/auth?returnTo=${encodeURIComponent(PAGE)}&intent=save`
    )

    await comeBackSignedIn(CONTROLS[0])
    expect(await screen.findByTestId('gated-action-done')).toHaveTextContent(
      'Saved. Find it in your Library.'
    )
    expect(writes()).toEqual(['POST /saved-shows/7'])
  })

  it('is not finished by a home that still lists the show', async () => {
    ;(await pressSignedOut(row, '/'))()
    visit('/', 'authenticated', row.element)
    await act(async () => {})
    expect(writes()).toEqual([])
  })
})

describe('Add to collection', () => {
  const control = {
    element: (
      <AddToCollectionButton
        entityType="show"
        entityId={7}
        entityName="Quiet Meridian"
        variant="bracket"
      />
    ),
    press: button(/add to collection/i),
  }

  it('opens its list on return, once, and adds nothing', async () => {
    ;(await pressSignedOut(control))()
    const { unmount } = await comeBackSignedIn(control)
    expect(
      await screen.findByRole('heading', { name: 'Add to Collection' })
    ).toBeInTheDocument()
    expect(writes()).toEqual([])
    expect(screen.queryByTestId('gated-action-done')).toBeNull()

    unmount()
    await comeBackSignedIn(control)
    expect(screen.queryByRole('heading')).toBeNull()
  })
})

describe('Report issue', () => {
  const control = {
    element: (
      <ReportShowButton showId={7} showTitle="Quiet Meridian" variant="bracket" />
    ),
    press: button(/report issue/i),
  }

  it('opens an empty dialog on return, once, and sends nothing', async () => {
    const leave = await pressSignedOut(control)
    await userEvent.click(screen.getByRole('link', { name: 'Create account' }))
    leave()

    const { unmount } = await comeBackSignedIn(control)
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByRole('button', { name: 'Submit Report' })
    ).toBeDisabled()
    expect(writes()).toEqual([])

    unmount()
    await comeBackSignedIn(control)
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('opens nothing for a viewer who cancelled the prompt', async () => {
    const leave = await pressSignedOut(control)
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    leave()

    await comeBackSignedIn(control)
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('opens nothing for an account that already reported the show', async () => {
    const leave = await pressSignedOut(control)
    await userEvent.click(screen.getByRole('link', { name: 'Sign in' }))
    leave()

    has = true
    await comeBackSignedIn(control)
    expect(
      await screen.findByRole('button', { name: 'Reported' })
    ).toBeDisabled()
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})
