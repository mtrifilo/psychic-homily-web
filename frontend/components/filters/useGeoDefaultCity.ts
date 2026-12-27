'use client'

import type { AuthStatus } from '@/lib/context/AuthContext'
import {
  useCallback,
  useMemo,
  useState,
  useSyncExternalStore,
} from 'react'
import type { CityState, CityWithCount } from './CityFilters'
import type { GeoLocation } from '@/lib/geo-default'
import { matchByGeo } from '@/lib/geo-client'
import { useVisitorGeo } from '@/lib/hooks/common/useVisitorGeo'
import { citiesEqual } from './cityParams'

/**
 * Shared IP-geo default-city hook.
 *
 * The hook RETURNS the derived geo default; it never writes it anywhere (no URL
 * seeding, no setState into the caller). Callers fold the value into their own
 * render-derived selection (URL value ?? favorites ?? geo).
 *
 * Two geo SOURCES, one hook:
 *   - a caller on an already-dynamic route passes `geoFromServer` (read
 *     server-side via `next/headers`) and sets `enableClientFetch: false`, so
 *     that route makes no extra client request.
 *   - a caller on an ISR or static route sets `enableClientFetch: true` (and no
 *     `geoFromServer`), and the hook reads the shared `useVisitorGeo` answer
 *     once it has mounted, requesting it if nothing has yet.
 *
 * Resolution order:
 *   1. an authed user with `favoriteCities` wins (the caller's concern; pass
 *      `favoriteCities` so the hook stands down and never overrides them),
 *   2. anon (or, where the caller opts in, a settled authed viewer with no
 *      favorites) + a geo city present in `cities` -> the CANONICAL entry from
 *      `cities`, never the raw header, which is what makes it injection-safe,
 *   3. otherwise no default.
 *
 * `cities` is whatever the calling surface counts: the returned value is always
 * an entry from it, so the selection it produces matches that surface's own
 * filter exactly.
 */

interface UseGeoDefaultCityParams {
  /** Cities that currently have shows (from `useShowCities`); the has-shows gate. */
  cities: CityWithCount[]
  /**
   * The settled-auth signal. Geo applies to a SETTLED visitor: anonymous
   * always, authenticated only where `allowAuthenticated` is set.
   *
   * `authStatus`, not an `isAuthenticated` / `isLoading` pair: `isLoading` is
   * false both before the profile fetch starts and after it fails without
   * answering, and in either window a signed-in viewer reads as anonymous with
   * no favourites, so the hook would seed the IP-geo city over favourites that
   * simply have not arrived. See AuthStatus in lib/context/AuthContext.
   */
  authStatus: AuthStatus
  /** The authed user's favorite cities. Non-empty → the hook stands down
   *  entirely (favorites win; the caller seeds them). */
  favoriteCities: CityState[]
  /** True when a selection is already present that geo must NOT override —
   *  e.g. /shows has a `?cities=` URL param, or the caller already seeded
   *  favorites. When true the hook never seeds and shows no affordance. */
  hasExistingSelection: boolean
  /** A geo value the caller read server-side: `{city,state}` plus optional
   *  visitor lat/long (PSY-981). When provided, the client fetch is skipped.
   *  `undefined` (not passed) → use the client fetch. */
  geoFromServer?: GeoLocation | null
  /** Fetch `/api/geo` client-side (/shows + home). Mutually exclusive in
   *  practice with `geoFromServer`. */
  enableClientFetch?: boolean
  /**
   * Also resolve a geo default for an AUTHENTICATED viewer who has no favorite
   * cities (PSY-2103's signed-in home, which names the resolved city in its
   * copy and so must have one).
   *
   * Off by default, which keeps /shows on the anonymous-only rule.
   * `authStatus === 'authenticated'` alone does NOT mean the favorites have
   * arrived: a passkey sign-in sets the user before its profile refetch lands.
   * So an opted-in caller must also say when the favorites are known, via
   * `favoritesSettled`; until then the viewer is not eligible.
   */
  allowAuthenticated?: boolean
  /**
   * Whether `favoriteCities` reflects an answered profile read. Only consulted
   * for an authenticated viewer under `allowAuthenticated`; defaults to true so
   * anonymous-only callers are unaffected.
   */
  favoritesSettled?: boolean
}

interface UseGeoDefaultCityResult {
  /** The canonical geo city from `cities` to use as the anon fallback default,
   *  DERIVED — the hook never writes it anywhere. Callers fold it into their
   *  own derived selection (URL value ?? favorites ?? this). Null whenever
   *  ineligible (authed / favorites present / existing selection / user has
   *  interacted / auth still resolving) or no has-shows match. Also drives the
   *  "Showing {City}, {ST} (from your location)" affordance. */
  appliedGeoDefault: CityState | null
  /** Call from the surface's filter-change / "change" handler. Flips the hook
   *  permanently ineligible so the affordance drops and a late-resolving
   *  `/api/geo` fetch can never surface a default over the user's choice —
   *  the old seed-effect race is gone structurally (nothing is written), but
   *  without this a slow fetch could still flash the derived default in. */
  notifyUserInteracted: () => void
  /**
   * True while `appliedGeoDefault`'s null is "not yet known" rather than "no
   * default": auth has not settled, or an eligible visitor's `/api/geo` read
   * is still in flight.
   *
   * It separates the two nulls for a surface whose CONTENT depends on the
   * derived city rather than merely defaulting a filter. Such a surface must
   * render a loading state while this is true; treating the pending null as
   * "no city" would flash a no-city state at every visitor who has one. A
   * surface that merely defaults a FILTER has no use for it: an unfiltered list
   * is a truthful thing to show for the window, and narrowing it afterwards is
   * not a correction.
   */
  isResolving: boolean
}

function createCommitStore() {
  let committed = false
  return {
    // React subscribes once the render that asked has been committed.
    subscribe(notify: () => void): () => void {
      committed = true
      notify()
      return () => {}
    },
    getSnapshot: () => committed,
  }
}

const neverSubscribes = () => () => {}
const getServerSnapshot = () => false

/**
 * `false` until a render with `wanted` true has been committed, `true` after.
 *
 * Unlike `useHydrated`, which is already `true` on the first render of a
 * component mounted by a client-side navigation, this is `false` on every
 * first render. A caller that never wants it is never re-rendered by it.
 */
function useCommittedOnce(wanted: boolean): boolean {
  const [store] = useState(createCommitStore)
  return useSyncExternalStore(
    wanted ? store.subscribe : neverSubscribes,
    store.getSnapshot,
    getServerSnapshot,
  )
}

export function useGeoDefaultCity({
  cities,
  authStatus,
  favoriteCities,
  hasExistingSelection,
  geoFromServer,
  enableClientFetch = false,
  allowAuthenticated = false,
  favoritesSettled = true,
}: UseGeoDefaultCityParams): UseGeoDefaultCityResult {
  // Set once the user interacts with the filter. State (not a ref): the
  // derived default below must recompute — and the affordance drop — on the
  // very next render after the flip.
  const [userInteracted, setUserInteracted] = useState(false)

  // Eligibility: a SETTLED visitor with no favorites, no existing selection and
  // no prior interaction — anonymous always, authenticated only where the
  // caller opted in (see allowAuthenticated). Gates BOTH the client fetch
  // (efficiency: a favorited visitor never hits the edge, and an authed one
  // only where the caller opted in) and the
  // derived default. Waiting for the settle matters: deriving the anon geo
  // default while the viewer's identity is unknown shows geo to someone whose
  // favorites should have won.
  const eligible =
    (authStatus === 'anonymous' ||
      (allowAuthenticated &&
        authStatus === 'authenticated' &&
        favoritesSettled)) &&
    favoriteCities.length === 0 &&
    !hasExistingSelection &&
    !userInteracted

  // Never on the first render, even when the answer is already cached: the
  // server render has no answer to match, and callers paint the rows they
  // already hold on that render, before the city changes which rows they ask
  // for.
  const wantsVisitorGeo =
    eligible && enableClientFetch && geoFromServer === undefined
  const committed = useCommittedOnce(wantsVisitorGeo)
  const visitorGeo = useVisitorGeo(wantsVisitorGeo && committed)
  const rawGeo = geoFromServer ?? visitorGeo

  // The geo suggestion reconciled against PH's has-shows data via the shared
  // two-tier `matchByGeo` (exact city/state, else nearest has-shows city by
  // haversine — PSY-981; full contract on `matchByGeo`). Returns the CANONICAL
  // {city,state} from `cities` (so the value matches the backend filter
  // exactly) — never the raw header (injection-safe) — else null ("no
  // default").
  const geoCityWithShows: CityState | null = useMemo(() => {
    if (!rawGeo || cities.length === 0) return null
    const match = matchByGeo(cities, rawGeo, {
      city: c => c.city,
      state: c => c.state,
      lat: c => c.latitude,
      lng: c => c.longitude,
    })
    return match ? { city: match.city, state: match.state } : null
  }, [rawGeo, cities])

  // DERIVED, never written: the old seed effect (hasAppliedDefaults ref +
  // onSeed → router.replace / setState) reconstructed the default via a
  // side-effect, which raced auth/profile timing and client-side navigation.
  // Deriving it makes those races structurally impossible — ineligibility
  // (favorites arriving, a URL selection, user interaction) nulls the value
  // on the same render.
  const appliedGeoDefault = eligible ? geoCityWithShows : null

  const notifyUserInteracted = useCallback(() => setUserInteracted(true), [])

  // Pending covers both ways the derivation can still be unknown: the viewer's
  // identity is unresolved (favourites may yet win), or an eligible anonymous
  // visitor's geo read has not answered. An ineligible settled visitor is not
  // pending: their null is final.
  const isResolving =
    authStatus === 'pending' ||
    (wantsVisitorGeo && visitorGeo === undefined)

  return { appliedGeoDefault, notifyUserInteracted, isResolving }
}

/**
 * True when the geo default is still the active selection (exactly the one
 * detected city, unchanged by the user) — drives whether the surface renders
 * the "(from your location) — change" chip. Extracted so all three surfaces
 * gate the chip identically.
 */
export function shouldShowGeoAffordance(
  appliedGeoDefault: CityState | null,
  selectedCities: CityState[],
): appliedGeoDefault is CityState {
  return (
    appliedGeoDefault !== null &&
    selectedCities.length === 1 &&
    citiesEqual(selectedCities, [appliedGeoDefault])
  )
}
