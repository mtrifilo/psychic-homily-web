'use client'

import { useCallback, useEffect, useMemo, useRef, useState, type RefObject } from 'react'
import { useGraphPalette } from '@/components/graph/graphPalette'
import type { AtlasTheme } from '@/features/scenes/basemap/phBasemap'
import { DOT_HOVER_RADIUS_SCALE } from '@/features/scenes/components/globeScale'
import {
  RoomsMapCanvas,
  type RoomsMapAnchor,
  type RoomsMapReveal,
  type RoomsMapSetup,
} from '@/features/scenes/components/RoomsMapCanvas'
import { MiniAtlasSkeleton } from '@/features/venues/components/MiniAtlasSkeleton'
import { cn } from '@/lib/utils'
import {
  OPENING_MAX_ZOOM,
  markTitle,
  type LngLatBounds,
  type VenueMark,
} from '../../nearbyVenues'
import { NearbyVenuesCard } from './NearbyVenuesCard'
import {
  MARKS_LAYER_ID,
  MARKS_SOURCE_ID,
  markRadiusPx,
  nearbyVenuesFeatures,
  nearbyVenuesLayers,
} from './nearbyVenuesMapLayers'

/**
 * Space held between the opening view's marks and the map's edges: the
 * board's 28px, and at the bottom room for the one-line credit (20px) with
 * 16px above it.
 */
const OPENING_PADDING_PX = { top: 28, right: 28, bottom: 36, left: 28 }

/** The gap between the card and the credit under it, and the map's sides. */
const CARD_GAP_PX = 8

/**
 * The width the top-right zoom buttons take: MapLibre's 10px corner margin
 * plus the 32px buttons and their 1px borders (globals.css). A selected mark
 * is panned out of this column as well as from under the card. The column
 * is treated as full height, which pans a mark near the right edge a little
 * further than the buttons alone would need.
 */
const ZOOM_COLUMN_PX = 44

/**
 * Map kept clear above the card, however many rooms a counted mark's card
 * lists (its rows scroll instead): below the zoom buttons (MapLibre's 10px
 * corner margin, two 32px buttons and their borders: 76px), with a gap, and
 * room for the selected mark to show above the card.
 */
const CARD_TOP_CLEAR_PX = 84

/** The tooltip's gap from the hovered (so grown) mark it names. */
const TOOLTIP_GAP_PX = 6

/**
 * How close to a side of the map a mark may be before its tooltip stops
 * centring on it and aligns to that side instead (about half the widest
 * room name), and how close to the top before it shows below the mark: the
 * pane clips anything past its edges.
 */
const TOOLTIP_SIDE_CLEAR_PX = 110
const TOOLTIP_TOP_CLEAR_PX = 48

type TooltipPlacement = { align: 'start' | 'center' | 'end'; below: boolean; width: number }

/** Where a tooltip sits around a mark at `at` in a map `width` wide. */
function tooltipPlacement(at: RoomsMapAnchor, width: number): TooltipPlacement {
  const align = at.x < TOOLTIP_SIDE_CLEAR_PX ? 'start' : at.x > width - TOOLTIP_SIDE_CLEAR_PX ? 'end' : 'center'
  return { align, below: at.y < TOOLTIP_TOP_CLEAR_PX, width }
}

/**
 * The height of the map's bottom-left control corner (the OpenStreetMap
 * credit), kept current as the credit wraps.
 *
 * The corner is MapLibre's node, made with each map: a theme change builds a
 * new map with a new corner, and the old one leaves the DOM. So the watch
 * follows whichever corner is current under `root`, re-pointing one resize
 * observer when the corner node changes, rather than trusting that the node
 * found first is still the one on screen.
 */
function useCreditHeight(rootRef: RefObject<HTMLDivElement | null>): number {
  const [height, setHeight] = useState(0)
  useEffect(() => {
    const root = rootRef.current
    if (!root || typeof ResizeObserver === 'undefined') return
    let watched: HTMLElement | null = null
    // Its first notification for a node arrives on observe.
    const resize = new ResizeObserver(() => {
      if (watched) setHeight(watched.offsetHeight)
    })
    const follow = () => {
      const corner = root.querySelector<HTMLElement>('.maplibregl-ctrl-bottom-left')
      if (corner === watched) return
      if (watched) resize.unobserve(watched)
      watched = corner
      if (corner) resize.observe(corner)
    }
    follow()
    const mutations = new MutationObserver(follow)
    mutations.observe(root, { childList: true, subtree: true })
    return () => {
      mutations.disconnect()
      resize.disconnect()
    }
  }, [rootRef])
  return height
}

export interface NearbyVenuesMapProps {
  marks: readonly VenueMark[]
  openingBounds: LngLatBounds | null
  /** The mark under the pointer, shared with the list beside the map. */
  hoveredMarkId: number | null
  onHoverMark: (markId: number | null) => void
}

/**
 * The "Venues near you" map: every room in the metro as a dot (quiet rooms
 * faded), rooms that share a point as one counted mark, booked rooms named,
 * on the street style of the app's theme. A tap or click opens the mark's
 * card, docked above the credit; the map pans the smallest distance that
 * keeps the selected mark clear of the card and the zoom buttons.
 *
 * Loaded through `next/dynamic` only (NearbyVenuesMapPane): it pulls in
 * MapLibre.
 */
export default function NearbyVenuesMap({
  marks,
  openingBounds,
  hoveredMarkId,
  onHoverMark,
}: NearbyVenuesMapProps) {
  const palette = useGraphPalette()
  const theme: AtlasTheme = palette.isDark ? 'dark' : 'light'
  const { primary, labelText, labelHalo } = palette
  // One setup per theme; the canvas below is keyed on the theme, so a theme
  // change builds a fresh map with this setup.
  const setup = useMemo<RoomsMapSetup>(
    () => ({
      variant: theme,
      sourceId: MARKS_SOURCE_ID,
      layers: nearbyVenuesLayers(theme, { primary, text: labelText, halo: labelHalo }),
      hitLayerId: MARKS_LAYER_ID,
      zoomControlPosition: 'top-right',
    }),
    [theme, primary, labelText, labelHalo],
  )

  const [selectedId, setSelectedId] = useState<number | null>(null)
  // A selection whose mark left the data (a refetch) closes with it.
  const selected = marks.find((mark) => mark.id === selectedId) ?? null

  const features = useMemo(
    () => nearbyVenuesFeatures(marks, theme, selected?.id ?? null),
    [marks, theme, selected?.id],
  )
  const camera = useMemo(
    () => ({
      key: marks.map((mark) => mark.id).join(','),
      bounds: openingBounds,
      padding: OPENING_PADDING_PX,
      maxZoom: OPENING_MAX_ZOOM,
    }),
    [marks, openingBounds],
  )

  // Where the pointer's mark is drawn: set only by the map's own hover, so a
  // hover from the list lights the mark without a tooltip.
  const [anchor, setAnchor] = useState<{
    id: number
    at: RoomsMapAnchor
    placement: TooltipPlacement
  } | null>(null)
  const tooltipMark =
    anchor && anchor.id === hoveredMarkId
      ? (marks.find((mark) => mark.id === anchor.id) ?? null)
      : null

  const rootRef = useRef<HTMLDivElement | null>(null)
  const creditHeight = useCreditHeight(rootRef)
  // The open card's height, with the mark it was measured for, so a card
  // that just opened is never revealed against the previous card's size.
  const [card, setCard] = useState<{ markId: number; height: number } | null>(null)
  // Stable per selection, so the card's observer attaches once per card
  // rather than on every render (each hover re-renders this map).
  const openMarkId = selected?.id ?? null
  const measureCard = useCallback(
    (node: HTMLDivElement | null) => {
      if (!node || openMarkId === null || typeof ResizeObserver === 'undefined') return
      const resize = new ResizeObserver(() =>
        setCard({ markId: openMarkId, height: node.offsetHeight }),
      )
      resize.observe(node)
      return () => resize.disconnect()
    },
    [openMarkId],
  )
  const cardBottom = creditHeight + CARD_GAP_PX

  // One pan per opened card: keyed on the mark alone, so a later change in
  // the card's or the credit's size (a resize, a rotated phone) does not
  // pull back a map the reader has since moved.
  const cardHeight = card && selected && card.markId === selected.id ? card.height : 0
  const reveal: RoomsMapReveal | null =
    selected && cardHeight > 0
      ? {
          key: String(selected.id),
          lng: selected.lng,
          lat: selected.lat,
          insets: {
            top: 0,
            right: ZOOM_COLUMN_PX,
            bottom: cardBottom + cardHeight,
            left: 0,
          },
        }
      : null

  // Escape closes the card wherever focus is: it opens from a click on the
  // canvas, which keyboard focus never reaches.
  useEffect(() => {
    if (openMarkId === null) return
    const onKeyDown = (event: KeyboardEvent) => {
      // An Escape another layer already handled (a popover over the map)
      // closes that layer only.
      if (event.key === 'Escape' && !event.defaultPrevented) setSelectedId(null)
    }
    document.addEventListener('keydown', onKeyDown)
    return () => document.removeEventListener('keydown', onKeyDown)
  }, [openMarkId])

  return (
    // `isolate`: the map's own z-indexes (MapLibre's two-finger hint, the
    // credit above it) order the map, the card and the tooltip, and never
    // reach the page's top bar, tab bar or popovers.
    <div ref={rootRef} data-home-venues-map className="absolute inset-0 isolate">
      <RoomsMapCanvas
        key={theme}
        setup={setup}
        features={features}
        camera={camera}
        hoveredId={hoveredMarkId}
        onHover={(id, at) => {
          const width = rootRef.current?.clientWidth ?? 0
          setAnchor(id !== null && at ? { id, at, placement: tooltipPlacement(at, width) } : null)
          onHoverMark(id)
        }}
        onSelect={setSelectedId}
        reveal={reveal}
        placeholder={<MiniAtlasSkeleton />}
        testId="nearby-venues-canvas"
      />
      {tooltipMark && anchor && (
        <div
          aria-hidden
          data-testid="nearby-venues-tooltip"
          data-placement={`${anchor.placement.align}${anchor.placement.below ? '-below' : ''}`}
          className={cn(
            'pointer-events-none absolute z-[4] whitespace-nowrap rounded-sm border border-border bg-popover px-2 py-1 text-xs text-popover-foreground shadow-sm',
            anchor.placement.align === 'center' && '-translate-x-1/2',
            anchor.placement.align === 'end' && '-translate-x-full',
            !anchor.placement.below && '-translate-y-full',
          )}
          style={{
            // Aligned to a side, the tooltip starts (or ends) just before
            // (or after) the mark, and never past the map's edge.
            left:
              anchor.placement.align === 'start'
                ? Math.max(4, anchor.at.x - 12)
                : anchor.placement.align === 'end'
                  ? Math.min(anchor.placement.width - 4, anchor.at.x + 12)
                  : anchor.at.x,
            top: anchor.placement.below
              ? anchor.at.y + markRadiusPx(tooltipMark) * DOT_HOVER_RADIUS_SCALE + TOOLTIP_GAP_PX
              : anchor.at.y - markRadiusPx(tooltipMark) * DOT_HOVER_RADIUS_SCALE - TOOLTIP_GAP_PX,
          }}
        >
          {markTitle(tooltipMark)}
        </div>
      )}
      {selected && (
        <NearbyVenuesCard
          key={selected.id}
          mark={selected}
          bottomPx={cardBottom}
          maxHeight={`calc(100% - ${cardBottom + CARD_TOP_CLEAR_PX}px)`}
          onClose={() => setSelectedId(null)}
          ref={measureCard}
        />
      )}
    </div>
  )
}
