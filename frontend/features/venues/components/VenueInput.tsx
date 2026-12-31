'use client'

import { useEffect, useRef, useState } from 'react'
import { type AnyFieldApi } from '@tanstack/react-form'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useDismissTimer } from '@/lib/hooks/common'
import { useVenueSearch } from '../hooks/useVenueSearch'
import { getVenueLocation } from '../types'
import type { Venue } from '../types'
import { FieldInfo } from '@/components/forms/FormField'

// Grace period between blur and resolving the field, so a mousedown on a
// dropdown option is not raced by the close.
const BLUR_CONFIRM_DELAY_MS = 150

interface VenueInputProps {
  field: AnyFieldApi
  onVenueSelect?: (venue: Venue | null) => void
  onVenueNameChange?: (name: string) => void
  /** The stored venue the form holds now, if any. */
  selectedVenueId?: number
}

/**
 * Venue input with autocomplete dropdown
 * Searches existing venues as user types
 * Can auto-fill city/state when a known venue is selected
 */
export function VenueInput({
  field,
  onVenueSelect,
  onVenueNameChange,
  selectedVenueId,
}: VenueInputProps) {
  const [isOpen, setIsOpen] = useState(false)
  const [searchValue, setSearchValue] = useState('')
  const justSelectedRef = useRef(false)
  // Outlives the selection, which the form drops at the first typed character.
  const lastVenueIdRef = useRef(selectedVenueId)
  useEffect(() => {
    if (selectedVenueId) lastVenueIdRef.current = selectedVenueId
  }, [selectedVenueId])

  const { data: searchResults } = useVenueSearch({
    query: searchValue,
  })

  const filteredVenues = searchResults?.venues || []

  // Handle venue selection from dropdown
  const handleVenueSelect = (venue: Venue) => {
    justSelectedRef.current = true
    field.handleChange(venue.name)
    onVenueSelect?.(venue)
    setIsOpen(false)
    setSearchValue('')
  }

  // Handle confirming current input value (new venue)
  const handleConfirm = () => {
    // Nothing typed since the field was seeded or a venue was picked, so there
    // is no new name to resolve and the standing selection is still correct.
    //
    // Returning early is load-bearing, not an optimization. `useVenueSearch`
    // runs `enabled: debouncedQuery.length > 0` (see `createSearchHook` in
    // lib/hooks/factories.ts), so `filteredVenues` is empty here and the
    // exact-match lookup below cannot succeed for a name the user never
    // changed. Falling through calls `onVenueSelect(null)` on a bare
    // focus-then-blur, dropping the venue's id and its IANA zone from a form
    // the user only looked at.
    //
    // This closes the zero-typing case only. A retype whose search has not
    // resolved before the blur timer fires still finds no match and clears the
    // selection.
    if (!searchValue.trim()) {
      setIsOpen(false)
      setSearchValue('')
      return
    }

    const value = field.state.value?.trim()
    if (value) {
      // Check for exact match and use proper casing
      const sameName = filteredVenues.filter(
        venue => venue.name.toLowerCase() === value.toLowerCase()
      )
      // Venues in different cities can share a name. The one the form held
      // comes first: taking another would move the show to its city and zone.
      const exactMatch =
        sameName.find(venue => venue.id === lastVenueIdRef.current) ?? sameName[0]
      if (exactMatch) {
        field.handleChange(exactMatch.name)
        onVenueSelect?.(exactMatch)
      } else {
        // New venue - no auto-fill
        onVenueSelect?.(null)
      }
    }
    setIsOpen(false)
    setSearchValue('')
  }

  const handleInputChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const value = e.target.value
    field.handleChange(value)
    setSearchValue(value)
    setIsOpen(value.length > 0)
    // Typing after a pick is a new name, which leaving the box must settle.
    justSelectedRef.current = false
    // Clear venue selection when typing
    onVenueSelect?.(null)
    // Notify parent of venue name change
    onVenueNameChange?.(value)
  }

  // Delay closing so a click on a dropdown item registers first.
  // Timer must not outlive unmount, see useDismissTimer (PSY-1664).
  // `cancelBlur` runs on focus: a timer from the last visit would otherwise
  // close the suggestions on somebody who came back and is typing.
  const { schedule: handleBlur, cancel: cancelBlur } = useDismissTimer(() => {
    // Skip handleConfirm if a venue was just selected from dropdown —
    // otherwise handleConfirm may call onVenueSelect(null) and wipe city/state
    if (justSelectedRef.current) {
      justSelectedRef.current = false
      setIsOpen(false)
      setSearchValue('')
    } else if (field.state.value?.trim()) {
      handleConfirm()
    } else {
      setIsOpen(false)
      setSearchValue('')
    }
    field.handleBlur()
  }, BLUR_CONFIRM_DELAY_MS)

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'Enter') {
      e.preventDefault()
      handleConfirm()
    }
    if (e.key === 'Escape') {
      setIsOpen(false)
    }
  }

  const showDropdown = isOpen
  const listboxId = `${field.name}-venue-listbox`

  const showAddNew =
    searchValue &&
    !filteredVenues.some(
      venue => venue.name.toLowerCase() === searchValue.toLowerCase()
    )

  return (
    <div className="space-y-2">
      <Label htmlFor={field.name}>Venue</Label>
      <div className="relative">
        <Input
          type="text"
          id={field.name}
          name={field.name}
          value={field.state.value}
          onFocus={cancelBlur}
          onBlur={handleBlur}
          onChange={handleInputChange}
          onKeyDown={handleKeyDown}
          placeholder="Enter venue name"
          autoComplete="off"
          role="combobox"
          aria-autocomplete="list"
          aria-expanded={showDropdown && filteredVenues.length > 0}
          aria-controls={listboxId}
          aria-invalid={field.state.meta.errors.length > 0}
        />

        {/* Autocomplete dropdown */}
        {isOpen && (
          <div
            id={listboxId}
            role="listbox"
            className="absolute top-full left-0 w-full z-50 mt-1 rounded-md border bg-popover text-popover-foreground shadow-md"
          >
            <div className="max-h-[300px] overflow-y-auto">
              {/* Existing venues section */}
              {filteredVenues.length > 0 && (
                <div className="p-1">
                  <div className="px-2 py-1.5 text-xs font-medium text-muted-foreground">
                    Existing Venues
                  </div>
                  {filteredVenues.map(venue => (
                    <button
                      type="button"
                      role="option"
                      key={venue.id}
                      data-testid="search-result-venue"
                      className="relative flex w-full select-none items-center rounded-sm px-2 py-1.5 text-sm outline-none hover:bg-accent hover:text-accent-foreground"
                      onMouseDown={e => {
                        e.preventDefault()
                        handleVenueSelect(venue)
                      }}
                    >
                      <div className="flex w-full items-center justify-between gap-2">
                        <span className="truncate">{venue.name}</span>
                        <span className="flex-shrink-0 text-xs tracking-wider text-muted-foreground">
                          {getVenueLocation(venue)}
                        </span>
                      </div>
                    </button>
                  ))}
                </div>
              )}

              {/* Add new venue option */}
              {showAddNew && (
                <div className="p-1 border-t border-border">
                  <div className="px-2 py-1.5 text-xs font-medium text-muted-foreground">
                    Add New Venue
                  </div>
                  <button
                    type="button"
                    className="relative flex w-full select-none items-center rounded-sm px-2 py-1.5 text-sm outline-none hover:bg-accent hover:text-accent-foreground"
                    onMouseDown={e => {
                      e.preventDefault()
                      handleConfirm()
                    }}
                  >
                    <span className="truncate">
                      &quot;{field.state.value}&quot;
                    </span>
                  </button>
                </div>
              )}
            </div>
          </div>
        )}
      </div>
      <FieldInfo field={field} />
    </div>
  )
}
