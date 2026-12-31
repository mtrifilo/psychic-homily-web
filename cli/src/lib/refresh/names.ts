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

/** Format characters that show nothing (zero-width spaces, direction marks), except the two joiners some scripts need. */
const INVISIBLE = /[^\P{Cf}\u200c\u200d]/gu;

/** A name as it may be stored: straight quotes and nothing invisible, so that it equals the name it looks like. */
export function plainName(name: string): string {
  return cleanText(name.replace(INVISIBLE, "")).replace(/[\u2018\u2019]/g, "'").replace(/[\u201c\u201d]/g, '"');
}

/** Case, accents, punctuation and spacing ignored, "&" read as "and". A name of only symbols keeps them. */
export function nameKey(name: string): string {
  const folded = plainName(name).normalize("NFKD").replace(/\p{M}+/gu, "").toLowerCase();
  const words = folded.replace(/&/g, " and ").replace(/[^\p{L}\p{N}]+/gu, " ").trim();
  return words || folded.trim();
}

/** Whether two artist names are one name: only case, accents, spacing and quote style may differ. */
export function sameArtistName(a: string, b: string): boolean {
  return normalizeForComparison(plainName(a)) === normalizeForComparison(plainName(b));
}

/** How alike two artist names are, 0 to 1; 1 only when sameArtistName. */
export function artistNameScore(a: string, b: string): number {
  return similarityScore(plainName(a), plainName(b));
}

/** Shorter names turn up inside other names by chance. */
const MIN_CONTAINED_LENGTH = 5;

/** Whether `name` stands in `text` as whole words. Both are nameKeys. */
export function containsName(text: string, name: string): boolean {
  return name.length >= MIN_CONTAINED_LENGTH && ` ${text} `.includes(` ${name} `);
}

/** A name without the note in brackets a listing puts after it: "(solo)", "(full band)". */
function withoutNote(name: string): string {
  return name.replace(/\s*\([^()]*\)\s*$/, "") || name;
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

/** nameKey without a leading "the". */
function keyWithoutThe(name: string): string {
  return nameKey(name).replace(/^the (?=.)/, "");
}

/** Whether two credits are one name. A note in brackets counts: "Nirvana (UK)" is not "Nirvana". */
export function sameCreditName(a: string, b: string): boolean {
  return keyWithoutThe(a) === keyWithoutThe(b);
}

/** Whether two names on one night's bills are one act: a note in brackets and a leading "The" may differ too. */
export function sameOnBill(a: string, b: string): boolean {
  return sameCreditName(withoutNote(a), withoutNote(b));
}

/** What joins two acts in one string, and also stands in plenty of band names. */
const JOINED_NAMES = /,\s|\s(?:and|&|\+|x|with)\s/i;

export function mayJoinActs(name: string): boolean {
  return JOINED_NAMES.test(name);
}

/** Whether `name` is one of the pieces `text` joins. Not merely words in it: "Low" is not in "Low Cut Connie". */
export function joinsName(text: string, name: string): boolean {
  return text.split(new RegExp(JOINED_NAMES, "gi")).some((piece) => sameOnBill(piece, name));
}

/** "The Owls" and "Owls", "M.I.A." and "MIA": one key once a leading "the" and all spaces are gone. */
function tightKey(name: string): string {
  return keyWithoutThe(withoutNote(name)).replace(/ /g, "");
}

/**
 * The other spelling of initials: "M.I.A." for "MIA", and the reverse, or null.
 * The artist search compares runs of letters, so neither spelling finds the other.
 */
export function initialsVariant(name: string): string | null {
  if (/^\p{L}(?:[. ]+\p{L})+\.?$/u.test(name)) return name.replace(/[. ]/g, "");
  return /^\p{Lu}{2,5}$/u.test(name) ? `${[...name].join(".")}.` : null;
}

/** Whether two different names may be one act: one holds the other, or they are nearly alike. */
export function nearName(a: string, b: string): boolean {
  const [x, y] = [nameKey(a), nameKey(b)];
  if (tightKey(a) === tightKey(b)) return true;
  return containsName(x, y) || containsName(y, x) || artistNameScore(a, b) >= NEAR_NAME_SCORE;
}
