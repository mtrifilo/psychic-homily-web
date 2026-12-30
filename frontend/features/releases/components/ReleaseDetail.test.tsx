import { describe, it, expect, vi, beforeEach } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { ReleaseDetail } from './ReleaseDetail'
import type { ReleaseDetail as ReleaseDetailType } from '../types'

// next/link → plain anchor.
vi.mock('next/link', () => ({
  default: ({
    href,
    children,
    ...props
  }: {
    href: string
    children: React.ReactNode
    [key: string]: unknown
  }) => (
    <a href={href} {...props}>
      {children}
    </a>
  ),
}))

// useRelease drives all three render states.
const mockUseRelease = vi.fn()
vi.mock('../hooks/useReleases', () => ({
  useRelease: (opts: unknown) => mockUseRelease(opts),
}))

const mockUseIsAuthenticated = vi.fn(() => ({
  user: null as unknown,
  isAuthenticated: false,
}))
vi.mock('@/features/auth', () => ({
  useIsAuthenticated: () => mockUseIsAuthenticated(),
}))

const mockInvalidateQueries = vi.fn()
vi.mock('@tanstack/react-query', () => ({
  useQueryClient: () => ({ invalidateQueries: mockInvalidateQueries }),
}))

vi.mock('@/lib/queryClient', () => ({
  queryKeys: {
    releases: {
      detail: (id: string | number) => ['releases', 'detail', String(id)],
    },
  },
}))

// EntityDetailLayout must render header + sidebar + children so their content
// is assertable in the same tree.
vi.mock('@/components/shared', () => ({
  EntityDetailContainer: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="entity-detail-container">{children}</div>
  ),
  EntityDetailLayout: ({
    header,
    sidebar,
    children,
  }: {
    header: React.ReactNode
    sidebar: React.ReactNode
    children: React.ReactNode
  }) => (
    <div>
      <div data-testid="header">{header}</div>
      <aside data-testid="sidebar">{sidebar}</aside>
      <main>{children}</main>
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
    <div>
      <h1>{title}</h1>
      {subtitle && <div>{subtitle}</div>}
      {actions && <div>{actions}</div>}
    </div>
  ),
  RevisionHistory: ({ entityType }: { entityType: string }) => (
    <div data-testid="revision-history">{entityType} revisions</div>
  ),
  AddToCollectionButton: () => (
    <button data-testid="add-to-collection">Collect</button>
  ),
  ReleaseSaveButton: () => (
    <button data-testid="save-release">Save release</button>
  ),
  ImageAttribution: () => null,
  BracketLink: ({
    label,
    onClick,
    title,
  }: {
    label: string
    onClick: () => void
    title?: string
  }) => (
    <button onClick={onClick} title={title}>
      {label}
    </button>
  ),
  // PSY-1187/1195: the music player. Echo the Bandcamp + Spotify URLs so the
  // wire-up (which links get fed to the embed) is assertable without the
  // resolver fetch.
  MusicEmbed: ({
    bandcampAlbumUrl,
    spotifyUrl,
    artistName,
  }: {
    bandcampAlbumUrl?: string | null
    spotifyUrl?: string | null
    artistName: string
  }) => (
    <div
      data-testid="music-embed"
      data-url={bandcampAlbumUrl ?? ''}
      data-spotify-url={spotifyUrl ?? ''}
    >
      Music embed for {artistName}
    </div>
  ),
}))

vi.mock('@/features/contributions', () => ({
  AttributionLine: (): null => null,
  EntityEditDrawer: ({ open }: { open: boolean }) =>
    open ? <div data-testid="edit-drawer">Edit Drawer</div> : null,
  EntitySaveSuccessBanner: ({ visible }: { visible: boolean }) =>
    visible ? <div data-testid="save-banner">Saved</div> : null,
  // PSY-661: report dialog renders only when opened; the test toggles it via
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

vi.mock('@/features/tags', () => ({
  EntityTagList: () => <div data-testid="entity-tag-list" />,
  AddTagDialog: ({ open }: { open: boolean }) =>
    open ? <div data-testid="add-tag-dialog">Add Tag</div> : null,
}))

// PSY-660: the add-link dialog renders only when opened via the [Add link]
// bracket (which is itself tier-gated).
vi.mock('./AddReleaseLinkDialog', () => ({
  AddReleaseLinkDialog: ({
    open,
    releaseTitle,
  }: {
    open: boolean
    releaseTitle: string
  }) =>
    open ? (
      <div data-testid="add-link-dialog">Add link to {releaseTitle}</div>
    ) : null,
}))

vi.mock('@/features/radio', () => ({
  AsHeardOn: ({
    entityType,
    entitySlug,
  }: {
    entityType: string
    entitySlug: string
  }) => (
    <div data-testid="as-heard-on">
      Radio plays: {entityType}/{entitySlug}
    </div>
  ),
}))

vi.mock('@/features/collections', () => ({
  EntityCollections: () => <div data-testid="entity-collections" />,
}))

vi.mock('@/features/charts', () => ({
  EntityChartRankBadge: () => null,
}))

vi.mock('@/features/comments', () => ({
  CommentThread: ({
    entityType,
    entityId,
  }: {
    entityType: string
    entityId: number
  }) => (
    <div data-testid="comment-thread">
      Comments for {entityType} {entityId}
    </div>
  ),
}))

vi.mock('@/components/ui/badge', () => ({
  Badge: ({ children }: { children: React.ReactNode }) => (
    <span>{children}</span>
  ),
}))

vi.mock('@/components/ui/button', () => ({
  Button: ({
    children,
    asChild,
    ...props
  }: {
    children: React.ReactNode
    asChild?: boolean
    [key: string]: unknown
  }) => {
    if (asChild) return <>{children}</>
    return <button {...props}>{children}</button>
  },
}))

function makeRelease(
  overrides: Partial<ReleaseDetailType> = {}
): ReleaseDetailType {
  return {
    id: 1,
    title: 'In Rainbows',
    slug: 'in-rainbows',
    release_type: 'lp',
    release_year: 2007,
    release_date: '2007-10-10',
    cover_art_url: 'https://example.com/in-rainbows.jpg',
    cover_art_source: null,
    cover_art_source_url: null,
    description: 'The seventh studio album.',
    artists: [{ id: 1, slug: 'radiohead', name: 'Radiohead', role: 'main' }],
    labels: [
      {
        id: 1,
        name: 'XL Recordings',
        slug: 'xl-recordings',
        catalog_number: 'XLLP324',
      },
    ],
    external_links: [
      { id: 1, platform: 'bandcamp', url: 'https://radiohead.bandcamp.com' },
      { id: 2, platform: 'spotify', url: 'https://open.spotify.com/album/x' },
    ],
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
    ...overrides,
  }
}

describe('ReleaseDetail', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockUseIsAuthenticated.mockReturnValue({
      user: null,
      isAuthenticated: false,
    })
  })

  describe('loading state', () => {
    it('shows a spinner while loading', () => {
      mockUseRelease.mockReturnValue({
        data: undefined,
        isLoading: true,
        error: null,
      })
      const { container } = render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(container.querySelector('.animate-spin')).toBeInTheDocument()
    })
  })

  describe('error state', () => {
    it('renders a generic error message', () => {
      mockUseRelease.mockReturnValue({
        data: undefined,
        isLoading: false,
        error: new Error('Something broke'),
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.getByText('Error Loading Release')).toBeInTheDocument()
      expect(screen.getByText('Something broke')).toBeInTheDocument()
    })

    it('renders a not-found message for 404-style errors', () => {
      mockUseRelease.mockReturnValue({
        data: undefined,
        isLoading: false,
        error: new Error('release not found'),
      })
      render(<ReleaseDetail idOrSlug="missing" />)
      expect(screen.getByText('Release Not Found')).toBeInTheDocument()
    })

    it('offers a back-to-releases link on error', () => {
      mockUseRelease.mockReturnValue({
        data: undefined,
        isLoading: false,
        error: new Error('boom'),
      })
      render(<ReleaseDetail idOrSlug="x" />)
      expect(screen.getByText('Back to Releases').closest('a')).toHaveAttribute(
        'href',
        '/releases'
      )
    })
  })

  describe('no data state', () => {
    it('renders not-found when data is null', () => {
      mockUseRelease.mockReturnValue({
        data: null,
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="x" />)
      expect(screen.getByText('Release Not Found')).toBeInTheDocument()
    })
  })

  describe('with release data', () => {
    beforeEach(() => {
      mockUseRelease.mockReturnValue({
        data: makeRelease(),
        isLoading: false,
        error: null,
      })
    })

    it('renders the release title as a heading', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(
        screen.getByRole('heading', { level: 1, name: 'In Rainbows' })
      ).toBeInTheDocument()
    })

    it('renders the cover art in the sidebar', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      const img = screen.getByAltText('In Rainbows cover art')
      expect(img).toHaveAttribute('src', 'https://example.com/in-rainbows.jpg')
    })

    it('asks the archive for its large thumbnail, not the original', () => {
      const stored =
        'https://coverartarchive.org/release-group/14c330e3-3445-42af-a0c8-3a91fae3b788/front'
      mockUseRelease.mockReturnValue({
        data: makeRelease({ cover_art_url: stored }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.getByAltText('In Rainbows cover art')).toHaveAttribute(
        'src',
        `${stored}-1200`
      )
    })

    it('renders the description', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.getByText('The seventh studio album.')).toBeInTheDocument()
    })

    it('renders artists linked to their pages', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      const artist = screen.getByRole('link', { name: 'Radiohead' })
      expect(artist).toHaveAttribute('href', '/artists/radiohead')
    })

    it('renders the formatted release date', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      // Day can shift by one in non-UTC test runners since the date string is
      // parsed as UTC midnight; match month + year, which are stable.
      expect(
        screen.getByText(/Released:\s+October \d+, 2007/)
      ).toBeInTheDocument()
    })

    it('renders a label with its catalog number', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.getByText('XL Recordings')).toBeInTheDocument()
      expect(screen.getByText('(XLLP324)')).toBeInTheDocument()
    })

    it('renders external listen/buy links with mapped platform labels', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      const bandcamp = screen.getByText('Bandcamp').closest('a')
      expect(bandcamp).toHaveAttribute('href', 'https://radiohead.bandcamp.com')
      expect(screen.getByText('Spotify')).toBeInTheDocument()
    })

    it('renders the radio "As Heard On" panel for the release slug', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(
        screen.getByText('Radio plays: release/in-rainbows')
      ).toBeInTheDocument()
    })

    it('renders the comment thread bound to the release id', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.getByText('Comments for release 1')).toBeInTheDocument()
    })

    it('mounts no comment thread while discussions are switched off', () => {
      vi.stubEnv('NEXT_PUBLIC_DISCUSSIONS_ENABLED', '')
      try {
        render(<ReleaseDetail idOrSlug="in-rainbows" />)
        expect(screen.getByText('Radio plays: release/in-rainbows')).toBeInTheDocument()
        expect(screen.queryByText('Comments for release 1')).toBeNull()
      } finally {
        vi.unstubAllEnvs()
      }
    })

    it('does not render edit affordances for anonymous users', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.queryByText('Edit')).not.toBeInTheDocument()
      expect(screen.queryByText('Suggest edit')).not.toBeInTheDocument()
    })

    // PSY-661: the report affordance is auth-gated.
    it('does not render the Report bracket link for anonymous users', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.queryByTitle('Report an issue')).not.toBeInTheDocument()
    })

    // PSY-660: the add-link affordance is tier-gated, so anonymous users never
    // see it.
    it('does not render the Add link bracket for anonymous users', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.queryByText('Add link')).not.toBeInTheDocument()
    })
  })

  describe('contributor affordances', () => {
    it('shows "Suggest edit" for a signed-in non-privileged user', () => {
      mockUseIsAuthenticated.mockReturnValue({
        user: { is_admin: false, user_tier: 'contributor' },
        isAuthenticated: true,
      })
      mockUseRelease.mockReturnValue({
        data: makeRelease(),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.getByText('Suggest edit')).toBeInTheDocument()
    })

    it('shows "Edit" for an admin who can edit directly', () => {
      mockUseIsAuthenticated.mockReturnValue({
        user: { is_admin: true },
        isAuthenticated: true,
      })
      mockUseRelease.mockReturnValue({
        data: makeRelease(),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.getByText('Edit')).toBeInTheDocument()
    })

    it('offers "Suggest description" when the release has no description', () => {
      mockUseIsAuthenticated.mockReturnValue({
        user: { is_admin: false, user_tier: 'contributor' },
        isAuthenticated: true,
      })
      mockUseRelease.mockReturnValue({
        data: makeRelease({ description: null }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.getByText('Suggest description')).toBeInTheDocument()
    })

    // PSY-660: the [Add link] bracket is gated to admin / trusted_contributor /
    // local_ambassador — the same tiers the backend authorizes. A plain
    // contributor (and new_user) must NOT see it, since the backend would 403.
    it('does not show the Add link bracket for a plain contributor', () => {
      mockUseIsAuthenticated.mockReturnValue({
        user: { is_admin: false, user_tier: 'contributor' },
        isAuthenticated: true,
      })
      mockUseRelease.mockReturnValue({
        data: makeRelease(),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.queryByText('Add link')).not.toBeInTheDocument()
    })

    it('does not show the Add link bracket for a new_user', () => {
      mockUseIsAuthenticated.mockReturnValue({
        user: { is_admin: false, user_tier: 'new_user' },
        isAuthenticated: true,
      })
      mockUseRelease.mockReturnValue({
        data: makeRelease(),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.queryByText('Add link')).not.toBeInTheDocument()
    })

    it('shows the Add link bracket for a trusted_contributor and opens the dialog', () => {
      mockUseIsAuthenticated.mockReturnValue({
        user: { is_admin: false, user_tier: 'trusted_contributor' },
        isAuthenticated: true,
      })
      mockUseRelease.mockReturnValue({
        data: makeRelease(),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)

      const addLink = screen.getByText('Add link')
      expect(addLink).toBeInTheDocument()
      // Dialog is closed until the bracket is clicked.
      expect(screen.queryByTestId('add-link-dialog')).not.toBeInTheDocument()

      fireEvent.click(addLink)
      expect(screen.getByText('Add link to In Rainbows')).toBeInTheDocument()
    })

    it('shows the Add link bracket for a local_ambassador', () => {
      mockUseIsAuthenticated.mockReturnValue({
        user: { is_admin: false, user_tier: 'local_ambassador' },
        isAuthenticated: true,
      })
      mockUseRelease.mockReturnValue({
        data: makeRelease(),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.getByText('Add link')).toBeInTheDocument()
    })

    it('shows the Add link bracket for an admin', () => {
      mockUseIsAuthenticated.mockReturnValue({
        user: { is_admin: true },
        isAuthenticated: true,
      })
      mockUseRelease.mockReturnValue({
        data: makeRelease(),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.getByText('Add link')).toBeInTheDocument()
    })

    // PSY-661: signed-in users get a [Report] affordance that opens the
    // report dialog bound to the release.
    it('shows the Report bracket link and opens the report dialog', () => {
      mockUseIsAuthenticated.mockReturnValue({
        user: { is_admin: false, user_tier: 'contributor' },
        isAuthenticated: true,
      })
      mockUseRelease.mockReturnValue({
        data: makeRelease(),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)

      const reportLink = screen.getByTitle('Report an issue')
      expect(reportLink).toBeInTheDocument()
      // Dialog is closed until the link is clicked.
      expect(screen.queryByTestId('report-dialog')).not.toBeInTheDocument()

      fireEvent.click(reportLink)
      expect(screen.getByText('Report release In Rainbows')).toBeInTheDocument()
    })
  })

  // PSY-1187: a Bandcamp album/track link renders a playable embed alongside
  // the "Listen / Buy" cards; a bare profile link does not (the embed can't
  // resolve a profile root, so only the card shows).
  describe('bandcamp embed', () => {
    beforeEach(() => {
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          external_links: [
            {
              id: 1,
              platform: 'bandcamp',
              url: 'https://artificialgo.bandcamp.com/album/triple-ones',
            },
            {
              id: 2,
              platform: 'spotify',
              url: 'https://open.spotify.com/album/x',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
    })

    it('renders the Bandcamp player fed the album URL', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      const embed = screen.getByTestId('music-embed')
      expect(embed).toHaveAttribute(
        'data-url',
        'https://artificialgo.bandcamp.com/album/triple-ones'
      )
    })

    it('keeps the clickable Bandcamp link alongside the embed', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      // The "Listen / Buy" card link is still present.
      const bandcamp = screen.getByText('Bandcamp').closest('a')
      expect(bandcamp).toHaveAttribute(
        'href',
        'https://artificialgo.bandcamp.com/album/triple-ones'
      )
    })

    it('renders a track URL embed', () => {
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          external_links: [
            {
              id: 1,
              platform: 'bandcamp',
              url: 'https://artificialgo.bandcamp.com/track/triple-ones',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.getByTestId('music-embed')).toHaveAttribute(
        'data-url',
        'https://artificialgo.bandcamp.com/track/triple-ones'
      )
    })

    it('feeds no Bandcamp URL for a bare Bandcamp profile link', () => {
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          external_links: [
            {
              id: 1,
              platform: 'bandcamp',
              url: 'https://radiohead.bandcamp.com',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      // No album/track Bandcamp link and no Spotify link → no embed at all.
      expect(screen.queryByTestId('music-embed')).not.toBeInTheDocument()
      // The link card is still shown.
      expect(screen.getByText('Bandcamp').closest('a')).toHaveAttribute(
        'href',
        'https://radiohead.bandcamp.com'
      )
    })

    it('picks the first album/track URL when several Bandcamp links exist', () => {
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          external_links: [
            { id: 1, platform: 'bandcamp', url: 'https://a.bandcamp.com' },
            {
              id: 2,
              platform: 'Bandcamp',
              url: 'https://a.bandcamp.com/album/first',
            },
            {
              id: 3,
              platform: 'bandcamp',
              url: 'https://a.bandcamp.com/track/second',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      // Case-insensitive platform match + first matching album/track wins.
      expect(screen.getByTestId('music-embed')).toHaveAttribute(
        'data-url',
        'https://a.bandcamp.com/album/first'
      )
    })

    it('uses the main artist name for the embed', () => {
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          artists: [
            { id: 1, slug: 'opener', name: 'Opener', role: 'featured' },
            { id: 2, slug: 'headliner', name: 'Headliner', role: 'main' },
          ],
          external_links: [
            {
              id: 1,
              platform: 'bandcamp',
              url: 'https://x.bandcamp.com/album/y',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.getByText('Music embed for Headliner')).toBeInTheDocument()
    })
  })

  // PSY-1195: a Spotify link is also fed to MusicEmbed (alongside any Bandcamp
  // album/track URL). A Spotify-only release renders a playable Spotify embed;
  // a release with both keeps the Bandcamp precedence from PSY-1187.
  describe('spotify embed', () => {
    it('feeds the Spotify URL to the embed when there is no Bandcamp album/track link', () => {
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          external_links: [
            {
              id: 1,
              platform: 'spotify',
              url: 'https://open.spotify.com/album/4Z8W4fKeB5YxbusRsdQVPb',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      const embed = screen.getByTestId('music-embed')
      expect(embed).toHaveAttribute(
        'data-spotify-url',
        'https://open.spotify.com/album/4Z8W4fKeB5YxbusRsdQVPb'
      )
      // No Bandcamp album/track URL is fed in this case.
      expect(embed).toHaveAttribute('data-url', '')
    })

    it('feeds a Spotify-only release alongside a bare Bandcamp profile link', () => {
      // The bare profile link is not embeddable, but the Spotify link is — so
      // the embed still renders, fed only the Spotify URL.
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          external_links: [
            {
              id: 1,
              platform: 'bandcamp',
              url: 'https://radiohead.bandcamp.com',
            },
            {
              id: 2,
              platform: 'spotify',
              url: 'https://open.spotify.com/album/4Z8W4fKeB5YxbusRsdQVPb',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      const embed = screen.getByTestId('music-embed')
      expect(embed).toHaveAttribute('data-url', '')
      expect(embed).toHaveAttribute(
        'data-spotify-url',
        'https://open.spotify.com/album/4Z8W4fKeB5YxbusRsdQVPb'
      )
    })

    it('feeds BOTH URLs when a release has a Bandcamp album AND a Spotify link', () => {
      // MusicEmbed's internal priority renders Bandcamp first; the wire-up just
      // hands it both, so the data flows through unchanged.
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          external_links: [
            {
              id: 1,
              platform: 'bandcamp',
              url: 'https://radiohead.bandcamp.com/album/in-rainbows',
            },
            {
              id: 2,
              platform: 'spotify',
              url: 'https://open.spotify.com/album/4Z8W4fKeB5YxbusRsdQVPb',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      const embed = screen.getByTestId('music-embed')
      expect(embed).toHaveAttribute(
        'data-url',
        'https://radiohead.bandcamp.com/album/in-rainbows'
      )
      expect(embed).toHaveAttribute(
        'data-spotify-url',
        'https://open.spotify.com/album/4Z8W4fKeB5YxbusRsdQVPb'
      )
    })

    it('picks the first Spotify link (case-insensitive platform) when several exist', () => {
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          external_links: [
            {
              id: 1,
              platform: 'Spotify',
              url: 'https://open.spotify.com/album/first',
            },
            {
              id: 2,
              platform: 'spotify',
              url: 'https://open.spotify.com/album/second',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.getByTestId('music-embed')).toHaveAttribute(
        'data-spotify-url',
        'https://open.spotify.com/album/first'
      )
    })

    it('renders no embed when a release has only non-embeddable links', () => {
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          external_links: [
            {
              id: 1,
              platform: 'discogs',
              url: 'https://www.discogs.com/release/1',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.queryByTestId('music-embed')).not.toBeInTheDocument()
    })
  })

  describe('optional fields omitted', () => {
    beforeEach(() => {
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          description: null,
          external_links: [],
          labels: [],
          release_date: null,
        }),
        isLoading: false,
        error: null,
      })
    })

    it('omits the About section without a description', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.queryByText('About')).not.toBeInTheDocument()
    })

    it('omits the Listen / Buy section without external links', () => {
      render(<ReleaseDetail idOrSlug="in-rainbows" />)
      expect(screen.queryByText('Listen / Buy')).not.toBeInTheDocument()
    })
  })

  // PSY-1996: a stored row whose URL is not anchored to the platform it names
  // renders no link at all. Nothing backfills, so this gate is the only thing
  // between a row written before the write boundary existed and a
  // platform-labelled href pointing anywhere.
  describe('external-link render gate', () => {
    it('renders no link for a row whose host is not on the named platform', () => {
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          external_links: [
            {
              id: 1,
              platform: 'bandcamp',
              url: 'https://bandcamp-checkout.evil.test/album/x',
            },
            {
              id: 2,
              platform: 'spotify',
              url: 'https://open.spotify.com/album/ok',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)

      expect(screen.queryByText('Bandcamp')).not.toBeInTheDocument()
      expect(
        document.querySelector(
          'a[href="https://bandcamp-checkout.evil.test/album/x"]'
        )
      ).toBeNull()
      // The conforming sibling still renders.
      expect(screen.getByText('Spotify').closest('a')).toHaveAttribute(
        'href',
        'https://open.spotify.com/album/ok'
      )
    })

    it('renders no link for an unknown platform', () => {
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          external_links: [
            {
              id: 1,
              platform: 'napster',
              url: 'https://us.napster.com/album/x',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)

      expect(
        document.querySelector('a[href="https://us.napster.com/album/x"]')
      ).toBeNull()
    })

    // A heading over nothing is the PSY-1302 failure mode, and it is what a
    // gate applied to the list but not the heading would produce.
    it('omits the Listen / Buy heading when every stored row is refused', () => {
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          external_links: [
            { id: 1, platform: 'bandcamp', url: 'https://evil.test/album/x' },
            {
              id: 2,
              platform: 'napster',
              url: 'https://us.napster.com/album/x',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)

      expect(screen.queryByText('Listen / Buy')).not.toBeInTheDocument()
      expect(screen.queryByTestId('music-embed')).not.toBeInTheDocument()
    })

    it('feeds no embed URL from a refused Bandcamp row', () => {
      mockUseRelease.mockReturnValue({
        data: makeRelease({
          external_links: [
            {
              id: 1,
              platform: 'bandcamp',
              url: 'https://evil.test/album/triple-ones',
            },
            {
              id: 2,
              platform: 'spotify',
              url: 'https://open.spotify.com/album/ok',
            },
          ],
        }),
        isLoading: false,
        error: null,
      })
      render(<ReleaseDetail idOrSlug="in-rainbows" />)

      const embed = screen.getByTestId('music-embed')
      expect(embed).toHaveAttribute('data-url', '')
      expect(embed).toHaveAttribute(
        'data-spotify-url',
        'https://open.spotify.com/album/ok'
      )
    })
  })
})
