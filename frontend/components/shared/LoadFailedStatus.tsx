import { cn } from '@/lib/utils'

interface LoadFailedStatusProps {
  failed: boolean
  className?: string
}

/**
 * The line under a control that brings more rows, when its read failed. The
 * visible line is also what a screen reader announces, once.
 *
 * Render it from the start, not on the failure: a live region that arrives
 * with its message is not announced everywhere.
 */
export function LoadFailedStatus({ failed, className }: LoadFailedStatusProps) {
  return (
    <p role="status" className={cn('text-xs text-muted-foreground', className)}>
      {failed ? "Couldn't load. Try again." : null}
    </p>
  )
}
