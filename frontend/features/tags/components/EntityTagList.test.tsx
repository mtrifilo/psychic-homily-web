import React from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'

// AddTagForm debounces the search input by 300ms (real setTimeout, not fake
// timers). Under parallel test-runner contention the real-clock 300ms can be
// delayed by the OS scheduler + React render budget, and the
// @testing-library default waitFor / findBy* timeout (1000ms) is too tight.
// Generic 3000ms slack on the "wait for search results / no-match copy" calls
// covers full-suite parallel-load runs while still catching genuine
// regressions inside one test runtime.
const DEBOUNCE_TIMEOUT = { timeout: 3000 }

// PSY-460 introduces a mobile "Show all tags" Sheet alongside the existing
// desktop top-5 cap. Both rows render in the DOM (swapped via Tailwind's
// `sm:hidden` / `hidden sm:flex` utilities — jsdom does not apply those
// styles). Existing assertions about "the visible pill row" predate that
// split and now match elements in both rows. The helper below scopes queries
// to the desktop row so the original behavior keeps being exercised; mobile-
// specific assertions go through the `entity-tag-list-mobile-row` /
// `entity-tag-list-mobile-sheet` testids instead.
function desktopRow() {
  return screen.getByTestId('entity-tag-list-desktop-row')
}

// Mock next/link
vi.mock('next/link', () => ({
  default: ({ href, children, ...props }: { href: string; children: React.ReactNode }) => (
    <a href={href} {...props}>{children}</a>
  ),
}))

// Shape mirrors EntityTagsResponse from features/tags/types.ts. Spelled out
// locally (rather than importing the type) so test fixtures keep working if
// the module under test is re-exported differently.
type MockEntityTag = {
  tag_id: number
  name: string
  slug: string
  category: string
  is_official: boolean
  upvotes: number
  downvotes: number
  wilson_score: number
  user_vote: number
  // PSY-479: attribution fields. `null` is a valid wire value (older seed
  // rows where the user has no username) and the hover card renders a
  // "Source: system seed" line in that case.
  added_by_user_id?: number | null
  added_by_username?: string | null
  added_at?: string | null
}
type MockEntityTags = { tags: MockEntityTag[] }

const mockEntityTags: MockEntityTags = {
  tags: [
    { tag_id: 1, name: 'rock', slug: 'rock', category: 'genre', is_official: true, upvotes: 3, downvotes: 0, wilson_score: 0.56, user_vote: 0 },
    { tag_id: 2, name: 'indie', slug: 'indie', category: 'genre', is_official: false, upvotes: 1, downvotes: 0, wilson_score: 0.21, user_vote: 0 },
  ],
}

const mockManyTags = {
  tags: [
    { tag_id: 1, name: 'rock', slug: 'rock', category: 'genre', is_official: false, upvotes: 3, downvotes: 0, wilson_score: 0.56, user_vote: 0 },
    { tag_id: 2, name: 'indie', slug: 'indie', category: 'genre', is_official: false, upvotes: 1, downvotes: 0, wilson_score: 0.21, user_vote: 0 },
    { tag_id: 3, name: 'punk', slug: 'punk', category: 'genre', is_official: false, upvotes: 5, downvotes: 1, wilson_score: 0.62, user_vote: 0 },
    { tag_id: 4, name: 'shoegaze', slug: 'shoegaze', category: 'genre', is_official: false, upvotes: 2, downvotes: 0, wilson_score: 0.34, user_vote: 0 },
    { tag_id: 5, name: 'post-punk', slug: 'post-punk', category: 'genre', is_official: false, upvotes: 4, downvotes: 0, wilson_score: 0.60, user_vote: 0 },
    { tag_id: 6, name: 'noise', slug: 'noise', category: 'genre', is_official: false, upvotes: 0, downvotes: 0, wilson_score: 0.0, user_vote: 0 },
    { tag_id: 7, name: 'experimental', slug: 'experimental', category: 'genre', is_official: false, upvotes: 1, downvotes: 1, wilson_score: 0.09, user_vote: 0 },
  ],
}

type MockSearchTag = {
  id: number
  name: string
  slug: string
  category: string
  is_official: boolean
  usage_count: number
  created_at: string
  matched_via_alias?: string
}
type MockSearchTags = { tags: MockSearchTag[] }

const defaultMockSearchTags: MockSearchTags = {
  tags: [
    { id: 3, name: 'punk', slug: 'punk', category: 'genre', is_official: false, usage_count: 5, created_at: '' },
  ],
}

const mockAddMutate = vi.fn()
let currentMockTags: MockEntityTags = mockEntityTags
let currentMockSearchTags: MockSearchTags = defaultMockSearchTags
let mockAddMutationError: Error | null = null

vi.mock('../hooks', () => ({
  useEntityTags: () => ({
    data: currentMockTags,
    isLoading: false,
  }),
  useAddTagToEntity: () => ({
    mutate: mockAddMutate,
    isPending: false,
    error: mockAddMutationError,
  }),
  useVoteOnTag: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useRemoveTagVote: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  useSearchTags: () => ({
    data: currentMockSearchTags,
    isLoading: false,
  }),
}))

// The category tint is stubbed so the dialog's class assertions stay legible.
// Everything else comes from the real module: a hardcoded category list here
// would let the dialog's filter row drift from the vocabulary the app ships.
// Note the stub does NOT reach the tag pill, which styles itself through
// `getTagChipClasses` and so is asserted against real class strings.
vi.mock('../types', async importOriginal => ({
  ...(await importOriginal<typeof import('../types')>()),
  getCategoryChipClasses: () => '',
}))

// Default auth context: a contributor (can create tags). Individual tests
// override `mockAuthUser` to exercise the new_user disabled-Create path
// added in PSY-443.
type MockAuthUser = { user_tier?: string; is_admin?: boolean } | null
let mockAuthUser: MockAuthUser = { user_tier: 'contributor' }
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({
    user: mockAuthUser,
    isAuthenticated: Boolean(mockAuthUser),
    isLoading: false,
    error: null as Error | null,
    setUser: vi.fn(),
    setError: vi.fn(),
    clearError: vi.fn(),
    logout: vi.fn(),
  }),
}))

import { EntityTagList, AddTagDialog } from './EntityTagList'
import { DESCRIPTIVE_TAG_CATEGORIES } from '../types'

describe('EntityTagList add-tag dialog accessibility', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    currentMockTags = mockEntityTags
    currentMockSearchTags = defaultMockSearchTags
    mockAuthUser = { user_tier: 'contributor' }
    mockAddMutationError = null
  })

  it('renders the Add button when authenticated', () => {
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )
    expect(screen.getByRole('button', { name: 'Add tag' })).toBeInTheDocument()
  })

  it('does not render the Add button when not authenticated', () => {
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )
    expect(screen.queryByRole('button', { name: 'Add tag' })).not.toBeInTheDocument()
  })

  it('shows official badge icon for official tags and not for community tags', () => {
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )
    const row = desktopRow()
    // The official tag "rock" should have a title tooltip indicating official status
    const rockLink = within(row).getByRole('link', { name: 'rock' })
    expect(rockLink).toHaveAttribute('title', 'rock (Official)')

    // The community tag "indie" should have a plain title
    const indieLink = within(row).getByRole('link', { name: 'indie' })
    expect(indieLink).toHaveAttribute('title', 'indie')

    // The visible BadgeCheck icon marker is present exactly once within the
    // desktop row (only on the official tag) so the distinction is not
    // tooltip-only.
    const officialMarkers = within(row).getAllByRole('img', { name: 'Official tag' })
    expect(officialMarkers).toHaveLength(1)

    // And the official pill wrapper carries the primary-accent background
    // so it reads as curated at a glance (ISSUE-004 tags-audit-2).
    const officialPill = officialMarkers[0].closest('div')
    expect(officialPill?.className).toContain('bg-primary/10')
  })

  it('opens add-tag dialog with title and no aria-describedby attribute', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )

    await user.click(screen.getByRole('button', { name: 'Add tag' }))

    // Dialog should be open with a title
    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeInTheDocument()
    })
    expect(screen.getByText('Add Tag')).toBeInTheDocument()

    // The dialog should NOT have aria-describedby (we passed undefined to suppress it)
    const dialog = screen.getByRole('dialog')
    expect(dialog).not.toHaveAttribute('aria-describedby')
  })

  it('submits first search result when Enter is pressed with matching tags', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )

    // Open the dialog
    await user.click(screen.getByRole('button', { name: 'Add tag' }))
    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeInTheDocument()
    })

    // Type a search query (>= 2 chars to trigger search)
    const input = screen.getByPlaceholderText('Search tags or type a new one...')
    await user.type(input, 'punk')

    // Wait for search results to appear (debounce + render under
    // parallel-load contention — see DEBOUNCE_TIMEOUT).
    expect(await screen.findByText('punk', undefined, DEBOUNCE_TIMEOUT)).toBeInTheDocument()

    // Press Enter
    await user.keyboard('{Enter}')

    // Should have called the add mutation with the first result (tag id 3)
    expect(mockAddMutate).toHaveBeenCalledWith(
      expect.objectContaining({ entityType: 'artist', entityId: 1, tag_id: 3 }),
      expect.any(Object)
    )
  })
})

describe('EntityTagList top-5 cap and Wilson score sorting', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    currentMockTags = mockManyTags
    currentMockSearchTags = defaultMockSearchTags
    mockAuthUser = { user_tier: 'contributor' }
    mockAddMutationError = null
  })

  it('shows only top 5 tags by default when more than 5 exist', () => {
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    // 7 tags total, only 5 should be visible in the desktop row.
    const tagLinks = within(desktopRow()).getAllByRole('link')
    expect(tagLinks).toHaveLength(5)
  })

  it('sorts tags by Wilson score (highest first)', () => {
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    const tagLinks = within(desktopRow()).getAllByRole('link')
    // Expected order by wilson_score descending: punk(0.62), post-punk(0.60), rock(0.56), shoegaze(0.34), indie(0.21)
    expect(tagLinks[0]).toHaveTextContent('punk')
    expect(tagLinks[1]).toHaveTextContent('post-punk')
    expect(tagLinks[2]).toHaveTextContent('rock')
    expect(tagLinks[3]).toHaveTextContent('shoegaze')
    expect(tagLinks[4]).toHaveTextContent('indie')
  })

  it('shows "Show N more" button when tags exceed the cap', () => {
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    expect(within(desktopRow()).getByText('Show 2 more')).toBeInTheDocument()
  })

  it('expands to show all tags when "Show N more" is clicked', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    await user.click(within(desktopRow()).getByText('Show 2 more'))

    // All 7 tags should now be visible in the desktop row.
    const tagLinks = within(desktopRow()).getAllByRole('link')
    expect(tagLinks).toHaveLength(7)
  })

  it('collapses back to 5 tags when "Show less" is clicked', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    const row = desktopRow()
    // Expand
    await user.click(within(row).getByText('Show 2 more'))
    expect(within(row).getAllByRole('link')).toHaveLength(7)

    // Collapse
    await user.click(within(row).getByText('Show less'))
    expect(within(row).getAllByRole('link')).toHaveLength(5)
  })

  it('does not show expand button when 5 or fewer tags exist', () => {
    currentMockTags = mockEntityTags // only 2 tags
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    // Only the desktop cap chip is tested here — the mobile "Show all"
    // chip has its own suite below.
    expect(within(desktopRow()).queryByText(/Show \d+ more/)).not.toBeInTheDocument()
    expect(within(desktopRow()).queryByText('Show less')).not.toBeInTheDocument()
  })
})

// PSY-442: alias transparency in the add-tag autocomplete.
// When the backend indicates an autocomplete row matched via `tag_aliases`
// rather than `tags.name`, the dialog must render a small caption under
// the tag name so the user sees which term was interpreted as the
// canonical form. Rows that matched by name render unchanged.
describe('EntityTagList add-tag dialog alias caption', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    currentMockTags = mockEntityTags
    currentMockSearchTags = defaultMockSearchTags
    mockAuthUser = { user_tier: 'contributor' }
    mockAddMutationError = null
  })

  async function openDialogAndSearch(queryText: string) {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )
    await user.click(screen.getByRole('button', { name: 'Add tag' }))
    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeInTheDocument()
    })
    const input = screen.getByPlaceholderText('Search tags or type a new one...')
    await user.type(input, queryText)
    return user
  }

  it('renders the "matched" caption when a result carries matched_via_alias', async () => {
    currentMockSearchTags = {
      tags: [
        {
          id: 3,
          name: 'punk',
          slug: 'punk',
          category: 'genre',
          is_official: false,
          usage_count: 15,
          created_at: '',
          matched_via_alias: 'punk-rock',
        },
      ],
    }

    await openDialogAndSearch('punk-rock')

    expect(await screen.findByText('punk', undefined, DEBOUNCE_TIMEOUT)).toBeInTheDocument()

    const caption = screen.getByTestId('tag-autocomplete-matched-alias')
    expect(caption).toBeInTheDocument()
    expect(caption).toHaveTextContent(/matched\s+[“"]punk-rock[”"]/)
  })

  it('omits the caption for rows matched by name', async () => {
    // The default search mock does NOT set matched_via_alias — that
    // mirrors the "user typed the canonical form" case.
    await openDialogAndSearch('punk')

    expect(await screen.findByText('punk', undefined, DEBOUNCE_TIMEOUT)).toBeInTheDocument()

    expect(
      screen.queryByTestId('tag-autocomplete-matched-alias')
    ).not.toBeInTheDocument()
  })

  it('renders captions only on the rows that matched via alias in a mixed result set', async () => {
    currentMockSearchTags = {
      tags: [
        {
          id: 3,
          name: 'punk',
          slug: 'punk',
          category: 'genre',
          is_official: false,
          usage_count: 15,
          created_at: '',
          matched_via_alias: 'punk-rock',
        },
        {
          id: 4,
          name: 'post-punk',
          slug: 'post-punk',
          category: 'genre',
          is_official: false,
          usage_count: 7,
          created_at: '',
          // no matched_via_alias — matched by name
        },
      ],
    }

    await openDialogAndSearch('punk')

    // Both rows must be present before checking caption count; keep the
    // multi-assertion waitFor (findBy* is single-element) but use the
    // longer debounce-aware timeout for parallel-load slack.
    await waitFor(() => {
      expect(screen.getByText('punk')).toBeInTheDocument()
      expect(screen.getByText('post-punk')).toBeInTheDocument()
    }, DEBOUNCE_TIMEOUT)

    // Exactly one row has a caption — the one whose match came through the
    // alias table.
    const captions = screen.getAllByTestId('tag-autocomplete-matched-alias')
    expect(captions).toHaveLength(1)
    expect(captions[0]).toHaveTextContent(/matched\s+[“"]punk-rock[”"]/)
  })
})

// PSY-452: when an alias resolves to a tag that's ALREADY applied to the
// current entity, the add-tag dialog must surface an "already applied" row
// and suppress the Create CTA. Previously the search-result filter would
// silently drop the canonical row, leaving the dialog with zero results and
// inviting the user to create a duplicate tag under the alias string.
describe('EntityTagList add-tag dialog already-applied short-circuit', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    currentMockTags = mockEntityTags
    currentMockSearchTags = defaultMockSearchTags
    mockAuthUser = { user_tier: 'contributor' }
    mockAddMutationError = null
  })

  async function openDialogAndSearch(queryText: string) {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )
    await user.click(screen.getByRole('button', { name: 'Add tag' }))
    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeInTheDocument()
    })
    const input = screen.getByPlaceholderText('Search tags or type a new one...')
    await user.type(input, queryText)
    return user
  }

  it('shows "already applied" message and suppresses Create when alias resolves to an applied tag', async () => {
    // mockEntityTags already includes tag id 1 ("rock"). Pretend the user
    // typed "rock-music" and the backend returned the canonical "rock" row
    // via its alias — that row should be filtered out AND short-circuit the
    // Create CTA.
    currentMockSearchTags = {
      tags: [
        {
          id: 1,
          name: 'rock',
          slug: 'rock',
          category: 'genre',
          is_official: false,
          usage_count: 42,
          created_at: '',
          matched_via_alias: 'rock-music',
        },
      ],
    }

    await openDialogAndSearch('rock-music')

    expect(
      await screen.findByTestId('tag-autocomplete-already-applied', undefined, DEBOUNCE_TIMEOUT)
    ).toBeInTheDocument()

    const row = screen.getByTestId('tag-autocomplete-already-applied')
    expect(row).toHaveTextContent(/[“"]rock[”"] is already applied/)

    // PSY-442 alias caption still renders — the transparency story is
    // preserved for the already-applied edge case too.
    const caption = screen.getByTestId('tag-autocomplete-matched-alias')
    expect(caption).toHaveTextContent(/matched\s+[“"]rock-music[”"]/)

    // Create CTA must be suppressed.
    expect(
      screen.queryByRole('button', { name: /Create "rock-music"/ })
    ).not.toBeInTheDocument()
    expect(screen.queryByText('No matching tags found.')).not.toBeInTheDocument()
  })

  it('shows "already applied" even when the match is by canonical name (no alias)', async () => {
    // User typed the canonical name of an already-applied tag — backend
    // returns the row with no matched_via_alias, and the same filter removes
    // it. Still should short-circuit to "already applied" instead of Create.
    currentMockSearchTags = {
      tags: [
        {
          id: 2,
          name: 'indie',
          slug: 'indie',
          category: 'genre',
          is_official: false,
          usage_count: 8,
          created_at: '',
        },
      ],
    }

    await openDialogAndSearch('indie')

    expect(
      await screen.findByTestId('tag-autocomplete-already-applied', undefined, DEBOUNCE_TIMEOUT)
    ).toBeInTheDocument()

    expect(
      screen.getByTestId('tag-autocomplete-already-applied')
    ).toHaveTextContent(/[“"]indie[”"] is already applied/)

    // No alias caption when the match was by name.
    expect(
      screen.queryByTestId('tag-autocomplete-matched-alias')
    ).not.toBeInTheDocument()

    // Create CTA must be suppressed.
    expect(
      screen.queryByRole('button', { name: /Create "indie"/ })
    ).not.toBeInTheDocument()
  })

  it('still offers Create when the query truly matches nothing that exists', async () => {
    // Empty search result — no applied tag matches, so the original "No
    // matching tags found" + Create CTA flow still applies.
    currentMockSearchTags = { tags: [] }

    await openDialogAndSearch('brand-new-tag')

    expect(
      await screen.findByText('No matching tags found.', undefined, DEBOUNCE_TIMEOUT)
    ).toBeInTheDocument()

    expect(
      screen.queryByTestId('tag-autocomplete-already-applied')
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /Create "brand-new-tag"/ })
    ).toBeInTheDocument()
  })

  it('does not short-circuit Enter into a Create when an alias matches an applied tag', async () => {
    currentMockSearchTags = {
      tags: [
        {
          id: 1,
          name: 'rock',
          slug: 'rock',
          category: 'genre',
          is_official: false,
          usage_count: 42,
          created_at: '',
          matched_via_alias: 'rock-music',
        },
      ],
    }

    const user = await openDialogAndSearch('rock-music')

    expect(
      await screen.findByTestId('tag-autocomplete-already-applied', undefined, DEBOUNCE_TIMEOUT)
    ).toBeInTheDocument()

    await user.keyboard('{Enter}')

    // The add mutation must not be called — neither as a select nor as a
    // create — because the tag is already applied.
    expect(mockAddMutate).not.toHaveBeenCalled()
  })
})

// PSY-443 / PSY-483: new_user tier cannot create new tags server-side
// (backend returns 403 CodeTagCreationForbidden). Mirror that gate client-side.
//
// PSY-443 originally rendered a disabled Create button + Radix tooltip, but
// dogfood (ISSUE-006, April 2026) found the tooltip was effectively invisible
// — touch users never see hover, and a casual mouse user wouldn't hover a
// button that already looks dead. PSY-483 replaces the disabled button with
// inline explanatory prose that's always visible, and removes the
// silently-disabled affordance entirely.
describe('EntityTagList crew pill treatment (PSY-1883)', () => {
  const officialAccent = 'bg-primary/10'

  beforeEach(() => {
    vi.clearAllMocks()
    currentMockSearchTags = { tags: [] }
    currentMockTags = {
      tags: [
        { tag_id: 1, name: 'rock', slug: 'rock', category: 'genre', is_official: true, upvotes: 3, downvotes: 0, wilson_score: 0.56, user_vote: 0 },
        { tag_id: 9, name: 'Rubber Brother Records', slug: 'rubber-brother-records', category: 'crew', is_official: true, upvotes: 0, downvotes: 0, wilson_score: 0, user_vote: 0 },
      ],
    }
  })

  function pillFor(name: string) {
    return within(desktopRow())
      .getByRole('group', { name: `${name} tag details` })
  }

  it('keeps the crew treatment on an official crew tag', () => {
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    expect(pillFor('rock').className).toContain(officialAccent)

    const crewPill = pillFor('Rubber Brother Records').className
    expect(crewPill).not.toContain(officialAccent)
    // Asserting the absence alone would also pass for the neutral fallback,
    // which is the shape of the bug this guards.
    expect(crewPill).toContain('rounded-[2px]')
    expect(crewPill).toContain('bg-transparent')
  })

  it('still marks the crew tag as official beside its name', () => {
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    expect(
      within(pillFor('Rubber Brother Records')).getByRole('img', {
        name: 'Official tag',
      })
    ).toBeInTheDocument()
  })
})

describe('EntityTagList omitCrewTags', () => {
  const CREW = { tag_id: 9, name: 'Rubber Brother Records', slug: 'rubber-brother-records', category: 'crew', is_official: false, upvotes: 0, downvotes: 0, wilson_score: 0, user_vote: 0 }

  beforeEach(() => {
    vi.clearAllMocks()
    currentMockSearchTags = { tags: [] }
    mockAuthUser = { user_tier: 'contributor' }
    mockAddMutationError = null
    currentMockTags = { tags: [mockEntityTags.tags[0], CREW] }
  })

  it('draws the crew tag by default', () => {
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    expect(within(desktopRow()).getByText('Rubber Brother Records')).toBeInTheDocument()
  })

  it('drops the crew tag and keeps the descriptive ones when asked', () => {
    renderWithProviders(
      <EntityTagList entityType="show" entityId={1} isAuthenticated={false} omitCrewTags />
    )

    expect(
      within(desktopRow()).queryByText('Rubber Brother Records')
    ).not.toBeInTheDocument()
    expect(within(desktopRow()).getByText('rock')).toBeInTheDocument()
  })

  // The mobile row reads the same drawn set. A crew chip surviving behind the
  // `sm:hidden` breakpoint would print the booker twice on a phone only.
  it('drops the crew tag from the mobile row too', () => {
    renderWithProviders(
      <EntityTagList entityType="show" entityId={1} isAuthenticated={false} omitCrewTags />
    )

    expect(
      within(screen.getByTestId('entity-tag-list-mobile-row')).queryByText(
        'Rubber Brother Records'
      )
    ).not.toBeInTheDocument()
  })

  // A reader who cannot add sees no heading over an empty row.
  it('renders nothing to a logged-out viewer when every tag it holds is a crew tag', () => {
    currentMockTags = { tags: [CREW] }
    const { container } = renderWithProviders(
      <EntityTagList entityType="show" entityId={1} isAuthenticated={false} omitCrewTags />
    )

    expect(container).toBeEmptyDOMElement()
  })

  // This component is the only add-tag affordance on the show page, so a show
  // whose only tags are crew tags would otherwise become untaggable.
  it('keeps the add affordance for a logged-in viewer when every tag it holds is a crew tag', () => {
    currentMockTags = { tags: [CREW] }
    renderWithProviders(
      <EntityTagList entityType="show" entityId={1} isAuthenticated omitCrewTags />
    )

    expect(screen.getByRole('button', { name: 'Add tag' })).toBeInTheDocument()
    expect(
      within(desktopRow()).queryByText('Rubber Brother Records')
    ).not.toBeInTheDocument()
  })

  // The PSY-654 rule is unchanged for an entity that genuinely has no tags:
  // nothing renders, for anyone.
  it('renders nothing for a logged-in viewer on a tagless entity', () => {
    currentMockTags = { tags: [] }
    const { container } = renderWithProviders(
      <EntityTagList entityType="show" entityId={1} isAuthenticated omitCrewTags />
    )

    expect(container).toBeEmptyDOMElement()
  })

  // The drawn set feeds the 5-deep desktop cap, so omitting a crew must let one
  // more descriptive tag inside it rather than spending a slot on a tag the row
  // does not draw.
  it('frees a capped slot for a descriptive tag when it drops a crew', () => {
    const genres = Array.from({ length: 6 }, (_, i) => ({
      tag_id: 100 + i,
      name: `genre-${i}`,
      slug: `genre-${i}`,
      category: 'genre',
      is_official: false,
      upvotes: 0,
      downvotes: 0,
      wilson_score: 0.9 - i * 0.1,
      user_vote: 0,
    }))
    currentMockTags = { tags: [{ ...CREW, wilson_score: 0.95 }, ...genres] }
    renderWithProviders(
      <EntityTagList entityType="show" entityId={1} isAuthenticated={false} omitCrewTags />
    )

    const row = within(desktopRow())
    for (const genre of genres.slice(0, 5)) {
      expect(row.getByText(genre.name)).toBeInTheDocument()
    }
    expect(row.queryByText('genre-5')).not.toBeInTheDocument()
    expect(row.queryByText('Rubber Brother Records')).not.toBeInTheDocument()
  })

  // The add flow still has to know the crew tag is applied, or searching for
  // it offers to apply it a second time.
  it('still reports an omitted crew tag as already applied', async () => {
    currentMockSearchTags = {
      tags: [
        {
          id: CREW.tag_id,
          name: CREW.name,
          slug: CREW.slug,
          category: 'crew',
          is_official: false,
          usage_count: 4,
          created_at: '',
        },
      ],
    }
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="show" entityId={1} isAuthenticated omitCrewTags />
    )
    await user.click(screen.getByRole('button', { name: 'Add tag' }))
    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeInTheDocument()
    })
    await user.type(
      screen.getByPlaceholderText('Search tags or type a new one...'),
      'Rubber Brother'
    )

    expect(
      await screen.findByTestId('tag-autocomplete-already-applied', undefined, DEBOUNCE_TIMEOUT)
    ).toBeInTheDocument()
  })
})

describe('EntityTagList add-tag dialog crew category (PSY-1883)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    currentMockTags = mockEntityTags
    currentMockSearchTags = { tags: [] }
    mockAuthUser = { user_tier: 'contributor' }
  })

  it('offers no Crew filter chip: minting crew is admin-only', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )
    await user.click(screen.getByRole('button', { name: 'Add tag' }))
    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeInTheDocument()
    })

    const dialog = screen.getByRole('dialog')
    for (const label of ['Genre', 'Locale', 'Other']) {
      expect(within(dialog).getByRole('button', { name: label })).toBeInTheDocument()
    }
    expect(
      within(dialog).queryByRole('button', { name: 'Crew' })
    ).not.toBeInTheDocument()
  })

  it('offers the same categories in the create select as the filter row renders', async () => {
    // The dialog copies the chosen filter chip into the category it would
    // mint. A chip with no matching option leaves the select showing one
    // value while the form submits another.
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )
    await user.click(screen.getByRole('button', { name: 'Add tag' }))
    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeInTheDocument()
    })
    const input = screen.getByPlaceholderText('Search tags or type a new one...')
    await user.type(input, 'brand-new-tag')
    expect(
      await screen.findByText('No matching tags found.', undefined, DEBOUNCE_TIMEOUT)
    ).toBeInTheDocument()

    const dialog = screen.getByRole('dialog')
    // Both label lists are read out of the DOM, so this compares the two
    // controls to each other. "All" is the filter row's clear affordance and
    // has no counterpart in a create select.
    const chipLabels = within(within(dialog).getByTestId('add-tag-category-filter'))
      .getAllByRole('button')
      .map(b => b.textContent)
      .filter(label => label !== 'All')
    const optionLabels = within(dialog)
      .getAllByRole('option')
      .map(o => o.textContent)
    expect(optionLabels).toEqual(chipLabels)
    expect(optionLabels).not.toContain('Crew')
    expect(optionLabels).toHaveLength(DESCRIPTIVE_TAG_CATEGORIES.length)
  })
})

describe('EntityTagList add-tag dialog crew search result (PSY-1883)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    // EntityTagList hides itself (and its Add affordance) on a tagless
    // entity, so the dialog needs an existing tag to be reachable at all.
    currentMockTags = mockEntityTags
    mockAuthUser = { user_tier: 'contributor' }
    currentMockSearchTags = {
      tags: [
        { id: 9, name: 'Rubber Brother Records', slug: 'rubber-brother-records', category: 'crew', is_official: true, usage_count: 31, created_at: '' },
      ],
    }
  })

  async function searchDialog(queryText: string) {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )
    await user.click(screen.getByRole('button', { name: 'Add tag' }))
    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeInTheDocument()
    })
    await user.type(
      screen.getByPlaceholderText('Search tags or type a new one...'),
      queryText
    )
    return user
  }

  it('offers a crew tag from the unfiltered results even with no crew chip', async () => {
    // Dropping the Crew filter chip must not cost a contributor the ability
    // to apply a crew tag someone else minted.
    const user = await searchDialog('Rubber')

    const result = await screen.findByRole(
      'button',
      { name: /Rubber Brother Records/ },
      DEBOUNCE_TIMEOUT
    )
    await user.click(result)
    expect(mockAddMutate).toHaveBeenCalledWith(
      expect.objectContaining({ tag_id: 9 }),
      expect.anything()
    )
  })

  it('labels the crew result the same way every other surface does', async () => {
    await searchDialog('Rubber')

    const result = await screen.findByRole(
      'button',
      { name: /Rubber Brother Records/ },
      DEBOUNCE_TIMEOUT
    )
    // The category badge prints through getCategoryLabel, so it reads "Crew"
    // rather than the raw column value.
    expect(within(result).getByText('Crew')).toBeInTheDocument()
  })
})

describe('EntityTagList add-tag dialog create-tag tier gating', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    currentMockTags = mockEntityTags
    currentMockSearchTags = { tags: [] }
  })

  async function openDialogAndSearch(queryText: string) {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )
    await user.click(screen.getByRole('button', { name: 'Add tag' }))
    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeInTheDocument()
    })
    const input = screen.getByPlaceholderText('Search tags or type a new one...')
    await user.type(input, queryText)
    return user
  }

  it('hides the Create button for new_user tier and shows an always-visible tier-gate explanation linking to /help/tiers', async () => {
    mockAuthUser = { user_tier: 'new_user' }
    await openDialogAndSearch('brand-new-tag')

    expect(
      await screen.findByText('No matching tags found.', undefined, DEBOUNCE_TIMEOUT)
    ).toBeInTheDocument()

    // No Create affordance at all — neither enabled nor disabled. The old
    // PSY-443 disabled-button + tooltip wrapper are both gone.
    expect(
      screen.queryByRole('button', { name: /Create "brand-new-tag"/ })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByTestId('tag-create-disabled')
    ).not.toBeInTheDocument()
    expect(
      screen.queryByTestId('tag-create-disabled-wrapper')
    ).not.toBeInTheDocument()
    expect(
      screen.queryByTestId('tag-create-disabled-tooltip')
    ).not.toBeInTheDocument()

    // Inline prose surfaces the tier gate without requiring hover/touch.
    const tierGate = screen.getByTestId('tag-create-tier-gate')
    expect(tierGate).toBeInTheDocument()
    expect(tierGate).toHaveTextContent(/Contributor tier/i)

    const learnMore = tierGate.querySelector('a')
    expect(learnMore).not.toBeNull()
    expect(learnMore).toHaveAttribute('href', '/help/tiers')

    expect(mockAddMutate).not.toHaveBeenCalled()
  })

  it('does not trigger a create via Enter for new_user tier', async () => {
    mockAuthUser = { user_tier: 'new_user' }
    const user = await openDialogAndSearch('brand-new-tag')

    expect(
      await screen.findByText('No matching tags found.', undefined, DEBOUNCE_TIMEOUT)
    ).toBeInTheDocument()

    await user.keyboard('{Enter}')
    expect(mockAddMutate).not.toHaveBeenCalled()
  })

  it('renders an enabled Create button for contributor tier and no tier-gate prose', async () => {
    mockAuthUser = { user_tier: 'contributor' }
    await openDialogAndSearch('brand-new-tag')

    expect(
      await screen.findByText('No matching tags found.', undefined, DEBOUNCE_TIMEOUT)
    ).toBeInTheDocument()

    const createButton = screen.getByRole('button', {
      name: /Create "brand-new-tag"/,
    })
    expect(createButton).not.toBeDisabled()
    expect(
      screen.queryByTestId('tag-create-tier-gate')
    ).not.toBeInTheDocument()
  })

  it('renders an enabled Create button for trusted_contributor tier', async () => {
    mockAuthUser = { user_tier: 'trusted_contributor' }
    await openDialogAndSearch('brand-new-tag')

    expect(
      await screen.findByText('No matching tags found.', undefined, DEBOUNCE_TIMEOUT)
    ).toBeInTheDocument()

    const createButton = screen.getByRole('button', {
      name: /Create "brand-new-tag"/,
    })
    expect(createButton).not.toBeDisabled()
    expect(
      screen.queryByTestId('tag-create-tier-gate')
    ).not.toBeInTheDocument()
  })

  // PSY-584: admins bypass the tier check even when their user_tier is
  // 'new_user' (matches the backend short-circuit in createTagInline).
  // Without this short-circuit, an admin who hasn't earned Contributor tier
  // through normal contributions would see the "New tags require Contributor
  // tier" gate and never reach the Create button.
  it('renders an enabled Create button for admin even with new_user tier', async () => {
    mockAuthUser = { user_tier: 'new_user', is_admin: true }
    await openDialogAndSearch('brand-new-tag')

    expect(
      await screen.findByText('No matching tags found.', undefined, DEBOUNCE_TIMEOUT)
    ).toBeInTheDocument()

    const createButton = screen.getByRole('button', {
      name: /Create "brand-new-tag"/,
    })
    expect(createButton).not.toBeDisabled()
    expect(
      screen.queryByTestId('tag-create-tier-gate')
    ).not.toBeInTheDocument()
  })

  it('appends a "Learn more" link to the 403 error message as defense-in-depth', async () => {
    // Even if the gate is somehow bypassed and the backend returns the 403,
    // the inline error should still link to the tier docs.
    mockAuthUser = { user_tier: 'new_user' }
    mockAddMutationError = new Error(
      'New users can only apply existing tags. Reach Contributor tier to create new tags.'
    )

    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )
    await user.click(screen.getByRole('button', { name: 'Add tag' }))

    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeInTheDocument()
    })

    const errorText = screen.getByText(
      /New users can only apply existing tags/i
    )
    expect(errorText).toBeInTheDocument()

    const learnMore = errorText.querySelector('a')
    expect(learnMore).not.toBeNull()
    expect(learnMore).toHaveAttribute('href', '/help/tiers')
  })
})

// PSY-441: tag pill hover card exposes creator attribution (username + when
// the tag was applied) and vote counts. The card is backed by Radix
// HoverCard; this suite drives it through the controlled click/keyboard
// toggle that composes on top of hover — pointer hover is well-covered by
// Radix's own tests, so we focus on the pieces we added (attribution body
// rendering, graceful skipping when backend data is missing, vote/link
// regressions).
describe('EntityTagList tag pill attribution hover card', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    currentMockTags = {
      tags: [
        {
          tag_id: 10,
          name: 'post-punk',
          slug: 'post-punk',
          category: 'genre',
          is_official: false,
          upvotes: 3,
          downvotes: 1,
          wilson_score: 0.34,
          user_vote: 0,
          added_by_username: 'testuser2',
        },
        {
          tag_id: 11,
          name: 'noise',
          slug: 'noise',
          category: 'genre',
          is_official: false,
          upvotes: 0,
          downvotes: 0,
          wilson_score: 0,
          user_vote: 0,
          // added_by_username deliberately omitted to exercise the skip path
        },
      ],
    }
    currentMockSearchTags = defaultMockSearchTags
    mockAuthUser = { user_tier: 'contributor' }
    mockAddMutationError = null
  })

  it('opens the attribution card on click and shows username, vote counts, and tag link', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    // Scope to the desktop row: the mobile row renders the same pills, but
    // only one trigger needs to be exercised to validate the HoverCard.
    const row = desktopRow()
    const trigger = within(row).getByRole('group', { name: /post-punk tag details/i })
    await user.click(trigger)

    const card = await screen.findByTestId('tag-attribution-card-10')
    expect(card).toBeInTheDocument()

    // Username link points to the user profile slug. The card is portalled
    // outside the row so we query at screen scope.
    const userLink = within(card).getByRole('link', { name: /@testuser2/ })
    expect(userLink).toHaveAttribute('href', '/users/testuser2')

    // The attribution line uses a stable testid so other features can target
    // it without coupling to copy.
    const attribution = within(card).getByTestId('tag-pill-attribution')
    expect(attribution).toHaveTextContent(/Added by/i)

    // Vote counts render with the correct singular/plural agreement.
    expect(card).toHaveTextContent(/3\s+upvotes/)
    // Use a negative lookahead instead of \b — jest-dom normalises whitespace
    // so a trailing "downvote" (singular) is immediately followed by the next
    // block's "View tag details", not a word boundary.
    expect(card).toHaveTextContent(/1\s+downvote(?!s)/)

    // The "View tag details" action links to the canonical tag detail page.
    const detailLink = within(card).getByRole('link', { name: /view tag details/i })
    expect(detailLink).toHaveAttribute('href', '/tags/post-punk')
  })

  it('opens the attribution card via keyboard (Enter on the focused pill wrapper)', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    const trigger = within(desktopRow()).getByRole('group', { name: /post-punk tag details/i })
    trigger.focus()
    expect(trigger).toHaveFocus()

    await user.keyboard('{Enter}')

    const card = await screen.findByTestId('tag-attribution-card-10')
    expect(card).toBeInTheDocument()
    expect(card).toHaveTextContent('@testuser2')
  })

  // PSY-479: when the backend returns a null/missing username (older seed
  // rows, accounts with no username), render a "Source: system seed" line
  // instead of suppressing attribution entirely. This keeps users informed
  // that *something* applied the tag, even if the responsible account has
  // no public handle.
  it('renders "Source: system seed" when added_by_username is missing', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    // Open the hover card for the "noise" tag (no added_by_username).
    const trigger = within(desktopRow()).getByRole('group', { name: /noise tag details/i })
    await user.click(trigger)

    const card = await screen.findByTestId('tag-attribution-card-11')
    expect(card).toBeInTheDocument()

    // The attribution testid is always present so other components can rely
    // on it to assert provenance, regardless of which copy variant rendered.
    const attribution = within(card).getByTestId('tag-pill-attribution')
    expect(attribution).toHaveTextContent(/Source: system seed/i)

    // No "Added by" copy AND no anonymous/undefined leak — the seed copy is
    // the only attribution variant for this case.
    expect(card).not.toHaveTextContent(/Added by/i)
    expect(card).not.toHaveTextContent(/undefined/i)

    // Vote counts + detail link still render — graceful degradation, not a
    // blank card.
    expect(card).toHaveTextContent(/0\s+upvotes/)
    expect(card).toHaveTextContent(/0\s+downvotes/)
    const detailLink = within(card).getByRole('link', { name: /view tag details/i })
    expect(detailLink).toHaveAttribute('href', '/tags/noise')
  })

  // PSY-479: explicitly verify added_by_username: null also renders the seed
  // fallback (covers the JSON null case we now ship from the backend, which
  // is distinct from "field missing"). Without this, a regression to
  // suppressing the line on null could silently slip through.
  it('renders "Source: system seed" when added_by_username is explicitly null', async () => {
    currentMockTags = {
      tags: [
        {
          tag_id: 50,
          name: 'seeded-tag',
          slug: 'seeded-tag',
          category: 'genre',
          is_official: false,
          upvotes: 0,
          downvotes: 0,
          wilson_score: 0,
          user_vote: 0,
          // Explicit null — mirrors the backend response where the user has
          // no username but the entity_tag attribution is otherwise intact.
          added_by_username: null,
          added_by_user_id: 99,
          added_at: new Date().toISOString(),
        },
      ],
    }

    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    await user.click(
      within(desktopRow()).getByRole('group', { name: /seeded-tag tag details/i })
    )

    const card = await screen.findByTestId('tag-attribution-card-50')
    const attribution = within(card).getByTestId('tag-pill-attribution')
    expect(attribution).toHaveTextContent(/Source: system seed/i)
    expect(card).not.toHaveTextContent(/Added by/i)
  })

  it('renders relative time alongside the username when added_at is present', async () => {
    const recent = new Date(Date.now() - 5 * 60 * 1000).toISOString()
    currentMockTags = {
      tags: [
        {
          tag_id: 20,
          name: 'shoegaze',
          slug: 'shoegaze',
          category: 'genre',
          is_official: false,
          upvotes: 1,
          downvotes: 0,
          wilson_score: 0.2,
          user_vote: 0,
          added_by_username: 'testuser3',
          added_at: recent,
        },
      ],
    }

    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    await user.click(
      within(desktopRow()).getByRole('group', { name: /shoegaze tag details/i })
    )

    const card = await screen.findByTestId('tag-attribution-card-20')
    // formatRelativeTime output for a timestamp ~5 minutes ago.
    expect(card).toHaveTextContent(/minutes? ago/i)
  })

  it('does not regress the inner tag link or vote buttons when the pill is clicked', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )

    const row = desktopRow()
    // The inline tag-name link still points to the canonical detail page.
    const tagLink = within(row).getByRole('link', { name: 'post-punk' })
    expect(tagLink).toHaveAttribute('href', '/tags/post-punk')

    // Vote buttons are still present and independently clickable (the hover
    // card wrapper guards against its own toggle when a button is clicked,
    // so the vote mutation still fires).
    const upvoteButton = within(row).getByRole('button', { name: /upvote post-punk/i })
    await user.click(upvoteButton)
    // We don't assert on mutate args here — useVoteOnTag is a mocked noop;
    // the guarantee is that clicking the vote button does not throw, does
    // not navigate, and doesn't blow up on the stopPropagation handler.
    expect(upvoteButton).toBeInTheDocument()
  })
})

// PSY-460: narrow viewports collapse the tag row to MOBILE_VISIBLE_COUNT
// pills + a "Show all tags" chip that opens a bottom-sliding Sheet. The
// sheet re-renders the full tag list and exposes the add-tag flow in its
// header. Desktop behavior (top-5 cap + inline "Show N more") is covered
// above and remains unchanged.
describe('EntityTagList mobile collapsible Sheet', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    currentMockTags = mockManyTags // 7 tags, above the mobile cap of 3
    currentMockSearchTags = defaultMockSearchTags
    mockAuthUser = { user_tier: 'contributor' }
    mockAddMutationError = null
  })

  it('renders only the first 3 pills in the mobile row when more than 3 tags exist', () => {
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    const mobileRow = screen.getByTestId('entity-tag-list-mobile-row')
    const tagLinks = within(mobileRow).getAllByRole('link')
    expect(tagLinks).toHaveLength(3)
    // Wilson-score order is preserved: punk(0.62), post-punk(0.60), rock(0.56).
    expect(tagLinks[0]).toHaveTextContent('punk')
    expect(tagLinks[1]).toHaveTextContent('post-punk')
    expect(tagLinks[2]).toHaveTextContent('rock')
  })

  it('shows a "Show all tags" chip in the mobile row with the hidden count', () => {
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    const trigger = screen.getByTestId('entity-tag-list-mobile-show-all')
    // 7 total - 3 visible = 4 in the drawer.
    expect(trigger).toHaveTextContent(/4 more/)
  })

  it('omits the "Show all" chip when 3 or fewer tags exist', () => {
    currentMockTags = mockEntityTags // 2 tags
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    expect(
      screen.queryByTestId('entity-tag-list-mobile-show-all')
    ).not.toBeInTheDocument()
  })

  it('opens the Sheet with every tag and the "Add" action in its header', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )

    await user.click(screen.getByTestId('entity-tag-list-mobile-show-all'))

    const sheet = await screen.findByTestId('entity-tag-list-mobile-sheet')
    expect(sheet).toBeInTheDocument()
    // Title surfaces the total count up-front so users know the drawer
    // contains more than the mobile row exposed.
    expect(sheet).toHaveTextContent(/All tags \(7\)/)

    // All 7 tag pills are reachable inside the sheet.
    const tagLinks = within(sheet).getAllByRole('link')
    expect(tagLinks).toHaveLength(7)

    // The Add-tag action is present in the sheet header — required so mobile
    // users can still add tags without closing the drawer first.
    const sheetAdd = within(sheet).getByTestId('entity-tag-list-sheet-add')
    expect(sheetAdd).toBeInTheDocument()
  })

  it('renders the vote buttons inside the Sheet when authenticated', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )

    await user.click(screen.getByTestId('entity-tag-list-mobile-show-all'))

    const sheet = await screen.findByTestId('entity-tag-list-mobile-sheet')
    // Each of the 7 pills has upvote + downvote buttons, for a total of 14.
    const upvotes = within(sheet).getAllByRole('button', { name: /upvote /i })
    const downvotes = within(sheet).getAllByRole('button', { name: /downvote /i })
    expect(upvotes).toHaveLength(7)
    expect(downvotes).toHaveLength(7)
  })

  it('opens the Add-tag dialog when the sheet-header Add action is clicked', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )

    await user.click(screen.getByTestId('entity-tag-list-mobile-show-all'))
    const sheet = await screen.findByTestId('entity-tag-list-mobile-sheet')
    await user.click(within(sheet).getByTestId('entity-tag-list-sheet-add'))

    // The Add Tag dialog opens (closing the Sheet first so Radix portals
    // do not stack). We match on the dialog title because other tests
    // already cover the full dialog a11y surface.
    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeInTheDocument()
    })
    expect(screen.getByText('Add Tag')).toBeInTheDocument()
  })

  it('preserves the official indicator inside the Sheet', async () => {
    const user = userEvent.setup()
    // Mix one official tag into the ordered list so the indicator assertion
    // is meaningful (mockManyTags has all is_official=false by default).
    currentMockTags = {
      tags: [
        ...mockManyTags.tags,
        {
          tag_id: 100,
          name: 'official-tag',
          slug: 'official-tag',
          category: 'genre',
          is_official: true,
          upvotes: 10,
          downvotes: 0,
          wilson_score: 0.91,
          user_vote: 0,
        },
      ],
    }

    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    await user.click(screen.getByTestId('entity-tag-list-mobile-show-all'))
    const sheet = await screen.findByTestId('entity-tag-list-mobile-sheet')

    const officialMarkers = within(sheet).getAllByRole('img', { name: 'Official tag' })
    expect(officialMarkers).toHaveLength(1)
    expect(within(sheet).getByRole('link', { name: 'official-tag' })).toHaveAttribute(
      'title',
      'official-tag (Official)'
    )
  })

  it('opens the attribution hover card inside the Sheet (Radix portal compatibility)', async () => {
    // Keep one tag with full attribution data so the hover card body has
    // something to render.
    currentMockTags = {
      tags: [
        {
          tag_id: 30,
          name: 'post-punk',
          slug: 'post-punk',
          category: 'genre',
          is_official: false,
          upvotes: 3,
          downvotes: 1,
          wilson_score: 0.34,
          user_vote: 0,
          added_by_username: 'testuser',
        },
        // Pad with 3 more tags so the "Show all" chip still renders.
        { tag_id: 31, name: 'a', slug: 'a', category: 'genre', is_official: false, upvotes: 0, downvotes: 0, wilson_score: 0.1, user_vote: 0 },
        { tag_id: 32, name: 'b', slug: 'b', category: 'genre', is_official: false, upvotes: 0, downvotes: 0, wilson_score: 0.1, user_vote: 0 },
        { tag_id: 33, name: 'c', slug: 'c', category: 'genre', is_official: false, upvotes: 0, downvotes: 0, wilson_score: 0.1, user_vote: 0 },
      ],
    }

    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated={false} />
    )

    await user.click(screen.getByTestId('entity-tag-list-mobile-show-all'))
    const sheet = await screen.findByTestId('entity-tag-list-mobile-sheet')

    // Click the pill inside the sheet — Radix HoverCardContent portals to
    // document.body, not into the sheet container, so we query the card at
    // screen scope. If Radix portals fought with the Sheet's own portal we'd
    // either not find the card or get an overlap conflict; either shows up
    // here as a failure.
    await user.click(
      within(sheet).getByRole('group', { name: /post-punk tag details/i })
    )

    const card = await screen.findByTestId('tag-attribution-card-30')
    expect(card).toBeInTheDocument()
    expect(card).toHaveTextContent('@testuser')
  })
})

// PSY-654: hide-when-empty supersedes the PSY-481 muted empty-state.
// The audit found the always-on TAGS heading + empty CTA was the highest-
// volume empty-state surface — visible on every untagged entity across 5
// pages. Policy is now: render nothing when tags.length === 0; the
// per-page bracket linkbox owns the [Add tag] affordance.
describe('EntityTagList canAddTags', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    currentMockTags = mockManyTags
    currentMockSearchTags = defaultMockSearchTags
    mockAuthUser = { user_tier: 'contributor' }
    mockAddMutationError = null
  })

  it('withholds every add control when false and keeps the tags and votes', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="collection" entityId={1} isAuthenticated canAddTags={false} />
    )

    expect(screen.queryByRole('button', { name: 'Add tag' })).not.toBeInTheDocument()
    expect(within(desktopRow()).getAllByRole('button', { name: /upvote /i })).toHaveLength(5)

    await user.click(screen.getByTestId('entity-tag-list-mobile-show-all'))
    const sheet = await screen.findByTestId('entity-tag-list-mobile-sheet')
    expect(within(sheet).queryByTestId('entity-tag-list-sheet-add')).not.toBeInTheDocument()
    expect(within(sheet).getAllByRole('button', { name: /upvote /i })).toHaveLength(7)
  })

  it('does not offer a signed-out viewer the add control when true', () => {
    renderWithProviders(
      <EntityTagList entityType="collection" entityId={1} isAuthenticated={false} canAddTags />
    )

    expect(screen.queryByRole('button', { name: 'Add tag' })).not.toBeInTheDocument()
  })

  it.each([
    { name: 'has no tags', tags: [] as MockEntityTag[] },
    {
      name: 'draws none of its tags',
      tags: [{ ...mockEntityTags.tags[0], category: 'crew' }],
    },
  ])('leaves no empty Tags block when false and the entity $name', ({ tags }) => {
    currentMockTags = { tags }
    const { container } = renderWithProviders(
      <EntityTagList entityType="collection" entityId={1} isAuthenticated canAddTags={false} omitCrewTags />
    )

    expect(container).toBeEmptyDOMElement()
  })
})

describe('EntityTagList zero-tag hide-when-empty (PSY-654)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    currentMockTags = { tags: [] }
    currentMockSearchTags = defaultMockSearchTags
    mockAuthUser = { user_tier: 'contributor' }
    mockAddMutationError = null
  })

  it('renders nothing for logged-out users on a zero-tag entity', () => {
    const { container } = renderWithProviders(
      <EntityTagList entityType="venue" entityId={1} isAuthenticated={false} />
    )

    expect(container).toBeEmptyDOMElement()
    expect(
      screen.queryByRole('heading', { level: 3, name: /tags/i })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByTestId('entity-tag-list-empty')
    ).not.toBeInTheDocument()
  })

  it('renders nothing for logged-in users on a zero-tag entity', () => {
    const { container } = renderWithProviders(
      <EntityTagList entityType="venue" entityId={1} isAuthenticated />
    )

    // The per-page bracket linkbox owns the [Add tag] affordance —
    // EntityTagList no longer renders its own empty-state CTA.
    expect(container).toBeEmptyDOMElement()
    expect(
      screen.queryByTestId('entity-tag-list-empty-add-cta')
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /add the first tag/i })
    ).not.toBeInTheDocument()
  })

  it('renders the section when at least one tag exists', () => {
    currentMockTags = mockEntityTags // 2 tags
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )

    expect(
      screen.getByRole('heading', { level: 3, name: /tags/i })
    ).toBeInTheDocument()
    expect(
      screen.queryByTestId('entity-tag-list-empty')
    ).not.toBeInTheDocument()
  })
})

// PSY-498: tag pills on coarse-pointer (touch) devices used to single-tap
// navigate straight to /tags/<slug>, skipping the attribution hover card
// entirely — so mobile users never saw per-application attribution that
// PSY-479 surfaced. The two-tap pattern (Twitter/X-style) keeps desktop
// hover+click untouched while adding: tap 1 → open card, tap 2 → navigate.
describe('EntityTagList tag pill two-tap on touch devices (PSY-498)', () => {
  // Helper: flip `window.matchMedia('(pointer: coarse)')` so the hook's
  // first-render + subsequent reads report a touch device. Other queries
  // (e.g. `prefers-reduced-motion`) keep matching `false`, matching the
  // default setup.ts behavior.
  function setCoarsePointer(isCoarse: boolean) {
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches: query === '(pointer: coarse)' ? isCoarse : false,
        media: query,
        onchange: null,
        addListener: vi.fn(),
        removeListener: vi.fn(),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn(),
      })),
    })
  }

  beforeEach(() => {
    vi.clearAllMocks()
    currentMockTags = {
      tags: [
        {
          tag_id: 77,
          name: 'shoegaze',
          slug: 'shoegaze',
          category: 'genre',
          is_official: false,
          upvotes: 2,
          downvotes: 0,
          wilson_score: 0.3,
          user_vote: 0,
          added_by_username: 'testuser',
          added_at: new Date(Date.now() - 5 * 60 * 1000).toISOString(),
        },
      ],
    }
    currentMockSearchTags = defaultMockSearchTags
    mockAuthUser = { user_tier: 'contributor' }
    mockAddMutationError = null
    // Reset to the default (non-touch) matchMedia behavior unless a test
    // opts into coarse pointer. The global `afterEach` in test/setup.ts
    // already restores matchMedia when the test file exits; this keeps
    // each individual case hermetic.
    setCoarsePointer(false)
  })

  it('opens the card on the first tap and navigates only on the second tap', async () => {
    setCoarsePointer(true)
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )

    const row = desktopRow()
    const tagLink = within(row).getByRole('link', { name: 'shoegaze' })

    // The wrapper's click handler runs during the bubbling phase BEFORE the
    // event reaches document.body, so a document-level listener observes the
    // final `defaultPrevented` state post-wrapper-handling. An anchor-local
    // listener would see the state BEFORE the wrapper runs (target-phase →
    // bubble up to wrapper → bubble up to document), which is why we attach
    // here instead of on the link itself.
    const observations: boolean[] = []
    const docListener = (e: Event) => {
      if (e.target instanceof HTMLElement && e.target.closest('a[href^="/tags/"]')) {
        observations.push(e.defaultPrevented)
      }
    }
    document.addEventListener('click', docListener)

    try {
      // Card is not open yet.
      expect(
        screen.queryByTestId('tag-attribution-card-77')
      ).not.toBeInTheDocument()

      // Tap 1: opens the card, link navigation is suppressed.
      await user.click(tagLink)
      await waitFor(() => {
        expect(
          screen.getByTestId('tag-attribution-card-77')
        ).toBeInTheDocument()
      })
      expect(observations[0]).toBe(true)

      // Tap 2: card is already open + flagged tap-opened; let the link run.
      await user.click(tagLink)
      expect(observations[1]).toBe(false)
      expect(observations).toHaveLength(2)
    } finally {
      document.removeEventListener('click', docListener)
    }
  })

  it('keeps desktop click-through untouched (pointer: fine → single click navigates)', async () => {
    setCoarsePointer(false)
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )

    const tagLink = within(desktopRow()).getByRole('link', { name: 'shoegaze' })

    let defaultPrevented: boolean | null = null
    const docListener = (e: Event) => {
      if (e.target instanceof HTMLElement && e.target.closest('a[href^="/tags/"]')) {
        defaultPrevented = e.defaultPrevented
      }
    }
    document.addEventListener('click', docListener)

    try {
      await user.click(tagLink)
      // On a fine-pointer device a single click must navigate — the wrapper
      // MUST NOT call preventDefault. If this ever flips back to true, the
      // desktop path has regressed.
      expect(defaultPrevented).toBe(false)
    } finally {
      document.removeEventListener('click', docListener)
    }
  })

  it('moves the vote buttons from next-to-pill into the attribution card on touch devices', async () => {
    setCoarsePointer(true)
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )

    // The inline (next-to-pill) vote buttons are hidden on touch — the card
    // is the single vote affordance. The pill wrapper only exposes the tag
    // name link.
    const row = desktopRow()
    expect(
      within(row).queryByRole('button', { name: /upvote shoegaze/i })
    ).not.toBeInTheDocument()
    expect(
      within(row).queryByRole('button', { name: /downvote shoegaze/i })
    ).not.toBeInTheDocument()

    // Open the card via the first tap and confirm the vote actions + View
    // link land inside it.
    await user.click(within(row).getByRole('group', { name: /shoegaze tag details/i }))

    const card = await screen.findByTestId('tag-attribution-card-77')
    const voteActions = within(card).getByTestId('tag-pill-card-vote-actions-77')
    expect(voteActions).toBeInTheDocument()
    expect(
      within(voteActions).getByRole('button', { name: /upvote shoegaze/i })
    ).toBeInTheDocument()
    expect(
      within(voteActions).getByRole('button', { name: /downvote shoegaze/i })
    ).toBeInTheDocument()

    // Attribution + "View tag details" link remain alongside the vote
    // actions so mobile users get the full surface in one card.
    expect(within(card).getByTestId('tag-pill-attribution')).toHaveTextContent(
      /Added by/i
    )
    expect(
      within(card).getByRole('link', { name: /view tag details/i })
    ).toHaveAttribute('href', '/tags/shoegaze')
  })

  it('keeps vote buttons inline (next to the pill) and out of the card on desktop', async () => {
    setCoarsePointer(false)
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )

    const row = desktopRow()
    // Inline vote buttons render for an authenticated fine-pointer user.
    expect(
      within(row).getByRole('button', { name: /upvote shoegaze/i })
    ).toBeInTheDocument()

    // The card still opens (via the wrapper click on empty pill space),
    // but it must NOT duplicate the vote actions — that renders the bigger,
    // touch-optimized pair only on coarse pointers.
    await user.click(within(row).getByRole('group', { name: /shoegaze tag details/i }))
    const card = await screen.findByTestId('tag-attribution-card-77')
    expect(
      within(card).queryByTestId('tag-pill-card-vote-actions-77')
    ).not.toBeInTheDocument()
  })

  it('resets the two-tap flag when the card closes (dismiss → fresh two-tap cycle)', async () => {
    setCoarsePointer(true)
    const user = userEvent.setup()
    renderWithProviders(
      <EntityTagList entityType="artist" entityId={1} isAuthenticated />
    )

    const row = desktopRow()
    const tagLink = within(row).getByRole('link', { name: 'shoegaze' })

    const defaultPreventedObservations: boolean[] = []
    const docListener = (e: Event) => {
      if (e.target instanceof HTMLElement && e.target.closest('a[href^="/tags/"]')) {
        defaultPreventedObservations.push(e.defaultPrevented)
      }
    }
    document.addEventListener('click', docListener)

    try {
      // Tap 1: open the card.
      await user.click(tagLink)
      await waitFor(() => {
        expect(
          screen.getByTestId('tag-attribution-card-77')
        ).toBeInTheDocument()
      })

      // Dismiss the card by clicking outside. Radix's HoverCard listens for
      // pointer-down outside the trigger + content and fires
      // onOpenChange(false) — our handleOpenChange clears the tap-opened
      // ref in that branch. We use a click on document.body because Escape
      // on jsdom + Radix HoverCard is inconsistent across environments;
      // outside-click is the more reliable dismiss trigger.
      await user.click(document.body)
      await waitFor(() => {
        expect(
          screen.queryByTestId('tag-attribution-card-77')
        ).not.toBeInTheDocument()
      })

      // Tap 3 (counts as a fresh "tap 1"): should re-open the card — NOT
      // navigate. If the flag wasn't reset, the stale `open=false` +
      // `tapOpenedRef=true` combo could let navigation through on the next
      // tap of the new cycle.
      await user.click(tagLink)
      await waitFor(() => {
        expect(
          screen.getByTestId('tag-attribution-card-77')
        ).toBeInTheDocument()
      })

      // Only the two link taps were observed (the outside-click landed on
      // document.body, not an anchor). Both suppressed because each was a
      // fresh first-tap of its cycle.
      expect(defaultPreventedObservations).toEqual([true, true])
    } finally {
      document.removeEventListener('click', docListener)
    }
  })
})

// PSY-654: AddTagDialog is the standalone Dialog wrapper consumed by per-page
// bracket linkboxes (ArtistDetail [Add tag], and later PSY-655–658). It mirrors
// the dialog EntityTagList opens via its internal "+ Add" chip, but is
// controllable from outside so a tagless entity can still expose the
// affordance after EntityTagList itself hides.
describe('AddTagDialog standalone (PSY-654)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    currentMockTags = { tags: [] }
    currentMockSearchTags = defaultMockSearchTags
    mockAuthUser = { user_tier: 'contributor' }
    mockAddMutationError = null
  })

  it('renders nothing when open is false', () => {
    renderWithProviders(
      <AddTagDialog
        entityType="artist"
        entityId={1}
        open={false}
        onOpenChange={vi.fn()}
      />
    )

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.queryByText('Add Tag')).not.toBeInTheDocument()
  })

  it('renders the Add Tag dialog when open', () => {
    renderWithProviders(
      <AddTagDialog
        entityType="artist"
        entityId={1}
        open={true}
        onOpenChange={vi.fn()}
      />
    )

    expect(screen.getByRole('dialog')).toBeInTheDocument()
    expect(screen.getByText('Add Tag')).toBeInTheDocument()
  })

  it('calls onOpenChange(false) after a successful add', async () => {
    const onOpenChange = vi.fn()
    const user = userEvent.setup()
    // The default mock returns 'punk' for any search; override to empty so
    // the form surfaces the Create button instead of an existing match.
    currentMockSearchTags = { tags: [] }
    // Make the mutation invoke the onSuccess callback so AddTagDialog can
    // close itself the same way EntityTagList's internal dialog does.
    mockAddMutate.mockImplementation(
      (
        _vars: unknown,
        opts?: { onSuccess?: () => void }
      ) => {
        opts?.onSuccess?.()
      }
    )

    renderWithProviders(
      <AddTagDialog
        entityType="artist"
        entityId={1}
        open={true}
        onOpenChange={onOpenChange}
      />
    )

    // Type a tag name + click Create using the form the dialog renders.
    const input = screen.getByPlaceholderText('Search tags or type a new one...')
    await user.type(input, 'doom')

    expect(
      await screen.findByText('No matching tags found.', undefined, DEBOUNCE_TIMEOUT)
    ).toBeInTheDocument()

    await user.click(
      screen.getByRole('button', { name: /Create "doom"/ })
    )

    await waitFor(() => {
      expect(onOpenChange).toHaveBeenCalledWith(false)
    })
  })
})
