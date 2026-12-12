import { TopBar } from './TopBar'
import { CommandPalette } from './CommandPalette'
import { SideNavShell } from './SideNavShell'
import { NavModeSync } from './NavModeSync'
import { BottomTabBar } from './nav/BottomTabBar'

// The global application shell. Its markup is the same whichever nav layout a
// visitor chose, and the shell itself reads nothing from the request: no
// cookie, no account. (What its client children render still follows the
// viewer's sign-in state, through the profile AuthHydrator seeds.) Both
// desktop nav layouts are always in the markup, the top bar's PrimaryNav and
// the side rail inside SideNavShell, and CSS shows one of them from the
// `data-nav-mode` attribute on <html> (lib/nav-mode.ts), which the pre-paint
// script sets from the visitor's cookie before first paint. The layout that
// is not in use is `display: none`, so it is out of the accessibility tree
// and the tab order.
//
// Nothing here or below may render differently by nav mode: the server cannot
// know the mode, so a branch on it mismatches on hydration for every visitor
// in the other layout. Style by the `nav-top` / `nav-side` variants instead.
//
// The signed-in account's saved choice is applied after load by NavModeSync.
//
// Below `xl` the BottomTabBar is the primary nav in BOTH nav modes: the nav
// layout is desktop chrome, neither PrimaryNav nor the rail displays there,
// and the bar is xl:hidden. The shell's bottom padding (bar height + iOS
// safe-area inset) keeps page content and the footer clear of the fixed bar,
// and collapses at `xl` where the bar disappears. It also reserves the cookie
// banner's height (--cookie-banner-height, published by CookieConsentBanner
// only while it is up): below `xl` the banner sits on top of the bar, so the
// two add; at `xl` the banner owns the bottom edge and its height already
// contains the home-indicator inset, so the larger of the two is reserved.
// Below `xl`, a page that fills the viewport between the top bar and the bar
// plus the banner (the Atlas frame) therefore adds up to a document of
// 100dvh; the min-h-screen floor (100vh) is taller than that while a mobile
// browser's toolbar is showing.
//
// Order matters: the skip-to-content link is the first focusable element (jumps
// keyboard users past the banner/nav straight to <main id="main-content">, set
// in app/layout.tsx). The CommandPalette is mounted once here so the global ⌘K
// shortcut works on every route.
export function AppShell({ children }: { children: React.ReactNode }) {
  return (
    // LANDSCAPE SAFE AREA (PSY-1820). viewport-fit=cover hands the page the
    // full display, including the notch / rounded-corner band iOS used to
    // letterbox away. In landscape that band is ~44-59px, and the app's widest
    // gutter anywhere is px-4/md:px-8 — so without an inset the leading and
    // trailing edge of every page would render under the notch. Insetting the
    // shell covers all in-flow content at once: page containers, the sticky
    // TopBar, and the Footer. In portrait both insets are 0, so this is a
    // no-op on the common case.
    //
    // Deliberately NOT on `body`: Radix mounts react-remove-scroll for every
    // dialog, sheet, popover, and dropdown menu, which injects an UNLAYERED
    // `body[data-scroll-locked] { padding-left/right }` rule. Unlayered
    // declarations beat anything in @layer base, so a body-level inset would
    // silently collapse to 0 the moment any overlay opened — including this
    // shell's own Browse sheet — and the page behind it would jump sideways.
    //
    // It also does not reach position:fixed descendants, which resolve against
    // the viewport rather than this box; BottomTabBar, the cookie banner, and
    // the skip link below each carry their own env() padding. The remaining
    // fixed and full-bleed surfaces (side sheets, portaled Radix popovers, the
    // /atlas map) are tracked in PSY-1824.
    //
    // Trade-off accepted: in-flow chrome that paints edge-to-edge is inset too,
    // so TopBar's border-b and Footer's border-t stop at the safe area rather
    // than the physical screen edge in landscape. Content under the notch is
    // the worse failure.
    <div className="flex min-h-screen flex-col pb-[calc(calc(var(--bottom-tab-bar-height)+env(safe-area-inset-bottom))+var(--cookie-banner-height,0px))] pl-[env(safe-area-inset-left)] pr-[env(safe-area-inset-right)] xl:pb-[max(env(safe-area-inset-bottom),var(--cookie-banner-height,0px))]">
      {/* The left offset carries the landscape safe-area inset itself: this is
          position:fixed, so the shell's own pl/pr above (its parent) does not
          apply to it, and as the document's first focusable element it must
          not land under the notch for keyboard/switch-control users. */}
      <a
        href="#main-content"
        className="fixed left-[calc(1rem+env(safe-area-inset-left))] top-3 z-[100] -translate-y-20 rounded-md border border-border bg-background px-4 py-2 text-sm font-medium text-foreground opacity-0 shadow-md transition-transform focus:translate-y-0 focus:opacity-100 focus:outline-none focus:ring-2 focus:ring-ring"
      >
        Skip to content
      </a>
      <TopBar />
      <SideNavShell>{children}</SideNavShell>
      <BottomTabBar />
      <CommandPalette />
      <NavModeSync />
    </div>
  )
}
