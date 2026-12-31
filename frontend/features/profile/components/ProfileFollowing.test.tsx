import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, fireEvent, screen, waitFor } from '@testing-library/react'
import { onlineManager, QueryClient } from '@tanstack/react-query'
import { queryKeys } from '@/lib/queryClient'
import { renderWithProviders } from '@/test/utils'
import type {
  FollowingEntity,
  FollowingTypeGroup,
  ProfileFollowingType,
  UserFollowingByType,
} from '@/features/auth'

vi.mock('next/link', () => ({
  default: ({ href, children, ...rest }: { href: string; children: React.ReactNode }) => (
    <a href={href} {...rest}>
      {children}
    </a>
  ),
}))

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

import { ProfileFollowing } from './ProfileFollowing'

function names(type: ProfileFollowingType, from: number, to: number): FollowingEntity[] {
  return Array.from({ length: to - from + 1 }, (_, i) => ({
    entity_type: type,
    entity_id: from + i,
    name: `${type} ${from + i}`,
    slug: `${type}-${from + i}`,
    followed_at: '2026-01-01T00:00:00Z',
  }))
}

function group(type: ProfileFollowingType, total: number, following: FollowingEntity[]): FollowingTypeGroup {
  return { entity_type: type, total, following }
}

function visible(...types: FollowingTypeGroup[]): UserFollowingByType {
  return { names_hidden: false, total: types.reduce((sum, t) => sum + t.total, 0), types }
}

type Answer = UserFollowingByType | Error | Promise<UserFollowingByType>

/** Answers by the request's type, limit and offset. */
function serve(answers: Record<string, Answer>) {
  mockApiRequest.mockImplementation(async (url: string) => {
    const search = new URL(url, 'http://test.local').searchParams
    const key = `${search.get('type')}:${search.get('limit')}:${search.get('offset')}`
    const answer = answers[key]
    if (!answer) throw new Error(`unexpected following read ${url}`)
    if (answer instanceof Error) throw answer
    return answer
  })
}

/** Keeps what it is seeded with; the shared test client drops unused data at once. */
function cachingQueryClient(): QueryClient {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } })
}

function artistNames(): string[] {
  return screen
    .getAllByRole('link')
    .filter(link => link.getAttribute('href')?.startsWith('/artists/artist-'))
    .map(link => link.textContent ?? '')
}

describe('ProfileFollowing', () => {
  beforeEach(() => {
    mockApiRequest.mockReset()
  })

  it('groups names by type, links them, and offers nothing more at 10 or fewer', async () => {
    serve({
      'all:10:0': visible(
        group('artist', 10, names('artist', 1, 10)),
        group('venue', 1, names('venue', 1, 1)),
        group('tag', 2, names('tag', 1, 2))
      ),
    })
    renderWithProviders(<ProfileFollowing username="alice" />)

    expect(await screen.findByRole('link', { name: 'artist 10' })).toHaveAttribute('href', '/artists/artist-10')
    expect(screen.getByRole('link', { name: 'venue 1' })).toHaveAttribute('href', '/venues/venue-1')
    expect(screen.getByRole('link', { name: 'tag 2' })).toHaveAttribute('href', '/tags/tag-2')
    expect(screen.queryByText('Labels')).toBeNull()
    expect(screen.queryByText('Festivals')).toBeNull()
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.queryByText(/^Showing/)).toBeNull()
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
  })

  it('opens 100 in place, pages on, drops repeats and moves focus to the first new name', async () => {
    serve({
      'all:10:0': visible(group('artist', 212, names('artist', 1, 10)), group('venue', 12, names('venue', 1, 10))),
      'artist:100:0': visible(group('artist', 212, names('artist', 1, 100))),
      // A follow made since the first page: artist 100 comes back.
      'artist:100:100': visible(group('artist', 213, names('artist', 100, 199))),
      'artist:100:200': visible(group('artist', 213, names('artist', 200, 212))),
    })
    renderWithProviders(<ProfileFollowing username="alice" />)

    const showAll = await screen.findByRole('button', { name: 'Show all 212 artists →' })
    expect(artistNames()).toHaveLength(10)
    expect(screen.getByText('212')).toBeInTheDocument()

    showAll.focus()
    fireEvent.click(showAll)
    expect(await screen.findByText('Showing 100 of 212 artists')).toBeInTheDocument()
    expect(artistNames()).toHaveLength(100)
    expect(screen.getByRole('link', { name: 'artist 11' })).toHaveFocus()
    // The other types stay as they were.
    expect(screen.getByRole('button', { name: 'Show all 12 venues →' })).toBeInTheDocument()

    const next = screen.getByRole('button', { name: 'Show next 100 →' })
    next.focus()
    fireEvent.click(next)
    expect(await screen.findByText('Showing 199 of 213 artists')).toBeInTheDocument()
    expect(artistNames().filter(name => name === 'artist 100')).toHaveLength(1)
    expect(screen.getByRole('link', { name: 'artist 101' })).toHaveFocus()

    fireEvent.click(screen.getByRole('button', { name: 'Show next 13 →' }))
    await screen.findByRole('link', { name: 'artist 212' })
    expect(screen.queryByText(/^Showing/)).toBeNull()
    expect(screen.queryByRole('button', { name: /Show next/ })).toBeNull()
  })

  it('reads the pages again when an unfollow between two of them skipped a name', async () => {
    const all = names('artist', 1, 150)
    const before = {
      'all:10:0': visible(group('artist', 150, all.slice(0, 10))),
      'artist:100:0': visible(group('artist', 150, all.slice(0, 100))),
    }
    serve(before)
    renderWithProviders(<ProfileFollowing username="alice" />)
    fireEvent.click(await screen.findByRole('button', { name: 'Show all 150 artists →' }))
    await screen.findByText('Showing 100 of 150 artists')

    // Artist 1 is unfollowed: offset 100 now starts at artist 102.
    const left = all.slice(1)
    serve({
      'artist:100:0': visible(group('artist', 149, left.slice(0, 100))),
      'artist:100:100': visible(group('artist', 149, left.slice(100))),
    })
    fireEvent.click(screen.getByRole('button', { name: 'Show next 50 →' }))
    expect(await screen.findByRole('link', { name: 'artist 101' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'artist 1' })).toBeNull()
    expect(artistNames()).toHaveLength(149)
  })

  it('keeps the names on screen when a refresh fails, and drops them once the member hides them', async () => {
    serve({ 'all:10:0': visible(group('artist', 1, names('artist', 1, 1))) })
    const { queryClient } = renderWithProviders(<ProfileFollowing username="alice" />)
    await screen.findByRole('link', { name: 'artist 1' })

    serve({ 'all:10:0': Object.assign(new Error('Server error'), { status: 500 }) })
    await act(() => queryClient.refetchQueries())
    expect(screen.getByRole('link', { name: 'artist 1' })).toBeInTheDocument()

    serve({ 'all:10:0': Object.assign(new Error('Not found'), { status: 404 }) })
    await act(() => queryClient.refetchQueries())
    await waitFor(() => expect(screen.queryByText('Following')).toBeNull())
  })

  const countOnly: UserFollowingByType = { names_hidden: true, total: 212, types: [] }

  it.each([
    ['only a count', countOnly, countOnly, /lists hidden by this member/],
    ['nothing', Object.assign(new Error('Not found'), { status: 404 }), Object.assign(new Error('Not found'), { status: 404 }), null],
  ])('redraws the section when the member has since chosen to show %s', async (_case, opened, summary, line) => {
    const first = visible(group('artist', 212, names('artist', 1, 10)))
    serve({ 'all:10:0': first })
    renderWithProviders(<ProfileFollowing username="alice" />)
    const button = await screen.findByRole('button', { name: 'Show all 212 artists →' })

    serve({ 'all:10:0': summary, 'artist:100:0': opened })
    fireEvent.click(button)
    await waitFor(() => expect(screen.queryByText('Artists')).toBeNull())
    if (line) expect(screen.getByText(line)).toBeInTheDocument()
    else expect(screen.queryByText('Following')).toBeNull()
  })

  it('redraws the section when the names are hidden between two pages', async () => {
    serve({
      'all:10:0': visible(group('artist', 212, names('artist', 1, 10))),
      'artist:100:0': visible(group('artist', 212, names('artist', 1, 100))),
    })
    renderWithProviders(<ProfileFollowing username="alice" />)
    fireEvent.click(await screen.findByRole('button', { name: 'Show all 212 artists →' }))
    const next = await screen.findByRole('button', { name: 'Show next 100 →' })

    serve({ 'all:10:0': countOnly, 'artist:100:100': countOnly })
    fireEvent.click(next)
    expect(await screen.findByText(/lists hidden by this member/)).toBeInTheDocument()
    expect(screen.queryByRole('link')).toBeNull()
  })

  it('drops a type whose last name was unfollowed before it was opened', async () => {
    serve({
      'all:10:0': visible(group('artist', 11, names('artist', 1, 10)), group('venue', 1, names('venue', 1, 1))),
    })
    renderWithProviders(<ProfileFollowing username="alice" />)
    const button = await screen.findByRole('button', { name: 'Show all 11 artists →' })

    const left = visible(group('venue', 1, names('venue', 1, 1)))
    serve({ 'all:10:0': left, 'artist:100:0': visible() })
    fireEvent.click(button)
    await waitFor(() => expect(screen.queryByText('Artists')).toBeNull())
    expect(screen.getByRole('link', { name: 'venue 1' })).toBeInTheDocument()
  })

  it('leaves focus on the last name when opening brings no more', async () => {
    serve({
      'all:10:0': visible(group('artist', 11, names('artist', 1, 10))),
      'artist:100:0': visible(group('artist', 10, names('artist', 1, 10))),
    })
    renderWithProviders(<ProfileFollowing username="alice" />)
    const button = await screen.findByRole('button', { name: 'Show all 11 artists →' })
    button.focus()
    fireEvent.click(button)
    await waitFor(() => expect(screen.queryByRole('button')).toBeNull())
    expect(screen.getByRole('link', { name: 'artist 10' })).toHaveFocus()
  })

  it('passes over a new name that has no page when it moves focus', async () => {
    const opened = names('artist', 1, 12)
    opened[10] = { ...opened[10], slug: '' }
    serve({
      'all:10:0': visible(group('artist', 12, opened.slice(0, 10))),
      'artist:100:0': visible(group('artist', 12, opened)),
    })
    renderWithProviders(<ProfileFollowing username="alice" />)
    const button = await screen.findByRole('button', { name: 'Show all 12 artists →' })
    button.focus()
    fireEvent.click(button)
    expect(await screen.findByText('artist 11')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'artist 12' })).toHaveFocus()
  })

  it('starts closed on the next profile, also when that one is already loaded', async () => {
    const queryClient = cachingQueryClient()
    queryClient.setQueryData(
      queryKeys.contributor.followingSummary('bob'),
      visible(group('artist', 20, names('artist', 201, 210)))
    )
    serve({
      'all:10:0': visible(group('artist', 12, names('artist', 1, 10))),
      'artist:100:0': visible(group('artist', 12, names('artist', 1, 12))),
    })
    const { rerender } = renderWithProviders(<ProfileFollowing username="alice" />, { queryClient })
    fireEvent.click(await screen.findByRole('button', { name: 'Show all 12 artists →' }))
    await screen.findByRole('link', { name: 'artist 12' })

    rerender(<ProfileFollowing username="bob" />)
    expect(screen.getByRole('link', { name: 'artist 201' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Show all 20 artists →' })).toBeInTheDocument()
  })

  it('reads a list again on opening, however fresh the cached one is', async () => {
    const queryClient = cachingQueryClient()
    queryClient.setQueryData(queryKeys.contributor.followingExpanded('alice', 'artist'), {
      pages: [{ following: names('artist', 1, 11), total: 11 }],
      pageParams: [0],
    })
    serve({
      'all:10:0': visible(group('artist', 14, names('artist', 1, 10))),
      'artist:100:0': visible(group('artist', 14, names('artist', 1, 14))),
    })
    renderWithProviders(<ProfileFollowing username="alice" />, { queryClient })
    fireEvent.click(await screen.findByRole('button', { name: 'Show all 14 artists →' }))
    expect(await screen.findByRole('link', { name: 'artist 14' })).toBeInTheDocument()
  })

  it('offers "Show all" again when the read fails over a list kept from an earlier visit', async () => {
    const queryClient = cachingQueryClient()
    queryClient.setQueryData(queryKeys.contributor.followingExpanded('alice', 'artist'), {
      pages: [{ following: names('artist', 1, 11), total: 11 }],
      pageParams: [0],
    })
    serve({
      'all:10:0': visible(group('artist', 14, names('artist', 1, 10))),
      'artist:100:0': new Error('down'),
    })
    renderWithProviders(<ProfileFollowing username="alice" />, { queryClient })
    fireEvent.click(await screen.findByRole('button', { name: 'Show all 14 artists →' }))
    expect(await screen.findByText("Couldn't load. Try again.")).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Show all 14 artists →' })).toBeInTheDocument()
    expect(artistNames()).toHaveLength(10)
  })

  it('moves focus to the first new name when a failed open recovers on reconnect', async () => {
    const first = visible(group('artist', 12, names('artist', 1, 10)))
    serve({ 'all:10:0': first, 'artist:100:0': new Error('down') })
    renderWithProviders(<ProfileFollowing username="alice" />)
    const button = await screen.findByRole('button', { name: 'Show all 12 artists →' })
    button.focus()
    fireEvent.click(button)
    await screen.findByText("Couldn't load. Try again.")

    serve({ 'all:10:0': first, 'artist:100:0': visible(group('artist', 12, names('artist', 1, 12))) })
    try {
      act(() => onlineManager.setOnline(false))
      act(() => onlineManager.setOnline(true))
      expect(await screen.findByRole('link', { name: 'artist 11' })).toHaveFocus()
    } finally {
      onlineManager.setOnline(true)
    }
  })

  it('keeps the names when the next page fails, and goes on from there on a retry', async () => {
    const first = visible(group('artist', 112, names('artist', 1, 10)))
    const opened = visible(group('artist', 112, names('artist', 1, 100)))
    serve({ 'all:10:0': first, 'artist:100:0': opened, 'artist:100:100': new Error('down') })
    renderWithProviders(<ProfileFollowing username="alice" />)
    fireEvent.click(await screen.findByRole('button', { name: 'Show all 112 artists →' }))
    const next = await screen.findByRole('button', { name: 'Show next 12 →' })
    next.focus()
    fireEvent.click(next)
    expect(await screen.findByText("Couldn't load. Try again.")).toBeInTheDocument()
    expect(artistNames()).toHaveLength(100)

    serve({ 'all:10:0': first, 'artist:100:0': opened, 'artist:100:100': visible(group('artist', 112, names('artist', 101, 112))) })
    fireEvent.click(screen.getByRole('button', { name: 'Show next 12 →' }))
    expect(await screen.findByRole('link', { name: 'artist 101' })).toHaveFocus()
    expect(artistNames()).toHaveLength(112)
  })

  it('leaves focus alone when the visitor moved on while the names loaded', async () => {
    let answer: (body: UserFollowingByType) => void = () => {}
    serve({
      'all:10:0': visible(group('artist', 12, names('artist', 1, 10))),
      'artist:100:0': new Promise<UserFollowingByType>(resolve => (answer = resolve)),
    })
    renderWithProviders(<ProfileFollowing username="alice" />)
    const button = await screen.findByRole('button', { name: 'Show all 12 artists →' })
    button.focus()
    fireEvent.click(button)
    const elsewhere = screen.getByRole('link', { name: 'artist 2' })
    elsewhere.focus()
    await act(async () => answer(visible(group('artist', 12, names('artist', 1, 12)))))
    expect(await screen.findByRole('link', { name: 'artist 11' })).toBeInTheDocument()
    expect(elsewhere).toHaveFocus()
  })

  it('leaves no control or count line once a list of 100 or fewer is open', async () => {
    serve({
      'all:10:0': visible(group('tag', 14, names('tag', 1, 10))),
      'tag:100:0': visible(group('tag', 14, names('tag', 1, 14))),
    })
    renderWithProviders(<ProfileFollowing username="alice" />)

    fireEvent.click(await screen.findByRole('button', { name: 'Show all 14 tags →' }))
    await screen.findByRole('link', { name: 'tag 14' })
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.queryByText(/^Showing/)).toBeNull()
  })

  it('holds focus on one button through the wait, and asks once', async () => {
    let arrive!: (body: UserFollowingByType) => void
    serve({
      'all:10:0': visible(group('artist', 12, names('artist', 1, 10))),
      'artist:100:0': new Promise<UserFollowingByType>(resolve => { arrive = resolve }),
    })
    renderWithProviders(<ProfileFollowing username="alice" />)

    const button = await screen.findByRole('button', { name: 'Show all 12 artists →' })
    button.focus()
    fireEvent.click(button)
    const waiting = await screen.findByRole('button', { name: 'Loading artists' })
    expect(waiting).toBe(button)
    expect(waiting).toHaveFocus()
    expect(waiting).toHaveAttribute('aria-disabled', 'true')
    fireEvent.click(waiting)
    expect(mockApiRequest).toHaveBeenCalledTimes(2)

    await act(async () => arrive(visible(group('artist', 12, names('artist', 1, 12)))))
    expect(await screen.findByRole('link', { name: 'artist 11' })).toHaveFocus()
  })

  it('puts "Show all" back after a failed open, and a press retries', async () => {
    const summary = visible(group('artist', 12, names('artist', 1, 10)))
    serve({ 'all:10:0': summary, 'artist:100:0': new Error('offline') })
    renderWithProviders(<ProfileFollowing username="alice" />)

    fireEvent.click(await screen.findByRole('button', { name: 'Show all 12 artists →' }))
    // One element is both what is seen and what is announced.
    const line = await screen.findByText("Couldn't load. Try again.")
    expect(line).toHaveRole('status')
    expect(line).not.toHaveClass('sr-only')
    expect(artistNames()).toHaveLength(10)

    serve({ 'all:10:0': summary, 'artist:100:0': visible(group('artist', 12, names('artist', 1, 12))) })
    fireEvent.click(screen.getByRole('button', { name: 'Show all 12 artists →' }))
    await screen.findByRole('link', { name: 'artist 12' })
    expect(artistNames()).toHaveLength(12)
    expect(screen.queryByText(/Couldn't load/)).toBeNull()
  })

  it('says a failed open under the type it belongs to', async () => {
    serve({
      'all:10:0': visible(group('artist', 12, names('artist', 1, 10)), group('venue', 14, names('venue', 1, 10))),
      'artist:100:0': new Error('down'),
    })
    renderWithProviders(<ProfileFollowing username="alice" />)

    const showArtists = await screen.findByRole('button', { name: 'Show all 12 artists →' })
    fireEvent.click(showArtists)
    const line = await screen.findByText("Couldn't load. Try again.")
    expect(showArtists.closest('dd')).toContainElement(line)
    expect(screen.getByRole('button', { name: 'Show all 14 venues →' })).toBeInTheDocument()
  })

  it('renders a count line and no names when the member hides them', async () => {
    serve({ 'all:10:0': { names_hidden: true, total: 42, types: [] } })
    renderWithProviders(<ProfileFollowing username="alice" />)

    expect(await screen.findByText('42')).toBeInTheDocument()
    expect(screen.getByText(/lists hidden by this member/)).toBeInTheDocument()
    expect(screen.queryByRole('link')).toBeNull()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it.each([
    ['a 404', Object.assign(new Error('Not found'), { status: 404 })],
    ['a visitor and nothing followed', visible()],
    ['a hidden list of nothing', { names_hidden: true, total: 0, types: [] }],
    // Radio shows are followed but not listed here.
    ['a visitor and only unlisted follows', { names_hidden: false, total: 3, types: [] }],
  ])('renders nothing for %s', async (_case, answer) => {
    serve({ 'all:10:0': answer })
    const { container } = renderWithProviders(<ProfileFollowing username="alice" />)
    await waitFor(() => expect(mockApiRequest).toHaveBeenCalled())
    await act(async () => {})
    expect(container).toBeEmptyDOMElement()
  })

  it('shows Manage to the owner only', async () => {
    serve({ 'all:10:0': visible(group('artist', 1, names('artist', 1, 1))) })
    const { unmount } = renderWithProviders(<ProfileFollowing username="alice" isOwner />)
    expect(await screen.findByRole('link', { name: /manage who you follow/i })).toHaveAttribute(
      'href',
      '/library?tab=artists'
    )
    unmount()

    renderWithProviders(<ProfileFollowing username="alice" />)
    await screen.findByRole('link', { name: 'artist 1' })
    expect(screen.queryByRole('link', { name: /manage who you follow/i })).toBeNull()
  })

  it.each([
    ['nothing', visible()],
    ['only radio shows', { names_hidden: false, total: 3, types: [] }],
  ])('prompts an owner who follows %s to browse', async (_case, answer) => {
    serve({ 'all:10:0': answer })
    renderWithProviders(<ProfileFollowing username="alice" isOwner />)
    expect(await screen.findByText(/Shape your taste graph and get show alerts/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /^browse$/i })).toHaveAttribute('href', '/artists')
    expect(screen.queryByRole('link', { name: /manage who you follow/i })).toBeNull()
  })
})
