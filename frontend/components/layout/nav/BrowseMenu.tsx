'use client'

import { useMemo } from 'react'
import { ChromeLink } from '@/components/layout/nav/ChromeLink'
import { usePathname } from 'next/navigation'
import { ChevronDown, Pencil } from 'lucide-react'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { cn } from '@/lib/utils'
import { useAuthContext } from '@/lib/context/AuthContext'
import {
  activeNavHref, composeBrowseMenu, contributeHrefs, navGroupLabelClassName,
  navItemClassName, visibleNavItems,
} from './navData'
import { keepFocusTakenElsewhere } from './closeAutoFocus'
import { barEditorHref } from './navShortcuts'
import { useHoverIntentMenu } from './useHoverIntentMenu'

// Browse ▾: the wide mega-menu per Figma `455:5`, three fixed columns
// (Catalog / Curation / Scenes), led by a Discover column when the top bar is
// not showing every page that column can list. Built on Radix DropdownMenu so
// it keeps the W3C APG menu pattern for free: arrow-key roving focus across
// `menuitem`s, type-ahead, and Escape closing + returning focus to the
// trigger. The Fresh / Trending rail in the mock is intentionally DEFERRED for
// v1: there is no recently-added / trending data source yet.
//
// The Discover column lists whichever of Shows, Radio, Graph and Atlas the
// top bar is not showing (Product Designs XakQQ0nYGqnt77PrHKO9IE, boards
// 2447:1170 and 2448:1184); navData's composeBrowseMenu owns the rule.
// `shownBarHrefs` is the hrefs of the links the bar is showing right now: a
// link a person left off their list is not among them, and neither is one
// clipped off the end of a narrow bar. With all four on the bar there is no
// column, so the default links leave the menu at its three.
//
// A signed-in person's menu ends with a row that opens the top bar's editor
// (board 2421:7718): the bar itself carries no control for it.
//
// NN/G hover-intent (open on hover) is layered on via `useHoverIntentMenu`,
// shared with ContributeMenu so the two menus behave identically. The hook
// requires `modal={false}` below — see its docblock for the rationale.
const MENU_ROW_CLASS =
  'px-0 py-0 text-[15px] font-medium text-foreground focus:bg-transparent focus:text-foreground focus:underline data-[highlighted]:bg-transparent data-[highlighted]:underline'

export function BrowseMenu({ shownBarHrefs }: { shownBarHrefs: ReadonlySet<string> }) {
  const pathname = usePathname()
  const { user } = useAuthContext()
  const menu = useMemo(() => composeBrowseMenu(shownBarHrefs), [shownBarHrefs])
  // The trigger stands for every page its menu lists, the Discover column's
  // included: a page that left the bar for this menu lights it. A page can
  // sit under one of this menu's pages and belong to the Contribute menu
  // (Submit a Show, under Shows), so the nearer of the two menus' pages
  // decides whether this trigger is lit. A page both menus list
  // (Leaderboard) lights both.
  const nearestHref = activeNavHref(pathname, [...menu.hrefs, ...contributeHrefs])
  const active = nearestHref !== undefined && menu.hrefs.includes(nearestHref)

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
        onCloseAutoFocus={keepFocusTakenElsewhere}
        className="w-auto rounded-[10px] border-border p-0 px-7 py-6 shadow-[0px_2px_8px_0px_rgba(0,0,0,0.08)] duration-100"
        {...contentHoverProps}
      >
        <div className="flex gap-12">
          {menu.groups.map(group => (
            <DropdownMenuGroup key={group.label} className="flex flex-col gap-3">
              <DropdownMenuLabel className={cn('px-0 py-0', navGroupLabelClassName)}>
                {group.label}
              </DropdownMenuLabel>
              {visibleNavItems(group.items, user).map(item => (
                <DropdownMenuItem key={item.href} asChild className={MENU_ROW_CLASS}>
                  <ChromeLink href={item.href}>{item.label}</ChromeLink>
                </DropdownMenuItem>
              ))}
            </DropdownMenuGroup>
          ))}
        </div>
        {/* Only an account has links of its own to choose. */}
        {user && (
          <>
            <DropdownMenuSeparator className="mx-0 my-4" />
            <DropdownMenuItem asChild className={cn(MENU_ROW_CLASS, 'justify-end gap-1.5 text-sm')}>
              <ChromeLink href={barEditorHref('top_bar')} prefetch={false}>
                <Pencil className="size-3.5" aria-hidden />
                Customize top bar
              </ChromeLink>
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
