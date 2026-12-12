// Layout contracts that span more than one component, expressed once so the
// tests on either side of a contract cannot drift apart.
//
// A contract lives here when two components have to agree on a literal but have
// no way to share it in source: Tailwind scans raw text, so a class name built
// from a runtime constant never gets generated. That forces the literal to be
// duplicated in the components — which is exactly why the TESTS need a single
// shared copy. Change the expression in one component only, and the other
// component's test fails against this constant instead of quietly passing.

// The bottom tab bar's full occupied band below `xl`: the bar's own height plus
// the iOS home-indicator inset (PSY-1020 bar, PSY-1820 safe area).
// --bottom-tab-bar-height already includes the bar's 1px border-t, so this is
// the whole fixed element.
//
// BottomTabBar RENDERS it as its border-box height (`h-[…]`); AppShell RESERVES
// it inside its bottom padding (`pb-[calc(<box>+<banner>)]`, the box nested
// whole so it stays a literal substring). The two must stay byte-identical or
// page content slides under the bar or floats above a gap.
export const BOTTOM_TAB_BAR_BOX =
  'calc(var(--bottom-tab-bar-height)+env(safe-area-inset-bottom))'

// The cookie consent banner's height. CookieConsentBanner PUBLISHES it on
// <html> under this name only while the banner is up; AppShell's bottom
// padding RESERVES it, and AtlasGlobe's frame height and minimum and the side
// nav rail's height SUBTRACT it.
// The readers spell it with a 0px fallback (COOKIE_BANNER_HEIGHT), so a
// rename on one side alone breaks nothing visibly at runtime: the publisher's
// test and every reader's test assert against these two constants instead.
export const COOKIE_BANNER_HEIGHT_VAR = '--cookie-banner-height'
export const COOKIE_BANNER_HEIGHT = `var(${COOKIE_BANNER_HEIGHT_VAR},0px)`

// The band kept clear at the bottom of the viewport from `xl`, where there is
// no tab bar: the banner's height already contains the home-indicator inset,
// so it is the larger of the two, not their sum. AppShell RESERVES it as
// bottom padding and the document's scroll padding; the side nav rail and
// AtlasGlobe's frame SUBTRACT it from their heights. Change one alone and that
// element runs under the banner or stops short of the page's bottom edge.
export const XL_BOTTOM_BAND = `max(env(safe-area-inset-bottom),${COOKIE_BANNER_HEIGHT})`

// The desktop nav layout switch. PrimaryNav and the side nav rail (Sidebar)
// are both in every document, and each DISPLAYS in exactly one layout and only
// from `xl`: the `nav-top` / `nav-side` variants (app/globals.css) read the
// attribute lib/nav-mode.ts owns. Together the two lists mean exactly one of
// the two shows from `xl` and neither shows below it, where the BottomTabBar
// is the nav. A bare `xl:flex` on either, or a display utility at a narrower
// breakpoint, shows two navs at once.
export const PRIMARY_NAV_DISPLAY = ['hidden', 'xl:nav-top:flex']
export const SIDE_NAV_RAIL_DISPLAY = ['hidden', 'xl:nav-side:flex']

const DISPLAY_UTILITY = /(^|:)(hidden|block|inline|inline-block|flex|inline-flex|grid|inline-grid|contents)$/

/**
 * The display utilities an element carries, variants included, sorted. Compare
 * against one of the lists above: an exact match is the point, since an extra
 * display utility at another breakpoint is how the switch breaks.
 */
export function displayUtilities(el: Element): string[] {
  return [...el.classList].filter(name => DISPLAY_UTILITY.test(name)).sort()
}
