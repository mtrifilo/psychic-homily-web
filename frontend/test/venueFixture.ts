import type { VenueWithShowCount } from '@/features/venues/types'

/** Phoenix's city centroid, where a room with no street position is placed. */
export const PHOENIX_CENTROID = { latitude: 33.4484, longitude: -112.074 }

/**
 * One row of the venues list as the API serves it: a verified Phoenix room
 * with nothing booked, placed only at its city's centroid (no street
 * position) unless `overrides` say otherwise.
 */
export function venueFixture(
  id: number,
  overrides: Partial<VenueWithShowCount> = {},
): VenueWithShowCount {
  return {
    id,
    slug: `v-${id}`,
    name: `Venue ${id}`,
    city: 'Phoenix',
    state: 'AZ',
    address: '1 Main St',
    verified: true,
    upcoming_show_count: 0,
    ...PHOENIX_CENTROID,
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
    ...overrides,
  }
}
