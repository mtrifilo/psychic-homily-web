'use client'

import { ChromeLink } from '@/components/layout/nav/ChromeLink'
import { usePathname } from 'next/navigation'
import { BrowseMenu } from './BrowseMenu'
import { ContributeMenu } from './ContributeMenu'
import { useAuthContext } from '@/lib/context/AuthContext'
import {
  atlasItem, graphItem, isNavActive, navDestination, navItemClassName,
  visibleNavItems,
} from './navData'

// The explicit, labelled primary destinations (NN/G: a labelled "Home" link in
// addition to the clickable logo — left-aligned logo alone is not discoverable).
// Shows is our unique advantage. Graph occupies the discovery slot that
// PSY-1337 held open for the Observatory rebuild. Radio links
// straight to the Dial hub (PSY-1057 retired the D2 popover once /radio itself
// became the dial, PSY-1049). Browse / Contribute carry menus (own components).
// Composed from navData's canonical entries (PSY-1821) — this list only
// decides WHICH destinations are top-bar primaries and their order (each
// destination is named individually; the mobile bar's tabs, navData's
// mobileNavFor, are a separate membership decision, deliberately NOT spread
// here). Atlas is the spin-to-discover globe promoted as a flagship discovery
// surface (PSY-1219).
// Exported for BottomTabBar's mobile-reachability guard test: every desktop
// primary destination must stay reachable from the mobile tab bar or its
// Browse sheet (PSY-1020). Adding a link here without a mobile home fails
// that test instead of silently stranding phone users.
export const primaryLinks = [
  navDestination('/'),
  navDestination('/shows'),
  navDestination('/radio'),
  navDestination('/artists'),
  graphItem,
  atlasItem,
]

// Desktop primary navigation for the top bar layout. It is always in the
// document and displays only at `xl` and up, and only when the side layout is
// not chosen (`nav-top`, see lib/nav-mode.ts). Below `xl` the BottomTabBar is
// the primary nav in both layouts, so its xl:hidden and the `xl` here are two
// ends of one contract: keep them in sync. The side rail (Sidebar) carries the
// other half of the layout switch, `xl:nav-side:flex`.
export function PrimaryNav() {
  const pathname = usePathname()
  const { user } = useAuthContext()

  return (
    <nav aria-label="Primary" className="hidden items-center gap-[22px] xl:nav-top:flex">
      {visibleNavItems(primaryLinks, user).map(link => {
        const active = isNavActive(pathname, link.href)
        return (
          <ChromeLink
            key={link.href}
            href={link.href}
            atlasPrefetch="after-map"
            aria-current={active ? 'page' : undefined}
            className={navItemClassName(active)}
          >
            {link.label}
          </ChromeLink>
        )
      })}
      <BrowseMenu />
      <ContributeMenu />
    </nav>
  )
}
