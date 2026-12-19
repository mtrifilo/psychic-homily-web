'use client'

import { ChromeLink } from '@/components/layout/nav/ChromeLink'
import { usePathname } from 'next/navigation'
import { ChevronDown } from 'lucide-react'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { cn } from '@/lib/utils'
import { useAuthContext } from '@/lib/context/AuthContext'
import {
  browseGroups, browseHrefs, browseMenuDiscoverItems, isNavActive,
  navGroupLabelClassName, navItemClassName, visibleNavItems,
} from './navData'
import { useHoverIntentMenu } from './useHoverIntentMenu'

// Browse ▾ — the wide three-column mega-menu (Catalog / Curation / Scenes) per
// Figma `455:5`. Built on Radix DropdownMenu so it keeps the W3C APG menu
// pattern for free: arrow-key roving focus across `menuitem`s, type-ahead, and
// Escape closing + returning focus to the trigger. The Fresh / Trending rail in
// the mock is intentionally DEFERRED for v1 — there is no recently-added /
// trending data source yet.
//
// A Discover column leads the three when the top bar is not showing every one
// of Shows, Radio, Graph and Atlas, and lists the ones it is not (Product
// Designs XakQQ0nYGqnt77PrHKO9IE, boards 2447:1170 and 2448:1184). `barShows`
// is the hrefs of the links the bar is showing right now: a link a person
// left off their list is not among them, and neither is one clipped off the
// end of a narrow bar. With all four on the bar there is no column, so the
// default links leave the menu at its three.
//
// NN/G hover-intent (open on hover) is layered on via `useHoverIntentMenu`,
// shared with ContributeMenu so the two menus behave identically. The hook
// requires `modal={false}` below — see its docblock for the rationale.
export function BrowseMenu({ barShows }: { barShows: ReadonlySet<string> }) {
  const pathname = usePathname()
  const { user } = useAuthContext()
  const discoverItems = browseMenuDiscoverItems(barShows)
  const groups =
    discoverItems.length > 0
      ? [{ label: 'Discover', items: discoverItems }, ...browseGroups]
      : browseGroups
  // The trigger stands for every page its menu lists, the Discover column's
  // included: a page that left the bar for this menu lights it.
  const active = [...discoverItems.map(item => item.href), ...browseHrefs].some(href =>
    isNavActive(pathname, href)
  )

  const { open, onOpenChange, triggerHoverProps, contentHoverProps } = useHoverIntentMenu()

  return (
    <DropdownMenu open={open} onOpenChange={onOpenChange} modal={false}>
      <DropdownMenuTrigger
        className={navItemClassName(active)}
        aria-label="Browse the catalog"
        {...triggerHoverProps}
      >
        Browse
        <ChevronDown className="size-3.5 opacity-70" aria-hidden />
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="start"
        sideOffset={10}
        className="flex w-auto gap-12 rounded-[10px] border-border p-0 px-7 py-6 shadow-[0px_2px_8px_0px_rgba(0,0,0,0.08)] duration-100"
        {...contentHoverProps}
      >
        {groups.map(group => (
          <DropdownMenuGroup key={group.label} className="flex flex-col gap-3">
            <DropdownMenuLabel className={cn('px-0 py-0', navGroupLabelClassName)}>
              {group.label}
            </DropdownMenuLabel>
            {visibleNavItems(group.items, user).map(item => (
              <DropdownMenuItem
                key={item.href}
                asChild
                className="px-0 py-0 text-[15px] font-medium text-foreground focus:bg-transparent focus:text-foreground focus:underline data-[highlighted]:bg-transparent data-[highlighted]:underline"
              >
                <ChromeLink href={item.href}>{item.label}</ChromeLink>
              </DropdownMenuItem>
            ))}
          </DropdownMenuGroup>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
