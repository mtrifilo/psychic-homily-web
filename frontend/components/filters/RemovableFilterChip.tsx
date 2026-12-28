import { X } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'

interface RemovableFilterChipProps {
  /** What the chip names. Also names its remove control, unless `removeLabel` does. */
  label: string
  onRemove: () => void
  /** Accessible name of the remove control, where the chip is not a filter. */
  removeLabel?: string
  /** An unfilled chip, for an entry that is kept but matches nothing now. */
  outlined?: boolean
  className?: string
  /** Extra classes for the remove control, such as a larger touch area. */
  removeClassName?: string
  'data-testid'?: string
  /** Test id for the remove control; defaults to the chip's own plus `-remove`. */
  removeTestId?: string
}

/**
 * One engaged filter, with the control that drops it.
 *
 * Distinct from `FilterChip`, which is a TOGGLE with an optional count and no
 * remove affordance. This is the "active filter" register: it renders only
 * while the filter is on, and its only action is to turn it off.
 *
 * Shared so the surfaces that show an engaged filter cannot drift apart
 * visually. `type="button"` because a chip lives wherever the filters do,
 * which one day is inside a form, and a bare button submits it.
 */
export function RemovableFilterChip({
  label,
  onRemove,
  removeLabel = `Remove ${label} filter`,
  outlined = false,
  className,
  removeClassName,
  'data-testid': testId,
  removeTestId,
}: RemovableFilterChipProps) {
  return (
    <Badge
      variant={outlined ? 'outline' : 'secondary'}
      className={cn(
        'flex items-center gap-1 px-2.5 py-1 text-xs font-medium cursor-default',
        outlined && 'border-separator text-muted-foreground',
        className
      )}
      data-testid={testId}
    >
      {label}
      <button
        type="button"
        onClick={onRemove}
        className={cn(
          'ml-0.5 inline-flex size-6 items-center justify-center rounded-full transition-colors hover:bg-foreground/10',
          removeClassName
        )}
        aria-label={removeLabel}
        data-testid={removeTestId ?? (testId ? `${testId}-remove` : undefined)}
      >
        <X className="h-3 w-3" />
      </button>
    </Badge>
  )
}
