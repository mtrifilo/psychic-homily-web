import { cn } from '@/lib/utils'

interface FilterChipProps {
  label: string
  isActive: boolean
  onClick: (e: React.MouseEvent<HTMLButtonElement>) => void
  count?: number
  className?: string
  'data-testid'?: string
}

export function FilterChip({
  label,
  isActive,
  onClick,
  count,
  className,
  'data-testid': testId,
}: FilterChipProps) {
  return (
    <button
      type="button"
      aria-pressed={isActive}
      onClick={onClick}
      data-testid={testId}
      className={cn(
        'px-3 py-1.5 rounded-full text-sm font-medium transition-colors duration-[50ms]',
        isActive
          ? 'bg-primary text-primary-foreground'
          : 'bg-muted hover:bg-muted/80 text-muted-foreground hover:text-foreground',
        className
      )}
    >
      {label}
      {count !== undefined && (
        <span className={`ml-1.5 ${isActive ? 'opacity-80' : 'opacity-70'}`}>
          ({count})
        </span>
      )}
    </button>
  )
}
