'use client'

import { Fragment, useCallback, useMemo, useState } from 'react'
import Link from 'next/link'
import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'
import { ENTITY_LINK_CLASS } from '@/components/shared/entityLink'
import { showPageDate } from '../showPageDate'
import { ShowFlyerPlate } from './ShowFlyerPlate'
import { ShowLeadBlock } from './ShowLeadBlock'
import { ShowActionRows, ShowSceneOnwardLink } from './ShowActionRows'
import { ShowHeaderGroup } from './ShowHeaderGroup'
import { ShowListenModule } from './ShowListenModule'
import { listenCardsForBill } from './showListenCards'
import { saysSoldOut } from './showSaleState'
import { showTicketOffer } from './showTicketLine'
import {
  showHeaderHasAside,
  showHistoryGroups,
  showSceneLink,
} from './showHeaderRules'
import { ShowBillRecurrence } from './ShowBillRecurrence'
import { ShowGigTimeline } from './ShowGigTimeline'
import { flyerImageSrc, sourceVenueName } from './showFlyer'
import { billRecurrenceSegments, type TimelineStop } from './showTimelineCopy'
import {
  basedInPhrase,
  billHometown,
  byBillPosition,
  showTimingInput,
} from '../utils'
import { billView } from '../billView'
import { KindNote } from './PlainNames'
import { UNTITLED_SHOW } from '@/lib/utils/showDisplayTitle'
import type { ShowLifecycleState } from '@/lib/utils/showTiming'
import type {
  ArtistResponse,
  SetType,
  ShowArtistLabel,
  ShowResponse,
  ShowTimelineResponse,
} from '../types'

/**
 * How many of the bill's first artists, in bill order (headliners, then
 * support), have a link that prefetches the whole artist page rather than
 * only its shell. An artist without a page still takes its place. A full
 * prefetch lets a click show the artist at once, and costs one dynamic server
 * render of the artist page per link per show view, so a long bill is capped.
 */
const FULL_PREFETCH_BILL_ARTISTS = 10

/** The `prefetch` for the link of the artist at `billPosition` (0-based). */
function billLinkPrefetch(billPosition: number): true | undefined {
  return billPosition < FULL_PREFETCH_BILL_ARTISTS ? true : undefined
}

/**
 * Support-line annotations, keyed by `set_type`.
 *
 * `opener` is deliberately absent, and the reason has CHANGED without the
 * behaviour changing. It used to be the backend's default for "not the
 * headliner", so annotating it would have marked nearly every support act on
 * nearly every bill. That is no longer true: `set_type` is curated and
 * authoritative, and the neutral default is now `performer` ("on the bill,
 * slot unknown"). What keeps `opener` out today is the DESIGN: the locked show
 * mock renders no role labels on the bill at all. Support acts are `w/` lines
 * and nothing more. Adding role annotations back is a design decision, not a
 * data-quality one, so it needs a call rather than a patch here.
 *
 * `special_guest` predates that mock and still renders. Left alone on purpose:
 * removing a shipped annotation is as much a design change as adding one.
 *
 * A `Map` rather than an object literal on purpose: `set_type` is a bare
 * `string` on the wire (see `types/api.d.ts`) over an unconstrained VARCHAR
 * column, and the `SetType` union here is a hand-maintained narrowing that
 * nothing validates at runtime. An object lookup would walk the prototype
 * chain, so a stored `__proto__` would resolve to `Object.prototype` and
 * crash the server render; `Map.get` has no such hole.
 */
const SUPPORT_SET_TYPE_LABELS = new Map<string, string>([
  ['special_guest', 'special guest'],
])

function SupportSetTypeLabel({ setType }: { setType: SetType }) {
  const label = SUPPORT_SET_TYPE_LABELS.get(setType)
  if (!label) return null
  return (
    <span className="text-sm text-muted-foreground/70 italic"> ({label})</span>
  )
}

/**
 * The labels an act records for, as one bracketed group: `[Epic]`,
 * `[Jealous Butcher · Dead Oceans]`.
 *
 * ONE bracket pair around the whole group, middots inside it, not a bracket
 * per label. Two labels are a single fact about one band; `[A] [B]` reads as
 * two separate affordances, which is what {@link BracketLink} means elsewhere
 * on the page. That is also why this is hand-rolled rather than composed from
 * BracketLink: the brackets here are annotation, and each NAME inside is its
 * own link.
 *
 * The brackets and the middot are decoration, so they are `aria-hidden` and a
 * screen reader gets the word "on" instead: "Modest Mouse on Epic". Without
 * that word the punctuation was the ONLY thing saying "Epic" is a different
 * kind of fact from "Modest Mouse", and hiding it left three proper nouns in
 * a row. Note where the spaces sit: OUTSIDE the hidden spans. A space inside
 * an `aria-hidden` subtree is removed along with it, which runs the label
 * names together as "Jealous ButcherDead Oceans".
 *
 * A missing `slug` renders as plain text: `labels.slug` is nullable in the
 * database and the backend flattens null to "", which would otherwise build a
 * link to `/labels/`.
 */
function BillLabels({
  labels,
  className,
}: {
  labels?: ShowArtistLabel[]
  className?: string
}) {
  if (!labels || labels.length === 0) return null
  return (
    <>
      {' '}
      <span className={cn('font-data font-normal text-link', className)}>
        {/* The space after the connective is its own text node, not a trailing
            space inside the span: accessible-name computation trims each node,
            which is how "on Epic" becomes "onEpic". Two adjacent whitespace
            nodes still paint as one space. */}
        <span className="sr-only">on</span>{' '}
        <span aria-hidden="true">[</span>
        {labels.map((label, index) => (
          <span key={label.id}>
            {index > 0 && (
              <>
                {' '}
                <span aria-hidden="true" className="text-primary/60">
                  &middot;
                </span>{' '}
              </>
            )}
            {label.slug ? (
              <Link
                href={`/labels/${label.slug}`}
                className="hover:underline focus-visible:underline"
              >
                {label.name}
              </Link>
            ) : (
              <span>{label.name}</span>
            )}
          </span>
        ))}
        <span aria-hidden="true">]</span>
      </span>
    </>
  )
}

/**
 * Where an act is from, inline after its labels: `based in Issaquah, WA`,
 * `based in Melbourne, Australia`.
 *
 * Delegates to `billHometown` so the bill obeys the same locked display rule as
 * every other surface: country included UNLESS the state is set and the country
 * is USA/US. An act with nothing placeable renders NO segment, because
 * "Modest Mouse [Epic] Location Unknown" states something the bill was not
 * asked to state.
 *
 * The `based in` prefix is {@link basedInPhrase}, so an act's home city is
 * worded the same wherever it is printed after a name. It is
 * VISIBLE copy, unlike the screen-reader-only connective {@link BillLabels}
 * carries: beside a venue in another city a bare place name reads as where
 * the show is, and the words that fix that belong on the screen. Being
 * visible, they are also the announced text, so no hidden connective can
 * disagree with them.
 */
function BillHometown({
  artist,
  className,
}: {
  artist: ArtistResponse
  className?: string
}) {
  const hometown = basedInPhrase(billHometown(artist))
  if (!hometown) return null
  return (
    <>
      {' '}
      <span className={cn('font-normal text-muted-foreground', className)}>
        {hometown}
      </span>
    </>
  )
}

interface ShowHeaderProps {
  show: ShowResponse
  /**
   * Server-computed lifecycle, threaded to the status line so the sale-state
   * claim can respect the archive (ON SALE is present tense), and to the
   * verbs and the listen heading that change register after the show. Same
   * value the status stripe above this header renders from.
   */
  lifecycle: ShowLifecycleState
  /**
   * The ADMIN/OWNER moderation cluster (edit, delete, status flags),
   * rendered as the last row of the details column behind a small ADMIN
   * label. The caller gates it: pass `undefined` for public viewers so the
   * row, its label and its rule reserve nothing. The public verbs (buy, save,
   * calendar, collect, share) live in {@link ShowActionRows}, not here.
   */
  actions?: React.ReactNode
  /**
   * The archive read behind the two history groups, fetched by the CALLER.
   *
   * A prop rather than a hook here for the same reason `lifecycle` is one: this
   * component's contract is "given a show, render it", and a network dependency
   * inside it would make every consumer, including a share-card layout or a
   * test, need a query client to render a bill.
   *
   * Undefined while it is in flight, or when the caller does not fetch it at
   * all. Both groups self-hide on it, label included, so the header is
   * complete without it.
   */
  timeline?: ShowTimelineResponse
}

/**
 * ShowDetail-specific header block. Owns the bill-position artist rendering
 * (headliners as h1, support as "w/ ..." row) and the date + sold-out badge
 * row directly, and composes everything under the bill from its own modules.
 *
 * THE ORDER, at every width: the bill; when and where and what it costs
 * ({@link ShowLeadBlock}); the description; every action, in two labelled
 * rows ({@link ShowActionRows}); history (ON THIS TOUR, LAST TIME HERE); the
 * admin row. Information first, then actions, then history, so no link sits
 * between two blocks of information and a first-time reader gets the facts
 * of the night before anything asks them to act. The slots are marked in the
 * markup because their ORDER is the design decision.
 *
 * TWO COLUMNS from `lg` WHEN THERE IS SOMETHING FOR THE RIGHT ONE: the flyer
 * at the top and the players under it. A show with neither has no right
 * column and the details take the full width. Below `lg` the right column
 * follows the details, so a phone reads bill, facts, actions, history, then
 * the poster, then the players. `lg` is the narrowest width where a 540px
 * details column and the right column both fit without the action rows or
 * the players wrapping awkwardly.
 *
 * This intentionally diverges from the generic `EntityHeader` — the bill
 * position semantics (`set_type`) and the co-primary venue entity don't
 * fit into `EntityHeader`'s single-string `title` / subtitle-badge shape.
 * See `docs/research/entity-detail-layout-migration.md` for rationale.
 */
export function ShowHeader({
  show,
  lifecycle,
  actions,
  timeline,
}: ShowHeaderProps) {
  // A flyer URL that 404s, or points at a host that blocks hotlinking, is the
  // same situation as no flyer at all, so it drops the plate the same way
  // (and the right column with it when there is no player) rather than
  // leaving a broken-image glyph in a reserved space.
  //
  // The failed URL is stored, not a boolean: an admin can fix `image_url` from
  // the edit drawer on this very page, and the live query then re-renders this
  // component with a new src, which a boolean would keep suppressed until a
  // reload. One slot, so it only forgives FORWARD: switching back to a URL
  // that failed earlier in this mount stays suppressed even if the host has
  // since recovered. Refreshing fixes that, and it is not worth a set.
  const [failedFlyerSrc, setFailedFlyerSrc] = useState<string | null>(null)
  const candidateFlyerSrc = flyerImageSrc(show)
  // ONE value, not a boolean plus a URL. The column rule below and the plate
  // at the foot of this component have to agree about whether there is a
  // flyer; two expressions that must stay in step is an invariant somebody
  // eventually breaks, and the failure mode is a two-column desktop layout
  // with an empty right column.
  const flyerSrc =
    candidateFlyerSrc !== failedFlyerSrc ? candidateFlyerSrc : null
  // Memoised as ordinary prop hygiene, not a correctness requirement: the
  // plate's pre-attach ref holds this in a latest-ref, so its identity no
  // longer affects when that ref attaches.
  const handleFlyerError = useCallback(
    () => setFailedFlyerSrc(candidateFlyerSrc),
    [candidateFlyerSrc]
  )

  // The same zone the status stripe above this block is judged on. They render
  // a few hundred pixels apart, so a page that resolved the venue's calendar
  // two ways could print two different dates in one screenshot.
  const timing = showTimingInput(show)
  // The same room `showTimingInput` picked its zone from, so the spine's marker
  // cannot name one venue while the date beside it is read on another's clock.
  const venue = show.venues?.[0]
  // Sort the whole bill first so every downstream slice — including the
  // `artists[0]` / `artists.slice(1)` fallback below — is position-ordered.
  const artists = [...show.artists].sort(byBillPosition)

  const {
    headliners: effectiveHeadliners,
    plainLead,
    support: effectiveSupport,
  } = billView({ ...show, artists })

  // The spine's own place label. `||` rather than `??`, because
  // venues.city is free text and a blank string is as absent as a null here.
  const showCity = venue?.city?.trim() || show.city?.trim() || ''
  // The show's own stop on its spine, formatted by the same rules as its
  // neighbours.
  //
  // The zone arrives UNRESOLVED, as the room's own column, because the spine
  // marks a guessed day and a pre-resolved zone cannot be told from a known one.
  // Both zone inputs come from `timing`, so this stop is marked on exactly the
  // pair the date line below is marked on. A trimmed venue-then-show state would
  // differ for a room whose own state is blank while the show row carries one,
  // and there it would leave the spine unmarked under a marked header. `state`
  // is also the place label's second half, but only for a stop with no room
  // name: a venue-less show falls through to `CITY, STATE`, which is why the
  // city keeps its own trimmed derivation.
  const currentStop: TimelineStop = {
    event_date: show.event_date,
    timezone: timing.timezone ?? null,
    venue_name: venue?.name,
    city: showCity,
    state: timing.state ?? '',
  }
  // The act the spine follows, named for its landmark. Resolved from the
  // payload's own headliner id against the bill already rendered above, so the
  // name announced is the name printed; the backend picks that id by the same
  // rule `splitBill` does. Falls back to the lead of the rendered bill, which
  // is what the reader sees when the payload has not arrived yet.
  const spineHeadlinerName =
    artists.find(artist => artist.id === timeline?.headliner_artist_id)?.name ??
    effectiveHeadliners[0]?.name

  // ONE offer for the whole header: the status line names the vendor when the
  // anchor is withheld, and the THIS SHOW row renders the anchor when it is
  // not. Null for cancelled, sold-out and past shows, so neither the sale-state
  // words nor the bracket can argue with the stripe.
  const offer = showTicketOffer(show, lifecycle)

  // Derived ONCE and handed down: the right column exists only when there is
  // a player or a flyer, and the listen module renders exactly these cards,
  // so the column and the module read one value. Memoised for the cards'
  // identity across the page's re-renders (an edit toggle, a save banner).
  const listenCards = useMemo(
    () => listenCardsForBill(show.artists),
    [show.artists]
  )
  const hasAside = showHeaderHasAside({
    hasFlyer: flyerSrc !== null,
    hasPlayers: listenCards.length > 0,
  })

  // The same one-derivation rule for history: the LAST TIME HERE lines decide
  // where the scene link goes and whether the history block renders, and the
  // group renders exactly these lines.
  const recurrenceLines = billRecurrenceSegments(
    timeline?.recurrence ?? [],
    artists
  )
  const history = showHistoryGroups({
    hasPreviousOrNext: Boolean(timeline?.previous || timeline?.next),
    recurrenceLineCount: recurrenceLines.length,
  })
  // The scene link closes LAST TIME HERE when that group renders, and
  // otherwise sits in THE VENUE row; one boolean feeds both places.
  const sceneInHistory = history.lastTimeHere && showSceneLink(show) !== null

  return (
    <div
      data-testid="show-header-grid"
      className={cn(
        'grid grid-cols-1 gap-y-6',
        // The right column EXISTS ONLY WHEN THERE IS SOMETHING TO PUT IN IT.
        // A show with no flyer and no player keeps one full-width column
        // rather than reserving a gutter for a placeholder that promises an
        // image or a player that is never coming.
        //
        // EXACTLY TWO CHILDREN by construction: the details column and the
        // right column. A third direct child would be auto-placed into a
        // second row under the details. New modules go INSIDE one of the two.
        hasAside && 'lg:grid-cols-[minmax(0,540px)_minmax(0,1fr)] lg:gap-x-16'
      )}
    >
      <div className="min-w-0" data-testid="show-header-details">
        {/* SLOT: header block. Date, bill, sold-out flag. */}
        <div className="flex items-center gap-2 mb-2">
          {/* A DATE AND NOTHING ELSE. The zone here may be the fallback
              (`FALLBACK_SHOW_TIMEZONE` in `lib/utils/timeUtils`, which carries
              why that day is still the best available answer), so this line
              builds nothing hour-level on it: the start time lives on the lead
              line under the bill and refuses on a guessed zone, as the stripe
              above does for DOORS / MUSIC / TONIGHT.

              A guessed day is MARKED `~`. `features/shows/showPageDate` carries
              which renders mark and which do not: the gig timeline spine below
              prints this same day unmarked, because its zone arrives already
              resolved. */}
          <span className="text-lg font-bold text-link">
            {showPageDate(show.event_date, timing.state, timing.timezone)}
          </span>
          {/* Through the shared derivation, not `show.is_sold_out` directly.
              This page states SOLD OUT twice, here and on the status line
              below, and a present-tense claim guarded in only one of them is
              a claim the other still makes: the badge would sit above a
              status line that has withdrawn it, or above a CANCELLED stripe.
              The flag is the input; whether it may be SAID is
              `saysSoldOut`'s. */}
          {saysSoldOut(show, lifecycle) && (
            <Badge
              variant="secondary"
              className="text-xs font-semibold bg-orange-100 text-orange-800 dark:bg-orange-900/30 dark:text-orange-400"
            >
              SOLD OUT
            </Badge>
          )}
        </div>

        {/* The bill, typeset: who is playing, who they record for, where they
            are from. Labels and hometown sit INLINE with the name rather than
            on their own meta row, so one act reads as one line of type.

            They are inside the h1 on purpose. The heading is the show's title
            and "Modest Mouse [Epic] Issaquah, WA" is that title as the mock
            states it; splitting the annotations out to a sibling would make
            the visual line and the document's heading disagree. The brackets
            and separators are aria-hidden, so the announced name is
            "Modest Mouse Epic Issaquah, WA". */}
        {/* `break-words`: a label or band name can be one long unbroken token
            (a URL-ish name, a 200-character joke name), and in a 540px details
            column or a phone's width an unbreakable token would push the whole
            line past the viewport. */}
        <h1 className="text-2xl md:text-3xl font-bold leading-8 md:leading-9 break-words">
          {effectiveHeadliners.length === 0 && (
            <>
              {plainLead?.name ?? UNTITLED_SHOW}
              <KindNote kind={plainLead?.kind ?? null} className="text-base" />
            </>
          )}
          {effectiveHeadliners.map((artist, index) => (
            <span key={artist.id}>
              {/* Same rule as BillLabels' middot: the glyph is decoration and
                  is hidden, the spaces around it are real text and stay in the
                  accessibility tree, so a co-headline bill is announced as
                  "Modest Mouse ... Califone ..." rather than as a bullet. */}
              {index > 0 && (
                <>
                  {' '}
                  <span
                    aria-hidden="true"
                    className="text-muted-foreground/60 font-normal"
                  >
                    &bull;
                  </span>{' '}
                </>
              )}
              {artist.slug ? (
                <Link
                  href={`/artists/${artist.slug}`}
                  prefetch={billLinkPrefetch(index)}
                  className="hover:text-link transition-colors"
                >
                  {artist.name}
                </Link>
              ) : (
                <span>{artist.name}</span>
              )}
              <BillLabels labels={artist.labels} className="text-base" />
              <BillHometown artist={artist} className="text-base" />
            </span>
          ))}
        </h1>
        {effectiveSupport.length > 0 && (
          // One act per line, hanging under a single `w/`, rather than one
          // comma-run. With hometowns on the line a run reads as garbage:
          // "Califone [Dead Oceans] Chicago, IL, Other Band [Merge] Austin,
          // TX" puts the same comma between a state and the next band. The
          // empty grid cell on lines 2+ is what keeps them aligned under the
          // first name without repeating the marker as text an assistive
          // reader would hear on every line.
          <div className="mt-1 grid grid-cols-[auto_minmax(0,1fr)] gap-x-2 gap-y-0.5 text-lg text-muted-foreground break-words">
            {effectiveSupport.map(({ artist, plain }, index) => (
              <Fragment key={artist ? artist.id : `plain-${index}`}>
                {index === 0 ? (
                  // The trailing space is a real character: the marker and the
                  // name are separate grid cells, so the gap between them is
                  // layout, not text, and a reader that flattens the line would
                  // otherwise get "w/Califone".
                  <span className="italic">w/ </span>
                ) : (
                  // Empty, so it is already absent from the accessibility
                  // tree; it exists only to fill the marker column.
                  <span />
                )}
                {plain ? (
                  <div>
                    <span>{plain.name}</span>
                    <KindNote kind={plain.kind} className="text-sm" />
                  </div>
                ) : (
                  <div>
                    {artist.slug ? (
                      <Link
                        href={`/artists/${artist.slug}`}
                        prefetch={billLinkPrefetch(effectiveHeadliners.length + index)}
                        className={ENTITY_LINK_CLASS.accent}
                      >
                        {artist.name}
                      </Link>
                    ) : (
                      <span className="font-medium text-foreground">
                        {artist.name}
                      </span>
                    )}
                    {/* Both annotations at one size: they are the same class of
                        fact and sit on the same line under an 18px name. */}
                    <BillLabels labels={artist.labels} className="text-sm" />
                    <BillHometown artist={artist} className="text-sm" />
                    {/* LAST, after the hometown. The mock's locked sequence is
                        name, labels, hometown with nothing interposed, and this
                        annotation predates the mock (see
                        SUPPORT_SET_TYPE_LABELS). Keeping it but putting it at
                        the end of the line is what lets both be true. */}
                    <SupportSetTypeLabel setType={artist.set_type} />
                  </div>
                )}
              </Fragment>
            ))}
          </div>
        )}

        {/* SLOT: when, where, what it costs. The lead line, the address, the
            facts line and the ticket status line; see ShowLeadBlock. */}
        <ShowLeadBlock show={show} lifecycle={lifecycle} offer={offer} />

        {/* The show's own description is information, so it reads with the
            facts above and before anything asks the reader to act. */}
        {show.description && (
          <p className="mt-4 text-muted-foreground">{show.description}</p>
        )}

        {/* SLOT: actions. Every public verb, in the THIS SHOW and THE VENUE
            rows; see ShowActionRows. */}
        <ShowActionRows
          show={show}
          lifecycle={lifecycle}
          offer={offer}
          sceneInHistory={sceneInHistory}
        />

        {/* SLOT: attendance. Going / interested / "I was there" counts land
            here, under the actions and above the history. Deliberately empty:
            the counts are designed but not built, and reserving visible blank
            space for them would read as a broken module. Nothing enforces this
            position, so treat it as the intent it is, not a guarantee. */}

        {/* SLOT: history. Both groups read the same archive fetch and both
            self-hide with their labels: the headliner's route first, then what
            this place already knows about each act. Last in the public column
            because it is where the reader goes next, not what the night is. */}
        {(history.onThisTour || history.lastTimeHere) && (
          <div className="mt-4 flex flex-col gap-2.5 sm:gap-3">
            <ShowGigTimeline
              current={currentStop}
              previous={timeline?.previous ?? null}
              next={timeline?.next ?? null}
              headlinerName={spineHeadlinerName}
            />
            <ShowBillRecurrence
              segments={recurrenceLines}
              onward={sceneInHistory ? <ShowSceneOnwardLink show={show} /> : null}
            />
          </div>
        )}

        {/* SLOT: admin. The moderation controls, the last row of the details
            column; rendered only when the caller passes controls, so nothing
            reserves space for them for any other viewer. */}
        {actions && (
          <div className="mt-4 border-t border-border/60 pt-3">
            <ShowHeaderGroup label="ADMIN" inline data-testid="show-admin-row">
              {actions}
            </ShowHeaderGroup>
          </div>
        )}
      </div>

      {/* SLOT: the right column, the flyer at the top and the players under
          it. LAST in the document at every width, and the reason goes both
          ways. On a phone the columns stack, and a full-width flyer at the top
          pushed the date, the bill and the venue clean off the first screen,
          which is the opposite of what somebody checking a show on their phone
          came for; here the typeset facts come first and the poster follows
          them. For a screen reader, at every width, the bill is the content
          and the flyer and players are the supplement, which is the order they
          are announced in. */}
      {hasAside && (
        <div
          data-testid="show-header-aside"
          className="flex min-w-0 flex-col gap-6"
        >
          {flyerSrc && (
            <ShowFlyerPlate
              // Deliberately NOT keyed on the URL, matching
              // CollectionCoverImage. The plate's pre-attach ref is
              // identity-stable, so it cannot re-read a reused node whose
              // state still describes the previous image, and a later failure
              // is caught by `onError`, which React attaches at element
              // creation. Keying would only cost the browser's seamless swap:
              // it keeps painting the current flyer until the replacement has
              // fully loaded, instead of blanking the column for the length of
              // a third-party fetch every time an admin fixes an `image_url`.
              src={flyerSrc}
              credit={sourceVenueName(show)}
              onError={handleFlyerError}
            />
          )}
          <ShowListenModule cards={listenCards} lifecycle={lifecycle} />
        </div>
      )}
    </div>
  )
}
