/**
 * Festival-related TypeScript types
 *
 * These types match the backend API response structures
 * for festival endpoints.
 */

import type { operations } from '@/types/api'

/** The values `GET /festivals` accepts as its status filter. */
export type FestivalStatus = NonNullable<
  NonNullable<operations['get-festivals']['parameters']['query']>['status']
>

/** Labels for display */
export const FESTIVAL_STATUS_LABELS: Record<FestivalStatus, string> = {
  announced: 'Announced',
  confirmed: 'Confirmed',
  cancelled: 'Cancelled',
  completed: 'Completed',
}

/** All valid festival statuses for filter dropdowns */
export const FESTIVAL_STATUSES: FestivalStatus[] = [
  'announced',
  'confirmed',
  'cancelled',
  'completed',
]

/**
 * The status filter a page address asks for, or null for none. The API refuses
 * an unknown status, so an old or mistyped link must read as unfiltered.
 */
export function parseFestivalStatus(raw: string | null): FestivalStatus | null {
  return FESTIVAL_STATUSES.find(status => status === raw) ?? null
}

/** Badge variant mapping for festival statuses */
export function getFestivalStatusVariant(
  status: string
): 'default' | 'secondary' | 'destructive' | 'outline' {
  switch (status) {
    case 'confirmed':
      return 'default'
    case 'announced':
      return 'secondary'
    case 'cancelled':
      return 'destructive'
    case 'completed':
      return 'outline'
    default:
      return 'secondary'
  }
}

/**
 * Get a display label for a festival status
 */
export function getFestivalStatusLabel(status: string): string {
  return (
    FESTIVAL_STATUS_LABELS[status as FestivalStatus] ??
    status.charAt(0).toUpperCase() + status.slice(1)
  )
}

/**
 * What the source states about an act's place on the bill. `headliner` only
 * when the poster's top line, the festival's own lineup page top line, or a
 * source saying "headlined by" states it; `dj` / `host` when the source names
 * the act as one; everyone else is `not_stated` and keeps the source's order.
 */
export type BillingTier = 'headliner' | 'not_stated' | 'dj' | 'host'

/** Labels for display */
export const BILLING_TIER_LABELS: Record<BillingTier, string> = {
  headliner: 'Headliner',
  not_stated: 'Not stated',
  dj: 'DJ',
  host: 'Host',
}

/** All valid billing tiers for dropdowns */
export const BILLING_TIERS: BillingTier[] = [
  'headliner',
  'not_stated',
  'dj',
  'host',
]

/** Ordered billing tiers for display (alias for BILLING_TIERS) */
export const BILLING_TIER_ORDER = BILLING_TIERS

/** Whether `tier` is one of the levels a source can state. */
export function isBillingTier(tier: string): tier is BillingTier {
  return (BILLING_TIERS as string[]).includes(tier)
}

/**
 * The billing level to display for a stored value. Anything outside the
 * vocabulary (an old guessed level, or a value the API cannot rank) reads as
 * not stated, so the page never shows a level no source stated.
 */
export function displayBillingTier(tier: string | null | undefined): BillingTier {
  return tier && isBillingTier(tier) ? tier : 'not_stated'
}

/**
 * Get a display label for a billing tier
 */
export function getBillingTierLabel(tier: string): string {
  return BILLING_TIER_LABELS[displayBillingTier(tier)]
}

/**
 * The label of a level a source stated, or null when none did. Pages show only
 * stated facts, so a visitor never reads "Not stated"; admin forms, where the
 * value is being chosen, use {@link getBillingTierLabel}.
 */
export function getStatedLevelLabel(
  tier: string | null | undefined
): string | null {
  const level = displayBillingTier(tier)
  return level === 'not_stated' ? null : BILLING_TIER_LABELS[level]
}

/**
 * The sentence that says where a lineup's order comes from, or null for an
 * order this build cannot name: the page then says nothing rather than state
 * the wrong source. Headliners stand above an A to Z list, not in it, so a
 * lineup that has any says so.
 */
export function getLineupOrderLine(
  lineupOrder: string | null | undefined,
  hasHeadliner: boolean
): string | null {
  switch (lineupOrder) {
    case 'source':
      return 'Listed in poster order.'
    case 'set_time':
      return 'Listed by set time.'
    case 'unknown':
      return hasHeadliner
        ? 'Headliners as stated; everyone else A to Z, because the poster order is not known.'
        : 'Listed A to Z. The poster order is not known.'
    default:
      return null
  }
}

export interface FestivalSocial {
  instagram?: string | null
  facebook?: string | null
  twitter?: string | null
  youtube?: string | null
  spotify?: string | null
  website?: string | null
}

export interface FestivalDetail {
  id: number
  name: string
  slug: string
  series_slug: string
  edition_year: number
  description: string | null
  location_name: string | null
  city: string | null
  state: string | null
  country: string | null
  start_date: string
  end_date: string
  website: string | null
  ticket_url: string | null
  flyer_url: string | null
  status: string
  /**
   * The page that says the edition was cancelled. Set only with status
   * `cancelled`, and null there when none was recorded.
   */
  cancelled_source_url: string | null
  /**
   * The cancelled days, first day first, whether or not an act is dated to
   * them. Missing from a response cached before the API sent it.
   */
  cancelled_days?: FestivalCancelledDay[] | null
  social: FestivalSocial | null
  /** What the lineup's order means. Read through {@link getLineupOrderLine}. */
  lineup_order: string
  /** Artists on the lineup, cancelled ones included. */
  artist_count: number
  venue_count: number
  created_at: string
  updated_at: string
}

export interface FestivalCancelledDay {
  day_date: string
  /** The page that says the day was cancelled. */
  source_url: string
}

export interface FestivalListItem {
  id: number
  name: string
  slug: string
  series_slug: string
  edition_year: number
  city: string | null
  state: string | null
  start_date: string
  end_date: string
  status: string
  artist_count: number
  venue_count: number
}

export interface FestivalsListResponse {
  festivals: FestivalListItem[]
  /** Rows in this response. */
  count: number
  /** Festivals matching the filters, across every page. */
  total: number
}

/**
 * One lineup entry: an artist on one day. An artist who played several days has
 * one entry per day, so `artist_id` can repeat; `id` is the entry's own id.
 *
 * With `text_only` the act is not an artist (a comedian, a speaker): it has no
 * page, `artist_id` is null, and `artist_name` is shown without a link.
 */
export interface FestivalArtist {
  id: number
  artist_id: number | null
  artist_slug: string
  artist_name: string
  text_only: boolean
  /** What the source calls a text-only act, in its own words. */
  act_kind: string | null
  billing_tier: string
  position: number
  day_date: string | null
  stage: string | null
  set_time: string | null
  venue_id: number | null
  /** The act, its day or the whole edition was cancelled. */
  cancelled: boolean
  /**
   * The page that says this act was cancelled. Null does not mean it played:
   * its day or the edition may have been cancelled, which `cancelled` covers.
   */
  cancelled_source_url: string | null
}

export interface FestivalArtistsResponse {
  artists: FestivalArtist[]
  count: number
}

export interface FestivalVenue {
  id: number
  venue_id: number
  venue_name: string
  venue_slug: string
  city: string
  state: string
  is_primary: boolean
}

export interface FestivalVenuesResponse {
  venues: FestivalVenue[]
  count: number
}

export interface ArtistFestivalListItem extends FestivalListItem {
  billing_tier: string
  day_date: string | null
  stage: string | null
}

export interface ArtistFestivalsResponse {
  festivals: ArtistFestivalListItem[]
  count: number
}

/**
 * Format a festival's location string
 */
export function formatFestivalLocation(festival: {
  location_name?: string | null
  city: string | null
  state: string | null
}): string | null {
  const parts: string[] = []
  if (festival.location_name) parts.push(festival.location_name)
  if (festival.city && festival.state) {
    parts.push(`${festival.city}, ${festival.state}`)
  } else if (festival.city) {
    parts.push(festival.city)
  } else if (festival.state) {
    parts.push(festival.state)
  }
  return parts.length > 0 ? parts.join(' · ') : null
}

/** Whether a day is before or after a festival's dates. All are YYYY-MM-DD, whose text order is date order. */
export function isOutsideFestivalDates(
  day: string,
  festival: { start_date: string; end_date: string }
): boolean {
  return day < festival.start_date || day > festival.end_date
}

/**
 * Format festival date range for display
 */
export function formatFestivalDateRange(startDate: string, endDate: string): string {
  const start = new Date(startDate + 'T00:00:00')
  const end = new Date(endDate + 'T00:00:00')

  const startMonth = start.toLocaleDateString('en-US', { month: 'short' })
  const startDay = start.getDate()
  const endMonth = end.toLocaleDateString('en-US', { month: 'short' })
  const endDay = end.getDate()
  const year = start.getFullYear()

  if (startDate === endDate) {
    return `${startMonth} ${startDay}, ${year}`
  }

  if (startMonth === endMonth) {
    return `${startMonth} ${startDay}–${endDay}, ${year}`
  }

  return `${startMonth} ${startDay} – ${endMonth} ${endDay}, ${year}`
}

/** A festival day as a heading: "Friday, June 13". */
export function formatFestivalDay(dateStr: string): string {
  const date = new Date(dateStr + 'T00:00:00')
  return date.toLocaleDateString('en-US', {
    weekday: 'long',
    month: 'long',
    day: 'numeric',
  })
}

/** Alias for backward compatibility */
export const formatFestivalDates = formatFestivalDateRange

// ──────────────────────────────────────────────
// Festival Intelligence types
// ──────────────────────────────────────────────

export interface FestivalSummary {
  id: number
  name: string
  slug: string
  series_slug: string
  edition_year: number
  city: string | null
  state: string | null
}

export interface ArtistSummary {
  id: number
  name: string
  slug: string
}

export interface SharedArtist {
  artist_id: number
  name: string
  slug: string
  tier_at_source: string
  tier_at_target: string
}

export interface SimilarFestival {
  festival: FestivalSummary
  shared_artist_count: number
  jaccard: number
  weighted_score: number
  top_shared: SharedArtist[]
}

export interface SimilarFestivalsResponse {
  similar: SimilarFestival[]
}

export interface TrajectoryEntry {
  festival_name: string
  festival_slug: string
  year: number
  tier: string
  /** Every day the artist was announced for was cancelled. */
  cancelled: boolean
}

export interface ArtistTrajectory {
  artist: ArtistSummary
  appearances: TrajectoryEntry[]
  best_tier: string
  /** Appearances that were not cancelled. */
  total_appearances: number
  /** Appearances that were; not in the total. */
  cancelled_count: number
}

export interface SeriesEdition {
  festival_id: number
  name: string
  slug: string
  year: number
  artist_count: number
  /** The edition was cancelled, so it is compared with nothing. */
  cancelled: boolean
}

export interface ReturningArtist {
  artist: ArtistSummary
  years: number[]
  tiers: Record<string, string>
}

export interface SeriesNewcomer {
  artist: ArtistSummary
  tier: string
}

export interface SeriesComparison {
  series_slug: string
  editions: SeriesEdition[]
  /**
   * The year the newcomers, retention and growth are about: the latest whose
   * edition was not cancelled. Null when there was no earlier one to compare
   * it with, and those figures then mean nothing.
   */
  compared_year: number | null
  returning_artists: ReturningArtist[]
  newcomers: SeriesNewcomer[]
  retention_rate: number
  lineup_growth: number
}

