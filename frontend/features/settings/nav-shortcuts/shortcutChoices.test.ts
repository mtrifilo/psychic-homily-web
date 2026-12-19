import { describe, it, expect } from 'vitest'
import {
  BROWSE_SHORTCUT_ID, SHORTCUT_PAGE_IDS, bottomBarSlot, topBarLink,
} from '@/components/layout/nav/navShortcuts'
import { bottomBarChoiceGroups, topBarChoiceGroups } from './shortcutChoices'
import type { ShortcutChoiceGroup } from './shortcutChoices'

const idsOf = (groups: ShortcutChoiceGroup[]) =>
  groups.flatMap(group => group.choices.map(choice => choice.id))

describe('topBarChoiceGroups', () => {
  it('offers every page a bar can hold, once', () => {
    const ids = idsOf(topBarChoiceGroups())
    expect([...ids].sort()).toEqual([...SHORTCUT_PAGE_IDS].sort())
  })

  it('leads with Home, which no menu lists', () => {
    const [first] = topBarChoiceGroups()
    expect(first.label).toBe('Discover')
    expect(first.choices[0].id).toBe('home')
    expect(first.choices[0].destination.label).toBe('Home')
  })

  it('offers only what the top bar shows as stored', () => {
    for (const id of idsOf(topBarChoiceGroups())) expect(topBarLink(id)).toBeDefined()
  })
})

describe('bottomBarChoiceGroups', () => {
  it('offers every page but Home, once', () => {
    const ids = idsOf(bottomBarChoiceGroups())
    expect([...ids].sort()).toEqual(SHORTCUT_PAGE_IDS.filter(id => id !== 'home').sort())
  })

  it('leaves Browse to the list, which offers it as its own first row', () => {
    expect(idsOf(bottomBarChoiceGroups())).not.toContain(BROWSE_SHORTCUT_ID)
  })

  it('offers only what a bottom bar tab shows as stored', () => {
    for (const id of idsOf(bottomBarChoiceGroups())) expect(bottomBarSlot(id)).toBeDefined()
  })

  it('groups the pages under the Browse sheet\'s headings, none of them empty', () => {
    const groups = bottomBarChoiceGroups()
    expect(groups.map(group => group.label)).toEqual([
      'Discover', 'Catalog', 'Curation', 'Scenes', 'Contribute', 'Editorial',
    ])
    for (const group of groups) expect(group.choices.length).toBeGreaterThan(0)
  })
})
