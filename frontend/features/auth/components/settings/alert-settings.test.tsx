import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import { AlertSettings } from './alert-settings'
import type { AlertPreferences } from '../../hooks/useAlertPreferences'

// The account alert matrix (PSY-1905). Also carries the coverage that moved
// here with the show-reminder and weekly-digest rows.

const mockSetAlertDefaults = vi.fn()
let mockAlertDefaultsState = { isPending: false, isError: false }

const mockSetShowReminders = vi.fn()
let mockShowRemindersState = { isPending: false, isError: false }

const mockSetCollectionDigest = vi.fn()
let mockCollectionDigestState = { isPending: false, isError: false }

const mockSetSceneDigest = vi.fn()
let mockSceneDigestState = { isPending: false, isError: false }

let mockPreferences: AlertPreferences | undefined
let mockPreferencesLoading = false

let mockProfileData: {
  user?: {
    preferences?: {
      show_reminders?: boolean
      notify_on_collection_digest?: boolean
      notify_on_scene_digest?: boolean
    }
  }
} = {}

let mockProfileLoaded = true
let mockProfileFailed = false

vi.mock('../../hooks/useAuth', () => ({
  useProfile: () => ({
    data: mockProfileData,
    isSuccess: mockProfileLoaded,
    isError: mockProfileFailed,
  }),
}))

let mockPreferencesFailed = false

vi.mock('../../hooks/useAlertPreferences', () => ({
  useAlertPreferences: () => ({
    data: mockPreferences,
    isLoading: mockPreferencesLoading,
    isError: mockPreferencesFailed,
  }),
  useSetAlertDefaults: () => ({
    mutate: mockSetAlertDefaults,
    ...mockAlertDefaultsState,
  }),
  useSetHomeMetro: () => ({ mutate: vi.fn(), isPending: false, isError: false }),
}))

vi.mock('@/features/shows', () => ({
  useSetShowReminders: () => ({
    mutate: mockSetShowReminders,
    ...mockShowRemindersState,
  }),
}))

vi.mock('@/features/collections', () => ({
  useSetCollectionDigestPreference: () => ({
    mutate: mockSetCollectionDigest,
    ...mockCollectionDigestState,
  }),
}))

vi.mock('@/features/scenes', () => ({
  useSetSceneDigestPreference: () => ({
    mutate: mockSetSceneDigest,
    ...mockSceneDigestState,
  }),
}))

// The metro picker owns a query of its own; the "Your area" card's job here is
// only to exist and be anchored.
vi.mock('@/components/shared/HomeMetroField', () => ({
  HomeMetroSelect: ({ metro }: { metro: string | null }) => (
    <div data-testid="home-metro-select" data-metro={metro ?? ''} />
  ),
  useHomeMetroLabel: () => null,
}))

const preferences = (
  overrides: Partial<AlertPreferences> = {}
): AlertPreferences => ({
  success: true,
  home_metro: '38060',
  alert_defaults: {
    shows: { in_app: true, email: false },
    releases: { in_app: true, email: false },
  },
  ...overrides,
})

const SHOWS_ROW = 'An artist or venue you follow announces a show'
const RELEASES_ROW = 'An artist you follow puts out a release'
const REMINDER_ROW = 'Day-before reminder for a show you saved'
const SCENE_ROW = 'Weekly digest for scenes you follow'
const COLLECTION_ROW = 'Weekly digest for collections you follow'

describe('AlertSettings', () => {
  beforeEach(() => {
    mockSetAlertDefaults.mockReset()
    mockAlertDefaultsState = { isPending: false, isError: false }
    mockSetShowReminders.mockReset()
    mockShowRemindersState = { isPending: false, isError: false }
    mockSetCollectionDigest.mockReset()
    mockCollectionDigestState = { isPending: false, isError: false }
    mockSetSceneDigest.mockReset()
    mockSceneDigestState = { isPending: false, isError: false }
    mockPreferences = preferences()
    mockPreferencesLoading = false
    mockPreferencesFailed = false
    mockProfileData = { user: { preferences: {} } }
    mockProfileLoaded = true
    mockProfileFailed = false
  })

  // The reminder and digest rows read the PROFILE, not the alerts endpoint,
  // and they are the only in-product way to turn OFF a digest someone is
  // already receiving. `?? false` over an unresolved profile therefore told a
  // reader who came from an alert email "we are not emailing you" about three
  // streams we are, over a live checkbox that pins the wrong value on a click.
  describe('when the profile read has not resolved', () => {
    beforeEach(() => {
      mockProfileData = {}
      mockProfileLoaded = false
    })

    it('draws no checkbox for the profile-backed rows while pending', () => {
      renderWithProviders(<AlertSettings />)

      expect(
        screen.queryByRole('checkbox', { name: `Email: ${REMINDER_ROW}` })
      ).toBeNull()
      expect(
        screen.getAllByText(new RegExp(`Email: ${SCENE_ROW} is still loading`, 'i'))
      ).not.toHaveLength(0)
    })

    it('reports a failed profile read rather than showing every digest off', () => {
      mockProfileFailed = true
      renderWithProviders(<AlertSettings />)

      expect(
        screen.queryByRole('checkbox', { name: `Email: ${COLLECTION_ROW}` })
      ).toBeNull()
      expect(
        screen.getAllByText(new RegExp(`Email: ${COLLECTION_ROW} could not be loaded`, 'i'))
      ).not.toHaveLength(0)
    })
  })

  // A failed read used to fall straight through to the table, painting the
  // shipped defaults as the user's SAVED state: someone with show emails on
  // was told they were off, over live checkboxes that would then pin the
  // wrong value on one click.
  describe('when the preferences read fails', () => {
    beforeEach(() => {
      mockPreferences = undefined
      mockPreferencesFailed = true
    })

    it('says so instead of drawing invented settings', () => {
      renderWithProviders(<AlertSettings />)

      // Two alerts now, not one: the matrix and the area card each read this
      // endpoint and each has to own up separately, because the area card's
      // silent version showed "No home area" to someone who has one.
      expect(
        screen.getAllByRole('alert').map(node => node.textContent).join(' ')
      ).toMatch(/Couldn't load your follow-alert settings/)
    })

    it('does not assert a home area it could not read', () => {
      renderWithProviders(<AlertSettings />)

      expect(screen.queryByTestId('home-metro-select')).toBeNull()
      expect(
        screen.getAllByRole('alert').map(node => node.textContent).join(' ')
      ).toMatch(/Couldn't load your area/)
    })

    it('offers no live control that could pin a value from unknown state', () => {
      renderWithProviders(<AlertSettings />)

      for (const row of [SHOWS_ROW, RELEASES_ROW]) {
        expect(
          screen.queryByRole('checkbox', { name: `In-app: ${row}` })
        ).toBeNull()
        expect(
          screen.queryByRole('checkbox', { name: `Email: ${row}` })
        ).toBeNull()
      }
    })

    // The failure is scoped to the two rows that read the account matrix. The
    // reminder and both digests read the profile, and they are the only
    // in-product way to turn OFF a digest someone is already receiving: a new
    // endpoint's bad day must not strand a shipped preference.
    it('keeps the profile-backed rows usable', () => {
      renderWithProviders(<AlertSettings />)

      for (const row of [REMINDER_ROW, SCENE_ROW, COLLECTION_ROW]) {
        expect(
          screen.getByRole('checkbox', { name: `Email: ${row}` })
        ).toBeEnabled()
      }
    })

    // Same reason: the area card reads `home_metro`, not the matrix, and the
    // "set your area" link from an entity page points straight at it.
    it('keeps the area card and its anchor', () => {
      const { container } = renderWithProviders(<AlertSettings />)

      expect(screen.getByText('Your area')).toBeInTheDocument()
      expect(container.querySelector('#alerts-area')).not.toBeNull()
    })
  })

  it('draws no follow-alert checkbox while the read is in flight', () => {
    mockPreferences = undefined
    mockPreferencesLoading = true
    renderWithProviders(<AlertSettings />)

    expect(
      screen.queryByRole('checkbox', { name: `Email: ${SHOWS_ROW}` })
    ).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('renders the card and both channel columns', () => {
    renderWithProviders(<AlertSettings />)

    expect(screen.getByText('Alerts')).toBeInTheDocument()
    expect(screen.getByRole('columnheader', { name: 'In-app' })).toBeInTheDocument()
    expect(screen.getByRole('columnheader', { name: 'Email' })).toBeInTheDocument()
  })

  it('renders every alert row', () => {
    renderWithProviders(<AlertSettings />)

    for (const row of [
      SHOWS_ROW,
      RELEASES_ROW,
      REMINDER_ROW,
      SCENE_ROW,
      COLLECTION_ROW,
      'Custom alerts you built',
    ]) {
      expect(screen.getByText(row)).toBeInTheDocument()
    }
  })

  it('exposes each alert as one table row: its header, then in-app, then email', () => {
    renderWithProviders(<AlertSettings />)

    const table = screen.getByRole('table', {
      name: 'Alert types and the channels each one reaches you on',
    })
    const row = within(table)
      .getByRole('rowheader', { name: new RegExp(`^${RELEASES_ROW}`) })
      .closest('tr')!

    expect(within(row).getByRole('rowheader')).toHaveTextContent(
      'A record has no location, so this is never geography-scoped.'
    )
    const [inApp, email] = within(row).getAllByRole('cell')
    expect(
      within(inApp).getByRole('checkbox', { name: `In-app: ${RELEASES_ROW}` })
    ).toBeInTheDocument()
    expect(
      within(email).getByRole('checkbox', { name: `Email: ${RELEASES_ROW}` })
    ).toBeInTheDocument()
  })

  // Another `display` on a table part makes some browsers drop its row, header
  // or cell role, and positioning one changes its `display` too. jsdom does no
  // layout and would still report the roles, so the classes are what a test can
  // hold. The first column head is for screen readers only.
  it('puts no display or positioning utility on a table part, at any width', () => {
    renderWithProviders(<AlertSettings />)

    const table = screen.getByRole('table')
    const parts = [
      table,
      ...table.querySelectorAll('thead, tbody, tr, th, td'),
    ].filter(part => part !== screen.getByRole('columnheader', { name: 'Alert' }))
    const layout =
      /^(?:\S+:)?!?(?:block|inline|inline-block|flex|inline-flex|grid|inline-grid|contents|flow-root|hidden|list-item|sr-only|absolute|fixed|float-\S+|\[display:\S+\])!?$/

    expect(parts.length).toBeGreaterThan(20)
    for (const part of parts) {
      expect([...part.classList].filter(name => layout.test(name))).toEqual([])
    }
  })

  it('gives every box the enlarged tap area on phones', () => {
    renderWithProviders(<AlertSettings />)

    const boxes = screen.getAllByRole('checkbox')
    expect(boxes).toHaveLength(7)
    for (const box of boxes) {
      expect(box).toHaveClass(
        'max-sm:relative',
        'max-sm:after:absolute',
        'max-sm:after:size-10'
      )
    }
  })

  // The description reaches under both box columns only while its margin and
  // the column heads read the same width.
  it('takes the column width and the description margin from one variable', () => {
    renderWithProviders(<AlertSettings />)

    const table = screen.getByRole('table')
    expect(table.className).toContain('[--channel-width:')
    for (const name of ['In-app', 'Email']) {
      expect(screen.getByRole('columnheader', { name })).toHaveClass(
        'w-(--channel-width)'
      )
    }
    for (const header of within(table).getAllByRole('rowheader')) {
      expect(header.lastElementChild).toHaveClass(
        'max-sm:mr-[calc(-2*var(--channel-width))]'
      )
    }
  })

  // The locked PSY-1892 default: in-app ON, email OFF, per alert type. The
  // asymmetry is the whole decision, so it is pinned rather than assumed.
  it('draws the decided defaults: in-app on, email off', () => {
    renderWithProviders(<AlertSettings />)

    expect(
      screen.getByRole('checkbox', { name: `In-app: ${SHOWS_ROW}` })
    ).toBeChecked()
    expect(
      screen.getByRole('checkbox', { name: `Email: ${SHOWS_ROW}` })
    ).not.toBeChecked()
    expect(
      screen.getByRole('checkbox', { name: `In-app: ${RELEASES_ROW}` })
    ).toBeChecked()
    expect(
      screen.getByRole('checkbox', { name: `Email: ${RELEASES_ROW}` })
    ).not.toBeChecked()
  })

  it('reflects a stored matrix that differs from the shipped default', () => {
    mockPreferences = preferences({
      alert_defaults: {
        shows: { in_app: false, email: true },
        releases: { in_app: true, email: false },
      },
    })
    renderWithProviders(<AlertSettings />)

    expect(
      screen.getByRole('checkbox', { name: `In-app: ${SHOWS_ROW}` })
    ).not.toBeChecked()
    expect(
      screen.getByRole('checkbox', { name: `Email: ${SHOWS_ROW}` })
    ).toBeChecked()
  })

  // A PATCH carries only the axis that changed; pinning the other one would
  // freeze today's shipped default onto the row.
  it('sends only the flipped channel for the shows row', async () => {
    const user = userEvent.setup()
    renderWithProviders(<AlertSettings />)

    await user.click(
      screen.getByRole('checkbox', { name: `Email: ${SHOWS_ROW}` })
    )

    expect(mockSetAlertDefaults).toHaveBeenCalledTimes(1)
    expect(mockSetAlertDefaults).toHaveBeenCalledWith({
      shows: { email: true },
    })
  })

  it('sends only the flipped channel for the releases row', async () => {
    const user = userEvent.setup()
    renderWithProviders(<AlertSettings />)

    await user.click(
      screen.getByRole('checkbox', { name: `In-app: ${RELEASES_ROW}` })
    )

    expect(mockSetAlertDefaults).toHaveBeenCalledWith({
      releases: { in_app: false },
    })
  })

  // ----- Rows that moved here from the Notifications card -----

  it('drives the day-before reminder through its own preference', async () => {
    mockProfileData = { user: { preferences: { show_reminders: false } } }
    const user = userEvent.setup()
    renderWithProviders(<AlertSettings />)

    const box = screen.getByRole('checkbox', { name: `Email: ${REMINDER_ROW}` })
    expect(box).not.toBeChecked()
    await user.click(box)
    expect(mockSetShowReminders).toHaveBeenCalledWith(true)
  })

  it('drives the scene digest through its own preference', async () => {
    mockProfileData = { user: { preferences: { notify_on_scene_digest: true } } }
    const user = userEvent.setup()
    renderWithProviders(<AlertSettings />)

    const box = screen.getByRole('checkbox', { name: `Email: ${SCENE_ROW}` })
    expect(box).toBeChecked()
    await user.click(box)
    expect(mockSetSceneDigest).toHaveBeenCalledWith(false)
  })

  it('drives the collection digest through its own preference', async () => {
    const user = userEvent.setup()
    renderWithProviders(<AlertSettings />)

    await user.click(
      screen.getByRole('checkbox', { name: `Email: ${COLLECTION_ROW}` })
    )
    expect(mockSetCollectionDigest).toHaveBeenCalledWith(true)
  })

  it('defaults both digests OFF when the preference is absent, matching the server', () => {
    mockProfileData = { user: { preferences: {} } }
    renderWithProviders(<AlertSettings />)

    expect(
      screen.getByRole('checkbox', { name: `Email: ${SCENE_ROW}` })
    ).not.toBeChecked()
    expect(
      screen.getByRole('checkbox', { name: `Email: ${COLLECTION_ROW}` })
    ).not.toBeChecked()
  })

  // A dash is not a checkbox: an email-only alert has no in-app switch to be
  // "off", and rendering a disabled box there would claim otherwise.
  it('renders no in-app checkbox for the email-only rows', () => {
    renderWithProviders(<AlertSettings />)

    for (const row of [REMINDER_ROW, SCENE_ROW, COLLECTION_ROW]) {
      expect(
        screen.queryByRole('checkbox', { name: `In-app: ${row}` })
      ).not.toBeInTheDocument()
    }
  })

  it('offers no account-level checkbox for custom alerts', () => {
    renderWithProviders(<AlertSettings />)

    expect(
      screen.queryByRole('checkbox', { name: /Custom alerts you built/ })
    ).not.toBeInTheDocument()
    // One "per filter", not two: only EMAIL is per filter. In-app fires
    // regardless, so it reads "Always".
    expect(screen.getAllByText('Per filter').length).toBe(1)
    expect(screen.getByText('Always')).toBeInTheDocument()
  })

  it('surfaces a failed write', () => {
    mockAlertDefaultsState = { isPending: false, isError: true }
    renderWithProviders(<AlertSettings />)

    expect(
      screen.getByRole('alert')
    ).toHaveTextContent('Failed to update setting. Please try again.')
  })

  // Coverage that moved here with the rows, from notification-settings.test.
  it.each([
    ['show-reminders', REMINDER_ROW, () => (mockShowRemindersState = { isPending: true, isError: false })],
    ['scene-digest', SCENE_ROW, () => (mockSceneDigestState = { isPending: true, isError: false })],
    ['collection-digest', COLLECTION_ROW, () => (mockCollectionDigestState = { isPending: true, isError: false })],
  ])('parks the %s box while its own write is in flight', (_id, row, setPending) => {
    setPending()
    renderWithProviders(<AlertSettings />)
    // aria-disabled, NOT the disabled attribute: a disabled element cannot
    // hold focus, so parking a box during its own PATCH would drop a keyboard
    // user to <body> and restart their next Tab from the top of the page.
    // Same contract AlertChipRadioGroup states for the chips.
    const box = screen.getByRole('checkbox', { name: `Email: ${row}` })
    expect(box).toHaveAttribute('aria-disabled', 'true')
    expect(box).not.toBeDisabled()
  })

  it('keeps a parked box focusable so the keyboard user is not ejected', async () => {
    mockSceneDigestState = { isPending: true, isError: false }
    renderWithProviders(<AlertSettings />)

    const box = screen.getByRole('checkbox', { name: `Email: ${SCENE_ROW}` })
    box.focus()
    expect(box).toHaveFocus()
  })

  it('ignores a second write while one is already in flight', async () => {
    const user = userEvent.setup()
    mockSceneDigestState = { isPending: true, isError: false }
    renderWithProviders(<AlertSettings />)

    await user.click(screen.getByRole('checkbox', { name: `Email: ${SCENE_ROW}` }))
    expect(mockSetSceneDigest).not.toHaveBeenCalled()
  })

  // Each of these rows owns its own mutation, so one saving must not park the
  // controls of a row it has nothing to do with.
  it('leaves unrelated rows interactive while one row saves', () => {
    mockSceneDigestState = { isPending: true, isError: false }
    renderWithProviders(<AlertSettings />)

    expect(
      screen.getByRole('checkbox', { name: `Email: ${SCENE_ROW}` })
    ).toHaveAttribute('aria-disabled', 'true')
    expect(
      screen.getByRole('checkbox', { name: `Email: ${COLLECTION_ROW}` })
    ).not.toHaveAttribute('aria-disabled')
    expect(
      screen.getByRole('checkbox', { name: `Email: ${REMINDER_ROW}` })
    ).not.toHaveAttribute('aria-disabled')
  })

  it.each([
    ['show reminder', () => (mockShowRemindersState = { isPending: false, isError: true })],
    ['scene digest', () => (mockSceneDigestState = { isPending: false, isError: true })],
    ['collection digest', () => (mockCollectionDigestState = { isPending: false, isError: true })],
  ])('surfaces a failed %s write', (_label, setError) => {
    setError()
    renderWithProviders(<AlertSettings />)
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Failed to update setting. Please try again.'
    )
  })

  // Capability truth, per alert type. Every type delivers in-app now; release
  // alerts deliver weekly and have no email lane yet, which the footer states.
  // Nothing on the card may call any alert "still being switched on".
  it('states release delivery truthfully and calls nothing pending', () => {
    renderWithProviders(<AlertSettings />)

    expect(
      screen.getByText(
        'Release alerts arrive in the app once a week, listing new releases from the artists you follow. Email for release alerts is not available yet.'
      )
    ).toBeInTheDocument()
    expect(screen.queryByText(/still being switched on/i)).toBeNull()
  })

  // PENDING is not UNAVAILABLE. The first paint of the settings tab has no
  // matrix yet, and announcing "could not be loaded" over four settings whose
  // request is still in flight is a failure claim invented from a loading
  // state, with no banner to explain it because nothing failed.
  describe('while the preferences read is in flight', () => {
    beforeEach(() => {
      mockPreferences = undefined
      mockPreferencesLoading = true
      mockPreferencesFailed = false
    })

    it('says loading, not that the settings could not be loaded', () => {
      renderWithProviders(<AlertSettings />)

      expect(
        screen.getAllByText(/In-app: An artist or venue you follow announces a show is still loading/i)
      ).not.toHaveLength(0)
      expect(screen.queryByText(/could not be loaded/i)).toBeNull()
      expect(screen.queryByText(/^unknown$/i)).toBeNull()
    })

    it('claims no failure anywhere on the card', () => {
      renderWithProviders(<AlertSettings />)

      expect(screen.queryByRole('alert')).toBeNull()
    })

    // The area card obeys the same rule: "no home area" is a fact it does not
    // have yet, and asserting it over an ENABLED select invites a click that
    // overwrites a real stored metro.
    it('does not assert the viewer has no home area', () => {
      renderWithProviders(<AlertSettings />)

      expect(screen.queryByTestId('home-metro-select')).toBeNull()
      expect(screen.getByText(/Loading your area/i)).toBeInTheDocument()
    })
  })

  // Custom alerts always reach the inbox: the matcher writes the notification
  // row unconditionally and branches only on the email flag. "Per filter" would
  // send someone to a control that does not exist.
  it('does not claim the custom-alert in-app channel is per filter', () => {
    renderWithProviders(<AlertSettings />)

    expect(
      screen.getByText(/In-app: Custom alerts you built is always on/i)
    ).toBeInTheDocument()
    expect(
      screen.getByText(/Email: Custom alerts you built is set on each custom alert/i)
    ).toBeInTheDocument()
  })

  // "Live" is scoped to the in-app channel and may not stretch across the
  // Email column, which the footer describes as off until switched on. A
  // venue alert's unit is named so the claim does not read as one per show.
  it('claims delivery only for the in-app channel, naming the venue unit', () => {
    renderWithProviders(<AlertSettings />)

    expect(
      screen.getByText(
        /its new shows arrive together as one alert per venue per day\. In-app alerts for artists and venues are live\./i
      )
    ).toBeInTheDocument()
    expect(screen.queryByText(/^Artist alerts are live/i)).not.toBeInTheDocument()
  })

  // Every sender this card governs takes an unsubscribeURL (show reminder,
  // filter match, both weekly digests, artist show alert), so the footnote can
  // and should cover all of them. Naming only two was precise and incomplete
  // at once, and the two weekly digests it omitted were MOVED into this card
  // by the same change.
  // The footnote has to survive two opposite failures: under-claiming (it
  // once named only 2 of the 5 unsubscribe-bearing rows) and over-claiming
  // (saying every unsubscribe "flips the same box you see here", which is
  // false for the custom-alerts row, whose link pauses one filter and whose
  // cell is deliberately not a box).
  // Scoped to the TABLE, not to "this card", which reads as a claim about every
  // email the index sends. The claim covers exactly the rows it can keep.
  it('scopes the opt-in promise to the rows in the table', () => {
    renderWithProviders(<AlertSettings />)

    expect(
      screen.getByText(
        /Every email in the table above stays off until you switch it on, row by row, and carries an unsubscribe link/i
      )
    ).toBeInTheDocument()
    expect(screen.queryByText(/governed by this card/i)).not.toBeInTheDocument()
  })

  // Following a scene sends no per-show email, so the card must not warn of one.
  it('does not claim that following a scene sends an email per show', () => {
    renderWithProviders(<AlertSettings />)

    expect(screen.queryByText(/One email is not in the table/i)).not.toBeInTheDocument()
    expect(screen.queryByText(/following a scene starts sending/i)).not.toBeInTheDocument()
  })

  // The custom-alerts row has no box in the table, and its email's unsubscribe
  // link pauses the whole alert, so the text names the switch that stops only
  // the emails.
  it('says a custom alert has its own email switch, which starts off', () => {
    renderWithProviders(<AlertSettings />)

    expect(
      screen.getByText(
        /carries an unsubscribe link that flips the matching box above\. A custom alert has its own email switch, which also starts off\. To stop its emails, turn that switch off on the alert itself\./i
      )
    ).toBeInTheDocument()
  })

  // PSY-1896's artist show-alert email links its "manage" CTA here.
  it('anchors the matrix so an alert email can deep-link to it', () => {
    const { container } = renderWithProviders(<AlertSettings />)
    expect(container.querySelector('#alerts')).not.toBeNull()
  })

  // Both anchors sit inside a lazily-mounted TabsContent, so the browser has
  // already given up on the fragment by the time the card exists. An `id`
  // alone therefore proves nothing: the card has to scroll ITSELF into view
  // when the node arrives. The area card had that; the matrix did not, which
  // stranded PSY-1896's emailed reader two cards above what they were sent to.
  describe('cold-load deep links', () => {
    // jsdom does not implement scrollIntoView, so this is a stub rather than a
    // spy. Restored after each case so the rest of the suite is unaffected.
    const originalScrollIntoView = Element.prototype.scrollIntoView

    const renderAtHash = (hash: string) => {
      window.location.hash = hash
      const scrollIntoView = vi.fn()
      Element.prototype.scrollIntoView = scrollIntoView
      const { container } = renderWithProviders(<AlertSettings />)
      return { container, scrollIntoView }
    }

    afterEach(() => {
      window.location.hash = ''
      Element.prototype.scrollIntoView = originalScrollIntoView
    })

    it('scrolls the matrix into view for #alerts', () => {
      const { container, scrollIntoView } = renderAtHash('#alerts')

      expect(scrollIntoView).toHaveBeenCalled()
      expect(scrollIntoView.mock.instances[0]).toBe(
        container.querySelector('#alerts')
      )
    })

    it('scrolls the area card into view for #alerts-area', () => {
      const { container, scrollIntoView } = renderAtHash('#alerts-area')

      expect(scrollIntoView).toHaveBeenCalled()
      expect(scrollIntoView.mock.instances[0]).toBe(
        container.querySelector('#alerts-area')
      )
    })

    it('scrolls nothing when the settings tab is opened without a fragment', () => {
      const { scrollIntoView } = renderAtHash('')

      expect(scrollIntoView).not.toHaveBeenCalled()
    })
  })

  it('anchors the area card so "set your area" links can land on it', () => {
    const { container } = renderWithProviders(<AlertSettings />)

    expect(screen.getByText('Your area')).toBeInTheDocument()
    expect(container.querySelector('#alerts-area')).not.toBeNull()
    expect(screen.getByTestId('home-metro-select')).toHaveAttribute(
      'data-metro',
      '38060'
    )
  })
})
