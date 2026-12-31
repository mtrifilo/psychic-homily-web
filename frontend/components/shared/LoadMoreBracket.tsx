'use client'

import { cn } from '@/lib/utils'
import { BracketLink } from './BracketLink'

interface LoadMoreBracketProps {
  label: string
  onPress: () => void
  isLoading: boolean
  className?: string
}

/**
 * The bracket control that brings more rows. While they load it is dimmed and
 * a press does nothing, but it is never `disabled`: that would drop a keyboard
 * user's focus, which has to outlast the wait and a failure.
 */
export function LoadMoreBracket({ label, onPress, isLoading, className }: LoadMoreBracketProps) {
  return (
    <BracketLink
      label={label}
      onClick={() => {
        if (!isLoading) onPress()
      }}
      aria-disabled={isLoading || undefined}
      className={cn(isLoading && 'opacity-50', className)}
    />
  )
}
