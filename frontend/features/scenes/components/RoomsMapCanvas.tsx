'use client'

import {
  type ReactNode,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from 'react'
// Namespace import only: maplibre-gl v6 has no default export (see
// maplibreWorker.ts).
import * as maplibregl from 'maplibre-gl'
import 'maplibre-gl/dist/maplibre-gl.css'
// Aims the worker pool at the vendored copy before any Map is constructed.
import './maplibreWorker'
import { handleBasemapError } from '@/features/scenes/basemap/basemapTelemetry'
import { AtlasMapUnrecoverableError } from '@/features/scenes/atlasViewport'
import { atlasMapContextRefused, watchAtlasMapHealth } from './atlasMapHealth'
import { circleMarkAt } from './mapTapTarget'
import type { AtlasTheme } from '@/features/scenes/basemap/phBasemap'
import {
  ROOMS_MAP_MAX_ZOOM,
  ROOMS_MAP_MIN_ZOOM,
  type RoomsMapLayer,
  roomsMapStyle,
} from './roomsMapStyle'
import { type RevealInsets, revealPanBy } from './roomsMapReveal'
import { useCoarsePointer } from '@/lib/hooks/common/useCoarsePointer'
import { useReducedMotion } from '@/lib/hooks/common/useReducedMotion'
import { cn } from '@/lib/utils'

/**
 * Where the camera should look, and when to look there again.
 *
 * The camera fits `bounds` when the map first loads and again each time `key`
 * changes; a new object with the same key leaves the camera where the reader
 * put it.
 */
export interface RoomsMapCamera {
  /** Changes exactly when the rooms in frame should be refitted. */
  key: string
  /** A south-west / north-east [lng, lat] pair, or null to leave the camera. */
  bounds: [[number, number], [number, number]] | null
  padding: number | maplibregl.PaddingOptions
  maxZoom: number
}

/**
 * What the map is built from. Fixed for the canvas's lifetime: the canvas
 * keeps the setup it mounted with, so a caller that needs a different one
 * remounts the canvas (a React `key`). Pass a referentially stable object (a
 * module constant, or a `useMemo` keyed like the remount key): a new object
 * reads as a changed setup.
 */
export interface RoomsMapSetup {
  /**
   * Which street style to draw. A `dark` map scopes the dark theme's tokens
   * onto its own chrome (the credit pill, the zoom buttons) in either app
   * theme. A `light` map's chrome takes the page's tokens, so a light map
   * belongs only in the light app theme.
   */
  variant: AtlasTheme
  /** The rooms source the canvas declares, fills and writes hover state on. */
  sourceId: string
  /** The caller's layers over the basemap; each draws the rooms source. */
  layers: RoomsMapLayer[]
  /**
   * The CIRCLE layer, one of `layers`, that a pointer hovers and a click or
   * tap hit-tests (circleMarkAt measures a circle's reach).
   */
  hitLayerId: string
  /** Where the zoom buttons sit. The credit owns the bottom edge. */
  zoomControlPosition: 'top-left' | 'top-right'
}

/**
 * A point the reader must be able to see, and what covers the map's edges
 * (a card, the zoom buttons). Each new `key` pans the map the smallest
 * distance that brings the point into the uncovered part (see
 * roomsMapReveal.ts); a point already in it is left where it is.
 */
export interface RoomsMapReveal {
  key: string
  lng: number
  lat: number
  insets: RevealInsets
}

/** Where a hovered room's mark is drawn, in CSS px from the map's top left. */
export interface RoomsMapAnchor {
  x: number
  y: number
}

export interface RoomsMapCanvasProps {
  /** Read when the canvas mounts; see RoomsMapSetup. */
  setup: RoomsMapSetup
  /**
   * The rooms, each carrying the room id as `properties.id`, which the source
   * promotes to the feature id. Positions come from `venuePinPosition` (via
   * `venuePinFeatures`) and nowhere else: it is the privacy gate that keeps
   * an unverified room at its city centre.
   */
  features: GeoJSON.FeatureCollection
  camera: RoomsMapCamera
  /** The room under the pointer, owned by the caller. */
  hoveredId: number | null
  /**
   * Reports a room the pointer entered (with where its mark is drawn, for a
   * tooltip) or left (null), and null when the camera starts to move. The
   * caller owns the id.
   */
  onHover: (id: number | null, anchor: RoomsMapAnchor | null) => void
  /** A point to bring into view; see RoomsMapReveal. */
  reveal?: RoomsMapReveal | null
  /** A click or tap on a room. */
  onSelect: (id: number) => void
  /** Held over the canvas until the map's first full render. */
  placeholder: ReactNode
  testId: string
}

/**
 * A small MapLibre map of rooms on the Atlas street basemap: the lifecycle
 * every such map shares, with what differs between them (the setup, the
 * rooms, the camera, the hover) passed in.
 *
 * The canvas is hidden from assistive tech and cannot be tabbed into, so every
 * room on it must be reachable some other way beside it: the map is a second
 * view of a list, never the only way to something. MapLibre's own zoom
 * controls remain focusable and carry their own labels.
 *
 * A map that cannot draw throws, for the error boundary the caller wraps
 * around this map: a refused WebGL2 context from the mount effect, and the
 * failures the health watcher reports (a style that never loads, a lost
 * context that is not restored; see atlasMapHealth.ts) from render.
 *
 * Import it only from a module loaded through `next/dynamic` with
 * `ssr: false`: it pulls in MapLibre, which must never reach a shared chunk.
 */
export function RoomsMapCanvas({
  setup: setupProp,
  features,
  camera,
  hoveredId,
  onHover,
  reveal = null,
  onSelect,
  placeholder,
  testId,
}: RoomsMapCanvasProps) {
  const containerRef = useRef<HTMLDivElement | null>(null)
  const [map, setMap] = useState<maplibregl.Map | null>(null)
  // Whether the map's style exists. A lost context destroys it, and until the
  // restored style loads, feature-state writes throw and getSource answers
  // undefined; every effect that writes to the style waits on this, and runs
  // again with the current data when it turns true.
  const [styleLive, setStyleLive] = useState(false)
  // A failure MapLibre reports from outside React, rethrown from render.
  const [unrecoverable, setUnrecoverable] =
    useState<AtlasMapUnrecoverableError | null>(null)
  // The hover id last written as feature state, on THIS map instance.
  const appliedHoverRef = useRef<number | null>(null)

  // The setup the canvas mounted with, kept for its lifetime: the style, the
  // chrome class and every source write read this one value, so they cannot
  // disagree. A remount after a hide (same state) rebuilds the same map.
  const [setup] = useState(setupProp)
  const { variant, sourceId } = setup
  useEffect(() => {
    if (process.env.NODE_ENV !== 'production' && setupProp !== setup) {
      console.error(
        'RoomsMapCanvas: setup changed after mount and was ignored; remount the canvas with a React key to apply it, keep the object stable if nothing in it changed, or reload after editing it.',
      )
    }
  }, [setupProp, setup])

  // The handlers the map binds are bound ONCE, with the map. Reading them
  // through refs keeps a new callback identity from tearing the map down.
  // The refs are written after commit, never during render, and in layout
  // effects: those run before paint and before every passive effect of the
  // same commit, so a map event and a passive effect that calls back (the
  // coarse-pointer clear below) both see the last committed callbacks,
  // wherever those effects are declared.
  const onHoverRef = useRef(onHover)
  useLayoutEffect(() => {
    onHoverRef.current = onHover
  }, [onHover])
  const onSelectRef = useRef(onSelect)
  useLayoutEffect(() => {
    onSelectRef.current = onSelect
  }, [onSelect])

  // While the device's primary pointer is coarse (`pointer: coarse`), a room
  // reports no hover and leaves the cursor alone, whatever input sends the
  // mousemove: the browser emulates one before a tap's click, and Safari on
  // iOS drops the click when that mousemove changes the page. A coarse
  // pointer's click hit-tests a tap box rather than the drawn mark
  // (circleMarkAt). A switch to a coarse primary pointer clears a hover this
  // map reported.
  const coarsePointer = useCoarsePointer()
  const coarsePointerRef = useRef(coarsePointer)
  const clearPointerHoverRef = useRef<(() => void) | null>(null)
  useEffect(() => {
    coarsePointerRef.current = coarsePointer
    if (coarsePointer) clearPointerHoverRef.current?.()
  }, [coarsePointer])

  // Plain create/remove, and deliberately NO init guard that survives a hide:
  // a surviving guard ref is the one pattern that broke the previous globe
  // under Cache Components. A fresh map per mount is correct.
  useEffect(() => {
    const container = containerRef.current
    if (!container) return
    const { variant, sourceId, layers, hitLayerId, zoomControlPosition } =
      setup
    if (
      process.env.NODE_ENV !== 'production' &&
      !layers.some((layer) => layer.id === hitLayerId && layer.type === 'circle')
    ) {
      console.error(
        `RoomsMapCanvas: hitLayerId "${hitLayerId}" names no circle layer in setup.layers; nothing will hover or select.`,
      )
    }

    const instance = new maplibregl.Map({
      container,
      // Built per map: MapLibre keeps the style object it is handed, so a
      // remount (a hide and show, a development double mount) must not hand
      // one to a second map.
      style: roomsMapStyle({ variant, sourceId, layers }),
      center: [0, 0],
      zoom: ROOMS_MAP_MIN_ZOOM,
      minZoom: ROOMS_MAP_MIN_ZOOM,
      maxZoom: ROOMS_MAP_MAX_ZOOM,
      // The map sits inside a scrolling page: a plain wheel, or one finger on
      // a touch screen, has to scroll the page, not move the map out from
      // under the reader.
      cooperativeGestures: true,
      attributionControl: false,
    })

    // The half-built map is left alone (see atlasMapContextRefused).
    if (atlasMapContextRefused(instance)) {
      throw new AtlasMapUnrecoverableError('context-refused')
    }

    // Registered first, so the style's own TileJSON fetch, the earliest thing
    // that can fail, is already covered.
    instance.on('error', handleBasemapError)
    // Which failures end the map, and which a map that already draws rides
    // out, is the watcher's rule, and so is whether the style can be written.
    // Attached in this task, before MapLibre can fire the first style.load.
    const health = watchAtlasMapHealth(instance, setUnrecoverable, (live) => {
      // A lost style took the feature state with it.
      if (!live) appliedHoverRef.current = null
      setStyleLive(live)
    })

    // Bottom-LEFT and never covered: the OpenStreetMap credit is an ODbL
    // licensing requirement, not chrome. Not compact, so it is always read
    // rather than behind a toggle.
    instance.addControl(
      new maplibregl.AttributionControl({ compact: false }),
      'bottom-left',
    )
    instance.addControl(
      new maplibregl.NavigationControl({
        showCompass: false,
        visualizePitch: false,
      }),
      zoomControlPosition,
    )
    instance.touchZoomRotate.disableRotation()
    // The canvas is hidden from assistive tech, so it must not be reachable by
    // keyboard either: an aria-hidden element that can hold focus strands it.
    instance.keyboard.disable()
    const canvas = instance.getCanvas()
    canvas.setAttribute('aria-hidden', 'true')
    canvas.setAttribute('tabindex', '-1')

    // `mousemove` fires at pointer rate while the cursor sits on a room, so
    // both the cursor write and the report are guarded: the style never
    // changes after the first frame, and a repeat of the same id would push an
    // identical update through the caller on every frame.
    let reported: number | null = null
    const handleEnter = () => {
      if (coarsePointerRef.current) return
      instance.getCanvas().style.cursor = 'pointer'
    }
    const handleMove = (
      event: maplibregl.MapMouseEvent & { features?: maplibregl.MapGeoJSONFeature[] },
    ) => {
      if (coarsePointerRef.current) return
      const feature = event.features?.[0]
      const id = feature?.id
      if (typeof id !== 'number' || id === reported) return
      reported = id
      // Set here as well as on enter: after a camera move ends a hover, the
      // layer's mouseenter does not fire again for a room still under the
      // pointer, but this does.
      instance.getCanvas().style.cursor = 'pointer'
      const anchor =
        feature?.geometry?.type === 'Point'
          ? instance.project(feature.geometry.coordinates as [number, number])
          : null
      onHoverRef.current(id, anchor ? { x: anchor.x, y: anchor.y } : null)
    }
    // Ends only a hover this map reported, so a pointer leaving a room it
    // never reported (a coarse pointer's) leaves the caller's hover alone.
    const endReportedHover = () => {
      if (reported === null) return
      reported = null
      onHoverRef.current(null, null)
    }
    const handleLeave = () => {
      instance.getCanvas().style.cursor = ''
      endReportedHover()
    }
    clearPointerHoverRef.current = handleLeave
    // A map-wide click resolved through circleMarkAt rather than a layer
    // click, so a coarse pointer's tap reaches a room within 12px of its edge.
    const handleClick = (event: maplibregl.MapMouseEvent) => {
      const id = circleMarkAt(
        instance,
        event.point,
        hitLayerId,
        coarsePointerRef.current,
      )?.id
      if (typeof id === 'number') onSelectRef.current(id)
    }

    instance.on('mouseenter', hitLayerId, handleEnter)
    instance.on('mousemove', hitLayerId, handleMove)
    instance.on('mouseleave', hitLayerId, handleLeave)
    // A camera move (a drag, a pan to reveal a room) carries the room away
    // from where it was reported, and MapLibre sends no mousemove during a
    // drag; the hover ends, and the next mousemove over a room reports it
    // again at its new place.
    instance.on('movestart', endReportedHover)
    // A drag also gives the cursor back to MapLibre's grabbing hand.
    instance.on('dragstart', handleLeave)
    instance.on('click', handleClick)
    instance.on('load', () => {
      setMap(instance)
    })

    return () => {
      health.stop()
      // A hover this map reported does not outlive it (a remount builds a map
      // that reported nothing).
      endReportedHover()
      clearPointerHoverRef.current = null
      // The applied hover belongs to THIS map instance; a new one starts with
      // no feature-state, so a carried id would describe a map that never had
      // it set.
      appliedHoverRef.current = null
      setStyleLive(false)
      setMap((prev) => (prev === instance ? null : prev))
      instance.remove()
    }
  }, [setup])

  useEffect(() => {
    if (!map || !styleLive) return
    const source = map.getSource(sourceId) as
      | maplibregl.GeoJSONSource
      | undefined
    source?.setData(features)
  }, [map, styleLive, sourceId, features])

  useEffect(() => {
    if (!map || !camera.bounds) return
    map.fitBounds(camera.bounds, {
      padding: camera.padding,
      maxZoom: camera.maxZoom,
      animate: false,
    })
    // Keyed on `camera.key`, not on the object: the caller rebuilds the camera
    // on every render, and refitting on identity would fight the reader for
    // the camera. A restored context does not refit either: `map` is the same
    // instance.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [map, camera.key])

  // Each reveal request pans once, when it is made; the reader may move the
  // map away again without it pulling back.
  const reducedMotion = useReducedMotion()
  useEffect(() => {
    if (!map || !reveal) return
    const container = map.getContainer()
    const [dx, dy] = revealPanBy(
      map.project([reveal.lng, reveal.lat]),
      { width: container.clientWidth, height: container.clientHeight },
      reveal.insets,
    )
    if (dx === 0 && dy === 0) return
    map.panBy([dx, dy], { duration: reducedMotion ? 0 : 300 })
    // Keyed on the request, not the object (see the camera above).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [map, reveal?.key])

  // ONE hover id, owned by the caller. The map never sets its own hover state
  // from a pointer event: it reports the room and waits to be told, so a list
  // hover and a map hover cannot light different rooms.
  useEffect(() => {
    if (!map || !styleLive) return
    const previous = appliedHoverRef.current
    if (previous !== null) {
      map.removeFeatureState({ source: sourceId, id: previous }, 'hover')
    }
    if (hoveredId !== null) {
      map.setFeatureState({ source: sourceId, id: hoveredId }, { hover: true })
    }
    appliedHoverRef.current = hoveredId
  }, [map, styleLive, sourceId, hoveredId])

  if (unrecoverable) throw unrecoverable

  return (
    <>
      {/* Held over the canvas until the style has painted, so the box is never
          a flash of empty space. `map` IS the ready signal: it is set in the
          `load` handler, so nothing second-guesses when the placeholder
          lifts. */}
      {!map && placeholder}
      {/* Inline position/inset, NOT Tailwind classes: maplibre-gl.css sets
          `.maplibregl-map { position: relative }` on this node at map init,
          which ties with the `absolute` utility class and, since that
          stylesheet is lazy-loaded after globals.css, wins on order,
          collapsing the container to 0 height, at which point the canvas falls
          back to its 300px default. Inline style always wins. The caller's box
          gives the map its size. */}
      {/* `ph-mini-atlas` bounds the credit to a map narrower than the credit
          pill's shared max-width (globals.css). `dark`: see
          RoomsMapSetup.variant. */}
      <div
        ref={containerRef}
        data-testid={testId}
        className={cn('ph-mini-atlas', variant === 'dark' && 'dark')}
        style={{ position: 'absolute', inset: 0 }}
      />
    </>
  )
}
