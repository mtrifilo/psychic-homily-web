/**
 * Letters Unicode does not decompose into a base letter and an accent, so
 * stripping accents leaves them as they are.
 */
const UNDECOMPOSED: Record<string, string> = {
  æ: 'ae',
  œ: 'oe',
  ø: 'o',
  ł: 'l',
  đ: 'd',
  ð: 'd',
  ħ: 'h',
  ı: 'i',
  ß: 'ss',
  þ: 'th',
}

/** Text without accents or case. */
export function foldLetters(text: string): string {
  return text
    .toLowerCase()
    .normalize('NFD')
    .replace(/\p{M}/gu, '')
    .replace(/[æœøłđðħıßþ]/g, letter => UNDECOMPOSED[letter])
}

/**
 * Text as a search field compares it: no accents, case or apostrophes, since a
 * keyboard types a straight apostrophe where a stored name may have a curly one.
 */
export function foldForSearch(text: string): string {
  return foldLetters(text).replace(/['’‘ʻʼ]/g, '')
}
