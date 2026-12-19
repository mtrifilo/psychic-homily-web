/**
 * Escapes the five HTML metacharacters (`&`, `<`, `>`, `"`, `'`) so a string
 * written into the page as HTML reads back as exactly the text it holds.
 *
 * The graph library's hover tips (float-tooltip, fed by force-graph's
 * `nodeLabel` and `linkLabel`) write any string they are given into the page
 * as HTML, and the names they show are contributor-editable. Every string
 * handed to those props passes through here, once: escaping an already
 * escaped string would show its entities as literal text.
 */
export function escapeHtml(s: string): string {
  return s
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}
