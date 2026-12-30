/**
 * Focuses the first control in a list's row, where a keyboard user goes on
 * after a control under the list revealed that row. The page does not scroll:
 * the row appeared where the control was.
 */
export function focusListRow(list: HTMLElement | null, index: number): void {
  list?.children[index]?.querySelector<HTMLElement>('a[href], button')?.focus({ preventScroll: true })
}
