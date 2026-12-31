import { describe, it, expect, vi, beforeEach } from 'vitest'
import { fireEvent, screen, within } from '@testing-library/react'
import { renderWithProviders } from '@/test/utils'
import type { LabelDetail as LabelDetailType, LabelProfile } from '../types'

// Mock next/link
vi.mock('next/link', () => ({
  default: ({
    href,
    children,
    ...rest
  }: {
    href: string
    children: React.ReactNode
  }) => (
    <a href={href} {...rest}>
      {children}
    </a>
  ),
}))

// Data hooks
const mockUseLabel = vi.fn()
vi.mock('../hooks/useLabels', () => ({
  useLabel: (opts: unknown) => mockUseLabel(opts),
}))

const mockUseLabelProfile = vi.fn()
vi.mock('../hooks/useLabelPage', () => ({
  useLabelProfile: (opts: unknown) => mockUseLabelProfile(opts),
}))

// The three list sections own their reads and have their own suites; here they
// are markers, so this suite is about the page around them.
vi.mock('./LabelUpcoming', () => ({
  LabelUpcoming: () => <section data-testid="label-upcoming" />,
}))
vi.mock('./LabelPlayer', () => ({
  LabelPlayer: ({ labelIdOrSlug }: { labelIdOrSlug: string | number }) => (
    <div data-testid="label-player" data-label={labelIdOrSlug} />
  ),
}))
vi.mock('./LabelRoster', () => ({
  LabelRoster: () => <section data-testid="label-roster" />,
}))
vi.mock('./LabelCatalog', () => ({
  LabelCatalog: () => <section data-testid="label-catalog" />,
}))

const mockUseIsAuthenticated = vi.fn()
vi.mock('@/features/auth', () => ({
  useIsAuthenticated: () => mockUseIsAuthenticated(),
}))

// NB: do NOT mock @tanstack/react-query here — renderWithProviders needs the
// real QueryClient/QueryClientProvider. LabelDetail only calls useQueryClient
// inside onSuccess (never fired in these tests), so the real provider suffices.

vi.mock('@/lib/queryClient', () => ({
  queryKeys: {
    labels: { detail: (id: string | number) => ['labels', 'detail', String(id)] },
  },
}))

vi.mock('@/features/collections', () => ({
  EntityCollections: () => <div data-testid="entity-collections" />,
}))

vi.mock('@/features/comments', () => ({
  CommentThread: ({ entityType, entityId }: { entityType: string; entityId: number }) => (
    <div data-testid="comment-thread">
      Comments for {entityType} {entityId}
    </div>
  ),
}))

const mockUseEntityTags = vi.fn()
vi.mock('@/features/tags', async () => ({
  isGenreTagCategory: (await vi.importActual<typeof import('@/features/tags/types')>('@/features/tags/types'))
    .isGenreTagCategory,
  useEntityTags: (...args: unknown[]) => mockUseEntityTags(...args),
  AddTagDialog: ({ open }: { open: boolean }) =>
    open ? <div data-testid="add-tag-dialog">Add Tag</div> : null,
}))

vi.mock('@/features/notifications', () => ({
  NotifyMeButton: ({ bracketLabel, bracketActiveLabel }: { bracketLabel?: string; bracketActiveLabel?: string }) => (
    <button data-testid="notify-me-button" data-active-label={bracketActiveLabel}>
      [{bracketLabel}]
    </button>
  ),
}))

vi.mock('@/features/contributions', () => ({
  AttributionLine: (): null => null,
  EntityEditDrawer: ({ open, focusField }: { open: boolean; focusField?: string }) =>
    open ? (
      <div data-testid="edit-drawer" data-focus={focusField ?? ''}>
        Edit Drawer
      </div>
    ) : null,
  EntitySaveSuccessBanner: ({ visible }: { visible: boolean }) =>
    visible ? <div data-testid="save-success-banner">Saved</div> : null,
  // PSY-666: report dialog renders only when opened; the test toggles it via
  // the [Report] bracket link.
  ReportEntityDialog: ({
    open,
    entityType,
    entityName,
  }: {
    open: boolean
    entityType: string
    entityName: string
  }) =>
    open ? (
      <div data-testid="report-dialog">
        Report {entityType} {entityName}
      </div>
    ) : null,
  useEntitySaveSuccessBanner: () => ({
    isVisible: false,
    handleSaveSuccess: vi.fn(),
  }),
}))

vi.mock('@/components/shared', () => ({
  EntityDetailContainer: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="entity-detail-container">{children}</div>
  ),
  EntityDetailLayout: ({
    children,
    sidebar,
    header,
    fallback,
    entityName,
  }: {
    children: React.ReactNode
    sidebar: React.ReactNode
    header: React.ReactNode
    fallback: { href: string; label: string }
    entityName: string
  }) => (
    <div data-testid="entity-layout">
      <a href={fallback.href}>{fallback.label}</a>
      <span data-testid="entity-name">{entityName}</span>
      <div data-testid="header-slot">{header}</div>
      <div data-testid="sidebar-slot">{sidebar}</div>
      <div data-testid="content-slot">{children}</div>
    </div>
  ),
  EntityHeader: ({
    title,
    subtitle,
    actions,
  }: {
    title: string
    subtitle?: React.ReactNode
    actions?: React.ReactNode
  }) => (
    <div data-testid="entity-header">
      <h1>{title}</h1>
      {subtitle && <div data-testid="subtitle">{subtitle}</div>}
      {actions && <div data-testid="header-actions">{actions}</div>}
    </div>
  ),
  SocialLinks: () => <div data-testid="social-links">Social Links</div>,
  FollowButton: ({ entityType, entityId }: { entityType: string; entityId: number }) => (
    <button data-testid="follow-button">
      Follow {entityType} {entityId}
    </button>
  ),
  AddToCollectionButton: () => (
    <button data-testid="add-to-collection">[Add to collection]</button>
  ),
  RevisionHistory: () => <div data-testid="revision-history">Revision History</div>,
  BracketLink: ({
    label,
    onClick,
    title,
  }: {
    label: string
    onClick?: () => void
    title?: string
  }) => (
    <button onClick={onClick} title={title} data-testid={`bracket-${label}`}>
      [{label}]
    </button>
  ),
  SectionHeader: ({ title }: { title: string }) => <h3>{title}</h3>,
}))

import { LabelDetail } from './LabelDetail'

function makeLabel(overrides: Partial<LabelDetailType> = {}): LabelDetailType {
  return {
    id: 5,
    name: 'Sub Pop',
    slug: 'sub-pop',
    city: 'Seattle',
    state: 'WA',
    country: 'USA',
    founded_year: 1988,
    status: 'active',
    description: null,
    image_url: null,
    social: {
      instagram: null,
      facebook: null,
      twitter: null,
      youtube: null,
      spotify: null,
      soundcloud: null,
      bandcamp: null,
      website: null,
    },
    artist_count: 12,
    release_count: 340,
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
    ...overrides,
  }
}

function tag(id: number, name: string, wilson: number, category = 'genre') {
  return { tag_id: id, name, slug: name.replace(/\s+/g, '-'), category, wilson_score: wilson }
}

const PROFILE: LabelProfile = {
  sound: [{ tag_id: 40, name: 'slowcore', slug: 'slowcore', artist_count: 3 }],
  based_in: [
    { slug: 'phoenix-az', city: 'Phoenix', state: 'AZ', shares_name: false, artist_count: 4 },
    { city: 'London', shares_name: false, artist_count: 3 },
    { slug: 'chicago-il', city: 'Chicago', state: 'IL', shares_name: false, artist_count: 2 },
  ],
  heard_on: [{ station_id: 3, station_name: 'KEXP', station_slug: 'kexp', play_count: 9 }],
  label_mates: [
    { id: 8, slug: 'dais-records', name: 'Dais Records', shared_artist_count: 2, shared_artist_names: ['Cold Cave', 'Iceage'] },
  ],
  label_mate_total: 1,
}

function factLinks(container: HTMLElement, label: string): [string, string | null][] {
  const values = within(container).getByText(label).nextElementSibling as HTMLElement
  return within(values)
    .getAllByRole('link')
    .map(link => [link.textContent ?? '', link.getAttribute('href')])
}

function soundNames(): string[] {
  const values = screen.getAllByText('Sound')[0].nextElementSibling as HTMLElement
  return within(values).getAllByRole('link').map(link => link.textContent ?? '')
}

function signedIn(tier = 'contributor') {
  mockUseIsAuthenticated.mockReturnValue({
    user: { is_admin: false, user_tier: tier },
    isAuthenticated: true,
    isLoading: false,
  })
}

describe('LabelDetail', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockUseIsAuthenticated.mockReturnValue({
      user: null,
      isAuthenticated: false,
      isLoading: false,
    })
    mockUseEntityTags.mockReturnValue({ data: { tags: [] } })
    mockUseLabelProfile.mockReturnValue({ data: undefined })
  })

  describe('loading and error states', () => {
    it('shows a spinner while the label is fetching', () => {
      mockUseLabel.mockReturnValue({ data: undefined, isLoading: true, error: null })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(document.querySelector('.animate-spin')).toBeInTheDocument()
    })

    it('shows a 404 message for a not-found error and links back to the list', () => {
      mockUseLabel.mockReturnValue({
        data: undefined,
        isLoading: false,
        error: new Error('Label not found'),
      })
      renderWithProviders(<LabelDetail idOrSlug="bad-slug" />)
      expect(screen.getByText('Label Not Found')).toBeInTheDocument()
      expect(screen.getByText('Back to Labels').closest('a')).toHaveAttribute('href', '/labels')
    })

    it('shows a generic message for a server error', () => {
      mockUseLabel.mockReturnValue({
        data: undefined,
        isLoading: false,
        error: new Error('Server exploded'),
      })
      renderWithProviders(<LabelDetail idOrSlug="x" />)
      expect(screen.getByText('Error Loading Label')).toBeInTheDocument()
      expect(screen.getByText('Server exploded')).toBeInTheDocument()
    })

    it('shows the not-found state when label is null', () => {
      mockUseLabel.mockReturnValue({ data: null, isLoading: false, error: null })
      renderWithProviders(<LabelDetail idOrSlug="missing" />)
      expect(screen.getByText('Label Not Found')).toBeInTheDocument()
    })
  })

  describe('header', () => {
    it('prints the identity line without the status, whatever it is', () => {
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      const { unmount } = renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.getByTestId('label-identity-line').textContent).toBe(
        'Seattle, WA · est. 1988 · 12 artists · 340 releases'
      )
      unmount()

      mockUseLabel.mockReturnValue({
        data: makeLabel({ status: 'defunct', release_count: 0, founded_year: null }),
        isLoading: false,
        error: null,
      })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.getByTestId('label-identity-line').textContent).toBe(
        'Seattle, WA · 12 artists'
      )
    })

    it('puts Alert me to shows first, then Follow', () => {
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      const actions = within(screen.getByTestId('header-actions')).getAllByRole('button')
      expect(actions[0]).toHaveTextContent('[Alert me to shows]')
      expect(actions[0]).toHaveAttribute('data-active-label', 'Alerts on')
      expect(actions[1]).toHaveTextContent('Follow labels 5')
    })

    it('shows edit, add-tag and report only when signed in', () => {
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      const { unmount } = renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.queryByTestId('bracket-Suggest edit')).toBeNull()
      expect(screen.queryByTestId('bracket-Add tag')).toBeNull()
      expect(screen.queryByTestId('bracket-Report')).toBeNull()
      unmount()

      signedIn('trusted_contributor')
      const { unmount: unmountTrusted } = renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.getByTestId('bracket-Edit')).toBeInTheDocument()
      fireEvent.click(screen.getByTestId('bracket-Add tag'))
      expect(screen.getByTestId('add-tag-dialog')).toBeInTheDocument()
      fireEvent.click(screen.getByTestId('bracket-Report'))
      expect(screen.getByTestId('report-dialog')).toHaveTextContent('Report label Sub Pop')
      unmountTrusted()

      // A contributor below the trusted tier suggests rather than edits.
      signedIn('contributor')
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.getByTestId('bracket-Suggest edit')).toBeInTheDocument()
      expect(screen.queryByTestId('bracket-Edit')).toBeNull()
    })

    it('names missing facts to a signed-in visitor only', () => {
      mockUseLabel.mockReturnValue({
        data: makeLabel({ city: null, state: null, founded_year: null }),
        isLoading: false,
        error: null,
      })
      const { unmount } = renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.queryByTestId('label-missing-facts')).toBeNull()
      unmount()

      signedIn()
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      const line = screen.getByTestId('label-missing-facts')
      expect(line).toHaveTextContent('Not filled in yet: city, founded year.')
      fireEvent.click(within(line).getByTestId('bracket-Add them'))
      // Opens on the first missing fact.
      expect(screen.getByTestId('edit-drawer')).toHaveAttribute('data-focus', 'city')
    })

    it('says "Add it" for a single missing fact', () => {
      signedIn()
      mockUseLabel.mockReturnValue({
        data: makeLabel({ founded_year: null }),
        isLoading: false,
        error: null,
      })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.getByTestId('label-missing-facts')).toHaveTextContent(
        'Not filled in yet: founded year.'
      )
      expect(screen.getByTestId('bracket-Add it')).toBeInTheDocument()
    })
  })

  describe('sections', () => {
    it('renders Upcoming, Roster and Catalog in that order', () => {
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      const content = screen.getByTestId('content-slot')
      const order = within(content)
        .getAllByTestId(/^label-(upcoming|player|roster|catalog)$/)
        .map(node => node.getAttribute('data-testid'))
      expect(order).toEqual(['label-upcoming', 'label-player', 'label-roster', 'label-catalog'])
    })

    it('hides Links when no social link renders', () => {
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      const { unmount } = renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.queryByText('Links')).toBeNull()
      unmount()

      mockUseLabel.mockReturnValue({
        data: makeLabel({
          social: { ...makeLabel().social, website: 'https://subpop.com' },
        }),
        isLoading: false,
        error: null,
      })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.getByText('Links')).toBeInTheDocument()
      expect(screen.getByTestId('social-links')).toBeInTheDocument()
    })

    it('omits the Links section when every social value is off-platform', () => {
      mockUseLabel.mockReturnValue({
        data: makeLabel({
          social: {
            ...makeLabel().social,
            instagram: 'https://instagram.com.evil.test/subpop',
            spotify: 'https://spotify-account-verify.evil.test/',
          },
        }),
        isLoading: false,
        error: null,
      })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.queryByText('Links')).toBeNull()
      expect(screen.queryByTestId('social-links')).toBeNull()
    })

    it('puts only genre tags on the Sound line, the first five as the server ordered them', () => {
      mockUseEntityTags.mockReturnValue({
        data: {
          tags: [
            tag(1, 'zeal', 0),
            tag(2, 'ambient', 0),
            tag(3, 'Desert Crew', 0.9, 'crew'),
            tag(8, 'Phoenix', 0.9, 'locale'),
            tag(9, 'cassette', 0.9, 'other'),
            tag(4, 'noise', 0),
            tag(5, 'drone', 0),
            tag(6, 'folk', 0),
            tag(7, 'emo', 0),
          ],
        },
      })
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(soundNames()).toEqual(['zeal', 'ambient', 'noise', 'drone', 'folk'])
    })

    it('has no About at all for a signed-out visitor when there is nothing to say', () => {
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.queryByTestId('label-about')).toBeNull()
      expect(screen.queryByText('Sound')).toBeNull()
      expect(screen.queryByTestId('label-mates')).toBeNull()
    })

    it('fills the profile lines and the label mates from the profile read', () => {
      mockUseLabelProfile.mockReturnValue({ data: PROFILE })
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(mockUseLabelProfile).toHaveBeenCalledWith({ labelIdOrSlug: 'sub-pop' })

      for (const place of [screen.getByTestId('header-slot'), screen.getByTestId('label-about')]) {
        expect(factLinks(place, 'Sound')).toEqual([['slowcore', '/tags/slowcore']])
        expect(factLinks(place, 'Artists based in')).toEqual([
          ['Phoenix', '/scenes/phoenix-az'],
          ['Chicago', '/scenes/chicago-il'],
        ])
        // A city with no scene page keeps its place in the line, as text.
        expect(within(place).getByText('Artists based in').nextElementSibling).toHaveTextContent(
          'Phoenix · London · Chicago'
        )
        expect(factLinks(place, 'Heard on')).toEqual([['KEXP', '/radio/kexp']])
      }
      expect(within(screen.getByTestId('sidebar-slot')).getByTestId('label-mates')).toHaveClass('hidden', 'lg:block')
      expect(within(screen.getByTestId('content-slot')).getByTestId('label-mates')).toHaveClass('lg:hidden')
    })

    it('prints the state on two cities that share a name, and links each by its own scene page', () => {
      mockUseLabelProfile.mockReturnValue({
        data: {
          ...PROFILE,
          based_in: [
            { city: 'Portland', state: 'ME', shares_name: true, artist_count: 4 },
            { slug: 'phoenix-az', city: 'Phoenix', state: 'AZ', shares_name: false, artist_count: 3 },
            { slug: 'portland-or', city: 'Portland', state: 'OR', shares_name: true, artist_count: 2 },
          ],
        },
      })
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      // React reports a repeated key here and nowhere else.
      expect(consoleError).not.toHaveBeenCalled()
      consoleError.mockRestore()
      for (const place of [screen.getByTestId('header-slot'), screen.getByTestId('label-about')]) {
        expect(within(place).getByText('Artists based in').nextElementSibling).toHaveTextContent(
          'Portland, ME · Phoenix · Portland, OR'
        )
        expect(factLinks(place, 'Artists based in')).toEqual([
          ['Phoenix', '/scenes/phoenix-az'],
          ['Portland, OR', '/scenes/portland-or'],
        ])
      }
    })

    it("lets the label's own genre tags replace the roster's", () => {
      mockUseLabelProfile.mockReturnValue({ data: PROFILE })
      mockUseEntityTags.mockReturnValue({ data: { tags: [tag(1, 'grunge', 0.4)] } })
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(soundNames()).toEqual(['grunge'])
    })

    it("keeps the roster's genre tags for a label whose own tags name no genre", () => {
      mockUseLabelProfile.mockReturnValue({ data: PROFILE })
      mockUseEntityTags.mockReturnValue({ data: { tags: [tag(8, 'Phoenix', 0.9, 'locale')] } })
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(soundNames()).toEqual(['slowcore'])
    })

    it('keeps the page whole when the profile read fails', () => {
      mockUseLabelProfile.mockReturnValue({ data: undefined, isError: true, error: new Error('down') })
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.getByTestId('label-upcoming')).toBeInTheDocument()
      expect(screen.getByTestId('label-roster')).toBeInTheDocument()
      expect(screen.getByTestId('label-catalog')).toBeInTheDocument()
      expect(screen.queryByTestId('label-mates')).toBeNull()
      expect(screen.queryByText('Heard on')).toBeNull()
    })

    it('puts the phone copy of label mates between Catalog and Links, and the description in the header', () => {
      mockUseLabelProfile.mockReturnValue({ data: PROFILE })
      mockUseLabel.mockReturnValue({
        data: makeLabel({
          description: 'Seattle label since 1988.',
          social: { ...makeLabel().social, website: 'https://subpop.com' },
        }),
        isLoading: false,
        error: null,
      })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      const order = within(screen.getByTestId('content-slot'))
        .getAllByTestId(/^(label-catalog|label-mates|social-links)$/)
        .map(node => node.getAttribute('data-testid'))
      expect(order).toEqual(['label-catalog', 'label-mates', 'social-links'])
      expect(within(screen.getByTestId('subtitle')).getByTestId('label-description-phone')).toHaveTextContent(
        'Seattle label since 1988.'
      )
    })

    it('prints the description under About on desktop and in the header on phones', () => {
      mockUseLabel.mockReturnValue({
        data: makeLabel({ description: 'Seattle label since 1988.' }),
        isLoading: false,
        error: null,
      })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.getByTestId('label-about')).toHaveClass('hidden', 'lg:block')
      expect(screen.getByTestId('label-description-phone')).toHaveClass('lg:hidden')
      for (const about of screen.getAllByTestId(/^label-(about|description-phone)$/)) {
        expect(about).toHaveTextContent('Seattle label since 1988.')
        expect(within(about).queryByTestId('bracket-Suggest description')).toBeNull()
      }
    })

    it.each(['label-about', 'label-description-phone'])(
      'invites a signed-in visitor to write the missing description in %s', testId => {
      signedIn()
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      const about = screen.getByTestId(testId)
      expect(about).toHaveTextContent('Nobody has written about Sub Pop yet. Know the story?')
      fireEvent.click(within(about).getByTestId('bracket-Suggest description'))
      expect(screen.getByTestId('edit-drawer')).toHaveAttribute('data-focus', 'description')
    })

    it('lists the label tags as the Sound line in the phone strip and the desktop About', () => {
      mockUseEntityTags.mockReturnValue({
        data: {
          tags: [tag(2, 'indie rock', 0.9), tag(3, 'post-punk', 0.5), tag(1, 'lo-fi', 0.2)],
        },
      })
      mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)

      // Signed out with no description: About exists only for the desktop column.
      const about = screen.getByTestId('label-about')
      expect(about).toHaveClass('hidden', 'lg:block')
      expect(screen.queryByTestId('label-about-phone')).toBeNull()

      const soundLines = screen.getAllByText('Sound')
      expect(soundLines).toHaveLength(2)
      for (const term of soundLines) {
        const values = term.nextElementSibling as HTMLElement
        expect(within(values).getAllByRole('link').map(link => link.textContent)).toEqual([
          'indie rock',
          'post-punk',
          'lo-fi',
        ])
      }
      expect(screen.getAllByRole('link', { name: 'indie rock' })[0]).toHaveAttribute(
        'href',
        '/tags/indie-rock'
      )
      // No profile answer: the roster- and radio-derived lines stay hidden.
      expect(screen.queryByText('Artists based in')).toBeNull()
      expect(screen.queryByText('Heard on')).toBeNull()
    })
  })

  it('keeps history and mounts no comment thread while discussions are switched off', () => {
    mockUseLabel.mockReturnValue({ data: makeLabel(), isLoading: false, error: null })
    vi.stubEnv('NEXT_PUBLIC_DISCUSSIONS_ENABLED', '')
    try {
      renderWithProviders(<LabelDetail idOrSlug="sub-pop" />)
      expect(screen.getByTestId('revision-history')).toBeInTheDocument()
      expect(screen.queryByTestId('comment-thread')).toBeNull()
    } finally {
      vi.unstubAllEnvs()
    }
  })
})
