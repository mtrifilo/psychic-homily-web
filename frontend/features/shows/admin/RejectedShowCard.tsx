'use client'

import { memo, useState } from 'react'
import { Calendar, MapPin, XCircle, CheckCircle } from 'lucide-react'
import type { ShowResponse } from '@/features/shows'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { formatShortDate, formatAdminTime } from '@/lib/utils/formatters'
import { ApproveShowDialog } from './ApproveShowDialog'
import { billView, billNameTexts, showTitleText } from '../billView'
import { KindNote } from '../components/PlainNames'

interface RejectedShowCardProps {
  show: ShowResponse
}

/**
 * Memoized to prevent unnecessary re-renders when list updates
 */
export const RejectedShowCard = memo(function RejectedShowCard({ show }: RejectedShowCardProps) {
  const [showApproveDialog, setShowApproveDialog] = useState(false)
  const venue = show.venues[0]
  const { plainLead } = billView(show)
  const artistNames = billNameTexts(show).join(', ')

  return (
    <>
      <div className="flex items-start gap-4 p-3 rounded-lg border border-destructive/20 bg-card/50 hover:bg-card/80 transition-colors">
        {/* Date column */}
        <div className="flex-shrink-0 text-center min-w-[60px]">
          <div className="text-sm font-medium">{formatShortDate(show.event_date).split(',')[0].split(' ')[0]}</div>
          <div className="text-lg font-bold">{new Date(show.event_date).getDate()}</div>
          <div className="text-xs text-muted-foreground">{formatAdminTime(show.event_date)}</div>
        </div>

        {/* Main content */}
        <div className="flex-1 min-w-0 space-y-1">
          <div className="flex items-center gap-2">
            <h3 className={`font-medium ${plainLead ? 'min-w-0 break-words' : 'truncate'}`}>
              {showTitleText(show)}
              <KindNote kind={plainLead?.kind ?? null} />
            </h3>
            <Badge
              variant="outline"
              className="text-destructive border-destructive/50 gap-1 shrink-0 text-xs py-0"
            >
              <XCircle className="h-3 w-3" />
              Rejected
            </Badge>
          </div>

          {/* Venue & Artists on same line */}
          <div className="flex items-center gap-3 text-sm text-muted-foreground">
            {venue && (
              <span className="flex items-center gap-1 truncate">
                <MapPin className="h-3 w-3 shrink-0" />
                {venue.name}, {venue.city}
              </span>
            )}
            {artistNames && (
              <span className="truncate">• {artistNames}</span>
            )}
          </div>

          {/* Rejection reason inline */}
          {show.rejection_reason && (
            <p className="text-xs text-destructive/80 truncate">
              <span className="font-medium">Reason:</span> {show.rejection_reason}
            </p>
          )}
        </div>

        {/* Actions */}
        <div className="flex items-center gap-2 shrink-0">
          <div className="text-xs text-muted-foreground text-right mr-2">
            <Calendar className="h-3 w-3 inline mr-1" />
            {formatShortDate(show.updated_at)}
          </div>
          <Button
            variant="outline"
            size="sm"
            className="gap-1"
            onClick={() => setShowApproveDialog(true)}
          >
            <CheckCircle className="h-3.5 w-3.5" />
            Approve
          </Button>
        </div>
      </div>

      <ApproveShowDialog
        show={show}
        open={showApproveDialog}
        onOpenChange={setShowApproveDialog}
      />
    </>
  )
})
