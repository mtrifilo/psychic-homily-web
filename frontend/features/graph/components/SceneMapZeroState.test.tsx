import { useState } from 'react'
import { afterAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'

import { renderWithProviders } from '@/test/utils'

import { formatLastMapped } from '../graphWeek'
import type { SceneMap, SceneMapNode } from '../sceneMap'
import { SceneMapZeroState } from './SceneMapZeroState'

// The runner's own zone. Written below the imports but RUN BEFORE them — that
// is what `vi.hoisted` buys, and it is the point: `formatLastMapped` builds its
// `Intl.DateTimeFormat` at module scope, so the zone has to be set before the
// import above evaluates.
//
// Without this the footer's date test is vacuous on CI, whose boxes are UTC:
// there, a footer that had gone back to formatting the instant itself produces
// the identical string and the test stays green with the bug fully restored.
// Phoenix because it is UTC-7 and never observes DST, so the offset that makes
// the assertion bite is the same in August as in January.
//
// Nothing else in this file asserts a date, so the pin is inert for the rest.
//
// Restored in `afterAll` because `process.env` is per-PROCESS while the module
// registry is per-file: vitest's default `isolate: true` gives each file its
// own fork and contains this, but under `--isolate=false` the pin would outlive
// the file and silently retime whichever ambient-zone suite ran next.
const { originalTz } = vi.hoisted(() => {
  const originalTz = process.env.TZ
  process.env.TZ = 'America/Phoenix'
  return { originalTz }
})

afterAll(() => {
  if (originalTz === undefined) delete process.env.TZ
  else process.env.TZ = originalTz
})

// jsdom cannot render a canvas, so the map surface is stubbed down to the
// callbacks the host wires: this file covers the CARD around the map (band,
// footer, list, mobile branch, hub panel), not the paint.
const { canvasProps } = vi.hoisted(() => ({
  canvasProps: { current: null as Record<string, unknown> | null },
}))

vi.mock('./SceneMapCanvas', () => ({
  SceneMapCanvas: (props: {
    map: SceneMap
    onSelectArtist: (node: SceneMapNode) => void
    onSelectHub: (node: SceneMapNode) => void
    onBackgroundClick: () => void
    ariaLabel: string
  }) => {
    canvasProps.current = props
    return (
      <div aria-label={props.ariaLabel}>
        <button type="button" onClick={() => props.onSelectArtist(props.map.nodes[0])}>
          Click artist dot
        </button>
        <button type="button" onClick={() => props.onSelectHub(props.map.nodes[3])}>
          Click hub
        </button>
        {props.map.nodes[4] && (
          <button type="button" onClick={() => props.onSelectHub(props.map.nodes[4])}>
            Click second hub
          </button>
        )}
        <button type="button" onClick={() => props.onBackgroundClick()}>
          Click background
        </button>
      </div>
    )
  },
}))

function node(overrides: Partial<SceneMapNode> & Pick<SceneMapNode, 'id' | 'name'>): SceneMapNode {
  return {
    kind: 'artist',
    slug: overrides.name.toLowerCase(),
    x: 0,
    y: 0,
    community: 7,
    degree: 1,
    rank: 0,
    hasUpcomingShow: false,
    hasPlayableAudio: false,
    homeCaption: null,
    appear: 0,
    ...overrides,
  }
}

function sceneMapFixture(overrides: Partial<SceneMap> = {}): SceneMap {
  const nodes = [
    node({ id: 1, name: 'Alpha', rank: 0 }),
    node({ id: 2, name: 'Beta', rank: 1, hasUpcomingShow: true }),
    node({ id: 3, name: 'Gamma', rank: 2, community: 9 }),
    node({
      id: 900001,
      name: 'Doom Records',
      slug: 'doom-records',
      kind: 'label',
      community: -1,
      degree: 4,
      homeCaption: 'Brooklyn, NY',
    }),
  ]
  return {
    nodes,
    edges: [],
    regions: [
      { community: 7, label: 'Around Alpha', memberCount: 2, hull: [], captionAnchor: null },
      { community: 9, label: 'Around Gamma', memberCount: 1, hull: [], captionAnchor: null },
    ],
    artistCount: 3,
    labelCount: 1,
    isolateCount: 42,
    lastMapped: new Date('2026-08-02T04:00:00Z'),
    epoch: new Date('2020-01-01T00:00:00Z'),
    ...overrides,
  }
}

function renderZeroState(
  props: Partial<React.ComponentProps<typeof SceneMapZeroState>> = {},
) {
  const onSelectArtist = vi.fn()
  renderWithProviders(
    <SceneMapZeroState
      map={sceneMapFixture()}
      canvasWidth={1024}
      onSelectArtist={onSelectArtist}
      {...props}
    />,
  )
  return { onSelectArtist }
}

describe('SceneMapZeroState', () => {
  it('reports the isolate count and points at the one action that changes it', () => {
    renderZeroState()

    expect(screen.getByText(/\+42 not yet connected artists/)).toBeInTheDocument()
    expect(
      screen.getByRole('link', { name: /Add a show or a label to put one on the map/ }),
    ).toHaveAttribute('href', '/contribute')
  })

  it('hides the isolate band when every artist is on the map', () => {
    renderZeroState({ map: sceneMapFixture({ isolateCount: 0 }) })

    expect(screen.queryByText(/not yet connected/)).not.toBeInTheDocument()
  })

  it('singularizes the isolate band for one artist', () => {
    renderZeroState({ map: sceneMapFixture({ isolateCount: 1 }) })

    expect(screen.getByText(/\+1 not yet connected artist\./)).toBeInTheDocument()
  })

  it('states when the map was built and what is on it', () => {
    renderZeroState()

    expect(screen.getByText(/Mapped nightly · Last mapped/)).toBeInTheDocument()
    expect(screen.getByText(/3 connected · 1 labels · 2 regions/)).toBeInTheDocument()
  })

  it('dates the snapshot through the formatter the week maths shares', () => {
    // A wiring check, not a second copy of the timezone rule: that rule and its
    // midnight boundary are pinned once, on `formatLastMapped` in
    // `graphWeek.test.ts`. What can regress HERE is the footer going back to
    // formatting the instant itself, which is how it came to name the day
    // before its own week (00:30 UTC on the 2nd is the 1st across the Americas).
    const lastMapped = new Date('2026-08-02T00:30:00Z')
    renderZeroState({ map: sceneMapFixture({ lastMapped }) })

    expect(screen.getByText(/Mapped nightly · Last mapped/)).toHaveTextContent(
      formatLastMapped(lastMapped)
    )
  })

  it('re-roots on an artist dot exactly as search does', async () => {
    const user = userEvent.setup()
    const { onSelectArtist } = renderZeroState()

    await user.click(screen.getByRole('button', { name: 'Click artist dot' }))

    expect(onSelectArtist).toHaveBeenCalledWith({ id: 1, slug: 'alpha', name: 'Alpha' })
  })

  it('opens the entity panel for a label hub, and closes it on a second click', async () => {
    const user = userEvent.setup()
    renderZeroState()

    await user.click(screen.getByRole('button', { name: 'Click hub' }))
    const panel = screen.getByRole('region', { name: 'About Doom Records' })
    expect(panel).toBeInTheDocument()
    expect(panel).toHaveTextContent('Doom Records')
    expect(panel).toHaveTextContent('4 artists on the map')
    expect(panel.querySelector('a')).toHaveAttribute('href', '/labels/doom-records')

    await user.click(screen.getByRole('button', { name: 'Click hub' }))
    expect(
      screen.queryByRole('region', { name: 'About Doom Records' }),
    ).not.toBeInTheDocument()
  })

  it('states the hub home caption in its panel', async () => {
    // The panel and the canvas caption read the SAME field (PSY-1736), so the
    // dot and the card cannot disagree about where a label is from. The field
    // is the COMPOSED caption since PSY-1792, so the panel states the state too.
    const user = userEvent.setup()
    renderZeroState()

    await user.click(screen.getByRole('button', { name: 'Click hub' }))

    expect(screen.getByRole('region', { name: 'About Doom Records' })).toHaveTextContent(
      'Brooklyn, NY',
    )
  })

  it('omits the panel location line for a hub with nothing on file', async () => {
    // No placeholder: a label known only by name drops the line rather than
    // saying "location unknown".
    const user = userEvent.setup()
    const map = sceneMapFixture()
    map.nodes[3] = { ...map.nodes[3], homeCaption: null }
    renderZeroState({ map })

    await user.click(screen.getByRole('button', { name: 'Click hub' }))

    expect(
      screen.getByRole('region', { name: 'About Doom Records' }),
    ).not.toHaveTextContent('Brooklyn')
  })

  it('does not open an entity panel for an artist dot', async () => {
    const user = userEvent.setup()
    renderZeroState()

    await user.click(screen.getByRole('button', { name: 'Click artist dot' }))

    expect(screen.queryByRole('region', { name: /^About / })).not.toBeInTheDocument()
  })

  it('lists the map by region, so the canvas is not the only way in', async () => {
    const user = userEvent.setup()
    const { onSelectArtist } = renderZeroState()

    await user.click(screen.getByText('Browse the map as a list'))
    await user.click(screen.getByText('Around Alpha'))
    await user.click(screen.getByRole('button', { name: /Beta/ }))

    expect(onSelectArtist).toHaveBeenCalledWith({ id: 2, slug: 'beta', name: 'Beta' })
  })

  it('opens a second region without closing it again', async () => {
    // Re-rendering the first region with open={false} fires its own toggle
    // event. A handler that reads that as "nothing is open" shuts the region
    // the visitor just clicked, so every region after the first needs two
    // clicks — on the surface that IS the map on a phone.
    const user = userEvent.setup()
    renderZeroState()

    await user.click(screen.getByText('Browse the map as a list'))
    await user.click(screen.getByText('Around Alpha'))
    expect(screen.getByRole('button', { name: /Beta/ })).toBeInTheDocument()

    await user.click(screen.getByText('Around Gamma'))

    expect(screen.getByRole('button', { name: /Gamma/ })).toBeInTheDocument()
    // ...and the first region gave up its rows, so only one is mounted.
    expect(screen.queryByRole('button', { name: /Beta/ })).not.toBeInTheDocument()
  })

  describe('the this-week share affordance', () => {
    // The fixture's nodes all read `appear: 0`, which is how an undated snapshot
    // arrives — so the default map has no week and the base cases above are the
    // "no affordance" cases. These fixtures date the arrivals instead.
    const EPOCH = new Date('2020-01-01T00:00:00Z')
    const appearAt = (iso: string) =>
      Math.floor((new Date(iso).getTime() - EPOCH.getTime()) / 1000)

    /** A map whose window (JUL 27 - AUG 2) contains `count` arrivals. */
    function datedMap(arrivals: string[]) {
      const base = sceneMapFixture()
      return sceneMapFixture({
        nodes: base.nodes.map((entry, index) => ({
          ...entry,
          appear: appearAt(arrivals[index] ?? '2021-05-05T00:00:00Z'),
        })),
      })
    }

    it('offers the share link when something arrived this week', () => {
      renderZeroState({ map: datedMap(['2026-07-30T00:00:00Z', '2026-08-01T00:00:00Z']) })

      const link = screen.getByRole('link', { name: /Share this week in the graph/ })
      expect(link).toHaveAttribute('href', '/graph/this-week')
      // The accessible name carries the numbers, because the visible chip says
      // only "This week" and the counts are the point.
      expect(link).toHaveAccessibleName(
        /2 new artists and 0 new connections joined the map, JUL 27 - AUG 2 2026\./,
      )
    })

    it('stays out of the way on a week with nothing new', () => {
      // Dateable, so `/graph/this-week` would render — but a `+0 ARTISTS` card is
      // not something to invite anyone to share.
      renderZeroState({ map: datedMap(['2021-01-01T00:00:00Z']) })

      expect(
        screen.queryByRole('link', { name: /Share this week in the graph/ }),
      ).not.toBeInTheDocument()
      // The rest of the freshness row is untouched.
      expect(screen.getByText(/Mapped nightly · Last mapped/)).toBeInTheDocument()
    })

    it('stays out of the way when the snapshot carries no arrival dates', () => {
      renderZeroState()

      expect(
        screen.queryByRole('link', { name: /Share this week in the graph/ }),
      ).not.toBeInTheDocument()
    })

    it('goes away with the rest of the freshness strip during a replay', () => {
      const replay = {
        timeline: { bins: [] },
        isActive: true,
        start: vi.fn(),
        exit: vi.fn(),
        readFrame: vi.fn(),
        subscribe: vi.fn(() => () => {}),
        seek: vi.fn(),
        setScrubbing: vi.fn(),
        togglePause: vi.fn(),
        phase: 'playing',
      } as unknown as React.ComponentProps<typeof SceneMapZeroState>['replay']

      renderZeroState({
        map: datedMap(['2026-07-30T00:00:00Z']),
        replay,
      })

      expect(
        screen.queryByRole('link', { name: /Share this week in the graph/ }),
      ).not.toBeInTheDocument()
    })

    it('is offered below the canvas breakpoint too', () => {
      // Unlike the replay chip, sharing a card has nothing to do with there
      // being a canvas — a phone is where a link gets posted.
      renderZeroState({
        canvasWidth: null,
        map: datedMap(['2026-07-30T00:00:00Z']),
      })

      expect(
        screen.getByRole('link', { name: /Share this week in the graph/ }),
      ).toHaveAttribute('href', '/graph/this-week')
    })
  })

  describe('with no canvas (below the breakpoint)', () => {
    it('replaces the map with a pitch line carrying the live counts', () => {
      renderZeroState({ canvasWidth: null })

      expect(screen.queryByRole('button', { name: 'Click artist dot' })).not.toBeInTheDocument()
      expect(
        screen.getByText(/3 artists are already connected across 2 regions of the scene\./),
      ).toBeInTheDocument()
    })

    it('links the pitch line at the list, and still renders the list', async () => {
      const user = userEvent.setup()
      const { onSelectArtist } = renderZeroState({ canvasWidth: null })

      expect(
        screen.getByRole('link', { name: 'Browse the map as a list' }),
      ).toHaveAttribute('href', '#scene-map-list')

      await user.click(screen.getByText('Browse the map as a list', { selector: 'summary' }))
      await user.click(screen.getByText('Around Gamma'))
      await user.click(screen.getByRole('button', { name: /Gamma/ }))

      expect(onSelectArtist).toHaveBeenCalledWith({ id: 3, slug: 'gamma', name: 'Gamma' })
    })
  })

  // The whole map zoomed to a label (`?label=`). The host owns the URL; this
  // harness stands in for it with plain state, so a write is read back on the
  // next render exactly as the host's query param is.
  describe('zooming the map to a label', () => {
    const onZoomedLabelChange = vi.fn()

    function ZoomHost({
      initialSlug = null,
      map = sceneMapFixture(),
      canvasWidth = 1024,
      replay,
    }: {
      initialSlug?: string | null
      map?: SceneMap
      canvasWidth?: number | null
      replay?: React.ComponentProps<typeof SceneMapZeroState>['replay']
    }) {
      const [slug, setSlug] = useState<string | null>(initialSlug)
      return (
        <>
          <SceneMapZeroState
            map={map}
            canvasWidth={canvasWidth}
            onSelectArtist={vi.fn()}
            replay={replay}
            zoomedLabelSlug={slug}
            onZoomedLabelChange={next => {
              onZoomedLabelChange(next)
              setSlug(next)
            }}
          />
          <button type="button" onClick={() => setSlug(null)}>
            Clear the param from outside
          </button>
        </>
      )
    }

    const twoLabelMap = () => {
      const map = sceneMapFixture()
      map.nodes.push(
        node({ id: 900002, name: 'Siltbreeze', slug: 'siltbreeze', kind: 'label', community: -1, degree: 2 }),
      )
      return map
    }

    const zoomedHubId = () => canvasProps.current?.zoomedHubId ?? null
    const zoomRequest = () => canvasProps.current?.zoomRequest ?? 0
    const selectedHubId = () => canvasProps.current?.selectedHubId ?? null
    const card = (name = 'Doom Records') => screen.queryByRole('region', { name: `About ${name}` })

    beforeEach(() => {
      onZoomedLabelChange.mockReset()
    })

    it('offers Open graph just above Open page in a label’s card', async () => {
      const user = userEvent.setup()
      renderWithProviders(<ZoomHost />)

      await user.click(screen.getByRole('button', { name: 'Click hub' }))

      const links = Array.from(card()!.querySelectorAll('a'))
      expect(links.map(link => link.textContent)).toEqual(['[ Open graph → ]', '[ Open page → ]'])
      expect(links[0]).toHaveAttribute('href', '/graph?label=doom-records')
    })

    it('lights a label on a square click without zooming to it', async () => {
      const user = userEvent.setup()
      renderWithProviders(<ZoomHost />)

      await user.click(screen.getByRole('button', { name: 'Click hub' }))

      expect(selectedHubId()).toBe(900001)
      expect(zoomedHubId()).toBeNull()
      expect(onZoomedLabelChange).not.toHaveBeenCalled()
    })

    it('zooms to the label and names it in the address when Open graph is pressed', async () => {
      const user = userEvent.setup()
      renderWithProviders(<ZoomHost />)

      await user.click(screen.getByRole('button', { name: 'Click hub' }))
      await user.click(screen.getByRole('link', { name: '[ Open graph → ]' }))

      expect(onZoomedLabelChange).toHaveBeenLastCalledWith('doom-records')
      expect(zoomedHubId()).toBe(900001)
      expect(selectedHubId()).toBe(900001)
      expect(card()).toBeInTheDocument()
    })

    it('asks the canvas to refit on every press, including presses on the label already zoomed', async () => {
      const user = userEvent.setup()
      renderWithProviders(<ZoomHost initialSlug="doom-records" />)
      expect(zoomRequest()).toBe(0)

      await user.click(screen.getByRole('link', { name: '[ Open graph → ]' }))
      expect(zoomRequest()).toBe(1)

      await user.click(screen.getByRole('link', { name: '[ Open graph → ]' }))
      expect(zoomRequest()).toBe(2)
      expect(zoomedHubId()).toBe(900001)
    })

    it('offers the link and zooms while "Watch it grow" is running', async () => {
      const user = userEvent.setup()
      const replay = {
        timeline: { bins: [] },
        isActive: true,
        autoplays: true,
        start: vi.fn(),
        exit: vi.fn(),
        readFrame: vi.fn(),
        subscribe: vi.fn(() => () => {}),
        seek: vi.fn(),
        setScrubbing: vi.fn(),
        togglePause: vi.fn(),
        phase: 'playing',
      } as unknown as React.ComponentProps<typeof SceneMapZeroState>['replay']
      renderWithProviders(<ZoomHost replay={replay} />)
      expect(canvasProps.current?.isReplayActive).toBe(true)

      await user.click(screen.getByRole('button', { name: 'Click hub' }))
      await user.click(screen.getByRole('link', { name: '[ Open graph → ]' }))

      expect(onZoomedLabelChange).toHaveBeenLastCalledWith('doom-records')
      expect(zoomedHubId()).toBe(900001)
      expect(replay!.exit).not.toHaveBeenCalled()
    })

    it('leaves a modified click to the browser, so a new tab opens the zoomed view', async () => {
      const user = userEvent.setup()
      renderWithProviders(<ZoomHost />)

      await user.click(screen.getByRole('button', { name: 'Click hub' }))
      const notPrevented = fireEvent.click(screen.getByRole('link', { name: '[ Open graph → ]' }), {
        metaKey: true,
      })

      expect(notPrevented).toBe(true)
      expect(onZoomedLabelChange).not.toHaveBeenCalled()
      expect(zoomedHubId()).toBeNull()
    })

    it('opens a direct link on the label: selected, its card open, the view zoomed', () => {
      renderWithProviders(<ZoomHost initialSlug="doom-records" />)

      expect(card()).toBeInTheDocument()
      expect(selectedHubId()).toBe(900001)
      expect(zoomedHubId()).toBe(900001)
      expect(onZoomedLabelChange).not.toHaveBeenCalled()
    })

    it.each([
      ['the X', async (user: ReturnType<typeof userEvent.setup>) => {
        await user.click(screen.getByRole('button', { name: 'Close details for Doom Records' }))
      }],
      ['Escape', async (user: ReturnType<typeof userEvent.setup>) => {
        await user.keyboard('{Escape}')
      }],
      ['a background click', async (user: ReturnType<typeof userEvent.setup>) => {
        await user.click(screen.getByRole('button', { name: 'Click background' }))
      }],
      ['a second click on its square', async (user: ReturnType<typeof userEvent.setup>) => {
        await user.click(screen.getByRole('button', { name: 'Click hub' }))
      }],
    ])('closing the card with %s clears the highlight, zooms out and drops the label', async (_, close) => {
      const user = userEvent.setup()
      renderWithProviders(<ZoomHost initialSlug="doom-records" />)

      await close(user)

      expect(card()).not.toBeInTheDocument()
      expect(selectedHubId()).toBeNull()
      expect(zoomedHubId()).toBeNull()
      expect(onZoomedLabelChange).toHaveBeenLastCalledWith(null)
    })

    it('does not touch the address when a card closes on an unzoomed map', async () => {
      const user = userEvent.setup()
      renderWithProviders(<ZoomHost />)

      await user.click(screen.getByRole('button', { name: 'Click hub' }))
      await user.click(screen.getByRole('button', { name: 'Close details for Doom Records' }))

      expect(card()).not.toBeInTheDocument()
      expect(onZoomedLabelChange).not.toHaveBeenCalled()
    })

    it('keeps the view on the zoomed label when another label’s square is clicked', async () => {
      const user = userEvent.setup()
      renderWithProviders(<ZoomHost initialSlug="doom-records" map={twoLabelMap()} />)

      await user.click(screen.getByRole('button', { name: 'Click second hub' }))

      expect(card('Siltbreeze')).toBeInTheDocument()
      expect(selectedHubId()).toBe(900002)
      expect(zoomedHubId()).toBe(900001)
      expect(onZoomedLabelChange).not.toHaveBeenCalled()

      await user.click(screen.getByRole('link', { name: '[ Open graph → ]' }))
      expect(onZoomedLabelChange).toHaveBeenLastCalledWith('siltbreeze')
      expect(zoomedHubId()).toBe(900002)
    })

    it('zooms out and drops the label when another label’s card opened while zoomed is closed', async () => {
      const user = userEvent.setup()
      renderWithProviders(<ZoomHost initialSlug="doom-records" map={twoLabelMap()} />)
      await user.click(screen.getByRole('button', { name: 'Click second hub' }))

      await user.click(screen.getByRole('button', { name: 'Close details for Siltbreeze' }))

      expect(card('Siltbreeze')).not.toBeInTheDocument()
      expect(selectedHubId()).toBeNull()
      expect(zoomedHubId()).toBeNull()
      expect(onZoomedLabelChange).toHaveBeenLastCalledWith(null)
    })

    it('keeps a card opened on another label when the address drops the zoom on its own', async () => {
      const user = userEvent.setup()
      renderWithProviders(<ZoomHost initialSlug="doom-records" map={twoLabelMap()} />)
      await user.click(screen.getByRole('button', { name: 'Click second hub' }))

      await user.click(screen.getByRole('button', { name: 'Clear the param from outside' }))

      expect(card('Siltbreeze')).toBeInTheDocument()
      expect(selectedHubId()).toBe(900002)
      expect(zoomedHubId()).toBeNull()
    })

    it('closes the card and the zoom when the address drops the label on its own', async () => {
      const user = userEvent.setup()
      renderWithProviders(<ZoomHost initialSlug="doom-records" />)

      await user.click(screen.getByRole('button', { name: 'Clear the param from outside' }))

      expect(card()).not.toBeInTheDocument()
      expect(zoomedHubId()).toBeNull()
    })

    it.each(['alpha', 'no-such-label'])(
      'shows the whole map for a slug that is no label hub on it (%s)',
      slug => {
        renderWithProviders(<ZoomHost initialSlug={slug} />)

        expect(screen.queryByRole('region', { name: /^About / })).not.toBeInTheDocument()
        expect(zoomedHubId()).toBeNull()
      },
    )

    it('drops the link, not the card, when the window narrows past the canvas breakpoint', async () => {
      const user = userEvent.setup()
      const { rerender } = renderWithProviders(<ZoomHost />)
      await user.click(screen.getByRole('button', { name: 'Click hub' }))
      expect(screen.getByRole('link', { name: '[ Open graph → ]' })).toBeInTheDocument()

      rerender(<ZoomHost canvasWidth={null} />)

      expect(card()).toBeInTheDocument()
      expect(screen.queryByRole('link', { name: '[ Open graph → ]' })).not.toBeInTheDocument()
    })

    it('ignores and keeps the label below the canvas breakpoint, and zooms again once wide enough', () => {
      const { rerender } = renderWithProviders(<ZoomHost initialSlug="doom-records" />)
      expect(zoomedHubId()).toBe(900001)

      rerender(<ZoomHost initialSlug="doom-records" canvasWidth={null} />)
      expect(card()).not.toBeInTheDocument()
      expect(onZoomedLabelChange).not.toHaveBeenCalled()

      rerender(<ZoomHost initialSlug="doom-records" />)
      expect(card()).toBeInTheDocument()
      expect(selectedHubId()).toBe(900001)
      expect(zoomedHubId()).toBe(900001)
    })

    it('offers no Open graph link for a label whose slug is not slug-shaped', async () => {
      const user = userEvent.setup()
      const map = sceneMapFixture()
      const hub = map.nodes.find(n => n.id === 900001)!
      hub.slug = 'Doom Records'
      renderWithProviders(<ZoomHost map={map} />)

      await user.click(screen.getByRole('button', { name: 'Click hub' }))

      expect(card()).toBeInTheDocument()
      expect(screen.queryByRole('link', { name: '[ Open graph → ]' })).not.toBeInTheDocument()
    })

    it('changes nothing below the canvas breakpoint', () => {
      renderWithProviders(<ZoomHost initialSlug="doom-records" canvasWidth={null} />)

      expect(screen.queryByRole('region', { name: /^About / })).not.toBeInTheDocument()
      expect(screen.queryByRole('link', { name: '[ Open graph → ]' })).not.toBeInTheDocument()
      expect(onZoomedLabelChange).not.toHaveBeenCalled()
    })

    it('offers no Open graph link when the host cannot write the address', async () => {
      const user = userEvent.setup()
      renderZeroState()

      await user.click(screen.getByRole('button', { name: 'Click hub' }))

      expect(screen.queryByRole('link', { name: '[ Open graph → ]' })).not.toBeInTheDocument()
    })
  })
})
