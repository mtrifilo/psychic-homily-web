import { composeBrowseSheet } from '@/components/layout/nav/navData'
import type { NavDestination } from '@/components/layout/nav/navData'
import {
  SHORTCUT_PAGE_IDS, bottomBarHome, bottomBarSlot, shortcutDestination, topBarLink,
} from '@/components/layout/nav/navShortcuts'

/** One page a person can put on a bar. */
export interface ShortcutChoice {
  id: string
  destination: NavDestination
}

/** The choices under one heading of the list. */
export interface ShortcutChoiceGroup {
  label: string
  choices: ShortcutChoice[]
}

const idByHref: ReadonlyMap<string, string> = new Map(
  SHORTCUT_PAGE_IDS.map(id => [shortcutDestination(id)?.href ?? '', id])
)

// Every page of the menus, under the headings and in the order the phone's
// Browse sheet shows a signed-in person whose bar holds none of them. A row
// that is not a page with an id (an outside link) is not a choice.
function menuChoiceGroups(): ShortcutChoiceGroup[] {
  return composeBrowseSheet('signed-in', new Set()).groups.map(group => ({
    label: group.label,
    choices: group.items.flatMap(item => {
      const id = idByHref.get(item.href)
      const destination = id === undefined ? undefined : shortcutDestination(id)
      return id !== undefined && destination ? [{ id, destination }] : []
    }),
  }))
}

function offering(
  groups: ShortcutChoiceGroup[],
  holds: (id: string) => unknown
): ShortcutChoiceGroup[] {
  return groups
    .map(group => ({ ...group, choices: group.choices.filter(choice => holds(choice.id)) }))
    .filter(group => group.choices.length > 0)
}

/**
 * The pages one of the bottom bar's three tabs can show. Browse is not among
 * them: it is the list's own first row, not a page. Only what `bottomBarSlot`
 * accepts is offered, because a stored list holding anything else is not
 * shown at all.
 */
export function bottomBarChoiceGroups(): ShortcutChoiceGroup[] {
  return offering(menuChoiceGroups(), bottomBarSlot)
}

/**
 * The pages a top bar link can be. Home leads the first group: no menu lists
 * it, and the top bar can hold it. Only what `topBarLink` accepts is offered,
 * for the same reason as the bottom bar's.
 */
export function topBarChoiceGroups(): ShortcutChoiceGroup[] {
  const [first, ...rest] = menuChoiceGroups()
  const home = { id: idByHref.get(bottomBarHome.href) ?? '', destination: bottomBarHome }
  return offering([{ ...first, choices: [home, ...first.choices] }, ...rest], topBarLink)
}
