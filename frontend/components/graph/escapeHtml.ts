/**
 * Escapes the five HTML metacharacters (`&`, `<`, `>`, `"`, `'`) so a string
 * written into the page as HTML reads back as exactly the text it holds.
 *
 * The graph library's hover tips (float-tooltip, fed by force-graph's
 * `nodeLabel` and `linkLabel`) write any string they are given into the page
 * as HTML, and the names they show are contributor-editable. Every string
 * handed to those props passes through here, once: escaping an already
 * escaped string would show its entities as literal text. A canvas sets both
 * props, because when either is unset the library reads the object's `name`
 * field and writes it unescaped.
 */
export function escapeHtml(s: string): string {
  return s
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}
