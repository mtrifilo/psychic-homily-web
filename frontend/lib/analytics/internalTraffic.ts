/** The localStorage key a browser marked as the maintainer's own carries. */
export const INTERNAL_FLAG_KEY = 'ph-internal-traffic'

/**
 * Whether this browser is ours, so nothing it does belongs in the site's
 * numbers: it carries the internal mark, or a program is driving it (a test
 * browser starts with empty storage, so it never carries the mark). Never
 * throws, and answers false when storage cannot be read: see
 * components/analytics/InternalTrafficAnalytics for how the mark is set and why
 * it fails that way.
 */
export function isInternalTraffic(): boolean {
  if (navigator.webdriver) return true
  try {
    return window.localStorage.getItem(INTERNAL_FLAG_KEY) === '1'
  } catch {
    return false
  }
}
