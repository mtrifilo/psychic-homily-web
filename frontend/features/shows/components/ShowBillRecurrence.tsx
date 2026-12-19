import { MiddotSegments } from './MiddotSegments'
import { ShowHeaderGroup } from './ShowHeaderGroup'
import type { RecurrenceSegment } from './showTimelineCopy'

export interface ShowBillRecurrenceProps {
  /**
   * `billRecurrenceSegments(timeline.recurrence, bill)`, derived by the
   * CALLER: the show header also decides from the same list where the scene
   * link goes and whether its history block renders, so both read one value.
   * That function owns which acts get a line and whether the group is worth
   * printing at all, including the all-local rule.
   */
  segments: RecurrenceSegment[]
  /**
   * The venue's `More shows in {city} →`, closing the group, or null. The
   * caller passes it only when there is a scene to link, and moves it to THE
   * VENUE row when this group does not render.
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
 * Renders nothing, label included, for an empty list.
 */
export function ShowBillRecurrence({ segments, onward }: ShowBillRecurrenceProps) {
  if (segments.length === 0) return null

  return (
    <ShowHeaderGroup label="LAST TIME HERE">
      <div
        data-testid="show-bill-recurrence"
        className="mt-1.5 flex flex-col items-start gap-y-1 text-sm text-muted-foreground sm:mt-0"
      >
        {/* MiddotSegments owns the separator's accessibility treatment, so the
            name and the detail are never announced run together. */}
        {segments.map(segment => (
          <MiddotSegments
            key={segment.id}
            data-testid="bill-recurrence-line"
            segments={[
              <span key="name" className="text-foreground">
                {segment.name}
              </span>,
              segment.detail,
            ]}
            keys={['name', 'detail']}
          />
        ))}
        {onward && <span className="mt-1 sm:mt-0.5">{onward}</span>}
      </div>
    </ShowHeaderGroup>
  )
}
