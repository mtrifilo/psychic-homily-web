/**
 * Field readers shared by the feed adapters: text cleanup, HTML entities,
 * clocks and prices. Each reader returns undefined for a value it cannot read
 * rather than guessing one.
 */

/** C0 and C1 controls: never part of a name, and unsafe on a terminal. */
const CONTROL = /[\u0000-\u001f\u007f-\u009f]/g;

/** Every run of Unicode whitespace, including the U+00A0 and U+202F feeds emit. */
const SPACE_RUN = /[\s\u00a0\u1680\u2000-\u200a\u202f\u205f\u3000\ufeff]+/g;

/** Trim, collapse whitespace to one space and drop control characters. */
export function cleanText(value: unknown): string {
  if (typeof value !== "string") return "";
  return value.replace(CONTROL, " ").replace(SPACE_RUN, " ").trim();
}

const NAMED_ENTITIES: Record<string, string> = {
  amp: "&",
  lt: "<",
  gt: ">",
  quot: '"',
  apos: "'",
  nbsp: " ",
  ndash: "\u2013",
  mdash: "\u2014",
  lsquo: "\u2018",
  rsquo: "\u2019",
  ldquo: "\u201c",
  rdquo: "\u201d",
  hellip: "\u2026",
};

/**
 * The entities for U+00C0 to U+00FF in code point order, the block that holds
 * the accented letters of names ("JOS&Eacute;"). These are case-sensitive:
 * &Eacute; and &eacute; are two letters.
 */
const LATIN_LETTER_ENTITIES = (
  "Agrave Aacute Acirc Atilde Auml Aring AElig Ccedil Egrave Eacute Ecirc Euml Igrave Iacute Icirc Iuml " +
  "ETH Ntilde Ograve Oacute Ocirc Otilde Ouml times Oslash Ugrave Uacute Ucirc Uuml Yacute THORN szlig " +
  "agrave aacute acirc atilde auml aring aelig ccedil egrave eacute ecirc euml igrave iacute icirc iuml " +
  "eth ntilde ograve oacute ocirc otilde ouml divide oslash ugrave uacute ucirc uuml yacute thorn yuml"
).split(" ");

const LATIN_LETTERS = new Map(LATIN_LETTER_ENTITIES.map((name, i) => [name, String.fromCharCode(0xc0 + i)]));

/**
 * Decode the HTML entities WordPress writes into REST titles (&#8211;, &#038;,
 * &amp;, &Eacute;). An entity this table does not know is left as written.
 */
export function decodeEntities(value: string): string {
  return value.replace(/&(#x[0-9a-f]+|#[0-9]+|[a-z]+);/gi, (whole, body: string) => {
    if (body[0] === "#") {
      const code = body[1] === "x" || body[1] === "X" ? parseInt(body.slice(2), 16) : parseInt(body.slice(1), 10);
      if (!Number.isFinite(code) || code <= 0 || code > 0x10ffff) return whole;
      return String.fromCodePoint(code);
    }
    return LATIN_LETTERS.get(body) ?? NAMED_ENTITIES[body.toLowerCase()] ?? whole;
  });
}

/** cleanText after decodeEntities. */
export function cleanHtmlText(value: unknown): string {
  return typeof value === "string" ? cleanText(decodeEntities(value)) : "";
}

const LOCAL_DATE_TIME = /^(\d{4}-\d{2}-\d{2})(?:[T ](\d{2}):(\d{2})(?::\d{2})?)?$/;

/** A feed's explicit "no date yet" (an AEG event prints eventDateTime "TBD"). */
const NOT_YET_DATED = /^(?:tbd|tba|to be (?:announced|determined))$/i;

/** Whether cleaned text is a feed's explicit "no date yet" ("TBD", "TBA", "To be announced"). */
export function isNotYetDated(text: string): boolean {
  return NOT_YET_DATED.test(text);
}

/**
 * Split a venue-local "YYYY-MM-DD", "YYYY-MM-DDTHH:MM[:SS]" or
 * "YYYY-MM-DD HH:MM[:SS]" into its day and its wall clock. A missing, empty
 * or "TBD" value has no day (null). A value of any other shape comes back
 * whole as `day` so the date check reports it.
 */
export function splitLocalDateTime(value: unknown): { day: string | null; clock?: string } {
  if (value === null || value === undefined) return { day: null };
  const text = cleanText(String(value));
  if (text === "" || NOT_YET_DATED.test(text)) return { day: null };
  const match = LOCAL_DATE_TIME.exec(text);
  if (!match) return { day: text };
  if (match[2] === undefined) return { day: match[1] };
  return { day: match[1], clock: twelveHourClock(Number(match[2]), Number(match[3])) };
}

/**
 * A 24-hour clock rendered as "7:30 PM". The batch's time reader refuses
 * hours 1 to 12 with no meridiem, so a feed's "19:30" or "13:00" is always
 * re-rendered rather than passed through. Undefined for an impossible clock.
 */
export function twelveHourClock(hour: number, minute: number): string | undefined {
  if (!Number.isInteger(hour) || !Number.isInteger(minute) || hour < 0 || hour > 23 || minute < 0 || minute > 59) {
    return undefined;
  }
  const meridiem = hour < 12 ? "AM" : "PM";
  const twelve = hour % 12 === 0 ? 12 : hour % 12;
  return `${twelve}:${String(minute).padStart(2, "0")} ${meridiem}`;
}

/**
 * A price above zero from "$25.00", "25.5" or 25. Zero is undefined, not
 * free: the feeds read here print "$0" as a placeholder for "no price set".
 */
export function positivePrice(value: unknown): number | undefined {
  let n: number;
  if (typeof value === "number") {
    n = value;
  } else if (typeof value === "string") {
    const match = /^\s*\$?\s*(\d+(?:\.\d+)?)\s*$/.exec(value);
    if (!match) return undefined;
    n = Number(match[1]);
  } else {
    return undefined;
  }
  return Number.isFinite(n) && n > 0 ? n : undefined;
}

/**
 * A feed's identifier for an event: a non-empty string (cleaned) or a
 * non-negative integer, as text. Undefined for anything else.
 */
export function feedId(value: unknown): string | undefined {
  if (typeof value === "number") return Number.isSafeInteger(value) && value >= 0 ? String(value) : undefined;
  const text = cleanText(value);
  return text === "" ? undefined : text;
}

/** An http(s) URL as written, or undefined. */
export function httpUrl(value: unknown): string | undefined {
  const text = cleanText(value);
  if (!/^https?:\/\//i.test(text)) return undefined;
  try {
    new URL(text);
  } catch {
    return undefined;
  }
  return text;
}

/** Names compared for equality: case, accents and spacing ignored. */
export function sameName(a: string, b: string): boolean {
  const key = (s: string) => cleanText(s).normalize("NFKD").replace(/\p{M}+/gu, "").toLowerCase();
  return key(a) === key(b);
}

/**
 * A source title worth keeping: present, and saying more than the first act's
 * name alone. Undefined otherwise, so a bare act name is not stored as a title.
 */
export function titleBeyondAct(title: string, firstAct: string | undefined): string | undefined {
  if (!title) return undefined;
  return firstAct !== undefined && sameName(title, firstAct) ? undefined : title;
}
