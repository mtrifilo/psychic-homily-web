'use client'

import { ChromeLink } from '@/components/layout/nav/ChromeLink'
import { LogOut } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { usePathname } from 'next/navigation'
import { useAuthContext } from '@/lib/context/AuthContext'
import { AUTH_LINK_REL, buildAuthHref } from '@/lib/auth-href'
import { replayOnHydrate } from '@/lib/hydration/clickReplay'
import { getUserInitials, getUserDisplayName } from './userDisplay'
import { accountNavItems, visibleNavItems } from './navData'
import { NotificationBell } from '@/features/notifications/components/NotificationBell'

// The right-hand actions cluster. Signed in (PSY-1018, Figma 537:91): the
// "+ Submit" primary CTA → notification bell → avatar dropdown. Not signed in,
// which covers both a settled-anonymous viewer and an unsettled one: the
// "login / sign-up" text link (matching the deployed app). The authenticated
// bar deliberately promotes Submit to a standalone CTA — unlike the anonymous
// bar, where Submit stays inside the Contribute menu (OQ-2), since logged-in
// users can be asked to contribute. Visibility is controlled by the parent
// (hidden below the search/auth breakpoint); on small screens Submit stays
// reachable through the bottom tab bar's Browse sheet (Contribute group,
// PSY-1020), which also mirrors these account entries in its Account sheet.
export function UserMenu() {
  const { user, authStatus, logout } = useAuthContext()

  // Only the cluster below names a viewer, so only it requires a settled
  // 'authenticated' (see the AuthStatus type). The `login / sign-up` link is
  // the fall-through for every other status, 'pending' included: it names no
  // viewer, and it is this bar's only route to /auth, which an unsettled
  // viewer may need, since 'pending' does not say whether their session is
  // live or dead.
  if (authStatus === 'authenticated' && user) {
    // The canonical account destination list (navData, PSY-1821) — Profile's
    // username-aware href, the Profile/Settings split, and each entry's icon
    // are all decided at that table, shared with the mobile Account sheet.
    // Admin-gated entries render after a separator, in their own group.
    const items = visibleNavItems(accountNavItems(user), user)
    const menuItems = items.filter(item => !item.adminOnly)
    const adminItems = items.filter(item => item.adminOnly)

    return (
      <div className="flex items-center gap-2">
        <Button asChild>
          <ChromeLink href="/shows/submit">+ Submit</ChromeLink>
        </Button>
        <NotificationBell />
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              // Radix DropdownMenu opens on pointerdown, which is why the
              // primitive replays the whole pointer sequence, not just a click.
              {...replayOnHydrate}
              variant="ghost"
              size="icon"
              className="relative size-9 rounded-full ring-2 ring-muted-foreground/25 transition-all duration-150 hover:scale-105 hover:ring-primary/50"
              aria-label="User menu"
            >
              <div className="flex size-8 items-center justify-center rounded-full bg-primary text-xs font-medium text-primary-foreground">
                {getUserInitials(user)}
              </div>
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-56">
            <DropdownMenuLabel className="font-normal">
              <div className="flex flex-col space-y-1">
                {getUserDisplayName(user) && (
                  <p className="text-sm font-medium leading-none">{getUserDisplayName(user)}</p>
                )}
                <p className="text-xs leading-none text-muted-foreground">{user.email}</p>
              </div>
            </DropdownMenuLabel>
            <DropdownMenuSeparator />
            {/* No unread badge on the Notifications row here, unlike the
                mobile Account sheet which renders this same table (PSY-1819):
                this dropdown only exists at widths where NotificationBell sits
                a few pixels away in the same cluster, already carrying the
                count. Badging both would state it twice in one control group. */}
            <DropdownMenuGroup>
              {menuItems.map(item => {
                const Icon = item.icon
                return (
                  <DropdownMenuItem key={item.href} asChild>
                    <ChromeLink href={item.href}>
                      <Icon className="mr-2 size-4" />
                      {item.label}
                    </ChromeLink>
                  </DropdownMenuItem>
                )
              })}
            </DropdownMenuGroup>
            {adminItems.length > 0 && (
              <>
                <DropdownMenuSeparator />
                {adminItems.map(item => {
                  const Icon = item.icon
                  return (
                    <DropdownMenuItem key={item.href} asChild>
                      <ChromeLink href={item.href} prefetch={false}>
                        <Icon className="mr-2 size-4" />
                        {item.label}
                      </ChromeLink>
                    </DropdownMenuItem>
                  )
                })}
              </>
            )}
            <DropdownMenuSeparator />
            <DropdownMenuItem
              onClick={logout}
              className="text-destructive focus:text-destructive"
            >
              <LogOut className="mr-2 size-4" />
              Sign out
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    )
  }

  return <SignInLink />
}

// Its own component so that `usePathname`, which re-renders on every client
// navigation, is subscribed to only on the render that reads it. Held in
// `UserMenu` it would re-render the signed-in cluster (Submit, the bell, the
// account dropdown and its two nav-item filters) on every route change.
//
// `shrink-0 whitespace-nowrap` for the same reason the authenticated controls
// carry it (the Button base variant): the search field is the top bar's only
// slack absorber, so nothing else here may give. Without it this link was
// shrinkable, and the flex algorithm split any shortfall between it and the
// search — stacking "login /" over "sign-up" at 640px and 1280px, which is
// where the anonymous bar ran out of room (PSY-1638).
function SignInLink() {
  const pathname = usePathname()
  return (
    <ChromeLink
      // The render-time grade of the destination: the pathname alone. See
      // `currentLocationReturnTo` for why a query string cannot be read here.
      href={buildAuthHref(pathname)}
      rel={AUTH_LINK_REL}
      className="shrink-0 whitespace-nowrap text-sm text-muted-foreground transition-colors hover:text-link"
    >
      login / sign-up
    </ChromeLink>
  )
}
