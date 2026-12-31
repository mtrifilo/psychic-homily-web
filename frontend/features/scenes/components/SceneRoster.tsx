'use client'

import { useLayoutEffect, useRef, useState } from 'react'
import Link from 'next/link'
// Deep-imported, not through `@/components/shared` — see the note in
// SceneRooms.tsx and features/scenes/components/index.ts (PSY-1772).
import { BracketLink } from '@/components/shared/BracketLink'
import { LoadFailedStatus } from '@/components/shared/LoadFailedStatus'
import { LoadMoreBracket } from '@/components/shared/LoadMoreBracket'
import { MusicEmbed } from '@/components/shared/MusicEmbed'
import { BRACKET_TAP_TARGET_CLASS } from '@/components/shared/showAllLink'
import { useFocusNewRows } from '@/components/shared/useFocusNewRows'
import { hasRenderableMusic } from '@/lib/musicAvailability'
import { useSceneArtists } from '../hooks'
import { rosterUpcomingLine } from '../sceneRosterLine'
import {
  EntityNameLink,
  EntityNameList,
  SCENE_PROSE_LINK_CLASS,
  SceneSectionHeading,
} from './sceneChrome'
import type { SceneArtist, SceneDetail, SceneRepresentativeEmbed } from '../types'

/**
 * The bands based here: named in one line, and once the reader asks for the
 * whole roster, dated.
 *
 * The two shapes carry different amounts because they answer different
 * questions. The preview is an identity line — who is from here — and stays
 * names and nothing else, so it sits under a calendar without reading as a
 * count of what is coming up. The expanded list is the roster itself, which a
 * reader opens to browse, and there each band states what it has booked.
 *
 * Nothing all-time is printed in either. `show_count` counts every approved
 * show a band has ever played anywhere and `is_active` stays true for months
 * after a last gig; only `upcoming_show_count` and `next_show` answer "can I go
 * see them", which is the question this page is built around.
 *
 * The roster lists every band BASED in the metro, which is a different set from
 * "bands playing here soon": London has 197 upcoming shows and zero based-here
 * artists. That is why this section hides at zero rather than apologising — an
 * empty roster is a fact about where bands live, and a titled section over a
 * 130px collapsed stub was the shape the sparse matrix retired.
 */

/** The first page. Past this, the reader asks for the rest. */
const ROSTER_PAGE_SIZE = 10

/** The endpoint's own ceiling (`maximum: 100` on `limit`). */
const ROSTER_MAX = 100

/**
 * The scene's one open player.
 *
 * OPEN, never behind a disclosure, which is the standing rule for every embed
 * in this product. ONE of them, not one per band: ten players is ten iframes
 * and ten `/api/bandcamp/album-id` resolves on a page whose point is the
 * calendar above it.
 *
 * The caption names the band so the player is attributed without waiting on a
 * third-party iframe to paint, and links it because the pick can come from
 * outside the names line above, which is a page of the roster while the pick is
 * scoped to all of it. It says nothing about the release:
 * `artists.bandcamp_embed_url` is fill-when-empty, and the manual and
 * profile-resolved writers use the same column, so the field establishes no
 * release recency.
 *
 * The link carries its own underline. The caption's type is the sentence-case label tier in
 * the muted tone, where `EntityNameLink`'s default weight bump is nearly
 * invisible and its underline waits for a hover a touch reader never performs.
 */
function RosterEmbed({ embed }: { embed: SceneRepresentativeEmbed }) {
  return (
    <div className="mt-3 max-w-2xl">
      <MusicEmbed
        bandcampAlbumUrl={embed.embed_url}
        artistName={embed.artist_name}
        compact
      />
      <p className="mt-1 text-xs text-muted-foreground">
        Bandcamp{' · '}
        <EntityNameLink
          name={embed.artist_name}
          slug={embed.artist_slug}
          basePath="/artists"
          className={SCENE_PROSE_LINK_CLASS}
          unlinkedClassName=""
        />
      </p>
    </div>
  )
}

/**
 * One band on the expanded roster: its name, and under it what it has booked.
 *
 * A band with nothing booked is a NAME AND NOTHING ELSE. No `0 upcoming`, no
 * "no upcoming shows" — a quiet band is the ordinary state of most of a roster,
 * and forty rows each declaring their own emptiness is the shape this page
 * removes rather than adds.
 *
 * The date links to the show and the room to its own page, so the line is the
 * reader's way into both. Each degrades to plain text on its own: show and
 * venue slugs are both nullable, and neither half may build an href that
 * resolves to an index page instead of the thing named (PSY-1754).
 */
function RosterRow({ artist }: { artist: SceneArtist }) {
  const line = rosterUpcomingLine(artist)
  const day =
    line?.day && line.dayHref ? (
      <Link href={line.dayHref} className={SCENE_PROSE_LINK_CLASS}>
        {line.day}
      </Link>
    ) : (
      line?.day
    )
  const venue = line?.venue ? (
    <EntityNameLink
      name={line.venue.name}
      slug={line.venue.slug}
      basePath="/venues"
      className={SCENE_PROSE_LINK_CLASS}
      unlinkedClassName=""
    />
  ) : null

  return (
    <li className="border-b border-border/40 py-2 last:border-b-0">
      <EntityNameLink name={artist.name} slug={artist.slug} basePath="/artists" />
      {line && (
        <p className="mt-0.5 font-data text-xs text-muted-foreground">
          {line.countText}
          {/* The clause drops whole when the payload can support neither half of
              it, and re-words to `next at {room}` when it can name the room but
              not date it: a room with a comma in front of nothing would read as
              a date the row does not have. */}
          {(day || venue) && (
            <>
              {' · next '}
              {day}
              {day && venue && ', '}
              {!day && venue && 'at '}
              {venue}
            </>
          )}
        </p>
      )}
    </li>
  )
}

export function SceneRoster({
  scene,
  anchorId,
}: {
  scene: SceneDetail
  /** The mobile graph teaser's link-out target (PSY-1472). */
  anchorId?: string
}) {
  // ONE control drives both the page size and the shape, so `expanded` is the
  // reader's single answer to "show me the roster" rather than something
  // derived from how many bands happened to come back. A scene whose whole
  // roster already fits has nothing to widen and would otherwise never reach
  // the dated rows at all.
  const [expanded, setExpanded] = useState(false)
  const [limit, setLimit] = useState(ROSTER_PAGE_SIZE)
  // The hook retains the previous page across a limit change on its own, so the
  // reader keeps looking at the list while the rest of it arrives.
  //
  // The dated fields are asked for only once the reader has opened the roster:
  // they cost the backend a query, and the preview does not print them.
  const { data, isPlaceholderData, isLoadingError, refetch } = useSceneArtists({
    slug: scene.slug,
    limit,
    includeUpcoming: expanded,
  })
  // The first page is read separately, and is what the player and a failed
  // dated read both fall back on.
  //
  // `representative_embed` is derived from the rows the response carries. A
  // wider page usually nominates the same band, because it extends the same
  // ordering, but not when the narrow page held no usable embed and the pick
  // came from the roster-wide fallback: a wider page can then answer for
  // itself and name someone else. Reading the player off the live response
  // would swap the iframe's src under a reader who had pressed play, purely
  // because they asked for more names. Until the reader opens it, this is the
  // same cache entry as the query above and costs no request; after, it is a
  // second entry with a live observer, so the page holds two.
  const { data: firstPage } = useSceneArtists({
    slug: scene.slug,
    limit: ROSTER_PAGE_SIZE,
  })

  // A dated read that FAILS falls back to the page already on screen rather
  // than emptying the section. `placeholderData` cannot cover this: it applies
  // only while a query is pending, so an errored read leaves `data`
  // undefined, and the guard below would unmount a section the reader is
  // reading, along with an embed that may be playing.
  const page = data ?? firstPage
  const artists = page?.artists ?? []

  const total = page?.total ?? artists.length
  const withheld = Math.max(total - artists.length, 0)
  // What one more fetch could actually put on the page — capped, because the
  // endpoint is. The control is LABELLED from this rather than from `total`:
  // a 340-band roster offering "Show all 340" and then delivering 100 breaks
  // its promise on the click, which is worse than naming the ceiling up front.
  const expandTo = Math.min(total, ROSTER_MAX)
  const canExpand = withheld > 0 && artists.length < expandTo
  // Loading errors only: a failed background refresh keeps its rows, and the
  // reader asked for nothing.
  const isOpening = expanded && isPlaceholderData
  const openingFailed = expanded && isLoadingError
  const showsControlBelow = isOpening || openingFailed

  // Only dated rows count: a first page that refreshes behind a waiting or
  // failed read must not take focus from the control.
  const { listRef, controlsRef, markRequest } = useFocusNewRows<HTMLUListElement>(
    expanded && !showsControlBelow ? artists.length : 0
  )
  // Opening the roster moves the pressed control from the names line to under
  // the rows, which is a new element: a keyboard user's focus goes with it.
  // Only after a press: this effect also runs when a page left behind is shown
  // again, and nobody asked for focus then.
  const pressedOnNamesLine = useRef(false)
  useLayoutEffect(() => {
    if (!expanded || !pressedOnNamesLine.current) return
    pressedOnNamesLine.current = false
    controlsRef.current?.querySelector('button')?.focus({ preventScroll: true })
  }, [expanded, controlsRef])

  // Loading and empty both render nothing. A heading that appears, empties and
  // disappears is worse than one that arrives once, and a scene with no
  // based-here bands has no section to draw.
  if (artists.length === 0) return null

  const openRoster = () => {
    // Focus goes to the first band the press adds, or to the first of all when
    // it adds only dates.
    markRequest(canExpand ? artists.length : 0)
    if (!expanded) pressedOnNamesLine.current = true
    setExpanded(true)
    // After a failure `limit` already holds this value unless the roster has
    // changed size since, and setting it again would fetch nothing.
    // A roster under a page keeps the first page's limit: only the dates are new.
    const nextLimit = Math.max(expandTo, ROSTER_PAGE_SIZE)
    if (openingFailed && limit === nextLimit) void refetch()
    else setLimit(nextLimit)
  }

  const embed = firstPage?.representative_embed

  // The control is offered until what it promises is on screen, and it names which of the
  // two things it will do. On a roster that overflows the first page it fetches
  // the rest AND dates them; on one that already fits it fetches only the
  // dates, so it names those. Both set the same state, so there is one expanded
  // shape and one way into it.
  //
  // A read that FAILS leaves the reader in the shape they asked for over the
  // page already on screen, with any shortfall and this same control below,
  // rather than snapping back to a preview they have already left.
  const controlLabel = canExpand
    ? expandTo === total
      ? `Show all ${total} →`
      : `Show ${expandTo} of ${total} →`
    : 'Show upcoming →'

  return (
    <section id={anchorId} className="scroll-mt-20 border-t border-border pt-4">
      <SceneSectionHeading title="Bands based here" note={total} />

      {expanded ? (
        <ul ref={listRef} className="mt-2">
          {artists.map(artist => (
            <RosterRow key={artist.id} artist={artist} />
          ))}
        </ul>
      ) : (
        <p className="mt-2 text-sm leading-relaxed">
          <EntityNameList items={artists} basePath="/artists" />
          {/* The ellipsis marks names one click away, so it rides with the
              WIDENING control only: beside "Show upcoming" no names are
              withheld. Names withheld by the endpoint's ceiling are past any
              control, and the line below names the shown count and the total
              instead. Decorative either way, so it is hidden from assistive
              tech, which reads the control's own label. */}
          {canExpand ? (
            <span aria-hidden="true" className="text-muted-foreground">
              {' … '}
            </span>
          ) : (
            ' '
          )}
          <BracketLink label={controlLabel} onClick={openRoster} />
        </p>
      )}

      {/* Either the ceiling is the thing withholding bands, and the line states
          that without a control that could not deliver, or the rest is on its
          way or has failed, and the control is right below. */}
      {withheld > 0 && (!canExpand || showsControlBelow) && (
        <p className="mt-2 font-data text-xs text-muted-foreground">
          Showing {artists.length} of {total} bands based in {scene.city}
        </p>
      )}

      {showsControlBelow && (
        <div ref={controlsRef} className="flex flex-col items-start sm:mt-2">
          <LoadMoreBracket
            label={controlLabel}
            onPress={openRoster}
            isLoading={isOpening}
            className={BRACKET_TAP_TARGET_CLASS}
          />
          <LoadFailedStatus failed={openingFailed} className="mt-1 empty:mt-0" />
        </div>
      )}

      {/* One gate, so the caption and the player are never rendered apart.

          `hasRenderableMusic` is NECESSARY, not sufficient: it host-anchors the
          stored URL, which is every check available before MusicEmbed mounts
          and asks the resolver. A value that clears it and then resolves to no
          player degrades to MusicEmbed's Bandcamp link when the URL names a
          release, and to nothing when it does not, and in that last case the
          caption stands over blank space. Closing that needs the caption inside
          MusicEmbed, where it could see the resolve. */}
      {embed && hasRenderableMusic({ bandcampAlbumUrl: embed.embed_url }) && (
        <RosterEmbed embed={embed} />
      )}
    </section>
  )
}
