/**
 * The buttons under `root` that an `aria-label`, or else the visible text
 * without a bracket link's brackets, names `name`.
 *
 * For lists of a hundred rows: `getByRole` works out the visibility and the
 * accessible name of every element, on every try of a `waitFor`, which takes
 * seconds on a slow runner. It proves more, so a test of such a list asks for
 * each control by role once, while the list is short.
 */
export function buttonsNamed(root: ParentNode, name: string): HTMLButtonElement[] {
  return [...root.querySelectorAll('button')].filter(button => {
    const label = button.getAttribute('aria-label') ?? button.textContent ?? ''
    return label.replace(/^\[|\]$/g, '').trim() === name
  })
}
