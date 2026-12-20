'use client'

import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type Ref,
} from 'react'
import Link from 'next/link'
import { useQueryState } from 'nuqs'
import { ArrowRight, Loader2, RotateCcw, Shuffle } from 'lucide-react'

import { ArtistContextPanel } from '@/components/graph/ArtistContextPanel'
import { CanvasSectionErrorBoundary } from '@/components/shared/CanvasSectionErrorBoundary'
import {
  GraphLoadingBox,
  GraphRetryBox,
  GRAPH_BOX_HEIGHT_CLASS,
  GRAPH_BOX_MIN_HEIGHT_CLASS,
} from '@/components/graph/GraphStateCard'
import {
  GRAPH_BREAKPOINT_PX,
  useContainerWidth,
} from '@/components/graph/useContainerWidth'
import { useReducedMotion } from '@/lib/hooks/common/useReducedMotion'
import {
  ArtistSearch,
  ArtistGraphVisualization,
  useArtist,
  useArtistGraph,
  useArtistGraphCard,
  useFetchArtistGraph,
  type Artist,
} from '@/features/artists'
import {
  collapseTrail,
  pushTrail,
  truncateTrail,
} from '@/components/graph/graphTraversalHistory'
import type { ApiError } from '@/lib/api'
import { useRandomArtistTarget } from '@/features/discovery/useRandomArtistTarget'
import { useSceneDetail, useScenes } from '@/features/scenes/hooks/useScenes'
import { useGeoDefaultScene } from '@/lib/hooks/common/useGeoDefaultScene'
import { useHydrated } from '@/lib/hooks/common/useHydrated'
import { TOOL_LABEL_TIERS } from '@/components/graph/graphLabels'
import { pickSceneEscapeHatches } from './sceneEscapeHatches'
import { buildLabelGraph } from '../labelGraph'
import { buildSceneMap, type SceneMapNode } from '../sceneMap'
import { isGraphOverviewNotBuilt, useGraphOverview } from '../hooks/useGraphOverview'
import { useGraphStartingPoints } from '../hooks/useGraphStartingPoints'
import { anchorFromCatalogTarget, type GraphAnchor } from '../graphAnchor'
import {
  GRAPH_LABEL_PARAM,
  GRAPH_ROOT_PARAM,
  isArtistSlug,
  isLabelSlug,
} from '../graphRootLink'
import { pickRotationSuggestions } from '../startingSuggestions'
import { replayStatusText, useSceneReplay, type SceneReplayController } from '../useSceneReplay'
import { LabelGraphCanvas } from './LabelGraphCanvas'
import { LabelGraphFooter } from './LabelGraphFooter'
import { LabelGraphHeading } from './LabelGraphHeading'
import { SceneMapZeroState } from './SceneMapZeroState'
import { pickVisitorScene, sceneSlugFromPlace } from './visitorScene'

const RANDOM_GRAPH_ATTEMPTS = 3

// Refinement-board pill for "A random rabbit hole" (PSY-1474 F2): primary-
// tinted border/fill, pill radius, 13px medium. Shared by the serendipity
// footer and the empty-state escape hatch so the affordance reads the same.
const SHUFFLE_PILL_CLASS =
  'inline-flex items-center gap-1.5 rounded-full border border-primary/40 bg-primary/10 px-3.5 py-1.5 text-[13px] font-medium text-link transition-colors hover:border-primary/60 hover:bg-primary/15 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-60'

// Trail chip hit-area (PSY-1474 F3): 4px 8px padding, hover background.
const TRAIL_CHIP_CLASS =
  'rounded-md bg-muted/50 px-2 py-1 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground'

/** A lookup that failed because the catalog has no such artist. */
function isNotFound(error: unknown): boolean {
  return (error as ApiError | null)?.status === 404
}

function anchorFromArtist(artist: Artist): GraphAnchor {
  return { id: artist.id, slug: artist.slug, name: artist.name }
}

function toAnchor(node: GraphAnchor): GraphAnchor {
  return { id: node.id, slug: node.slug, name: node.name }
}

/**
 * What the surface is centred on: an artist's graph, or a label's own graph
 * cut out of the whole map. Trail entries are centres too, so a jump back
 * knows which of the two graphs to draw.
 */
interface GraphCenter extends GraphAnchor {
  kind: 'artist' | 'label'
}

function artistCenter(anchor: GraphAnchor): GraphCenter {
  return { ...anchor, kind: 'artist' }
}

function labelCenter(hub: SceneMapNode): GraphCenter {
  return { id: hub.id, slug: hub.slug, name: hub.name, kind: 'label' }
}

// The shared trail helpers copy and slice the entries they are given without
// rebuilding them, so a centre goes in and comes back out with its kind.
function pushCenter(trail: GraphCenter[], centre: GraphCenter): GraphCenter[] {
  return pushTrail(trail, centre) as GraphCenter[]
}

function truncateCenters(trail: GraphCenter[], index: number): GraphCenter[] {
  return truncateTrail(trail, index) as GraphCenter[]
}

/**
 * The zero state's "Try searching for {artist}" line.
 *
 * WHERE THE NAMES COME FROM (PSY-1749): the nightly build's connectivity
 * ranking, served by /graph/starting-points and already resolved against the
 * live catalog, so every offered name is a click that lands. This replaced a
 * hardcoded editorial trio whose names were validated by a fuzzy artist search
 * per name — a search that could reject a real artist for being past the result
 * cutoff, which collapsed the rotation to whichever single name happened to
 * survive and made the same suggestion the answer on every visit.
 *
 * When the endpoint has nothing to offer (a catalog before its first nightly
 * build), the surface falls back to a random catalog artist exactly as before.
 */
function RotatingExample({
  onPick,
}: {
  onPick: (anchor: GraphAnchor) => void
}) {
  const reducedMotion = useReducedMotion()
  const [index, setIndex] = useState(0)
  // Pausing while hovered/focused removes the click-vs-rotation race: the
  // name the user is aiming at can't swap out from under the pointer (or a
  // paused screen reader) mid-crossfade.
  const [isPaused, setIsPaused] = useState(false)

  // Drawn ONCE PER MOUNT, which is what makes the rotation vary across visits:
  // the pool the endpoint returns is stable for an hour, so if the draw were
  // stable too every visit in that window would open on the same name.
  //
  // Safe in a `useState` initializer despite this surface being server-rendered.
  // The suggestion query cannot have resolved by the hydration render, so both
  // the server HTML and the first client render are the skeleton below — the
  // seed cannot change any rendered output until after hydration has committed.
  const [rotationSeed] = useState(() => Math.floor(Math.random() * 0x7fffffff))

  const startingPointsQuery = useGraphStartingPoints()
  const pool = startingPointsQuery.data?.artists
  const suggestions = useMemo(
    () => pickRotationSuggestions(pool ?? [], rotationSeed),
    [pool, rotationSeed],
  )
  const isPoolSettled = !startingPointsQuery.isPending
  const needsFallback = isPoolSettled && suggestions.length === 0

  const { refetch: refetchFallback } = useRandomArtistTarget()
  const [fallback, setFallback] = useState<GraphAnchor | null>(null)
  const [isFallbackSettled, setIsFallbackSettled] = useState(false)

  // Fetching IS the effect here — the fallback name comes from the network,
  // not from anything derivable during render. `cancelled` drops a late
  // result if the surface unmounts or the pool arrives after all.
  useEffect(() => {
    if (!needsFallback) return
    let cancelled = false
    void (async () => {
      try {
        const result = await refetchFallback()
        if (cancelled) return
        const anchor = anchorFromCatalogTarget(result.isError ? undefined : result.data)
        if (anchor) {
          setFallback(anchor)
        }
      } catch {
        // Settle with no suggestion; the zero state still offers search and
        // the shuffle badge, which beats promising a name we can't honor.
      } finally {
        if (!cancelled) setIsFallbackSettled(true)
      }
    })()
    return () => {
      cancelled = true
    }
  }, [needsFallback, refetchFallback])

  // ONE LIST for both sources, so the sentence, pause wrapper and crossfade
  // can't fork between the ranked and fallback paths. Both are already catalog
  // anchors (id + slug + name), so activating either centers the graph directly
  // — there is no name lookup left that could fail on a name just promised.
  const choices = suggestions.length > 0 ? suggestions : fallback ? [fallback] : []

  useEffect(() => {
    if (reducedMotion || isPaused || choices.length < 2) return
    const timer = window.setInterval(() => {
      setIndex(current => (current + 1) % choices.length)
    }, 4000)
    return () => window.clearInterval(timer)
  }, [reducedMotion, isPaused, choices.length])

  // Modulo guard: the offered set can shrink between renders (a background
  // refetch returns a smaller pool, or the ranked path gives way to the single
  // fallback), and a stale index past the new length must never render
  // undefined.
  const activeIndex = choices.length > 0 ? index % choices.length : 0
  const active = choices[activeIndex]

  if (!active) {
    // Nothing offerable yet: hold the name slot open while the pool or the
    // fallback lookup is in flight (no flash of a name that then vanishes),
    // and drop the sentence entirely — never a fragment promising nothing —
    // if both come back empty.
    if (!isPoolSettled || (needsFallback && !isFallbackSettled)) {
      return (
        <p className="text-sm text-muted-foreground">
          Try searching for{' '}
          <span
            aria-hidden="true"
            className="inline-block h-4 w-28 animate-pulse rounded bg-muted align-[-2px] motion-reduce:animate-none"
          />
        </p>
      )
    }
    return null
  }

  return (
    <p className="text-sm text-muted-foreground">
      Try searching for{' '}
      {/* Pause handlers live on the WRAPPER, not on the button: React focus
          events bubble as focusin/focusout, so one pair of handlers here covers
          the button without depending on the button staying interactive. */}
      <span
        onMouseEnter={() => setIsPaused(true)}
        onMouseLeave={() => setIsPaused(false)}
        onFocus={() => setIsPaused(true)}
        onBlur={() => setIsPaused(false)}
      >
        <button
          type="button"
          onClick={() => onPick(active)}
          aria-label={`Search for ${active.name}`}
          className="inline-grid text-left align-baseline font-medium text-foreground underline-offset-4 transition-colors hover:text-link hover:underline focus-visible:text-link focus-visible:underline focus-visible:outline-none"
        >
          {/* All offered names share one grid cell so the line crossfades in
              place (and reserves the widest name's width — no layout jitter).
              Under reduced motion the rotation is frozen AND the fade is
              disabled. */}
          {choices.map((choice, choiceIndex) => (
            <span
              key={choice.id}
              aria-hidden="true"
              className={`col-start-1 row-start-1 ${
                reducedMotion ? '' : 'transition-opacity duration-500 motion-reduce:transition-none'
              } ${choiceIndex === activeIndex ? 'opacity-100' : 'pointer-events-none opacity-0'}`}
            >
              {choice.name}
            </span>
          ))}
        </button>
      </span>
    </p>
  )
}

// One component for both random-rabbit-hole pills (serendipity footer +
// empty-state escape hatch) so the copy, icon, and busy treatment can't drift.
function ShufflePill({ onClick, busy }: { onClick: () => void; busy: boolean }) {
  return (
    <button type="button" onClick={onClick} disabled={busy} className={SHUFFLE_PILL_CLASS}>
      {busy ? (
        <>
          <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
          Finding a rabbit hole…
        </>
      ) : (
        <>
          A random rabbit hole <Shuffle className="size-3.5" aria-hidden="true" />
        </>
      )}
    </button>
  )
}

function TrailChip({
  entry,
  index,
  onJump,
  buttonRef,
}: {
  entry: GraphCenter
  index: number
  onJump: (entry: GraphCenter, index: number) => void
  buttonRef?: Ref<HTMLButtonElement>
}) {
  return (
    <button
      ref={buttonRef}
      type="button"
      onClick={() => onJump(entry, index)}
      className={TRAIL_CHIP_CLASS}
    >
      {entry.name}
    </button>
  )
}

function Trail({
  trail,
  current,
  onJump,
  onReset,
  resetButtonRef,
}: {
  trail: GraphCenter[]
  current: GraphAnchor
  onJump: (entry: GraphCenter, index: number) => void
  onReset: () => void
  resetButtonRef?: Ref<HTMLButtonElement>
}) {
  // Plain local state: the PARENT remounts this component (key = a counter
  // bumped on every trail mutation), so any hop, jump, search, or reset
  // resets the disclosure to collapsed. Deriving "should re-collapse" from
  // trail contents was tried and rejected — id signatures alias when a
  // truncate-then-rehop rebuilds an identical sequence.
  const [isExpanded, setIsExpanded] = useState(false)
  const firstRevealedChipRef = useRef<HTMLButtonElement>(null)
  // Chips read their entry from `trail` by index so the jump receives a
  // `GraphCenter`, the type the trail holds.
  const segments = collapseTrail(trail)
  const isCollapsed = segments.hidden.length > 0 && !isExpanded

  const handleExpand = () => {
    setIsExpanded(true)
    // The disclosure button unmounts on expand; hand focus to the first
    // revealed chip so keyboard users keep their place in the nav.
    window.requestAnimationFrame(() => firstRevealedChipRef.current?.focus())
  }

  return (
    <nav
      aria-label="Graph traversal history"
      className="flex min-h-9 flex-wrap items-center gap-1.5 border-b border-border/50 px-4 py-2 text-xs"
    >
      <span className="mr-1 text-xs text-muted-foreground">
        Trail
      </span>
      {isCollapsed ? (
        <>
          {segments.leading.map(({ index }) => (
            <TrailChip key={`${trail[index].id}-${index}`} entry={trail[index]} index={index} onJump={onJump} />
          ))}
          <button
            type="button"
            aria-label={`Show ${segments.hidden.length} more trail entries`}
            onClick={handleExpand}
            className={TRAIL_CHIP_CLASS}
          >
            … {segments.hidden.length} more
          </button>
          {segments.trailing.map(({ index }) => (
            <TrailChip key={`${trail[index].id}-${index}`} entry={trail[index]} index={index} onJump={onJump} />
          ))}
        </>
      ) : (
        trail.map((entry, index) => (
          <TrailChip
            key={`${entry.id}-${index}`}
            entry={entry}
            index={index}
            onJump={onJump}
            buttonRef={isExpanded && index === 1 ? firstRevealedChipRef : undefined}
          />
        ))
      )}
      {trail.length > 0 && (
        <ArrowRight className="size-3 text-muted-foreground/50" aria-hidden="true" />
      )}
      <span className="font-medium text-foreground" aria-current="page">
        {current.name}
      </span>
      <button
        ref={resetButtonRef}
        type="button"
        onClick={onReset}
        className="ml-auto inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
      >
        <RotateCcw className="size-3" aria-hidden="true" />
        Reset
      </button>
    </nav>
  )
}

/**
 * One row of the connections list: an artist, with its home in the right
 * column. A list without homes (`showsHome` false) has no right column.
 */
interface GraphListRow extends GraphAnchor {
  city?: string
  state?: string
}

function AccessibleGraphList({
  centerName,
  nodes,
  onSelect,
  collapsible = false,
  showsHome = true,
}: {
  centerName: string
  nodes: readonly GraphListRow[]
  onSelect: (node: GraphListRow, trigger: HTMLButtonElement) => void
  collapsible?: boolean
  showsHome?: boolean
}) {
  const list = (
    <ul className="mt-3 divide-y divide-border/50" aria-label={`Artists connected to ${centerName}`}>
      {nodes.map(node => (
        <li key={node.id}>
          <button
            type="button"
            onClick={event => onSelect(node, event.currentTarget)}
            className="flex w-full items-center justify-between gap-3 py-3 text-left hover:text-link"
          >
            <span className="font-medium">{node.name}</span>
            {showsHome && (
              <span className="text-xs text-muted-foreground">
                {[node.city, node.state].filter(Boolean).join(', ') || 'Artist'}
              </span>
            )}
          </button>
        </li>
      ))}
    </ul>
  )

  if (collapsible) {
    return (
      <details className="mt-3 rounded-lg border border-border/50 bg-muted/10 px-4 py-3">
        <summary className="text-sm font-medium">Browse connections as a list</summary>
        <p className="mt-2 text-sm text-muted-foreground">
          Choose an artist for context, then center the graph there to keep exploring.
        </p>
        {list}
      </details>
    )
  }

  return (
    <div className="rounded-lg border border-border/50 bg-muted/10 p-4">
      <h2 className="font-display text-xl font-medium">Connections for {centerName}</h2>
      <p className="mt-1 text-sm text-muted-foreground">
        Choose an artist for context, then center the graph there to keep exploring.
      </p>
      {list}
    </div>
  )
}

/**
 * Escape hatches for the no-connections empty state (PSY-1474 F4): two scene
 * links anchored on the artist's metro plus the random rabbit hole. Mounted
 * only while the empty state is visible, though that no longer saves the
 * request it once did — the footer's nightly link reads the same 10-minute
 * scenes query on every visit, so by the time this mounts the list is already
 * in cache.
 */
function EmptyGraphEscapeHatches({
  city,
  state,
  onShuffle,
  isShuffleBusy,
}: {
  city?: string
  state?: string
  onShuffle: () => void
  isShuffleBusy: boolean
}) {
  const scenesQuery = useScenes()
  const scenes = useMemo(
    () => pickSceneEscapeHatches(scenesQuery.data?.scenes ?? [], city, state),
    [scenesQuery.data, city, state],
  )

  return (
    <div className="flex flex-wrap items-center justify-center gap-2">
      {scenes.map(scene => (
        <Link
          key={scene.slug}
          href={`/scenes/${scene.slug}`}
          className="inline-flex items-center gap-1 rounded-full border border-border/60 bg-muted/30 px-3.5 py-1.5 text-[13px] font-medium text-muted-foreground transition-colors hover:border-border hover:bg-muted hover:text-foreground"
        >
          The {scene.city} scene <ArrowRight className="size-3.5" aria-hidden="true" />
        </Link>
      ))}
      <ShufflePill onClick={onShuffle} busy={isShuffleBusy} />
    </div>
  )
}

/**
 * Which zero-state arm to render, as a pure function of the overview query.
 *
 * Split out so the rule is readable and testable on its own rather than as a
 * chain of ternaries inside JSX — and because "no snapshot yet" being a NORMAL
 * state rather than a failure is the non-obvious part:
 *
 *  - `loading`     — the first fetch is in flight.
 *  - `unavailable` — a settled failure that is NOT "not built yet". The error
 *                    card offers a retry; search is untouched either way.
 *  - `hero`        — nothing to draw: a catalog before its first nightly build
 *                    (the endpoint's 503), or a payload we could not decode.
 *                    Both leave a visitor in the same place, so they share an
 *                    arm — the shipped search-first hero.
 *  - `map`         — a snapshot we can draw.
 */
export function resolveZeroStateView({
  isRootLinkPending,
  isPending,
  isError,
  error,
  hasMap,
}: {
  /** A `?artist=` slug from the URL is still being resolved. */
  isRootLinkPending: boolean
  isPending: boolean
  isError: boolean
  error: unknown
  hasMap: boolean
}): 'loading' | 'unavailable' | 'hero' | 'map' {
  // A PENDING DEEP LINK OUTRANKS EVERYTHING, the drawable map included: the
  // visitor named an artist, and the map arm is about to be replaced by that
  // artist's ego graph. Drawing it first flashes a surface nobody asked for and
  // starts a growth replay against a canvas that is leaving.
  if (isRootLinkPending) return 'loading'
  // A MAP WE ALREADY HAVE ALWAYS WINS. React Query keeps `data` when a
  // background refetch fails, so testing `isError` first would tear a
  // perfectly good on-screen map down and replace it with an error card —
  // or, on a 503 after a database restore, silently revert it to the old
  // hero. Refetches happen on window focus and on reconnect, so this is an
  // ordinary Tuesday, not an edge case. The sibling ego branch in this file
  // has always guarded its error arm with `&& !graph`; this is the same rule.
  if (hasMap) return 'map'
  if (isPending) return 'loading'
  if (isError) return isGraphOverviewNotBuilt(error) ? 'hero' : 'unavailable'
  return 'hero'
}

/**
 * The search-first hero the page opened on before the Map of the Scene
 * (PSY-1474). It is NOT retired: it is the branch for every state where there
 * is no map to draw — a catalog whose first nightly snapshot has not run, a dev
 * seed, a payload we cannot read — and it is what a phone gets above the map's
 * list, since a canvas at that width is a smear with failing tap targets.
 * Extracted from the old inline zero state unchanged.
 */
function ZeroStateHero({
  onShuffle,
  isShuffleBusy,
  onPickSuggestion,
  lookupError,
}: {
  onShuffle: () => void
  isShuffleBusy: boolean
  onPickSuggestion: (anchor: GraphAnchor) => void
  lookupError: string | null
}) {
  return (
    // Deliberately NOT on GRAPH_BOX_HEIGHT_CLASS: this is the zero-state
    // HERO (search-input sibling), not a graph state card — its heights
    // come from the approved /graph concept.
    <div
      className="flex min-h-[420px] flex-col items-center justify-center gap-4 px-6 text-center sm:min-h-[560px]"
      style={{
        backgroundImage: 'radial-gradient(circle, color-mix(in srgb, var(--muted-foreground) 18%, transparent) 1px, transparent 1px)',
        backgroundSize: '22px 22px',
      }}
    >
      <button
        type="button"
        onClick={onShuffle}
        disabled={isShuffleBusy}
        aria-label="Take a random rabbit hole"
        className="flex size-14 items-center justify-center rounded-full border border-primary/40 bg-primary/10 text-primary transition-colors hover:border-primary/60 hover:bg-primary/20 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-60"
        style={{ boxShadow: '0 0 50px color-mix(in srgb, var(--primary) 18%, transparent)' }}
      >
        {isShuffleBusy ? (
          <Loader2 className="size-5 animate-spin" aria-hidden="true" />
        ) : (
          <Shuffle className="size-5" aria-hidden="true" />
        )}
      </button>
      <div className="space-y-1">
        <h2 className="font-display text-2xl font-medium">Explore the graph.</h2>
        <RotatingExample onPick={onPickSuggestion} />
        {lookupError && (
          <p role="status" className="text-xs text-destructive">{lookupError}</p>
        )}
      </div>
    </div>
  )
}

/**
 * `REPLAY · Mar 2019 · 412 ON THE MAP` — the header status line while a growth
 * replay runs (PSY-1737).
 *
 * The text is written straight into the DOM from the transport's frame
 * subscription rather than rendered. Both halves of it change on every frame,
 * and rendering them would re-render the whole Observatory sixty times a second
 * for two words — the same reason the playhead itself is not React state.
 *
 * A `useEffect` here is not a fallback: subscribing to something outside React
 * and unsubscribing on unmount is precisely what an effect is for, and there is
 * no render-time way to attach to a live clock. `useSyncExternalStore` is the
 * wrong tool for the same reason it would be for the playhead — it exists to
 * turn an external change into a RE-RENDER, which is the cost being avoided.
 */
function ReplayStatusLine({ replay }: { replay: SceneReplayController }) {
  const textRef = useRef<HTMLSpanElement>(null)
  const { subscribe, timeline } = replay

  useEffect(() => {
    if (!timeline) return
    let last = ''
    return subscribe(frame => {
      const text = replayStatusText(timeline, frame.progress)
      if (text === last) return
      last = text
      if (textRef.current) textRef.current.textContent = text
    })
  }, [subscribe, timeline])

  // `aria-live` is deliberately absent: the run repaints this every frame, and
  // announcing it would flood a screen reader. The scrubber's slider carries the
  // accessible position instead, where it can be read on demand.
  return <span ref={textRef} className="text-foreground" />
}

// Shared by the serendipity footer's two plain links, which must not drift
// apart: they read as one row of alternatives.
const SERENDIPITY_FOOTER_LINK_CLASS =
  'inline-flex items-center gap-1 text-muted-foreground hover:text-foreground'

/**
 * "Tonight's shows" — the visitor's own scene when we can name one, the global
 * listing otherwise.
 *
 * A nightly scene page is the better answer for a visitor we can place: one
 * city, tonight, at the rooms we track, rather than every city at once. What
 * counts as "can place" is exact city+state, or Census CBSA membership via
 * the member-slug resolve ParseSceneSlug already does (Tempe → Phoenix). See
 * `pickVisitorScene`. An uncapped nearest-scene guess is still refused: this
 * link is silent about where it is sending anyone.
 *
 * The LABEL is fixed; only the href moves. This link sits in a wrap row ahead
 * of the shuffle pill and the resolution lands after mount, so a label that
 * grew a city name would drag its siblings sideways under the reader's cursor.
 *
 * `useHydrated` is what makes it safe to derive an href from browser-only
 * state at all: this page is server-rendered, and the geo suggestion comes out
 * of a sessionStorage cache the server cannot see. Without the gate the server
 * HTML and the hydration render could disagree about where this link points.
 */
function TonightShowsLink() {
  const hydrated = useHydrated()
  const geo = useGeoDefaultScene()
  const scenesQuery = useScenes()
  const scenes = scenesQuery.data?.scenes ?? []
  const exact = useMemo(() => pickVisitorScene(scenes, geo), [scenes, geo])
  // Member-slug resolve only when the list is in and exact city+state missed:
  // GET /scenes/{slug} is how ParseSceneSlug maps tempe-az onto Phoenix. Skip
  // it for a visitor we already placed, and skip it before the list arrives
  // (without the list we cannot apply the quiet-week guard anyway).
  const memberSlug =
    !scenesQuery.isPending && !exact && geo
      ? sceneSlugFromPlace(geo.city, geo.state)
      : ''
  const cbsaQuery = useSceneDetail(memberSlug)
  const scene = useMemo(
    () => pickVisitorScene(scenes, geo, cbsaQuery.data ?? null),
    [scenes, geo, cbsaQuery.data],
  )
  const href = hydrated && scene ? `/scenes/${scene.slug}/tonight` : '/shows'

  return (
    <Link href={href} className={SERENDIPITY_FOOTER_LINK_CLASS}>
      Tonight’s shows <ArrowRight className="size-3.5" aria-hidden="true" />
    </Link>
  )
}

/** The page's outer gutters, shared by the surface and its Suspense fallback. */
const OBSERVATORY_PAGE_CLASS = 'mx-auto w-full max-w-[1600px] px-4 py-6 sm:px-6 lg:px-8'

/** The card that holds the search row and the canvas, on both of the above. */
const OBSERVATORY_CARD_CLASS =
  'overflow-visible rounded-xl border border-border/60 bg-card shadow-sm'

/** The card's first row, which the search box and the status line share. */
const OBSERVATORY_SEARCH_ROW_CLASS =
  'relative z-50 flex flex-col gap-3 border-b border-border/50 p-3 sm:flex-row sm:items-center'

/** Static page chrome, shared by the surface and its Suspense fallback. */
function ObservatoryHeader() {
  return (
    <header className="mb-5 flex flex-col gap-1 sm:flex-row sm:items-end sm:justify-between">
      <div>
        <h1 className="text-xs text-link">
          Music knowledge graph
        </h1>
      </div>
      <p className="max-w-xl text-sm text-muted-foreground sm:text-right">
        Search for an artist, inspect their connections, and hop outward without losing your trail.
      </p>
    </header>
  )
}

/**
 * What `/graph`'s static shell paints while the surface itself streams in.
 *
 * The Observatory reads `?artist=` through nuqs, which reads `useSearchParams`,
 * so it renders inside a Suspense boundary and cannot be part of the prerender.
 * The chrome around it can, and this is that chrome: header, card frame and the
 * search row's height, over the loading box the surface's own first frame shows
 * anyway.
 */
export function GraphObservatorySkeleton() {
  return (
    <div className={OBSERVATORY_PAGE_CLASS}>
      <ObservatoryHeader />
      <section className={OBSERVATORY_CARD_CLASS}>
        {/* The search row is RESERVED, not rendered: an input the shell cannot
            wire up is a control that swallows what a visitor types into it.
            The shared class is what keeps the reservation the right size. */}
        <div className={OBSERVATORY_SEARCH_ROW_CLASS} aria-hidden="true">
          <div className="h-9 max-w-2xl flex-1 rounded-md bg-muted/50" />
        </div>
        <GraphLoadingBox>Mapping the scene…</GraphLoadingBox>
      </section>
    </div>
  )
}

export function GraphObservatory() {
  const { refCallback, containerWidth } = useContainerWidth()
  const [center, setCenter] = useState<GraphCenter | null>(null)
  const [trail, setTrail] = useState<GraphCenter[]>([])
  // Bumped on every trail mutation; keys <Trail> so its local disclosure
  // state resets (re-collapses) on any hop, jump, search, or reset. Mutate
  // trail ONLY through updateTrail below — it owns the epoch bump.
  const [trailEpoch, setTrailEpoch] = useState(0)
  const [selectedNode, setSelectedNode] = useState<GraphAnchor | null>(null)
  const [selectionSource, setSelectionSource] = useState<'canvas' | 'list' | null>(null)
  // A label's graph opens with the label's card showing; its close button and
  // a second click on the hub put it away until the next re-root.
  const [isLabelCardDismissed, setIsLabelCardDismissed] = useState(false)
  const [lookupError, setLookupError] = useState<string | null>(null)
  // The random rabbit hole is the ONLY async lookup left on this surface (the
  // zero state's suggestions now arrive as catalog anchors and center
  // synchronously), so this is a plain flag rather than the tagged union it was
  // when two buttons competed for the busy treatment. The generation counter
  // below still guards it: a search, reset, or hop mid-lookup must not be
  // overwritten by the result that lands afterwards.
  const [isShuffleLookupPending, setIsShuffleLookupPending] = useState(false)
  const panelRef = useRef<HTMLElement>(null)
  const searchInputRef = useRef<HTMLInputElement>(null)
  const listTriggerRef = useRef<HTMLButtonElement | null>(null)
  const resetButtonRef = useRef<HTMLButtonElement>(null)
  const lookupGeneration = useRef(0)

  // The single way to mutate the trail: pairs the state update with the
  // epoch bump so no future mutation site can forget the re-collapse.
  const updateTrail = useCallback(
    (next: GraphCenter[] | ((previous: GraphCenter[]) => GraphCenter[])) => {
      setTrail(next)
      setTrailEpoch(epoch => epoch + 1)
    },
    [],
  )

  const graphQuery = useArtistGraph({
    artistId: center?.kind === 'artist' ? center.id : 0,
    enabled: center?.kind === 'artist',
  })
  const cardQuery = useArtistGraphCard({
    artistId: selectedNode?.id ?? null,
    enabled: selectedNode !== null,
  })
  const {
    refetch: refetchShuffle,
    isFetching: isShuffleFetching,
  } = useRandomArtistTarget()
  const fetchArtistGraph = useFetchArtistGraph()

  // Cancels an in-flight random-rabbit-hole lookup — bumping the generation
  // makes the pending promise a no-op.
  const cancelPendingLookup = useCallback(() => {
    lookupGeneration.current += 1
    setIsShuffleLookupPending(false)
  }, [])

  // `?artist=<slug>` and `?label=<slug>`: the URL's name for what the map is
  // centred on. At most one is set at a time.
  //
  // `history: 'replace'`: the trail above the canvas is this surface's back
  // affordance, and one history entry per hop would put the browser's Back
  // button in competition with it.
  const [rootSlug, setRootSlug] = useQueryState(GRAPH_ROOT_PARAM, { history: 'replace' })
  const [labelParam, setLabelParam] = useQueryState(GRAPH_LABEL_PARAM, { history: 'replace' })

  // The centre and the URL move together, and every re-root goes through here.
  // Publishing at the moment the centre changes, rather than mirroring it from
  // an effect, is what lets the read below treat any disagreement between the
  // two as the URL having moved on its own. A slug-less centre publishes no
  // param: `?artist=` names nobody.
  const centerOn = useCallback((next: GraphCenter | null) => {
    setCenter(next)
    setIsLabelCardDismissed(false)
    void setRootSlug(next?.kind === 'artist' ? next.slug || null : null)
    void setLabelParam(next?.kind === 'label' ? next.slug || null : null)
  }, [setLabelParam, setRootSlug])

  const startAt = useCallback((next: GraphCenter) => {
    centerOn(next)
    updateTrail([])
    setSelectedNode(null)
    setSelectionSource(null)
    setLookupError(null)
    listTriggerRef.current = null
  }, [centerOn, updateTrail])

  const startAtArtist = useCallback(
    (anchor: GraphAnchor) => startAt(artistCenter(anchor)),
    [startAt],
  )

  // The Map of the Scene. Fetched unconditionally rather than only
  // while the zero state is showing: a visitor who resets back to it should get
  // the map they already had, not a second load of a payload that changes once
  // a night. A label's own graph is cut out of the same map.
  const overviewQuery = useGraphOverview()
  const sceneMap = useMemo(
    () => (overviewQuery.data ? buildSceneMap(overviewQuery.data) : null),
    [overviewQuery.data],
  )

  // Who the URL names, or null when it names nobody. A blank `?artist=` and a
  // value that is not slug-shaped both name nobody; `isArtistSlug` is the same
  // rule the link builder applies, so the two halves cannot disagree about
  // which links are honoured.
  const linkedSlug = rootSlug !== null && isArtistSlug(rootSlug) ? rootSlug : null
  // What the URL names and the surface is not already showing.
  const wantedSlug =
    linkedSlug !== null && !(center?.kind === 'artist' && center.slug === linkedSlug)
      ? linkedSlug
      : null
  const rootLinkQuery = useArtist({
    artistId: wantedSlug ?? '',
    enabled: wantedSlug !== null,
  })

  // The label the URL names, by the same rules. An artist in the URL wins over
  // a label beside it.
  const linkedLabelSlug =
    linkedSlug === null && labelParam !== null && isLabelSlug(labelParam) ? labelParam : null
  const wantedLabelSlug =
    linkedLabelSlug !== null && !(center?.kind === 'label' && center.slug === linkedLabelSlug)
      ? linkedLabelSlug
      : null
  const wantedLabelGraph = useMemo(
    () => (wantedLabelSlug !== null && sceneMap ? buildLabelGraph(sceneMap, wantedLabelSlug) : null),
    [sceneMap, wantedLabelSlug],
  )
  // The label's own graph, cut from the loaded map whenever one is centred.
  const labelGraph = useMemo(
    () => (center?.kind === 'label' && sceneMap ? buildLabelGraph(sceneMap, center.slug) : null),
    [center, sceneMap],
  )

  const handleArtistSelect = useCallback(
    (artist: Artist) => {
      cancelPendingLookup()
      startAtArtist(anchorFromArtist(artist))
    },
    [cancelPendingLookup, startAtArtist],
  )

  const handleCenterHere = useCallback(() => {
    if (!center || !selectedNode || selectedNode.id === center.id) return
    cancelPendingLookup()
    const shouldRestoreFocus = selectionSource === 'list'
    updateTrail(previous => pushCenter(previous, center))
    centerOn(artistCenter(toAnchor(selectedNode)))
    setSelectedNode(null)
    setSelectionSource(null)
    listTriggerRef.current = null
    if (shouldRestoreFocus) {
      window.requestAnimationFrame(() => resetButtonRef.current?.focus())
    }
  }, [cancelPendingLookup, center, centerOn, selectedNode, selectionSource, updateTrail])

  const handleTrailJump = useCallback((entry: GraphCenter, index: number) => {
    cancelPendingLookup()
    updateTrail(previous => truncateCenters(previous, index))
    centerOn(entry)
    setSelectedNode(null)
    setSelectionSource(null)
    listTriggerRef.current = null
    window.requestAnimationFrame(() => resetButtonRef.current?.focus())
  }, [cancelPendingLookup, centerOn, updateTrail])

  // Back to the overview: no centre, no trail, no selection, no focus move.
  // Separate from `handleReset` because the URL reaches this state too, and
  // pulling focus into the search box is right for a button press and wrong for
  // a navigation the visitor made somewhere else on the page.
  const clearCenter = useCallback(() => {
    cancelPendingLookup()
    centerOn(null)
    updateTrail([])
    setSelectedNode(null)
    setSelectionSource(null)
    setLookupError(null)
    listTriggerRef.current = null
  }, [cancelPendingLookup, centerOn, updateTrail])

  const handleReset = useCallback(() => {
    clearCenter()
    window.requestAnimationFrame(() => searchInputRef.current?.focus())
  }, [clearCenter])

  // Follow the URL. `?artist=<slug>` names the artist on screen, `?label=<slug>`
  // the label whose own graph is on screen, and no param is the overview, in
  // both directions: `centerOn` above keeps the URL current as the visitor
  // re-roots, and this keeps the surface current when the URL moves on its
  // own: an arrival, the card's link to a label's graph, the nav's own bare
  // `/graph` link, the address bar, a history move.
  //
  // A slug this catalog has no artist for, or that is not a label hub on the
  // map, settles to the overview rather than an error: it is still a link to
  // the map. Dropping the param leaves the URL saying what is on screen.
  useEffect(() => {
    // Present but unusable (blank, or not slug-shaped), or a label beside an
    // artist: drop it, so the URL never keeps naming something the surface is
    // not showing.
    if (rootSlug !== null && linkedSlug === null) void setRootSlug(null)
    if (labelParam !== null && linkedLabelSlug === null) void setLabelParam(null)

    if (wantedSlug !== null) {
      if (rootLinkQuery.data) {
        startAtArtist(anchorFromArtist(rootLinkQuery.data))
        return
      }
      // Only "this catalog has no such artist" retires the link. A 500, or the
      // per-IP limiter this project sees intermittently, is a failure of the
      // lookup and not of the URL: dropping the param there would delete the
      // visitor's deep link, and a reload would no longer name the artist.
      if (rootLinkQuery.isError && isNotFound(rootLinkQuery.error)) void setRootSlug(null)
      return
    }
    if (wantedLabelSlug !== null) {
      // Only a loaded map can say a slug is not one of its hubs. While it
      // loads, or after it fails, the link stands, for the reason above.
      if (!sceneMap) return
      if (wantedLabelGraph) startAt(labelCenter(wantedLabelGraph.hub))
      else void setLabelParam(null)
      return
    }
    // A centred label the loaded map no longer draws (a later snapshot dropped
    // its hub or thinned its roster) settles to the overview, as a link to it
    // does.
    if (center?.kind === 'label' && sceneMap && !labelGraph) {
      clearCenter()
      return
    }
    // The URL already names the centre.
    if (linkedSlug !== null || linkedLabelSlug !== null) return
    // It names nobody. A centre WITH a slug should have been in a param, so
    // the params' absence is a navigation to the bare path and the surface
    // follows it. A slug-less centre publishes no param in the first place,
    // so a missing one says nothing about it and must not clear it.
    if (center?.slug) clearCenter()
  }, [
    center,
    clearCenter,
    labelGraph,
    labelParam,
    linkedLabelSlug,
    linkedSlug,
    rootSlug,
    rootLinkQuery.data,
    rootLinkQuery.error,
    rootLinkQuery.isError,
    sceneMap,
    setLabelParam,
    setRootSlug,
    startAt,
    startAtArtist,
    wantedLabelGraph,
    wantedLabelSlug,
    wantedSlug,
  ])

  const handleCanvasSelect = useCallback((node: GraphAnchor) => {
    cancelPendingLookup()
    listTriggerRef.current = null
    // Second click on the selected node deselects — "put it away", the same
    // toggle grammar useArtistPanelSelection locks on the Section-class
    // surfaces (PSY-1478 review finding: this surface was the one place the
    // gesture didn't release the pin).
    const toggleOff = selectedNode?.id === node.id
    setSelectedNode(toggleOff ? null : node)
    setSelectionSource(toggleOff ? null : 'canvas')
  }, [cancelPendingLookup, selectedNode])

  const handleListSelect = useCallback((node: GraphAnchor, trigger: HTMLButtonElement) => {
    cancelPendingLookup()
    listTriggerRef.current = trigger
    setSelectedNode(node)
    setSelectionSource('list')
  }, [cancelPendingLookup])

  const handlePanelClose = useCallback(() => {
    const trigger = selectionSource === 'list' ? listTriggerRef.current : null
    setSelectedNode(null)
    setSelectionSource(null)
    listTriggerRef.current = null
    if (trigger) {
      window.requestAnimationFrame(() => trigger.focus())
    }
  }, [selectionSource])

  // The hub of a label's graph holds the label's card: a click on it while an
  // artist's card is open goes back to the label's card, and a click while the
  // label's card is open puts it away.
  const handleLabelHubSelect = useCallback(() => {
    cancelPendingLookup()
    listTriggerRef.current = null
    if (selectedNode) {
      setSelectedNode(null)
      setSelectionSource(null)
      setIsLabelCardDismissed(false)
      return
    }
    setIsLabelCardDismissed(dismissed => !dismissed)
  }, [cancelPendingLookup, selectedNode])

  // Focus inside the card leaves with it, so it moves to the trail's Reset
  // rather than falling to the page. Focus elsewhere (Escape pressed in the
  // search box also closes the card) stays where it is.
  const dismissLabelCard = useCallback(() => {
    setIsLabelCardDismissed(true)
    window.requestAnimationFrame(() => {
      const focused = document.activeElement
      if (focused === null || focused === document.body) resetButtonRef.current?.focus()
    })
  }, [])

  // Edge click opened the ConnectionPanel — deselect the node panel so the
  // two inspectors never stack (and the edge-endpoint focus pin isn't
  // suppressed by a lingering selection — PSY-1478). No focus move: the
  // user's attention just shifted to the connection inspector
  // (useArtistPanelSelection convention on the Section-class surfaces).
  const handleConnectionInspectOpen = useCallback(() => {
    setSelectedNode(null)
    setSelectionSource(null)
    listTriggerRef.current = null
  }, [])

  useEffect(() => {
    if (!selectedNode || selectionSource !== 'list') return
    const frame = window.requestAnimationFrame(() => {
      panelRef.current?.focus({ preventScroll: true })
      panelRef.current?.scrollIntoView?.({ block: 'nearest' })
    })
    return () => window.cancelAnimationFrame(frame)
  }, [selectedNode, selectionSource])

  const handleShuffle = useCallback(async () => {
    const requestGeneration = lookupGeneration.current + 1
    lookupGeneration.current = requestGeneration
    setLookupError(null)
    setIsShuffleLookupPending(true)
    try {
      for (let attempt = 0; attempt < RANDOM_GRAPH_ATTEMPTS; attempt += 1) {
        const result = await refetchShuffle()
        if (requestGeneration !== lookupGeneration.current) return
        const anchor = anchorFromCatalogTarget(result.isError ? undefined : result.data)
        if (!anchor) break

        const candidateGraph = await fetchArtistGraph(anchor.id)
        if (requestGeneration !== lookupGeneration.current) return
        const hasCenterLink = candidateGraph.links.some(link =>
          link.source_id === anchor.id || link.target_id === anchor.id,
        )
        if (!hasCenterLink) continue

        startAtArtist(anchor)
        return
      }
    } catch {
      // The shared random-target and graph requests both cross the network;
      // collapse either failure into the same recoverable inline state.
    } finally {
      if (requestGeneration === lookupGeneration.current) {
        setIsShuffleLookupPending(false)
      }
    }
    if (requestGeneration === lookupGeneration.current) {
      setLookupError('No rabbit hole is available right now — try again in a moment.')
    }
  }, [fetchArtistGraph, refetchShuffle, startAtArtist])

  // Zero-state suggestion click (PSY-1474 F1, re-sourced in PSY-1749). Both the
  // ranked suggestions and the random fallback arrive as catalog anchors
  // (id + slug + name), so this centers directly — there is no lookup left that
  // could fail on a name the sentence just promised, and therefore no busy
  // state and no error copy for this affordance.
  const handlePickSuggestion = useCallback((anchor: GraphAnchor) => {
    cancelPendingLookup()
    startAtArtist(anchor)
  }, [cancelPendingLookup, startAtArtist])
  // Derived, not latched, and it ends at the first sign the answer is not
  // immediate — otherwise the surface can be pinned on a spinner it cannot
  // leave, with a drawable map sitting in cache behind it. Three states end it
  // besides success: a settled failure, a query React Query has PAUSED
  // (offline, which never reports an error), and a first attempt that failed
  // (a 429 or 5xx retries for up to a full limiter window before `isError`).
  // The lookup keeps running through all three; if it does land, the effect
  // above still roots on it.
  const isArtistLinkPending =
    wantedSlug !== null &&
    !rootLinkQuery.isError &&
    rootLinkQuery.failureCount === 0 &&
    rootLinkQuery.fetchStatus !== 'paused'
  // A label link waits only on the map. Once the map is in, a hub it names is
  // centred by the effect above before anything else is drawn, and a slug that
  // names no hub is dropped, which ends the wait.
  const isLabelLinkPending =
    wantedLabelSlug !== null && (overviewQuery.isPending || wantedLabelGraph !== null)
  const isRootLinkPending = isArtistLinkPending || isLabelLinkPending

  const zeroStateView = resolveZeroStateView({
    isRootLinkPending,
    isPending: overviewQuery.isPending,
    isError: overviewQuery.isError,
    error: overviewQuery.error,
    hasMap: sceneMap !== null,
  })
  const isCanvasUsable = containerWidth !== null && containerWidth >= GRAPH_BREAKPOINT_PX

  // The growth replay's transport (PSY-1737). Owned HERE rather than inside the
  // map card because the header's status line reads the same clock, and two
  // clocks would be two answers to "what year is on screen".
  //
  // GATED ON THE SURFACE, not just on the data. A run belongs to the drawn map:
  // hand the transport a map only while the map arm is what is actually on
  // screen at a width that draws a canvas. Everything downstream reads that one
  // decision instead of re-deriving it, which is what stops a run outliving the
  // surface hosting it — resize to a phone mid-run, or click a dot to re-root,
  // and the scrubber and its Escape handler unmount while a header that decided
  // for itself would keep ticking `REPLAY · …` with no way left to stop it.
  //
  // It also means no timeline is built (a sort plus two passes over every node)
  // for the ego-graph and hero renders that will never draw a map.
  const replayableMap =
    !center && zeroStateView === 'map' && isCanvasUsable ? sceneMap : null
  const replay = useSceneReplay(replayableMap)

  const isShuffleBusy = isShuffleFetching || isShuffleLookupPending
  const graph = graphQuery.data
  const hasCenterConnections = graph?.links.some(link =>
    link.source_id === graph.center.id || link.target_id === graph.center.id,
  ) ?? false
  // True when the no-connections card is the active surface — it then owns
  // the lookup-error slot (adjacent to its own shuffle pill), not the footer.
  const isEmptyGraph = graph !== undefined && !hasCenterConnections
  const activeTypes = useMemo(
    () => new Set(graph?.links.map(link => link.type) ?? []),
    [graph],
  )

  // Whether the hero — which owns the lookup-error slot when it is on screen —
  // is actually mounted. It is NOT simply "no center": the map arm replaces it
  // on a wide viewport, and the footer has to pick the message up there or a
  // failed shuffle is a dead button with no explanation.
  const isHeroMounted =
    !center && (zeroStateView === 'hero' || (zeroStateView === 'map' && !isCanvasUsable))

  // On a canvas the label's card and an artist's card share one corner, so an
  // open artist card stands in for the label's; in the list layout the
  // label's card heads the list and stays.
  const isLabelCardShown = !isLabelCardDismissed && (!isCanvasUsable || selectedNode === null)

  const heroZeroState = (
    <ZeroStateHero
      onShuffle={handleShuffle}
      isShuffleBusy={isShuffleBusy}
      onPickSuggestion={handlePickSuggestion}
      lookupError={lookupError}
    />
  )

  return (
    <div className={OBSERVATORY_PAGE_CLASS}>
      <ObservatoryHeader />

      <section className={OBSERVATORY_CARD_CLASS}>
        <div className={OBSERVATORY_SEARCH_ROW_CLASS}>
          <ArtistSearch
            ref={searchInputRef}
            onSelect={handleArtistSelect}
            placeholder="Search an artist to begin, or start anywhere on the map"
            className="max-w-2xl flex-1"
          />
          {/* "The whole map" is the wrong caption over a box that is about to
              draw one artist's neighborhood. */}
          {(center || (sceneMap && !isRootLinkPending)) && (
            <p className="shrink-0 text-xs text-muted-foreground">
              {labelGraph ? (
                <>
                  {labelGraph.hub.name} ·{' '}
                  <span className="text-foreground">
                    {labelGraph.artists.length.toLocaleString()} artists
                  </span>
                </>
              ) : center ? (
                <>
                  Centered on <span className="text-foreground">{center.name}</span>
                </>
              ) : replay.isActive ? (
                <ReplayStatusLine replay={replay} />
              ) : (
                <>
                  The whole map ·{' '}
                  <span className="text-foreground">
                    {sceneMap?.artistCount.toLocaleString()} artists
                  </span>
                </>
              )}
            </p>
          )}
        </div>

        {center && (
          <Trail
            key={trailEpoch}
            trail={trail}
            current={center}
            onJump={handleTrailJump}
            onReset={handleReset}
            resetButtonRef={resetButtonRef}
          />
        )}

        {!center ? (
          <div ref={refCallback}>
            {zeroStateView === 'loading' ? (
              <GraphLoadingBox>Mapping the scene…</GraphLoadingBox>
            ) : zeroStateView === 'unavailable' ? (
              // A settled failure that is NOT "no snapshot yet". The search row
              // above is untouched — the map failing must never cost a visitor
              // the one control that always works.
              <GraphRetryBox
                message="The map couldn’t load."
                onRetry={() => overviewQuery.refetch()}
              />
            ) : zeroStateView === 'hero' || !sceneMap ? (
              heroZeroState
            ) : containerWidth === null ? (
              // Width unknown on the FIRST render of a remount — the callback
              // ref has not run yet. Returning to /graph client-side hits this
              // with the snapshot already cached, so without this arm a desktop
              // would paint one frame of the sub-640px treatment (hero + mobile
              // pitch line) before the measurement landed. The centered branch
              // below has always held the box for the same reason.
              <GraphLoadingBox>Mapping the scene…</GraphLoadingBox>
            ) : (
              <>
                {/* Below the canvas breakpoint the hero stays the primary
                    affordance and the map contributes its counts + list. */}
                {!isCanvasUsable && heroZeroState}
                <SceneMapZeroState
                  map={sceneMap}
                  canvasWidth={isCanvasUsable ? containerWidth : null}
                  onSelectArtist={startAtArtist}
                  replay={replay}
                />
              </>
            )}
          </div>
        ) : center.kind === 'label' ? (
          <>
            <div ref={refCallback} className={`relative p-3 ${GRAPH_BOX_MIN_HEIGHT_CLASS}`}>
              {containerWidth === null ? (
                <GraphLoadingBox>Mapping {center.name}…</GraphLoadingBox>
              ) : !sceneMap ? (
                // The map this graph is cut from is gone: a later read of it
                // could not be decoded.
                <GraphRetryBox
                  message="This graph couldn’t load."
                  onRetry={() => overviewQuery.refetch()}
                />
              ) : !labelGraph ? (
                // The map no longer draws this label; the URL effect is
                // settling to the overview.
                <GraphLoadingBox>Mapping {center.name}…</GraphLoadingBox>
              ) : (
                <>
                  {isLabelCardShown && (
                    <LabelGraphHeading
                      graph={labelGraph}
                      className={isCanvasUsable ? 'absolute right-5 top-5 z-40' : 'mb-3'}
                      onClose={dismissLabelCard}
                    />
                  )}
                  {isCanvasUsable ? (
                    <CanvasSectionErrorBoundary
                      sentryTag="graph-label"
                      fallback={(
                        <div role="status" className={`flex items-center justify-center text-sm text-muted-foreground ${GRAPH_BOX_HEIGHT_CLASS}`}>
                          The interactive graph is unavailable. Browse its connections below.
                        </div>
                      )}
                    >
                      <LabelGraphCanvas
                        graph={labelGraph}
                        regions={sceneMap.regions}
                        containerWidth={containerWidth}
                        focusNodeId={selectedNode?.id ?? null}
                        onSelectArtist={handleCanvasSelect}
                        onSelectHub={handleLabelHubSelect}
                        onBackgroundClick={handlePanelClose}
                      />
                    </CanvasSectionErrorBoundary>
                  ) : (
                    <AccessibleGraphList
                      centerName={labelGraph.hub.name}
                      nodes={labelGraph.artists}
                      onSelect={handleListSelect}
                      showsHome={false}
                    />
                  )}
                  {isCanvasUsable && (
                    <AccessibleGraphList
                      centerName={labelGraph.hub.name}
                      nodes={labelGraph.artists}
                      onSelect={handleListSelect}
                      showsHome={false}
                      collapsible
                    />
                  )}
                  {selectedNode && (
                    <ArtistContextPanel
                      className={isCanvasUsable ? 'absolute right-5 top-5 z-40' : 'mt-3'}
                      artistName={selectedNode.name}
                      artistSlug={selectedNode.slug}
                      card={cardQuery.data}
                      isError={cardQuery.isError}
                      onCenter={handleCenterHere}
                      onClose={handlePanelClose}
                      panelRef={panelRef}
                    />
                  )}
                </>
              )}
            </div>
            {labelGraph && sceneMap && (
              <LabelGraphFooter graph={labelGraph} lastMapped={sceneMap.lastMapped} />
            )}
          </>
        ) : (
          <div ref={refCallback} className={`relative p-3 ${GRAPH_BOX_MIN_HEIGHT_CLASS}`}>
            {containerWidth === null || graphQuery.isPending ? (
              <GraphLoadingBox>Mapping {center.name}…</GraphLoadingBox>
            ) : graphQuery.isError && !graph ? (
              <GraphRetryBox
                message="This graph couldn’t load."
                onRetry={() => graphQuery.refetch()}
              />
            ) : isEmptyGraph ? (
              // min-height (not the fixed-height contract): this card is
              // content-driven — the escape hatches wrap to several rows on
              // narrow phones, and growing beats trapping the third hatch in
              // an inner scroll region.
              <div role="status" className={`flex flex-col items-center justify-center gap-3 px-6 py-4 text-center ${GRAPH_BOX_MIN_HEIGHT_CLASS}`}>
                <div className="flex flex-col items-center gap-3">
                  <div>
                    <h2 className="font-display text-2xl font-medium">No mapped connections yet.</h2>
                    <p className="mt-1 max-w-md text-sm text-muted-foreground">
                      {graph.center.name} is in the catalog, but nothing links to it yet. Try a nearby scene or a random rabbit hole.
                    </p>
                  </div>
                  <EmptyGraphEscapeHatches
                    city={graph.center.city}
                    state={graph.center.state}
                    onShuffle={handleShuffle}
                    isShuffleBusy={isShuffleBusy}
                  />
                  {lookupError && (
                    <p role="status" className="text-xs text-destructive">{lookupError}</p>
                  )}
                  <Link
                    href={`/artists/${graph.center.slug}`}
                    className="inline-flex items-center gap-1 text-sm text-link hover:underline underline-offset-4"
                  >
                    Open {graph.center.name}’s page <ArrowRight className="size-3.5" aria-hidden="true" />
                  </Link>
                </div>
              </div>
            ) : graph ? (
              <>
                {graphQuery.isError && (
                  <div role="status" className="mb-3 flex items-center justify-between gap-3 rounded-md border border-border/50 bg-muted/20 px-3 py-2 text-xs text-muted-foreground">
                    <span>Showing saved connections while the latest graph is unavailable.</span>
                    <button
                      type="button"
                      onClick={() => graphQuery.refetch()}
                      className="shrink-0 text-link hover:underline underline-offset-4"
                    >
                      Try again
                    </button>
                  </div>
                )}
                {isCanvasUsable ? (
                  <CanvasSectionErrorBoundary
                    sentryTag="graph-observatory"
                    fallback={(
                      <div role="status" className={`flex items-center justify-center text-sm text-muted-foreground ${GRAPH_BOX_HEIGHT_CLASS}`}>
                        The interactive graph is unavailable. Browse its connections below.
                      </div>
                    )}
                  >
                    <ArtistGraphVisualization
                      data={graph}
                      activeTypes={activeTypes}
                      // Tool-class tier ladder: labels size by DOI/degree
                      // tier, center largest (locked spec).
                      labelTiers={TOOL_LABEL_TIERS}
                      containerWidth={containerWidth}
                      onSelect={handleCanvasSelect}
                      onBackgroundClick={handlePanelClose}
                      onConnectionInspectOpen={handleConnectionInspectOpen}
                      // Pin the focus-dim to the selection (PSY-1478) —
                      // grammar in graphFocus.resolveFocusForeground.
                      focusNodeId={selectedNode?.id ?? null}
                      showLegend={false}
                      canvasDescribedById="observatory-graph-guidance"
                      canvasAriaLabel={`Artist relationship graph for ${graph.center.name}. Use the Browse connections list below to select an artist.`}
                    />
                  </CanvasSectionErrorBoundary>
                ) : (
                  <AccessibleGraphList
                    centerName={graph.center.name}
                    nodes={graph.nodes}
                    onSelect={handleListSelect}
                  />
                )}
                {isCanvasUsable && (
                  <AccessibleGraphList
                    centerName={graph.center.name}
                    nodes={graph.nodes}
                    onSelect={handleListSelect}
                    collapsible
                  />
                )}
                <p id="observatory-graph-guidance" className="sr-only">
                  Select an artist node for details. Use Center here in the details panel to re-root the graph.
                </p>
                {selectedNode && (
                  <ArtistContextPanel
                    className={isCanvasUsable ? 'absolute right-5 top-5 z-40' : 'mt-3'}
                    artistName={selectedNode.name}
                    artistSlug={selectedNode.slug}
                    card={cardQuery.data}
                    isError={cardQuery.isError}
                    onCenter={selectedNode.id !== center.id ? handleCenterHere : undefined}
                    onClose={handlePanelClose}
                    panelRef={panelRef}
                  />
                )}
              </>
            ) : null}
          </div>
        )}
      </section>

      <div className="mt-4 flex flex-wrap items-center gap-x-6 gap-y-3 border-t border-border/50 pt-4 text-sm">
        <span className="font-display text-base font-medium">No artist in mind?</span>
        <Link href="/scenes" className={SERENDIPITY_FOOTER_LINK_CLASS}>
          Your scene <ArrowRight className="size-3.5" aria-hidden="true" />
        </Link>
        <TonightShowsLink />
        <ShufflePill onClick={handleShuffle} busy={isShuffleBusy} />
        {/* The lookup error renders beside the affordance the user most
            likely clicked: the hero when it is mounted (the fallback zero
            state, and the map's sub-640px arm), the no-connections card when
            that surface — which has its own shuffle pill — is active, and this
            footer slot otherwise. "Otherwise" now includes the MAP zero state,
            where the footer's shuffle pill is the only one on screen. */}
        {lookupError && !isHeroMounted && !isEmptyGraph && (
          <p role="status" className="basis-full text-xs text-destructive">{lookupError}</p>
        )}
      </div>
    </div>
  )
}
