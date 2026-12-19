// One edit to a bar's list of shortcut ids. Each returns a new list and
// leaves its argument alone; a list is never left with a repeated id.

/** Which way an arrow moves a tab or link along its bar. */
export type MoveDirection = 'left' | 'right'

/**
 * `ids` with the slot at `index` showing `id`. An id that is already on the
 * bar trades places with the slot's own, so the bar keeps every page it had.
 */
export function withSlotChanged(ids: readonly string[], index: number, id: string): string[] {
  const next = [...ids]
  const from = ids.indexOf(id)
  if (from >= 0) next[from] = ids[index]
  next[index] = id
  return next
}

/** `ids` with the slot at `index` one place to the left or right. Unchanged at the end of the bar. */
export function withSlotMoved(
  ids: readonly string[],
  index: number,
  direction: MoveDirection
): string[] {
  const to = direction === 'left' ? index - 1 : index + 1
  const next = [...ids]
  if (to < 0 || to >= ids.length) return next
  ;[next[index], next[to]] = [next[to], next[index]]
  return next
}

/** `ids` without the slot at `index`. */
export function withSlotRemoved(ids: readonly string[], index: number): string[] {
  return ids.filter((_, at) => at !== index)
}
