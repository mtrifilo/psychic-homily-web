'use client'

import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useAutoDismissBanner } from '@/lib/hooks/common'
import {
  TOP_BAR_MAX_LINKS, canEditNavShortcuts, storedBarIds,
} from '@/components/layout/nav/navShortcuts'
import type { NavShortcutsBar } from '@/components/layout/nav/navShortcuts'
import { useNavShortcuts } from '@/components/layout/nav/useNavShortcuts'
import { useWriteNavShortcuts } from './useWriteNavShortcuts'
import { withSlotChanged, withSlotMoved, withSlotRemoved } from './barEdits'
import type { MoveDirection } from './barEdits'

// How long "Saved" stays up, the same as the Navigation style card's.
const SAVED_DISMISS_MS = 3000

// The slot whose list of pages is open: one of the bar's own, or the new one
// "Add a link" makes.
type OpenSlot = number | 'add'

// The list of pages, and the bar as it stood when the list opened. The list
// shows that bar, not the live one: it is still on screen while it closes
// after a choice, and must not redraw itself around the choice just made.
interface ListState {
  open: boolean
  slot: OpenSlot
  barIds: readonly string[]
}

// Names for a bar's controls, so focus can be sent to one by what it does.
const control = {
  change: (index: number) => `change:${index}`,
  move: (index: number, direction: MoveDirection) => `move:${index}:${direction}`,
  remove: (index: number) => `remove:${index}`,
  add: 'add',
} as const

const opener = (slot: OpenSlot) => (slot === 'add' ? control.add : control.change(slot))

// Where focus goes once a change shows, and what has to be true first: the
// bar holding exactly these ids, or (after a reset, whose result this hook
// cannot name) the bar's stored list being gone.
interface PendingFocus {
  until: { ids: string } | 'reset'
  /** Controls to try, in order: a disabled one is passed over. */
  controls: string[]
}

const idsKey = (ids: readonly string[]) => ids.join(' ')

/**
 * One bar's editor: the bar as the person sees it, and the changes they can
 * make to it. Every change saves by itself.
 *
 * A card draws the bar from `ids` and spreads the props this returns onto its
 * controls, the list of pages and the footer. Which control is disabled when,
 * what each is called aloud and where focus goes after a change are decided
 * here once, for both bars.
 *
 * The bar is read from the same profile cache entry the real bar reads, and a
 * save writes there first, so the card and the real bar change together and a
 * failed save puts both back.
 *
 * The bar edited is the bar shown. An account can store a list this build
 * cannot show (it names a page this build does not know), and the bar shown
 * is then the default: a change stores the changed default in that list's
 * place, and Reset drops the list.
 */
export function useBarEditor(bar: NavShortcutsBar, labelOf: (id: string) => string) {
  const shortcuts = useNavShortcuts()
  const entries = bar === 'bottom_bar' ? shortcuts.bottomBar : shortcuts.topBar
  const ids = useMemo(() => entries.map(entry => entry.id), [entries])
  // Until the stored document has been read the bar shown is the default,
  // and a change to it would be saved over the list the account holds. A
  // document of another version is one a save from this build would replace.
  const isReady = canEditNavShortcuts(shortcuts.stored)
  const canReset = isReady && storedBarIds(shortcuts.stored, bar) !== undefined
  // Only the top bar grows: the bottom bar always holds its three tabs.
  const isFull = bar === 'top_bar' && ids.length >= TOP_BAR_MAX_LINKS

  const write = useWriteNavShortcuts()
  const {
    value: saved,
    show: showSaved,
    clear: clearSaved,
  } = useAutoDismissBanner<true>(SAVED_DISMISS_MS)
  const [list, setList] = useState<ListState>({ open: false, slot: 0, barIds: [] })
  const [announcement, setAnnouncement] = useState('')

  const controls = useRef(new Map<string, HTMLElement>())
  const pendingFocus = useRef<PendingFocus | null>(null)
  // True from a choice in the list until the list has left the page. The list
  // is modal: focus sent to the bar before it is gone lands behind it.
  const listLeaving = useRef(false)

  const controlRef = useCallback(
    (key: string) => (node: HTMLElement | null) => {
      if (node) controls.current.set(key, node)
      else controls.current.delete(key)
    },
    []
  )

  /** Focuses the first of `keys` whose control is on the card and enabled. False when none is. */
  const focusFirstEnabled = useCallback((keys: readonly string[]) => {
    for (const key of keys) {
      const target = controls.current.get(key)
      if (target && !(target as HTMLButtonElement).disabled) {
        target.focus()
        return true
      }
    }
    return false
  }, [])

  /** Whether focus was sent: false when none of the controls can take it yet. */
  const sendPendingFocus = useCallback(() => {
    const pending = pendingFocus.current
    if (!pending || !focusFirstEnabled(pending.controls)) return false
    pendingFocus.current = null
    return true
  }, [focusFirstEnabled])

  // Focus follows a change once the bar shows it. The control it goes to can
  // be disabled or absent until then (the arrow of a tab moved to the end,
  // the button of a link just added).
  const shownIds = idsKey(ids)
  useLayoutEffect(() => {
    const pending = pendingFocus.current
    if (!pending || listLeaving.current) return
    const shown = pending.until === 'reset' ? !canReset : pending.until.ids === shownIds
    if (shown) sendPendingFocus()
  }, [shownIds, canReset, sendPendingFocus])

  /**
   * Save the bar as `next` and say `said` aloud. Every change replaces what
   * was said last, with nothing when it has nothing to say: a status region
   * speaks only when its text changes, and the same move made again after a
   * change that said nothing would otherwise be silent.
   */
  const save = (next: readonly string[] | null, focus: string[], said = '') => {
    pendingFocus.current = { until: next ? { ids: idsKey(next) } : 'reset', controls: focus }
    clearSaved()
    setAnnouncement(said)
    write.mutate({ bar, ids: next }, { onSuccess: () => showSaved(true) })
  }

  const openList = (slot: OpenSlot) => {
    if (!isReady || (slot === 'add' && isFull)) return
    setList({ open: true, slot, barIds: ids })
  }

  const closeList = () => setList(current => ({ ...current, open: false }))

  /** Put `id` in the open slot and close the list. The slot's own page changes nothing. */
  const choose = (id: string) => {
    if (!list.open || !isReady) return
    // The list shows the bar as it stood when it opened, and a choice is a
    // change to that bar. A failed save put back while the list was open
    // leaves another bar on the card, where the slot can hold another page or
    // be gone: the choice is dropped, not applied to a bar it was not made on.
    if (idsKey(list.barIds) !== shownIds) {
      closeList()
      return
    }
    const { slot } = list
    if (slot === 'add' && (isFull || ids.includes(id))) return
    const next = slot === 'add' ? [...ids, id] : withSlotChanged(ids, slot, id)
    closeList()
    if (idsKey(next) === shownIds) return
    listLeaving.current = true
    save(next, [control.change(slot === 'add' ? next.length - 1 : slot)])
  }

  /**
   * The list has no trigger of its own for focus to return to, so every close
   * sends focus from here. After a choice it goes to the slot that changed:
   * "Add a link" opened the list for a new link, and at six links it is
   * disabled. Closed any other way, it goes back to the control that opened
   * the list. A bar put back under an open list can leave that control gone
   * (its link removed) or disabled ("Add a link" at six links again): focus
   * then goes to "Add a link", or to the first link, whichever can take it.
   */
  const onListCloseAutoFocus = (event: Event) => {
    event.preventDefault()
    const chosen = listLeaving.current
    listLeaving.current = false
    if (chosen && sendPendingFocus()) return
    focusFirstEnabled([opener(list.slot), control.add, control.change(0)])
  }

  const move = (index: number, direction: MoveDirection) => {
    if (!isReady) return
    const next = withSlotMoved(ids, index, direction)
    const to = next.indexOf(ids[index])
    if (to === index) return
    const back: MoveDirection = direction === 'left' ? 'right' : 'left'
    // The same arrow of the same tab, so a second press moves it again; at
    // the end of the bar that arrow is disabled and the other one takes it.
    save(
      next,
      [control.move(to, direction), control.move(to, back)],
      `${labelOf(ids[index])} moved ${direction}, now ${to + 1} of ${next.length}.`
    )
  }

  const remove = (index: number) => {
    if (!isReady) return
    const next = withSlotRemoved(ids, index)
    save(next, next.length > 0 ? [control.remove(Math.min(index, next.length - 1))] : [control.add])
  }

  /** Take the bar back to its default: its stored list is dropped, not replaced by a copy of the default. */
  const reset = () => {
    if (!canReset) return
    // Reset is disabled once nothing is stored, so focus cannot stay on it.
    save(null, [control.change(0), control.add])
  }

  return {
    /** The bar as shown, by id, in order. */
    ids,
    /** Whether the bar holds as many links as it can. */
    isFull,
    /** For the button that is the slot at `index`: it opens the list of pages for that slot. */
    changeButton: (index: number) => ({
      ref: controlRef(control.change(index)),
      onClick: () => openList(index),
      disabled: !isReady,
      'aria-label': `Change ${labelOf(ids[index])}`,
    }),
    /** For a `MoveButton` under the slot at `index`. */
    moveButton: (index: number, direction: MoveDirection) => ({
      ref: controlRef(control.move(index, direction)),
      direction,
      name: labelOf(ids[index]),
      disabled: !isReady || index === (direction === 'left' ? 0 : ids.length - 1),
      onClick: () => move(index, direction),
    }),
    /** For the `RemoveButton` under the slot at `index`. */
    removeButton: (index: number) => ({
      ref: controlRef(control.remove(index)),
      name: labelOf(ids[index]),
      disabled: !isReady,
      onClick: () => remove(index),
    }),
    /** For the button that adds a slot. */
    addButton: {
      ref: controlRef(control.add),
      onClick: () => openList('add'),
      disabled: !isReady || isFull,
    },
    /** For the `ShortcutList`. */
    listProps: {
      open: list.open,
      onClose: closeList,
      /** The bar as it stood when the list opened. */
      barIds: list.barIds,
      /** What the slot being changed held when the list opened, or null when the list adds a link. */
      currentId: list.slot === 'add' ? null : (list.barIds[list.slot] ?? null),
      onChoose: choose,
      onCloseAutoFocus: onListCloseAutoFocus,
    },
    /** For the `BarEditorFooter`. */
    footerProps: {
      canReset,
      onReset: reset,
      saved: saved === true,
      failed: write.isError,
      // A move that was put back is not a move to keep announced.
      announcement: write.isError ? '' : announcement,
    },
  }
}
