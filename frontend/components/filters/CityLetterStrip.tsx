import { cn } from '@/lib/utils'
import { OTHER_LETTER, type CityLetterGroup } from './cityLetters'

/** What a letter's cities have in common, as a heading reads it. */
export function cityLetterHeading(letter: string): string {
  return letter === OTHER_LETTER
    ? 'Cities starting with a number or symbol'
    : `Cities starting with ${letter}`
}

/**
 * The A to Z index: nine cells to a row on a phone, one row from `md` up. A
 * letter with no cities is disabled, so it can be neither tapped nor focused.
 */
export function CityLetterStrip({
  groups,
  selected,
  onSelect,
}: {
  groups: CityLetterGroup[]
  selected: string | null
  onSelect: (letter: string) => void
}) {
  return (
    <div
      role="group"
      aria-label="Cities by first letter"
      className="grid grid-cols-9 rounded-md bg-muted md:auto-cols-fr md:grid-flow-col md:grid-cols-none"
    >
      {groups.map(({ letter, cities }) => {
        const isSelected = letter === selected
        return (
          <button
            key={letter}
            type="button"
            data-letter={letter}
            disabled={cities.length === 0}
            aria-pressed={isSelected}
            aria-label={
              letter === OTHER_LETTER ? cityLetterHeading(letter) : undefined
            }
            onClick={() => onSelect(letter)}
            className={cn(
              'flex h-11 items-center justify-center rounded-md font-data text-sm font-medium transition-colors md:h-7',
              'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
              'disabled:font-normal disabled:text-muted-foreground',
              isSelected
                ? 'bg-primary font-bold text-primary-foreground'
                : 'text-foreground enabled:hover:bg-foreground/10'
            )}
          >
            {letter}
          </button>
        )
      })}
    </div>
  )
}
