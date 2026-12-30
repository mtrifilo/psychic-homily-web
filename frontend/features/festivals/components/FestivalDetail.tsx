'use client'

import { useState, useMemo } from 'react'
import Link from 'next/link'
import {
  Loader2,
  Calendar,
  MapPin,
  Globe,
  Ticket,
  Building2,
} from 'lucide-react'
import {
  useFestival,
  useFestivalArtists,
  useFestivalVenues,
  useFestivals,
} from '../hooks/useFestivals'
import {
  EntityDetailLayout,
  EntityDetailContainer,
  EntityHeader,
  SocialLinks,
  FollowButton,
  AddToCollectionButton,
  RevisionHistory,
  BracketLink,
  SectionHeader,
  StatsList,
  YearStrip,
} from '@/components/shared'
import { EntityCollections } from '@/features/collections'
import { repairTicketUrl, ticketOffer } from '@/lib/tickets/ticketVendors'
import { outboundRel } from '@/lib/outboundRel'
import { visitorActionAttr } from '@/lib/analytics/visitorActions'
import { hasRenderableSocialLink, socialLinkHref } from '@/lib/socialLinks'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { FestivalLineup } from './FestivalLineup'
import { CancellationNotice } from './CancellationNotice'
import { cancelledDaysNotice, cancelledEditionNotice, hasFestivalEnded } from '../cancellations'
import { countActs, countPlayedArtists, showsDayHeadings } from '../lineupCoverage'
import { seriesYearEntries } from '../seriesYears'
import { SimilarFestivals } from './SimilarFestivals'
import { SeriesHistory } from './SeriesHistory'
import {
  getFestivalStatusLabel,
  getFestivalStatusVariant,
  formatFestivalLocation,
  formatFestivalDateRange,
} from '../types'
import { useIsAuthenticated } from '@/features/auth'
import { EntityEditDrawer, EntitySaveSuccessBanner, useEntitySaveSuccessBanner, AttributionLine, ReportEntityDialog } from '@/features/contributions'
import { CommentThread } from '@/features/comments'
import { discussionsEnabled } from '@/lib/featureSwitches'
import { EntityTagList, AddTagDialog } from '@/features/tags'
import { useQueryClient } from '@tanstack/react-query'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import { useHydrated } from '@/lib/hooks/common/useHydrated'

interface FestivalDetailProps {
  idOrSlug: string | number
  /**
   * The instant the route rendered at, in ISO form. The server and the
   * hydration render judge by it, so they agree; after that the browser's own
   * clock takes over, because the HTML may have been cached before the
   * festival's last day ended.
   */
  renderedAt: string
}

export function FestivalDetail({ idOrSlug, renderedAt }: FestivalDetailProps) {
  const hydrated = useHydrated()
  const { data: festival, isLoading, error } = useFestival({ idOrSlug })
  const { user, isAuthenticated } = useIsAuthenticated()
  const queryClient = useQueryClient()
  const canEditDirectly = isAuthenticated && (
    user?.is_admin ||
    user?.user_tier === 'trusted_contributor' ||
    user?.user_tier === 'local_ambassador'
  )
  const [isEditing, setIsEditing] = useState(false)
  const [editFocusField, setEditFocusField] = useState<string | undefined>()
  const [isReportOpen, setIsReportOpen] = useState(false)
  const [addTagDialogOpen, setAddTagDialogOpen] = useState(false)
  const saveBanner = useEntitySaveSuccessBanner()
  const { data: artistsData, isLoading: artistsLoading } = useFestivalArtists({
    festivalIdOrSlug: idOrSlug,
    enabled: !!festival,
  })
  const { data: venuesData, isLoading: venuesLoading } = useFestivalVenues({
    festivalIdOrSlug: idOrSlug,
    enabled: !!festival,
  })
  const { data: seriesData } = useFestivals({
    seriesSlug: festival?.series_slug,
    enabled: !!festival,
  })
  // Narrow `festival?.series_slug` to a local so the memo body and its dep
  // array reference the same value. Reading `festival.series_slug` inside the
  // body while depending on `festival?.series_slug` made the React Compiler
  // infer the coarser `festival` dependency and refuse to preserve this memo
  // (react-hooks/preserve-manual-memoization). The result is unchanged: the
  // memo still recomputes only when the series list or the slug changes.
  const seriesSlug = festival?.series_slug
  const seriesEditions = useMemo(() => {
    if (!seriesData?.festivals || !seriesSlug) return []
    return seriesData.festivals
      .filter((f) => f.series_slug === seriesSlug)
      .map((f) => ({ year: f.edition_year }))
  }, [seriesData, seriesSlug])

  const hasDayHeadings = useMemo(
    () => showsDayHeadings(artistsData?.artists ?? []),
    [artistsData]
  )

  if (isLoading) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
      </div>
    )
  }

  if (error) {
    const errorMessage =
      error instanceof Error ? error.message : 'Failed to load festival'
    const is404 =
      errorMessage.includes('not found') || errorMessage.includes('404')

    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <div className="text-center">
          <h1 className="text-2xl font-bold mb-2">
            {is404 ? 'Festival Not Found' : 'Error Loading Festival'}
          </h1>
          <p className="text-muted-foreground mb-4">
            {is404
              ? "The festival you're looking for doesn't exist or has been removed."
              : errorMessage}
          </p>
          <Button asChild variant="outline">
            <Link href="/festivals">Back to Festivals</Link>
          </Button>
        </div>
      </div>
    )
  }

  if (!festival) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <div className="text-center">
          <h1 className="text-2xl font-bold mb-2">Festival Not Found</h1>
          <p className="text-muted-foreground mb-4">
            The festival you&apos;re looking for doesn&apos;t exist.
          </p>
          <Button asChild variant="outline">
            <Link href="/festivals">Back to Festivals</Link>
          </Button>
        </div>
      </div>
    )
  }

  const location = formatFestivalLocation(festival)
  const yearEntries = seriesYearEntries(festival, seriesData?.festivals)
  const dateRange = formatFestivalDateRange(festival.start_date, festival.end_date)
  const artists = artistsData?.artists ?? []
  const venues = venuesData?.venues ?? []
  const hasDescription = !!festival.description && festival.description.trim().length > 0
  // Both gate on the SAME value each renders, so a Links heading cannot outlive
  // the rows under it.
  const hasSocialLinks = hasRenderableSocialLink(festival.social)
  // `festivals.website` is the column the write boundary validates as the
  // unanchored `website` social field, so it is read back through that field's
  // gate: a scheme-less value resolves absolute rather than as an href relative
  // to /festivals/, and one that never parses renders nothing.
  const websiteHref = socialLinkHref('website', festival.website)
  // The same repair and the same vendor table the show page's ticket row
  // reads, so a stored value means one thing on both surfaces. The repair is
  // what keeps a scheme-less `ticket_url` from resolving as a relative href
  // under /festivals/.
  //
  // The http(s) floor below is this anchor's own, because it is a raw <a>
  // rather than a BracketLink, which carries the same floor for a
  // contributor-writable value.
  const repairedTicketUrl = repairTicketUrl(festival.ticket_url)
  // The shared paid-referral rule, with no `freeAdmission` to pass: festivals
  // record no price, so a ticket link here is a vendor referral or nothing.
  const offer =
    repairedTicketUrl && /^https?:\/\//i.test(repairedTicketUrl)
      ? ticketOffer(repairedTicketUrl)
      : null
  // The section gate admits exactly what the JSX below renders: the anchor
  // when the offer is linked, the vendor's name when it is not and there is
  // one. Deriving them apart puts a Links heading over nothing.
  const hasTicketRow = !!offer?.linked || !!offer?.vendorName
  const hasLinks = !!websiteHref || hasTicketRow || hasSocialLinks

  const editionCancelled = festival.status === 'cancelled'
  const ended = hasFestivalEnded(festival, hydrated ? new Date() : new Date(renderedAt))
  const cancelledDays = festival.cancelled_days ?? []
  // One number wherever the page says how many acts were announced. The API's
  // count leaves out text-only acts, so it only stands in for the lineup.
  const announcedCount = artistsData ? countActs(artists) : festival.artist_count
  const cancelledDates = new Set(cancelledDays.map((day) => day.day_date))
  const cancellation = editionCancelled
    ? cancelledEditionNotice(
        festival.cancelled_source_url,
        // The notice says the acts are listed below, so it needs the list, or
        // one on its way.
        artistsData || artistsLoading ? announcedCount : 0,
        ended
      )
    : cancelledDays.length > 0
      ? cancelledDaysNotice(
          festival,
          cancelledDays,
          artists.some((act) => !!act.day_date && cancelledDates.has(act.day_date))
        )
      : null

  // Who played is stated only once the festival is over, and only where a day
  // or the edition was cancelled: elsewhere it would repeat the lineup's size.
  const playedCount = editionCancelled
    ? ended ? 0 : null
    : cancelledDays.length > 0 && festival.status === 'completed' && artistsData
      ? countPlayedArtists(artists)
      : null
  const statsItems = [
    ...(!editionCancelled
      ? [{ label: 'Artists', value: festival.artist_count }]
      : announcedCount > 0
        ? [{ label: 'Announced', value: announcedCount }]
        : []),
    ...(playedCount !== null ? [{ label: 'Played', value: playedCount }] : []),
    { label: 'Venues', value: festival.venue_count },
  ]

  const sidebar = (
    <div className="space-y-6">
      {festival.flyer_url ? (
        <div className="rounded-lg border border-border/50 bg-card overflow-hidden">
          <img
            src={festival.flyer_url}
            alt={`${festival.name} flyer`}
            className="w-full object-contain"
          />
        </div>
      ) : (
        <div className="rounded-lg border border-border/50 bg-card overflow-hidden">
          <div className="w-full aspect-square bg-muted/30 flex items-center justify-center">
            <Calendar className="h-16 w-16 text-muted-foreground/30" />
          </div>
        </div>
      )}

      <section>
        <SectionHeader title="Statistics" />
        <StatsList items={statsItems} />
      </section>

      <EntityCollections entityType="festival" entityId={festival.id} />
    </div>
  )

  return (
  <>
    <EntityDetailLayout
      fallback={{ href: '/festivals', label: 'Festivals' }}
      entityName={festival.name}
      header={
        <>
          <EntityHeader
            title={festival.name}
            subtitle={
              <div className="flex flex-wrap items-center gap-x-2">
                <Badge variant={getFestivalStatusVariant(festival.status)}>
                  {getFestivalStatusLabel(festival.status)}
                </Badge>
                <span className="flex items-center gap-1">
                  <Calendar className="h-3.5 w-3.5" />
                  {dateRange}
                </span>
                {location && (
                  <span className="flex items-center gap-1">
                    <MapPin className="h-3.5 w-3.5 shrink-0" />
                    {location}
                  </span>
                )}
              </div>
            }
            actions={
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                <FollowButton
                  entityType="festivals"
                  entityId={festival.id}
                  entityName={festival.name}
                  variant="bracket"
                />
                <AddToCollectionButton
                  entityType="festival"
                  entityId={festival.id}
                  entityName={festival.name}
                  variant="bracket"
                />
                {isAuthenticated && (
                  <BracketLink
                    label={canEditDirectly ? 'Edit' : 'Suggest edit'}
                    onClick={() => setIsEditing(true)}
                  />
                )}
                {isAuthenticated && !hasDescription && (
                  <BracketLink
                    label="Suggest description"
                    onClick={() => {
                      setEditFocusField('description')
                      setIsEditing(true)
                    }}
                  />
                )}
                {isAuthenticated && (
                  <BracketLink
                    label="Add tag"
                    onClick={() => setAddTagDialogOpen(true)}
                  />
                )}
                {isAuthenticated && (
                  <BracketLink
                    label="Report"
                    title="Report an issue"
                    onClick={() => setIsReportOpen(true)}
                  />
                )}
              </div>
            }
          />
          {yearEntries.length > 1 && (
            <YearStrip
              ariaLabel="Festival years"
              allYearsLabel="Years"
              currentYear={festival.edition_year}
              years={yearEntries}
              collapseAfter={8}
              keepEmptyYears
              scrollAllOnPhone
              className="mt-3"
            />
          )}
          {cancellation && <CancellationNotice {...cancellation} />}
          <EntitySaveSuccessBanner visible={saveBanner.isVisible} />
          <AttributionLine entityType="festival" entityId={festival.id} />
          <EntityTagList
            entityType="festival"
            entityId={festival.id}
            isAuthenticated={isAuthenticated}
          />
        </>
      }
      sidebar={sidebar}
    >
      <div className="space-y-8">
        {artistsLoading ? (
          <div className="flex justify-center py-8">
            <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
          </div>
        ) : artistsData && (
          // Not without the read: a cancelled day alone would pass for the
          // whole lineup.
          <FestivalLineup
            artists={artists}
            multiDay={hasDayHeadings}
            lineupOrder={festival.lineup_order}
            cancelledDays={festival.cancelled_days ?? undefined}
            editionCancelled={editionCancelled}
            ended={ended}
          />
        )}

        <SeriesHistory
          seriesSlug={festival.series_slug}
          editions={seriesEditions}
        />


        <SimilarFestivals festivalIdOrSlug={idOrSlug} />

        {hasDescription && (
          <div>
            <h2 className="text-lg font-semibold mb-3">About</h2>
            <p className="text-muted-foreground leading-relaxed whitespace-pre-line">
              {festival.description}
            </p>
          </div>
        )}

        {venuesLoading ? (
          <div className="flex justify-center py-8">
            <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
          </div>
        ) : venues.length > 0 ? (
          <div>
            <h2 className="text-lg font-semibold mb-3">Venues</h2>
            <div className="space-y-2">
              {venues.map(venue => (
                <div
                  key={venue.id}
                  className="flex items-center gap-3 rounded-lg border border-border/50 bg-card p-3"
                >
                  <Building2 className="h-4 w-4 text-muted-foreground shrink-0" />
                  <div className="flex-1 min-w-0">
                    <Link
                      href={
                        venue.venue_slug
                          ? `/venues/${venue.venue_slug}`
                          : '#'
                      }
                      className="font-medium text-foreground hover:text-link transition-colors"
                    >
                      {venue.venue_name}
                    </Link>
                    <p className="text-xs text-muted-foreground">
                      {venue.city}, {venue.state}
                    </p>
                  </div>
                  {venue.is_primary && (
                    <Badge
                      variant="secondary"
                      className="px-1.5 py-0"
                    >
                      Primary
                    </Badge>
                  )}
                </div>
              ))}
            </div>
          </div>
        ) : null}

        {hasLinks && (
          <div>
            <h2 className="text-lg font-semibold mb-3">Links</h2>
            <div className="space-y-2">
              {websiteHref && (
                <a
                  href={websiteHref}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="flex items-center gap-2 text-link hover:underline text-sm"
                >
                  <Globe className="h-4 w-4" />
                  Official Website
                </a>
              )}
              {offer?.linked && (
                <a
                  href={offer.href}
                  target="_blank"
                  rel={outboundRel({
                    sponsored: offer.sponsored,
                    ugc: offer.ugc,
                  })}
                  {...visitorActionAttr('ticket_click')}
                  className="flex items-center gap-2 text-link hover:underline text-sm"
                >
                  <Ticket className="h-4 w-4" />
                  Buy Tickets
                </a>
              )}
              {offer && !offer.linked && offer.vendorName && (
                <span
                  data-testid="festival-ticket-vendor"
                  className="flex min-w-0 items-center gap-2 break-words text-muted-foreground text-sm"
                >
                  <Ticket className="h-4 w-4 shrink-0" />
                  {offer.vendorName}
                </span>
              )}
              {hasSocialLinks && <SocialLinks social={festival.social!} />}
            </div>
          </div>
        )}
      </div>
    </EntityDetailLayout>

    {/* History + Discussion — shared container matches EntityDetailLayout's
        gutter + max-width so they align with the rest of the page (PSY-1026). */}
    <EntityDetailContainer>
      <RevisionHistory
        entityType="festival"
        entityId={festival.id}
        isAdmin={!!user?.is_admin}
      />
      {discussionsEnabled() && <CommentThread entityType="festival" entityId={festival.id} />}
    </EntityDetailContainer>

    {festival && isAuthenticated && (
      <EntityEditDrawer
        open={isEditing}
        onOpenChange={(open) => {
          setIsEditing(open)
          if (!open) setEditFocusField(undefined)
        }}
        entityType="festival"
        entityId={festival.id}
        entityName={festival.name}
        entity={festival as unknown as Record<string, unknown>}
        canEditDirectly={!!canEditDirectly}
        focusField={editFocusField}
        onSuccess={(result) => {
          void refetchAfterMutation(queryClient, ['festivals', 'detail'])
          saveBanner.handleSaveSuccess(result)
        }}
      />
    )}

    {festival && isAuthenticated && (
      <ReportEntityDialog
        open={isReportOpen}
        onOpenChange={setIsReportOpen}
        entityType="festival"
        entityId={festival.id}
        entityName={festival.name}
      />
    )}

    {isAuthenticated && (
      <AddTagDialog
        entityType="festival"
        entityId={festival.id}
        open={addTagDialogOpen}
        onOpenChange={setAddTagDialogOpen}
      />
    )}
  </>
  )
}
