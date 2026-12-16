'use client'

import { useMemo, useRef, useState } from 'react'
import { ChevronDown } from 'lucide-react'
import { CommandPopoverContent } from '@/components/ui/command'
import { Popover, PopoverTrigger } from '@/components/ui/popover'
import {
  CityCommandList,
  citiesWithSelected,
  sortCitiesByCount,
} from '@/components/filters/CityCommandList'
import type { CityState, CityWithCount } from '@/components/filters/CityFilters'
import { citiesEqual, cityLabel } from '@/components/filters/cityParams'

/**
 * The venues section's own city control: ONE city, because the map is one
 * metro. Choosing a city replaces the current one and closes the picker;
 * there is no "All Cities". It lists the cities with shows, in the Shows
 * section's order, with the current city always present even after it has
 * dropped out of the counts. It changes only this section.
 */
export function VenuesCityControl({
  cities,
  current,
  onPick,
}: {
  cities: CityWithCount[]
  current: CityState
  onPick: (city: CityState) => void
}) {
  const [open, setOpen] = useState(false)
  const panelRef = useRef<HTMLDivElement>(null)
  const selected = useMemo(() => [current], [current])
  const pickerCities = useMemo(
    () => citiesWithSelected(sortCitiesByCount(cities), selected),
    [cities, selected],
  )
  const label = cityLabel(current)

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          type="button"
          aria-label={`Change city, now ${label}`}
          data-testid="nearby-venues-city-control"
          className="flex h-9 max-w-[55vw] shrink-0 items-center gap-1.5 rounded-md border border-border bg-background px-3 text-sm text-foreground transition-colors hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <span className="truncate">{label}</span>
          <ChevronDown aria-hidden className="h-4 w-4 shrink-0 opacity-60" />
        </button>
      </PopoverTrigger>
      <CommandPopoverContent
        className="w-[240px] p-0 focus-visible:outline-none"
        align="end"
        side="bottom"
        // Focus lands on the panel, not the search field, so a phone's soft
        // keyboard does not rise over the list on open.
        ref={panelRef}
        tabIndex={-1}
        onOpenAutoFocus={(event) => {
          event.preventDefault()
          panelRef.current?.focus()
        }}
      >
        <CityCommandList
          cities={pickerCities}
          selectedCities={selected}
          onToggle={(city) => {
            setOpen(false)
            const next = { city: city.city, state: city.state }
            if (!citiesEqual([next], selected)) onPick(next)
          }}
        />
      </CommandPopoverContent>
    </Popover>
  )
}
