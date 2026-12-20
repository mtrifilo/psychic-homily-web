/**
 * Test helpers for the graph library's hover tip, shared by the canvas tests.
 *
 * force-graph resolves a node's tip as `accessorFn(nodeLabel)(node) || null`
 * (force-graph `dist/force-graph.mjs`, the `state.tooltip.content(...)` call in
 * its frame loop): a function is called with the node, a string names a field,
 * and the default `nodeLabel` is `'name'`. float-tooltip then writes a string
 * tip into the page as HTML. These helpers reproduce both steps so a test reads
 * what a visitor would see. Update them here, once, if either library changes
 * that rule.
 */

/**
 * The string the library hands its tooltip for `obj` (a node or a link), given
 * the canvas's `nodeLabel` or `linkLabel` prop as `accessor` (undefined when the
 * canvas sets none). The empty string is the library's "no tip".
 */
export function libraryTip(accessor: unknown, obj: object): string {
  const label = accessor ?? 'name'
  const value =
    typeof label === 'function'
      ? (label as (o: unknown) => unknown)(obj)
      : (obj as Record<string, unknown>)[String(label)]
  return value ? String(value) : ''
}

/**
 * The tip for the node with `id`, read off the props a test's stub captured
 * from the canvas: its `nodeLabel` and the `graphData` nodes it passed.
 */
export function libraryNodeTip(
  props: { nodeLabel?: unknown; graphData: { nodes: ReadonlyArray<{ id: number }> } },
  id: number,
): string {
  const node = props.graphData.nodes.find(n => n.id === id)
  if (!node) throw new Error(`node ${id} is not in the graphData handed to the library`)
  return libraryTip(props.nodeLabel, node)
}

/**
 * What the page shows once `html` is written into it as HTML: the visible text
 * and the number of elements it created. A template parses inertly, so nothing
 * in it loads or runs.
 */
export function parsedAsHtml(html: string): { text: string | null; elements: number } {
  const template = document.createElement('template')
  template.innerHTML = html
  return { text: template.content.textContent, elements: template.content.children.length }
}
