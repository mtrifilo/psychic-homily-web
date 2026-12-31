import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen, within, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import type { ReleaseListItem, ReleaseDetail } from '../types'

vi.mock('next/navigation', () => ({
  useRouter: () => ({ replace: vi.fn() }),
  usePathname: () => '/admin',
  useSearchParams: () => new URLSearchParams(window.location.search),
}))

/** Moves the address without the spied history methods seeing it. */
const goTo = (query: string) =>
  History.prototype.replaceState.call(window.history, null, '', `/admin?${query}`)

// Data hooks: useReleases drives the admin list; useRelease backs the edit form.
const mockUseReleases = vi.fn()
const mockUseRelease = vi.fn()
vi.mock('../hooks/useReleases', () => ({
  useReleases: (opts: unknown) => mockUseReleases(opts),
  useRelease: (opts: unknown) => mockUseRelease(opts),
}))

// Artist search inside the create-form ArtistPicker.
vi.mock('@/features/artists', () => ({
  useArtistSearch: () => ({ data: { artists: [] as unknown[] }, isLoading: false }),
}))

// Admin mutations. Capture the create/update/delete spies so dialog flows can
// assert wiring without a live backend.
const mockCreate = vi.fn()
const mockUpdate = vi.fn()
const mockDelete = vi.fn()
const mockAddLink = vi.fn()
const mockRemoveLink = vi.fn()
vi.mock('../hooks/useAdminReleases', () => ({
  useCreateRelease: () => ({ mutate: mockCreate, isPending: false }),
  useUpdateRelease: () => ({ mutate: mockUpdate, isPending: false }),
  useDeleteRelease: () => ({ mutate: mockDelete, isPending: false }),
  useAddReleaseLink: () => ({ mutate: mockAddLink, isPending: false }),
  useRemoveReleaseLink: () => ({ mutate: mockRemoveLink, isPending: false }),
}))

import {
  ReleaseManagement,
  CreateReleaseForm,
  EditReleaseFormFields,
} from './ReleaseManagement'

function makeListItem(
  overrides: Partial<ReleaseListItem> = {}
): ReleaseListItem {
  return {
    id: 1,
    title: 'In Rainbows',
    slug: 'in-rainbows',
    release_type: 'lp',
    release_year: 2007,
    cover_art_url: null,
    artist_count: 1,
    artists: [{ id: 1, name: 'Radiohead', slug: 'radiohead' }],
    label_name: null,
    label_slug: null,
    ...overrides,
  }
}

function makeDetail(overrides: Partial<ReleaseDetail> = {}): ReleaseDetail {
  return {
    id: 1,
    title: 'In Rainbows',
    slug: 'in-rainbows',
    release_type: 'lp',
    release_year: 2007,
    release_date: null,
    cover_art_url: null,
    cover_art_source: null,
    cover_art_source_url: null,
    description: null,
    artists: [{ id: 1, slug: 'radiohead', name: 'Radiohead', role: 'main' }],
    labels: [],
    external_links: [],
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
    ...overrides,
  }
}

describe('ReleaseManagement', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.spyOn(window.history, 'pushState')
    vi.spyOn(window.history, 'replaceState')
    goTo('tab=releases')
    mockUseReleases.mockReturnValue({
      data: { releases: [], total: 0, limit: 50, offset: 0 },
      isLoading: false,
      error: null,
    })
    mockUseRelease.mockReturnValue({ data: undefined, isLoading: false })
  })

  it('renders the management header and New Release action', () => {
    renderWithProviders(<ReleaseManagement />)
    expect(
      screen.getByRole('heading', { level: 2, name: 'Releases' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /New Release/ })
    ).toBeInTheDocument()
  })

  it('shows a spinner while releases load', () => {
    mockUseReleases.mockReturnValue({
      data: undefined,
      isLoading: true,
      error: null,
    })
    const { container } = renderWithProviders(<ReleaseManagement />)
    expect(container.querySelector('.animate-spin')).toBeInTheDocument()
  })

  it('shows an error banner when the query fails', () => {
    mockUseReleases.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: new Error('Failed to load releases'),
    })
    renderWithProviders(<ReleaseManagement />)
    expect(screen.getByText('Failed to load releases')).toBeInTheDocument()
  })

  it('renders the empty state when there are no releases', () => {
    renderWithProviders(<ReleaseManagement />)
    expect(screen.getByText('No Releases Found')).toBeInTheDocument()
  })

  it('lists releases with their type label and year', () => {
    mockUseReleases.mockReturnValue({
      data: {
        releases: [
          makeListItem({ id: 1, title: 'In Rainbows', release_type: 'lp' }),
          makeListItem({
            id: 2,
            title: 'Spirit of Eden',
            release_type: 'ep',
            release_year: 1988,
          }),
        ],
        total: 2,
        limit: 50,
        offset: 0,
      },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<ReleaseManagement />)
    expect(screen.getByText('In Rainbows')).toBeInTheDocument()
    expect(screen.getByText('Spirit of Eden')).toBeInTheDocument()
    expect(screen.getByText('2 releases')).toBeInTheDocument()
  })

  it('lazy-loads a small archive thumbnail for each row', () => {
    const stored =
      'https://coverartarchive.org/release-group/14c330e3-3445-42af-a0c8-3a91fae3b788/front'
    mockUseReleases.mockReturnValue({
      data: {
        releases: [makeListItem({ cover_art_url: stored })],
        total: 1,
        limit: 50,
        offset: 0,
      },
      isLoading: false,
      error: null,
    })
    const { container } = renderWithProviders(<ReleaseManagement />)
    const img = container.querySelector('img')
    expect(img).toHaveAttribute('src', `${stored}-250`)
    expect(img).toHaveAttribute('loading', 'lazy')
  })

  it('sends the settled search and the type to the server, from page one', async () => {
    goTo('tab=releases&type=lp&page=3')
    mockUseReleases.mockReturnValue({
      data: { releases: [makeListItem()], total: 120, limit: 50, offset: 100 },
      isLoading: false,
      error: null,
    })
    const user = userEvent.setup()
    renderWithProviders(<ReleaseManagement />)
    expect(mockUseReleases).toHaveBeenLastCalledWith({
      releaseType: 'lp',
      search: undefined,
      limit: 50,
      offset: 100,
    })

    await user.type(screen.getByPlaceholderText('Search releases...'), 'kid')

    await waitFor(() =>
      expect(window.history.replaceState).toHaveBeenCalledExactlyOnceWith(null, '', '/admin?tab=releases&type=lp&search=kid')
    )
  })

  it('reads the search from the address and reports the total of every page', () => {
    goTo('tab=releases&search=night&page=2')
    mockUseReleases.mockReturnValue({
      data: { releases: [makeListItem()], total: 1968, limit: 50, offset: 50 },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<ReleaseManagement />)

    expect(screen.getByPlaceholderText('Search releases...')).toHaveValue('night')
    expect(mockUseReleases).toHaveBeenLastCalledWith(
      expect.objectContaining({ search: 'night', offset: 50 })
    )
    expect(screen.getByText('1,968 releases matching "night"')).toBeInTheDocument()
    const pager = screen.getByRole('navigation', { name: 'Releases pagination' })
    expect(within(pager).getAllByRole('link', { name: 'Next' })[0]).toHaveAttribute(
      'href',
      '/admin?tab=releases&search=night&page=3'
    )
  })

  it('does not say nothing was found while a new search is read', () => {
    const empty = { data: { releases: [], total: 0 }, isLoading: false, error: null }
    mockUseReleases.mockReturnValue({ ...empty, isPlaceholderData: true })
    const { rerender } = renderWithProviders(<ReleaseManagement />)
    expect(screen.queryByText('No Releases Found')).not.toBeInTheDocument()

    mockUseReleases.mockReturnValue({ ...empty, isPlaceholderData: false })
    rerender(<ReleaseManagement />)
    expect(screen.getByText('No Releases Found')).toBeInTheDocument()
  })

  it('keeps typing that is newer than the search arriving in the address', async () => {
    const user = userEvent.setup()
    const { rerender } = renderWithProviders(<ReleaseManagement />)
    const box = screen.getByPlaceholderText('Search releases...')

    await user.type(box, 'ni')
    await waitFor(() => expect(window.history.replaceState).toHaveBeenCalled())
    await user.type(box, 'ght')
    goTo('tab=releases&search=ni')
    rerender(<ReleaseManagement />)
    expect(box).toHaveValue('night')

    // Back: the address changes to a search this box did not send.
    goTo('tab=releases&search=older')
    rerender(<ReleaseManagement />)
    expect(box).toHaveValue('older')
  })

  it('writes the search as the box is left, and asks again for a term it went back on', async () => {
    const user = userEvent.setup()
    renderWithProviders(<ReleaseManagement />)
    const box = screen.getByPlaceholderText('Search releases...')

    for (const term of ['kid', '', 'kid']) {
      await user.clear(box)
      if (term) await user.type(box, term)
      await user.tab()
      expect(new URLSearchParams(window.location.search).get('search') ?? '').toBe(term)
    }
    expect(window.history.pushState).not.toHaveBeenCalled()
  })

  it('renders the type filter as the DS Select with the All sentinel', () => {
    // PSY-924: the native <select> filter became a Radix combobox. The "All
    // Types" option is the FILTER_SELECT_ALL sentinel ('') round-tripped to ''
    // for the query — assert the trigger defaults to "All Types".
    renderWithProviders(<ReleaseManagement />)
    const typeSelect = screen.getByRole('combobox', { name: 'Filter by type' })
    expect(typeSelect).toHaveTextContent('All Types')
  })

  it('writes the chosen type to the address, and All Types back to none', async () => {
    const user = userEvent.setup()
    goTo('tab=releases&search=night&page=2')
    const { rerender } = renderWithProviders(<ReleaseManagement />)

    await user.click(screen.getByRole('combobox', { name: 'Filter by type' }))
    await user.click(await screen.findByRole('option', { name: 'EP' }))
    expect(window.history.pushState).toHaveBeenLastCalledWith(null, '', '/admin?tab=releases&search=night&type=ep')

    goTo('tab=releases&search=night&type=ep')
    rerender(<ReleaseManagement />)
    expect(mockUseReleases).toHaveBeenLastCalledWith(
      expect.objectContaining({ releaseType: 'ep', offset: 0 })
    )

    await user.click(screen.getByRole('combobox', { name: 'Filter by type' }))
    await user.click(await screen.findByRole('option', { name: 'All Types' }))
    expect(window.history.pushState).toHaveBeenLastCalledWith(null, '', '/admin?tab=releases&search=night')
  })

  it('leaves a type the list does not know unfiltered', () => {
    goTo('tab=releases&type=bogus')
    renderWithProviders(<ReleaseManagement />)
    expect(mockUseReleases).toHaveBeenLastCalledWith(
      expect.objectContaining({ releaseType: undefined })
    )
  })

  it('opens the create dialog from the New Release button', async () => {
    const user = userEvent.setup()
    renderWithProviders(<ReleaseManagement />)

    await user.click(screen.getByRole('button', { name: /New Release/ }))

    const dialog = await screen.findByRole('dialog')
    // "Create Release" appears twice in the dialog (title + submit button);
    // assert the title specifically.
    expect(
      within(dialog).getByRole('heading', { name: 'Create Release' })
    ).toBeInTheDocument()
    expect(within(dialog).getByLabelText(/Title/)).toBeInTheDocument()
  })

  it('validates that a title is required before creating', async () => {
    const user = userEvent.setup()
    renderWithProviders(<ReleaseManagement />)

    await user.click(screen.getByRole('button', { name: /New Release/ }))
    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: 'Create Release' })
    )

    expect(within(dialog).getByText('Title is required')).toBeInTheDocument()
    expect(mockCreate).not.toHaveBeenCalled()
  })

  it('submits a valid create payload through the mutation', async () => {
    const user = userEvent.setup()
    renderWithProviders(<ReleaseManagement />)

    await user.click(screen.getByRole('button', { name: /New Release/ }))
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText(/Title/), 'New Album')
    await user.click(
      within(dialog).getByRole('button', { name: 'Create Release' })
    )

    expect(mockCreate).toHaveBeenCalledTimes(1)
    expect(mockCreate.mock.calls[0][0]).toMatchObject({ title: 'New Album' })
  })

  it('opens the edit dialog and loads the selected release', async () => {
    const user = userEvent.setup()
    mockUseReleases.mockReturnValue({
      data: {
        releases: [makeListItem({ id: 7, title: 'Editable' })],
        total: 1,
        limit: 50,
        offset: 0,
      },
      isLoading: false,
      error: null,
    })
    mockUseRelease.mockReturnValue({
      data: makeDetail({ id: 7, title: 'Editable' }),
      isLoading: false,
    })
    renderWithProviders(<ReleaseManagement />)

    // Row actions are icon-only buttons; identify edit by its lucide glyph.
    const editButtons = screen.getAllByRole('button')
    const pencil = editButtons.find((b) =>
      b.querySelector('.lucide-pencil')
    )
    expect(pencil).toBeDefined()
    await user.click(pencil!)

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Edit Release')).toBeInTheDocument()
    expect(within(dialog).getByDisplayValue('Editable')).toBeInTheDocument()
  })

  it('opens the delete confirmation with the release title', async () => {
    const user = userEvent.setup()
    mockUseReleases.mockReturnValue({
      data: {
        releases: [makeListItem({ id: 9, title: 'Doomed Release' })],
        total: 1,
        limit: 50,
        offset: 0,
      },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<ReleaseManagement />)

    const trashButton = screen
      .getAllByRole('button')
      .find((b) => b.querySelector('.lucide-trash2'))
    expect(trashButton).toBeDefined()
    await user.click(trashButton!)

    const dialog = await screen.findByRole('dialog')
    // "Delete Release" is both the dialog title and the confirm button.
    expect(
      within(dialog).getByRole('heading', { name: 'Delete Release' })
    ).toBeInTheDocument()
    expect(within(dialog).getByText(/Doomed Release/)).toBeInTheDocument()
  })

  it('calls the delete mutation when confirmed', async () => {
    const user = userEvent.setup()
    mockUseReleases.mockReturnValue({
      data: {
        releases: [makeListItem({ id: 9, title: 'Doomed Release' })],
        total: 1,
        limit: 50,
        offset: 0,
      },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<ReleaseManagement />)

    const trashButton = screen
      .getAllByRole('button')
      .find((b) => b.querySelector('.lucide-trash2'))
    await user.click(trashButton!)

    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete Release' })
    )

    expect(mockDelete).toHaveBeenCalledWith(9, expect.anything())
  })

  describe('EditReleaseFormFields: release switch resets fields via key prop', () => {
    // Pins PSY-768: the inner form initializes local state from the release
    // prop on mount, with no useEffect and no `initialized` ratchet. Callers
    // pass `key={release.id}` so React unmounts + remounts with fresh state
    // when the release switches. The two assertions below are the
    // load-bearing pair — without both, a future maintainer could re-add a
    // release-prop-based reset and the tests would still pass.

    it('resets fields when re-rendered with a different release (via key prop)', async () => {
      const user = userEvent.setup()
      const releaseA = makeDetail({
        id: 1,
        title: 'Release A',
        release_year: 2020,
        description: 'A',
      })
      const releaseB = makeDetail({
        id: 2,
        title: 'Release B',
        release_year: 2024,
        description: 'B',
      })

      const { rerender } = renderWithProviders(
        <EditReleaseFormFields
          key={releaseA.id}
          release={releaseA}
          open
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      )

      const titleInput = screen.getByLabelText(/Title \*/i)
      expect(titleInput).toHaveValue('Release A')

      await user.clear(titleInput)
      await user.type(titleInput, 'Dirty Edit')
      expect(titleInput).toHaveValue('Dirty Edit')

      rerender(
        <EditReleaseFormFields
          key={releaseB.id}
          release={releaseB}
          open
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      )

      // Re-query after rerender — the key change unmounts the previous input.
      expect(screen.getByLabelText(/Title \*/i)).toHaveValue('Release B')
      expect(screen.getByLabelText(/Year/i)).toHaveValue(2024)
      expect(screen.getByLabelText(/Description/i)).toHaveValue('B')
    })

    it('preserves dirty edits when re-rendered with the same key', async () => {
      const user = userEvent.setup()
      const release = makeDetail({ id: 1, title: 'Release A' })

      const { rerender } = renderWithProviders(
        <EditReleaseFormFields
          key={release.id}
          release={release}
          open
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      )

      const titleInput = screen.getByLabelText(/Title \*/i)
      await user.clear(titleInput)
      await user.type(titleInput, 'Dirty Edit')

      rerender(
        <EditReleaseFormFields
          key={release.id}
          release={release}
          open
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      )

      expect(screen.getByLabelText(/Title \*/i)).toHaveValue('Dirty Edit')
    })
  })

  // Pins the PSY-930 Dialog->Sheet migration: AdminFormLayout keeps the create
  // form mounted across the Sheet close animation, so the form must clear its
  // own state when it (re)opens. Mirrors CreateStationForm's reset-on-open test.
  describe('CreateReleaseForm reset-on-open (PSY-930)', () => {
    it('clears entered field values when the Sheet is closed and reopened', async () => {
      const user = userEvent.setup()
      const { rerender } = renderWithProviders(
        <CreateReleaseForm open={false} onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      )

      rerender(
        <CreateReleaseForm open onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      )
      const titleInput = screen.getByLabelText(/Title \*/i)
      await user.type(titleInput, 'My Album')
      expect(titleInput).toHaveValue('My Album')

      rerender(
        <CreateReleaseForm open={false} onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      )
      rerender(
        <CreateReleaseForm open onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      )
      expect(screen.getByLabelText(/Title \*/i)).toHaveValue('')
    })
  })

  // PSY-1996. The admin surface is the one place a refused row must stay
  // visible: it is where someone removes it. So it shows the value as inert
  // text rather than as a link, and keeps the Remove control.
  describe('external-link gate in the edit sheet', () => {
    it('links a conforming row and renders a refused one as inert text', () => {
      renderWithProviders(
        <EditReleaseFormFields
          key={1}
          release={makeDetail({
            id: 1,
            external_links: [
              {
                id: 10,
                platform: 'bandcamp',
                url: 'https://kingbuffalo.bandcamp.com/album/regenerator',
              },
              {
                id: 11,
                platform: 'bandcamp',
                url: 'https://bandcamp-checkout.evil.test/album/x',
              },
            ],
          })}
          open
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      )

      expect(
        document.querySelector(
          'a[href="https://kingbuffalo.bandcamp.com/album/regenerator"]'
        )
      ).not.toBeNull()
      expect(
        document.querySelector(
          'a[href="https://bandcamp-checkout.evil.test/album/x"]'
        )
      ).toBeNull()
      expect(screen.getByText('Not shown publicly:')).toBeInTheDocument()
      expect(
        screen.getByLabelText(
          'Remove link https://bandcamp-checkout.evil.test/album/x'
        )
      ).toBeInTheDocument()
    })

    it('refuses an off-platform URL before it is posted', async () => {
      const user = userEvent.setup()
      renderWithProviders(
        <EditReleaseFormFields
          key={1}
          release={makeDetail({ id: 1, external_links: [] })}
          open
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      )

      await user.type(
        screen.getByLabelText('External link URL'),
        'https://evil.test/album/x'
      )

      expect(
        screen.getByText(/must be an http or https URL on bandcamp\.com/)
      ).toBeInTheDocument()
      expect(
        screen.getByRole('button', { name: 'Add external link' })
      ).toBeDisabled()
    })
  })
})
