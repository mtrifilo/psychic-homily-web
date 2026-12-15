import { describe, it, expect } from 'vitest'
import {
  HOME_SECTIONS,
  moveHomeSection,
  resolveCityLinkSlot,
  resolveHomeLayout,
  resolveHomeLinkSlots,
  resolvePasskeyOfferSlot,
  setHomeSectionVisibility,
  toHomeLayoutDocument,
  type HomeLayoutSectionEntry,
} from './sections'

const DEFAULT_ORDER = HOME_SECTIONS.map(section => section.id)

function document(sections: HomeLayoutSectionEntry[], version = 1) {
  return { version, sections }
}

function order(sections: { id: string }[]) {
  return sections.map(section => section.id)
}

describe('HOME_SECTIONS', () => {
  it('ships library updates second, venues under nearby shows, and radio before the scene graph', () => {
    expect(DEFAULT_ORDER).toEqual([
      'saved_shows',
      'library_updates',
      'nearby_shows',
      'nearby_venues',
      'radio_shows',
      'city_graph',
    ])
  })

  it('shows the venues map by default, and lets it render nothing', () => {
    expect(HOME_SECTIONS.find(section => section.id === 'nearby_venues')).toMatchObject({
      title: 'Venues near you',
      description: 'A map of the rooms in your city. Tap a dot to see what is on.',
      defaultVisible: true,
      mayRenderNothing: true,
    })
  })
})

describe('resolveHomeLayout', () => {
  it('falls back to the shipped order when nothing is stored', () => {
    for (const stored of [null, undefined, document([]), { version: 1, sections: null }]) {
      expect(order(resolveHomeLayout(stored))).toEqual(DEFAULT_ORDER)
    }
  })

  it('renders a stored order verbatim', () => {
    const stored = document([
      { id: 'radio_shows', visible: true },
      { id: 'nearby_venues', visible: true },
      { id: 'saved_shows', visible: true },
      { id: 'library_updates', visible: true },
      { id: 'nearby_shows', visible: true },
      { id: 'city_graph', visible: true },
    ])

    expect(order(resolveHomeLayout(stored))).toEqual([
      'radio_shows',
      'nearby_venues',
      'saved_shows',
      'library_updates',
      'nearby_shows',
      'city_graph',
    ])
  })

  // The backend still accepts the retired id, so documents saved before it
  // retired name it; the rest of the viewer's order and visibility hold.
  it('drops the retired stats section from a stored document', () => {
    const stored = document([
      { id: 'radio_shows', visible: true },
      { id: 'community_stats', visible: true },
      { id: 'saved_shows', visible: true },
      { id: 'library_updates', visible: false },
      { id: 'nearby_shows', visible: true },
      { id: 'nearby_venues', visible: true },
      { id: 'city_graph', visible: true },
    ])

    const resolved = resolveHomeLayout(stored)
    expect(order(resolved)).toEqual([
      'radio_shows',
      'saved_shows',
      'library_updates',
      'nearby_shows',
      'nearby_venues',
      'city_graph',
    ])
    expect(resolved[2]).toMatchObject({ id: 'library_updates', visible: false })
    expect(toHomeLayoutDocument(resolved).sections).not.toContainEqual(
      expect.objectContaining({ id: 'community_stats' })
    )
  })

  it('keeps a hidden section in its slot so re-showing restores position', () => {
    const stored = document([
      { id: 'saved_shows', visible: true },
      { id: 'library_updates', visible: true },
      { id: 'nearby_shows', visible: false },
      { id: 'nearby_venues', visible: true },
      { id: 'radio_shows', visible: true },
      { id: 'city_graph', visible: true },
    ])

    const resolved = resolveHomeLayout(stored)
    expect(order(resolved)).toEqual(DEFAULT_ORDER)
    expect(resolved[2]).toMatchObject({ id: 'nearby_shows', visible: false })
  })

  // A viewer who saved a layout under an earlier default keeps that order: it
  // is theirs, not the default. Sections shipped since (library_updates,
  // nearby_venues) join it at their default indexes; one retired since drops
  // out.
  it('keeps a full stored order written under an earlier default', () => {
    const stored = document([
      { id: 'saved_shows', visible: true },
      { id: 'nearby_shows', visible: true },
      { id: 'community_stats', visible: true },
      { id: 'city_graph', visible: true },
      { id: 'radio_shows', visible: true },
    ])

    expect(order(resolveHomeLayout(stored))).toEqual([
      'saved_shows',
      'library_updates',
      'nearby_shows',
      'nearby_venues',
      'city_graph',
      'radio_shows',
    ])
  })

  // A layout saved just before the venues map shipped: the map appears for
  // that viewer too, visible, directly under the nearby shows.
  it('gives a layout saved before the venues map the map, under nearby shows', () => {
    const stored = document([
      { id: 'saved_shows', visible: true },
      { id: 'library_updates', visible: false },
      { id: 'nearby_shows', visible: true },
      { id: 'radio_shows', visible: true },
      { id: 'city_graph', visible: false },
    ])

    const resolved = resolveHomeLayout(stored)
    expect(order(resolved)).toEqual(DEFAULT_ORDER)
    expect(resolved[3]).toMatchObject({ id: 'nearby_venues', visible: true })
    expect(resolved[1]).toMatchObject({ id: 'library_updates', visible: false })
  })

  it('restores an omitted graph after radio, at its new default index', () => {
    const stored = document(
      DEFAULT_ORDER.filter(id => id !== 'city_graph').map(id => ({
        id,
        visible: true,
      }))
    )

    expect(order(resolveHomeLayout(stored))).toEqual(DEFAULT_ORDER)
  })

  it('drops ids the registry no longer knows', () => {
    const stored = {
      version: 1,
      sections: [
        { id: 'retired_section', visible: true },
        ...DEFAULT_ORDER.map(id => ({ id, visible: true })),
      ],
    } as unknown as Parameters<typeof resolveHomeLayout>[0]

    expect(order(resolveHomeLayout(stored))).toEqual(DEFAULT_ORDER)
  })

  it('restores an omitted section at its DEFAULT index, not at the end', () => {
    const stored = document(
      DEFAULT_ORDER.filter(id => id !== 'nearby_shows').map(id => ({
        id,
        visible: true,
      }))
    )

    const resolved = resolveHomeLayout(stored)
    expect(order(resolved)).toEqual(DEFAULT_ORDER)
    expect(resolved[2]).toMatchObject({ id: 'nearby_shows', visible: true })
  })

  it('keeps the first occurrence of a duplicated id', () => {
    const stored = document([
      { id: 'radio_shows', visible: false },
      { id: 'radio_shows', visible: true },
      ...DEFAULT_ORDER.filter(id => id !== 'radio_shows').map(id => ({
        id,
        visible: true,
      })),
    ])

    const resolved = resolveHomeLayout(stored)
    expect(resolved.filter(section => section.id === 'radio_shows')).toHaveLength(1)
    expect(resolved[0]).toMatchObject({ id: 'radio_shows', visible: false })
  })

  it('ignores a document version it does not understand', () => {
    const stored = document([{ id: 'radio_shows', visible: false }], 2)

    expect(order(resolveHomeLayout(stored))).toEqual(DEFAULT_ORDER)
    expect(resolveHomeLayout(stored).every(section => section.visible)).toBe(true)
  })
})

describe('moveHomeSection', () => {
  it('swaps with the neighbour one step at a time', () => {
    const sections = resolveHomeLayout(null)
    const moved = moveHomeSection(sections, 'radio_shows', 'up')

    expect(order(moved ?? [])).toEqual([
      'saved_shows',
      'library_updates',
      'nearby_shows',
      'radio_shows',
      'nearby_venues',
      'city_graph',
    ])
  })

  it('answers null at either end, and for an id it does not hold', () => {
    const sections = resolveHomeLayout(null)

    expect(moveHomeSection(sections, 'saved_shows', 'up')).toBeNull()
    expect(moveHomeSection(sections, 'city_graph', 'down')).toBeNull()
    expect(moveHomeSection([], 'radio_shows', 'up')).toBeNull()
  })

  it('moves a hidden section without changing anything else', () => {
    const hidden = setHomeSectionVisibility(
      resolveHomeLayout(null),
      'radio_shows',
      false
    )
    const moved = moveHomeSection(hidden, 'radio_shows', 'up')

    expect(order(moved ?? [])).toEqual([
      'saved_shows',
      'library_updates',
      'nearby_shows',
      'radio_shows',
      'nearby_venues',
      'city_graph',
    ])
    expect(moved?.find(s => s.id === 'radio_shows')?.visible).toBe(false)
  })
})

describe('setHomeSectionVisibility', () => {
  it('never reorders', () => {
    const sections = resolveHomeLayout(null)
    const hidden = setHomeSectionVisibility(sections, 'nearby_shows', false)

    expect(order(hidden)).toEqual(DEFAULT_ORDER)
    expect(hidden[2]).toMatchObject({ id: 'nearby_shows', visible: false })
  })
})

describe('toHomeLayoutDocument', () => {
  it('writes version 1 and id/visible pairs only', () => {
    const sections = setHomeSectionVisibility(
      resolveHomeLayout(null),
      'radio_shows',
      false
    )

    expect(toHomeLayoutDocument(sections)).toEqual({
      version: 1,
      sections: [
        { id: 'saved_shows', visible: true },
        { id: 'library_updates', visible: true },
        { id: 'nearby_shows', visible: true },
        { id: 'nearby_venues', visible: true },
        { id: 'radio_shows', visible: false },
        { id: 'city_graph', visible: true },
      ],
    })
  })

  it('round-trips through resolveHomeLayout', () => {
    const custom = moveHomeSection(
      setHomeSectionVisibility(resolveHomeLayout(null), 'city_graph', false),
      'radio_shows',
      'up'
    )
    expect(custom).not.toBeNull()

    expect(resolveHomeLayout(toHomeLayoutDocument(custom!))).toEqual(custom)
  })
})

describe('resolveCityLinkSlot', () => {
  const sections = resolveHomeLayout(null)

  it('leaves the link on the nearby section while it renders', () => {
    expect(resolveCityLinkSlot(sections)).toBe('nearby')
  })

  it('hands it to the saved-shows footer when nearby is hidden', () => {
    expect(
      resolveCityLinkSlot(
        setHomeSectionVisibility(sections, 'nearby_shows', false)
      )
    ).toBe('saved')
  })

  it('hands it to the page-end row when both carriers are hidden', () => {
    const both = setHomeSectionVisibility(
      setHomeSectionVisibility(sections, 'nearby_shows', false),
      'saved_shows',
      false
    )

    expect(resolveCityLinkSlot(both)).toBe('pageEnd')
  })
})

describe('resolveHomeLinkSlots', () => {
  const sections = resolveHomeLayout(null)
  const hide = (...ids: Parameters<typeof setHomeSectionVisibility>[1][]) =>
    ids.reduce(
      (layout, id) => setHomeSectionVisibility(layout, id, false),
      sections
    )
  const allHidden = hide(...DEFAULT_ORDER)
  const visibleIn = (layout: typeof sections) =>
    layout.filter(section => section.visible).map(section => section.id)

  it.each([
    ['nothing hidden', sections, 'nearby'],
    ['nearby hidden', hide('nearby_shows'), 'saved'],
    ['nearby and saved hidden', hide('nearby_shows', 'saved_shows'), 'pageEnd'],
    // Saved hidden alone moves nothing: the nearby section still carries both.
    ['saved hidden', hide('saved_shows'), 'nearby'],
  ] as const)(
    'puts the Discover row where the city link goes: %s',
    (_name, layout, slot) => {
      expect(resolveHomeLinkSlots(layout, visibleIn(layout), null)).toEqual({
        cityLink: resolveCityLinkSlot(layout),
        discoverLinks: slot,
      })
    }
  )

  it('sends the Discover row to the empty state, and only the Discover row', () => {
    expect(resolveHomeLinkSlots(allHidden, [], null)).toEqual({
      cityLink: 'pageEnd',
      discoverLinks: 'empty',
    })
  })

  // Every section hidden in the layout while the last one is still collapsing
  // on screen: the empty state has not rendered, so the row stays where it was
  // before that hide instead of stopping in the page-end row on its way there.
  it.each([
    ['nearby_shows', 'nearby'],
    ['saved_shows', 'saved'],
    ['radio_shows', 'pageEnd'],
  ] as const)(
    'keeps the Discover row where it was while %s collapses last',
    (id, slot) => {
      expect(resolveHomeLinkSlots(allHidden, [id], id)).toEqual({
        cityLink: 'pageEnd',
        discoverLinks: slot,
      })
    }
  )

  // Two sections collapsing together: the one hidden last decides, so the row
  // does not hop back into a section hidden earlier that is still collapsing.
  it.each([
    [['nearby_shows', 'radio_shows'], 'radio_shows', 'pageEnd'],
    [['radio_shows', 'nearby_shows'], 'nearby_shows', 'nearby'],
    [['saved_shows', 'nearby_shows'], 'nearby_shows', 'nearby'],
  ] as const)(
    'with %j collapsing, follows the last hide (%s)',
    (onScreen, lastStaged, slot) => {
      expect(
        resolveHomeLinkSlots(allHidden, onScreen, lastStaged).discoverLinks
      ).toBe(slot)
    }
  )
})

describe('resolvePasskeyOfferSlot', () => {
  const sections = resolveHomeLayout(null)

  it('puts the offer under saved shows while it is visible, wherever it sits', () => {
    expect(resolvePasskeyOfferSlot(sections)).toBe('saved_shows')
    const moved = moveHomeSection(
      moveHomeSection(sections, 'saved_shows', 'down')!,
      'saved_shows',
      'down'
    )!
    expect(resolvePasskeyOfferSlot(moved)).toBe('saved_shows')
  })

  it('falls back to the first visible section when saved shows is hidden', () => {
    expect(
      resolvePasskeyOfferSlot(
        setHomeSectionVisibility(
          setHomeSectionVisibility(sections, 'saved_shows', false),
          'library_updates',
          false
        )
      )
    ).toBe('nearby_shows')
  })

  it('skips the scene graph too, which hides when the area has no scenes', () => {
    const graphFirst = moveHomeSection(
      moveHomeSection(sections, 'city_graph', 'up')!,
      'city_graph',
      'up'
    )!
    const layout = ['saved_shows', 'nearby_shows'].reduce(
      (current, id) =>
        setHomeSectionVisibility(current, id as typeof sections[number]['id'], false),
      graphFirst
    )
    expect(resolvePasskeyOfferSlot(layout)).toBe('radio_shows')
  })

  // From your library renders nothing while it has no updates; anchored under
  // it, the offer would sit above every painted section.
  it('skips a section that may render nothing when falling back', () => {
    expect(
      resolvePasskeyOfferSlot(
        setHomeSectionVisibility(sections, 'saved_shows', false)
      )
    ).toBe('nearby_shows')
  })

  // Collapsing sections are still rendered but hidden: the offer must not
  // park under one of them.
  it('answers null when nothing rendered is visible', () => {
    const collapsing = sections.map(section => ({ ...section, visible: false }))
    expect(resolvePasskeyOfferSlot(collapsing)).toBeNull()
    expect(resolvePasskeyOfferSlot([])).toBeNull()
  })
})
