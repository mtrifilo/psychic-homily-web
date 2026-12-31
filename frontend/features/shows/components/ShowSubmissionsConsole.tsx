'use client'

import { useCallback, useState } from 'react'
import Link from 'next/link'
import { useRouter, useSearchParams } from 'next/navigation'
import { useQueryClient } from '@tanstack/react-query'
import {
  Ban,
  CheckCircle2,
  Clock,
  EyeOff,
  Globe,
  Loader2,
  MoreVertical,
  Pencil,
  TicketX,
  Trash2,
  X,
} from 'lucide-react'
import { useAuthContext } from '@/lib/context/AuthContext'
import { useAuthRouteGuard } from '@/lib/hooks/common/useAuthRouteGuard'
import { queryKeys } from '@/lib/queryClient'
import { refetchAfterMutation } from '@/lib/refetchAfterMutation'
import {
  formatShowDate,
  formatShowTime,
  isShowTimezoneResolved,
  resolveShowTimezone,
} from '@/lib/utils/formatters'
import { formatTimeInTimezone } from '@/lib/utils/timeUtils'
import { hasStatedPrice } from '@/lib/utils/showPrice'
import { socialLinkHref } from '@/lib/socialLinks'
import {
  useSetShowCancelled,
  useSetShowSoldOut,
} from '@/lib/hooks/admin/useAdminShows'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  BracketLink,
  SaveButton,
  ShowPrice,
  SubmissionSuccessDialog,
} from '@/components/shared'
import { VenueDeniedDialog } from '@/features/venues/components/VenueDeniedDialog'
import type { ShowResponse } from '../types'
import { canModerateShow, showTimingInput } from '../utils'
import { useMySubmissions } from '../hooks'
import { DeleteShowDialog } from './DeleteShowDialog'
import { MakePrivateDialog } from './MakePrivateDialog'
import { PublishShowDialog } from './PublishShowDialog'
import { ShowForm } from './ShowForm'
import { UnpublishShowDialog } from './UnpublishShowDialog'
import { SHOW_LIST_FEATURE_POLICY } from './showListFeaturePolicy'
import { billView, wholeBill } from '../billView'
import { PlainActName, PlainLedBill } from './PlainNames'

const SHOW_SUBMISSIONS_PATH = '/contribute/submissions'
const SUBMISSIONS_PAGE_SIZE = 50

interface SubmissionShowCardProps {
  show: ShowResponse
  currentUserId?: string
  isAdmin?: boolean
  onSubmissionChanged: () => void
  onSubmissionDeleted: () => void
}

function SubmissionShowCard({
  show,
  currentUserId,
  isAdmin,
  onSubmissionChanged,
  onSubmissionDeleted,
}: SubmissionShowCardProps) {
  const [isEditing, setIsEditing] = useState(false)
  const [isDeleteDialogOpen, setIsDeleteDialogOpen] = useState(false)
  const [isUnpublishDialogOpen, setIsUnpublishDialogOpen] = useState(false)
  const [isMakePrivateDialogOpen, setIsMakePrivateDialogOpen] = useState(false)
  const [isPublishDialogOpen, setIsPublishDialogOpen] = useState(false)
  const [isVenueDeniedDialogOpen, setIsVenueDeniedDialogOpen] = useState(false)
  const setSoldOutMutation = useSetShowSoldOut()
  const setCancelledMutation = useSetShowCancelled()
  const venue = show.venues[0]
  const { plainLead, support } = billView(show)
  const acts = wholeBill(show)
  const canManage = canModerateShow({
    submittedBy: show.submitted_by,
    viewerId: currentUserId,
    isAdmin: Boolean(isAdmin),
  })
  const canUnpublish = show.status === 'approved' && canManage
  const canMakePrivate = show.status === 'pending' && canManage
  const canPublish =
    (show.status === 'private' || show.status === 'rejected') && canManage
  const headingId = `submission-show-${show.id}`
  // ONE zone derivation for the whole card, and the same one `/shows/{slug}`
  // renders on. Reading `show.state` here while the show page reads
  // `venue.state ?? show.state` lets the two disagree about whether a row's zone
  // is nameable, and this card would then assert as fact the exact hour that
  // page refuses to publish.
  const timing = showTimingInput(show)
  const zoneIsNameable = isShowTimezoneResolved(timing.state, timing.timezone)
  // Null on a guessed zone. The meta line drops the segment WITH its leading
  // bullet, so the row reads as one fact fewer rather than as a stray divider.
  const startTime = formatShowTime(
    show.event_date,
    timing.state,
    timing.timezone
  )
  // The wall clock this instant was STORED under, read back on the same fallback
  // the write paths anchor on, so the row still shows the hour someone can act
  // on. It is not a submitter's keystroke: a date-only row was anchored at
  // 20:00 by whichever writer created it.
  //
  // Shown only where the row is actionable, and labelled IN WORDS rather than
  // with `showPageDate`'s `~`: that marker says a printed value is an estimate,
  // and this is the opposite claim: an exact wall time whose ZONE is unknown,
  // which is why it is the one hour the site refuses to publish. Someone who can
  // edit the venue is exactly who can turn it back into a fact, and the fix is
  // the venue's zone, not the show's time.
  const unresolvedZoneStartTime =
    canManage && !zoneIsNameable
      ? formatTimeInTimezone(
          show.event_date,
          resolveShowTimezone(timing.state, timing.timezone)
        )
      : null

  return (
    <article
      aria-labelledby={headingId}
      className="-mx-3 rounded-lg border-b border-border/50 px-3 py-5 transition-colors duration-200 hover:bg-muted/30"
    >
      <div className="flex flex-col md:flex-row">
        <div className="mb-2 w-full md:mb-0 md:w-1/5 md:pr-4">
          <p className="text-sm font-bold tracking-wide text-link">
            {formatShowDate(
              show.event_date,
              timing.state,
              false,
              timing.timezone
            )}
          </p>
          <p className="mt-0.5 text-xs text-muted-foreground">
            {show.city}, {show.state}
          </p>

          <div className="mt-2 flex flex-col gap-1">
            {canManage &&
              (show.status === 'approved' ? (
                <span className="inline-flex w-fit items-center gap-1 rounded-full bg-emerald-500/10 px-2 py-0.5 text-xs font-medium text-emerald-600 dark:text-emerald-400">
                  <CheckCircle2 className="h-3 w-3" />
                  Published
                </span>
              ) : show.status === 'pending' ? (
                <span className="inline-flex w-fit items-center gap-1 rounded-full bg-amber-500/10 px-2 py-0.5 text-xs font-medium text-amber-600 dark:text-amber-400">
                  <Clock className="h-3 w-3" />
                  Pending
                </span>
              ) : show.status === 'private' || show.status === 'rejected' ? (
                <span className="inline-flex w-fit items-center gap-1 rounded-full bg-slate-500/10 px-2 py-0.5 text-xs font-medium text-slate-600 dark:text-slate-400">
                  <EyeOff className="h-3 w-3" />
                  Private
                </span>
              ) : null)}

            {show.is_sold_out && (
              <span className="inline-flex w-fit items-center gap-1 rounded-full bg-rose-500/10 px-2 py-0.5 text-xs font-medium text-rose-600 dark:text-rose-400">
                <TicketX className="h-3 w-3" />
                Sold Out
              </span>
            )}

            {show.is_cancelled && (
              <span className="inline-flex w-fit items-center gap-1 rounded-full bg-slate-500/10 px-2 py-0.5 text-xs font-medium text-slate-600 dark:text-slate-400">
                <Ban className="h-3 w-3" />
                Cancelled
              </span>
            )}
          </div>
        </div>

        <div className="w-full md:w-4/5 md:pl-4">
          <div className="flex items-start justify-between gap-2">
            <h2
              id={headingId}
              className="flex-1 text-lg font-semibold leading-tight tracking-tight"
            >
              {plainLead && <PlainLedBill lead={plainLead} support={support} />}
              {!plainLead && acts.map(({ artist, plain }, index) => {
                // An act with no page of its own falls back to its Instagram,
                // through the shared gate rather than a hand-built URL. The
                // column holds a full URL on every path that writes it today,
                // so appending it to a base is wrong as well as ungated.
                const instagramHref = socialLinkHref(
                  'instagram',
                  artist?.socials?.instagram
                )
                return (
                  <span key={artist ? artist.id : `plain-${index}`}>
                    {index > 0 && (
                      <span className="font-normal text-muted-foreground/60">
                        &nbsp;•&nbsp;
                      </span>
                    )}
                    {plain ? (
                      <PlainActName act={plain} />
                    ) : artist.slug ? (
                      <Link
                        href={`/artists/${artist.slug}`}
                        className="underline decoration-border underline-offset-4 transition-colors hover:text-link hover:decoration-primary/50"
                      >
                        {artist.name}
                      </Link>
                    ) : instagramHref ? (
                      <a
                        href={instagramHref}
                        className="underline decoration-border underline-offset-4 transition-colors hover:text-link hover:decoration-primary/50"
                        target="_blank"
                        rel="noopener noreferrer"
                      >
                        {artist.name}
                      </a>
                    ) : (
                      <span>{artist.name}</span>
                    )}
                  </span>
                )
              })}
            </h2>

            <div className="flex shrink-0 items-center gap-1">
              {SHOW_LIST_FEATURE_POLICY.ownership.showSaveButton && (
                <SaveButton showId={show.id} variant="ghost" size="sm" />
              )}

              {isEditing && (
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => setIsEditing(false)}
                  className="h-7 w-7 p-0"
                  aria-label="Cancel editing"
                >
                  <X className="h-4 w-4" />
                </Button>
              )}

              {SHOW_LIST_FEATURE_POLICY.ownership.showOwnerActions &&
                canManage &&
                !isEditing && (
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                      <Button
                        variant="ghost"
                        size="sm"
                        className="h-7 w-7 p-0 text-muted-foreground hover:text-foreground"
                      >
                        <MoreVertical className="h-4 w-4" />
                        <span className="sr-only">Show actions</span>
                      </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                      <DropdownMenuItem onClick={() => setIsEditing(true)}>
                        <Pencil className="mr-2 h-4 w-4" />
                        Edit show
                      </DropdownMenuItem>

                      {canUnpublish && (
                        <DropdownMenuItem
                          onClick={() => setIsUnpublishDialogOpen(true)}
                        >
                          <EyeOff className="mr-2 h-4 w-4" />
                          Make private
                        </DropdownMenuItem>
                      )}
                      {canMakePrivate && (
                        <DropdownMenuItem
                          onClick={() => setIsMakePrivateDialogOpen(true)}
                        >
                          <EyeOff className="mr-2 h-4 w-4" />
                          Make private
                        </DropdownMenuItem>
                      )}
                      {canPublish && (
                        <DropdownMenuItem
                          onClick={() => {
                            if (show.status === 'rejected') {
                              setIsVenueDeniedDialogOpen(true)
                            } else {
                              setIsPublishDialogOpen(true)
                            }
                          }}
                        >
                          <Globe className="mr-2 h-4 w-4" />
                          Publish show
                        </DropdownMenuItem>
                      )}

                      <DropdownMenuSeparator />

                      <DropdownMenuItem
                        onClick={() =>
                          setSoldOutMutation.mutate(
                            {
                              showId: show.id,
                              value: !show.is_sold_out,
                            },
                            { onSuccess: onSubmissionChanged }
                          )
                        }
                        disabled={setSoldOutMutation.isPending}
                      >
                        <TicketX className="mr-2 h-4 w-4" />
                        {show.is_sold_out ? 'Undo sold out' : 'Mark sold out'}
                      </DropdownMenuItem>
                      <DropdownMenuItem
                        onClick={() =>
                          setCancelledMutation.mutate(
                            {
                              showId: show.id,
                              value: !show.is_cancelled,
                            },
                            { onSuccess: onSubmissionChanged }
                          )
                        }
                        disabled={setCancelledMutation.isPending}
                      >
                        <Ban className="mr-2 h-4 w-4" />
                        {show.is_cancelled
                          ? 'Undo cancelled'
                          : 'Mark cancelled'}
                      </DropdownMenuItem>

                      <DropdownMenuSeparator />
                      <DropdownMenuItem
                        variant="destructive"
                        onClick={() => setIsDeleteDialogOpen(true)}
                      >
                        <Trash2 className="mr-2 h-4 w-4" />
                        Delete show
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                )}
            </div>
          </div>

          <div className="mt-1.5 text-sm text-muted-foreground">
            {venue &&
              (venue.slug ? (
                <Link
                  href={`/venues/${venue.slug}`}
                  className="font-medium text-link hover:underline"
                >
                  {venue.name}
                </Link>
              ) : (
                <span className="font-medium text-link">
                  {venue.name}
                </span>
              ))}
            {hasStatedPrice(show) && (
              <span>
                &nbsp;•&nbsp;<ShowPrice show={show} />
              </span>
            )}
            {show.age_requirement && (
              <span>&nbsp;•&nbsp;{show.age_requirement}</span>
            )}
            {startTime && <span>&nbsp;•&nbsp;{startTime}</span>}
            {unresolvedZoneStartTime && (
              <span>
                &nbsp;•&nbsp;
                <span className="font-data text-xs">
                  {unresolvedZoneStartTime} &middot; zone unresolved
                </span>
              </span>
            )}
            {SHOW_LIST_FEATURE_POLICY.ownership.showDetailsLink && (
              <>
                <span>&nbsp;•&nbsp;</span>
                <Link
                  href={`/shows/${show.slug || show.id}`}
                  className="text-link underline underline-offset-2 hover:no-underline"
                >
                  Details
                </Link>
              </>
            )}
          </div>
        </div>
      </div>

      {isEditing && (
        <div className="mt-4 border-t border-border/50 pt-4">
          <ShowForm
            mode="edit"
            initialData={show}
            onSuccess={() => {
              setIsEditing(false)
              onSubmissionChanged()
            }}
            onCancel={() => setIsEditing(false)}
          />
        </div>
      )}

      <UnpublishShowDialog
        show={show}
        open={isUnpublishDialogOpen}
        onOpenChange={setIsUnpublishDialogOpen}
        onSuccess={onSubmissionChanged}
      />
      <MakePrivateDialog
        show={show}
        open={isMakePrivateDialogOpen}
        onOpenChange={setIsMakePrivateDialogOpen}
        onSuccess={onSubmissionChanged}
      />
      <PublishShowDialog
        show={show}
        open={isPublishDialogOpen}
        onOpenChange={setIsPublishDialogOpen}
        onSuccess={onSubmissionChanged}
      />
      <VenueDeniedDialog
        show={show}
        open={isVenueDeniedDialogOpen}
        onOpenChange={setIsVenueDeniedDialogOpen}
      />
      <DeleteShowDialog
        show={show}
        open={isDeleteDialogOpen}
        onOpenChange={setIsDeleteDialogOpen}
        onSuccess={onSubmissionDeleted}
      />
    </article>
  )
}

export function ShowSubmissionsConsole() {
  const router = useRouter()
  const searchParams = useSearchParams()
  const queryClient = useQueryClient()
  const { isAuthenticated, user } = useAuthContext()
  const gate = useAuthRouteGuard()
  const [submissionsOffset, setSubmissionsOffset] = useState(0)
  const submissionUserId = user?.id
  const { data, isLoading, error, refetch } = useMySubmissions({
    enabled: isAuthenticated,
    userId: submissionUserId,
    limit: SUBMISSIONS_PAGE_SIZE,
    offset: submissionsOffset,
  })
  const [dialogDismissed, setDialogDismissed] = useState(false)
  const isPrivateSubmission = searchParams.get('submitted') === 'private'
  const showSuccessDialog = !dialogDismissed && isPrivateSubmission
  const currentUserId = user?.id
  const refreshSubmissions = useCallback(() => {
    void refetchAfterMutation(queryClient, queryKeys.mySubmissions.all)
  }, [queryClient])
  const handleSubmissionDeleted = useCallback(() => {
    refreshSubmissions()
    if (submissionsOffset > 0 && data?.shows.length === 1) {
      setSubmissionsOffset(offset =>
        Math.max(0, offset - SUBMISSIONS_PAGE_SIZE)
      )
    }
  }, [data?.shows.length, refreshSubmissions, submissionsOffset])

  const handleDialogClose = (open: boolean) => {
    if (open) return

    setDialogDismissed(true)
    const nextParams = new URLSearchParams(searchParams.toString())
    nextParams.delete('submitted')
    const queryString = nextParams.toString()
    router.replace(
      queryString
        ? `${SHOW_SUBMISSIONS_PATH}?${queryString}`
        : SHOW_SUBMISSIONS_PATH,
      { scroll: false }
    )
  }

  if (gate === 'loading') {
    return <ShowSubmissionsLoading />
  }

  if (gate === 'blank') {
    return null
  }

  return (
    <div className="container mx-auto max-w-6xl px-4 py-5 md:py-10">
      <SubmissionSuccessDialog
        open={showSuccessDialog}
        onOpenChange={handleDialogClose}
      />

      <header className="mb-4 md:mb-7">
        <div className="text-xs font-bold text-muted-foreground">
          Contribute
        </div>
        <h1 className="mt-2 text-2xl font-semibold tracking-tight md:text-[28px]">
          Show submissions
        </h1>
        <p className="mt-1.5 text-sm text-muted-foreground">
          Track the shows you submitted and manage their visibility, details,
          and status.
        </p>
      </header>

      {isLoading ? (
        <div className="flex justify-center py-12">
          <Loader2 className="h-8 w-8 animate-spin text-primary" />
        </div>
      ) : error ? (
        <div className="py-12 text-center">
          <div className="text-destructive">
            Failed to load your submissions. Please try again later.
          </div>
          <div className="mt-5 flex justify-center gap-3">
            {submissionsOffset > 0 && (
              <Button
                variant="outline"
                size="sm"
                onClick={() =>
                  setSubmissionsOffset(offset =>
                    Math.max(0, offset - SUBMISSIONS_PAGE_SIZE)
                  )
                }
              >
                Previous page
              </Button>
            )}
            <Button variant="outline" size="sm" onClick={() => void refetch()}>
              Retry
            </Button>
          </div>
        </div>
      ) : data?.shows.length ? (
        <>
          <section className="w-full" aria-label="Submitted shows">
            {data.shows.map(show => (
              <SubmissionShowCard
                key={show.id}
                show={show}
                currentUserId={currentUserId}
                isAdmin={user?.is_admin}
                onSubmissionChanged={refreshSubmissions}
                onSubmissionDeleted={handleSubmissionDeleted}
              />
            ))}
          </section>
          {data.total > SUBMISSIONS_PAGE_SIZE && (
            <nav
              aria-label="Show submissions pages"
              className="mt-6 flex items-center justify-between gap-4"
            >
              <Button
                variant="outline"
                size="sm"
                disabled={submissionsOffset === 0}
                onClick={() =>
                  setSubmissionsOffset(offset =>
                    Math.max(0, offset - SUBMISSIONS_PAGE_SIZE)
                  )
                }
              >
                Previous
              </Button>
              <span className="text-xs text-muted-foreground">
                {submissionsOffset + 1}–
                {Math.min(submissionsOffset + data.shows.length, data.total)} of{' '}
                {data.total}
              </span>
              <Button
                variant="outline"
                size="sm"
                disabled={submissionsOffset + data.shows.length >= data.total}
                onClick={() =>
                  setSubmissionsOffset(offset => offset + SUBMISSIONS_PAGE_SIZE)
                }
              >
                Next
              </Button>
            </nav>
          )}
        </>
      ) : submissionsOffset > 0 ? (
        <div className="py-12 text-center">
          <p className="font-medium text-foreground">
            No submissions on this page.
          </p>
          <Button
            variant="outline"
            size="sm"
            className="mt-5"
            onClick={() =>
              setSubmissionsOffset(offset =>
                Math.max(0, offset - SUBMISSIONS_PAGE_SIZE)
              )
            }
          >
            Previous page
          </Button>
        </div>
      ) : (
        <div className="pb-6 pt-12">
          <p className="font-medium text-foreground">
            No show submissions yet.
          </p>
          <p className="mt-2 text-sm text-muted-foreground">
            Shows you submit will appear here.
          </p>
          <div className="mt-5 flex flex-wrap items-center gap-x-5 gap-y-2">
            <Button asChild variant="outline" size="sm">
              <Link href="/shows/submit">Submit a show</Link>
            </Button>
            <BracketLink
              label="contribution opportunities"
              href="/contribute"
              className="font-data text-xs"
            />
          </div>
        </div>
      )}
    </div>
  )
}

export function ShowSubmissionsLoading() {
  return (
    <div className="flex min-h-screen items-center justify-center">
      <Loader2 className="h-8 w-8 animate-spin text-primary" />
    </div>
  )
}
