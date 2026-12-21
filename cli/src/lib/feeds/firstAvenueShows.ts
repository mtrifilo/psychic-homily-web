/**
 * first-avenue-shows: First Avenue's month calendar,
 * first-avenue.com/shows/?start_date=YYYYMMDD, one server-rendered HTML page
 * a month. One calendar lists every room First Avenue books (its own clubs
 * and partner rooms), so each venue's recipe names its room in room_name.
 * The kind names the site, not a platform: the markup and the page checks
 * below belong to this one custom WordPress theme, which no other registered
 * venue shares.
 *
 * Requests: every request is the recipe URL's origin and path (with a
 * trailing slash) and only start_date, whatever else the recipe wrote, so all
 * of the site's rooms make the same requests and share them in a run.
 *
 * Paging: the walk starts at the run date's month (start_date set to its
 * first day, whatever the recipe wrote there) and asks for each next month
 * while that month starts before the run's date bound. Every page links a
 * next month, even far past the last show, so the bound is the only stop.
 *
 * Page checks: the page's "Viewing N shows in <Month> <YYYY>" heading must
 * name the month the URL asked for (a site that ignored start_date would
 * otherwise serve one month on every page), and the page must carry exactly
 * N show cards (a markup change that hides or splits cards fails instead of
 * dropping shows).
 *
 * Fields read from each div.show_list_item card:
 *  - id="post-<id>": the event's key in the stored event list.
 *  - .month and .day ("Dec", "1"): the day. The card states no year; it is
 *    the page month's year, which is right only because a card printing
 *    another month is left out (the live pages print none): that month's own
 *    page lists it, and reading it twice would store the show twice. The
 *    /event/YYYY-MM-<slug>/ link is not read: a rescheduled show keeps its
 *    original slug.
 *  - .venue_name: the room. Each card prints its date and label twice (phone
 *    and desktop markup); the first is read.
 *  - the h4 headline: the title, and the bill (below). First Avenue prints its
 *    subtitle dash as U+23E4.
 *  - the h5 support line ("<em>with</em> A, B <em>and</em> C"): support acts.
 *  - a status badge reading Cancelled or Postponed: the feed's own exclusion.
 *    Its class does not say which (a cancelled show carries badge-sold-out).
 *    This is the one field no check guards: a badge the reader stops finding
 *    lists a cancelled show as on.
 *
 * Bill: the feed sets the "and" of a list in <em>, apart from an "and" or "&"
 * inside a name, so a marked "and" (or a trailing marked "and more!", which
 * is not an act) separates acts and makes its line a comma list. A line with
 * neither is never split at a comma ("Black Country, New Road"); a comma
 * inside a name on a list line is still split, which the markup cannot tell
 * apart. Other words the feed marks are labels, not names:
 *  - headline: the subtitle is cut from the whole line before it is split. A
 *    leading label presents the act ("<em>X presents</em> Nutcracker") and is
 *    dropped; a later one ends the act's name ("A <em>ft.</em> B" reads A).
 *  - support line: a leading "with" is dropped. A special guest label makes
 *    its piece and every later piece special guests. A label ending in "from"
 *    or "by" credits a non-act ("<em>lights from</em> ...") and drops its
 *    piece. "featuring" (or "feat.", "ft.") is dropped; any other label stays
 *    part of the name ("<em>DJ</em> Shane").
 *
 * Not read: the h6 tagline (it mixes tour names with house marks such as
 * "Local Show"); the "Buy Tickets" link, which the site removes once a show
 * has passed, so reading it would change a show's hash on its own day; and
 * doors, show time, price and age, which the month page does not print.
 */
import { cleanHtmlText, feedId, titleBeyondAct } from "./fields";
import { dedupeParts, splitBill, textBeforeSubtitle, type BillPart } from "./lineup";
import { FeedError, type ContextFeedAdapter, type FeedAct, type FeedEvent, type FeedPage, type FeedPageContext, type Recipe } from "./types";

const KIND = "first-avenue-shows";

const MONTH_NAMES = [
  "january",
  "february",
  "march",
  "april",
  "may",
  "june",
  "july",
  "august",
  "september",
  "october",
  "november",
  "december",
];

/** A calendar month; month is 1 to 12. */
interface Month {
  year: number;
  month: number;
}

export const firstAvenueShowsAdapter: ContextFeedAdapter = {
  kind: KIND,
  firstUrl(recipe: Recipe, runDate: string): string {
    return withStartDate(canonicalShowsUrl(recipe.url), { year: Number(runDate.slice(0, 4)), month: Number(runDate.slice(5, 7)) });
  },
  parsePage(body: string, context: FeedPageContext): FeedPage {
    const requested = requestedMonth(context.url);
    const stated = statedMonth(body);
    if (stated.year !== requested.year || stated.month !== requested.month) {
      throw new FeedError(
        `${KIND}: the page shows ${monthLabel(stated)}, not the requested ${monthLabel(requested)}`,
      );
    }
    const cards = showCards(body);
    if (cards.length !== stated.count) {
      throw new FeedError(`${KIND}: the page says it shows ${stated.count} shows but carries ${cards.length} show cards`);
    }
    const events = cards.map((card) => toEvent(card, requested)).filter((event) => !inOtherMonth(event.date, requested));
    const page: FeedPage = { events };
    const next = followingMonth(requested);
    if (firstDay(next) < context.window.boundDay) page.nextUrl = withStartDate(context.url, next);
    return page;
  },
};

// --- Months and URLs ---

/** The recipe URL's origin and path, the path ending in one slash, with no query or fragment. */
function canonicalShowsUrl(url: string): string {
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    throw new FeedError(`${KIND}: the recipe URL is not a valid URL`);
  }
  return `${parsed.origin}${parsed.pathname.replace(/\/*$/, "/")}`;
}

/** The URL with its start_date set to the month's first day; every other part is kept. */
function withStartDate(url: string, month: Month): string {
  const parsed = new URL(url);
  parsed.searchParams.set("start_date", firstDay(month).replaceAll("-", ""));
  return parsed.toString();
}

/** The month the answered URL's start_date (YYYYMMDD) asks for. */
function requestedMonth(url: string): Month {
  const match = /^(\d{4})(\d{2})\d{2}$/.exec(new URL(url).searchParams.get("start_date") ?? "");
  const month = match ? Number(match[2]) : 0;
  if (!match || month < 1 || month > 12) throw new FeedError(`${KIND}: the answered URL has no YYYYMMDD start_date`);
  return { year: Number(match[1]), month };
}

/** The month and show count the page's "Viewing N shows in <Month> <YYYY>" heading states. */
function statedMonth(body: string): Month & { count: number } {
  for (const heading of body.matchAll(/<h4\b[^>]*>([\s\S]*?)<\/h4>/gi)) {
    const match = /^Viewing (\d+) shows? in ([A-Za-z]+) (\d{4})$/i.exec(htmlText(heading[1]));
    const month = match ? MONTH_NAMES.indexOf(match[2].toLowerCase()) + 1 : 0;
    if (match && month > 0) return { year: Number(match[3]), month, count: Number(match[1]) };
  }
  throw new FeedError(`${KIND}: the page has no "Viewing N shows in <Month> <YYYY>" heading`);
}

function followingMonth({ year, month }: Month): Month {
  return month === 12 ? { year: year + 1, month: 1 } : { year, month: month + 1 };
}

function firstDay({ year, month }: Month): string {
  return `${year}-${String(month).padStart(2, "0")}-01`;
}

/** A day read as YYYY-MM-DD outside the month; an undated or unreadable date is not (the runner's checks report it). */
function inOtherMonth(date: string | null, month: Month): boolean {
  return date !== null && /^\d{4}-\d{2}-\d{2}$/.test(date) && !date.startsWith(firstDay(month).slice(0, 8));
}

function monthLabel({ year, month }: Month): string {
  return `${MONTH_NAMES[month - 1] ?? `month ${month}`} ${year}`;
}

// --- Cards ---

interface Card {
  /** The card's opening tag. */
  tag: string;
  /** The card's markup after its opening tag, up to the next card or the end of the list. */
  html: string;
}

const CARD_OPEN = /<div\b[^>]*\bclass="[^"]*\bshow_list_item\b[^"]*"[^>]*>/gi;

/**
 * Each card runs to the next card's start; the last one to the month links
 * that close the list, so nothing after the list is read as a card's. A list
 * with no closing month links fails rather than lend the page's sidebar to
 * its last card.
 */
function showCards(body: string): Card[] {
  const opens = [...body.matchAll(CARD_OPEN)];
  return opens.map((open, i) => {
    const start = open.index + open[0].length;
    const end = i + 1 < opens.length ? opens[i + 1].index : body.indexOf("month_pagination", start);
    if (end < 0) throw new FeedError(`${KIND}: the show list has no closing month links after its last card`);
    return { tag: open[0], html: body.slice(start, end) };
  });
}

function toEvent(card: Card, page: Month): FeedEvent {
  const headline = firstMatch(card.html, /<h4\b[^>]*>([\s\S]*?)<\/h4>/i) ?? "";
  const title = htmlText(headline);
  const support = firstMatch(card.html, /<h5\b[^>]*>([\s\S]*?)<\/h5>/i);
  const parts = dedupeParts([...headlineParts(headline), ...(support === undefined ? [] : supportParts(support))]);
  const acts: FeedAct[] = parts.map((part) =>
    part.role === "special_guest" ? { name: part.name, setType: "special_guest" } : { name: part.name },
  );

  const event: FeedEvent = { date: cardDate(card.html, page), acts };
  const eventTitle = titleBeyondAct(title, acts[0]?.name);
  if (eventTitle) event.title = eventTitle;
  const room = htmlText(firstMatch(card.html, /<div\b[^>]*\bclass="venue_name"[^>]*>([\s\S]*?)<\/div>/i) ?? "");
  if (room) event.room = room;
  const status = htmlText(firstMatch(card.html, /<div\b[^>]*\bclass="[^"]*\bbadge\b[^"]*"[^>]*>([\s\S]*?)<\/div>/i) ?? "");
  if (/^(?:cancell?ed|postponed)$/i.test(status)) event.feedExcluded = status.toLowerCase();
  const id = feedId(/\bid="post-(\d+)"/.exec(card.tag)?.[1]);
  if (id !== undefined) event.feedId = id;
  return event;
}

/**
 * The card's day as YYYY-MM-DD, null when the card prints no date, or the
 * printed "<month> <day>" as written when it does not read as one, so the
 * runner's date check reports it.
 */
function cardDate(html: string, page: Month): string | null {
  const match = /<div\b[^>]*\bclass="month"[^>]*>([\s\S]*?)<\/div>\s*<div\b[^>]*\bclass="day"[^>]*>([\s\S]*?)<\/div>/i.exec(html);
  if (!match) return null;
  const monthText = htmlText(match[1]);
  const dayText = htmlText(match[2]);
  const month = monthText.length >= 3 ? MONTH_NAMES.findIndex((name) => name.startsWith(monthText.toLowerCase())) + 1 : 0;
  if (month === 0 || !/^\d{1,2}$/.test(dayText)) return `${monthText} ${dayText}`.trim();
  return `${page.year}-${String(month).padStart(2, "0")}-${dayText.padStart(2, "0")}`;
}

// --- Bill ---

/** Not global: test() on a global pattern keeps state between calls; split() splits at every match regardless. */
const MARKED_AND = /<em>(?:\s|&nbsp;)*and(?:\s|&nbsp;)*<\/em>/i;
const MARKED_MORE = /<em>(?:\s|&nbsp;)*and(?:\s|&nbsp;)+more!?(?:\s|&nbsp;)*<\/em>/gi;
const MARKED_LABEL = /<em>([\s\S]*?)<\/em>/gi;
/** Private-use characters standing in a line's text for a marked "and" and for each end of another marked label. */
const LIST_MARK = "";
const LABEL_MARK = "";
const LIST_SPLIT = /[,]/;
const LEADING_LABEL = /^\s*([^]*)/;
const SPECIAL_GUEST_LABEL = /^(?:with\s+)?(?:(?:&|and)\s+)?special\s+guests?\s*:?$/i;
const CREDIT_LABEL = /\b(?:from|by)\s*:?$/i;
const FEATURING_LABEL = /^(?:featuring|feat\.?|ft\.?)$/i;
const SUBTITLE_DASH = /\s⏤\s/g;

/**
 * A bill line as text with its marks: each marked "and" as LIST_MARK, each
 * other label's text between LABEL_MARKs, and whether the line is a list.
 */
function markedLine(html: string): { text: string; isList: boolean } {
  const withoutMore = html.replace(MARKED_MORE, " ");
  const isList = withoutMore !== html || MARKED_AND.test(html);
  const marked = withoutMore
    .split(MARKED_AND)
    .join(` ${LIST_MARK} `)
    .replace(MARKED_LABEL, (_whole, label: string) => ` ${LABEL_MARK}${htmlText(label)}${LABEL_MARK} `);
  return { text: htmlText(marked), isList };
}

function listPieces(line: { text: string; isList: boolean }): string[] {
  return line.isList ? line.text.split(LIST_SPLIT) : [line.text];
}

/** Label marks removed, their text kept. */
function unmarked(text: string): string {
  return text.replaceAll(LABEL_MARK, " ").replaceAll(LIST_MARK, " ");
}

/** The headline's acts, read from the line before its subtitle. */
function headlineParts(html: string): BillPart[] {
  const line = markedLine(html);
  const head = textBeforeSubtitle(line.text.replace(SUBTITLE_DASH, " – "));
  return listPieces({ text: head, isList: line.isList }).flatMap((piece) => {
    const name = piece.replace(LEADING_LABEL, "");
    const cut = name.indexOf(LABEL_MARK);
    return splitBill(cut < 0 ? name : name.slice(0, cut));
  });
}

/** The support line's acts: support, or special guests from a special guest label on. */
function supportParts(html: string): BillPart[] {
  const parts: BillPart[] = [];
  let guests = false;
  listPieces(markedLine(html)).forEach((raw, index) => {
    let piece = raw;
    let label = LEADING_LABEL.exec(piece);
    if (index === 0 && label && /^with$/i.test(label[1].trim())) {
      piece = piece.replace(LEADING_LABEL, "");
      label = LEADING_LABEL.exec(piece);
    }
    if (label) {
      const text = label[1].trim();
      if (CREDIT_LABEL.test(text)) return;
      if (SPECIAL_GUEST_LABEL.test(text)) guests = true;
      if (SPECIAL_GUEST_LABEL.test(text) || FEATURING_LABEL.test(text)) piece = piece.replace(LEADING_LABEL, "");
    }
    for (const part of splitBill(unmarked(piece))) {
      parts.push({ name: part.name, role: guests || part.role === "special_guest" ? "special_guest" : "support" });
    }
  });
  return parts;
}

// --- Markup ---

function firstMatch(html: string, pattern: RegExp): string | undefined {
  return pattern.exec(html)?.[1];
}

/** A fragment's text: tags removed (a <br> reads as a space), entities decoded, spacing collapsed. */
function htmlText(fragment: string): string {
  return cleanHtmlText(fragment.replace(/<br\s*\/?>/gi, " ").replace(/<[^>]*>/g, ""));
}
