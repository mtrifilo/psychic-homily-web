'use client'

import { useState } from 'react'
import Link from 'next/link'
import { ArrowLeft, Loader2 } from 'lucide-react'
import { useQueryClient } from '@tanstack/react-query'
import { useShow, useShowTimeline } from '../hooks/useShows'
import { canModerateShow } from '../utils'
import { getErrorStatus } from '@/lib/errors'
import {
  useSetShowSoldOut,
  useSetShowCancelled,
  useSetShowTicketLink,
} from '@/lib/hooks/admin/useAdminShows'
import { useAuthContext } from '@/lib/context/AuthContext'
import { queryKeys } from '@/lib/queryClient'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import { Button } from '@/components/ui/button'
import { EntityDetailLayout, EntityDetailContainer, RevisionHistory } from '@/components/shared'
import { EntityCollections } from '@/features/collections'
import { EntityChartRankBadge, useChartEntityRank } from '@/features/charts'
import { EntityTagList } from '@/features/tags'
import { CommentThread, FieldNotesSection } from '@/features/comments'
import { discussionsEnabled, fieldNotesEnabled } from '@/lib/featureSwitches'
import {
  EntityEditDrawer,
  EntitySaveSuccessBanner,
  useEntitySaveSuccessBanner,
} from '@/features/contributions'
import { DeleteShowDialog } from './DeleteShowDialog'
import { ShowHeader } from './ShowHeader'
import { showTicketOffer } from './showTicketLine'
import { ShowActions } from './ShowActions'
import { ShowCrewAttribution } from './ShowCrewAttribution'
import { ShowProvenanceLine } from './ShowProvenanceLine'
import { ShowDiscoveryRails } from './ShowDiscoveryRails'
import { ShowStatusStripe } from './ShowStatusStripe'
import type { ShowLifecycleState } from '@/lib/utils/showTiming'
import { showDisplayTitle } from '@/lib/utils/showDisplayTitle'
import { titleFallbackNames } from '../billView'
import type { ShowAlsoTonightResponse } from '../showRails'
import type { VenueShowsResponse } from '@/features/venues/types'

interface ShowDetailProps {
  showId: string | number
  /**
   * Where the show sits on the venue's calendar, computed ON THE SERVER (see
   * the show route) and threaded to every module whose register depends on it:
   * the status stripe, the header (ticket line and sold-out badge), the listen
   * module's heading, the field notes' empty state, and the discovery rails. A
   * prop rather than a hook because this component runs on the client; see
   * `getShowLifecycleState` for the boundary and why it is not the reader's.
   *
   * Cancellation is deliberately NOT folded in here. It is a data flag the
   * live query already tracks, so the stripe follows an admin's toggle
   * immediately while the clock half stays frozen at what the server saw.
   */
  lifecycle: ShowLifecycleState
  /**
   * The instant the route rendered at, in ISO form, read on the SERVER beside
   * `lifecycle` and for the same reason: the discovery rails order a night by
   * which of its shows have started, and this component renders on the server
   * and again on the hydrating client. Two clock reads could order the rows two
   * ways and fail hydration for the whole page.
   *
   * REQUIRED, so that cannot happen by omission. It is produced one place, by
   * the route's own `toISOString()`, which is why nothing here re-validates it.
   */
  renderedAt: string
  /**
   * Both discovery rails as the SERVER fetched them, threaded straight through
   * to `ShowDiscoveryRails` — see its own props for why they are seeded there
   * rather than on the route.
   */
  initialAlsoTonight?: ShowAlsoTonightResponse
  initialVenueShows?: VenueShowsResponse
}

export function ShowDetail({
  showId,
  lifecycle,
  renderedAt,
  initialAlsoTonight,
  initialVenueShows,
}: ShowDetailProps) {
  const now = new Date(renderedAt)
  const queryClient = useQueryClient()
  const { data: show, isLoading, error } = useShow(showId)
  const { isAuthenticated, user } = useAuthContext()
  const isAdmin = !!(isAuthenticated && user?.is_admin)

  const [isEditing, setIsEditing] = useState(false)
  const [isDeleteDialogOpen, setIsDeleteDialogOpen] = useState(false)
  const saveBanner = useEntitySaveSuccessBanner()
  // PSY-1420: only mount a sidebar column when the show actually ranks —
  // EntityDetailLayout treats any sidebar ReactNode as present, so we must
  // not pass the self-hiding badge alone (that would leave an empty aside).
  const chartRank = useChartEntityRank(
    'show',
    show?.id ?? 0,
    'quarter',
    { enabled: !!show?.id }
  )

  // The history groups' archive read, owned here rather than inside
  // ShowHeader so that component stays renderable without a query client. Its
  // own query rather than a field on the show payload, so the two facts cost
  // nothing on the surfaces that read a show without rendering this page
  // (share cards, JSON-LD, the edit form).
  //
  // Keyed on the numeric id, which the show route seeds server-side, so on a
  // cold load both modules are in the first paint instead of shifting the bill
  // down when they arrive.
  const timeline = useShowTimeline(show?.id)

  // Admin mutations for status flags
  const setSoldOutMutation = useSetShowSoldOut()
  const setCancelledMutation = useSetShowCancelled()
  const setTicketLinkMutation = useSetShowTicketLink()

  // ONE moderation predicate, read from the shared definition rather than
  // re-derived here. Delete, status flags, direct edit, and the whole
  // ShowActions cluster all gate on admin-or-owner; the named aliases below
  // exist so the day one of them narrows (say, delete goes admin-only) the
  // change is a one-line edit at the definition, not a hunt through the render
  // tree. The one deliberate exception: ShowActions' own Edit BUTTON is
  // admin-only (moderation chrome) — an owner's edit path is the provenance
  // line's [Edit], through the same drawer.
  const canModerate = canModerateShow({
    submittedBy: show?.submitted_by,
    viewerId: user?.id,
    isAdmin,
  })

  // Check if user can delete: admin or show owner
  const canDelete = canModerate

  // Check if user can manage status flags: admin or show owner
  const canManageStatus = canModerate

  // PSY-563: shows route through the EntityEditDrawer + show direct-save
  // path. The suggest-edit pipeline is intentionally NOT extended to
  // shows (PSY-461 / PSY-489); the drawer dispatches show saves to
  // /shows/{id} PUT via useShowEdit. An alias of the predicate above, not a
  // fresh derivation — the "one predicate" comment only holds if every gate
  // actually routes through the definition.
  const canEditShow = canModerate

  const handleToggleSoldOut = () => {
    if (!show) return
    setSoldOutMutation.mutate({ showId: show.id, value: !show.is_sold_out })
  }

  const handleToggleCancelled = () => {
    if (!show) return
    setCancelledMutation.mutate({ showId: show.id, value: !show.is_cancelled })
  }

  // Asked of the show WITHOUT its approval, so the toggle appears only where the
  // approval decides the link. A paid or free-show link needs none, and a past,
  // cancelled or sold-out show offers no tickets.
  const unapprovedOffer = show
    ? showTicketOffer({ ...show, show_ticket_link: false }, lifecycle)
    : null
  const canToggleTicketLink = isAdmin && unapprovedOffer?.linked === false

  const handleToggleTicketLink = () => {
    if (!show) return
    setTicketLinkMutation.mutate({
      showId: show.id,
      value: !show.show_ticket_link,
      ticketUrl: show.ticket_url ?? undefined,
    })
  }

  if (isLoading) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
      </div>
    )
  }

  if (error) {
    const errorMessage =
      error instanceof Error ? error.message : 'Failed to load show'
    const is404 = getErrorStatus(error) === 404

    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <div className="text-center">
          <h1 className="text-2xl font-bold mb-2">
            {is404 ? 'Show Not Found' : 'Error Loading Show'}
          </h1>
          <p className="text-muted-foreground mb-4">
            {is404
              ? "The show you're looking for doesn't exist or has been removed."
              : errorMessage}
          </p>
          <Button asChild variant="outline">
            <Link href="/shows">
              <ArrowLeft className="h-4 w-4 mr-2" />
              Back to Shows
            </Link>
          </Button>
        </div>
      </div>
    )
  }

  if (!show) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <div className="text-center">
          <h1 className="text-2xl font-bold mb-2">Show Not Found</h1>
          <p className="text-muted-foreground mb-4">
            The show you&apos;re looking for doesn&apos;t exist.
          </p>
          <Button asChild variant="outline">
            <Link href="/shows">
              <ArrowLeft className="h-4 w-4 mr-2" />
              Back to Shows
            </Link>
          </Button>
        </div>
      </div>
    )
  }

  const artists = show.artists
  const showTitle = showDisplayTitle(show.title, titleFallbackNames(show))

  return (
    <>
      {/* The status stripe is the page's first line in every state, including
          cancellation. It replaces the destructive Alert that used to sit
          here: the same fact, said once, in the one place a reader has learned
          to look, instead of twice within a screen of itself. */}
      <ShowStatusStripe show={show} lifecycle={lifecycle} />

      <EntityDetailLayout
        fallback={{ href: '/shows', label: 'Shows' }}
        entityName={showTitle}
        sidebar={
          chartRank.data?.rank != null ? (
            <EntityChartRankBadge entityType="show" entityId={show.id} />
          ) : undefined
        }
        header={
          <ShowHeader
            show={show}
            lifecycle={lifecycle}
            timeline={timeline.data}
            actions={
              // Gated HERE and only here (ShowActions carries no internal
              // guard): the cluster is admin/owner-only, and handing
              // ShowHeader an element that renders null would still paint the
              // ADMIN row's label and rule for every public viewer.
              canModerate ? (
                <ShowActions
                  show={show}
                  isAdmin={isAdmin}
                  canDelete={canDelete}
                  canManageStatus={canManageStatus}
                  isEditing={isEditing}
                  onToggleEdit={() => setIsEditing(!isEditing)}
                  onOpenDelete={() => setIsDeleteDialogOpen(true)}
                  onToggleSoldOut={handleToggleSoldOut}
                  onToggleCancelled={handleToggleCancelled}
                  onToggleTicketLink={
                    canToggleTicketLink ? handleToggleTicketLink : undefined
                  }
                  isTicketLinkPending={setTicketLinkMutation.isPending}
                  ticketLinkError={setTicketLinkMutation.error?.message ?? null}
                  isSoldOutPending={setSoldOutMutation.isPending}
                  isCancelledPending={setCancelledMutation.isPending}
                />
              ) : undefined
            }
          />
        }
      >
        {/* Page-level "Changes saved" banner. Mirrors the artist / venue /
            release / label / festival detail pages — fed by the
            EntityEditDrawer's onSuccess callback (PSY-563). Show edits
            still run through an admin/owner-only direct-save path
            (PSY-461 / PSY-489); the suggest-edit pipeline is intentionally
            NOT extended to shows. */}
        <EntitySaveSuccessBanner visible={saveBanner.isVisible} />

        {/* SLOT: the rails row, "also tonight in this metro" beside "more at
            this venue". It is the page's next click, so it is the first of the
            page's modules under the header, before In Collections and Field
            Notes. Renders nothing at all when neither rail has rows, so a quiet
            night and a room with no other dates cost this page no space. */}
        <ShowDiscoveryRails
          show={show}
          lifecycle={lifecycle}
          now={now}
          initialAlsoTonight={initialAlsoTonight}
          initialVenueShows={initialVenueShows}
        />

        {/* In Collections */}
        <section className="mb-8">
          <EntityCollections entityType="show" entityId={show.id} />
        </section>

        {/* Field Notes */}
        {fieldNotesEnabled() && (
          <section className="mb-8">
            {/* `lifecycle` picks the empty state's TENSE only; the form's own
                gate stays on the start instant, where the API's boundary is.
                The two differ for the whole evening of a show, which is why
                the section needs both rather than re-deriving one from the
                other. */}
            <FieldNotesSection
              showId={show.id}
              showDate={show.event_date}
              lifecycle={lifecycle}
              isCancelled={show.is_cancelled}
              artists={artists.map(a => ({ id: a.id, name: a.name }))}
            />
          </section>
        )}

        {/* Tags and provenance footer. Both were in the header slot, above the
            fold, competing with the bill for the first thing a reader sees.
            The mock puts them after the page's own modules, where a newspaper
            puts its byline: still reachable, no longer the headline. History
            and Discussion still render below this, outside the layout, exactly
            as they do on every other detail page.

            This makes the show page the ONLY one of the six detail pages with
            them down here; artist / venue / release / label / festival still
            carry both in the header. That asymmetry is the show mock, not an
            oversight, so a consistency sweep should move the other five rather
            than move this one back.

            A `div`, not a `footer`: there is no `article` or `section` between
            here and `body`, so a `footer` element would publish a second
            `contentinfo` landmark alongside the site footer. */}
        <div className="mt-8 border-t border-border/60 pt-4" data-testid="show-provenance-footer">
          {/* The booker credit, first row of this block per the mock. Crew tags
              are drawn HERE and omitted from the tag list below, so a promoter
              is credited once and in the register that names a party rather
              than describing the music. */}
          <ShowCrewAttribution showId={show.id} />
          <EntityTagList
            entityType="show"
            entityId={show.id}
            isAuthenticated={isAuthenticated}
            omitCrewTags
          />
          {/* The mock's byline (PSY-1686): listing credit, timestamps, edit
              count, and the working [Edit] / [Report issue] verbs. Supersedes
              the generic AttributionLine on this page only — the other five
              detail pages keep theirs (same deliberate asymmetry as the
              footer position, documented above). */}
          <ShowProvenanceLine
            show={show}
            showTitle={showTitle}
            canEdit={canEditShow}
            onEdit={() => setIsEditing(true)}
          />
        </div>
      </EntityDetailLayout>

      {/* History + Discussion — rendered as siblings below the layout. The
          shared EntityDetailContainer gives them the SAME gutter + max-width
          as EntityDetailLayout so they don't render flush against the nav /
          full-bleed on desktop (PSY-1026). The suggest-edit pipeline is still
          intentionally excluded for shows (PSY-461 / PSY-489) — the History
          accordion shows direct-save revisions only. */}
      <EntityDetailContainer>
        <RevisionHistory entityType="show" entityId={show.id} isAdmin={isAdmin} />
        {discussionsEnabled() && <CommentThread entityType="show" entityId={show.id} />}
      </EntityDetailContainer>

      {/* Edit Drawer (PSY-563). Admin/owner gated via canEditShow.
          Dispatches to /shows/{id} PUT through useShowEdit — NOT the
          suggest-edit endpoint, preserving the PSY-461 / PSY-489 design
          (shows are admin/owner-only direct-save). */}
      {canEditShow && (
        <EntityEditDrawer
          open={isEditing}
          onOpenChange={setIsEditing}
          entityType="show"
          entityId={show.id}
          entityName={showTitle}
          entity={show as unknown as Record<string, unknown>}
          canEditDirectly={true}
          onSuccess={(result) => {
            void refetchAfterMutation(
              queryClient,
              queryKeys.shows.detail(String(showId)),
              queryKeys.revisions.entity('show', show.id),
              // The timeline is computed FROM the fields this drawer edits, so
              // it is stale the moment one of them changes. Without this the
              // header repaints on the new date while the spine still holds
              // neighbours ranked against the old instant, and moving a show
              // past its own `next` leaves an arrow pointing backwards.
              //
              // The whole timeline PREFIX, not this show's key: moving a date
              // also reorders the spines of every show this one neighbours,
              // and those are cached under their own ids where a per-id
              // invalidation cannot reach them.
              queryKeys.shows.timelineAll()
            )
            saveBanner.handleSaveSuccess(result)
          }}
        />
      )}

      {/* Delete Confirmation Dialog */}
      <DeleteShowDialog
        show={show}
        open={isDeleteDialogOpen}
        onOpenChange={setIsDeleteDialogOpen}
      />
    </>
  )
}
