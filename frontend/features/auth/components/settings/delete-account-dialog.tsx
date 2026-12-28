'use client'

import { useState, useEffect } from 'react'
import * as Sentry from '@sentry/nextjs'
import { useRouter } from 'next/navigation'
import {
  AlertTriangle,
  Loader2,
  CheckCircle2,
  Calendar,
  Bookmark,
  Disc3,
  Key,
  MessageSquare,
  PenLine,
} from 'lucide-react'
import { useDeletionSummary, useDeleteAccount } from '@/features/auth'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { useDismissTimer } from '@/lib/hooks/common/useDismissTimer'
import {
  DeleteAccountForm,
  ErrorLine,
  needsSignInAgain,
  PasswordlessConfirmStep,
  SignInAgainStep,
  SUMMARY_FAILED_MESSAGE,
} from './delete-account-confirm'
import { DeleteAccountNotice } from './delete-account-notice'
import { formatPasswordConfirmError } from './password-confirm-errors'
import { AuthErrorCode, getErrorStatus, isAuthError } from '@/lib/errors'

interface DeleteAccountDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  /**
   * The address asks for the dialog at its confirm step, as it does on the way
   * back from signing in again. Not proof of that sign-in: anyone can write
   * the address.
   */
  reopened?: boolean
}

type Step = 'warning' | 'confirm' | 'success'

const SUCCESS_REDIRECT_MS = 3000

/**
 * This dialog's spelling of the shared password-confirm copy. An account with
 * no password spends the same budget, so its throttle sentence names no
 * password.
 */
export function formatDeleteAccountError(
  error: unknown,
  hasPassword = true
): string {
  return formatPasswordConfirmError(error, {
    fallback: 'Failed to delete account. Please try again.',
    throttled: hasPassword ? undefined : 'Too many attempts.',
  })
}

const SUPPORT_EMAIL = 'hello@psychichomily.com'

/**
 * What stays on the site after the account closes. Nothing for an account
 * that leaves neither comments nor edits behind.
 */
function WhatStays({
  hasComments,
  hasEdits,
}: {
  hasComments: boolean
  hasEdits: boolean
}) {
  if (!hasComments && !hasEdits) return null
  const Icon = hasComments ? MessageSquare : PenLine
  return (
    <div className="mt-3 flex items-start gap-2 border-t border-border pt-3 text-sm text-muted-foreground">
      <Icon aria-hidden className="mt-0.5 h-4 w-4 shrink-0" />
      <p>
        {hasComments &&
          'Your comments stay up and will show [deleted] in place of your name. '}
        Edits you made to the site stay too, without your name.
        {hasComments && (
          <>
            {' '}
            To have your comments removed, email{' '}
            <a
              href={`mailto:${SUPPORT_EMAIL}`}
              className="text-link underline underline-offset-2"
            >
              {SUPPORT_EMAIL}
            </a>
            .
          </>
        )}
      </p>
    </div>
  )
}

export function DeleteAccountDialog({
  open,
  onOpenChange,
  reopened = false,
}: DeleteAccountDialogProps) {
  const router = useRouter()
  // Null until the person moves to a step: until then the address decides,
  // and it can start asking for the confirm step after this mounted.
  const [chosenStep, setStep] = useState<Step | null>(null)
  const step = chosenStep ?? (reopened ? 'confirm' : 'warning')
  const [password, setPassword] = useState('')
  const [reason, setReason] = useState('')
  const [confirmed, setConfirmed] = useState(false)
  const [deletionDate, setDeletionDate] = useState<string | null>(null)

  const deletionSummary = useDeletionSummary({
    enabled: open && step === 'warning',
  })
  const deleteAccount = useDeleteAccount()
  const summary = deletionSummary.data
  // Unknown reads as none: that path asks the server before it shows a form.
  const hasPassword = summary?.has_password === true

  const resetDialogState = () => {
    setStep(null)
    setPassword('')
    setReason('')
    setConfirmed(false)
    setDeletionDate(null)
    deleteAccount.reset()
  }

  const handleDialogOpenChange = (nextOpen: boolean) => {
    if (!nextOpen) {
      resetDialogState()
    }
    onOpenChange(nextOpen)
  }

  const goHome = () => {
    handleDialogOpenChange(false)
    router.push('/')
  }

  const { schedule: scheduleGoHome, cancel: cancelGoHome } = useDismissTimer(
    goHome,
    SUCCESS_REDIRECT_MS
  )

  // An effect, not a call in handleDelete: the router can hide this page, which
  // cancels the timer, and only an effect restarts it when the page is shown.
  // A delete that settles after the page unmounts must not start one at all.
  useEffect(() => {
    if (step !== 'success') return
    scheduleGoHome()
    return cancelGoHome
  }, [step, scheduleGoHome, cancelGoHome])

  const handleDelete = async () => {
    try {
      // Resolves only for a deleted account: the hook throws a 200 that
      // carries a refusal.
      const result = await deleteAccount.mutateAsync({
        ...(hasPassword && { password }),
        reason: reason || undefined,
      })
      setDeletionDate(result.deletion_date ?? null)
      setStep('success')
    } catch (error) {
      if (needsSignInAgain(error)) {
        // The next confirmation comes after another sign-in, so it is a new one.
        setConfirmed(false)
        return
      }
      if (
        !hasPassword &&
        isAuthError(error) &&
        error.code === AuthErrorCode.VALIDATION_FAILED
      ) {
        // The account gained a password since the summary was read. A fresh
        // summary says so, and the form then asks for it.
        void deletionSummary.refetch()
      }
      // A 429 is the limiter working, not an account-deletion fault. It is
      // still reported: lib/api.ts records every 429 through
      // recordRateLimitHit, which breadcrumbs each one and promotes a sampled
      // event tagged error_type: rate_limited. What is given up here is the
      // per-occurrence event tagged service: account-deletion.
      if (getErrorStatus(error) === 429) return
      Sentry.captureException(error, {
        level: 'warning',
        tags: { service: 'account-deletion' },
      })
    }
  }

  const goBack = () => {
    setConfirmed(false)
    deleteAccount.reset()
    setStep('warning')
  }

  const confirmStep = () => {
    const leave = () => handleDialogOpenChange(false)
    if (needsSignInAgain(deleteAccount.error)) {
      return <SignInAgainStep onBack={goBack} onLeave={leave} />
    }
    const form = (
      <DeleteAccountForm
        hasPassword={hasPassword}
        signedInAgain={reopened && !hasPassword}
        password={password}
        onPasswordChange={setPassword}
        reason={reason}
        onReasonChange={setReason}
        confirmed={confirmed}
        onConfirmedChange={setConfirmed}
        isDeleting={deleteAccount.isPending}
        errorMessage={
          deleteAccount.isError
            ? formatDeleteAccountError(deleteAccount.error, hasPassword)
            : null
        }
        onBack={goBack}
        onDelete={handleDelete}
      />
    )
    if (hasPassword) return form
    return (
      <PasswordlessConfirmStep onBack={goBack} onLeave={leave}>
        {form}
      </PasswordlessConfirmStep>
    )
  }

  return (
    <Dialog open={open} onOpenChange={handleDialogOpenChange}>
      {/* Focus falls to the box itself when a step replaces the button that
          had it, and the box is not a control, so it draws no ring. The first
          step can be taller than a small phone, so the box scrolls. */}
      <DialogContent className="max-h-dvh overflow-y-auto focus:outline-none sm:max-w-md">
        {step === 'warning' && (
          <>
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2 text-destructive">
                <AlertTriangle className="h-5 w-5" />
                Delete Account
              </DialogTitle>
              <DialogDescription>
                This action will schedule your account for permanent deletion.
              </DialogDescription>
            </DialogHeader>

            <div className="space-y-4 py-4">
              {/* Data Summary */}
              {deletionSummary.isLoading ? (
                <div className="flex items-center justify-center py-4">
                  <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
                </div>
              ) : deletionSummary.isError ? (
                <ErrorLine>{SUMMARY_FAILED_MESSAGE}</ErrorLine>
              ) : (
                <>
                  <div className="rounded-lg border border-border/50 bg-muted/30 p-4">
                    <h4 className="mb-3 text-sm font-medium">
                      The following data will be affected:
                    </h4>
                    <ul className="space-y-2 text-sm text-muted-foreground">
                      <li className="flex items-center gap-2">
                        <Calendar className="h-4 w-4 shrink-0" />
                        <span>
                          <strong className="text-foreground">
                            {summary?.shows_count ?? 0}
                          </strong>{' '}
                          shows you submitted
                        </span>
                      </li>
                      <li className="flex items-center gap-2">
                        <Bookmark className="h-4 w-4 shrink-0" />
                        <span>
                          <strong className="text-foreground">
                            {summary?.saved_shows_count ?? 0}
                          </strong>{' '}
                          saved shows
                        </span>
                      </li>
                      <li className="flex items-center gap-2">
                        <Disc3 className="h-4 w-4 shrink-0" />
                        <span>
                          <strong className="text-foreground">
                            {summary?.saved_releases_count ?? 0}
                          </strong>{' '}
                          saved releases
                        </span>
                      </li>
                      <li className="flex items-center gap-2">
                        <Key className="h-4 w-4 shrink-0" />
                        <span>
                          <strong className="text-foreground">
                            {summary?.passkeys_count ?? 0}
                          </strong>{' '}
                          passkeys
                        </span>
                      </li>
                    </ul>
                    <WhatStays
                      hasComments={(summary?.comments_count ?? 0) > 0}
                      hasEdits={summary?.has_edits === true}
                    />
                  </div>

                  <DeleteAccountNotice
                    tone="pending"
                    title="30-Day Grace Period"
                  >
                    Your account will be deactivated immediately, but not
                    permanently deleted for 30 days. You can recover your
                    account by contacting support during this period.
                  </DeleteAccountNotice>
                </>
              )}
            </div>

            <DialogFooter className="gap-2 sm:gap-0">
              <Button
                variant="outline"
                onClick={() => handleDialogOpenChange(false)}
              >
                Cancel
              </Button>
              <Button
                variant="destructive"
                onClick={() => setStep('confirm')}
                disabled={deletionSummary.isLoading || deletionSummary.isError}
              >
                Continue
              </Button>
            </DialogFooter>
          </>
        )}

        {step === 'confirm' && confirmStep()}

        {step === 'success' && (
          <>
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2 text-success-foreground">
                <CheckCircle2 className="h-5 w-5" />
                Account Scheduled for Deletion
              </DialogTitle>
            </DialogHeader>

            <div className="space-y-4 py-4">
              <div className="rounded-lg border border-success-foreground bg-success p-4">
                <p className="text-sm text-foreground">
                  Your account has been deactivated and will be permanently
                  deleted on{' '}
                  <strong>
                    {deletionDate
                      ? new Date(deletionDate).toLocaleDateString('en-US', {
                          year: 'numeric',
                          month: 'long',
                          day: 'numeric',
                        })
                      : '30 days from now'}
                  </strong>
                  .
                </p>
                <p className="mt-2 text-sm text-muted-foreground">
                  If you change your mind, contact support to recover your
                  account before the deletion date.
                </p>
              </div>

              <p className="text-center text-sm text-muted-foreground">
                Redirecting to home page...
              </p>
            </div>

            <DialogFooter>
              <Button variant="outline" onClick={goHome}>
                Go to Home
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}
