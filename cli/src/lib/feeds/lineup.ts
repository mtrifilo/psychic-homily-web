/**
 * Reading acts out of a billing string, by the recorded rule: split a bill only
 * where the source lists acts separately ("w/", "with", a spaced slash, "//"),
 * and never on "and", "&" or a comma. A comma list is split only by an adapter
 * whose feed documents the comma as its own act separator.
 *
 * A spaced dash or ": " starts a subtitle (a tour or show name), not another
 * act: recorded feeds print "MICKY DOLENZ <en dash> 60 Years Of The Monkees"
 * and "THE HIGH KINGS <en dash> The Power Of The People <en dash> Tour 2027".
 * So an en dash list is not split here; a feed that lists acts that way needs
 * its own adapter rule.
 */
import { cleanText, sameName } from "./fields";
import type { FeedAct } from "./types";

/** Where an act sits in the billing string. */
export type BillRole = "lead" | "support" | "special_guest";

export interface BillPart {
  name: string;
  role: BillRole;
}

const SUBTITLE_START = /\s[-\u2013\u2014]\s|:\s/;
const SEGMENT_SEPARATOR = /\s*\/\/\s*|\s+\/\s+/;
/**
 * "w/", "with", and an "& special guest" / "and special guest" that names the
 * next act as a guest. The lookahead keeps the guest marker on the next piece,
 * where SPECIAL_GUEST reads it. A bare "&" or "and" never separates.
 */
const WITH_SEPARATOR = /\s+w\/\s*|\s+with\s+|\s+(?=(?:&|and)\s+special\s+guests?\b)/i;
const LEADING_WITH = /^(?:w\/\s*|with\s+)/i;
const SPECIAL_GUEST = /^(?:(?:&|and)\s+)?special\s+guests?\b\s*:?\s*/i;
/** "An Evening with X" names X; "An Evening" is not an act. */
const EVENING_WITH = /^(?:an\s+)?evening\s+with\s+/i;

/** The billing text before its subtitle, if it has one. */
export function textBeforeSubtitle(text: string): string {
  const cleaned = cleanText(text);
  const match = SUBTITLE_START.exec(cleaned);
  return (match ? cleaned.slice(0, match.index) : cleaned).trim();
}

/**
 * A support line with its leading "with" / "w/" and "special guest(s):"
 * markers removed, and whether a guest marker was there.
 */
export function readSupportLine(text: string): { body: string; specialGuest: boolean } {
  const unwith = cleanText(text).replace(LEADING_WITH, "");
  const specialGuest = SPECIAL_GUEST.test(unwith);
  return { body: cleanText(unwith.replace(SPECIAL_GUEST, "")), specialGuest };
}

/**
 * Split one billing string into acts. The first act of each slash segment is a
 * "lead"; acts after "with" are "support", or "special_guest" where the text
 * says so. Empty pieces are dropped and repeated names kept once.
 */
export function splitBill(text: string): BillPart[] {
  const parts: BillPart[] = [];
  const whole = cleanText(text).replace(EVENING_WITH, "");
  for (const segment of whole.split(SEGMENT_SEPARATOR)) {
    const pieces = segment.replace(LEADING_WITH, "").split(WITH_SEPARATOR);
    pieces.forEach((piece, index) => {
      const special = SPECIAL_GUEST.test(piece);
      const name = cleanText(piece.replace(SPECIAL_GUEST, ""));
      if (name === "") return;
      const role: BillRole = special ? "special_guest" : index === 0 ? "lead" : "support";
      parts.push({ name, role });
    });
  }
  return dedupeParts(parts);
}

/**
 * The bill of an event whose source gives nothing but a title: the text before
 * its subtitle, split by the rule above. No slot is stated except a printed
 * "special guest". Empty when the title names nobody.
 */
export function titleActs(title: string): FeedAct[] {
  return splitBill(textBeforeSubtitle(title)).map((part) =>
    part.role === "special_guest" ? { name: part.name, setType: "special_guest" } : { name: part.name },
  );
}

/** Keep the first of any acts whose names are the same. */
export function dedupeParts(parts: BillPart[]): BillPart[] {
  const kept: BillPart[] = [];
  for (const part of parts) {
    if (!kept.some((k) => sameName(k.name, part.name))) kept.push(part);
  }
  return kept;
}
