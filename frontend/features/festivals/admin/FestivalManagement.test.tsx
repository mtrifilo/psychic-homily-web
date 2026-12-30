import { describe, it, expect, vi, beforeEach } from 'vitest'
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import type { FestivalDetail, FestivalListItem } from '../types'

// Read hooks
const mockUseFestivals = vi.fn()
const mockUseFestival = vi.fn()
const mockUseFestivalLineup = vi.fn()
const mockUseFestivalVenues = vi.fn()
vi.mock('../hooks/useFestivals', () => ({
  useFestivals: (opts: unknown) => mockUseFestivals(opts),
  useFestival: (opts: unknown) => mockUseFestival(opts),
  useFestivalLineup: (opts: unknown) => mockUseFestivalLineup(opts),
  useFestivalVenues: (opts: unknown) => mockUseFestivalVenues(opts),
}))

const {
  createFestival, updateFestival, addEntry, removeEntry, updateEntry, cancelDay, restoreDay,
  searchArtists,
} = vi.hoisted(() => ({
  createFestival: vi.fn(),
  updateFestival: vi.fn(),
  addEntry: vi.fn(),
  removeEntry: vi.fn(),
  updateEntry: vi.fn(),
  cancelDay: vi.fn(),
  restoreDay: vi.fn(),
  searchArtists: { current: [] as unknown[] },
}))

// Admin mutation hooks. The factory is hoisted above module scope by vitest,
// so the no-op return value is inlined rather than referencing an outer const.
vi.mock('../hooks/useAdminFestivals', () => {
  const noopMutation = () => ({ mutate: vi.fn(), isPending: false })
  return {
    useCreateFestival: () => ({ mutate: createFestival, isPending: false }),
    useUpdateFestival: () => ({ mutate: updateFestival, isPending: false }),
    useDeleteFestival: noopMutation,
    useAddFestivalArtist: () => ({ mutate: addEntry, isPending: false }),
    useUpdateLineupEntry: () => ({ mutate: updateEntry, isPending: false }),
    useRemoveLineupEntry: () => ({ mutate: removeEntry, isPending: false }),
    useCancelFestivalDay: () => ({ mutate: cancelDay, isPending: false }),
    useRestoreFestivalDay: () => ({ mutate: restoreDay, isPending: false }),
    useAddFestivalVenue: noopMutation,
    useRemoveFestivalVenue: noopMutation,
  }
})

// Search hooks pulled in by the lineup/venue management panels
vi.mock('@/features/artists/hooks/useArtistSearch', () => ({
  useArtistSearch: () => ({ data: { artists: searchArtists.current }, isLoading: false }),
}))
vi.mock('@/features/venues/hooks/useVenueSearch', () => ({
  useVenueSearch: () => ({ data: { venues: [] as unknown[] }, isLoading: false }),
}))

import {
  FestivalManagement,
  CreateFestivalForm,
  EditFestivalFormFields,
} from './FestivalManagement'

function makeFestival(overrides: Partial<FestivalListItem> = {}): FestivalListItem {
  return {
    id: 1,
    name: 'FORM Arcosanti',
    slug: 'form-arcosanti-2025',
    series_slug: 'form-arcosanti',
    edition_year: 2025,
    city: 'Mayer',
    state: 'AZ',
    start_date: '2025-05-09',
    end_date: '2025-05-11',
    status: 'confirmed',
    artist_count: 12,
    venue_count: 1,
    ...overrides,
  }
}

function makeFestivalDetail(
  overrides: Partial<FestivalDetail> = {}
): FestivalDetail {
  return {
    id: 1,
    name: 'FORM Arcosanti',
    slug: 'form-arcosanti-2025',
    series_slug: 'form-arcosanti',
    edition_year: 2025,
    description: 'A music + arts festival.',
    location_name: 'Arcosanti',
    city: 'Mayer',
    state: 'AZ',
    country: 'US',
    start_date: '2025-05-09',
    end_date: '2025-05-11',
    website: 'https://experienceform.com',
    ticket_url: null,
    flyer_url: null,
    status: 'confirmed',
    cancelled_source_url: null,
    social: null,
    lineup_order: 'unknown',
    artist_count: 0,
    venue_count: 0,
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
    ...overrides,
  }
}

describe('FestivalManagement', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    searchArtists.current = []
    mockUseFestival.mockReturnValue({ data: undefined, isLoading: false })
    mockUseFestivalLineup.mockReturnValue({
      data: { artists: [], count: 0 },
      isLoading: false,
    })
    mockUseFestivalVenues.mockReturnValue({
      data: { venues: [], count: 0 },
      isLoading: false,
    })
  })

  it('shows the loading spinner while festivals are fetching', () => {
    mockUseFestivals.mockReturnValue({
      data: undefined,
      isLoading: true,
      error: null,
    })
    renderWithProviders(<FestivalManagement />)
    // Loading state uses an inline Loader2 icon (not the shared LoadingSpinner
    // primitive), so the role="status" gain doesn't reach this site. Target
    // the animation class, which is the stable hook for inline spinners.
    expect(document.querySelector('.animate-spin')).toBeInTheDocument()
  })

  it('renders an error banner when the query fails', () => {
    mockUseFestivals.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: new Error('load failed'),
    })
    renderWithProviders(<FestivalManagement />)
    expect(screen.getByText('load failed')).toBeInTheDocument()
  })

  it('renders the status filter as the DS Select with the All sentinel', () => {
    // PSY-924: native <select> filter is now a Radix combobox; "All Statuses"
    // is the FILTER_SELECT_ALL sentinel round-tripped to '' for the query.
    mockUseFestivals.mockReturnValue({
      data: { festivals: [], count: 0 },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalManagement />)
    const statusSelect = screen.getByRole('combobox', { name: 'Filter by status' })
    expect(statusSelect).toHaveTextContent('All Statuses')
  })

  it('passes the selected status filter through to useFestivals', async () => {
    const user = userEvent.setup()
    mockUseFestivals.mockReturnValue({
      data: { festivals: [], count: 0 },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalManagement />)

    await user.click(screen.getByRole('combobox', { name: 'Filter by status' }))
    await user.click(await screen.findByRole('option', { name: 'Cancelled' }))

    expect(mockUseFestivals).toHaveBeenLastCalledWith({ status: 'cancelled' })
  })

  it('round-trips the All sentinel back to no status filter', async () => {
    // Guards the sentinel: "All Statuses" must clear status ('' → undefined),
    // not pass the literal 'all' to the backend query.
    const user = userEvent.setup()
    mockUseFestivals.mockReturnValue({
      data: { festivals: [], count: 0 },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalManagement />)

    await user.click(screen.getByRole('combobox', { name: 'Filter by status' }))
    await user.click(await screen.findByRole('option', { name: 'Cancelled' }))
    expect(mockUseFestivals).toHaveBeenLastCalledWith({ status: 'cancelled' })

    await user.click(screen.getByRole('combobox', { name: 'Filter by status' }))
    await user.click(await screen.findByRole('option', { name: 'All Statuses' }))
    expect(mockUseFestivals).toHaveBeenLastCalledWith({ status: undefined })
  })

  it('renders the empty state when there are no festivals', () => {
    mockUseFestivals.mockReturnValue({
      data: { festivals: [], count: 0 },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalManagement />)
    expect(screen.getByText('No Festivals Found')).toBeInTheDocument()
    expect(
      screen.getByText(/No festivals yet\. Create your first festival/)
    ).toBeInTheDocument()
  })

  it('lists festivals with their status and a count', () => {
    mockUseFestivals.mockReturnValue({
      data: {
        festivals: [
          makeFestival({ id: 1, name: 'FORM Arcosanti' }),
          makeFestival({ id: 2, name: 'Desert Daze', status: 'announced' }),
        ],
        count: 2,
      },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalManagement />)

    expect(screen.getByText('FORM Arcosanti')).toBeInTheDocument()
    expect(screen.getByText('Desert Daze')).toBeInTheDocument()
    expect(screen.getByText('2 festivals')).toBeInTheDocument()
    // "Confirmed"/"Announced" also appear as <option> text in the status
    // filter; the row status badges are <div>s, so filter to those.
    const confirmedBadges = screen
      .getAllByText('Confirmed')
      .filter((el) => el.tagName === 'DIV')
    expect(confirmedBadges).toHaveLength(1)
    const announcedBadges = screen
      .getAllByText('Announced')
      .filter((el) => el.tagName === 'DIV')
    expect(announcedBadges).toHaveLength(1)
  })

  it('filters the list client-side by the debounced search input', async () => {
    const user = userEvent.setup()
    mockUseFestivals.mockReturnValue({
      data: {
        festivals: [
          makeFestival({ id: 1, name: 'FORM Arcosanti' }),
          makeFestival({ id: 2, name: 'Desert Daze' }),
        ],
        count: 2,
      },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalManagement />)

    await user.type(screen.getByPlaceholderText('Search festivals...'), 'desert')

    await waitFor(() =>
      expect(screen.queryByText('FORM Arcosanti')).not.toBeInTheDocument()
    )
    expect(screen.getByText('Desert Daze')).toBeInTheDocument()
    expect(screen.getByText(/matching "desert"/)).toBeInTheDocument()
  })

  describe('lineup panel with an artist on two days', () => {
    const entry = (id: number, day_date: string) => ({
      id,
      artist_id: 9,
      artist_slug: 'phish',
      artist_name: 'Phish',
      text_only: false,
      act_kind: null,
      billing_tier: 'not_stated',
      position: 0,
      day_date,
      stage: null,
      set_time: null,
      venue_id: null,
    })

    async function openLineup() {
      const user = userEvent.setup()
      mockUseFestivals.mockReturnValue({
        data: { festivals: [makeFestival()], count: 1 },
        isLoading: false,
        error: null,
      })
      mockUseFestivalLineup.mockReturnValue({
        data: {
          artists: [
            entry(901, '2025-05-09'),
            entry(902, '2025-05-11'),
            {
              ...entry(903, '2025-05-11'),
              artist_id: null,
              artist_slug: '',
              artist_name: 'Jane Doe',
              text_only: true,
              act_kind: 'comedy',
            },
          ],
          count: 3,
        },
        isLoading: false,
      })
      renderWithProviders(<FestivalManagement />)
      await user.click(screen.getByTitle('Manage lineup'))
      return user
    }

    it('counts the artist once and removes the chosen day by its entry id', async () => {
      const user = await openLineup()
      expect(screen.getByText('1 artist in lineup')).toBeInTheDocument()
      expect(screen.getByText('Jane Doe')).toBeInTheDocument()

      await user.click(
        screen.getByRole('button', { name: 'Remove Phish from lineup on 2025-05-11' })
      )
      expect(removeEntry).toHaveBeenCalledTimes(1)
      expect(removeEntry.mock.calls[0][0]).toEqual({ festivalId: 1, entryId: 902 })
    })

    it('shows a refused day inside the edit dialog', async () => {
      updateEntry.mockImplementation((_vars, { onError }) =>
        onError(new Error('artist already in festival lineup'))
      )
      const user = await openLineup()
      await user.click(
        screen.getByRole('button', { name: 'Edit lineup entry for Phish on 2025-05-11' })
      )
      const dialog = screen.getByRole('dialog')
      await user.click(within(dialog).getByRole('button', { name: 'Save Changes' }))

      expect(updateEntry.mock.calls[0][0]).toMatchObject({ festivalId: 1, entryId: 902 })
      expect(within(dialog).getByText('artist already in festival lineup')).toBeInTheDocument()
    })

    it('sends a position only when it was changed', async () => {
      const user = await openLineup()
      await user.click(
        screen.getByRole('button', { name: 'Edit lineup entry for Phish on 2025-05-11' })
      )
      const dialog = screen.getByRole('dialog')
      const save = within(dialog).getByRole('button', { name: 'Save Changes' })
      fireEvent.change(within(dialog).getByPlaceholderText('Main Stage'), {
        target: { value: 'Tent' },
      })
      await user.click(save)
      expect(updateEntry.mock.calls[0][0].data).toMatchObject({ stage: 'Tent' })
      expect(updateEntry.mock.calls[0][0].data.position).toBeUndefined()

      const position = dialog.querySelector('input[type="number"]') as HTMLInputElement
      fireEvent.change(position, { target: { value: '4' } })
      await user.click(save)
      expect(updateEntry.mock.calls[1][0].data.position).toBe(4)
    })

    it('clears a given position after the act is added', async () => {
      addEntry.mockImplementation((_vars, { onSuccess }) => onSuccess())
      searchArtists.current = [{ id: 12, name: 'Goose', city: null }]
      const user = await openLineup()
      const position = document.querySelector('input[type="number"]') as HTMLInputElement
      fireEvent.change(position, { target: { value: '3' } })
      await user.type(screen.getByPlaceholderText('Search artists to add...'), 'goose')
      await user.click(screen.getByRole('button', { name: /^Goose/ }))
      expect(addEntry.mock.calls[0][0].data.position).toBe(3)
      expect(position.value).toBe('')
    })

    it('offers the artist again only for a day they are not listed on', async () => {
      searchArtists.current = [{ id: 9, name: 'Phish', city: null }]
      const user = await openLineup()
      await user.type(screen.getByPlaceholderText('Search artists to add...'), 'phish')
      const option = () => screen.getByRole('button', { name: /^Phish/ })
      expect(option()).toBeDisabled()

      const day = document.querySelector('input[type="date"]') as HTMLInputElement
      fireEvent.change(day, { target: { value: '2025-05-10' } })
      expect(option()).toBeEnabled()
      fireEvent.change(day, { target: { value: '2025-05-11' } })
      expect(option()).toBeDisabled()
    })
  })

  describe('cancelled acts and days in the lineup panel', () => {
    const SOURCE = 'https://example.com/news'
    const act = (id: number, name: string, source: string | null) => ({
      id,
      artist_id: id,
      artist_slug: name.toLowerCase(),
      artist_name: name,
      text_only: false,
      act_kind: null,
      billing_tier: 'not_stated',
      position: id,
      day_date: null,
      stage: null,
      set_time: null,
      venue_id: null,
      cancelled: source !== null,
      cancelled_source_url: source,
    })

    async function openPanel(festival: Partial<FestivalDetail> = {}) {
      const user = userEvent.setup()
      mockUseFestivals.mockReturnValue({
        data: { festivals: [makeFestival()], count: 1 },
        isLoading: false,
        error: null,
      })
      mockUseFestival.mockReturnValue({
        data: makeFestivalDetail({ cancelled_days: [], ...festival }),
        isLoading: false,
      })
      mockUseFestivalLineup.mockReturnValue({
        data: {
          artists: [act(1, 'Phish', null), act(2, 'Goose', SOURCE)],
          count: 2,
        },
        isLoading: false,
      })
      renderWithProviders(<FestivalManagement />)
      await user.click(screen.getByTitle('Manage lineup'))
      return user
    }

    async function editAct(name: string) {
      const user = await openPanel()
      await user.click(
        screen.getByRole('button', { name: `Edit lineup entry for ${name}` })
      )
      const dialog = within(screen.getByRole('dialog'))
      return {
        user,
        dialog,
        toggle: dialog.getByRole('checkbox', { name: 'Cancelled' }),
        save: dialog.getByRole('button', { name: 'Save Changes' }),
      }
    }
    const sentSource = () => updateEntry.mock.calls[0][0].data.cancelled_source_url

    it('marks an act only with a source', async () => {
      const { user, dialog, toggle, save } = await editAct('Phish')
      expect(dialog.queryByLabelText('Cancellation Source *')).not.toBeInTheDocument()
      await user.click(toggle)
      await user.click(save)
      expect(updateEntry).not.toHaveBeenCalled()
      expect(
        dialog.getByText('Cancellation source is required for a cancelled act')
      ).toBeInTheDocument()

      await user.type(dialog.getByLabelText('Cancellation Source *'), ` ${SOURCE}`)
      await user.click(save)
      expect(sentSource()).toBe(SOURCE)
    })

    it('unmarks an act with an empty source', async () => {
      const { user, toggle, save } = await editAct('Goose')
      expect(toggle).toBeChecked()
      await user.click(toggle)
      await user.click(save)
      expect(sentSource()).toBe('')
    })

    it('does not send the mark when it was not changed', async () => {
      const { user, save } = await editAct('Goose')
      await user.click(save)
      expect(updateEntry).toHaveBeenCalledTimes(1)
      expect(sentSource()).toBeUndefined()
    })

    it('marks a day only with its date and a source', async () => {
      cancelDay.mockImplementationOnce((_vars, { onError }) =>
        onError(new Error('cancelled day is outside the dates'))
      )
      const user = await openPanel()
      const form = within(screen.getByRole('form', { name: 'Cancelled days' }))
      const submit = form.getByRole('button', { name: 'Mark Cancelled' })
      fireEvent.change(form.getByLabelText('Day *'), {
        target: { value: '2025-05-10' },
      })
      await user.click(submit)
      expect(cancelDay).not.toHaveBeenCalled()

      const source = form.getByLabelText('Cancellation Source *')
      await user.type(source, SOURCE)
      await user.click(submit)
      expect(cancelDay.mock.calls[0][0]).toEqual({
        festivalId: 1,
        dayDate: '2025-05-10',
        sourceUrl: SOURCE,
      })
      expect(form.getByText('cancelled day is outside the dates')).toBeInTheDocument()
      expect(source).toHaveValue(SOURCE)
    })

    it('unmarks a day', async () => {
      const user = await openPanel({
        cancelled_days: [{ day_date: '2025-05-10', source_url: SOURCE }],
      })
      await user.click(
        screen.getByRole('button', { name: 'Remove the cancelled mark of 2025-05-10' })
      )
      expect(restoreDay.mock.calls[0][0]).toEqual({
        festivalId: 1,
        dayDate: '2025-05-10',
      })
    })

    it('offers no day to mark in a one-day festival', async () => {
      await openPanel({ end_date: '2025-05-09' })
      expect(screen.queryByRole('form', { name: 'Cancelled days' })).not.toBeInTheDocument()
    })
  })

  it('opens the create dialog from the New Festival button', async () => {
    const user = userEvent.setup()
    mockUseFestivals.mockReturnValue({
      data: { festivals: [], count: 0 },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalManagement />)

    await user.click(screen.getByRole('button', { name: /New Festival/ }))
    expect(
      screen.getByRole('heading', { name: 'Create Festival' })
    ).toBeInTheDocument()
  })

  it('opens the delete confirmation with the festival name', async () => {
    const user = userEvent.setup()
    mockUseFestivals.mockReturnValue({
      data: { festivals: [makeFestival({ name: 'FORM Arcosanti' })], count: 1 },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalManagement />)

    // Edit/Delete are icon-only but each row buttons carry per-festival
    // aria-labels so they're addressable by accessible name.
    await user.click(
      screen.getByRole('button', { name: /delete FORM Arcosanti/i })
    )

    expect(
      screen.getByRole('heading', { name: 'Delete Festival' })
    ).toBeInTheDocument()
    // The confirmation copy echoes the name (quoted) in a bold span. The row
    // behind the dialog also shows the name, so match the quoted variant.
    expect(screen.getByText('"FORM Arcosanti"')).toBeInTheDocument()
  })

  it('exposes per-row Edit/Delete buttons with accessible names', () => {
    mockUseFestivals.mockReturnValue({
      data: { festivals: [makeFestival({ name: 'FORM Arcosanti' })], count: 1 },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalManagement />)
    // Positive assertion: per-row icon-only buttons must be reachable by
    // accessible name so keyboard + screen reader users can target them.
    expect(
      screen.getByRole('button', { name: /edit FORM Arcosanti/i })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /delete FORM Arcosanti/i })
    ).toBeInTheDocument()
  })

  it('disambiguates same-name festivals across editions in aria-labels', () => {
    // Festival names are not unique across editions (e.g. Coachella 2025 +
    // Coachella 2026). Per-row aria-labels must include edition_year so
    // screen reader users (and getByRole {name}) can target a specific row.
    mockUseFestivals.mockReturnValue({
      data: {
        festivals: [
          makeFestival({ id: 1, name: 'Coachella', edition_year: 2025 }),
          makeFestival({ id: 2, name: 'Coachella', edition_year: 2026 }),
        ],
        count: 2,
      },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalManagement />)

    expect(
      screen.getByRole('button', { name: 'Edit Coachella 2025' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Edit Coachella 2026' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Delete Coachella 2025' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Delete Coachella 2026' })
    ).toBeInTheDocument()
  })

  it('navigates into the lineup management panel', async () => {
    const user = userEvent.setup()
    mockUseFestivals.mockReturnValue({
      data: { festivals: [makeFestival({ id: 7, name: 'FORM Arcosanti' })], count: 1 },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalManagement />)

    await user.click(screen.getByRole('button', { name: /Lineup/ }))

    expect(
      screen.getByRole('heading', { name: /FORM Arcosanti - Lineup/ })
    ).toBeInTheDocument()
    expect(mockUseFestivalLineup).toHaveBeenCalledWith({
      festivalId: 7,
      enabled: true,
    })
    // Back button returns to the list
    await user.click(screen.getByRole('button', { name: /Back/ }))
    expect(
      screen.getByRole('heading', { name: 'Festivals' })
    ).toBeInTheDocument()
  })

  describe('lineup panel: the listed-last warning', () => {
    const warning = () => screen.queryByText('No set time: this act will be listed last.')

    async function openLineup(lineup_order: string) {
      mockUseFestivals.mockReturnValue({
        data: { festivals: [makeFestival()], count: 1 },
        isLoading: false,
        error: null,
      })
      mockUseFestival.mockReturnValue({
        data: makeFestivalDetail({ lineup_order }),
        isLoading: false,
      })
      const view = renderWithProviders(<FestivalManagement />)
      await userEvent.setup().click(screen.getByTitle('Manage lineup'))
      const input = (type: string) =>
        view.container.querySelector(`input[type="${type}"]`) as HTMLInputElement
      return { time: input('time'), position: input('number') }
    }

    it('shows in a set-time lineup until a set time or a position is given', async () => {
      const { time, position } = await openLineup('set_time')
      expect(warning()).toBeInTheDocument()

      fireEvent.change(time, { target: { value: '19:00' } })
      expect(warning()).not.toBeInTheDocument()
      fireEvent.change(time, { target: { value: '' } })
      expect(warning()).toBeInTheDocument()

      fireEvent.change(position, { target: { value: '0' } })
      expect(warning()).not.toBeInTheDocument()
    })

    it.each(['source', 'unknown'])('stays away when the order is %s', async (order) => {
      await openLineup(order)
      expect(warning()).not.toBeInTheDocument()
    })
  })

  describe("lineup panel: a day outside the festival's dates", () => {
    const HINT = "Outside the festival's dates (May 9–11, 2025). You can still save it."
    const row = {
      id: 901, artist_id: 9, artist_slug: 'phish', artist_name: 'Phish', text_only: false,
      act_kind: null, billing_tier: 'not_stated', position: 0, day_date: null, stage: null,
      set_time: null, venue_id: null,
    }

    async function openLineup(dates: Partial<FestivalDetail> = {}) {
      const user = userEvent.setup()
      mockUseFestivals.mockReturnValue({
        data: { festivals: [makeFestival()], count: 1 },
        isLoading: false,
        error: null,
      })
      mockUseFestival.mockReturnValue({ data: makeFestivalDetail(dates), isLoading: false })
      mockUseFestivalLineup.mockReturnValue({ data: { artists: [row], count: 1 }, isLoading: false })
      const view = renderWithProviders(<FestivalManagement />)
      await user.click(screen.getByTitle('Manage lineup'))
      return { user, container: view.container }
    }

    function expectHintOnlyOutside(place: HTMLElement) {
      const day = place.querySelector('input[type="date"]') as HTMLInputElement
      const hint = () => within(place).queryByText(HINT)
      expect(hint()).not.toBeInTheDocument()
      for (const [value, outside] of [
        ['2025-05-08', true],
        ['2025-05-09', false],
        ['2025-05-12', true],
        ['2025-05-11', false],
        ['2025-05-08', true],
        ['', false],
        ['2025-05-12', true],
      ] as const) {
        fireEvent.change(day, { target: { value } })
        expect(hint() !== null, value).toBe(outside)
      }
    }

    it('is hinted at in the add form, and the act is still added', async () => {
      searchArtists.current = [{ id: 12, name: 'Devo', city: null }]
      const { user, container } = await openLineup()
      expectHintOnlyOutside(container)

      await user.type(screen.getByPlaceholderText('Search artists to add...'), 'Devo')
      await user.click(screen.getByRole('button', { name: 'Devo' }))
      expect(addEntry.mock.calls[0][0].data.day_date).toBe('2025-05-12')
    })

    it('names dates in two months as the festival pages print them', async () => {
      const { user, container } = await openLineup({ start_date: '2025-05-30', end_date: '2025-06-01' })
      await user.click(screen.getByRole('button', { name: 'Edit lineup entry for Phish' }))
      for (const place of [container, screen.getByRole('dialog')]) {
        const day = place.querySelector('input[type="date"]') as HTMLInputElement
        fireEvent.change(day, { target: { value: '2025-06-02' } })
        expect(
          within(place).getByText(
            "Outside the festival's dates (May 30 – Jun 1, 2025). You can still save it."
          )
        ).toBeInTheDocument()
      }
    })

    it('is hinted at in the edit dialog, and still saved', async () => {
      const { user } = await openLineup()
      await user.click(screen.getByRole('button', { name: 'Edit lineup entry for Phish' }))
      const dialog = screen.getByRole('dialog')
      expectHintOnlyOutside(dialog)

      await user.click(within(dialog).getByRole('button', { name: 'Save Changes' }))
      expect(updateEntry.mock.calls[0][0].data.day_date).toBe('2025-05-12')
    })
  })

  it('navigates into the venue management panel', async () => {
    const user = userEvent.setup()
    mockUseFestivals.mockReturnValue({
      data: { festivals: [makeFestival({ id: 7, name: 'FORM Arcosanti' })], count: 1 },
      isLoading: false,
      error: null,
    })
    renderWithProviders(<FestivalManagement />)

    await user.click(screen.getByRole('button', { name: /Venues/ }))

    expect(
      screen.getByRole('heading', { name: /FORM Arcosanti - Venues/ })
    ).toBeInTheDocument()
    expect(mockUseFestivalVenues).toHaveBeenCalledWith({
      festivalIdOrSlug: 7,
      enabled: true,
    })
  })

  describe('EditFestivalFormFields: festival switch resets fields via key prop', () => {
    // Pins PSY-768: the inner form initializes local state from the festival
    // prop on mount, with no useEffect and no `initialized` ratchet. Callers
    // pass `key={festival.id}` so React unmounts + remounts with fresh state
    // when the festival switches. The two assertions below are the
    // load-bearing pair — without both, a future maintainer could re-add a
    // festival-prop-based reset and the tests would still pass.

    it('resets fields when re-rendered with a different festival (via key prop)', async () => {
      const user = userEvent.setup()
      const festivalA = makeFestivalDetail({
        id: 1,
        name: 'FORM Arcosanti',
        city: 'Mayer',
        edition_year: 2025,
      })
      const festivalB = makeFestivalDetail({
        id: 2,
        name: 'M3F',
        city: 'Phoenix',
        edition_year: 2026,
      })

      const { rerender } = renderWithProviders(
        <EditFestivalFormFields
          key={festivalA.id}
          festival={festivalA}
          open
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      )

      const nameInput = screen.getByLabelText('Name *')
      expect(nameInput).toHaveValue('FORM Arcosanti')

      await user.clear(nameInput)
      await user.type(nameInput, 'Dirty Edit')
      expect(nameInput).toHaveValue('Dirty Edit')

      rerender(
        <EditFestivalFormFields
          key={festivalB.id}
          festival={festivalB}
          open
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      )

      expect(screen.getByLabelText('Name *')).toHaveValue('M3F')
      expect(screen.getByLabelText('City')).toHaveValue('Phoenix')
      expect(screen.getByLabelText('Edition Year')).toHaveValue(2026)
    })

    it('preserves dirty edits when re-rendered with the same key', async () => {
      const user = userEvent.setup()
      const festival = makeFestivalDetail({ id: 1, name: 'FORM Arcosanti' })

      const { rerender } = renderWithProviders(
        <EditFestivalFormFields
          key={festival.id}
          festival={festival}
          open
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      )

      const nameInput = screen.getByLabelText('Name *')
      await user.clear(nameInput)
      await user.type(nameInput, 'Dirty Edit')

      rerender(
        <EditFestivalFormFields
          key={festival.id}
          festival={festival}
          open
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      )

      expect(screen.getByLabelText('Name *')).toHaveValue('Dirty Edit')
    })
  })

  // Pins the PSY-930 Dialog->Sheet migration: AdminFormLayout keeps the create
  // form mounted across the Sheet close animation, so the form must clear its
  // own state when it (re)opens. Mirrors CreateStationForm's reset-on-open test.
  describe('CreateFestivalForm reset-on-open (PSY-930)', () => {
    it('clears entered field values when the Sheet is closed and reopened', async () => {
      const user = userEvent.setup()
      const { rerender } = renderWithProviders(
        <CreateFestivalForm open={false} onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      )

      rerender(
        <CreateFestivalForm open onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      )
      const nameInput = screen.getByLabelText('Name *')
      await user.type(nameInput, 'M3F Festival')
      expect(nameInput).toHaveValue('M3F Festival')

      rerender(
        <CreateFestivalForm open={false} onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      )
      rerender(
        <CreateFestivalForm open onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      )
      expect(screen.getByLabelText('Name *')).toHaveValue('')
    })
  })

  describe('the source of a cancelled edition', () => {
    const SOURCE = 'https://example.com/news'
    const FIELD = /Cancellation Source/

    async function chooseStatus(name: string) {
      fireEvent.click(screen.getByLabelText('Status'))
      fireEvent.click(await screen.findByRole('option', { name }))
    }
    function renderEdit(overrides: Partial<FestivalDetail>) {
      renderWithProviders(
        <EditFestivalFormFields
          festival={makeFestivalDetail(overrides)}
          open
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      )
    }
    const save = () =>
      fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))
    const sent = () => updateFestival.mock.calls[0][0].data

    it('is asked for only when the status is cancelled, and is then required', async () => {
      renderEdit({ status: 'confirmed' })
      expect(screen.queryByLabelText(FIELD)).not.toBeInTheDocument()

      await chooseStatus('Cancelled')
      save()
      expect(screen.getByText(/Cancellation source is required/)).toBeInTheDocument()
      expect(updateFestival).not.toHaveBeenCalled()

      fireEvent.change(screen.getByLabelText(FIELD), { target: { value: ` ${SOURCE} ` } })
      save()
      expect(sent()).toMatchObject({ status: 'cancelled', cancelled_source_url: SOURCE })
    })

    it('is not sent once the status is no longer cancelled', async () => {
      renderEdit({ status: 'cancelled', cancelled_source_url: SOURCE })
      expect(screen.getByLabelText(FIELD)).toHaveValue(SOURCE)
      await chooseStatus('Completed')
      expect(screen.queryByLabelText(FIELD)).not.toBeInTheDocument()
      save()
      expect(sent().status).toBe('completed')
      expect(sent().cancelled_source_url).toBeUndefined()
    })

    it('cannot be blanked, but does not block an edition stored without one', () => {
      renderEdit({ status: 'cancelled', cancelled_source_url: SOURCE })
      fireEvent.change(screen.getByLabelText(FIELD), { target: { value: '' } })
      save()
      expect(updateFestival).not.toHaveBeenCalled()

      cleanup()
      renderEdit({ status: 'cancelled', cancelled_source_url: null })
      expect(screen.getByLabelText('Cancellation Source')).toHaveValue('')
      save()
      expect(sent().status).toBe('cancelled')
      expect(sent().cancelled_source_url).toBeUndefined()
    })

    it('is sent when a festival is created as cancelled', async () => {
      renderWithProviders(
        <CreateFestivalForm open onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      )
      const fill = (label: string, value: string) =>
        fireEvent.change(screen.getByLabelText(label), { target: { value } })
      fill('Name *', 'Off Fest')
      fill('Series Slug *', 'off-fest')
      fill('Edition Year *', '2020')
      fill('Start Date *', '2020-06-12')
      fill('End Date *', '2020-06-14')
      await chooseStatus('Cancelled')
      const create = () =>
        fireEvent.click(screen.getByRole('button', { name: 'Create Festival' }))
      create()
      expect(createFestival).not.toHaveBeenCalled()
      fill('Cancellation Source *', SOURCE)
      create()
      expect(createFestival.mock.calls[0][0]).toMatchObject({
        status: 'cancelled',
        cancelled_source_url: SOURCE,
      })
    })
  })
})
