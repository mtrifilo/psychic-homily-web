/**
 * IP-geolocation default-city decoder.
 *
 * Why this exists
 * ---------------
 * City filters need a sensible default for anonymous / first-visit users who
 * have no `favorite_cities`. A static Phoenix default wrong-foots the traveler
 * the feature targets, so the visitor's metro is derived from Vercel's edge
 * geo-IP headers and surfaced as an *overridable suggestion*, never a hard lock.
 *
 * Read path
 * ---------
 * The route handler `app/api/geo/route.ts` calls
 * `decodeGeoHeaders(request.headers)` and is fetched CLIENT-SIDE by
 * `useVisitorGeo`. The pages that consume the suggestion are ISR or static
 * (for example `/shows` and home) and must NOT read `next/headers`: doing so
 * opts the whole route into dynamic rendering and defeats ISR/static. A
 * separate route handler is inherently dynamic without touching the page's
 * cache mode. Making one of those pages read geo server-side would silently
 * un-ISR it; keep the client fetch.
 *
 * The decoded value is a SUGGESTION only: it is reconciled against PH's
 * has-shows data on the client (`useGeoDefaultCity` -> `geoCityWithShows`) and
 * only ever pre-selected as the canonical PH city, never the raw header
 * (injection-safe).
 *
 * Privacy
 * -------
 * City + region, plus the visitor's approximate IP-derived lat/long (used only
 * to pick the nearest has-shows city or scene and to aim the Atlas map). All read
 * transiently per request, never stored against an identity and never written
 * to a cookie. The decoded value flows to the client as a no-store JSON
 * response; the visitor's own browser keeps it in sessionStorage until the tab
 * closes, coordinates included.
 * The lat/long is the visitor's OWN coarse location, echoed only back to that
 * visitor through the `private, no-store` route, so there is no cross-visitor
 * exposure. The privacy policy (sections 2.3 and 3) discloses the location
 * lookup; it does not name the Atlas use.
 *
 * `decodeGeoHeaders` is pure (takes a `Headers`-like object) and imports no
 * server-only API, so it is safe to call from the edge route handler.
 */

import type { CityState } from '@/components/filters/CityFilters'

/**
 * A decoded geo suggestion: the visitor's `{city, state}` plus, when Vercel
 * supplies them, their approximate `{latitude, longitude}` (PSY-981).
 *
 * The coords drive the "nearest has-shows city" fallback: when the visitor's
 * exact city has no shows (e.g. Paradise Valley, AZ — a Phoenix suburb), the
 * client picks the geographically nearest has-shows city by haversine
 * (`useGeoDefaultCity`). They are OPTIONAL — some IPs/edge configs omit the
 * lat/long headers — and absence is graceful: the client falls back to exact
 * city-name matching, exactly as it did before PSY-981. The coords are never
 * seeded as a city; only the canonical PH `{city,state}` is (injection-safe).
 */
export interface GeoLocation extends CityState {
  latitude?: number
  longitude?: number
}

/** Vercel edge geo headers (lowercased — Next normalizes header keys). */
const HEADER_CITY = 'x-vercel-ip-city'
const HEADER_REGION = 'x-vercel-ip-country-region'
const HEADER_COUNTRY = 'x-vercel-ip-country'
const HEADER_LATITUDE = 'x-vercel-ip-latitude'
const HEADER_LONGITUDE = 'x-vercel-ip-longitude'

/**
 * Decode a `Headers`-like object carrying the Vercel edge geo headers into a
 * `{ city, state }` suggestion, or `null` when geo is unavailable / ambiguous.
 *
 * The edge route handler passes `request.headers`; anything with a
 * `.get(name) => string | null` shape works.
 *
 * This is a SUGGESTION only: it is NOT validated against PH's shows data
 * here (the edge has no cheap access to the cities-with-counts list). The
 * client (`useGeoDefaultCity`) reconciles it against `useShowCities` data and
 * only pre-selects it when the city actually has upcoming shows; otherwise it
 * falls back to "All cities". Keeping the has-shows check on the client reuses
 * PSY-840's existing data source instead of inventing a server lookup.
 *
 * Returns `null` (→ "All cities" fallback) when ANY of these hold:
 *   - the city header is missing or empty (no geo / proxy stripped it),
 *   - the region header is missing or empty (we need a state to match PH's
 *     city,state keying — a bare city is ambiguous),
 *   - the country is present and not US/CA (PH's city data is US/Canada
 *     state/province-keyed; a foreign region code can't match, and surfacing
 *     a foreign city we have no shows for is pointless — the client check
 *     would drop it anyway, so we short-circuit cheaply here).
 *
 * Header values are URL-encoded by Vercel (e.g. "S%C3%A3o%20Paulo"); we
 * decode them. A malformed encoding yields `null` rather than throwing.
 */
export function decodeGeoHeaders(
  headerList: { get(name: string): string | null },
): GeoLocation | null {
  const country = decodeHeader(headerList.get(HEADER_COUNTRY))
  // Vercel returns ISO 3166-1 alpha-2 country codes. PH's city data is keyed
  // by US state / Canadian province codes; only US/CA can match, so reject
  // anything else cheaply. An ABSENT country header (local dev, some edge
  // configs) is allowed through — the client has-shows check is the real gate.
  // The country gate is UNCHANGED by PSY-981's nearest-city work: non-US/CA
  // visitors still get no geo default (PH's show cities are US/CA only).
  if (country !== null && country !== 'US' && country !== 'CA') {
    return null
  }

  const city = decodeHeader(headerList.get(HEADER_CITY))
  const state = decodeHeader(headerList.get(HEADER_REGION))

  // Both halves are required — PH keys cities by (city, state), and the
  // `?cities=` wire format (cityParams.ts) drops any segment missing either
  // half. A bare city with no region is ambiguous → "All cities".
  if (!city || !state) {
    return null
  }

  // Visitor lat/long (PSY-981) for the nearest-has-shows-city fallback. These
  // headers are plain decimal strings (NOT URL-encoded like the city), and are
  // OPTIONAL — `parseCoordinate` returns undefined on a missing/unparseable/
  // out-of-range value, so the city/state suggestion still flows and the client
  // degrades to exact city-name matching. We only attach BOTH coords or
  // NEITHER: a lone latitude is useless for a distance calc and would only
  // invite a half-applied haversine bug downstream.
  const latitude = parseCoordinate(headerList.get(HEADER_LATITUDE), 90)
  const longitude = parseCoordinate(headerList.get(HEADER_LONGITUDE), 180)
  if (latitude !== undefined && longitude !== undefined) {
    return { city, state, latitude, longitude }
  }

  return { city, state }
}

/**
 * Decode a single URL-encoded header value, trimming whitespace. Returns
 * `null` for a missing, empty, or malformed-encoding value so callers can
 * treat "no usable value" uniformly (avoids the truthy-empty-string trap).
 */
function decodeHeader(raw: string | null): string | null {
  if (!raw) return null
  let decoded: string
  try {
    decoded = decodeURIComponent(raw)
  } catch {
    // Malformed percent-encoding — treat as no value rather than throwing.
    return null
  }
  const trimmed = decoded.trim()
  return trimmed === '' ? null : trimmed
}

/**
 * Parse a Vercel lat/long header into a finite number within ±`max` degrees,
 * else `undefined`. Defensive at the trust boundary: the value is a raw HTTP
 * header, so reject anything `Number()` can't turn into a real coordinate —
 * missing, empty, `NaN`/`Infinity` (Number('') is 0, hence the empty-string
 * guard), or out of the valid [-max, max] range. A bad value degrades to "no
 * coords" (exact-match fallback), never a wrong distance calculation.
 */
function parseCoordinate(raw: string | null, max: number): number | undefined {
  if (raw === null) return undefined
  const trimmed = raw.trim()
  if (trimmed === '') return undefined
  const value = Number(trimmed)
  if (!Number.isFinite(value)) return undefined
  if (value < -max || value > max) return undefined
  return value
}
