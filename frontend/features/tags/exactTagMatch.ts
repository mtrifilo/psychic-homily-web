import type { TagListItem } from './types'

/**
 * The characters the server ignores when it decides two spellings are the same
 * tag: whitespace, ASCII punctuation, and typographic quotes, dashes and
 * spaces. Must stay the same set as `tagTextIgnored` in the backend's
 * tag_search.go.
 */
const IGNORED_IN_TAG_TEXT =
  /[ \t\r\n!-/:-@[-`{-~\u00a0\u2010-\u2014\u2018\u2019\u201c\u201d]/g

function foldTagText(text: string): string {
  return text.toLowerCase().replace(IGNORED_IN_TAG_TEXT, '')
}

/**
 * The tag the typed text names, whether by its name or by the alias the search
 * credited, or undefined when it only partly matches. A name as typed wins over
 * another spelling of a name, which wins over an alias.
 *
 * It can see an alias only where the search credits one, and the search does
 * not when the tag's own name also contains the text: "electro" typed for
 * "electronic" with that alias reads here as a partial match.
 *
 * Text that folds to fewer than two characters is compared as typed: "c++" is
 * not the tag "c".
 */
export function findExactTag(
  typed: string,
  tags: readonly TagListItem[]
): TagListItem | undefined {
  const raw = typed.trim().toLowerCase()
  if (!raw) return undefined
  const folded = foldTagText(raw)
  const isTyped = (text: string) => text.toLowerCase() === raw
  const isSameTag = (text: string) =>
    isTyped(text) || ([...folded].length >= 2 && foldTagText(text) === folded)

  return (
    tags.find(tag => isTyped(tag.name)) ??
    tags.find(tag => isSameTag(tag.name)) ??
    tags.find(
      tag => tag.matched_via_alias && isSameTag(tag.matched_via_alias)
    )
  )
}
