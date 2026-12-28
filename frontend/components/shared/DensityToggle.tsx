'use client'

import { cn } from '@/lib/utils'
import { type Density } from '@/lib/hooks/common/useDensity'
import { replayOnHydrate } from '@/lib/hydration/clickReplay'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'

const DENSITY_OPTIONS: { value: Density; label: string }[] = [
  { value: 'compact', label: 'Compact' },
  { value: 'comfortable', label: 'Comfortable' },
  { value: 'expanded', label: 'Expanded' },
]

export interface DensityToggleProps {
  /** Current density value (from parent's useDensity hook) */
  density: Density
  /** Density setter (from parent's useDensity hook) */
  onDensityChange: (value: Density) => void
  /** Additional CSS classes */
  className?: string
  /**
   * Visually present the radios but disable interaction. The persisted
   * selection is preserved so re-enabling restores the previous choice
   * (PSY-556). Use this when the surrounding view doesn't apply density
   * (e.g. a list layout) but the parent still wants the control visible
   * to avoid layout shift on view-mode switch.
   */
  disabled?: boolean
  /**
   * Tooltip text shown on hover/focus when {@link disabled} is true.
   * Ignored when not disabled.
   */
  disabledTooltip?: string
}

/**
 * A toggle control for switching between compact, comfortable, and expanded density modes.
 * The parent component owns the density state via useDensity() and passes it down.
 *
 * Usage:
 *   const { density, setDensity } = useDensity('shows')
 *   <DensityToggle density={density} onDensityChange={setDensity} />
 */
export function DensityToggle({
  density,
  onDensityChange,
  className,
  disabled,
  disabledTooltip,
}: DensityToggleProps) {
  const group = (
    // One replay root covers all three radios: this ships in server HTML and is
    // among the last things on the page to hydrate (PSY-1615).
    <div
      {...replayOnHydrate}
      className={cn(
        'inline-flex items-center rounded-md border border-border/50 bg-muted/30 p-0.5',
        disabled && 'opacity-50',
        className
      )}
      role="radiogroup"
      aria-label="Display density"
      aria-disabled={disabled || undefined}
    >
      {DENSITY_OPTIONS.map(option => (
        <button
          key={option.value}
          type="button"
          role="radio"
          aria-checked={density === option.value}
          disabled={disabled}
          onClick={() => onDensityChange(option.value)}
          data-testid={`density-${option.value}`}
          className={cn(
            // Tighter below 390px, so the toggle still shares a 360px phone's
            // row with a Tags button that shows no selected count.
            'px-2 min-[390px]:px-2.5 py-1 text-xs font-medium rounded-md transition-colors duration-100 disabled:cursor-not-allowed disabled:hover:text-current',
            density === option.value
              ? 'bg-background text-foreground border border-border'
              : 'text-muted-foreground hover:text-foreground'
          )}
        >
          {option.label}
        </button>
      ))}
    </div>
  )

  // Wrap in a span trigger when disabled: Radix Tooltip won't fire pointer
  // events on disabled buttons themselves. A tap on the disabled group does
  // nothing else, so in a browser that focuses a tapped element the tap
  // reveals the reason on touch.
  if (disabled && disabledTooltip) {
    return (
      <TooltipProvider delayDuration={300}>
        <Tooltip>
          <TooltipTrigger asChild revealOnTouch>
            <span tabIndex={0} className="inline-flex">
              {group}
            </span>
          </TooltipTrigger>
          <TooltipContent>{disabledTooltip}</TooltipContent>
        </Tooltip>
      </TooltipProvider>
    )
  }

  return group
}
