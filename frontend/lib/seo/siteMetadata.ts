/**
 * Canonical, site-wide description string.
 *
 * Consumed by the root layout metadata (the fallback for every page that sets
 * no description of its own), the homepage metadata (plain + Open Graph), and
 * the Organization JSON-LD that search engines and AI assistants read.
 *
 * These four copies are centralized here because they had already drifted: the
 * layout fallback and the Organization schema still described the site as
 * Arizona-scoped long after the homepage copy had been rewritten, so a share
 * card, a search result, and the page itself could each claim a different
 * scope. One constant makes that class of drift impossible rather than merely
 * unlikely.
 */
export const SITE_DESCRIPTION =
  'Show lists for your city, real-time freeform radio playlists, and your music knowledge graph for artists, labels, venues, and releases around the world.'

/**
 * Canonical public origin, with no trailing slash.
 *
 * Adoption is PARTIAL and deliberately so: `lib/seo/jsonld.ts` and the
 * scene-week page build from this, while most of `app/**` still inlines the
 * literal in its `alternates.canonical` and its `generateBreadcrumbSchema`
 * calls. Prefer this in new code; sweeping the rest is its own change, not a
 * side effect of an unrelated one. Do not read the existence of this constant
 * as proof that no literals remain.
 */
export const SITE_URL = 'https://psychichomily.com'

/**
 * The absolute canonical URL for a paginated list surface, given the path of
 * its list ROOT (page one, no filters applied). The parameter is typed
 * `` `/${string}` `` so a caller that forgets the leading slash fails to
 * compile rather than shipping `https://psychichomily.comreleases`, which
 * nothing downstream would reject.
 *
 * SITE-WIDE PAGINATION INDEXING POLICY (PSY-1767).
 *
 * THE RULE: every page and filter variant of an ordered list declares the list
 * root as its canonical. `?page=2`, `?window=`, `?scene=`, `?sort=`, `?year=`
 * and the rest are CRAWLABLE, since the pagers emit real anchors and the rows
 * behind them stay reachable, but they are not themselves indexable documents.
 * The rows are the content. The slice is only an address for reaching them.
 *
 * WHY NOT self-referencing per-page canonicals, the alternative PSY-1767
 * weighed and rejected: a deep page of a list is a near duplicate of its
 * neighbours. Same heading, same chrome, same description, differing only in
 * which rows the offset happened to land on. Indexing those competes a surface
 * against itself for its own query and spreads its ranking signal across an
 * unbounded page set whose contents shift every time a row is added, which for
 * these lists is daily.
 *
 * The rule USED to hold structurally: every caller was a static `metadata`
 * object or a `generateMetadata` reading `params` only, and neither can see the
 * query string. The venue directory broke that, deliberately and alone: it
 * reads `searchParams` so it can name a city, which means it CAN see the query
 * string and a per-page canonical is one line away. For that surface the rule
 * is held by `venuesCityCanonical` being the only thing that writes one. For
 * every other caller the structural argument still applies.
 *
 * THE ONE EXCEPTION, owner-locked for the venue directory. A
 * `/venues?cities=City,ST` page is NOT a slice of one ordered list: each city
 * is a different set of rooms, with its own heading, its own description and
 * its own count, and a reader searching a city name wants that city's page
 * rather than the directory root. So the directory declares a SELF canonical
 * per city, and per page within a city, and `venuesCityCanonical` below is
 * where that is spelled. The reasoning above is unchanged for everything else,
 * including the directory's own `?sort=` and `?tags=` states, which ARE slices
 * of one city's list and are dropped from the canonical rather than indexed.
 *
 * SURFACES ROUTED THROUGH THIS HELPER. Not an inventory of every paginated
 * list on the site, see the note below. Add to it when a list adopts the
 * helper:
 *   - `/releases` plus `?page=` and every filter param (app/releases/page.tsx).
 *   - `/labels` and `/festivals`, the same way (app/labels/page.tsx,
 *     app/festivals/page.tsx).
 *   - `/charts/{module}` drilldowns plus `?page=`, `?window=`, `?scene=`. This
 *     was the one real outlier: it declared no canonical at all until
 *     PSY-1767, so every slice was offered as its own document.
 *   - `/charts/{year}` and `/charts/{year}/{quarter}` calendar archives.
 *   - `/venues` whenever it is NOT about one city: bare, `?cities=all`, and a
 *     multi-city selection. One city goes to `venuesCityCanonical` below.
 *
 * TWO SURFACES FOLLOW THE POLICY WITHOUT CALLING THIS, and both are fine:
 *   - `/venues/{slug}/shows/{year}` reached this posture first under PSY-1756.
 *     Its URL comes from `archiveUrl` in `features/venues/yearArchivePage.tsx`,
 *     which also feeds the breadcrumb, so it is a page-URL builder rather than
 *     a canonical builder. It is blind to `?page=` for the same structural
 *     reason as above.
 *   - `/artists` is a paginated list that already pinned a root canonical as an
 *     inlined literal. It is the evidence that this policy codifies what the
 *     site mostly already did rather than inventing a rule: the charts
 *     drilldown was the real outlier. Sweeping literals onto this helper is its
 *     own change, per the note on SITE_URL above.
 *
 * OPEN FOLLOW-UP, and not a hole in the policy: under `cacheComponents`, Next
 * streams `<title>` and this `<link rel="canonical">` into the BODY rather than
 * the `<head>` on routes whose metadata is DYNAMIC. Measured on PSY-1767
 * against `next build` + `next start` + curl, which splits the surfaces here:
 *
 *   - `/charts/{module}?page=2` and `/charts/2026/q2?page=2` emit the canonical
 *     AFTER `</head>`, because both use `generateMetadata`.
 *   - `/releases?page=3&type=album` emits it INSIDE `<head>`, because its
 *     metadata is a static object resolved at build time.
 *
 * So the exposure is the charts family, not the whole policy, and it is about
 * PLACEMENT only. Every tag above carries the right href. Whether Google honors
 * a body-streamed canonical has to be read off Search Console once the venue
 * year archives (same shape, shipped first under PSY-1756) have actually been
 * crawled. That has not happened yet. Until it has there is nothing here to
 * revisit, and pre-emptively reshaping a shipped posture on no signal would
 * trade a measured unknown for an unmeasured one.
 */
export function listRootCanonical(rootPath: `/${string}`): string {
  return `${SITE_URL}${rootPath}`
}

/**
 * The absolute canonical URL for the venue directory scoped to one city, and
 * optionally to one page within it.
 *
 * A SIBLING of listRootCanonical, not a branch inside it: the policy above is
 * that a filtered or paged list declares its root, and a helper that sometimes
 * did the opposite would make the rule unreadable at every other call site.
 * The exception is named here so a reader of either function meets it once.
 *
 * `page` is passed as the page ON SCREEN, so page one drops the parameter: the
 * pager never writes `page=1`, and a canonical that did would name an address
 * no link on the site points at.
 *
 * Built through URLSearchParams so the string is byte-identical to the anchors
 * `venuesCityHref` and `listPageHref` emit, and in the same parameter order.
 * Filter state (`sort`, `tags`, `tag_match`) is deliberately absent: those
 * reorder or narrow ONE city's rooms rather than answering a different
 * question, so they canonicalize onto the city page itself.
 */
export function venuesCityCanonical(
  rootPath: `/${string}`,
  citiesParam: string,
  page = 1
): string {
  const query = new URLSearchParams({ cities: citiesParam })
  if (page >= 2) query.set('page', String(page))
  return `${SITE_URL}${rootPath}?${query.toString()}`
}
