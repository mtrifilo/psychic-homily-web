'use client'

import { useState, useMemo } from 'react'
import Link from 'next/link'
import {
  Pencil,
  X,
  Trash2,
  ChevronDown,
  ChevronUp,
  ExternalLink,
} from 'lucide-react'
import { cn } from '@/lib/utils'
import { countVisitorAction } from '@/lib/analytics/visitorActions'
import { formatShowTime } from '@/lib/utils/formatters'
import { hasStatedPrice } from '@/lib/utils/showPrice'
import { formatShowDateBadge } from '@/lib/utils/showDateBadge'
import { Button } from '@/components/ui/button'
import { replayOnHydrate } from '@/lib/hydration/clickReplay'
import { ShowForm } from './ShowForm'
import { SaveButton, ShowPrice } from '@/components/shared'
import type { BatchedSaveData } from '@/components/shared/batchedSaveData'
import { DeleteShowDialog } from './DeleteShowDialog'
import { ExportShowButton } from './ExportShowButton'
import { ShowStatusBadge } from './ShowStatusBadge'
import {
  ShowArtistMusicPanel,
  showHasArtistMusic,
  showHasArtistPlayer,
} from './ShowArtistMusic'
import { SHOW_LIST_FEATURE_POLICY } from './showListFeaturePolicy'
import { useAuthContext } from '@/lib/context/AuthContext'
import { canModerateShow } from '../utils'
import {
  billView,
  plainNameText,
  type BillAct,
  type PlainName,
} from '../billView'
import { ActRun, KindNote } from './PlainNames'
import type { ShowResponse, ArtistResponse } from '../types'

function ArtistLink({ artist, className }: { artist: ArtistResponse; className?: string }) {
  if (artist.slug) {
    return (
      <Link
        href={`/artists/${artist.slug}`}
        className={`hover:text-link underline underline-offset-4 decoration-border hover:decoration-primary/50 transition-colors ${className || ''}`}
      >
        {artist.name}
      </Link>
    )
  }
  return <span className={className}>{artist.name}</span>
}

function HeadlinerLine({
  artists,
  plainLead,
}: {
  artists: ArtistResponse[]
  plainLead: PlainName | null
}) {
  if (plainLead) {
    return (
      <>
        {plainLead.name}
        {/* A phone card is too narrow for both, so there the kind starts the
            heading's second line. */}
        {plainLead.kind && <br className="sm:hidden" />}
        <KindNote kind={plainLead.kind} className="sm:ml-0.5" />
      </>
    )
  }

  if (artists.length === 0) {
    return <span className="text-muted-foreground">TBA</span>
  }

  return (
    <>
      {artists.map((artist, index) => (
        <span key={artist.id}>
          {index > 0 && (
            <span className="text-muted-foreground/60 font-normal">
              &nbsp;&bull;&nbsp;
            </span>
          )}
          <ArtistLink artist={artist} />
        </span>
      ))}
    </>
  )
}

function SetTypeLabel({ setType }: { setType: string }) {
  if (setType === 'special_guest') {
    return <span className="text-xs text-muted-foreground/70 italic"> (special guest)</span>
  }
  return null
}

/**
 * A title is a sentence rather than a name, so it wraps: the kind of night and
 * the CANCELLED badge follow it, and truncating would hide them.
 */
function billOverflowClass(plainLead: PlainName | null): string {
  return plainLead ? '[overflow-wrap:anywhere]' : 'truncate'
}

function SupportLine({ acts }: { acts: BillAct<ArtistResponse>[] }) {
  if (acts.length === 0) return null

  return (
    <div className="text-sm text-muted-foreground mt-0.5">
      <span className="italic">w/</span>{' '}
      <ActRun
        acts={acts}
        separator={<span className="text-muted-foreground/50">, </span>}
        renderArtist={artist => (
          <>
            <ArtistLink artist={artist} className="text-muted-foreground hover:text-link" />
            <SetTypeLabel setType={artist.set_type} />
          </>
        )}
      />
    </div>
  )
}

/**
 * Inline support text for compact mode: "w/ Artist1, Artist2"
 */
function InlineSupportText({ acts }: { acts: BillAct<ArtistResponse>[] }) {
  if (acts.length === 0) return null

  const names = acts
    .map(act => (act.artist ? act.artist.name : plainNameText(act.plain)))
    .join(', ')
  return (
    <span className="text-muted-foreground font-normal">
      {' '}w/ {names}
    </span>
  )
}

export type ShowCardDensity = 'compact' | 'comfortable' | 'expanded'

export interface ShowCardProps {
  show: ShowResponse
  isAdmin: boolean
  userId?: string
  /** Forwarded to SaveButton; `'pending'` while the list's batch is in flight. */
  saveData?: BatchedSaveData
  density?: ShowCardDensity
  /** Forwarded to SaveButton. */
  saveReturnPath?: string
}

export function ShowCard({ show, isAdmin, userId, saveData, density = 'comfortable', saveReturnPath }: ShowCardProps) {
  const { user } = useAuthContext()
  const [isEditing, setIsEditing] = useState(false)
  const [isDeleteDialogOpen, setIsDeleteDialogOpen] = useState(false)
  // DERIVED from density, not initialized from it. `density` comes from
  // localStorage via a server snapshot, so it is always 'comfortable' on the
  // server and the hydration render — and since PSY-1624 this card FIRST
  // mounts on the server, where `useState(density === 'expanded')` would latch
  // `false` and never re-run. A viewer whose stored density is 'expanded'
  // would silently lose the auto-opened music section for the whole session.
  // The override is the user's own toggle, which outranks the preference.
  const [expandOverride, setExpandOverride] = useState<boolean | null>(null)
  const isExpanded = expandOverride ?? density === 'expanded'
  const toggleMusic = () => {
    // Only the reader opening a player counts: not a density that shows it
    // open, and not a bill whose music is only links out.
    if (!isExpanded && showHasArtistPlayer(artists)) {
      countVisitorAction('music_play')
    }
    setExpandOverride(!isExpanded)
  }
  const venue = show.venues[0]
  const artists = show.artists

  const { headliners, plainLead, support } = useMemo(() => billView(show), [show])

  // Check if any artist has music to show the expand button
  const hasArtistMusic = showHasArtistMusic(artists)

  const resolvedUserId = userId || user?.id
  const canDelete = canModerateShow({
    submittedBy: show.submitted_by,
    viewerId: resolvedUserId,
    isAdmin,
  })

  // One memo for both: they read the same three fields and resolve the same
  // zone, so a second hook would duplicate that lookup and give a future editor
  // two dependency lists to keep in step.
  //
  // `startTime` is null when this row's venue has no resolved zone, and every
  // density below then renders no time element at all rather than an empty one.
  const { dateBadge, startTime } = useMemo(() => {
    const timezone = show.venues?.[0]?.timezone
    return {
      dateBadge: formatShowDateBadge(show.event_date, show.state, timezone),
      startTime: formatShowTime(show.event_date, show.state, timezone),
    }
  }, [show.event_date, show.state, show.venues])

  const handleEditSuccess = () => {
    setIsEditing(false)
  }

  const handleEditCancel = () => {
    setIsEditing(false)
  }

  const detailsHref = `/shows/${show.slug || show.id}`

  // ----- Compact density: single-line row -----
  if (density === 'compact') {
    const headlinerText = headliners.length > 0
      ? headliners.map(a => a.name).join(' / ')
      : (plainLead?.name ?? 'TBA')

    return (
      <article
        aria-label={show.title}
        className={cn(
          'flex items-center gap-3 px-3 py-1.5 hover:bg-muted/50 rounded-md transition-colors',
          show.is_cancelled && 'opacity-60'
        )}
      >
        {/* Inline date */}
        <Link
          href={detailsHref}
          className="text-xs text-muted-foreground shrink-0 w-20 hover:text-link transition-colors"
        >
          {dateBadge.dayOfWeek} {dateBadge.monthDay}
        </Link>

        {/* Artist line: headliner w/ support */}
        <Link
          href={detailsHref}
          className="font-medium text-sm truncate flex-1 hover:text-link transition-colors"
        >
          {headlinerText}
          {plainLead && <KindNote kind={plainLead.kind} />}
          <InlineSupportText acts={support} />
          {(show.is_cancelled || show.is_sold_out) && (
            <ShowStatusBadge show={show} className="ml-1.5 inline-flex gap-1" />
          )}
        </Link>

        {/* Venue + City */}
        {venue && (
          <span className="text-xs text-muted-foreground shrink-0 hidden sm:inline">
            {venue.slug ? (
              <Link
                href={`/venues/${venue.slug}`}
                className="hover:text-link transition-colors"
              >
                {venue.name}
              </Link>
            ) : (
              venue.name
            )}
            {(show.city || show.state) && (
              <span className="text-muted-foreground/70">
                {' '}&middot; {[show.city, show.state].filter(Boolean).join(', ')}
              </span>
            )}
          </span>
        )}

        {/* Time */}
        {startTime && (
          <span className="text-xs text-muted-foreground shrink-0 hidden sm:inline">
            {startTime}
          </span>
        )}

        {/* Price */}
        <ShowPrice
          show={show}
          className="text-xs text-muted-foreground shrink-0 hidden md:inline"
        />
      </article>
    )
  }

  // ----- Expanded density: richer, more spacious card -----
  if (density === 'expanded') {
    return (
      <article
        aria-label={show.title}
        className={cn(
          'border border-border/50 rounded-lg bg-card hover:shadow-sm transition-all duration-100',
          'px-5 py-5 sm:px-6 sm:py-6',
          show.is_cancelled && 'opacity-60'
        )}
      >
        <div className="flex gap-4 sm:gap-5">
          {/* Larger date badge */}
          <Link
            href={detailsHref}
            className="shrink-0 flex flex-col items-center justify-center rounded-md bg-muted/50 hover:bg-muted transition-colors w-16 sm:w-20 py-3"
          >
            <span className="text-xs sm:text-sm font-bold tracking-widest uppercase text-muted-foreground leading-none">
              {dateBadge.dayOfWeek}
            </span>
            <span className="text-sm sm:text-base font-semibold text-link leading-tight mt-1">
              {dateBadge.monthDay}
            </span>
          </Link>

          {/* Main content area */}
          <div className="flex-1 min-w-0">
            <div className="flex items-start justify-between gap-3">
              {/* Bill hierarchy */}
              <div className="flex-1 min-w-0">
                <h2
                  className={cn(
                    'font-bold leading-tight tracking-tight text-lg sm:text-xl',
                    billOverflowClass(plainLead)
                  )}
                >
                  <HeadlinerLine artists={headliners} plainLead={plainLead} />
                  <ShowStatusBadge show={show} className="ml-2 inline-flex gap-1" />
                </h2>

                <SupportLine acts={support} />

                {/* Venue line */}
                <div className="text-sm text-muted-foreground mt-1.5">
                  {venue && (
                    <>
                      {venue.slug ? (
                        <Link
                          href={`/venues/${venue.slug}`}
                          className="text-link hover:underline font-medium"
                        >
                          {venue.name}
                        </Link>
                      ) : (
                        <span className="text-link font-medium">
                          {venue.name}
                        </span>
                      )}
                      {(show.city || show.state) && (
                        <span className="text-muted-foreground/80">
                          {' '}&middot; {[show.city, show.state].filter(Boolean).join(', ')}
                        </span>
                      )}
                    </>
                  )}
                </div>
              </div>

              {/* Right column: time, price, actions */}
              <div className="shrink-0 flex flex-col items-end gap-1.5">
                <div className="text-right">
                  {startTime && (
                    <div className="text-sm font-medium">{startTime}</div>
                  )}
                  <div className="text-xs text-muted-foreground">
                    <ShowPrice show={show} />
                    {hasStatedPrice(show) && show.age_requirement && (
                      <span> &middot; </span>
                    )}
                    {show.age_requirement && (
                      <span>{show.age_requirement}</span>
                    )}
                  </div>
                </div>

                {/* Action buttons row */}
                <div className="flex items-center gap-0.5">
                  {SHOW_LIST_FEATURE_POLICY.discovery.showExpandMusic &&
                    hasArtistMusic && (
                      <Button
                        // In server HTML since PSY-1624: rows now paint before
                        // hydration, so this is clickable while dead.
                        {...replayOnHydrate}
                        variant="ghost"
                        size="sm"
                        onClick={toggleMusic}
                        className="h-7 w-7 p-0"
                        aria-label={
                          isExpanded ? 'Hide artist music' : 'Discover artist music'
                        }
                      >
                        {isExpanded ? (
                          <ChevronUp className="h-4 w-4" />
                        ) : (
                          <ChevronDown className="h-4 w-4" />
                        )}
                      </Button>
                    )}

                  {SHOW_LIST_FEATURE_POLICY.discovery.showSaveButton && (
                    <SaveButton
                      showId={show.id}
                      variant="ghost"
                      size="sm"
                      saveData={saveData}
                      returnPath={saveReturnPath}
                    />
                  )}

                  {SHOW_LIST_FEATURE_POLICY.discovery.showDetailsLink && (
                    <Link
                      href={detailsHref}
                      className="inline-flex items-center justify-center h-7 w-7 rounded-md text-muted-foreground hover:text-primary hover:bg-muted transition-colors"
                      aria-label="View show details"
                    >
                      <ExternalLink className="h-3.5 w-3.5" />
                    </Link>
                  )}

                  {SHOW_LIST_FEATURE_POLICY.discovery.showAdminActions &&
                    isAdmin && (
                      <Button
                        variant={isEditing ? 'secondary' : 'ghost'}
                        size="sm"
                        onClick={() => setIsEditing(!isEditing)}
                        className="h-7 w-7 p-0"
                        aria-label={isEditing ? 'Cancel editing' : 'Edit show'}
                      >
                        {isEditing ? (
                          <X className="h-4 w-4" />
                        ) : (
                          <Pencil className="h-3.5 w-3.5" />
                        )}
                      </Button>
                    )}

                  {SHOW_LIST_FEATURE_POLICY.discovery.showAdminActions &&
                    isAdmin && (
                      <ExportShowButton
                        showId={show.id}
                        showTitle={show.title}
                        variant="ghost"
                        size="sm"
                        className="h-7 w-7 p-0"
                        iconOnly
                      />
                    )}

                  {SHOW_LIST_FEATURE_POLICY.discovery.showOwnerActions &&
                    canDelete && (
                      <Button
                        variant="ghost"
                        size="sm"
                        onClick={() => setIsDeleteDialogOpen(true)}
                        className="h-7 w-7 p-0 text-muted-foreground hover:text-destructive"
                        aria-label="Delete show"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    )}
                </div>
              </div>
            </div>
          </div>
        </div>

        {/* Always-visible artist music section in expanded mode (when artists have music) */}
        {isExpanded && hasArtistMusic && (
          <ShowArtistMusicPanel
            artists={artists}
            className="mt-5 pt-5 border-t border-border/50"
          />
        )}

        {/* Inline Edit Form */}
        {isEditing && (
          <div className="mt-5 pt-5 border-t border-border/50">
            <ShowForm
              mode="edit"
              initialData={show}
              onSuccess={handleEditSuccess}
              onCancel={handleEditCancel}
            />
          </div>
        )}

        {/* Delete Confirmation Dialog */}
        <DeleteShowDialog
          show={show}
          open={isDeleteDialogOpen}
          onOpenChange={setIsDeleteDialogOpen}
        />
      </article>
    )
  }

  // ----- Comfortable density (default): current card layout -----
  return (
    <article
      aria-label={show.title}
      className={cn(
        'border border-border/50 rounded-lg bg-card hover:shadow-sm transition-all duration-100',
        'px-3 py-3 sm:px-4 sm:py-4',
        show.is_cancelled && 'opacity-60'
      )}
    >
      <div className="flex gap-3 sm:gap-4">
        {/* Date badge - stacked day/date */}
        <Link
          href={detailsHref}
          className="shrink-0 flex flex-col items-center justify-center rounded-md bg-muted/50 hover:bg-muted transition-colors w-14 sm:w-16 py-2"
        >
          <span className="text-xs font-bold tracking-widest uppercase text-muted-foreground leading-none">
            {dateBadge.dayOfWeek}
          </span>
          <span className="text-xs sm:text-sm font-semibold text-link leading-tight mt-0.5">
            {dateBadge.monthDay}
          </span>
        </Link>

        {/* Main content area */}
        <div className="flex-1 min-w-0">
          <div className="flex items-start justify-between gap-2">
            {/* Bill hierarchy */}
            <div className="flex-1 min-w-0">
              <h2
                  className={cn(
                    'font-bold leading-tight tracking-tight text-base sm:text-lg',
                    billOverflowClass(plainLead)
                  )}
                >
                <HeadlinerLine artists={headliners} plainLead={plainLead} />
                {/* Status badges inline with headliner */}
                <ShowStatusBadge show={show} className="ml-2 inline-flex gap-1" />
              </h2>

              <SupportLine acts={support} />

              {/* Venue line */}
              <div className="text-sm text-muted-foreground mt-1">
                {venue && (
                  <>
                    {venue.slug ? (
                      <Link
                        href={`/venues/${venue.slug}`}
                        className="text-link hover:underline font-medium"
                      >
                        {venue.name}
                      </Link>
                    ) : (
                      <span className="text-link font-medium">
                        {venue.name}
                      </span>
                    )}
                    {(show.city || show.state) && (
                      <span className="text-muted-foreground/80">
                        {' '}&middot; {[show.city, show.state].filter(Boolean).join(', ')}
                      </span>
                    )}
                  </>
                )}
              </div>
            </div>

            {/* Right column: time, price, actions */}
            <div className="shrink-0 flex flex-col items-end gap-1">
              <div className="text-right">
                {startTime && (
                  <div className="text-sm font-medium">{startTime}</div>
                )}
                <div className="text-xs text-muted-foreground">
                  <ShowPrice show={show} />
                  {hasStatedPrice(show) && show.age_requirement && (
                    <span> &middot; </span>
                  )}
                  {show.age_requirement && (
                    <span>{show.age_requirement}</span>
                  )}
                </div>
              </div>

              {/* Action buttons row */}
              <div className="flex items-center gap-0.5">
                {/* Expand Button - only show if artists have music */}
                {SHOW_LIST_FEATURE_POLICY.discovery.showExpandMusic &&
                  hasArtistMusic && (
                    <Button
                      // In server HTML since PSY-1624: rows now paint before
                      // hydration, so this is clickable while dead.
                      {...replayOnHydrate}
                      variant="ghost"
                      size="sm"
                      onClick={toggleMusic}
                      className="h-7 w-7 p-0"
                      aria-label={
                        isExpanded ? 'Hide artist music' : 'Discover artist music'
                      }
                    >
                      {isExpanded ? (
                        <ChevronUp className="h-4 w-4" />
                      ) : (
                        <ChevronDown className="h-4 w-4" />
                      )}
                    </Button>
                  )}

                {/* Save Button */}
                {SHOW_LIST_FEATURE_POLICY.discovery.showSaveButton && (
                  <SaveButton
                    showId={show.id}
                    variant="ghost"
                    size="sm"
                    saveData={saveData}
                    returnPath={saveReturnPath}
                  />
                )}

                {/* Details link */}
                {SHOW_LIST_FEATURE_POLICY.discovery.showDetailsLink && (
                  <Link
                    href={detailsHref}
                    className="inline-flex items-center justify-center h-7 w-7 rounded-md text-muted-foreground hover:text-primary hover:bg-muted transition-colors"
                    aria-label="View show details"
                  >
                    <ExternalLink className="h-3.5 w-3.5" />
                  </Link>
                )}

                {/* Admin Edit Button */}
                {SHOW_LIST_FEATURE_POLICY.discovery.showAdminActions &&
                  isAdmin && (
                    <Button
                      variant={isEditing ? 'secondary' : 'ghost'}
                      size="sm"
                      onClick={() => setIsEditing(!isEditing)}
                      className="h-7 w-7 p-0"
                      aria-label={isEditing ? 'Cancel editing' : 'Edit show'}
                    >
                      {isEditing ? (
                        <X className="h-4 w-4" />
                      ) : (
                        <Pencil className="h-3.5 w-3.5" />
                      )}
                    </Button>
                  )}

                {/* Export Button (admin, dev only) */}
                {SHOW_LIST_FEATURE_POLICY.discovery.showAdminActions &&
                  isAdmin && (
                    <ExportShowButton
                      showId={show.id}
                      showTitle={show.title}
                      variant="ghost"
                      size="sm"
                      className="h-7 w-7 p-0"
                      iconOnly
                    />
                  )}

                {/* Delete Button (admin or owner) */}
                {SHOW_LIST_FEATURE_POLICY.discovery.showOwnerActions &&
                  canDelete && (
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => setIsDeleteDialogOpen(true)}
                      className="h-7 w-7 p-0 text-muted-foreground hover:text-destructive"
                      aria-label="Delete show"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </Button>
                  )}
              </div>
            </div>
          </div>
        </div>
      </div>

      {/* Expanded Artist Music Section */}
      {isExpanded && hasArtistMusic && (
        <ShowArtistMusicPanel
          artists={artists}
          className="mt-4 pt-4 border-t border-border/50"
        />
      )}

      {/* Inline Edit Form */}
      {isEditing && (
        <div className="mt-4 pt-4 border-t border-border/50">
          <ShowForm
            mode="edit"
            initialData={show}
            onSuccess={handleEditSuccess}
            onCancel={handleEditCancel}
          />
        </div>
      )}

      {/* Delete Confirmation Dialog */}
      <DeleteShowDialog
        show={show}
        open={isDeleteDialogOpen}
        onOpenChange={setIsDeleteDialogOpen}
      />
    </article>
  )
}
