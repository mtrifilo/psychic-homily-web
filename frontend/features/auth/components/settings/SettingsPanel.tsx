'use client'

import { useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'next/navigation'
import * as Sentry from '@sentry/nextjs'
import { useAuthContext } from '@/lib/context/AuthContext'
import { useExportData, useGenerateCLIToken } from '@/features/auth'
import {
  VerificationResend,
  VerificationResendButton,
  VerificationResendFailed,
  VerificationResendSessionExpired,
  VerificationResendStatus,
  type ResendStatusFormat,
} from '../verification-resend'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import {
  CheckCircle2,
  AlertCircle,
  Loader2,
  AlertTriangle,
  Download,
  Terminal,
  Copy,
  Check,
} from 'lucide-react'
import { PasswordSettings } from './password-settings'
import { SessionsSettings } from './sessions'
import { DeleteAccountDialog } from './delete-account-dialog'
import {
  asksToReopenDeleteAccount,
  forgetDeleteAccountReturn,
  takeDeleteAccountReturn,
} from './delete-account-return'
import { OAuthAccounts } from './oauth-accounts'
import { PasskeyManagement } from './passkey-management'
import { APITokenManagement } from './api-token-management'
import { FavoriteCitiesSettings } from './favorite-cities'
import { HomeLayoutSettings } from './home-layout'
import { AlertSettings } from './alert-settings'
import { NotificationSettings } from './notification-settings'
import { ReplyPermissionSettings } from './reply-permission-settings'
import { SettingsCalendarCard } from '@/features/collections/components/saved-shows-calendar/SettingsCalendarCard'
import { CALENDAR_FEED_SETTINGS_ANCHOR } from './calendar-feed-anchor'
import { cn } from '@/lib/utils'
import { SETTINGS_ANCHOR_SCROLL_MT, useAnchorScroll } from './useAnchorScroll'
import { useAutoDismissBanner } from '@/lib/hooks/common'
import { anyCommentsEnabled } from '@/lib/featureSwitches'
import { CredentialErrorMessage } from '@/components/shared/CredentialErrorMessage'

// How long the "copied ✓" confirmation stays up after copying the CLI token.
const TOKEN_COPIED_DISMISS_MS = 2000

// Terser than the landing surfaces' status line by design: this row sits in a
// dense settings column, not on a dedicated landing surface.
const formatSettingsResendStatus: ResendStatusFormat = (sent, secondsRemaining) =>
  [sent ? 'Sent' : null, secondsRemaining > 0 ? `Again in ${secondsRemaining}s` : null]
    .filter(Boolean)
    .join(' · ') || null

/**
 * The backend reports the CLI token's lifetime in seconds (expires_in): whole
 * days when it has them, hours otherwise.
 */
function formatTokenLifetime(seconds: number): string {
  const day = 86_400
  if (seconds >= day && seconds % day === 0) {
    const days = seconds / day
    return `${days} ${days === 1 ? 'day' : 'days'}`
  }
  const hours = Math.round(seconds / 3_600)
  return `${hours} ${hours === 1 ? 'hour' : 'hours'}`
}

/**
 * Settings tab, board J card order (PSY-1414 / PSY-1508), with Alerts +
 * Your area inserted by PSY-1905 and Home page by PSY-2104:
 * Account → Favorite cities → Home page → Alerts → Your area → Account emails
 * → Calendar (the saved shows calendar and the follows feed, one key) →
 * Default reply permission → Connected accounts → Passkeys → Password (Set a
 * password or Change password) → Sessions → API tokens → CLI authentication →
 * Export → Danger zone.
 */
export function SettingsPanel() {
  const { user } = useAuthContext()
  const exportData = useExportData()
  const generateCLIToken = useGenerateCLIToken()
  const [deleteDialogOpen, setDeleteDialogOpen] = useState(false)
  // The address opens the delete dialog too, for a reader back from signing in
  // again. The address catches up with a close a moment later, so the close is
  // remembered until it does; the next arrival then opens the dialog again.
  const reopenAsked = asksToReopenDeleteAccount(useSearchParams())
  const [reopenClosed, setReopenClosed] = useState(false)
  // Each arrival gets a newly mounted dialog. The router keeps this page
  // mounted while the reader signs in, which can cut the closing animation
  // short with the box still in the document and its backdrop gone. Opened from
  // that state, the backdrop is added after the box and covers it.
  const [reopenWasAsked, setReopenWasAsked] = useState(reopenAsked)
  const [arrivals, setArrivals] = useState(0)
  const [returningAccount, setReturningAccount] = useState<number | null>(null)
  if (reopenAsked !== reopenWasAsked) {
    setReopenWasAsked(reopenAsked)
    setReopenClosed(false)
    setReturningAccount(null)
    if (reopenAsked) setArrivals(arrivals + 1)
  }
  const deleteDialogReopened = reopenAsked && !reopenClosed

  const dangerZoneRef = useRef<HTMLDivElement>(null)
  const deleteButtonRef = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (!reopenAsked) return
    // Taking the record removes it, so it cannot happen during render, and
    // React may run an effect twice. Set at once: a later update would show the
    // first step for a moment.
    const account = takeDeleteAccountReturn()
    // eslint-disable-next-line react-hooks/set-state-in-effect
    if (account !== null) setReturningAccount(account)
    dangerZoneRef.current?.scrollIntoView({ block: 'start' })
  }, [reopenAsked])

  const handleDeleteDialogOpenChange = (open: boolean) => {
    setDeleteDialogOpen(open)
    if (!open) setReturningAccount(null)
    if (!open && reopenAsked) {
      setReopenClosed(true)
      forgetDeleteAccountReturn()
    }
  }
  const calendarFeedAnchorRef = useAnchorScroll(CALENDAR_FEED_SETTINGS_ANCHOR)
  const [cliToken, setCLIToken] = useState<string | null>(null)
  const [cliTokenLifetimeSeconds, setCLITokenLifetimeSeconds] = useState<number | null>(null)
  // Shared auto-dismiss primitive rather than a hand-rolled timer, which must
  // not outlive unmount. See useAutoDismissBanner / useDismissTimer (PSY-1664).
  const {
    value: tokenCopied,
    show: showTokenCopied,
    clear: clearTokenCopied,
  } = useAutoDismissBanner<true>(TOKEN_COPIED_DISMISS_MS)

  const handleExportData = async () => {
    try {
      const data = await exportData.mutateAsync()
      const blob = new Blob([JSON.stringify(data, null, 2)], {
        type: 'application/json',
      })
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = `psychic-homily-export-${new Date().toISOString().split('T')[0]}.json`
      document.body.appendChild(a)
      a.click()
      document.body.removeChild(a)
      URL.revokeObjectURL(url)
    } catch (error) {
      Sentry.captureException(error, {
        level: 'error',
        tags: { service: 'settings', error_type: 'data_export' },
      })
    }
  }

  const handleGenerateCLIToken = async () => {
    try {
      const response = await generateCLIToken.mutateAsync()
      setCLIToken(response.token ?? null)
      setCLITokenLifetimeSeconds(response.expires_in ?? null)
      clearTokenCopied()
    } catch (error) {
      Sentry.captureException(error, {
        level: 'error',
        tags: { service: 'settings', error_type: 'cli_token' },
      })
    }
  }

  const handleCopyToken = async () => {
    if (cliToken) {
      await navigator.clipboard.writeText(cliToken)
      showTokenCopied(true)
    }
  }

  const isEmailVerified = user?.email_verified || user?.is_admin

  return (
    <div className="space-y-6">
      {/* Account — email + verification fold (moved from Profile tab) */}
      <Card>
        <CardHeader>
          <CardTitle className="text-base">Account</CardTitle>
          <CardDescription>
            Your sign-in email. Verification unlocks contributions.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap items-center gap-3">
            <span className="text-sm font-semibold">Email</span>
            <span className="font-data text-[13px]">{user?.email}</span>
            {isEmailVerified ? (
              <Badge variant="outline">
                Verified
              </Badge>
            ) : (
              <Badge>Unverified</Badge>
            )}
          </div>

          {!isEmailVerified && (
            <VerificationResend service="settings">
              <div className="flex flex-wrap items-center gap-2.5">
                <VerificationResendButton variant="outline" size="sm">
                  Resend verification
                </VerificationResendButton>

                <VerificationResendStatus
                  format={formatSettingsResendStatus}
                  className="text-xs text-muted-foreground"
                />

                <VerificationResendSessionExpired>
                  Your session has expired. Sign in again to resend.
                </VerificationResendSessionExpired>

                <VerificationResendFailed />
              </div>
            </VerificationResend>
          )}

          {user?.is_admin && (
            <p className="text-xs text-muted-foreground">
              Admin accounts can contribute without email verification.
            </p>
          )}
        </CardContent>
      </Card>

      <FavoriteCitiesSettings />

      <HomeLayoutSettings />

      {/* Alerts + Your area (PSY-1905). Sits ahead of Account emails because
          it is the card people come here for, and because the reminder and
          digest rows that used to live in that card moved into this matrix. */}
      <AlertSettings />

      <NotificationSettings />

      {/* The card's shell renders while its status loads, so the fragment
          always resolves. */}
      <SettingsCalendarCard
        anchorRef={calendarFeedAnchorRef}
        id={CALENDAR_FEED_SETTINGS_ANCHOR}
        className={SETTINGS_ANCHOR_SCROLL_MT}
      />

      {anyCommentsEnabled() && <ReplyPermissionSettings />}

      <OAuthAccounts />

      <PasskeyManagement />

      <PasswordSettings />

      <SessionsSettings />

      {user?.is_admin && <APITokenManagement />}

      {user?.is_admin && (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">CLI authentication</CardTitle>
            <CardDescription>
              Generate a token for the ph command-line tool.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <div className="space-y-3">
              {cliToken ? (
                <div className="space-y-3">
                  <div className="flex items-center gap-2">
                    <code className="flex-1 rounded-md border bg-muted/30 p-3 font-code text-xs break-all">
                      {cliToken}
                    </code>
                    <Button
                      variant="outline"
                      size="icon"
                      onClick={handleCopyToken}
                      className="shrink-0"
                    >
                      {tokenCopied ? (
                        <Check className="h-4 w-4 text-success-foreground" />
                      ) : (
                        <Copy className="h-4 w-4" />
                      )}
                    </Button>
                  </div>
                  <p className="flex items-center gap-2 text-xs text-muted-foreground">
                    <AlertCircle className="h-3 w-3 shrink-0" />
                    {cliTokenLifetimeSeconds != null &&
                      `This token expires in ${formatTokenLifetime(cliTokenLifetimeSeconds)}. `}
                    Copy it now. It won&apos;t be shown again.
                  </p>
                  <Button
                    onClick={handleGenerateCLIToken}
                    disabled={generateCLIToken.isPending}
                    variant="outline"
                    size="sm"
                  >
                    {generateCLIToken.isPending ? (
                      <Loader2 className="h-4 w-4 animate-spin" />
                    ) : (
                      <Terminal className="h-4 w-4" />
                    )}
                    Generate new token
                  </Button>
                </div>
              ) : (
                <Button
                  onClick={handleGenerateCLIToken}
                  disabled={generateCLIToken.isPending}
                  variant="outline"
                  size="sm"
                >
                  {generateCLIToken.isPending ? (
                    <Loader2 className="h-4 w-4 animate-spin" />
                  ) : (
                    <Terminal className="h-4 w-4" />
                  )}
                  Generate CLI token
                </Button>
              )}

              {generateCLIToken.isError && (
                <div role="alert" className="flex items-center gap-2 text-sm text-destructive">
                  <AlertCircle className="h-4 w-4 shrink-0" />
                  <span>
                    <CredentialErrorMessage
                      error={generateCLIToken.error}
                      fallback={
                        generateCLIToken.error?.message ||
                        'Failed to generate token. Please try again.'
                      }
                    />
                  </span>
                </div>
              )}
            </div>
          </CardContent>
        </Card>
      )}

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Export your data</CardTitle>
          <CardDescription>
            Download everything tied to your account — profile, contributions,
            collections, saved shows — as JSON.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <Button
            onClick={handleExportData}
            disabled={exportData.isPending}
            variant="outline"
            size="sm"
          >
            {exportData.isPending ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <Download className="h-4 w-4" />
            )}
            Export JSON
          </Button>

          {exportData.isError && (
            <div role="alert" className="flex items-center gap-2 text-sm text-destructive">
              <AlertCircle className="h-4 w-4 shrink-0" />
              <span>
                {exportData.error?.message || 'Failed to export data. Please try again.'}
              </span>
            </div>
          )}

          {exportData.isSuccess && (
            <div className="flex items-center gap-2 text-sm text-success-foreground">
              <CheckCircle2 className="h-4 w-4 shrink-0" />
              <span>Data exported successfully! Check your downloads folder.</span>
            </div>
          )}
        </CardContent>
      </Card>

      <Card
        ref={dangerZoneRef}
        className={cn('border-destructive', SETTINGS_ANCHOR_SCROLL_MT)}
      >
        <CardHeader>
          <CardTitle className="text-base text-destructive">Danger zone</CardTitle>
          <CardDescription>
            Deleting your account removes your profile and sign-in. Attributed
            contributions remain, re-attributed to &ldquo;[deleted]&rdquo;.
            Recoverable for 30 days.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <Button
            ref={deleteButtonRef}
            variant="destructive"
            size="sm"
            onClick={() => setDeleteDialogOpen(true)}
          >
            <AlertTriangle className="h-4 w-4" />
            Delete account
          </Button>
        </CardContent>
      </Card>

      <DeleteAccountDialog
        key={arrivals}
        open={deleteDialogOpen || deleteDialogReopened}
        returningAccount={deleteDialogReopened ? returningAccount : null}
        returnFocusRef={deleteButtonRef}
        onOpenChange={handleDeleteDialogOpenChange}
      />
    </div>
  )
}
