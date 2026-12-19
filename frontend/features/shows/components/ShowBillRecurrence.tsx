import { ShowHeaderGroup } from './ShowHeaderGroup'
import { billRecurrenceSegments } from './showTimelineCopy'
import type { RecurrenceBillArtist } from './showTimelineCopy'
import type { ShowTimelineRecurrence } from '../types'

export type { RecurrenceBillArtist }

export interface ShowBillRecurrenceProps {
  recurrence: ShowTimelineRecurrence[]
  /** The bill as rendered above, the source of every name in this group. */
  artists: RecurrenceBillArtist[]
  /**
   * The venue's `More shows in {city} →`, closing the group. Rendered only
   * when the group renders; the caller moves it to THE VENUE row otherwise.
   */
  onward?: React.ReactNode
}

/**
 * What this place already knows about tonight's bill, as the LAST TIME HERE
 * group of the header's history, one line per act:
 *
 *   Modest Mouse · Chicago, Nov 2023, Aragon Ballroom
 *   Califone · hometown show
 *   More shows in Chicago →
 *
 * SELF-HIDING, label included, when the archive has nothing to say.
 * `billRecurrenceSegments` owns which acts get a line and whether the group is
 * worth printing at all, including the all-local rule; this component only
 * renders what it returns.
 */
export function ShowBillRecurrence({
  recurrence,
  artists,
  onward,
}: ShowBillRecurrenceProps) {
  const segments = billRecurrenceSegments(recurrence, artists)
  if (segments.length === 0) return null

  return (
    <ShowHeaderGroup label="LAST TIME HERE">
      <div
        data-testid="show-bill-recurrence"
        className="mt-1.5 flex flex-col items-start gap-y-1 text-sm text-muted-foreground sm:mt-0"
      >
        {segments.map(segment => (
          <span key={segment.id} data-testid="bill-recurrence-line">
            <span className="text-foreground">{segment.name}</span>
            {/* The middot is decoration and hidden; the spaces around it are
                real text nodes OUTSIDE the hidden span, so the name and the
                detail are not announced run together. */}
            {' '}
            <span aria-hidden="true" className="text-muted-foreground/60">
              &middot;
            </span>{' '}
            <span>{segment.detail}</span>
          </span>
        ))}
        {onward && <span className="mt-1 sm:mt-0.5">{onward}</span>}
      </div>
    </ShowHeaderGroup>
  )
}
