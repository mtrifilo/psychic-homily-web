/**
 * The labels list's rules, kept apart from its components so each can be read
 * and tested without rendering a page.
 *
 * No directive: the server page imports the first-screen request, which reads
 * the default order from here.
 */

import type { CityState } from '@/components/filters/CityFilters'
import { formatCount } from '@/components/shared/paginationChrome'
import { formatLabelLocation, type LabelListItem, type LabelSort } from './types'

/** The orders of `/labels`, the default first, as the page words them. */
export const LABEL_ORDERS: ReadonlyArray<{ sort: LabelSort; text: string }> = [
  { sort: 'upcoming', text: 'Most upcoming shows' },
  { sort: 'name', text: 'A to Z' },
]

export const DEFAULT_LABEL_SORT: LabelSort = 'upcoming'

/** `raw` as an order the API accepts, or the default for any other value. */
export function parseLabelSort(raw: string | null): LabelSort {
  return LABEL_ORDERS.find(order => order.sort === raw)?.sort ?? DEFAULT_LABEL_SORT
}

/** The first page in an order. The default order is the bare address. */
export function labelOrderHref(sort: LabelSort): string {
  return sort === DEFAULT_LABEL_SORT ? '/labels' : `/labels?sort=${sort}`
}

/** "New York, NY · since 1989", either half alone, or null with neither. */
export function labelPlaceLine(
  label: Pick<LabelListItem, 'city' | 'state' | 'founded_year'>
): string | null {
  const parts = [
    formatLabelLocation(label),
    label.founded_year ? `since ${label.founded_year}` : null,
  ].filter(Boolean)
  return parts.length > 0 ? parts.join(' · ') : null
}

/** "3 near Chicago", or null when there is nothing to say. */
export function nearCountText(count: number, cities: CityState[]): string | null {
  if (count <= 0 || cities.length === 0) return null
  const where = cities.length === 1 ? cities[0].city : 'your cities'
  return `${formatCount(count)} near ${where}`
}
