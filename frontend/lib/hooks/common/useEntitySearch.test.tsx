import { describe, it, expect, vi, beforeEach } from 'vitest'
import { renderHook, waitFor } from '@testing-library/react'
import { createWrapper } from '@/test/utils'

// Mock apiRequest
const mockApiRequest = vi.fn()
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
  API_ENDPOINTS: {
    TAGS: {
      SEARCH: '/api/tags/search',
    },
  },
}))

// Mock use-debounce to return the value immediately for testing
vi.mock('use-debounce', () => ({
  useDebounce: (value: string) => [value],
}))

import { useEntitySearch } from './useEntitySearch'

describe('useEntitySearch', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    // Default: all endpoints return empty
    mockApiRequest.mockResolvedValue({ artists: [], venues: [], shows: [], releases: [], labels: [], festivals: [], tags: [], count: 0 })
  })

  it('should not fetch when query is less than 2 characters', () => {
    const { result } = renderHook(
      () => useEntitySearch({ query: 'a' }),
      { wrapper: createWrapper() }
    )

    expect(result.current.totalResults).toBe(0)
    expect(mockApiRequest).not.toHaveBeenCalled()
  })

  it('should not fetch when query is empty', () => {
    const { result } = renderHook(
      () => useEntitySearch({ query: '' }),
      { wrapper: createWrapper() }
    )

    expect(result.current.totalResults).toBe(0)
    expect(mockApiRequest).not.toHaveBeenCalled()
  })

  it('should not fetch when disabled', () => {
    renderHook(
      () => useEntitySearch({ query: 'test', enabled: false }),
      { wrapper: createWrapper() }
    )

    expect(mockApiRequest).not.toHaveBeenCalled()
  })

  it('should fetch all 7 entity types when query is 2+ characters', async () => {
    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/artists/search')) {
        return Promise.resolve({
          artists: [{ id: 1, slug: 'the-growlers', name: 'The Growlers', city: 'Dana Point', state: 'CA' }],
          count: 1,
        })
      }
      if (url.includes('/venues/search')) {
        return Promise.resolve({ venues: [], count: 0 })
      }
      if (url.includes('/shows/search')) {
        return Promise.resolve({ shows: [], count: 0 })
      }
      if (url.includes('/releases/search')) {
        return Promise.resolve({ releases: [], count: 0 })
      }
      if (url.includes('/labels/search')) {
        return Promise.resolve({ labels: [], count: 0 })
      }
      if (url.includes('/festivals/search')) {
        return Promise.resolve({ festivals: [], count: 0 })
      }
      if (url.includes('/tags/search')) {
        return Promise.resolve({ tags: [] })
      }
      return Promise.resolve({ count: 0 })
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'growlers' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.totalResults).toBe(1)
    })

    // All 7 endpoints should be called (PSY-372: shows added)
    expect(mockApiRequest).toHaveBeenCalledTimes(7)
    expect(mockApiRequest).toHaveBeenCalledWith(expect.stringContaining('/artists/search?q=growlers'))
    expect(mockApiRequest).toHaveBeenCalledWith(expect.stringContaining('/venues/search?q=growlers'))
    expect(mockApiRequest).toHaveBeenCalledWith(expect.stringContaining('/shows/search?q=growlers'))
    expect(mockApiRequest).toHaveBeenCalledWith(expect.stringContaining('/releases/search?q=growlers'))
    expect(mockApiRequest).toHaveBeenCalledWith(expect.stringContaining('/labels/search?q=growlers'))
    expect(mockApiRequest).toHaveBeenCalledWith(expect.stringContaining('/festivals/search?q=growlers'))
    expect(mockApiRequest).toHaveBeenCalledWith(expect.stringContaining('/tags/search?q=growlers'))
  })

  it('should map tag results correctly', async () => {
    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/tags/search')) {
        return Promise.resolve({
          tags: [
            { id: 1, slug: 'post-punk', name: 'Post-Punk', category: 'genre', usage_count: 42 },
            { id: 2, slug: 'phoenix', name: 'Phoenix', category: 'locale', usage_count: 15 },
          ],
        })
      }
      return Promise.resolve({ artists: [], venues: [], releases: [], labels: [], festivals: [], count: 0 })
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'post' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.data?.tags.length).toBe(2)
    })

    const tags = result.current.data!.tags
    expect(tags[0]).toEqual({
      id: 1,
      slug: 'post-punk',
      name: 'Post-Punk',
      subtitle: 'Genre',
      entityType: 'tag',
      href: '/tags/post-punk',
    })
    expect(tags[1]).toEqual({
      id: 2,
      slug: 'phoenix',
      name: 'Phoenix',
      subtitle: 'Locale',
      entityType: 'tag',
      href: '/tags/phoenix',
    })
  })

  it('should map artist results correctly', async () => {
    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/artists/search')) {
        return Promise.resolve({
          artists: [
            { id: 1, slug: 'the-growlers', name: 'The Growlers', city: 'Dana Point', state: 'CA' },
            { id: 2, slug: 'eraser', name: 'Eraser', city: null, state: null },
          ],
          count: 2,
        })
      }
      return Promise.resolve({ venues: [], releases: [], labels: [], festivals: [], tags: [], count: 0 })
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'test' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.data?.artists.length).toBe(2)
    })

    const artists = result.current.data!.artists
    expect(artists[0]).toEqual({
      id: 1,
      slug: 'the-growlers',
      name: 'The Growlers',
      subtitle: 'Dana Point, CA',
      entityType: 'artist',
      href: '/artists/the-growlers',
    })
    expect(artists[1]).toEqual({
      id: 2,
      slug: 'eraser',
      name: 'Eraser',
      subtitle: null,
      entityType: 'artist',
      href: '/artists/eraser',
    })
  })

  it('should map venue results correctly', async () => {
    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/venues/search')) {
        return Promise.resolve({
          venues: [{ id: 10, slug: 'crescent-ballroom', name: 'Crescent Ballroom', city: 'Phoenix', state: 'AZ' }],
          count: 1,
        })
      }
      return Promise.resolve({ artists: [], releases: [], labels: [], festivals: [], tags: [], count: 0 })
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'crescent' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.data?.venues.length).toBe(1)
    })

    expect(result.current.data!.venues[0]).toEqual({
      id: 10,
      slug: 'crescent-ballroom',
      name: 'Crescent Ballroom',
      subtitle: 'Phoenix, AZ',
      entityType: 'venue',
      href: '/venues/crescent-ballroom',
    })
  })

  it('should map release results correctly', async () => {
    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/releases/search')) {
        return Promise.resolve({
          releases: [{ id: 5, slug: 'nevermind', title: 'Nevermind', release_type: 'album', release_year: 1991 }],
          count: 1,
        })
      }
      return Promise.resolve({ artists: [], venues: [], labels: [], festivals: [], tags: [], count: 0 })
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'nevermind' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.data?.releases.length).toBe(1)
    })

    expect(result.current.data!.releases[0]).toEqual({
      id: 5,
      slug: 'nevermind',
      name: 'Nevermind',
      subtitle: 'album · 1991',
      entityType: 'release',
      href: '/releases/nevermind',
    })
  })

  it('should map label results correctly', async () => {
    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/labels/search')) {
        return Promise.resolve({
          labels: [{ id: 3, slug: 'sub-pop', name: 'Sub Pop', city: 'Seattle', state: 'WA' }],
          count: 1,
        })
      }
      return Promise.resolve({ artists: [], venues: [], releases: [], festivals: [], tags: [], count: 0 })
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'sub pop' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.data?.labels.length).toBe(1)
    })

    expect(result.current.data!.labels[0]).toEqual({
      id: 3,
      slug: 'sub-pop',
      name: 'Sub Pop',
      subtitle: 'Seattle, WA',
      entityType: 'label',
      href: '/labels/sub-pop',
    })
  })

  // PSY-372: shows surface alongside the other entity types now that the
  // /shows/search endpoint exists (PSY-520). Label format = "{Headliner} @
  // {Venue} · {Date}" goes into `name`; subtitle is null.
  it('should map show results correctly', async () => {
    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/shows/search')) {
        return Promise.resolve({
          shows: [
            {
              id: 42,
              slug: 'faetooth-valley-bar-2026-04-15',
              title: 'Faetooth at Valley Bar',
              headliner_name: 'Faetooth',
              venue_name: 'Valley Bar',
              event_date: '2026-04-15T03:00:00Z',
            },
          ],
          count: 1,
        })
      }
      return Promise.resolve({ artists: [], venues: [], releases: [], labels: [], festivals: [], tags: [], count: 0 })
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'faetooth' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.data?.shows.length).toBe(1)
    })

    const show = result.current.data!.shows[0]
    expect(show.id).toBe(42)
    expect(show.slug).toBe('faetooth-valley-bar-2026-04-15')
    expect(show.entityType).toBe('show')
    expect(show.href).toBe('/shows/faetooth-valley-bar-2026-04-15')
    expect(show.subtitle).toBeNull()
    // Label format: "{Headliner} @ {Venue} · {Date}". The exact rendered
    // date depends on the test environment's locale/TZ; assert structure
    // (headliner, separator, venue, separator, year) instead of full equality
    // so the test stays stable across CI timezones.
    expect(show.name).toContain('Faetooth')
    expect(show.name).toContain('@ Valley Bar')
    expect(show.name).toContain('·')
    expect(show.name).toContain('2026')
  })

  it('should fall back gracefully when show fields are sparse', async () => {
    // Defensive: a row with no headliner / venue should still render
    // something meaningful in the dropdown (the title or date) rather than
    // an empty string or orphan separator.
    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/shows/search')) {
        return Promise.resolve({
          shows: [
            {
              id: 7,
              slug: 'fallback-show',
              title: 'Fallback Title',
              headliner_name: '',
              venue_name: '',
              event_date: '2026-04-15T03:00:00Z',
            },
          ],
          count: 1,
        })
      }
      return Promise.resolve({ artists: [], venues: [], releases: [], labels: [], festivals: [], tags: [], count: 0 })
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'fallback' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.data?.shows.length).toBe(1)
    })

    const show = result.current.data!.shows[0]
    // With no headliner the title names the show.
    expect(show.name).toMatch(/^Fallback Title · .*2026/)
    // No orphan "@ " or trailing " · ".
    expect(show.name).not.toMatch(/^@/)
    expect(show.name).not.toMatch(/·\s*$/)
  })

  it('should map festival results correctly', async () => {
    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/festivals/search')) {
        return Promise.resolve({
          festivals: [{ id: 7, slug: 'm3f-2026', name: 'M3F 2026', city: 'Phoenix', state: 'AZ', edition_year: 2026 }],
          count: 1,
        })
      }
      return Promise.resolve({ artists: [], venues: [], releases: [], labels: [], tags: [], count: 0 })
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'm3f' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.data?.festivals.length).toBe(1)
    })

    expect(result.current.data!.festivals[0]).toEqual({
      id: 7,
      slug: 'm3f-2026',
      name: 'M3F 2026',
      subtitle: 'Phoenix, AZ · 2026',
      entityType: 'festival',
      href: '/festivals/m3f-2026',
    })
  })

  it('should limit results to 5 per type', async () => {
    const manyArtists = Array.from({ length: 10 }, (_, i) => ({
      id: i + 1,
      slug: `artist-${i + 1}`,
      name: `Artist ${i + 1}`,
      city: null as string | null,
      state: null as string | null,
    }))

    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/artists/search')) {
        return Promise.resolve({ artists: manyArtists, count: 10 })
      }
      return Promise.resolve({ venues: [], releases: [], labels: [], festivals: [], tags: [], count: 0 })
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'artist' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.data?.artists.length).toBe(5)
    })
  })

  it('should handle individual endpoint failures gracefully', async () => {
    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/artists/search')) {
        return Promise.reject(new Error('Network error'))
      }
      if (url.includes('/venues/search')) {
        return Promise.resolve({
          venues: [{ id: 1, slug: 'test-venue', name: 'Test Venue', city: 'Phoenix', state: 'AZ' }],
          count: 1,
        })
      }
      return Promise.resolve({ releases: [], labels: [], festivals: [], tags: [], count: 0 })
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'test' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.totalResults).toBe(1)
    })

    // Artists should be empty (failed), venues should have results
    expect(result.current.data!.artists).toEqual([])
    expect(result.current.data!.venues.length).toBe(1)
    // PSY-725: only ONE endpoint failed — searchError must remain false so
    // the partial-failure path still renders "no/some results" not "outage".
    expect(result.current.searchError).toBe(false)
  })

  // PSY-725: when every backing endpoint rejects we used to swallow the
  // failures and return an empty result set — indistinguishable from "no
  // matches" in the UI, so users retyped against a dead backend. The hook
  // now exposes `searchError` as an explicit total-outage flag that
  // consumers translate into a banner.
  it('should set searchError when ALL endpoints fail', async () => {
    mockApiRequest.mockImplementation(() => Promise.reject(new Error('Backend down')))

    const { result } = renderHook(
      () => useEntitySearch({ query: 'anything' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.searchError).toBe(true)
    })

    // All 7 endpoints should have been attempted.
    expect(mockApiRequest).toHaveBeenCalledTimes(7)
    // Results stay empty (the partial-failure resilience still applies —
    // we don't blow up the hook, we just signal the outage).
    expect(result.current.totalResults).toBe(0)
    expect(result.current.data!.artists).toEqual([])
    expect(result.current.data!.tags).toEqual([])
  })

  // The mirror-image case — every endpoint resolved with zero rows — must
  // NOT set searchError. Otherwise legitimately empty queries would
  // surface an outage banner.
  it('should NOT set searchError when all endpoints succeed with empty results', async () => {
    mockApiRequest.mockResolvedValue({
      artists: [], venues: [], shows: [], releases: [], labels: [], festivals: [], tags: [], count: 0,
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'no-matches-anywhere' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(mockApiRequest).toHaveBeenCalledTimes(7)
    })

    expect(result.current.searchError).toBe(false)
    expect(result.current.totalResults).toBe(0)
  })

  // 6 failures + 1 success must NOT trigger the outage flag — the partial
  // result is still usable. Only the truly-all-failed case flips the bit.
  it('should NOT set searchError when 6 of 7 endpoints fail', async () => {
    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/tags/search')) {
        return Promise.resolve({ tags: [{ id: 1, slug: 'doom', name: 'doom', category: 'genre', usage_count: 1, is_official: false }] })
      }
      return Promise.reject(new Error('Backend down'))
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'doom' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.data?.tags.length).toBe(1)
    })

    expect(result.current.searchError).toBe(false)
    expect(result.current.totalResults).toBe(1)
  })

  it('should calculate totalResults across all entity types', async () => {
    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/artists/search')) {
        return Promise.resolve({
          artists: [{ id: 1, slug: 'a1', name: 'Artist 1' }],
          count: 1,
        })
      }
      if (url.includes('/venues/search')) {
        return Promise.resolve({
          venues: [{ id: 2, slug: 'v1', name: 'Venue 1', city: 'Phoenix', state: 'AZ' }],
          count: 1,
        })
      }
      if (url.includes('/releases/search')) {
        return Promise.resolve({
          releases: [
            { id: 3, slug: 'r1', title: 'Release 1' },
            { id: 4, slug: 'r2', title: 'Release 2' },
          ],
          count: 2,
        })
      }
      return Promise.resolve({ labels: [], festivals: [], tags: [], count: 0 })
    })

    const { result } = renderHook(
      () => useEntitySearch({ query: 'test' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(result.current.totalResults).toBe(4) // 1 artist + 1 venue + 2 releases
    })
  })

  it('should trim whitespace from query', async () => {
    mockApiRequest.mockResolvedValue({ artists: [], venues: [], releases: [], labels: [], festivals: [], tags: [], count: 0 })

    renderHook(
      () => useEntitySearch({ query: '  ab  ' }),
      { wrapper: createWrapper() }
    )

    await waitFor(() => {
      expect(mockApiRequest).toHaveBeenCalled()
    })

    // Should search for "ab" (trimmed)
    expect(mockApiRequest).toHaveBeenCalledWith(expect.stringContaining('q=ab'))
  })

  it('should not fetch when trimmed query is less than 2 characters', () => {
    renderHook(
      () => useEntitySearch({ query: '  a  ' }),
      { wrapper: createWrapper() }
    )

    expect(mockApiRequest).not.toHaveBeenCalled()
  })
})

describe('useEntitySearch: radio', () => {
  const wfmu = {
    id: 8,
    slug: 'wfmu',
    name: 'WFMU',
    city: 'Jersey City',
    state: 'NJ',
    logo_url: null,
    broadcast_type: 'both',
    frequency_mhz: 91.1,
    network: { slug: 'wfmu', name: 'WFMU', is_flagship: true },
  }
  const wake = {
    id: 21,
    slug: 'wake',
    name: 'Wake',
    host_name: 'Clay Pigeon',
    station_id: 8,
    station_slug: 'wfmu',
    station_name: 'WFMU',
    lifecycle_state: 'active',
    episode_count: 40,
    latest_air_date: '2026-12-18',
    image_url: null,
  }

  /** Every entity endpoint answers empty; the radio endpoint answers `radio`. */
  function answerRadio(radio: unknown) {
    mockApiRequest.mockImplementation((url: string) =>
      Promise.resolve(
        url.includes('/radio/search')
          ? radio
          : { artists: [], venues: [], shows: [], releases: [], labels: [], festivals: [], tags: [], count: 0 }
      )
    )
  }

  function searchRadio(query: string) {
    return renderHook(() => useEntitySearch({ query, includeRadio: true }), {
      wrapper: createWrapper(),
    })
  }

  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('does not ask for radio unless told to', async () => {
    answerRadio({ stations: [wfmu], shows: [wake] })

    const { result } = renderHook(() => useEntitySearch({ query: 'wfmu' }), {
      wrapper: createWrapper(),
    })

    await waitFor(() => {
      expect(mockApiRequest).toHaveBeenCalledTimes(7)
    })
    expect(mockApiRequest).not.toHaveBeenCalledWith(
      expect.stringContaining('/radio/search')
    )
    expect(result.current.radio).toEqual([])
    expect(result.current.totalResults).toBe(0)
  })

  it('asks for five rows a list and puts stations above shows', async () => {
    answerRadio({ stations: [wfmu], shows: [wake] })

    const { result } = searchRadio('wfmu')

    await waitFor(() => {
      expect(result.current.radio).toHaveLength(2)
    })
    expect(mockApiRequest).toHaveBeenCalledTimes(8)
    expect(mockApiRequest).toHaveBeenCalledWith(
      expect.stringContaining('/radio/search?q=wfmu&limit=5')
    )
    expect(result.current.radio).toEqual([
      {
        kind: 'station',
        id: 8,
        name: 'WFMU',
        hostName: null,
        subtitle: 'Station · Jersey City, NJ',
        href: '/radio/wfmu',
      },
      {
        kind: 'show',
        id: 21,
        name: 'Wake',
        hostName: 'Clay Pigeon',
        subtitle: 'WFMU',
        href: '/radio/wfmu/wake',
      },
    ])
    expect(result.current.totalResults).toBe(2)
  })

  it('keeps the order the endpoint ranked the shows in', async () => {
    answerRadio({
      stations: [],
      shows: [
        { ...wake, id: 1, slug: 'barbie-and-ken', name: 'Barbie and Ken' },
        { ...wake, id: 2, slug: 'ken', name: 'Ken' },
      ],
    })

    const { result } = searchRadio('ken')

    await waitFor(() => {
      expect(result.current.radio).toHaveLength(2)
    })
    expect(result.current.radio.map(row => row.name)).toEqual([
      'Barbie and Ken',
      'Ken',
    ])
  })

  it.each([
    ['a station with no network', { ...wfmu, slug: 'nts-radio', name: 'NTS Radio', city: 'London', state: null, network: null }, 'Station · London', '/radio/nts-radio'],
    ['a station with no place stored', { ...wfmu, slug: 'kexp', name: 'KEXP', city: null, state: null, network: null }, 'Station', '/radio/kexp'],
    [
      "a network's channel that is not its flagship",
      { ...wfmu, slug: 'wfmu-drummer', name: 'Give the Drummer Radio', network: { slug: 'wfmu', name: 'WFMU', is_flagship: false } },
      'Channel · WFMU',
      '/radio/wfmu/channel/drummer',
    ],
  ])('describes %s', async (_case, station, subtitle, href) => {
    answerRadio({ stations: [station], shows: [] })

    const { result } = searchRadio('radio')

    await waitFor(() => {
      expect(result.current.radio).toHaveLength(1)
    })
    expect(result.current.radio[0]).toMatchObject({ kind: 'station', subtitle, href })
  })

  it.each([
    ['dormant', 'Inactive · WFMU'],
    ['retired', 'Inactive · WFMU'],
    ['active', 'WFMU'],
  ])('marks a %s show as "%s"', async (lifecycle_state, subtitle) => {
    answerRadio({ stations: [], shows: [{ ...wake, lifecycle_state }] })

    const { result } = searchRadio('wake')

    await waitFor(() => {
      expect(result.current.radio).toHaveLength(1)
    })
    expect(result.current.radio[0].subtitle).toBe(subtitle)
  })

  it.each([[null], [''], ['   ']])('treats the host %j as no host', async host_name => {
    answerRadio({ stations: [], shows: [{ ...wake, host_name }] })

    const { result } = searchRadio('wake')

    await waitFor(() => {
      expect(result.current.radio).toHaveLength(1)
    })
    expect(result.current.radio[0].hostName).toBeNull()
  })

  it('reads null lists as empty', async () => {
    answerRadio({ stations: null, shows: null })

    const { result } = searchRadio('wake')

    await waitFor(() => {
      expect(mockApiRequest).toHaveBeenCalledTimes(8)
    })
    expect(result.current.radio).toEqual([])
    expect(result.current.searchError).toBe(false)
  })

  it('keeps the other results when only the radio request fails', async () => {
    mockApiRequest.mockImplementation((url: string) => {
      if (url.includes('/radio/search')) return Promise.reject(new Error('down'))
      if (url.includes('/artists/search')) {
        return Promise.resolve({ artists: [{ id: 1, slug: 'wake', name: 'Wake' }], count: 1 })
      }
      return Promise.resolve({ venues: [], shows: [], releases: [], labels: [], festivals: [], tags: [], count: 0 })
    })

    const { result } = searchRadio('wake')

    await waitFor(() => {
      expect(result.current.data.artists).toHaveLength(1)
    })
    expect(result.current.radio).toEqual([])
    expect(result.current.searchError).toBe(false)
  })

  it('does not call it an outage when radio alone answers', async () => {
    mockApiRequest.mockImplementation((url: string) =>
      url.includes('/radio/search')
        ? Promise.resolve({ stations: [wfmu], shows: [] })
        : Promise.reject(new Error('down'))
    )

    const { result } = searchRadio('wfmu')

    await waitFor(() => {
      expect(result.current.radio).toHaveLength(1)
    })
    expect(result.current.searchError).toBe(false)
  })

  it('calls it an outage when all eight requests fail', async () => {
    mockApiRequest.mockImplementation(() => Promise.reject(new Error('down')))

    const { result } = searchRadio('wfmu')

    await waitFor(() => {
      expect(result.current.searchError).toBe(true)
    })
    expect(mockApiRequest).toHaveBeenCalledTimes(8)
    expect(result.current.radio).toEqual([])
  })
})
