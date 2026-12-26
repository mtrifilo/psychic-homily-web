/**
 * Credits that stand for "no named artist". A placeholder never resolves by
 * name to an artist; a person may still pick the artist that carries the name.
 *
 * A copy of placeholderArtistNames in
 * backend/internal/services/catalog/placeholder_artist.go, held equal to it by
 * the test beside this file. Bills are not covered: a show act named "TBA"
 * still matches, as it does on the backend (FindOrCreateBillArtistTx).
 */
export const PLACEHOLDER_ARTIST_NAMES = [
  'various artists',
  'various',
  'v/a',
  'va',
  'unknown artist',
  'unknown',
  'TBA',
  'TBD',
  'untitled',
] as const

/** normalizeName in backend/internal/services/catalog/radio_matching.go. */
function normalizeArtistName(name: string): string {
  return name
    .normalize('NFKD')
    .replace(/\p{Mn}/gu, '')
    .normalize('NFC')
    .toLowerCase()
    .replace(/^[^\p{L}\p{Nd}]+|[^\p{L}\p{Nd}]+$/gu, '')
    .replace(/\s+/g, ' ')
}

const PLACEHOLDER_KEYS = new Set(PLACEHOLDER_ARTIST_NAMES.map(normalizeArtistName))

/** Whether the whole name is a placeholder credit. */
export function isPlaceholderArtistName(name: string): boolean {
  return PLACEHOLDER_KEYS.has(normalizeArtistName(name))
}
