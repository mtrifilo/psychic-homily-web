'use client'

import { useRef, type RefObject } from 'react'
import { Search, X } from 'lucide-react'
import { cn } from '@/lib/utils'

interface SearchFieldProps {
  value: string
  onChange: (value: string) => void
  /** The placeholder, and the field's accessible name. */
  label: string
  /** The input, for a caller that has to focus it. */
  inputRef?: RefObject<HTMLInputElement | null>
  /** Carries the field's width and height. */
  className?: string
  inputClassName?: string
  iconClassName?: string
}

/**
 * A text field that narrows a list as you type, with a clear button once there
 * is text. Clearing keeps the focus in the field.
 */
export function SearchField({
  value,
  onChange,
  label,
  inputRef,
  className,
  inputClassName,
  iconClassName,
}: SearchFieldProps) {
  const ownRef = useRef<HTMLInputElement>(null)
  const fieldRef = inputRef ?? ownRef

  return (
    <div
      className={cn(
        'flex h-11 items-center gap-2 rounded-md border border-border/50 bg-muted pl-3 focus-within:border-ring',
        className
      )}
    >
      <Search className={cn('size-4 shrink-0', iconClassName)} aria-hidden />
      {/* 16px under a coarse pointer: iOS Safari zooms the page into a focused
          field whose text is smaller. */}
      <input
        ref={fieldRef}
        type="text"
        enterKeyHint="search"
        autoComplete="off"
        autoCorrect="off"
        spellCheck={false}
        value={value}
        onChange={event => onChange(event.target.value)}
        placeholder={label}
        aria-label={label}
        className={cn(
          'h-full min-w-0 flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground pointer-coarse:text-base',
          inputClassName
        )}
      />
      {value && (
        <button
          type="button"
          aria-label="Clear search"
          onClick={() => {
            onChange('')
            fieldRef.current?.focus()
          }}
          className="flex h-full w-11 shrink-0 items-center justify-center rounded-md text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
        >
          <X className="size-3.5" aria-hidden />
        </button>
      )}
    </div>
  )
}
