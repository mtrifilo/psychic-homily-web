/**
 * How a refresh compares names. Two rules, for two questions:
 *  - nameKey: is this act on this bill? Loose on punctuation, because both
 *    sides are one venue's one night.
 *  - sameArtistName: is this stored artist the act? Strict, because a wrong
 *    answer puts the show on another artist's page.
 */
import { cleanText } from "../feeds/fields";
import { normalizeForComparison, similarityScore } from "../duplicates";

/** The score from which two names are close enough that a person has to say whether they are one act. */
export const NEAR_NAME_SCORE = 0.7;

/** Curly quotes made straight: feeds and stored names differ in them, artists do not. */
export function straightQuotes(name: string): string {
  return cleanText(name).replace(/[\u2018\u2019]/g, "'").replace(/[\u201c\u201d]/g, '"');
}

/** Case, accents, punctuation and spacing ignored, "&" read as "and". A name of only symbols keeps them. */
export function nameKey(name: string): string {
  const folded = straightQuotes(name).normalize("NFKD").replace(/\p{M}+/gu, "").toLowerCase();
  const words = folded.replace(/&/g, " and ").replace(/[^\p{L}\p{N}]+/gu, " ").trim();
  return words || folded.trim();
}

/** Whether two artist names are one name: only case, accents, spacing and quote style may differ. */
export function sameArtistName(a: string, b: string): boolean {
  return normalizeForComparison(straightQuotes(a)) === normalizeForComparison(straightQuotes(b));
}

/** How alike two artist names are, 0 to 1; 1 only when sameArtistName. */
export function artistNameScore(a: string, b: string): number {
  return similarityScore(straightQuotes(a), straightQuotes(b));
}

/** Shorter names turn up inside other names by chance. */
const MIN_CONTAINED_LENGTH = 5;

/** Whether `name` stands in `text` as whole words. Both are nameKeys. */
export function containsName(text: string, name: string): boolean {
  return name.length >= MIN_CONTAINED_LENGTH && ` ${text} `.includes(` ${name} `);
}

/** A name without the note in brackets a listing puts after it: "(solo)", "(full band)". */
function withoutNote(name: string): string {
  return name.replace(/\s*\([^()]*\)\s*$/, "");
}

/** The words of a bill that join its names. */
const JOINING_WORDS = /\b(?:and|with|the|x|feat|featuring)\b/g;

/** Whether `text` is nothing but these names run together: "A, B and C". */
export function onlyNames(text: string, names: string[]): boolean {
  let rest = ` ${nameKey(text)} `;
  let found = false;
  // Longest first, so that a name inside another one does not break it up.
  for (const key of names.map(nameKey).sort((a, b) => b.length - a.length)) {
    if (key === "" || !rest.includes(` ${key} `)) continue;
    found = true;
    rest = rest.replace(` ${key} `, "  ");
  }
  return found && rest.replace(JOINING_WORDS, " ").trim() === "";
}

/** Whether two different names may be one act: one holds the other, or they are nearly alike. */
export function nearName(a: string, b: string): boolean {
  const [x, y] = [nameKey(a), nameKey(b)];
  if (nameKey(withoutNote(a)) === nameKey(withoutNote(b))) return true;
  return containsName(x, y) || containsName(y, x) || artistNameScore(a, b) >= NEAR_NAME_SCORE;
}
