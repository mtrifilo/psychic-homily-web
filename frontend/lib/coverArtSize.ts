/** The square thumbnails the Cover Art Archive serves next to each original. */
const ARCHIVE_SIZES = [250, 500, 1200] as const

const ARCHIVE_ORIGINAL =
  /^https:\/\/coverartarchive\.org\/(?:release|release-group)\/[^/?#]+\/front$/

/** Phones and most laptops draw at least two image pixels per CSS pixel. */
const PIXEL_DENSITY = 2

/**
 * The address to load for a release cover drawn `drawnPx` CSS pixels wide.
 *
 * A stored Cover Art Archive address is the original upload, which can be
 * several megabytes. This returns the smallest archive thumbnail that is sharp
 * on a 2x screen, or the largest one when none is big enough. The archive does
 * not enlarge a small original.
 *
 * Every other address comes back unchanged. Discogs addresses are signed, so
 * an edited one would stop working.
 *
 * For drawing only. Structured data, share cards and edit forms use the stored
 * address.
 */
export function coverArtUrlForSize(storedUrl: string, drawnPx: number): string {
  if (!ARCHIVE_ORIGINAL.test(storedUrl)) return storedUrl
  const size =
    ARCHIVE_SIZES.find(candidate => candidate >= drawnPx * PIXEL_DENSITY) ??
    ARCHIVE_SIZES[ARCHIVE_SIZES.length - 1]
  return `${storedUrl}-${size}`
}
