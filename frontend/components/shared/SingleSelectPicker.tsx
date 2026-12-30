'use client'

import {
  Fragment,
  useCallback,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type ReactElement,
  type RefObject,
} from 'react'
import { Check, ChevronDown, Search, X } from 'lucide-react'

import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandPopoverContent,
  CommandSeparator,
} from '@/components/ui/command'
import { Popover, PopoverTrigger } from '@/components/ui/popover'
import { selectTriggerClassName } from '@/components/ui/select'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetTitle,
} from '@/components/ui/sheet'
import { formatCount } from '@/components/shared/paginationChrome'
import {
  KEYBOARD_INSET_VAR,
  KEYBOARD_VISIBLE_HEIGHT_VAR,
  usePinAboveSoftKeyboard,
} from '@/lib/hooks/common/usePinAboveSoftKeyboard'
import {
  isSoftKeyboardViewport,
  useSoftKeyboardViewport,
} from '@/lib/hooks/common/useSoftKeyboardViewport'
import { replayOnHydrate } from '@/lib/hydration/clickReplay'
import { cn } from '@/lib/utils'

/** Lists longer than this get a search field. */
const SEARCH_THRESHOLD = 12
const hasSearchField = (options: PickerOption[]) =>
  options.length > SEARCH_THRESHOLD

/** Share of the screen the sheet may occupy. */
const SHEET_MAX_HEIGHT = '66dvh'

/**
 * Raises a picker trigger to a 44px touch target. The condition is
 * `SOFT_KEYBOARD_VIEWPORT_QUERY` written as CSS, so a trigger is tall exactly
 * where it opens the sheet, and the server renders the right height. Controls
 * in one row with a trigger take it too, so the row lines up.
 */
export const pickerTouchTarget = 'max-md:min-h-11 pointer-coarse:min-h-11'

export interface PickerOption {
  /** Unique among the options. */
  value: string
  label: string
  /** Shown muted at the row's end, and not searched. */
  detail?: string
}

export interface SingleSelectPickerProps {
  /** Listed in the order given. */
  options: PickerOption[]
  /** The current choice; null is the "no choice" row. */
  value: string | null
  /** Called only when the choice differs from `value`. */
  onChange: (value: string | null) => void
  /** Names the row that stands for null, always first in the unsearched list. */
  noChoiceLabel: string
  /** What is being chosen: the sheet's heading and the list's name. */
  title: string
  /** What the options are, for the search field and its results. */
  noun: { singular: string; plural: string }
  /**
   * Refuses to open. The trigger is marked `aria-disabled` rather than
   * `disabled`, so it can still take focus back when the choice just made is
   * what disabled it.
   */
  disabled?: boolean
  align?: 'start' | 'end'
  /** Carries the popover's width. */
  popoverClassName?: string
  /**
   * The trigger: {@link PickerFieldTrigger}, or any one `button`. Its
   * accessible name has to include the current choice.
   */
  children: ReactElement
}

type ListProps = Pick<
  SingleSelectPickerProps,
  'options' | 'value' | 'noChoiceLabel' | 'title' | 'noun'
> & { onPick: (value: string | null) => void }

/** An option, or the "no choice" row, whose value is null. */
type PickerRow = Omit<PickerOption, 'value'> & { value: string | null }

function foldForSearch(text: string): string {
  return text.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase()
}

/**
 * One search for both layouts, so a query finds the same rows in the same order
 * on a phone and on a desktop. The "no choice" row leaves the list while a
 * query is typed: it is never what was searched for, and as the first row it
 * would be what Enter picks.
 */
function useOptionSearch(
  options: PickerOption[],
  noChoiceLabel: string,
  noun: SingleSelectPickerProps['noun']
) {
  const [query, setQuery] = useState('')
  const needle = foldForSearch(query.trim())
  const rows = useMemo<PickerRow[]>(
    () =>
      needle
        ? options.filter(o => foldForSearch(o.label).includes(needle))
        : [{ value: null, label: noChoiceLabel }, ...options],
    [options, noChoiceLabel, needle]
  )
  const emptyText = `No ${noun.plural} found.`
  const status = !needle
    ? ''
    : rows.length === 0
      ? emptyText
      : `${formatCount(rows.length)} ${rows.length === 1 ? noun.singular : noun.plural}`

  return {
    query,
    setQuery,
    rows,
    hasSearch: hasSearchField(options),
    placeholder: `Search ${noun.plural}...`,
    emptyText,
    /** Typing changes the list without moving focus, so it is announced. */
    status,
  }
}

function RowContent({
  row: { label, detail },
  isCurrent,
}: {
  row: PickerRow
  isCurrent: boolean
}) {
  return (
    <>
      <Check
        className={cn(
          'size-4 shrink-0 text-primary',
          isCurrent ? 'opacity-100' : 'opacity-0'
        )}
        aria-hidden
      />
      <span className={cn('min-w-0 flex-1 truncate', isCurrent && 'font-medium')}>
        {label}
      </span>
      {detail && (
        <>
          {/* Separates the two in the row's accessible name. */}{' '}
          <span
            className={cn(
              'shrink-0 text-xs text-muted-foreground',
              // The body face draws a gap before punctuation under tabular
              // figures, so "1,204" keeps proportional ones.
              !/[.,:;]/.test(detail) && 'tabular-nums'
            )}
          >
            {detail}
          </span>
        </>
      )}
    </>
  )
}

const NO_CHOICE_ITEM = 'none'
/** Prefixed so that no option's value can equal {@link NO_CHOICE_ITEM}. */
const itemValue = (value: string | null) =>
  value === null ? NO_CHOICE_ITEM : `option:${value}`

function PickerCommandList({
  options,
  value,
  noChoiceLabel,
  title,
  noun,
  onPick,
  listRef,
}: ListProps & { listRef: RefObject<HTMLDivElement | null> }) {
  const search = useOptionSearch(options, noChoiceLabel, noun)
  // Scrolled into view on mount by the command primitive.
  const [highlighted, setHighlighted] = useState(itemValue(value))
  const searchErasedRef = useRef(false)

  const changeQuery = (next: string) => {
    // A leading space searches for nothing, yet would move the highlight.
    const query = next.trimStart()
    searchErasedRef.current = query === '' && search.query !== ''
    search.setQuery(query)
  }

  // The primitive highlights the first row after every change of the query.
  // Once the query is erased that row is the "no choice" one, and Enter would
  // clear the choice, so the highlight goes back to the current choice. That
  // has to be a second commit: the primitive takes `value` over its own store
  // only when the prop changes, so the first row must be accepted first.
  useLayoutEffect(() => {
    if (!searchErasedRef.current || highlighted !== NO_CHOICE_ITEM) return
    searchErasedRef.current = false
    setHighlighted(itemValue(value))
    requestAnimationFrame(() =>
      listRef.current
        ?.querySelector('[aria-current="true"]')
        ?.scrollIntoView({ block: 'nearest' })
    )
  }, [highlighted, value, listRef])

  return (
    <Command
      label={search.placeholder}
      shouldFilter={false}
      value={highlighted}
      onValueChange={setHighlighted}
      onKeyDown={event => {
        // Space picks, as in a select, where there is no field to type it into.
        if (search.hasSearch || event.key !== ' ') return
        event.preventDefault()
        listRef.current
          ?.querySelector<HTMLElement>('[role="option"][aria-selected="true"]')
          ?.click()
      }}
    >
      {search.hasSearch && (
        <CommandInput
          value={search.query}
          onValueChange={changeQuery}
          placeholder={search.placeholder}
        />
      )}
      <p role="status" className="sr-only">
        {search.status}
      </p>
      <CommandList ref={listRef} label={title} className="outline-none">
        <CommandEmpty>{search.emptyText}</CommandEmpty>
        {search.rows.length > 0 && (
          <CommandGroup>
            {search.rows.map(row => {
              const isCurrent = row.value === value
              return (
                <Fragment key={itemValue(row.value)}>
                  <CommandItem
                    value={itemValue(row.value)}
                    onSelect={() => onPick(row.value)}
                    // `aria-selected` follows the highlight, not the choice.
                    aria-current={isCurrent ? 'true' : undefined}
                  >
                    <RowContent row={row} isCurrent={isCurrent} />
                  </CommandItem>
                  {row.value === null && (
                    <CommandSeparator className="mx-0 my-1" />
                  )}
                </Fragment>
              )
            })}
          </CommandGroup>
        )}
      </CommandList>
    </Command>
  )
}

function PickerSheetBody({
  options,
  value,
  noChoiceLabel,
  title,
  noun,
  onPick,
}: ListProps) {
  const search = useOptionSearch(options, noChoiceLabel, noun)
  const listRef = useRef<HTMLDivElement | null>(null)
  const inputRef = useRef<HTMLInputElement | null>(null)

  // Scrolls the list itself: `scrollIntoView` would also scroll the page behind
  // a sheet that is still sliding in.
  useLayoutEffect(() => {
    const list = listRef.current
    const current = list?.querySelector<HTMLElement>('[aria-current="true"]')
    if (!list || !current) return
    list.scrollTop =
      current.offsetTop - (list.clientHeight - current.offsetHeight) / 2
  }, [])

  const changeQuery = (next: string) => {
    search.setQuery(next)
    if (listRef.current) listRef.current.scrollTop = 0
  }

  return (
    <>
      <SheetClose className="mx-auto flex w-16 shrink-0 items-center justify-center rounded-md py-3 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
        <span
          className="h-[3px] w-9 rounded-full bg-muted-foreground/70"
          aria-hidden
        />
        <span className="sr-only">Close {title}</span>
      </SheetClose>

      <div className="flex shrink-0 items-center justify-between gap-2 px-4 pb-2">
        <SheetTitle className="text-base">{title}</SheetTitle>
        <SheetClose className="-my-1 -mr-2 rounded-md px-2 py-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
          Close
        </SheetClose>
      </div>

      {search.hasSearch && (
        <div className="shrink-0 px-4 pb-2">
          <div className="flex h-11 items-center gap-2 rounded-md border border-border/50 bg-muted pl-3 focus-within:border-ring">
            <Search className="size-4 shrink-0 opacity-50" aria-hidden />
            {/* 16px under a coarse pointer: iOS Safari zooms the page into a
                focused field whose text is smaller. */}
            <input
              ref={inputRef}
              type="text"
              enterKeyHint="search"
              autoComplete="off"
              autoCorrect="off"
              spellCheck={false}
              value={search.query}
              onChange={e => changeQuery(e.target.value)}
              placeholder={search.placeholder}
              aria-label={search.placeholder}
              className="h-full min-w-0 flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground pointer-coarse:text-base"
            />
            {search.query && (
              <button
                type="button"
                aria-label="Clear search"
                onClick={() => {
                  changeQuery('')
                  inputRef.current?.focus()
                }}
                className="flex h-full w-11 shrink-0 items-center justify-center rounded-md text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
              >
                <X className="size-3.5" aria-hidden />
              </button>
            )}
          </div>
        </div>
      )}

      <p role="status" className="sr-only">
        {search.status}
      </p>

      <div
        ref={listRef}
        role="group"
        aria-label={title}
        // `relative` makes this the rows' offset parent.
        className="relative min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 pb-[calc(1rem+env(safe-area-inset-bottom))]"
      >
        {search.rows.length === 0 ? (
          <p
            aria-hidden
            className="py-6 text-center text-sm text-muted-foreground"
          >
            {search.emptyText}
          </p>
        ) : (
          search.rows.map(row => {
            const isCurrent = row.value === value
            return (
              <Fragment key={itemValue(row.value)}>
                <button
                  type="button"
                  onClick={() => onPick(row.value)}
                  aria-current={isCurrent ? 'true' : undefined}
                  className={cn(
                    'flex h-11 w-full items-center gap-2 rounded-sm px-2 text-left text-sm',
                    'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
                    isCurrent && 'bg-secondary'
                  )}
                >
                  <RowContent row={row} isCurrent={isCurrent} />
                </button>
                {row.value === null && (
                  <div className="my-1 h-px bg-border" aria-hidden />
                )}
              </Fragment>
            )
          })
        )}
      </div>
    </>
  )
}

function PickerSheet({
  open,
  onOpenChange,
  triggerRef,
  openSeq,
  ...bodyProps
}: ListProps & {
  open: boolean
  onOpenChange: (open: boolean) => void
  triggerRef: RefObject<HTMLElement | null>
  openSeq: number
}) {
  const contentRef = useRef<HTMLDivElement | null>(null)
  usePinAboveSoftKeyboard(open, contentRef)

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        ref={contentRef}
        side="bottom"
        // The handle and the header's Close carry dismissal.
        showCloseButton={false}
        tabIndex={-1}
        aria-describedby={undefined}
        className="gap-0 overflow-hidden rounded-t-lg p-0 pl-[env(safe-area-inset-left)] pr-[env(safe-area-inset-right)] outline-none"
        style={{
          bottom: `var(${KEYBOARD_INSET_VAR}, 0px)`,
          maxHeight: `min(${SHEET_MAX_HEIGHT}, var(${KEYBOARD_VISIBLE_HEIGHT_VAR}, 100dvh))`,
        }}
        onOpenAutoFocus={event => {
          // Focusing the search field would raise the keyboard over the list
          // before the reader has seen it.
          event.preventDefault()
          contentRef.current?.focus()
        }}
        onCloseAutoFocus={event => {
          // Radix restores focus to whatever was focused at open, which a touch
          // press may never have focused at all.
          event.preventDefault()
          triggerRef.current?.focus()
        }}
      >
        <PickerSheetBody key={openSeq} {...bodyProps} />
      </SheetContent>
    </Sheet>
  )
}

/**
 * Choose one from a list that may be long. The trigger opens a popover, or a
 * bottom sheet on touch and narrow viewports; picking a row applies it and
 * closes. Lists longer than {@link SEARCH_THRESHOLD} are searchable.
 */
export function SingleSelectPicker({
  onChange,
  disabled = false,
  align = 'start',
  popoverClassName,
  children,
  ...listProps
}: SingleSelectPickerProps) {
  const [open, setOpen] = useState(false)
  // Keys the list, so a reopen that lands inside the exit animation, which
  // keeps the old one mounted, still starts unsearched.
  const [openSeq, setOpenSeq] = useState(0)
  const opensSheet = useSoftKeyboardViewport()
  const triggerRef = useRef<HTMLButtonElement | null>(null)
  const commandListRef = useRef<HTMLDivElement | null>(null)

  // Crossing the breakpoint swaps which layout exists; an open one closes
  // rather than reappearing as the other. `openedAsSheet` tells that apart from
  // hydration, where a replayed click opens the picker while `opensSheet` still
  // holds its server value.
  const [layout, setLayout] = useState(opensSheet)
  const [openedAsSheet, setOpenedAsSheet] = useState(false)
  if (layout !== opensSheet) {
    setLayout(opensSheet)
    if (openedAsSheet !== opensSheet) setOpen(false)
  }

  const handleOpenChange = (next: boolean) => {
    if (next && disabled) return
    if (next) {
      setOpenSeq(seq => seq + 1)
      setOpenedAsSheet(isSoftKeyboardViewport())
    }
    setOpen(next)
  }

  const handlePick = (next: string | null) => {
    // Rows stay clickable through the exit animation, before `value` catches up.
    if (!open || disabled) return
    setOpen(false)
    if (next !== listProps.value) onChange(next)
  }

  const setTriggerRef = useCallback((node: HTMLButtonElement | null) => {
    triggerRef.current = node
    replayOnHydrate.ref(node)
  }, [])

  return (
    <>
      {/* The Popover root stays mounted where the sheet is used: its trigger
          owns the toggle for both layouts, and has to stay one node for the
          pre-hydration click replay to land on it. */}
      <Popover open={open && !opensSheet} onOpenChange={handleOpenChange}>
        <PopoverTrigger
          asChild
          {...replayOnHydrate}
          ref={setTriggerRef}
          aria-expanded={open}
          aria-disabled={disabled || undefined}
          // The popover this would point at never mounts beside the sheet.
          {...(opensSheet && { 'aria-controls': undefined })}
        >
          {children}
        </PopoverTrigger>
        <CommandPopoverContent
          align={align}
          aria-label={listProps.title}
          className={popoverClassName}
          onOpenAutoFocus={event => {
            // Without a search field there is nothing tabbable inside, and the
            // popover itself sits outside the element that handles arrow keys.
            if (hasSearchField(listProps.options)) return
            event.preventDefault()
            commandListRef.current?.focus()
          }}
        >
          <PickerCommandList
            key={openSeq}
            {...listProps}
            onPick={handlePick}
            listRef={commandListRef}
          />
        </CommandPopoverContent>
      </Popover>

      {opensSheet && (
        <PickerSheet
          {...listProps}
          onPick={handlePick}
          open={open}
          onOpenChange={handleOpenChange}
          openSeq={openSeq}
          triggerRef={triggerRef}
        />
      )}
    </>
  )
}

/**
 * The form-field look for a picker trigger, matching a `SelectTrigger` of the
 * same `size`.
 * Shows `choice`, and is announced as "`name`: `choice`".
 */
export function PickerFieldTrigger({
  name,
  choice,
  size = 'sm',
  className,
  ...props
}: Omit<ComponentProps<'button'>, 'name' | 'children'> & {
  name: string
  choice: string
  size?: 'sm' | 'default'
}) {
  return (
    <button
      type="button"
      aria-label={`${name}: ${choice}`}
      data-size={size}
      className={cn(
        selectTriggerClassName,
        pickerTouchTarget,
        'max-w-full aria-disabled:cursor-not-allowed aria-disabled:opacity-50 aria-expanded:border-ring',
        className
      )}
      {...props}
    >
      <span className="min-w-0 truncate">{choice}</span>
      <ChevronDown className="size-4 opacity-50" aria-hidden />
    </button>
  )
}
