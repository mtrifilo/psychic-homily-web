/**
 * The arithmetic of a list that shows a short summary, then opens in place a
 * page at a time ("Show all N", "Show next N").
 */

/** Rows per page once a list has been opened in place (the endpoints' cap). */
export const EXPANDED_PAGE_SIZE = 100

/**
 * The offset of the page after the one read at `lastOffset`, or undefined when
 * the list ends there. The `getNextPageParam` of an opened list's query.
 */
export function nextPageOffset(lastOffset: number, latestTotal: number): number | undefined {
  const next = lastOffset + EXPANDED_PAGE_SIZE
  return next < latestTotal ? next : undefined
}

/**
 * How many rows the next page of an opened list will bring: the latest total
 * less what the pages so far asked for, at most one page. Counted from the
 * server's paging, not from the rows on screen, which drop repeats.
 */
export function nextPageCount(loadedPages: number, latestTotal: number): number {
  return Math.min(EXPANDED_PAGE_SIZE, Math.max(latestTotal - loadedPages * EXPANDED_PAGE_SIZE, 0))
}

/**
 * Concatenates pages of rows, keeping the first copy of each key.
 *
 * A paged read's order can move between two requests (a show is booked, a play
 * is imported), so a row can come back on a later page.
 */
export function uniqueBy<T, K>(
  pages: ReadonlyArray<ReadonlyArray<T> | null | undefined>,
  keyOf: (row: T) => K,
  alreadyShown: ReadonlySet<K> = new Set()
): T[] {
  const seen = new Set(alreadyShown)
  const rows: T[] = []
  for (const page of pages) {
    for (const row of page ?? []) {
      const key = keyOf(row)
      if (seen.has(key)) continue
      seen.add(key)
      rows.push(row)
    }
  }
  return rows
}

/** `uniqueBy` for rows keyed by their own `id`. */
export function uniqueById<T extends { id: number }>(
  pages: ReadonlyArray<ReadonlyArray<T> | null | undefined>,
  alreadyShown?: ReadonlySet<number>
): T[] {
  return uniqueBy(pages, row => row.id, alreadyShown)
}

export function pluralize(count: number, one: string, many: string): string {
  return `${count.toLocaleString('en-US')} ${count === 1 ? one : many}`
}
