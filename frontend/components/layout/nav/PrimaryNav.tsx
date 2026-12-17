'use client'

import { useLayoutEffect, useRef, useState } from 'react'
import { ChromeLink } from '@/components/layout/nav/ChromeLink'
import { usePathname } from 'next/navigation'
import { cn } from '@/lib/utils'
import { BrowseMenu } from './BrowseMenu'
import { ContributeMenu } from './ContributeMenu'
import { NAV_ITEM_TEXT_SIZE, activeNavHref, navItemClassName } from './navData'
import { useNavShortcuts } from './useNavShortcuts'

/**
 * How many of a one-line list's leading children fit on its first line. The
 * rest have wrapped below it, where the list clips them.
 *
 * Measured, because whether a link fits depends on the window, the fonts and
 * the names a person chose. Until the first measurement every child counts as
 * fitting: that is the server's answer too, and it is right whenever nothing
 * has wrapped. `items` is the list's contents, by identity: new contents are
 * measured again before they paint.
 */
function useFirstLineCount(items: readonly unknown[]) {
  const listRef = useRef<HTMLDivElement>(null)
  const [fitting, setFitting] = useState(items.length)

  useLayoutEffect(() => {
    const list = listRef.current
    if (!list) return

    const measure = () => {
      const children = Array.from(list.children) as HTMLElement[]
      const firstLineTop = children[0]?.offsetTop ?? 0
      const wrappedAt = children.findIndex(child => child.offsetTop > firstLineTop)
      setFitting(wrappedAt === -1 ? children.length : wrappedAt)
    }

    measure()
    // The list's own box does not change when it is already as narrow as it
    // can get, so each child is watched too: a web font arriving changes a
    // link's width, and with it where the line breaks.
    const observer = new ResizeObserver(measure)
    observer.observe(list)
    for (const child of list.children) observer.observe(child)
    return () => observer.disconnect()
  }, [items])

  return { listRef, fitting }
}

// Desktop primary navigation for the top bar layout: the viewer's top bar
// links (navShortcuts: a signed-in person's saved links, otherwise the
// defaults), then the Browse and Contribute menus, which never move (own
// components). A labelled Home link is one of the defaults in addition to the
// clickable logo (NN/G: a left-aligned logo alone is not discoverable), and a
// person may drop it, because the logo always goes home.
//
// It is always in the document and displays only at `xl` and up, and only
// when the side layout is not chosen (`nav-top`, see lib/nav-mode.ts). Below
// `xl` the BottomTabBar is the primary nav in both layouts, so its xl:hidden
// and the `xl` here are two ends of one contract: keep them in sync. The side
// rail (Sidebar) carries the other half of the layout switch,
// `xl:nav-side:flex`.
//
// WIDTH. The two menus are rigid and the links are what gives: TopBar lets
// this nav narrow only once the search field is at its floor. The link list is
// one line tall and wraps, so a link that no longer fits drops to a second
// line, which the list clips. Links drop from the end, whole, and each stays
// reachable from the Browse or Contribute menu it came from (Product Designs
// XakQQ0nYGqnt77PrHKO9IE, boards 2420:7066 and 2420:7203).
export function PrimaryNav() {
  const pathname = usePathname()
  const { topBar } = useNavShortcuts()
  const activeHref = activeNavHref(pathname, topBar.map(link => link.href))
  const { listRef, fitting } = useFirstLineCount(topBar)

  return (
    <nav aria-label="Primary" className="hidden min-w-0 items-center gap-[22px] xl:nav-top:flex">
      {topBar.length > 0 && (
        // The height is one line of the links' own type: their size at the 1.5
        // line height they inherit. The 16px row gap keeps a wrapped line, and
        // the focus ring of anything on it, clear of the clip edge. The
        // padding and its negative margin leave room inside the clip for the
        // focus ring of the links that show.
        //
        // `overflow-clip`, not `overflow-hidden`: a hidden box is still a
        // scroll container, so a focus or a find-in-page landing on a wrapped
        // link before hydration marks it inert would scroll the second line
        // into view and leave it there. A clipped box cannot scroll.
        <div
          ref={listRef}
          className={cn(
            '-m-1 flex h-[calc(1.5em+0.5rem)] min-w-0 flex-wrap content-start items-center gap-x-[22px] gap-y-4 overflow-clip p-1',
            NAV_ITEM_TEXT_SIZE
          )}
        >
          {topBar.map((link, index) => {
            const active = link.href === activeHref
            return (
              <ChromeLink
                key={link.href}
                href={link.href}
                atlasPrefetch="after-map"
                aria-current={active ? 'page' : undefined}
                // A clipped link must not take focus or be read out: it is
                // not on screen.
                inert={index >= fitting}
                className={navItemClassName(active)}
              >
                {link.label}
              </ChromeLink>
            )
          })}
        </div>
      )}
      <BrowseMenu />
      <ContributeMenu />
    </nav>
  )
}
