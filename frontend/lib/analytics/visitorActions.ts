import { API_BASE_URL } from '@/lib/api-base'
import { hostIsAnchored, parseHttpUrl } from '@/lib/urlAnchor'
import { isInternalTraffic } from './internalTraffic'
import type { paths } from '@/types/api'

/**
 * Daily counts of what visitors do on the site, kept by the backend as totals
 * (`backend/internal/services/visitoractions`). A count carries the action and
 * the kind of page it happened on, and nothing about the person, the page's
 * own path or a link's target.
 *
 * Two ways to count an action:
 *
 *  - A LINK is marked, with `visitorActionAttr`, and VisitorActionLinks counts
 *    the click. A link to music on Bandcamp or Spotify needs no mark.
 *  - Anything else calls `countVisitorAction` where the action has happened.
 *
 * A music player that simply renders with its page is not an action, and the
 * players are other sites' iframes that tell this page nothing. So
 * `music_play` is only the show lists' control that opens a bill's players.
 * Show, artist, release and scene pages draw theirs open and never send it,
 * and neither does choosing a band or scene on a graph or map, whose panel
 * brings a player along with its other facts.
 */

type CountQuery = paths['/visitor-actions']['post']['parameters']['query']

/** The actions the backend counts; it refuses any other value. */
export type VisitorAction = CountQuery['action']

/** The kind of page an action happened on. */
export type VisitorPage = CountQuery['page']

const ENTITY_PAGES: Partial<Record<string, VisitorPage>> = {
  shows: 'show',
  artists: 'artist',
  venues: 'venue',
  releases: 'release',
  scenes: 'scene',
}

/**
 * The kind of page `pathname` is. The same rule as `SourceOfPath` in
 * `backend/internal/services/signupsteps`, so the two tables' kinds compare:
 * an entity's own page and the pages under it are that entity's kind, and a
 * list, the show submit form and the calendar at /shows/{year}/{month} are
 * `other`.
 */
export function visitorPageOf(pathname: string): VisitorPage {
  const [family, ...rest] = pathname.replace(/^\/+|\/+$/g, '').split('/')
  if (!family) return 'home'
  const page = Object.hasOwn(ENTITY_PAGES, family) ? ENTITY_PAGES[family] : undefined
  if (!page || rest.length === 0) return 'other'
  if (page === 'show' && (rest.length > 1 || rest[0] === 'submit')) return 'other'
  return page
}

/**
 * Counts one action on the page the visitor is on. Fire and forget: it never
 * throws, waits or reports, and a browser marked internal sends nothing.
 *
 * The values go in the query and the beacon has no body, so it is a request
 * the browser sends across origins without a CORS preflight, which could be
 * lost when the click leaves the page. A beacon carries the session cookie,
 * which is how the backend tells signed-in visitors from signed-out ones and
 * leaves admins out.
 */
export function countVisitorAction(action: VisitorAction): void {
  try {
    if (isInternalTraffic()) return
    const query = new URLSearchParams({
      action,
      page: visitorPageOf(window.location.pathname),
    })
    navigator.sendBeacon(`${API_BASE_URL}/visitor-actions?${query}`)
  } catch {
    // No beacon in this browser: the total stays low by one.
  }
}

const VISITOR_ACTION_ATTR = 'data-visitor-action'

/** Marks a link so that a click on it counts as `action`. Spread onto the `<a>`. */
export function visitorActionAttr(action: VisitorAction | undefined) {
  return { [VISITOR_ACTION_ATTR]: action }
}

/**
 * Whether a URL is music on Bandcamp or Spotify: an artist's or label's own
 * Bandcamp subdomain, or Spotify's player host. The companies' own pages, such
 * as the policies our privacy page links, sit on neither.
 */
function isListenUrl(url: URL): boolean {
  if (hostIsAnchored(url, ['open.spotify.com'])) return true
  return (
    hostIsAnchored(url, ['bandcamp.com']) &&
    !['bandcamp.com', 'www.bandcamp.com'].includes(url.hostname)
  )
}

/**
 * What a click on `link` counts as, or null for a link that is not counted.
 * The mark wins over the host, so tickets sold on Bandcamp are a ticket click
 * and one click is never two actions.
 */
export function visitorActionOfLink(link: HTMLAnchorElement): VisitorAction | null {
  const marked = link.getAttribute(VISITOR_ACTION_ATTR)
  if (marked) return marked as VisitorAction
  const url = parseHttpUrl(link.href)
  return url && isListenUrl(url) ? 'listen_link_click' : null
}
