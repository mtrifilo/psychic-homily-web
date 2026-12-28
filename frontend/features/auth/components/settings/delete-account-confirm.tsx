'use client'

import { useState, type MouseEvent, type ReactNode } from 'react'
import Link from 'next/link'
import { AlertTriangle, Eye, EyeOff, Loader2, Lock } from 'lucide-react'
import { useDeletionSummary } from '@/features/auth'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { isPlainNavigationClick } from '@/components/shared/paginationChrome'
import { AUTH_LINK_REL, buildReauthHref } from '@/lib/auth-href'
import {
  getErrorStatus,
  isReauthRequired,
  REAUTH_REQUIRED_MESSAGE,
} from '@/lib/errors'
import { DeleteAccountNotice } from './delete-account-notice'
import { DELETE_ACCOUNT_RETURN_HREF } from './delete-account-return'

/** Is signing in again what this failure asks for? */
export function needsSignInAgain(error: unknown): boolean {
  return isReauthRequired(error) || getErrorStatus(error) === 401
}

/**
 * Did this delete fail without the server's own answer reaching us? The account
 * may then be closed. An error with a 2xx status is a success whose body could
 * not be read; a 502 or 504 is a proxy speaking for a server it lost.
 */
export function isLostReply(error: unknown): boolean {
  if (!error) return false
  const status = getErrorStatus(error)
  return (
    status === undefined ||
    (status >= 200 && status < 300) ||
    status === 502 ||
    status === 504
  )
}

export const SUMMARY_FAILED_MESSAGE =
  'Failed to load account data. Please try again.'

/**
 * For a delete that is a lost reply ({@link isLostReply}). The server may have closed the account
 * before the connection went, so it must not say that nothing was deleted.
 */
export const LOST_REPLY_MESSAGE =
  'The connection dropped before we heard back. Your account may already be closed. Reload the page to check.'

/** The line for a summary that failed to load. */
export function summaryFailedLine(error: unknown, lostReply: boolean): string {
  return lostReply && getErrorStatus(error) === 401
    ? LOST_REPLY_MESSAGE
    : SUMMARY_FAILED_MESSAGE
}

/** An account with no address, or not loaded yet, is not named. */
function confirmLine(email: string | undefined): string {
  return email
    ? `Confirm that you want to delete the account for ${email}.`
    : 'Confirm that you want to delete your account.'
}

function ConfirmStep({
  email,
  footer,
  children,
}: {
  email: string | undefined
  footer: ReactNode
  children: ReactNode
}) {
  return (
    <>
      <DialogHeader>
        <DialogTitle className="flex items-center gap-2 text-destructive">
          <AlertTriangle className="h-5 w-5" />
          Confirm Account Deletion
        </DialogTitle>
        <DialogDescription className="wrap-anywhere">
          {confirmLine(email)}
        </DialogDescription>
      </DialogHeader>
      <div className="space-y-4 py-4">{children}</div>
      <DialogFooter className="gap-2 sm:gap-0">{footer}</DialogFooter>
    </>
  )
}

/**
 * The confirm step for a sign-in that is too old, or gone. `onLeave` runs when
 * the link takes this page away: the router keeps the page mounted, and a
 * dialog left open would come back with the reader's earlier tick.
 */
export function SignInAgainStep({
  email,
  onBack,
  onLeave,
}: {
  email: string | undefined
  onBack: () => void
  onLeave: () => void
}) {
  return (
    <ConfirmStep
      email={email}
      footer={
        <>
          <Button variant="outline" onClick={onBack}>
            Back
          </Button>
          <Button asChild>
            <Link
              href={buildReauthHref(DELETE_ACCOUNT_RETURN_HREF)}
              rel={AUTH_LINK_REL}
              onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                if (isPlainNavigationClick(event)) onLeave()
              }}
            >
              Sign in again
            </Link>
          </Button>
        </>
      }
    >
      <DeleteAccountNotice
        tone="pending"
        role="alert"
        title={REAUTH_REQUIRED_MESSAGE}
      >
        We&apos;ll bring you back here to finish. Nothing is deleted until you
        confirm.
      </DeleteAccountNotice>
    </ConfirmStep>
  )
}

/**
 * The confirm step of an account not known to have a password. It asks the
 * server how recent the sign-in is each time it is shown and waits for that
 * answer: a cached one may be older than the time a sign-in counts for. The
 * answer only picks the screen; the delete route decides for itself.
 */
export function PasswordlessConfirmStep({
  viewerId,
  lostReply,
  onBack,
  onLeave,
  children,
}: {
  viewerId: string | undefined
  /** An earlier delete got no answer, so a 401 may mean it went through. */
  lostReply: boolean
  onBack: () => void
  onLeave: () => void
  /** The form, shown to a sign-in recent enough to delete the account. */
  children: ReactNode
}) {
  const summary = useDeletionSummary({ enabled: true, viewerId })
  const email = summary.data?.email

  const asking =
    !summary.isFetchedAfterMount || (summary.isError && summary.isFetching)
  if (
    asking ||
    (summary.isError && (lostReply || !needsSignInAgain(summary.error)))
  ) {
    return (
      <ConfirmStep
        email={email}
        footer={
          <>
            <Button variant="outline" onClick={onBack}>
              Back
            </Button>
            {!asking && (
              <Button onClick={() => void summary.refetch()}>Try again</Button>
            )}
          </>
        }
      >
        {asking ? (
          <div role="status" className="flex items-center justify-center py-4">
            <Loader2
              aria-label="Loading"
              className="h-6 w-6 animate-spin text-muted-foreground"
            />
          </div>
        ) : (
          <ErrorLine>
            {summaryFailedLine(summary.error, lostReply)}
          </ErrorLine>
        )}
      </ConfirmStep>
    )
  }

  if (summary.isError || !summary.data?.recent_sign_in) {
    return <SignInAgainStep email={email} onBack={onBack} onLeave={onLeave} />
  }
  return <>{children}</>
}

export function ErrorLine({ children }: { children: ReactNode }) {
  return (
    <div
      role="alert"
      className="rounded-md bg-destructive/10 p-3 text-sm text-destructive"
    >
      {children}
    </div>
  )
}

export interface DeleteAccountFormProps {
  email: string | undefined
  hasPassword: boolean
  /** The reader came back from the sign-in this dialog asked for. */
  signedInAgain?: boolean
  password: string
  onPasswordChange: (value: string) => void
  reason: string
  onReasonChange: (value: string) => void
  confirmed: boolean
  onConfirmedChange: (value: boolean) => void
  isDeleting: boolean
  errorMessage: string | null
  onBack: () => void
  onDelete: () => void
}

/** The confirm step's form: the password when there is one, and the tick. */
export function DeleteAccountForm({
  email,
  hasPassword,
  signedInAgain = false,
  password,
  onPasswordChange,
  reason,
  onReasonChange,
  confirmed,
  onConfirmedChange,
  isDeleting,
  errorMessage,
  onBack,
  onDelete,
}: DeleteAccountFormProps) {
  const [showPassword, setShowPassword] = useState(false)

  return (
    <ConfirmStep
      email={email}
      footer={
        <>
          <Button variant="outline" onClick={onBack} disabled={isDeleting}>
            Back
          </Button>
          <Button
            variant="destructive"
            onClick={onDelete}
            disabled={!confirmed || (hasPassword && !password) || isDeleting}
          >
            {isDeleting ? (
              <>
                <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                Deleting...
              </>
            ) : (
              'Delete My Account'
            )}
          </Button>
        </>
      }
    >
      {signedInAgain && (
        <DeleteAccountNotice
          tone="success"
          role="status"
          title="You're signed in again."
        >
          You can delete your account now.
        </DeleteAccountNotice>
      )}

      {hasPassword && (
        <div className="space-y-2">
          <Label htmlFor="delete-password">Password</Label>
          <div className="relative">
            <Lock className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              id="delete-password"
              type={showPassword ? 'text' : 'password'}
              value={password}
              onChange={e => onPasswordChange(e.target.value)}
              className="pl-10 pr-10"
              disabled={isDeleting}
            />
            <button
              type="button"
              onClick={() => setShowPassword(!showPassword)}
              className="absolute right-3 top-1/2 -translate-y-1/2 rounded-sm text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
              aria-label={showPassword ? 'Hide password' : 'Show password'}
            >
              {showPassword ? (
                <EyeOff className="h-4 w-4" />
              ) : (
                <Eye className="h-4 w-4" />
              )}
            </button>
          </div>
        </div>
      )}

      <div className="space-y-2">
        <Label htmlFor="delete-reason">Why are you leaving? (optional)</Label>
        <Textarea
          id="delete-reason"
          placeholder="Your feedback helps us improve..."
          value={reason}
          onChange={e => onReasonChange(e.target.value)}
          rows={3}
          disabled={isDeleting}
          className="resize-none"
        />
      </div>

      <div className="flex items-start space-x-3">
        <Checkbox
          id="confirm-delete"
          checked={confirmed}
          onCheckedChange={checked => onConfirmedChange(checked === true)}
          disabled={isDeleting}
        />
        <Label
          htmlFor="confirm-delete"
          className="text-sm leading-relaxed text-muted-foreground"
        >
          I understand that my account will be deactivated and scheduled for
          permanent deletion after 30 days.
        </Label>
      </div>

      {errorMessage !== null && <ErrorLine>{errorMessage}</ErrorLine>}
    </ConfirmStep>
  )
}
