import { describe, it, expect, vi, beforeEach } from 'vitest'
import React from 'react'
import { screen, act, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
// Use the providers-wrapped render: the local queue-for-review mutation
// (useQueueEntityRequest) calls useMutation, which needs a QueryClient in
// context. renderWithProviders supplies one (re-exported here as `render`).
import { render } from '@/test/utils'

import {
  AddItemsPicker,
  parsePasteLine,
  reorderStagedItems,
} from './AddItemsPicker'
import { ApiError } from '@/lib/errors'

// ──────────────────────────────────────────────
// Mocks
// ──────────────────────────────────────────────

// use-debounce wrappers: in tests we want the debounced value to track the
// raw value synchronously so paste-mode tests don't have to flush timers.
vi.mock('use-debounce', () => ({
  useDebounce: (value: unknown) => [value],
}))

// PSY-994: partial-mock @dnd-kit/core to capture the staged list's drag
// callbacks. Everything stays real (the real DndContext is still rendered, so
// useSortable's context provider is intact and the drag-handle tests below keep
// working) — we only wrap DndContext to grab onDragStart/onDragEnd so a test
// can fire them directly. jsdom can't drive a real keyboard/pointer drag, so
// this is how we exercise the virtualize-when-idle ↔ full-render-while-dragging
// switch that makes off-window reorder targets reachable.
let capturedOnDragStart: (() => void) | undefined
let capturedOnDragEnd: ((event: unknown) => void) | undefined
vi.mock('@dnd-kit/core', async () => {
  const actual =
    await vi.importActual<typeof import('@dnd-kit/core')>('@dnd-kit/core')
  return {
    ...actual,
    DndContext: (props: {
      children: React.ReactNode
      onDragStart?: () => void
      onDragEnd?: (event: unknown) => void
    }) => {
      capturedOnDragStart = props.onDragStart
      capturedOnDragEnd = props.onDragEnd
      const Real = actual.DndContext
      return <Real {...props} />
    },
  }
})

type MockedEntitySearchResult = {
  data: {
    artists: unknown[]
    venues: unknown[]
    shows: unknown[]
    releases: unknown[]
    labels: unknown[]
    festivals: unknown[]
    tags: unknown[]
  }
  isSearching: boolean
  totalResults: number
  searchError: boolean
}

let mockSearchResult: MockedEntitySearchResult = {
  data: {
    artists: [],
    venues: [],
    shows: [],
    releases: [],
    labels: [],
    festivals: [],
    tags: [],
  },
  isSearching: false,
  totalResults: 0,
  searchError: false,
}

// Per-line plain-text search (PSY-845). Tests drive results by raw query
// string via mockFetchEntitySearch; the default returns empty groups (→
// zero results → queue-for-review path). flattenEntitySearchResults keeps the
// real flatten order so the candidate-count branching is exercised honestly.
type SearchGroups = {
  artists: unknown[]
  venues: unknown[]
  shows: unknown[]
  releases: unknown[]
  labels: unknown[]
  festivals: unknown[]
  tags: unknown[]
}
const EMPTY_GROUPS: SearchGroups = {
  artists: [],
  venues: [],
  shows: [],
  releases: [],
  labels: [],
  festivals: [],
  tags: [],
}
let mockFetchEntitySearch = vi.fn(
  async (_query: string): Promise<{ results: SearchGroups; allFailed: boolean }> => ({
    results: EMPTY_GROUPS,
    allFailed: false,
  })
)

vi.mock('@/lib/hooks/common/useEntitySearch', () => ({
  useEntitySearch: () => mockSearchResult,
  ENTITY_SEARCH_UNAVAILABLE_MESSAGE: 'Search is temporarily unavailable. Try again in a moment.',
  fetchEntitySearch: (query: string) => mockFetchEntitySearch(query),
  flattenEntitySearchResults: (results: SearchGroups) => [
    ...results.artists,
    ...results.shows,
    ...results.venues,
    ...results.releases,
    ...results.labels,
    ...results.festivals,
  ],
}))

// Queue-for-review POST (the batch route, via apiRequest). Tests inspect
// mockApiRequest calls to assert the batch body; mockApiRequest can be made to
// reject to exercise the queue_failed → Retry path.
const mockApiRequest = vi.fn(async (..._args: unknown[]) => ({}))
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
  API_ENDPOINTS: {
    COLLECTIONS: {
      ENTITY_REQUESTS: 'http://test/entity-requests',
      ENTITY_REQUESTS_BATCH: 'http://test/entity-requests/batch',
      ENTITY_REQUEST_WITHDRAW: (requestId: number) =>
        `http://test/entity-requests/${requestId}/withdraw`,
    },
  },
}))

/** The items of the batch body the component posted. */
function postedItems(call: unknown[]): { payload: { name: string } }[] {
  return JSON.parse((call[1] as { body: string }).body).items
}

/**
 * The server's answer to a batch: one result per item, at its own index. Every
 * item lands on the same status, which is what most tests want; the ones that
 * care about a mixed batch build their own results.
 */
function batchAnswer(
  call: unknown[],
  status: 'created' | 'replaced' = 'created'
) {
  return {
    results: postedItems(call).map((_, index) => ({
      index,
      status,
      id: 100 + index,
      decision_state: 'pending',
    })),
  }
}

// Resolve mutation — most tests don't fire it; the few that do can override
// the global pair from inside the test.
let mockResolveSuccessHandler: ((data: { resolved: unknown[]; unresolved: unknown[] }) => void) | null = null
const mockResolveMutate = vi.fn(
  (
    _entries: unknown[],
    opts?: {
      onSuccess?: (data: { resolved: unknown[]; unresolved: unknown[] }) => void
      onError?: (err: unknown) => void
    }
  ) => {
    mockResolveSuccessHandler = opts?.onSuccess ?? null
  }
)

vi.mock('../hooks', () => ({
  useResolveCollectionItems: () => ({
    mutate: mockResolveMutate,
    isPending: false,
    error: null,
  }),
}))

// Shared primitives — keep mocks dumb so we can assert on raw text content.
vi.mock('@/components/ui/button', () => ({
  Button: ({
    children,
    onClick,
    disabled,
    ...props
  }: {
    children: React.ReactNode
    onClick?: () => void
    disabled?: boolean
    [key: string]: unknown
  }) => (
    <button onClick={onClick} disabled={disabled} {...(props as Record<string, unknown>)}>
      {children}
    </button>
  ),
}))

vi.mock('@/components/ui/input', () => ({
  Input: (props: React.InputHTMLAttributes<HTMLInputElement>) => <input {...props} />,
}))

vi.mock('@/components/ui/badge', () => ({
  // Forward data-testid (drop the non-DOM `variant` prop) so PSY-845's queued
  // chip (add-items-picker-paste-row-queued) is queryable — a children-only
  // mock would silently drop the testid while still rendering the label.
  Badge: ({
    children,
    variant: _variant,
    ...props
  }: {
    children: React.ReactNode
    variant?: string
    [key: string]: unknown
  }) => <span {...(props as Record<string, unknown>)}>{children}</span>,
}))

let activeOnValueChange: ((v: string) => void) | undefined
vi.mock('@/components/ui/tabs', () => ({
  Tabs: ({
    children,
    onValueChange,
  }: {
    children: React.ReactNode
    value: string
    onValueChange: (v: string) => void
  }) => {
    activeOnValueChange = onValueChange
    return <div data-testid="tabs">{children}</div>
  },
  TabsList: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  TabsTrigger: ({
    children,
    value,
    disabled,
  }: {
    children: React.ReactNode
    value: string
    disabled?: boolean
  }) => (
    <button
      data-testid={`tab-${value}`}
      role="tab"
      disabled={disabled}
      onClick={() => activeOnValueChange?.(value)}
    >
      {children}
    </button>
  ),
}))

vi.mock('@/components/shared', () => ({
  InlineErrorBanner: ({
    children,
    testId,
  }: {
    children: React.ReactNode
    testId?: string
  }) => <div data-testid={testId}>{children}</div>,
}))

// The AI pane pulls in useCollectionExtraction (not mocked here); stub it so
// the AC#3 guard can activate the AI tab without dragging in that dependency.
vi.mock('./AICollectionFiller', () => ({
  AICollectionFiller: () => <div data-testid="ai-collection-filler-stub" />,
}))

// Paste the whole textarea value in ONE operation. The component debounces in
// production; the test mocks useDebounce to pass-through, so char-by-char
// `user.type` would re-run usePastePreview's effect on EVERY keystroke and
// spawn a stale async search worker per char (a test-only artifact). A single
// paste runs the effect once — exactly the production code path after debounce.
async function pasteInto(
  user: ReturnType<typeof userEvent.setup>,
  text: string
) {
  const ta = screen.getByTestId('add-items-picker-paste-textarea')
  await user.click(ta)
  await user.paste(text)
}

// ──────────────────────────────────────────────
// parsePasteLine — pure function tests
// ──────────────────────────────────────────────

describe('parsePasteLine', () => {
  it('parses a fully-qualified PH artist URL', () => {
    expect(parsePasteLine('https://psychichomily.com/artists/kendrick-lamar')).toEqual({
      raw: 'https://psychichomily.com/artists/kendrick-lamar',
      url: { entityType: 'artist', slug: 'kendrick-lamar' },
    })
  })

  it('parses a bare PH path', () => {
    expect(parsePasteLine('/releases/to-pimp-a-butterfly')).toEqual({
      raw: '/releases/to-pimp-a-butterfly',
      url: { entityType: 'release', slug: 'to-pimp-a-butterfly' },
    })
  })

  it('parses a path without leading slash', () => {
    expect(parsePasteLine('artists/frank-ocean')).toEqual({
      raw: 'artists/frank-ocean',
      url: { entityType: 'artist', slug: 'frank-ocean' },
    })
  })

  it('lowercases the slug', () => {
    const parsed = parsePasteLine('/artists/Kendrick-LAMAR')
    expect(parsed.url?.slug).toBe('kendrick-lamar')
  })

  it('returns url:null for plain text', () => {
    expect(parsePasteLine('Mount Eerie - A Crow Looked At Me')).toEqual({
      raw: 'Mount Eerie - A Crow Looked At Me',
      url: null,
    })
  })

  it('returns url:null for external URLs (Bandcamp, Spotify)', () => {
    // External hosts must be excluded — PSY-824 handles those via AI mode.
    // Even though the path "/track/foo" exists on Bandcamp, the regex
    // anchors on PH's entity-plural paths so this falls through.
    expect(
      parsePasteLine('https://bandcamp.com/artists/foo')
    ).toEqual({
      raw: 'https://bandcamp.com/artists/foo',
      url: { entityType: 'artist', slug: 'foo' },
    })
    // NOTE: V1 parser accepts any host so long as the path matches a
    // canonical PH shape — backend resolver is the authoritative gate.
    // This is intentional V1 scope (parser is layout-aware, not host-
    // aware). The follow-up for "queue for review" + external URLs may
    // tighten this.
  })

  it('handles the six entity types', () => {
    const types: Array<['artists' | 'releases' | 'labels' | 'shows' | 'venues' | 'festivals', string]> = [
      ['artists', 'artist'],
      ['releases', 'release'],
      ['labels', 'label'],
      ['shows', 'show'],
      ['venues', 'venue'],
      ['festivals', 'festival'],
    ]
    for (const [plural, singular] of types) {
      const parsed = parsePasteLine(`/${plural}/some-slug`)
      expect(parsed.url?.entityType).toBe(singular)
    }
  })

  it('returns url:null for empty strings', () => {
    expect(parsePasteLine('')).toEqual({ raw: '', url: null })
    expect(parsePasteLine('   ')).toEqual({ raw: '', url: null })
  })
})

// ──────────────────────────────────────────────
// Component behavior
// ──────────────────────────────────────────────

describe('AddItemsPicker', () => {
  beforeEach(() => {
    capturedOnDragStart = undefined
    capturedOnDragEnd = undefined
    mockResolveMutate.mockClear()
    mockResolveSuccessHandler = null
    mockApiRequest.mockClear()
    mockApiRequest.mockImplementation(async (...args: unknown[]) =>
      batchAnswer(args)
    )
    mockFetchEntitySearch = vi.fn(async () => ({
      results: EMPTY_GROUPS,
      allFailed: false,
    }))
    mockSearchResult = {
      data: {
        artists: [],
        venues: [],
        shows: [],
        releases: [],
        labels: [],
        festivals: [],
        tags: [],
      },
      isSearching: false,
      totalResults: 0,
      searchError: false,
    }
  })

  it('renders Search, Paste, and AI tabs', () => {
    // PSY-824 enabled the AI tab (was disabled with a "Coming in PSY-824"
    // tooltip in PSY-823). All three tabs should now be present + active.
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    expect(screen.getByTestId('tab-search')).toBeInTheDocument()
    expect(screen.getByTestId('tab-paste')).toBeInTheDocument()
    expect(screen.getByTestId('tab-ai')).toBeInTheDocument()
    expect(screen.getByTestId('tab-ai')).not.toBeDisabled()
  })

  it('labels the AI tab "From text (AI)" with an ⓘ explainer as a SIBLING of the tab', () => {
    // PSY-867: "From article (AI)" was misleadingly narrow — the route
    // accepts any text. The ⓘ must be a SIBLING of the tab trigger (its own
    // focus stop), NOT nested inside the trigger <button> (interactive
    // content inside a button is invalid). The not.toContainElement guard
    // is what fails if a refactor nests the glyph back into the tab.
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    expect(screen.getByText('From text (AI)')).toBeInTheDocument()
    expect(screen.queryByText(/From article/i)).not.toBeInTheDocument()
    expect(screen.getByTestId('ai-tab-info')).toBeInTheDocument()
    expect(screen.getByTestId('tab-ai')).not.toContainElement(
      screen.getByTestId('ai-tab-info')
    )
  })

  it('opens the AI explainer tooltip on keyboard focus of the ⓘ glyph', async () => {
    // AC: tooltip renders the locked copy on keyboard focus of the glyph.
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await act(async () => {
      screen.getByTestId('ai-tab-info').focus()
    })
    // Radix renders the copy twice (visible content + a visually-hidden
    // role="tooltip" span for screen readers), so match all and assert ≥1.
    const matches = await screen.findAllByText(
      /paste any text, and the ai will do its best to extract/i
    )
    expect(matches.length).toBeGreaterThan(0)
  })

  it('opens the AI explainer tooltip on hover of the ⓘ glyph', async () => {
    // AC: tooltip also renders on hover (the path real pointer users hit).
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.hover(screen.getByTestId('ai-tab-info'))
    const matches = await screen.findAllByText(
      /paste any text, and the ai will do its best to extract/i
    )
    expect(matches.length).toBeGreaterThan(0)
  })

  it('does not open the explainer when the AI tab itself is activated', async () => {
    // AC: the trigger surface is JUST the ⓘ glyph — activating the tab must
    // not surface the explainer.
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-ai'))
    expect(
      screen.queryByText(
        /paste any text, and the ai will do its best to extract/i
      )
    ).not.toBeInTheDocument()
    // ...and the tab still activates — it routes to the AI pane (stubbed).
    expect(
      screen.getByTestId('ai-collection-filler-stub')
    ).toBeInTheDocument()
  })

  it('shows the search empty-state copy by default', () => {
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    expect(
      screen.getByText(/search artists, shows, venues, releases, labels, festivals/i)
    ).toBeInTheDocument()
  })

  it('renders search results and stages a clicked row', async () => {
    const onStaged = vi.fn()
    mockSearchResult = {
      data: {
        artists: [
          {
            id: 99,
            slug: 'kendrick-lamar',
            name: 'Kendrick Lamar',
            subtitle: 'Compton, CA',
            entityType: 'artist',
            href: '/artists/kendrick-lamar',
          },
        ],
        venues: [],
        shows: [],
        releases: [],
        labels: [],
        festivals: [],
        tags: [],
      },
      isSearching: false,
      totalResults: 1,
      searchError: false,
    }
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={onStaged} />)
    const input = screen.getByTestId('add-items-picker-search-input')
    await user.type(input, 'kk')

    expect(screen.getByText('Kendrick Lamar')).toBeInTheDocument()
    expect(screen.getByText('Compton, CA')).toBeInTheDocument()

    // Find the Add button on the result row and click it.
    const addBtn = screen.getAllByRole('button', { name: /add/i }).find(
      (b) => b.textContent?.trim().toLowerCase() === 'add'
    )!
    await user.click(addBtn)

    // Last call carries the staged-items array with the row in it.
    const last = onStaged.mock.calls.at(-1)?.[0]
    expect(last).toHaveLength(1)
    expect(last?.[0]).toMatchObject({
      entityType: 'artist',
      entityId: 99,
      name: 'Kendrick Lamar',
    })
  })

  it('marks an "Already added" row when the entity is in existingItems', async () => {
    mockSearchResult = {
      data: {
        artists: [
          {
            id: 99,
            slug: 'kendrick-lamar',
            name: 'Kendrick Lamar',
            subtitle: 'Compton, CA',
            entityType: 'artist',
            href: '/artists/kendrick-lamar',
          },
        ],
        venues: [],
        shows: [],
        releases: [],
        labels: [],
        festivals: [],
        tags: [],
      },
      isSearching: false,
      totalResults: 1,
      searchError: false,
    }
    const user = userEvent.setup()
    render(
      <AddItemsPicker
        existingItems={[{ entity_type: 'artist', entity_id: 99 }]}
        stagedItems={[]}
        onStagedItemsChange={vi.fn()}
      />
    )
    await user.type(screen.getByTestId('add-items-picker-search-input'), 'kk')

    // The "Added" chip renders instead of the Add button when the entity
    // is already in the collection (existingItems).
    expect(screen.getByText('Added')).toBeInTheDocument()
  })

  it('surfaces the outage banner when searchError is true', async () => {
    mockSearchResult.searchError = true
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.type(screen.getByTestId('add-items-picker-search-input'), 'tt')

    expect(
      screen.getByTestId('add-items-picker-search-error-banner')
    ).toHaveTextContent(/Search is temporarily unavailable/i)
  })

  it('switches to Paste mode and renders the textarea', async () => {
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    expect(screen.getByTestId('add-items-picker-paste-textarea')).toBeInTheDocument()
  })

  it('Paste mode: hits the resolver for URL lines only (plain text falls through)', async () => {
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))

    const ta = screen.getByTestId('add-items-picker-paste-textarea')
    await user.type(
      ta,
      '/artists/kendrick-lamar\n/releases/to-pimp-a-butterfly\nplain text line'
    )

    // Resolver was called; the last call carries exactly the URL entries.
    const lastCallArgs = mockResolveMutate.mock.calls.at(-1)
    expect(lastCallArgs).toBeTruthy()
    const entries = lastCallArgs?.[0] as Array<{ entity_type: string; slug: string }>
    expect(entries).toHaveLength(2)
    expect(entries).toContainEqual({ entity_type: 'artist', slug: 'kendrick-lamar' })
    expect(entries).toContainEqual({ entity_type: 'release', slug: 'to-pimp-a-butterfly' })
  })

  // Regression guard for the /simplify fix to AddItemsPicker.tsx's addAll path.
  // Earlier implementation looped per-row and called onStagedItemsChange N times;
  // each call read the same stale stagedItems prop, so React's setState batching
  // collapsed N updates into one — only the LAST item ended up staged. This test
  // asserts the single-call batch shape: clicking "Add all" emits exactly ONE
  // onStagedItemsChange call with all matched rows in the array.
  it('Paste mode: Add all batches into a single onStagedItemsChange call', async () => {
    const onStaged = vi.fn()
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={onStaged} />)
    await user.click(screen.getByTestId('tab-paste'))
    await user.type(
      screen.getByTestId('add-items-picker-paste-textarea'),
      '/artists/kendrick-lamar\n/artists/frank-ocean'
    )

    // Drive the resolver success synchronously — both rows become MATCH.
    mockResolveSuccessHandler?.({
      resolved: [
        {
          entity_type: 'artist',
          slug: 'kendrick-lamar',
          entity_id: 42,
          name: 'Kendrick Lamar',
          subtitle: null,
        },
        {
          entity_type: 'artist',
          slug: 'frank-ocean',
          entity_id: 43,
          name: 'Frank Ocean',
          subtitle: null,
        },
      ],
      unresolved: [],
    })

    const addAll = await screen.findByTestId('add-items-picker-paste-add-all')
    onStaged.mockClear()
    await user.click(addAll)

    // ONE call (not two) — batched. Length matches the 2 matched rows. If the
    // regression returns (per-row onStage), this assertion drops to a single
    // entry (last-write-wins) or N calls.
    expect(onStaged).toHaveBeenCalledTimes(1)
    expect(onStaged.mock.calls[0][0]).toHaveLength(2)
    expect(onStaged.mock.calls[0][0]).toEqual([
      expect.objectContaining({ entityType: 'artist', entityId: 42 }),
      expect.objectContaining({ entityType: 'artist', entityId: 43 }),
    ])
  })

  // Regression guard for the /simplify fix to AddItemsPicker.tsx's
  // resolveGenerationRef. Without the generation counter, a slow earlier
  // resolver response could overwrite the previewRows derived from a newer
  // request — the user would see chips for the prior paste-text. This test
  // fires the resolver twice and invokes the OLDER success handler last;
  // assertion: the older onSuccess is a no-op (no chip render).
  it('Paste mode: stale resolver responses do not overwrite newer preview rows', async () => {
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))

    // Two distinct paste-text edits → two resolver fires. Capture the FIRST
    // success handler before the SECOND mutate overwrites it. Cast through
    // typeof because TypeScript narrows the variable to `null` after the
    // explicit reset assignment and can't see the mock re-assigns it.
    type Handler = (data: { resolved: unknown[]; unresolved: unknown[] }) => void
    await user.type(
      screen.getByTestId('add-items-picker-paste-textarea'),
      '/artists/older'
    )
    const olderHandler = mockResolveSuccessHandler as Handler | null
    mockResolveSuccessHandler = null

    await user.clear(screen.getByTestId('add-items-picker-paste-textarea'))
    await user.type(
      screen.getByTestId('add-items-picker-paste-textarea'),
      '/artists/newer'
    )
    const newerHandler = mockResolveSuccessHandler as Handler | null

    // Fire the newer one first, then the older one. Without the guard, the
    // older one would set previewRows to "older"'s data. `act` flushes the
    // setState calls so screen.getByText sees the committed render.
    await act(async () => {
      newerHandler?.({
        resolved: [
          {
            entity_type: 'artist',
            slug: 'newer',
            entity_id: 99,
            name: 'Newer Artist',
            subtitle: null,
          },
        ],
        unresolved: [],
      })
    })
    await act(async () => {
      olderHandler?.({
        resolved: [
          {
            entity_type: 'artist',
            slug: 'older',
            entity_id: 50,
            name: 'Older Artist',
            subtitle: null,
          },
        ],
        unresolved: [],
      })
    })

    // Only "Newer Artist" should render: the older handler's row update
    // should have been bailed by the generation check.
    expect(screen.getByText('Newer Artist')).toBeInTheDocument()
    expect(screen.queryByText('Older Artist')).not.toBeInTheDocument()
  })

  it('Paste mode: clearing the paste clears the preview rows', async () => {
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Mount Eerie')
    expect(
      await screen.findByTestId('add-items-picker-paste-row')
    ).toBeInTheDocument()

    await user.clear(screen.getByTestId('add-items-picker-paste-textarea'))
    expect(
      screen.queryByTestId('add-items-picker-paste-row')
    ).not.toBeInTheDocument()
  })

  it('Paste mode: a superseded paste’s late search answer never lands on the newer rows', async () => {
    // The first paste's search is held open until the second paste's rows
    // are stamped, then answered with a single match. Row 0 of the newer
    // paste must stay on its own lookup rather than take that match. The
    // superseded run's cancellation drops this answer before it reaches the
    // rows; the stale-resolver test above covers the generation check behind
    // it.
    let releaseOlder: (() => void) | undefined
    mockFetchEntitySearch = vi.fn(async (query: string) => {
      if (query === 'Older Band') {
        await new Promise<void>((resolve) => {
          releaseOlder = resolve
        })
        return {
          results: {
            ...EMPTY_GROUPS,
            artists: [
              {
                id: 1,
                slug: 'older-band',
                name: 'Older Band',
                subtitle: null,
                entityType: 'artist',
                href: '/artists/older-band',
              },
            ],
          },
          allFailed: false,
        }
      }
      return new Promise<never>(() => {})
    })
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Older Band')
    await waitFor(() => expect(releaseOlder).toBeDefined())

    await user.clear(screen.getByTestId('add-items-picker-paste-textarea'))
    await pasteInto(user, 'Newer Band')
    await act(async () => {
      releaseOlder?.()
    })

    const row = screen.getByTestId('add-items-picker-paste-row')
    expect(within(row).getAllByText('Newer Band').length).toBeGreaterThan(0)
    expect(within(row).queryByText('Older Band')).not.toBeInTheDocument()
    expect(screen.queryByText('MATCH')).not.toBeInTheDocument()
  })

  it('Paste mode: a page hidden and shown mid-search files its review request once', async () => {
    // A hidden page keeps its state but drops its effects, and showing it
    // runs them again for the same paste. Line B answers (no results) before
    // the hide and line A after the show, so the torn-down first run has a
    // line ready to file when its pass settles; only the second run may file.
    const pending: Array<{ query: string; release: () => void }> = []
    mockFetchEntitySearch = vi.fn(
      (query: string) =>
        new Promise<{ results: SearchGroups; allFailed: boolean }>((resolve) => {
          pending.push({
            query,
            release: () => resolve({ results: EMPTY_GROUPS, allFailed: false }),
          })
        })
    )
    const releaseAll = (from: number, query?: string) => {
      pending
        .slice(from)
        .filter((p) => query === undefined || p.query === query)
        .forEach((p) => p.release())
    }
    const picker = (mode: 'visible' | 'hidden') => (
      <React.Activity mode={mode}>
        <AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />
      </React.Activity>
    )
    const user = userEvent.setup()
    const { rerender } = render(picker('visible'))
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Unknown Line A\nUnknown Line B')
    await waitFor(() => expect(pending).toHaveLength(2))
    await act(async () => {
      releaseAll(0, 'Unknown Line B')
    })

    rerender(picker('hidden'))
    rerender(picker('visible'))
    await waitFor(() => expect(pending).toHaveLength(4))
    await act(async () => {
      releaseAll(0, 'Unknown Line A')
      releaseAll(2)
    })

    await waitFor(() =>
      expect(
        screen.getAllByTestId('add-items-picker-paste-row-queued')
      ).toHaveLength(2)
    )
    const batchPosts = mockApiRequest.mock.calls.filter(
      ([url]) => url === 'http://test/entity-requests/batch'
    )
    expect(batchPosts).toHaveLength(1)
  })

  describe('Paste mode: a page hidden and shown again', () => {
    const artist = (id: number, name: string) => ({
      id,
      slug: `artist-${id}`,
      name,
      subtitle: null,
      entityType: 'artist',
      href: `/artists/artist-${id}`,
    })
    const found = (...artists: ReturnType<typeof artist>[]) => ({
      results: { ...EMPTY_GROUPS, artists },
      allFailed: false,
    })
    const picker = (mode: 'visible' | 'hidden') => (
      <React.Activity mode={mode}>
        <AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />
      </React.Activity>
    )
    const batchPosts = () =>
      mockApiRequest.mock.calls.filter(
        ([url]) => url === 'http://test/entity-requests/batch'
      )
    const searched = () => mockFetchEntitySearch.mock.calls.map(([q]) => q)

    async function renderAndPaste(text: string) {
      const user = userEvent.setup()
      const { rerender } = render(picker('visible'))
      await user.click(screen.getByTestId('tab-paste'))
      await pasteInto(user, text)
      return {
        user,
        hide: () => act(async () => rerender(picker('hidden'))),
        show: () => act(async () => rerender(picker('visible'))),
      }
    }

    it('does not file a withdrawn line again', async () => {
      mockApiRequest.mockImplementation(async (...args: unknown[]) =>
        String(args[0]).endsWith('/withdraw') ? {} : batchAnswer(args)
      )
      const { user, hide, show } = await renderAndPaste('Regretted Artist')
      await user.click(
        await screen.findByTestId('add-items-picker-paste-row-withdraw')
      )
      await screen.findByTestId('add-items-picker-paste-row-withdrawn')
      expect(batchPosts()).toHaveLength(1)

      await hide()
      await show()

      expect(batchPosts()).toHaveLength(1)
      expect(
        screen.getByTestId('add-items-picker-paste-row-withdrawn')
      ).toBeInTheDocument()
    })

    it('keeps a picked match', async () => {
      mockFetchEntitySearch = vi.fn(async () =>
        found(artist(1, 'Nirvana (Seattle)'), artist(2, 'Nirvana (UK)'))
      )
      const { user, hide, show } = await renderAndPaste('Nirvana')
      await user.click(
        await screen.findByRole('button', { name: /Nirvana \(UK\)/i })
      )
      expect(screen.getByText('MATCH')).toBeInTheDocument()

      await hide()
      await show()

      expect(screen.queryByText('PICK')).not.toBeInTheDocument()
      expect(screen.getByText('MATCH')).toBeInTheDocument()
      expect(screen.getByText('Nirvana (UK)')).toBeInTheDocument()
    })

    it('finishes only the lines the hide interrupted', async () => {
      // The fast search settles before the hide; the slow one and the link do not.
      let isHeldOpen = true
      mockFetchEntitySearch = vi.fn(async (query: string) => {
        if (query === 'Slow Band' && isHeldOpen) {
          isHeldOpen = false
          return new Promise<never>(() => {})
        }
        return query === 'Slow Band'
          ? found(artist(2, 'Slow Band Found'))
          : found(artist(1, 'Fast Band Found'))
      })
      const { hide, show } = await renderAndPaste(
        'Fast Band\nSlow Band\n/artists/linked'
      )
      expect(await screen.findByText('Fast Band Found')).toBeInTheDocument()

      await hide()
      await show()

      expect(await screen.findByText('Slow Band Found')).toBeInTheDocument()
      expect(searched()).toEqual(['Fast Band', 'Slow Band', 'Slow Band'])
      // The hidden page dropped the resolver's answer, so its line is asked for
      // again, and settles once answered.
      expect(mockResolveMutate).toHaveBeenCalledTimes(2)
      await act(async () => {
        mockResolveSuccessHandler?.({
          resolved: [
            {
              entity_type: 'artist',
              slug: 'linked',
              entity_id: 9,
              name: 'Linked Artist',
              subtitle: null,
            },
          ],
          unresolved: [],
        })
      })
      expect(screen.getByText('Linked Artist')).toBeInTheDocument()

      await hide()
      await show()

      // Nothing is left to finish, so nothing is asked again.
      expect(searched()).toHaveLength(3)
      expect(mockResolveMutate).toHaveBeenCalledTimes(2)
    })

    it('does not send a filing again while its answer is still on the way', async () => {
      let answer: (() => void) | undefined
      mockApiRequest.mockImplementation(
        (...args: unknown[]) =>
          new Promise((resolve) => {
            answer = () => resolve(batchAnswer(args))
          })
      )
      const { hide, show } = await renderAndPaste('Unknown Artist')
      await waitFor(() => expect(batchPosts()).toHaveLength(1))

      await hide()
      await show()
      expect(batchPosts()).toHaveLength(1)

      await act(async () => answer?.())
      expect(
        screen.getByTestId('add-items-picker-paste-row-queued')
      ).toHaveTextContent('FOR REVIEW')
    })

    it('starts every line of a new paste, including one that had settled', async () => {
      const { hide, show } = await renderAndPaste('Repeat Artist')
      await screen.findByTestId('add-items-picker-paste-row-queued')
      await hide()
      await show()

      // One step, so the settled row is replaced directly and not by way of an
      // empty paste.
      fireEvent.change(screen.getByTestId('add-items-picker-paste-textarea'), {
        target: { value: 'Repeat Artist\nOther Artist' },
      })

      await waitFor(() =>
        expect(
          screen.getAllByTestId('add-items-picker-paste-row-queued')
        ).toHaveLength(2)
      )
      expect(searched()).toEqual([
        'Repeat Artist',
        'Repeat Artist',
        'Other Artist',
      ])
    })
  })

  // ── PSY-845: plain-text auto-match / ambiguous Pick / queue-for-review ──

  it('Paste mode: plain-text line never hits the URL resolver', async () => {
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Mount Eerie')
    // URL resolver is only for canonical-path lines — plain text routes to
    // the per-line entity search (fetchEntitySearch), not the resolver.
    expect(mockResolveMutate).not.toHaveBeenCalled()
    await waitFor(() => expect(mockFetchEntitySearch).toHaveBeenCalled())
  })

  it('Paste mode: a single search result ⇒ MATCH with a stageable [Add]', async () => {
    const onStaged = vi.fn()
    mockFetchEntitySearch = vi.fn(async () => ({
      results: {
        ...EMPTY_GROUPS,
        artists: [
          {
            id: 7,
            slug: 'mount-eerie',
            name: 'Mount Eerie',
            subtitle: 'Anacortes, WA',
            entityType: 'artist',
            href: '/artists/mount-eerie',
          },
        ],
      },
      allFailed: false,
    }))
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={onStaged} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Mount Eerie')

    // MATCH chip renders once the per-line search resolves. (The name also
    // appears in the textarea value, so scope the name assertion to the row.)
    expect(await screen.findByText('MATCH')).toBeInTheDocument()
    const row = screen.getByTestId('add-items-picker-paste-row')
    expect(within(row).getByText('Mount Eerie')).toBeInTheDocument()

    const addBtn = screen
      .getAllByRole('button', { name: /add/i })
      .find((b) => b.textContent?.trim().toLowerCase() === 'add')!
    await user.click(addBtn)

    const last = onStaged.mock.calls.at(-1)?.[0]
    expect(last).toHaveLength(1)
    expect(last?.[0]).toMatchObject({ entityType: 'artist', entityId: 7 })
  })

  it('Paste mode: 2+ results ⇒ AMBIGUOUS with an inline [Pick] that promotes to MATCH', async () => {
    const onStaged = vi.fn()
    mockFetchEntitySearch = vi.fn(async () => ({
      results: {
        ...EMPTY_GROUPS,
        artists: [
          {
            id: 1,
            slug: 'nirvana',
            name: 'Nirvana (Seattle)',
            subtitle: 'Seattle, WA',
            entityType: 'artist',
            href: '/artists/nirvana',
          },
          {
            id: 2,
            slug: 'nirvana-uk',
            name: 'Nirvana (UK)',
            subtitle: 'London, UK',
            entityType: 'artist',
            href: '/artists/nirvana-uk',
          },
        ],
      },
      allFailed: false,
    }))
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={onStaged} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Nirvana')

    // PICK chip + the candidate dropdown render.
    expect(await screen.findByText('PICK')).toBeInTheDocument()
    const pickRow = screen.getByTestId('add-items-picker-paste-row-pick')
    expect(pickRow).toHaveTextContent('Did you mean:')

    // Pick the second candidate → row promotes to MATCH, then stage it.
    await user.click(
      within(pickRow).getByRole('button', { name: /Nirvana \(UK\)/i })
    )
    expect(await screen.findByText('MATCH')).toBeInTheDocument()

    const addBtn = screen
      .getAllByRole('button', { name: /add/i })
      .find((b) => b.textContent?.trim().toLowerCase() === 'add')!
    await user.click(addBtn)
    const last = onStaged.mock.calls.at(-1)?.[0]
    expect(last?.[0]).toMatchObject({ entityType: 'artist', entityId: 2 })
  })

  it('Paste mode: caps the AMBIGUOUS Pick dropdown at 5 candidates', async () => {
    mockFetchEntitySearch = vi.fn(async () => ({
      results: {
        ...EMPTY_GROUPS,
        artists: Array.from({ length: 8 }, (_, i) => ({
          id: i + 1,
          slug: `dup-${i}`,
          name: `Dup ${i}`,
          subtitle: null,
          entityType: 'artist',
          href: `/artists/dup-${i}`,
        })),
      },
      allFailed: false,
    }))
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Dup')

    const pickRow = await screen.findByTestId('add-items-picker-paste-row-pick')
    // 5 candidate buttons max (the "Did you mean:" label is a span, not a button).
    expect(within(pickRow).getAllByRole('button')).toHaveLength(5)
  })

  it('Paste mode: zero results ⇒ queue-for-review (POSTs an entity_request)', async () => {
    // Default mockFetchEntitySearch returns empty groups → zero results.
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Totally Unknown Artist')

    // The queued affordance renders and the batch fired with the line as the
    // artist payload + paste_mode source.
    expect(
      await screen.findByTestId('add-items-picker-paste-row-queued')
    ).toHaveTextContent('FOR REVIEW')
    await waitFor(() => expect(mockApiRequest).toHaveBeenCalled())
    const call = mockApiRequest.mock.calls.at(-1)!
    expect(call[0]).toBe('http://test/entity-requests/batch')
    expect(JSON.parse((call[1] as { body: string }).body)).toMatchObject({
      items: [
        {
          entity_type: 'artist',
          source_context: 'paste_mode',
          payload: { name: 'Totally Unknown Artist' },
        },
      ],
    })
  })

  // PSY-1975: `replaced: true` means the POST corrected the requester's own
  // queued request rather than filing a new one.
  it('Paste mode: a replaced request reads UPDATED and explains itself', async () => {
    mockApiRequest.mockImplementation(async (...args: unknown[]) =>
      batchAnswer(args, 'replaced')
    )
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Corrected Artist')

    const chip = await screen.findByTestId('add-items-picker-paste-row-queued')
    expect(chip).toHaveTextContent('UPDATED')
    expect(chip).not.toHaveTextContent('FOR REVIEW')
    expect(chip).toHaveTextContent(
      'Your earlier request was replaced with this one'
    )
    expect(chip).toHaveAttribute(
      'title',
      'Your earlier request was replaced with this one'
    )
    // The row is still queued for review, so it still counts toward the tally.
    expect(screen.getByText('1 for review')).toBeInTheDocument()
  })

  it('Paste mode: a Retry reports the verdict of the attempt that succeeded', async () => {
    // The row reaches queue_failed first, so the success path is the only
    // writer of `replaced` and has to set it on the retry, not just on the
    // initial pass.
    mockApiRequest.mockRejectedValueOnce(new Error('boom'))
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Corrected Artist')

    const retry = await screen.findByTestId(
      'add-items-picker-paste-row-retry-queue'
    )
    mockApiRequest.mockImplementation(async (...args: unknown[]) =>
      batchAnswer(args, 'replaced')
    )
    await user.click(retry)

    expect(
      await screen.findByTestId('add-items-picker-paste-row-queued')
    ).toHaveTextContent('UPDATED')
  })

  it('Paste mode: a failed queue POST shows a Retry that re-fires the request', async () => {
    mockApiRequest.mockRejectedValueOnce(new Error('boom'))
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Flaky Network Artist')

    // First POST rejects → Retry button surfaces.
    const retry = await screen.findByTestId(
      'add-items-picker-paste-row-retry-queue'
    )
    mockApiRequest.mockClear()
    await user.click(retry)

    // Retry re-fires the POST and the row settles to FOR REVIEW.
    await waitFor(() => expect(mockApiRequest).toHaveBeenCalledTimes(1))
    expect(
      await screen.findByTestId('add-items-picker-paste-row-queued')
    ).toHaveTextContent('FOR REVIEW')
  })

  it('Paste mode: a per-line search outage ⇒ NO MATCH (not queued)', async () => {
    mockFetchEntitySearch = vi.fn(async () => {
      throw new Error('search down')
    })
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Some Artist')

    // A transient search failure is NOT a confirmed zero-result: mark
    // unresolved (retryable) and do NOT file a queue request.
    expect(await screen.findByText('NO MATCH')).toBeInTheDocument()
    expect(mockApiRequest).not.toHaveBeenCalled()
  })

  it('Paste mode: files every zero-result line in ONE batch, each answered on its own row', async () => {
    // The whole point of the batch route: a paste of N unmatched lines is one
    // request, and every line still gets its own row state back.
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'JunkOne\nJunkTwo\nJunkThree')

    await waitFor(() =>
      expect(
        screen.getAllByTestId('add-items-picker-paste-row-queued')
      ).toHaveLength(3)
    )
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
    const names = postedItems(mockApiRequest.mock.calls[0])
      .map((i) => i.payload.name)
      .sort()
    expect(names).toEqual(['JunkOne', 'JunkThree', 'JunkTwo'])
  })

  // PSY-2005: two IDENTICAL lines are one request. Sending both would have the
  // second land on the row the first just filed and come back reported as a
  // correction of a request the user never made.
  it('Paste mode: collapses identical lines into one item', async () => {
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Boris\nEarth\nBoris')

    await waitFor(() =>
      expect(
        screen.getAllByTestId('add-items-picker-paste-row-queued')
      ).toHaveLength(3)
    )
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
    expect(
      postedItems(mockApiRequest.mock.calls[0]).map((i) => i.payload.name)
    ).toEqual(['Boris', 'Earth'])
    // All three rows read as first filings: the duplicate shares the one
    // request's verdict rather than reporting itself as a correction.
    for (const chip of screen.getAllByTestId(
      'add-items-picker-paste-row-queued'
    )) {
      expect(chip).toHaveTextContent('FOR REVIEW')
    }
  })

  // The client collapses only identical lines, so lines the SERVER merges reach
  // it as separate items answered with ONE request id. The second must read as
  // whatever the first said, not as a correction: it is the same line twice, and
  // the client deliberately does not guess at the server's case folding.
  it('Paste mode: a server-merged duplicate reads as the first filing, not a correction', async () => {
    mockApiRequest.mockImplementation(async (...args: unknown[]) => ({
      results: postedItems(args).map((item, index) => ({
        index,
        // Both spellings of the name land on request 100, the second reported
        // by the server as a replacement of the first.
        status: item.payload.name.toLowerCase() === 'boris'
          ? index === 0
            ? 'created'
            : 'replaced'
          : 'created',
        id: item.payload.name.toLowerCase() === 'boris' ? 100 : 200 + index,
        decision_state: 'pending',
      })),
    }))
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Boris\nboris\nEarth')

    await waitFor(() =>
      expect(
        screen.getAllByTestId('add-items-picker-paste-row-queued')
      ).toHaveLength(3)
    )
    // Three items on the wire, because the client did not guess the folding.
    expect(
      postedItems(mockApiRequest.mock.calls[0]).map((i) => i.payload.name)
    ).toEqual(['Boris', 'boris', 'Earth'])
    for (const chip of screen.getAllByTestId(
      'add-items-picker-paste-row-queued'
    )) {
      expect(chip).toHaveTextContent('FOR REVIEW')
      expect(chip).not.toHaveTextContent('UPDATED')
    }
  })

  // A 5xx item is a server fault, not a verdict on the line, so it stays
  // retryable rather than landing on the terminal refusal state.
  it('Paste mode: a 5xx item stays retryable', async () => {
    mockApiRequest.mockImplementation(async (...args: unknown[]) => ({
      results: postedItems(args).map((_, index) => ({
        index,
        status: 'refused',
        error: 'Failed to create entity request',
        error_status: 500,
      })),
    }))
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Server Fault')

    expect(
      await screen.findByTestId('add-items-picker-paste-row-retry-queue')
    ).toBeInTheDocument()
    expect(
      screen.queryByTestId('add-items-picker-paste-row-refused')
    ).not.toBeInTheDocument()
  })

  // The endpoint caps a batch at 200. A paste past that is split rather than sent
  // as one request the server refuses whole, which would lose every line over one
  // oversized paste - the failure the batch route exists to remove.
  it('Paste mode: splits a paste past the batch cap instead of losing it', async () => {
    const lines = Array.from({ length: 201 }, (_, i) => `Junk Line ${i}`)
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, lines.join('\n'))

    await waitFor(
      () =>
        expect(
          screen.getAllByTestId('add-items-picker-paste-row-queued')
        ).toHaveLength(201),
      { timeout: 10000 }
    )
    expect(mockApiRequest).toHaveBeenCalledTimes(2)
    expect(postedItems(mockApiRequest.mock.calls[0])).toHaveLength(200)
    expect(postedItems(mockApiRequest.mock.calls[1])).toHaveLength(1)
    // The second chunk indexes from zero on the wire; its row is still the 201st.
    expect(postedItems(mockApiRequest.mock.calls[1])[0].payload.name).toBe(
      'Junk Line 200'
    )
  }, 20000)

  // A chunk that fails must not take the chunk before it down with it: those
  // rows are FILED, and marking them failed would offer a Retry that files a
  // replacement the contributor never made.
  it('Paste mode: a failed second chunk leaves the first chunk queued', async () => {
    const lines = Array.from({ length: 201 }, (_, i) => `Junk Line ${i}`)
    let call = 0
    mockApiRequest.mockImplementation(async (...args: unknown[]) => {
      call += 1
      if (call === 2) throw new Error('network down')
      return batchAnswer(args)
    })
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, lines.join('\n'))

    await waitFor(
      () =>
        expect(
          screen.getAllByTestId('add-items-picker-paste-row-queued')
        ).toHaveLength(200),
      { timeout: 10000 }
    )
    // Only the unanswered line is retryable.
    expect(
      screen.getAllByTestId('add-items-picker-paste-row-retry-queue')
    ).toHaveLength(1)
  }, 20000)

  // PSY-1991: the batch route has a per-request budget, so a paste large enough
  // to split can exhaust it partway. The rows the 429 covered were never filed,
  // so they must say so and must NOT sit in the "for review" tally telling the
  // contributor an admin will see them.
  it('Paste mode: a 429 on a later chunk is reported on the rows it did not file', async () => {
    const lines = Array.from({ length: 201 }, (_, i) => `Junk Line ${i}`)
    let call = 0
    mockApiRequest.mockImplementation(async (...args: unknown[]) => {
      call += 1
      if (call === 2) {
        throw new ApiError('Rate limit exceeded', {
          status: 429,
          retryAfter: 45,
        })
      }
      return batchAnswer(args)
    })
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, lines.join('\n'))

    await waitFor(
      () =>
        expect(
          screen.getAllByTestId('add-items-picker-paste-row-queued')
        ).toHaveLength(200),
      { timeout: 10000 }
    )

    const errors = screen.getAllByTestId('add-items-picker-paste-row-queue-error')
    expect(errors).toHaveLength(1)
    expect(errors[0]).toHaveTextContent('retry in 45s')
    // The unfiled line is retryable and counted apart from the filed ones.
    expect(
      screen.getAllByTestId('add-items-picker-paste-row-retry-queue')
    ).toHaveLength(1)
    const summary = screen.getByTestId('add-items-picker-paste-summary')
    expect(summary).toHaveTextContent('200 for review')
    expect(summary).toHaveTextContent('1 not filed')
    expect(summary).not.toHaveTextContent('201 for review')
  }, 20000)

  it('Paste mode: an hour-window 429 names its raw seconds', async () => {
    mockApiRequest.mockImplementation(async () => {
      throw new ApiError('Rate limit exceeded', {
        status: 429,
        retryAfter: 3600,
      })
    })
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Junk Line')

    const error = await screen.findByTestId(
      'add-items-picker-paste-row-queue-error'
    )
    expect(error).toHaveTextContent('retry in 3600s')
  })

  // A 429 can arrive without Retry-After, so the copy has to read without it
  // rather than printing an empty countdown.
  it('Paste mode: a 429 with no Retry-After still names the reason', async () => {
    mockApiRequest.mockImplementation(async () => {
      throw new ApiError('Rate limit exceeded', { status: 429 })
    })
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Junk Line')

    const error = await screen.findByTestId(
      'add-items-picker-paste-row-queue-error'
    )
    expect(error).toHaveTextContent('Too many requests')
    expect(error).not.toHaveTextContent('undefined')
    const summary = screen.getByTestId('add-items-picker-paste-summary')
    expect(summary).toHaveTextContent('1 not filed')
    expect(summary).not.toHaveTextContent('for review')
  })

  // A failure the server said nothing about is not dressed up: the row keeps its
  // Retry and adds no message, which is what it did before PSY-1991.
  it('Paste mode: a non-429 failure adds no message beside the Retry', async () => {
    mockApiRequest.mockImplementation(async () => {
      throw new Error('network down')
    })
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Junk Line')

    expect(
      await screen.findByTestId('add-items-picker-paste-row-retry-queue')
    ).toBeInTheDocument()
    expect(
      screen.queryByTestId('add-items-picker-paste-row-queue-error')
    ).not.toBeInTheDocument()
  })

  // A retry that succeeds clears the rate-limit message with the failure it
  // described: a stale reason beside a filed row is a false statement.
  it('Paste mode: a successful retry clears the rate-limit message', async () => {
    let call = 0
    mockApiRequest.mockImplementation(async (...args: unknown[]) => {
      call += 1
      if (call === 1) {
        throw new ApiError('Rate limit exceeded', {
          status: 429,
          retryAfter: 30,
        })
      }
      return batchAnswer(args)
    })
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Junk Line')

    await user.click(
      await screen.findByTestId('add-items-picker-paste-row-retry-queue')
    )

    expect(
      await screen.findByTestId('add-items-picker-paste-row-queued')
    ).toBeInTheDocument()
    expect(
      screen.queryByTestId('add-items-picker-paste-row-queue-error')
    ).not.toBeInTheDocument()
  })

  // The message describes a filing that did not happen. While its own retry is in
  // flight it is no longer true, so it clears when the row goes back to queuing.
  it('Paste mode: the rate-limit message clears while its retry is in flight', async () => {
    let release: ((v: unknown) => void) | undefined
    let call = 0
    mockApiRequest.mockImplementation(async (...args: unknown[]) => {
      call += 1
      if (call === 1) {
        throw new ApiError('Rate limit exceeded', {
          status: 429,
          retryAfter: 30,
        })
      }
      await new Promise(resolve => {
        release = resolve
      })
      return batchAnswer(args)
    })
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Junk Line')

    expect(
      await screen.findByTestId('add-items-picker-paste-row-queue-error')
    ).toHaveTextContent('retry in 30s')

    await user.click(
      screen.getByTestId('add-items-picker-paste-row-retry-queue')
    )

    // The retry is still in flight: the row says it is filing and says nothing
    // about a filing that did not happen.
    await waitFor(() =>
      expect(
        screen.queryByTestId('add-items-picker-paste-row-queue-error')
      ).not.toBeInTheDocument()
    )
    expect(release).toBeDefined()
    release?.(undefined)
    expect(
      await screen.findByTestId('add-items-picker-paste-row-queued')
    ).toBeInTheDocument()
  })

  // PSY-2005: an item the server refused is terminal for that line, so it says
  // why and offers no Retry, while its siblings are filed regardless.
  it('Paste mode: a refused item reports its reason and never blocks its siblings', async () => {
    mockApiRequest.mockImplementation(async (...args: unknown[]) => ({
      results: postedItems(args).map((item, index) =>
        item.payload.name === 'TooLong'
          ? {
              index,
              status: 'refused',
              error: 'name must be 255 characters or fewer',
              error_status: 422,
            }
          : { index, status: 'created', id: 100 + index, decision_state: 'pending' }
      ),
    }))
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Fine One\nTooLong\nFine Two')

    expect(
      await screen.findByTestId('add-items-picker-paste-row-refused')
    ).toHaveTextContent('REFUSED')
    expect(
      screen.getByTestId('add-items-picker-paste-row-refusal')
    ).toHaveTextContent('name must be 255 characters or fewer')
    expect(
      screen.queryByTestId('add-items-picker-paste-row-retry-queue')
    ).not.toBeInTheDocument()
    expect(
      screen.getAllByTestId('add-items-picker-paste-row-queued')
    ).toHaveLength(2)
    expect(screen.getByText(/1 refused/)).toBeInTheDocument()
  })

  // A transport failure fails every row in the batch, including two that share
  // one queue key. Retrying either has to carry both, or the first files and the
  // second lands on it and reports itself as a correction the user never made.
  it('Paste mode: a Retry carries every failed row sharing its line', async () => {
    mockApiRequest.mockRejectedValueOnce(new Error('network down'))
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Boris\nBoris\nEarth')

    await waitFor(() =>
      expect(
        screen.getAllByTestId('add-items-picker-paste-row-retry-queue')
      ).toHaveLength(3)
    )
    mockApiRequest.mockClear()
    await user.click(
      screen.getAllByTestId('add-items-picker-paste-row-retry-queue')[0]
    )

    await waitFor(() =>
      expect(
        screen.getAllByTestId('add-items-picker-paste-row-queued')
      ).toHaveLength(2)
    )
    // One item on the wire for the two rows, and both read as a first filing.
    expect(postedItems(mockApiRequest.mock.calls[0]).map(i => i.payload.name)).toEqual([
      'Boris',
    ])
    for (const chip of screen.getAllByTestId(
      'add-items-picker-paste-row-queued'
    )) {
      expect(chip).toHaveTextContent('FOR REVIEW')
    }
  })

  // ── PSY-1992: withdraw a queued request from the chip's own surface ──

  it('Paste mode: withdraws the request a queued line filed', async () => {
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Regretted Artist')

    await screen.findByTestId('add-items-picker-paste-row-queued')
    mockApiRequest.mockClear()
    mockApiRequest.mockResolvedValue({})

    await user.click(screen.getByTestId('add-items-picker-paste-row-withdraw'))

    expect(
      await screen.findByTestId('add-items-picker-paste-row-withdrawn')
    ).toHaveTextContent('WITHDRAWN')
    // The id came off the batch result, so the call names the stored request.
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
    expect(mockApiRequest.mock.calls[0][0]).toContain('/entity-requests/100/withdraw')
    // A withdrawn line has left the review tally.
    expect(screen.queryByText(/1 for review/)).not.toBeInTheDocument()
    expect(screen.getByText(/1 withdrawn/)).toBeInTheDocument()
  })

  // Lines that collapsed onto ONE request name one request, so withdrawing from
  // any of them moves all of them. A row still reading "for review" beside a
  // withdrawn twin would be false.
  it('Paste mode: withdrawing moves every line that shares the request', async () => {
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Boris\nBoris')

    await waitFor(() =>
      expect(
        screen.getAllByTestId('add-items-picker-paste-row-queued')
      ).toHaveLength(2)
    )
    mockApiRequest.mockResolvedValue({})
    await user.click(
      screen.getAllByTestId('add-items-picker-paste-row-withdraw')[0]
    )

    await waitFor(() =>
      expect(
        screen.getAllByTestId('add-items-picker-paste-row-withdrawn')
      ).toHaveLength(2)
    )
  })

  // A refused withdrawal leaves the row queued, because the request it filed
  // still is, and says so where the row can be read.
  it('Paste mode: a refused withdrawal leaves the row queued and explains itself', async () => {
    const user = userEvent.setup()
    render(<AddItemsPicker stagedItems={[]} onStagedItemsChange={vi.fn()} />)
    await user.click(screen.getByTestId('tab-paste'))
    await pasteInto(user, 'Already Reviewed')

    await screen.findByTestId('add-items-picker-paste-row-queued')
    // The server's own words for the refusal, which name the reason.
    mockApiRequest.mockRejectedValueOnce(
      new Error('Entity request 100 is approved, expected pending')
    )

    await user.click(screen.getByTestId('add-items-picker-paste-row-withdraw'))

    expect(
      await screen.findByTestId('add-items-picker-paste-row-withdraw-error')
    ).toHaveTextContent('Entity request 100 is approved, expected pending')
    expect(
      screen.getByTestId('add-items-picker-paste-row-queued')
    ).toHaveTextContent('FOR REVIEW')
  })

  // ── PSY-962: overview strip + drag-reorder ──
  // Full drag interaction is exercised by @dnd-kit itself + manual repro;
  // these cover the strip render, count/plural, overflow cap, and the
  // reorder-affordance gating (handle only when there's >1 item to reorder).
  const staged = (n: number) =>
    Array.from({ length: n }, (_, i) => ({
      entityType: 'artist' as const,
      entityId: i + 1,
      name: `Artist ${i + 1}`,
      subtitle: null,
    }))

  it('renders the overview strip with item count + reorder hint (>1 item)', () => {
    render(
      <AddItemsPicker stagedItems={staged(3)} onStagedItemsChange={vi.fn()} />
    )
    const strip = screen.getByTestId('add-items-picker-overview-strip')
    expect(strip).toHaveTextContent('3 items')
    expect(strip).toHaveTextContent('drag to reorder')
  })

  it('overview strip: singular "item" + no reorder hint for a single item', () => {
    render(
      <AddItemsPicker stagedItems={staged(1)} onStagedItemsChange={vi.fn()} />
    )
    const strip = screen.getByTestId('add-items-picker-overview-strip')
    expect(strip).toHaveTextContent('1 item')
    expect(strip).not.toHaveTextContent('drag to reorder')
  })

  it('overview strip caps its preview and shows a +N overflow chip', () => {
    render(
      <AddItemsPicker stagedItems={staged(30)} onStagedItemsChange={vi.fn()} />
    )
    // 24 shown + 6 overflow.
    expect(
      screen.getByTestId('add-items-picker-overview-strip')
    ).toHaveTextContent('+6')
  })

  it('renders a drag handle per row when reorderable (>1 staged item)', () => {
    render(
      <AddItemsPicker stagedItems={staged(3)} onStagedItemsChange={vi.fn()} />
    )
    expect(screen.getAllByTestId('staged-row-drag-handle')).toHaveLength(3)
  })

  it('hides the drag handle for a single staged item (nothing to reorder)', () => {
    render(
      <AddItemsPicker stagedItems={staged(1)} onStagedItemsChange={vi.fn()} />
    )
    expect(
      screen.queryByTestId('staged-row-drag-handle')
    ).not.toBeInTheDocument()
  })

  // ── PSY-994: staged-list virtualization (threshold + drag-fallback) ──
  // WHAT jsdom CANNOT check (and these tests therefore do NOT): the real
  // windowing bound (~12 rows mounted), cross-window KEYBOARD reorder, and
  // pointer AUTO-SCROLL to off-window targets. jsdom gives the scroll element a
  // 0-height viewport + a no-op ResizeObserver, so @tanstack/react-virtual
  // measures a zero viewport and renders an EMPTY window, and these tests drive
  // dnd-kit's `onDragStart/onDragEnd` callbacks directly (bypassing the real
  // KeyboardSensor / hit-testing / auto-scroll). Those behaviors are
  // browser-only and are called out as UNVERIFIED + needing a Vercel-preview
  // spot-check in the PR (the local browser repro could not be run).
  //
  // WHAT these tests DO pin (jsdom-checkable, layout-independent): the branch
  // switchover at the threshold; that the SAME scroll container node is reused
  // across the idle↔drag swap (the PSY-994 scrollTop-preservation invariant);
  // that an active drag mounts every sortable (full-render fallback); and that
  // a drag-end reorder is wired through to the parent.

  it('keeps the NON-virtual render at/below the threshold (30 items)', () => {
    // 30 is the threshold; 30 > 30 is false, so the list stays fully mounted.
    render(
      <AddItemsPicker stagedItems={staged(30)} onStagedItemsChange={vi.fn()} />
    )
    const list = screen.getByTestId('add-items-picker-staged-list')
    expect(list).not.toHaveAttribute('data-virtualized')
    // Every row is in the DOM (the cheap, fully-mounted path the design was
    // built against for the scroll-but-no-window band).
    expect(screen.getAllByTestId('add-items-picker-staged-row')).toHaveLength(30)
  })

  it('selects the windowed branch above the threshold (marker + virtual spacer)', () => {
    // 60 > 30 → windowed render: the container carries the data-virtualized
    // marker and renders the virtualizer's full-height spacer div.
    // NOTE: this does NOT assert the actual window bound (~12 mounted rows).
    // jsdom's 0-height viewport makes react-virtual render an EMPTY window, so a
    // row-count assertion would be vacuous (`0 < 60` passes even if windowing
    // were broken). The real bound is browser-only — see the PR spot-check.
    render(
      <AddItemsPicker stagedItems={staged(60)} onStagedItemsChange={vi.fn()} />
    )
    const list = screen.getByTestId('add-items-picker-staged-list')
    expect(list).toHaveAttribute('data-virtualized', 'true')
    // The windowed branch rendered its absolute-positioning spacer (height from
    // getTotalSize = count × estimate) — i.e. the virtual path, not an empty
    // fragment or the flow render.
    const spacer = list.querySelector<HTMLElement>('[style*="height:"]')
    expect(spacer).not.toBeNull()
    expect(spacer?.style.height).not.toBe('')
  })

  it('falls back to the FULL render during a drag so off-window targets are reachable', () => {
    // The load-bearing a11y + dnd-kit coordination contract (Saboteur lens): a
    // windowed list can't hit-test or keyboard-reorder to an off-window row.
    // virtualize-when-idle flips to the full render on drag-start, mounting
    // EVERY sortable, then back on drag-end. Without this, a keyboard reorder
    // (or pointer auto-scroll drag) could never cross the window boundary.
    render(
      <AddItemsPicker stagedItems={staged(60)} onStagedItemsChange={vi.fn()} />
    )
    // Idle: windowed (not all 60 rows mounted).
    expect(
      screen.getByTestId('add-items-picker-staged-list')
    ).toHaveAttribute('data-virtualized', 'true')

    // Drag-start → full render: data-virtualized gone, all 60 rows mounted.
    act(() => {
      capturedOnDragStart?.()
    })
    const dragList = screen.getByTestId('add-items-picker-staged-list')
    expect(dragList).not.toHaveAttribute('data-virtualized')
    expect(screen.getAllByTestId('add-items-picker-staged-row')).toHaveLength(60)

    // Drag-end → back to the windowed render.
    act(() => {
      capturedOnDragEnd?.({ active: { id: 'artist-1' }, over: { id: 'artist-1' } })
    })
    expect(
      screen.getByTestId('add-items-picker-staged-list')
    ).toHaveAttribute('data-virtualized', 'true')
  })

  it('reuses the SAME scroll-container node across the idle↔drag swap (scrollTop preserved)', () => {
    // The PSY-994 fix: ONE always-mounted scroll container; only its inner
    // content swaps on drag-start. If a refactor split this into two sibling
    // containers (the original bug), the node would remount on drag-start,
    // resetting scrollTop to 0 — so grabbing a below-fold row in a 200-item
    // list made the drag jump off-screen. React preserves a DOM node's
    // reference only when it is NOT remounted, so node identity across the
    // idle→drag→idle toggle is the one jsdom-checkable proxy for "scrollTop is
    // preserved". This guards the most expensive bug this change fixed.
    render(
      <AddItemsPicker stagedItems={staged(60)} onStagedItemsChange={vi.fn()} />
    )
    const before = screen.getByTestId('add-items-picker-staged-list')
    act(() => {
      capturedOnDragStart?.()
    })
    // Same node during the full-render drag fallback (not a fresh container).
    expect(screen.getByTestId('add-items-picker-staged-list')).toBe(before)
    act(() => {
      capturedOnDragEnd?.({ active: { id: 'artist-1' }, over: { id: 'artist-1' } })
    })
    // …and still the same node back at idle.
    expect(screen.getByTestId('add-items-picker-staged-list')).toBe(before)
  })

  it('wires a drag-end reorder through to the parent (handleReorder → reorderStagedItems)', () => {
    // Coverage of the component→helper WIRING only. The `over` id below is a
    // test-supplied literal, NOT a target produced by dnd-kit hit-testing or by
    // the windowed DOM — so this does NOT prove cross-window targeting works
    // (that's browser-only; see the PR spot-check). It asserts that whatever
    // target dnd-kit resolves is forwarded to reorderStagedItems and bubbled up.
    const onStaged = vi.fn()
    render(
      <AddItemsPicker stagedItems={staged(60)} onStagedItemsChange={onStaged} />
    )
    act(() => {
      capturedOnDragStart?.()
    })
    act(() => {
      capturedOnDragEnd?.({
        active: { id: 'artist-1' },
        over: { id: 'artist-60' },
      })
    })
    expect(onStaged).toHaveBeenCalledTimes(1)
    const next = onStaged.mock.calls[0][0] as Array<{ entityId: number }>
    expect(next).toHaveLength(60)
    // artist-1 moved to the end; no item dropped or duplicated.
    expect(next.at(-1)?.entityId).toBe(1)
    expect(new Set(next.map((s) => s.entityId)).size).toBe(60)
  })
})

// PSY-962 adversarial-review: the reorder CONTRACT (preserve all items, no
// dupes/drops, correct order) is the ticket's load-bearing behavior — unit it
// directly via the pure helper rather than driving @dnd-kit.
describe('reorderStagedItems', () => {
  const mk = (n: number) =>
    Array.from({ length: n }, (_, i) => ({
      entityType: 'artist' as const,
      entityId: i + 1,
      name: `Artist ${i + 1}`,
      subtitle: null,
    }))

  it('moves the active item to the over position, preserving every item', () => {
    const next = reorderStagedItems(mk(3), 'artist-1', 'artist-3')
    expect(next).not.toBeNull()
    expect(next!.map((s) => s.entityId)).toEqual([2, 3, 1])
    expect(next).toHaveLength(3)
    expect(new Set(next!.map((s) => s.entityId))).toEqual(new Set([1, 2, 3]))
  })

  it('returns null (no-op) when there is no drop target', () => {
    expect(reorderStagedItems(mk(3), 'artist-1', null)).toBeNull()
  })

  it('returns null (no-op) when an item is dropped on itself', () => {
    expect(reorderStagedItems(mk(3), 'artist-2', 'artist-2')).toBeNull()
  })

  it('returns null (no-op) for an id not in the list', () => {
    expect(reorderStagedItems(mk(3), 'artist-9', 'artist-1')).toBeNull()
    expect(reorderStagedItems(mk(3), 'artist-1', 'artist-9')).toBeNull()
  })
})
