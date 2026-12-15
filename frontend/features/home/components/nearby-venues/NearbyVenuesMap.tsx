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

/** Space held between the opening view's marks and the map's edges. */
const OPENING_PADDING_PX = { top: 28, right: 28, bottom: 36, left: 28 }

/** The gap between the card and the credit under it, and the map's sides. */
const CARD_GAP_PX = 8

/**
 * The width the top-right zoom buttons take, margin included. A selected mark
 * is panned out of this column as well as from under the card.
 */
const ZOOM_COLUMN_PX = 56

/** The tooltip's gap above the hovered (so grown) mark it names. */
const TOOLTIP_GAP_PX = 6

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
  const [anchor, setAnchor] = useState<{ id: number; at: RoomsMapAnchor } | null>(null)
  const tooltipMark =
    anchor && anchor.id === hoveredMarkId
      ? (marks.find((mark) => mark.id === anchor.id) ?? null)
      : null

  const rootRef = useRef<HTMLDivElement | null>(null)
  const creditHeight = useCreditHeight(rootRef)
  const [cardHeight, setCardHeight] = useState(0)
  // Stable, so the card's observer attaches once per card rather than on
  // every render (each hover re-renders this map).
  const measureCard = useCallback((card: HTMLDivElement | null) => {
    if (!card || typeof ResizeObserver === 'undefined') return
    const resize = new ResizeObserver(() => setCardHeight(card.offsetHeight))
    resize.observe(card)
    return () => resize.disconnect()
  }, [])
  const cardBottom = creditHeight + CARD_GAP_PX

  const reveal: RoomsMapReveal | null =
    selected && cardHeight > 0
      ? {
          key: `${selected.id}:${cardHeight}:${creditHeight}`,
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

  return (
    <div ref={rootRef} data-home-venues-map className="absolute inset-0">
      <RoomsMapCanvas
        key={theme}
        setup={setup}
        features={features}
        camera={camera}
        hoveredId={hoveredMarkId}
        onHover={(id, at) => {
          setAnchor(id !== null && at ? { id, at } : null)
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
          className="pointer-events-none absolute z-[4] -translate-x-1/2 -translate-y-full whitespace-nowrap rounded-sm border border-border bg-popover px-2 py-1 text-xs text-popover-foreground shadow-sm"
          style={{
            left: anchor.at.x,
            top:
              anchor.at.y - markRadiusPx(tooltipMark) * DOT_HOVER_RADIUS_SCALE - TOOLTIP_GAP_PX,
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
          onClose={() => setSelectedId(null)}
          ref={measureCard}
        />
      )}
    </div>
  )
}
