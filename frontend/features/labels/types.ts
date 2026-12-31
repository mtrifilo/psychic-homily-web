/**
 * Label-related TypeScript types
 *
 * These types match the backend API response structures
 * for label endpoints.
 */

import type { components, operations } from '@/types/api'

// The label page's paged reads, straight from the generated contract so a
// backend field change is a compile error here.
export type LabelRosterPage = components['schemas']['GetLabelRosterResponseBody']
export type LabelRosterArtist = components['schemas']['LabelArtistResponse']
export type LabelPlayerArtist = components['schemas']['LabelPlayerArtist']
export type LabelCatalogPage = components['schemas']['GetLabelCatalogResponseBody']
export type LabelCatalogRelease = components['schemas']['LabelReleaseResponse']
export type LabelShowsPage = components['schemas']['GetLabelShowsResponseBody']
export type LabelTouring = components['schemas']['GetLabelTouringArtistsResponseBody']
export type LabelTouringArtist = components['schemas']['LabelTouringArtist']
export type LabelProfile = components['schemas']['LabelProfile']
export type LabelBasedInCity = components['schemas']['LabelBasedInCity']
export type LabelMate = components['schemas']['LabelMate']
export type LabelShow = components['schemas']['ShowResponse']

/** The values `GET /labels` accepts as its status filter. */
export type LabelStatus = NonNullable<
  NonNullable<operations['get-labels']['parameters']['query']>['status']
>

/** The orders `GET /labels` accepts. */
export type LabelSort = NonNullable<
  NonNullable<operations['get-labels']['parameters']['query']>['sort']
>

export type LabelNearCounts = components['schemas']['GetLabelNearShowCountsResponseBody']

/** Labels for display */
export const LABEL_STATUS_LABELS: Record<LabelStatus, string> = {
  active: 'Active',
  inactive: 'Inactive',
  defunct: 'Defunct',
}

/** All valid label statuses for filter dropdowns */
export const LABEL_STATUSES: LabelStatus[] = ['active', 'inactive', 'defunct']

/** `raw` as a status the API's filter accepts, or null for any other value. */
export function parseLabelStatus(raw: string | null): LabelStatus | null {
  return LABEL_STATUSES.find(status => status === raw) ?? null
}

/** Badge variant mapping for label statuses */
export function getLabelStatusVariant(
  status: string
): 'default' | 'secondary' | 'destructive' | 'outline' {
  switch (status) {
    case 'active':
      return 'default'
    case 'inactive':
      return 'secondary'
    case 'defunct':
      return 'outline'
    default:
      return 'secondary'
  }
}

export interface LabelSocial {
  instagram: string | null
  facebook: string | null
  twitter: string | null
  youtube: string | null
  spotify: string | null
  soundcloud: string | null
  bandcamp: string | null
  website: string | null
}

export interface LabelDetail {
  id: number
  name: string
  slug: string
  city: string | null
  state: string | null
  country: string | null
  founded_year: number | null
  status: string
  description: string | null
  /** Optional label logo URL (PSY-521). */
  image_url?: string | null
  social: LabelSocial
  artist_count: number
  release_count: number
  created_at: string
  updated_at: string
}

export interface LabelListItem {
  id: number
  name: string
  slug: string
  city: string | null
  state: string | null
  founded_year: number | null
  status: string
  artist_count: number
  release_count: number
  /** With `include_upcoming` only: the total on the label's own page. */
  upcoming_show_count?: number
  /**
   * With `include_upcoming` only, at most three: the ones playing soonest, or
   * the first by name for a label with no upcoming shows.
   */
  artists?: LabelArtist[]
}

export interface LabelSearchResponse {
  labels: LabelListItem[]
  /** Rows in this response. */
  count: number
}

export interface LabelsListResponse extends LabelSearchResponse {
  /** Labels matching the filters, across every page. */
  total: number
}

/** Simplified label info for artist labels endpoint */
export interface ArtistLabel {
  id: number
  name: string
  slug: string
  city: string | null
  state: string | null
}

export interface ArtistLabelsResponse {
  labels: ArtistLabel[]
  count: number
}

export interface LabelArtist {
  id: number
  slug: string
  name: string
}

export interface LabelArtistsResponse {
  artists: LabelArtist[]
}

export interface LabelRelease {
  id: number
  title: string
  slug: string
  release_type: string
  release_year: number | null
  cover_art_url: string | null
  catalog_number: string | null
}

export interface LabelReleasesResponse {
  releases: LabelRelease[]
}

/**
 * Get a display label for a label status
 */
export function getLabelStatusLabel(status: string): string {
  return LABEL_STATUS_LABELS[status as LabelStatus] ?? status.charAt(0).toUpperCase() + status.slice(1)
}

/**
 * Format a label's location string
 */
export function formatLabelLocation(label: { city: string | null; state: string | null }): string | null {
  if (label.city && label.state) return `${label.city}, ${label.state}`
  if (label.city) return label.city
  if (label.state) return label.state
  return null
}
