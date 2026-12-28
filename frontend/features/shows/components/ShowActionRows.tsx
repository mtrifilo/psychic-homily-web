'use client'

import Link from 'next/link'
import {
  AddToCollectionButton,
  BracketLink,
  SaveButton,
  ShareButton,
} from '@/components/shared'
import { FollowButton } from '@/components/shared/FollowButton'
import { cn } from '@/lib/utils'
import { entityHref } from '@/lib/entity-slug'
import { showDisplayTitle } from '@/lib/utils/showDisplayTitle'
import { ShowAddToCalendar } from './ShowAddToCalendar'
import { ShowHeaderGroup } from './ShowHeaderGroup'
import {
  showActionRows,
  showSceneLink,
  venueDirectionsUrl,
  type ShowActionId,
  type VenueActionId,
} from './showHeaderRules'
import type { TicketOffer } from '@/lib/tickets/ticketVendors'
import type { ShowLifecycleState } from '@/lib/utils/showTiming'
import type { ShowResponse, VenueResponse } from '../types'

/**
 * Every verb in both rows is at least 44px tall on a phone, the touch target
 * the phone frame draws, and back to its line height from `sm`, where the
 * rows sit beside their labels and the desktop frame draws them dense.
 * `items-center` overrides the bracket's baseline layout so the label sits in
 * the middle of the taller box.
 */
const ACTION_TARGET_CLASS =
  'min-h-11 items-center sm:min-h-0 sm:items-baseline'

/**
 * The rows' quiet onward links: `More at {venue}` and `More shows in {city}`.
 * Their text goes inside one inner span, because a flex container makes each
 * text run and each element its own item and drops the space between the
 * words and the arrow.
 */
const ONWARD_LINK_CLASS = cn(
  'inline-flex text-sm text-muted-foreground transition-colors hover:text-link',
  ACTION_TARGET_CLASS
)

const ROW_CLASS = 'flex flex-wrap items-baseline gap-x-4 sm:gap-y-1.5'

interface ShowActionRowsProps {
  show: ShowResponse
  /**
   * Server-computed, threaded from the route. The calendar verb refuses on a
   * past show by reading it.
   */
  lifecycle: ShowLifecycleState
  /** The header's one `showTicketOffer`; see ShowLeadBlock's prop. */
  offer: TicketOffer | null
  /** Whether LAST TIME HERE renders and carries the scene link instead. */
  sceneInHistory: boolean
}

/**
 * Every action a reader can take, in two labelled rows between the
 * information above and the history below: THIS SHOW and THE VENUE.
 * {@link showActionRows} decides which verb goes in which row; this component
 * maps each verb to its control.
 *
 * Calendar and Save share a row: `ShowAddToCalendar` saves the show as a side
 * effect and dedupes against `SaveButton` through the shared query key, so a
 * reader sees the saved state change beside the verb that changed it.
 *
 * PAST REGISTER: the forward-looking verbs drop out and the archive verbs
 * stay. Neither refusal is written here; each lives beside the thing it
 * governs. `[Save]` stays on a past show: a save already made must survive
 * the show ending, so the verb that creates and clears it cannot disappear
 * underneath it.
 */
export function ShowActionRows({
  show,
  lifecycle,
  offer,
  sceneInHistory,
}: ShowActionRowsProps) {
  const rows = showActionRows({ show, offer, sceneInHistory })
  const venue = show.venues[0]

  return (
    <div
      data-testid="show-action-rows"
      className="mt-4 flex flex-col gap-1.5 border-y border-border/60 pt-2.5 pb-1 sm:gap-2.5 sm:py-3.5"
    >
      <ShowHeaderGroup label="THIS SHOW" data-testid="show-actions-this-show">
        <div className={ROW_CLASS}>
          {rows.show.map(id => (
            <ShowAction
              key={id}
              id={id}
              show={show}
              lifecycle={lifecycle}
              offer={offer}
            />
          ))}
        </div>
      </ShowHeaderGroup>

      {venue && rows.venue.length > 0 && (
        <ShowHeaderGroup label="THE VENUE" data-testid="show-actions-venue">
          <div className={ROW_CLASS}>
            {rows.venue.map(id => (
              <VenueAction key={id} id={id} show={show} venue={venue} />
            ))}
          </div>
        </ShowHeaderGroup>
      )}
    </div>
  )
}

function ShowAction({
  id,
  show,
  lifecycle,
  offer,
}: {
  id: ShowActionId
  show: ShowResponse
  lifecycle: ShowLifecycleState
  offer: TicketOffer | null
}) {
  switch (id) {
    case 'buy':
      if (!offer?.linked) return null
      return (
        // The announced name is "Buy tickets": the ↗ is a VISUAL outbound
        // marker, and letting it into the accessible name has a screen reader
        // read "north east arrow" right before BracketLink's new-tab suffix
        // says the same thing in words.
        <BracketLink
          label="Buy Tickets ↗"
          href={offer.href}
          external
          sponsored={offer.sponsored}
          ugc={offer.ugc}
          ariaLabel="Buy tickets"
          visitorAction="ticket_click"
          className={ACTION_TARGET_CLASS}
        />
      )
    case 'save':
      return (
        // SaveButton's bracket branch defaults to the header-linkbox treatment
        // (12px data face); this row is 14px sans, and one odd bracket mid-row
        // reads as a mistake. The count the Button variant carries is
        // deliberately absent: the row has no counts, and social proof belongs
        // to the attendance module.
        <SaveButton
          showId={show.id}
          variant="bracket"
          hintAlign="start"
          className={cn('font-sans text-sm', ACTION_TARGET_CLASS)}
        />
      )
    case 'calendar':
      // `[Add to calendar]` sits in the verb row rather than on a section
      // header: it exports one event, not a feed.
      return (
        <ShowAddToCalendar
          show={show}
          lifecycle={lifecycle}
          className={ACTION_TARGET_CLASS}
        />
      )
    case 'collection':
      return (
        <AddToCollectionButton
          entityType="show"
          entityId={show.id}
          entityName={showDisplayTitle(
            show.title,
            show.artists.map(artist => artist.name)
          )}
          variant="bracket"
          className={ACTION_TARGET_CLASS}
        />
      )
    case 'share':
      return (
        <ShareButton
          path={show.slug ? `/shows/${show.slug}` : null}
          variant="bracket"
          ariaLabel="Share this show"
          className={ACTION_TARGET_CLASS}
        />
      )
    default:
      return unhandledAction(id)
  }
}

/**
 * Makes a verb added to the rules but not here a type error instead of a
 * control that silently renders nothing.
 */
function unhandledAction(id: never): null {
  void id
  return null
}

function VenueAction({
  id,
  show,
  venue,
}: {
  id: VenueActionId
  show: ShowResponse
  venue: VenueResponse
}) {
  switch (id) {
    case 'directions': {
      const mapsUrl = venueDirectionsUrl(venue)
      if (!mapsUrl) return null
      return (
        <BracketLink
          label="Directions ↗"
          href={mapsUrl}
          external
          // Names both the venue and the destination app: "[Directions ↗]"
          // alone is ambiguous out of context, and which app it hands you to
          // is something BracketLink's generic suffix cannot say.
          ariaLabel={
            venue.name.trim()
              ? `Directions to ${venue.name} on Google Maps`
              : 'Directions on Google Maps'
          }
          className={ACTION_TARGET_CLASS}
        />
      )
    }
    case 'follow':
      // One bracket, not two. Following a venue IS subscribing to its alerts;
      // the alert on/off axis lives on the venue's own page, not in a show's
      // header.
      return (
        <FollowButton
          entityType="venues"
          entityId={venue.id}
          entityName={venue.name}
          variant="bracket"
          bracketLabel="Follow venue"
          className={ACTION_TARGET_CLASS}
        />
      )
    case 'more-at': {
      const href = entityHref('/venues', venue.slug)
      if (!href) return null
      return <OnwardLink href={href}>More at {venue.name}</OnwardLink>
    }
    case 'scene':
      return <ShowSceneOnwardLink show={show} />
    default:
      return unhandledAction(id)
  }
}

/** A quiet onward link with its decorative arrow: `More at {venue} →`. */
function OnwardLink({
  href,
  children,
}: {
  href: string
  children: React.ReactNode
}) {
  return (
    <Link href={href} className={ONWARD_LINK_CLASS}>
      <span>
        {children} <span aria-hidden="true">&rarr;</span>
      </span>
    </Link>
  )
}

/**
 * `More shows in {city} →`, the venue's scene. One component for both places
 * it can render (the end of LAST TIME HERE, or THE VENUE row when that group
 * is absent), so the two cannot word it differently.
 */
export function ShowSceneOnwardLink({ show }: { show: ShowResponse }) {
  const scene = showSceneLink(show)
  if (!scene) return null
  return <OnwardLink href={scene.href}>More shows in {scene.city}</OnwardLink>
}
