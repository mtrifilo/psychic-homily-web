import { describe, it, expect, vi, beforeEach } from 'vitest'
import { useState } from 'react'
import { render, screen } from '@testing-library/react'
import { STATION_PLAYLISTS_ANCHOR } from '@/features/radio/components/StationGraph'

// Control the station fetch; stub the heavy child components (they own their own
// data + canvas and aren't under test here).
const mockUseRadioStation = vi.fn()
vi.mock('@/features/radio', () => ({
  useRadioStation: () => mockUseRadioStation(),
  NetworkTabBar: () => <div data-testid="network-tab-bar" />,
  StationOnAirBox: () => <div data-testid="on-air" />,
  StationGraph: () => <div data-testid="station-graph" />,
  // This and the directory print the slug they mounted with, so a test can see
  // a remount.
  StationPlaylistsFeed: function PlaylistsFeedStub({ station }: { station: { slug: string } }) {
    const [mountedWith] = useState(station.slug)
    return <div data-testid="station-playlists">{mountedWith}</div>
  },
  StationShowsDirectory: function ShowsDirectoryStub({ stationSlug }: { stationSlug: string }) {
    const [mountedWith] = useState(stationSlug)
    return <div data-testid="station-shows">{mountedWith}</div>
  },
  StationSidebar: () => <div data-testid="station-sidebar" />,
  getBroadcastTypeLabel: () => 'Terrestrial',
}))

// Drive the url hash the cold-load scroll effect reads.
const mockHash = vi.fn(() => '')
vi.mock('@/lib/hooks/common/useUrlHash', () => ({
  useUrlHash: () => mockHash(),
  GRAPH_HASH: '#graph',
}))

import StationDetail from './StationDetail'

function makeStation(overrides: Record<string, unknown> = {}) {
  return {
    id: 1,
    slug: 'kexp',
    name: 'KEXP',
    city: 'Seattle',
    state: 'WA',
    description: 'A radio station.',
    frequency_mhz: 90.3,
    broadcast_type: 'terrestrial',
    stream_url: null,
    website: null,
    donation_url: null,
    ...overrides,
  }
}

describe('StationDetail (PSY-1472)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockHash.mockReturnValue('')
    mockUseRadioStation.mockReturnValue({
      data: makeStation(),
      isLoading: false,
      error: null,
    })
    Element.prototype.scrollIntoView = vi.fn()
  })

  it('renders the #recent-playlists deep-link anchor', () => {
    const { container } = render(<StationDetail stationSlug="kexp" />)
    // The same constant the scroll workaround below reads: single source.
    expect(container.querySelector(`#${STATION_PLAYLISTS_ANCHOR}`)).toBeInTheDocument()
  })

  it('scrolls to the playlists feed once when cold-loaded with that hash', () => {
    mockHash.mockReturnValue(`#${STATION_PLAYLISTS_ANCHOR}`)
    render(<StationDetail stationSlug="kexp" />)
    // Client-fetched page: native fragment scroll fired too early, so the effect
    // scrolls once the station data lands.
    expect(Element.prototype.scrollIntoView).toHaveBeenCalledTimes(1)
  })

  it('does not scroll for an unrelated hash', () => {
    mockHash.mockReturnValue('#graph')
    render(<StationDetail stationSlug="kexp" />)
    expect(Element.prototype.scrollIntoView).not.toHaveBeenCalled()
  })

  it('re-arms the scroll when the station changes without a remount (sibling tab)', () => {
    mockHash.mockReturnValue(`#${STATION_PLAYLISTS_ANCHOR}`)
    const { rerender } = render(<StationDetail stationSlug="kexp" />)
    expect(Element.prototype.scrollIntoView).toHaveBeenCalledTimes(1)

    // NetworkTabBar swaps sibling stations by URL change, NOT a remount — the
    // same instance receives new station data. A bare boolean ref would stay
    // latched; the slug-keyed ref re-arms.
    mockUseRadioStation.mockReturnValue({
      data: makeStation({ slug: 'kexp-2', name: 'KEXP 2' }),
      isLoading: false,
      error: null,
    })
    rerender(<StationDetail stationSlug="kexp-2" />)
    expect(Element.prototype.scrollIntoView).toHaveBeenCalledTimes(2)
  })

  it('starts the playlists and the shows directory afresh for a sibling station', () => {
    const { rerender } = render(<StationDetail stationSlug="kexp" />)
    mockUseRadioStation.mockReturnValue({
      data: makeStation({ slug: 'kexp-2', name: 'KEXP 2' }),
      isLoading: false,
      error: null,
    })
    rerender(<StationDetail stationSlug="kexp-2" />)
    expect(screen.getByTestId('station-playlists')).toHaveTextContent('kexp-2')
    expect(screen.getByTestId('station-shows')).toHaveTextContent('kexp-2')
  })
})

// The header's Website and Donate buttons are outbound hrefs built from
// operator-entered free-text columns, read through the same gate the sidebar and
// the entity pages ask.
describe('StationDetail header outbound links', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockHash.mockReturnValue('')
    Element.prototype.scrollIntoView = vi.fn()
  })

  function renderWith(overrides: Record<string, unknown>) {
    mockUseRadioStation.mockReturnValue({
      data: makeStation(overrides),
      isLoading: false,
      error: null,
    })
    render(<StationDetail stationSlug="kexp" />)
  }

  it('renders the website, donate and listen buttons for absolute http urls', () => {
    renderWith({
      website: 'https://kexp.org',
      donation_url: 'https://give.kexp.org',
      stream_url: 'https://kexp.streamguys1.com/kexp160.aac',
    })
    expect(screen.getByRole('link', { name: /website/i })).toHaveAttribute(
      'href',
      'https://kexp.org'
    )
    expect(screen.getByRole('link', { name: /donate/i })).toHaveAttribute(
      'href',
      'https://give.kexp.org'
    )
    expect(screen.getByRole('link', { name: /listen live/i })).toHaveAttribute(
      'href',
      'https://kexp.streamguys1.com/kexp160.aac'
    )
  })

  // stream_url is included: whether a non-http stream scheme should be STORED is
  // a different question, but a value that reaches an href is a link.
  it.each([
    ['javascript:alert(1)'],
    ['data:text/html,<script>alert(1)</script>'],
    ['not a url'],
    ['https://user@kexp.org/'],
  ])('renders no button at all for a refused value (%s)', value => {
    renderWith({ website: value, donation_url: value, stream_url: value })
    expect(screen.queryByRole('link', { name: /website/i })).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /donate/i })).not.toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: /listen live/i })
    ).not.toBeInTheDocument()
  })
})
