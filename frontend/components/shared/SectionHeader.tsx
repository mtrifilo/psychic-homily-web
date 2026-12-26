'use client'

import { cn } from '@/lib/utils'

export interface SectionHeaderProps {
  /** Section title, rendered as written (sentence case). */
  title: string
  /** Optional inline action node, rendered to the right of the title. Typically a <BracketLink>. */
  action?: React.ReactNode
  /**
   * How many rows the whole section holds, printed small beside the title in
   * the data face. The count of the set, not of the rows on screen.
   */
  count?: number
  /** Heading level for the rendered element. Defaults to 'h3'. */
  as?: 'h2' | 'h3' | 'h4'
  /** Visual size: 'sm' for sidebar (12px), 'md' for main column (14px). Defaults to 'sm'. */
  size?: 'sm' | 'md'
  /**
   * Title treatment. 'muted' (default) is the dense muted style used across
   * entity pages; 'title' is the foreground style the profile redesign boards
   * use for main-column sections.
   */
  variant?: 'muted' | 'title'
  /** Render a thin underline divider beneath the header. Defaults to true. */
  underline?: boolean
  /**
   * Extra props forwarded to the heading element itself, for callers that need
   * to address it directly rather than the wrapper — chiefly moving focus to it
   * after a client-side list update, where `usePaginationFocusTarget()`'s
   * `targetProps` (a ref plus `tabIndex: -1`) spreads straight in.
   *
   * Deliberately narrow: this is not a general escape hatch for restyling the
   * heading, which is what `size`/`variant`/`className` are for.
   */
  headingProps?: Pick<
    React.ComponentPropsWithRef<'h2'>,
    'ref' | 'tabIndex' | 'id'
  >
  /** Additional CSS classes on the wrapping div. */
  className?: string
}

/**
 * Tight section header for density-first surfaces. One-line bar with a title and an
 * optional inline action (commonly a <BracketLink> like [Toggle] or [Add tag]).
 *
 * State (collapsed / expanded) is owned by the parent — this primitive is presentational
 * only. The parent decides whether to render the section body based on its own state.
 *
 * Usage:
 *   <SectionHeader title="Statistics" />
 *
 *   <SectionHeader
 *     title="Past shows"
 *     action={<BracketLink label={collapsed ? 'Show' : 'Hide'} onClick={() => setCollapsed(c => !c)} />}
 *   />
 *
 *   <SectionHeader title="Tags" action={<BracketLink label="Add tag" onClick={openTagForm} />} />
 */
export function SectionHeader({
  title,
  action,
  count,
  as: Tag = 'h3',
  size = 'sm',
  underline = true,
  variant = 'muted',
  headingProps,
  className,
}: SectionHeaderProps) {
  return (
    <div
      className={cn(
        'flex items-baseline justify-between gap-2',
        underline && 'border-b border-border/50 pb-1 mb-2',
        className
      )}
    >
      <Tag
        {...headingProps}
        className={cn(
          'font-semibold',
          // Inert unless a caller made the heading focusable, and then it is
          // the only signal a sighted keyboard user gets that focus moved here
          // after a list updated under them.
          'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
          variant === 'muted' && 'text-muted-foreground',
          variant === 'muted' && size === 'sm' && 'text-xs',
          variant === 'muted' && size === 'md' && 'text-sm',
          variant === 'title' && 'text-foreground',
          variant === 'title' && size === 'sm' && 'text-sm',
          variant === 'title' && size === 'md' && 'text-base'
        )}
      >
        {title}
        {/* The space keeps the heading's accessible name "Roster 1,273", not
            one run-together word. */}
        {count !== undefined && (
          <>
            {' '}
            <span className="ml-1 font-data text-xs font-normal tabular-nums text-muted-foreground">
              {count.toLocaleString('en-US')}
            </span>
          </>
        )}
      </Tag>
      {action && <div className="shrink-0 text-xs">{action}</div>}
    </div>
  )
}
