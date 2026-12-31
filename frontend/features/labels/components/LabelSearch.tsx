'use client'

import { useState, useRef, useEffect } from 'react'
import { useRouter } from 'next/navigation'
import { useQueryClient } from '@tanstack/react-query'
import { Search } from 'lucide-react'
import { Input } from '@/components/ui/input'
import { useLabelSearch } from '../hooks/useLabelSearch'
import { labelQueryKeys } from '../api'
import { formatLabelLocation, type LabelSearchResponse } from '../types'

/**
 * Label search with autocomplete dropdown.
 * Navigates to the label detail page on selection.
 */
export function LabelSearch() {
  const router = useRouter()
  const [query, setQuery] = useState('')
  const [isOpen, setIsOpen] = useState(false)
  const [activeIndex, setActiveIndex] = useState(-1)
  const inputRef = useRef<HTMLInputElement>(null)
  const blurTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)

  useEffect(() => () => clearTimeout(blurTimer.current), [])

  const term = query.trim()
  const { data: searchResults } = useLabelSearch({ query: term })
  const labels = searchResults?.labels ?? []
  // The search is debounced, so `searchResults` can still answer the text
  // before the last keystroke. Only an answer for this exact term may say that
  // nothing matches it.
  const noMatch =
    useQueryClient().getQueryData<LabelSearchResponse>(labelQueryKeys.search(term))
      ?.labels.length === 0

  const handleSelect = (slug: string) => {
    setQuery('')
    setIsOpen(false)
    setActiveIndex(-1)
    router.push(`/labels/${slug}`)
  }

  const handleChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const value = e.target.value
    setQuery(value)
    setIsOpen(value.trim().length > 0)
    setActiveIndex(-1)
  }

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (!isOpen || labels.length === 0) {
      if (e.key === 'Escape') {
        setIsOpen(false)
        inputRef.current?.blur()
      }
      return
    }

    switch (e.key) {
      case 'ArrowDown':
        e.preventDefault()
        setActiveIndex(prev => (prev < labels.length - 1 ? prev + 1 : 0))
        break
      case 'ArrowUp':
        e.preventDefault()
        setActiveIndex(prev => (prev > 0 ? prev - 1 : labels.length - 1))
        break
      case 'Enter':
        e.preventDefault()
        if (activeIndex >= 0 && activeIndex < labels.length) {
          handleSelect(labels[activeIndex].slug)
        }
        break
      case 'Escape':
        setIsOpen(false)
        setActiveIndex(-1)
        inputRef.current?.blur()
        break
    }
  }

  const handleBlur = () => {
    // Delay to allow click on dropdown items.
    //
    // Tracked and cleared on unmount: an untracked timer here still fires
    // ~150ms after the component is gone, and its `setState` then runs against
    // a React DOM that no longer has a document. In the browser that is a
    // no-op warning; under vitest it lands after the jsdom environment has been
    // torn down and throws `ReferenceError: window is not defined` from
    // `resolveUpdatePriority`, which vitest reports as an unhandled error and
    // fails the whole run — every test having passed. It is a race against
    // teardown, so it stays invisible on a fast machine and surfaces on a
    // loaded CI runner.
    clearTimeout(blurTimer.current)
    blurTimer.current = setTimeout(() => {
      setIsOpen(false)
      setActiveIndex(-1)
    }, 150)
  }

  return (
    <div className="relative w-full sm:w-auto sm:max-w-sm sm:flex-1">
      <div className="relative">
        <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground pointer-events-none" />
        <Input
          ref={inputRef}
          type="text"
          value={query}
          onChange={handleChange}
          onKeyDown={handleKeyDown}
          onBlur={handleBlur}
          onFocus={() => clearTimeout(blurTimer.current)}
          aria-label="Search labels"
          placeholder="Search labels..."
          autoComplete="off"
          className="pl-9 max-sm:h-10"
        />
      </div>

      {isOpen && labels.length === 0 && noMatch && (
        <p
          role="status"
          className="absolute top-full left-0 z-50 mt-1 w-full rounded-md border bg-popover px-3 py-2.5 text-sm wrap-anywhere text-muted-foreground shadow-md"
        >
          No label matches &quot;{term}&quot;.
        </p>
      )}

      {isOpen && labels.length > 0 && (
        <div className="absolute top-full left-0 w-full z-50 mt-1 rounded-md border bg-popover text-popover-foreground shadow-md">
          <div className="max-h-[300px] overflow-y-auto p-1">
            {labels.map((label, i) => {
              const location = formatLabelLocation(label)
              return (
                <button
                  type="button"
                  key={label.id}
                  className={`relative flex w-full select-none items-center rounded-sm px-2 py-1.5 text-sm outline-none ${
                    i === activeIndex
                      ? 'bg-accent text-accent-foreground'
                      : 'hover:bg-accent hover:text-accent-foreground'
                  }`}
                  onMouseDown={e => {
                    e.preventDefault()
                    handleSelect(label.slug)
                  }}
                  onMouseEnter={() => setActiveIndex(i)}
                >
                  <div className="flex w-full items-center justify-between gap-2">
                    <span className="truncate">{label.name}</span>
                    {location && (
                      <span className="flex-shrink-0 text-xs text-muted-foreground">
                        {location}
                      </span>
                    )}
                  </div>
                </button>
              )
            })}
          </div>
        </div>
      )}
    </div>
  )
}
