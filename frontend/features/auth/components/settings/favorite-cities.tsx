'use client'

import { useId, useMemo, useRef, useState } from 'react'
import { flushSync } from 'react-dom'
import { Loader2, Check, AlertCircle, Search, X } from 'lucide-react'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { BracketLink } from '@/components/shared/BracketLink'
import { formatCount } from '@/components/shared/paginationChrome'
import { useProfile } from '@/features/auth'
import { useShowCities } from '@/features/shows'
import { FilterChip } from '@/components/filters/FilterChip'
import { RemovableFilterChip } from '@/components/filters/RemovableFilterChip'
import {
  sortCitiesByCount,
  toggleCitySelection,
} from '@/components/filters/CityCommandList'
import {
  CityLetterStrip,
  cityLetterHeading,
} from '@/components/filters/CityLetterStrip'
import { groupCitiesByLetter, searchCities } from '@/components/filters/cityLetters'
import { cityKey, cityLabel } from '@/components/filters/cityParamsFormat'
import {
  MAX_POPULAR_CITIES,
  MIN_POPULAR_CITIES,
  MIN_POPULAR_COUNT,
  type CityState,
  type CityWithCount,
} from '@/components/filters/CityFilters'
import { cn } from '@/lib/utils'
import {
  MAX_FAVORITE_CITIES,
  useFavoriteCityPicks,
  type FavoriteCitySaveStatus,
} from './useFavoriteCityPicks'

/** Picked chips shown before "Show all N". */
const PICKED_FOLD = 10
/** Cities a letter or a search opens with, and adds per "Show next". */
const RESULTS_PAGE = 100

const QUIET_BUTTON_CLASS =
  'inline-flex min-h-11 shrink-0 items-center text-xs text-muted-foreground hover:text-link hover:underline underline-offset-2 transition-colors md:min-h-0'

/** 36px tall on phones; the 8px between rows makes it a 44px touch pitch. */
const CITY_CHIP_CLASS = 'max-md:py-2'

function CityChips({
  cities,
  pickedKeys,
  onToggle,
  listRef,
}: {
  cities: CityWithCount[]
  pickedKeys: Set<string>
  onToggle: (city: CityWithCount) => void
  listRef?: React.Ref<HTMLDivElement>
}) {
  return (
    <div ref={listRef} className="flex flex-wrap gap-2">
      {cities.map(city => (
        <FilterChip
          key={cityKey(city)}
          label={cityLabel(city)}
          isActive={pickedKeys.has(cityKey(city))}
          onClick={() => onToggle(city)}
          count={city.count}
          className={CITY_CHIP_CLASS}
        />
      ))}
    </div>
  )
}

function SaveStatus({ status }: { status: FavoriteCitySaveStatus }) {
  return (
    <span role="status" className="text-xs">
      {status === 'saving' && (
        <span className="flex items-center gap-1.5 text-muted-foreground">
          <Loader2 className="h-3 w-3 shrink-0 animate-spin" aria-hidden />
          Saving...
        </span>
      )}
      {status === 'saved' && (
        <span className="flex items-center gap-1.5 text-success-foreground">
          <Check className="h-3 w-3 shrink-0" aria-hidden />
          Saved
        </span>
      )}
      {(status === 'error' || status === 'limit') && (
        // The padding keeps three lines on a phone clear of the rows around it.
        <span className="flex items-center gap-1.5 text-destructive max-md:py-1.5">
          <AlertCircle className="h-3 w-3 shrink-0" aria-hidden />
          {status === 'error'
            ? 'Failed to save. Please try again.'
            : `You can pick up to ${MAX_FAVORITE_CITIES} cities. Remove one to add another.`}
        </span>
      )}
    </span>
  )
}

/**
 * One card per account. The page can outlive a sign-out while hidden, and an
 * unsaved list left in it must not be shown to, or saved for, the next account.
 */
export function FavoriteCitiesSettings() {
  const { data: profileData } = useProfile()
  return <FavoriteCitiesCard key={profileData?.user?.id} />
}

function FavoriteCitiesCard() {
  const { picked, isLoaded, status, change } = useFavoriteCityPicks()
  const { data: citiesData, isLoading: citiesLoading } = useShowCities({
    excludePartyNights: true,
  })

  // A letter or search text, never both: they fill the same results area.
  const [letter, setLetter] = useState<string | null>(null)
  const [query, setQuery] = useState('')
  const [resultLimit, setResultLimit] = useState(RESULTS_PAGE)
  const [showAllPicked, setShowAllPicked] = useState(false)

  const pickedRef = useRef<HTMLDivElement>(null)
  const searchRef = useRef<HTMLInputElement>(null)
  const finderRef = useRef<HTMLDivElement>(null)
  const resultsRef = useRef<HTMLDivElement>(null)
  const resultsHeadingId = useId()

  const cities: CityWithCount[] = useMemo(
    () =>
      citiesData?.cities?.map(c => ({
        city: c.city,
        state: c.state,
        count: c.show_count,
      })) ?? [],
    [citiesData?.cities]
  )
  const letterGroups = useMemo(() => groupCitiesByLetter(cities), [cities])
  const listedKeys = useMemo(() => new Set(cities.map(cityKey)), [cities])
  const popular = useMemo(() => {
    const eligible = sortCitiesByCount(cities).filter(
      c => c.count >= MIN_POPULAR_COUNT
    )
    return eligible.length < MIN_POPULAR_CITIES
      ? []
      : eligible.slice(0, MAX_POPULAR_CITIES)
  }, [cities])

  const searchText = query.trim()
  const isOpen = searchText !== '' || letter !== null
  const results = useMemo(() => {
    if (searchText) return searchCities(cities, searchText)
    return letterGroups.find(group => group.letter === letter)?.cities ?? []
  }, [cities, letterGroups, letter, searchText])
  const resultsHeading = searchText
    ? `Cities matching "${searchText}"`
    : letter !== null
      ? cityLetterHeading(letter)
      : ''
  const shownResults = results.slice(0, resultLimit)

  const pickedKeys = useMemo(() => new Set(picked.map(cityKey)), [picked])
  const shownPicked = showAllPicked ? picked : picked.slice(0, PICKED_FOLD)
  // Known only once the city list is: without it every picked city would look
  // as if it had no shows.
  const hasNoShows = (city: CityState) =>
    citiesData !== undefined && !listedKeys.has(cityKey(city))

  // For a control that is about to leave the page with the focus on it.
  const focusPicked = () => pickedRef.current?.focus({ preventScroll: true })

  const handleToggle = (city: CityState) =>
    change(current => toggleCitySelection(current, city))

  // The picked chips sit above the results and can gain or lose a row, which
  // would put another city under the finger for the next tap.
  const handleResultToggle = (city: CityState) => {
    const top = () => resultsRef.current?.getBoundingClientRect().top ?? 0
    const before = top()
    flushSync(() => handleToggle(city))
    const moved = top() - before
    if (moved !== 0) window.scrollBy({ top: moved, behavior: 'instant' })
  }

  const handleRemove = (city: CityState, index: number) => {
    const removeButtons = pickedRef.current?.querySelectorAll<HTMLElement>(
      '[data-remove-city] button'
    )
    const neighbour = removeButtons?.[index + 1] ?? removeButtons?.[index - 1]
    if (neighbour) neighbour.focus({ preventScroll: true })
    else focusPicked()
    const key = cityKey(city)
    change(current => current.filter(c => cityKey(c) !== key))
  }

  const handleQueryChange = (next: string) => {
    setQuery(next)
    setLetter(null)
    setResultLimit(RESULTS_PAGE)
  }

  const handleLetter = (next: string) => {
    setLetter(next === letter ? null : next)
    setQuery('')
    setResultLimit(RESULTS_PAGE)
  }

  const clearSearch = () => {
    handleQueryChange('')
    searchRef.current?.focus()
  }

  const closeLetter = () => {
    finderRef.current
      ?.querySelector<HTMLElement>(`[data-letter="${letter}"]`)
      ?.focus()
    setLetter(null)
  }

  const showNextResults = () => {
    const firstNew = shownResults.length
    flushSync(() => setResultLimit(limit => limit + RESULTS_PAGE))
    const chip = resultsRef.current?.children[firstNew]
    if (chip instanceof HTMLElement) chip.focus({ preventScroll: true })
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">Favorite cities</CardTitle>
        <CardDescription>
          Cities pinned first in show filters and digests.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {isLoaded && (
          <div
            ref={pickedRef}
            role="group"
            aria-label="Your favorite cities"
            tabIndex={-1}
            className="outline-none"
          >
            {picked.length > 0 && (
              <div className="flex flex-wrap items-center gap-2">
                {shownPicked.map((city, index) => (
                  <span key={cityKey(city)} data-remove-city className="flex max-w-full">
                    <RemovableFilterChip
                      label={cityLabel(city)}
                      removeLabel={`Remove ${cityLabel(city)}`}
                      onRemove={() => handleRemove(city, index)}
                      outlined={hasNoShows(city)}
                      className="min-h-9 gap-0.5 py-0 pr-1 md:min-h-8"
                      // Reaches a 44px touch area from the 24px that is drawn.
                      removeClassName="relative ml-0 shrink-0 max-md:after:absolute max-md:after:-inset-2.5"
                    />
                  </span>
                ))}
                {picked.length > PICKED_FOLD && (
                  <button
                    type="button"
                    aria-expanded={showAllPicked}
                    onClick={() => setShowAllPicked(shown => !shown)}
                    className="min-h-9 px-1 text-sm text-link underline-offset-2 hover:underline md:min-h-8"
                  >
                    {showAllPicked ? 'Show fewer' : `Show all ${picked.length}`}
                  </button>
                )}
              </div>
            )}

            <div
              className={cn(
                'flex items-center gap-x-3 text-muted-foreground',
                picked.length > 0 ? 'min-h-11 md:mt-2 md:min-h-4' : 'flex-wrap'
              )}
            >
              <p className={picked.length > 0 ? 'shrink-0 text-xs' : 'text-sm'}>
                {picked.length === 0
                  ? 'No favorite cities yet. Search or pick a letter to add one.'
                  : `${picked.length} ${picked.length === 1 ? 'city' : 'cities'} selected`}
              </p>
              <SaveStatus status={status} />
              {picked.length > 0 && (
                <button
                  type="button"
                  onClick={() => {
                    focusPicked()
                    change(() => [])
                  }}
                  className={cn('ml-auto', QUIET_BUTTON_CLASS)}
                >
                  Clear all
                </button>
              )}
            </div>

            {shownPicked.some(hasNoShows) && (
              <p className="text-xs text-muted-foreground md:mt-2">
                Outlined cities have no upcoming shows right now. They stay saved
                until you remove them.
              </p>
            )}
          </div>
        )}

        {citiesLoading || !isLoaded ? (
          <div className="flex items-center gap-2 text-sm text-muted-foreground">
            <Loader2 className="h-4 w-4 animate-spin" />
            Loading cities...
          </div>
        ) : cities.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            No cities with upcoming shows found.
          </p>
        ) : (
          <>
            {/* The results change without the focus moving to them. Kept
                above the finder: after it, it would add space to the closed card. */}
            <p role="status" className="sr-only">
              {!isOpen
                ? ''
                : results.length === 0
                  ? 'No cities found.'
                  : `${resultsHeading}: ${formatCount(results.length)}`}
            </p>

            <div ref={finderRef} className="space-y-3">
              <div className="flex h-11 items-center gap-2 rounded-md border border-input bg-muted px-3 focus-within:border-ring md:h-9 md:max-w-80">
                <Search className="size-4 shrink-0" aria-hidden />
                <input
                  ref={searchRef}
                  type="search"
                  value={query}
                  onChange={e => handleQueryChange(e.target.value)}
                  placeholder="Search cities..."
                  aria-label="Search cities"
                  className="h-full w-full min-w-0 bg-transparent text-sm outline-none placeholder:text-muted-foreground pointer-coarse:text-base [&::-webkit-search-cancel-button]:hidden"
                />
                {query !== '' && (
                  <button
                    type="button"
                    onClick={clearSearch}
                    aria-label="Clear search text"
                    className="-mr-3 inline-flex h-full w-11 shrink-0 items-center justify-center text-muted-foreground transition-colors hover:text-foreground md:w-9"
                  >
                    <X className="size-3.5" aria-hidden />
                  </button>
                )}
              </div>

              <CityLetterStrip
                groups={letterGroups}
                selected={letter}
                onSelect={handleLetter}
              />

              {picked.length === 0 && !isOpen && popular.length > 0 && (
                <div role="group" aria-label="Popular cities" className="space-y-2">
                  <p className="text-xs text-muted-foreground">Popular</p>
                  <CityChips
                    cities={popular}
                    pickedKeys={pickedKeys}
                    onToggle={city => {
                      focusPicked()
                      handleToggle(city)
                    }}
                  />
                </div>
              )}
            </div>

            {isOpen && (
              <section
                aria-labelledby={resultsHeadingId}
                className="space-y-1 border-t border-border pt-4 md:space-y-2.5"
              >
                <div className="flex min-h-11 items-center gap-2 md:min-h-5">
                  <h2
                    id={resultsHeadingId}
                    className="min-w-0 text-sm font-semibold wrap-anywhere"
                  >
                    {resultsHeading}
                  </h2>
                  <span className="font-data text-xs text-muted-foreground tabular-nums">
                    {formatCount(results.length)}
                  </span>
                  <button
                    type="button"
                    onClick={searchText ? clearSearch : closeLetter}
                    className={cn('ml-auto', QUIET_BUTTON_CLASS)}
                  >
                    {searchText ? 'Clear search' : 'Close'}
                  </button>
                </div>

                {results.length === 0 ? (
                  <div className="space-y-1 pt-4 pb-1 text-center text-muted-foreground">
                    <p className="text-sm">No cities found.</p>
                    <p className="text-xs">
                      Only cities with upcoming shows can be added.
                    </p>
                  </div>
                ) : (
                  <CityChips
                    listRef={resultsRef}
                    cities={shownResults}
                    pickedKeys={pickedKeys}
                    onToggle={handleResultToggle}
                  />
                )}

                {results.length > shownResults.length && (
                  <div className="space-y-1 pt-2">
                    <p className="font-data text-xs text-muted-foreground">
                      Showing {formatCount(shownResults.length)} of{' '}
                      {formatCount(results.length)}
                    </p>
                    <BracketLink
                      label={`Show next ${Math.min(RESULTS_PAGE, results.length - shownResults.length)} →`}
                      onClick={showNextResults}
                      className="max-md:min-h-11 max-md:items-center"
                    />
                  </div>
                )}
              </section>
            )}
          </>
        )}
      </CardContent>
    </Card>
  )
}
