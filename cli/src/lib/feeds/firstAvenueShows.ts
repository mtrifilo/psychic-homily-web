/**
 * first-avenue-shows: First Avenue's month calendar,
 * first-avenue.com/shows/?start_date=YYYYMMDD, one server-rendered HTML page
 * a month. One calendar lists every room First Avenue books (its own clubs
 * and partner rooms), so each venue's recipe names its room in room_name.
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
 *    the page month's year, moved to the next or previous year when the card's
 *    month is more than six months after or before the page month (a January
 *    card on a December page). The /event/YYYY-MM-<slug>/ link is not read:
 *    a rescheduled show keeps its original slug.
 *  - .venue_name: the room. Each card prints its date and label twice (phone
 *    and desktop markup); the first is read.
 *  - the h4 headline: the title, and the bill read by the shared rule after
 *    its subtitle. First Avenue prints its subtitle dash as U+23E4.
 *  - the h5 support line ("<em>with</em> A, B <em>and</em> C"): support acts.
 *  - a status badge reading Cancelled or Postponed: the feed's own exclusion.
 *    Its class does not say which (a cancelled show carries badge-sold-out).
 *  - the "Buy Tickets" link: the ticket URL.
 *
 * Bill: the feed sets the "and" of a list in <em>, apart from an "and" or "&"
 * inside a name, so a marked "and" separates acts and makes its line a comma
 * list. The h5 line is always a list (it opens with a marked "with"). A
 * trailing marked "and more!" is not an act, nor is a piece opening with its
 * own marked label ("<em>lights from</em> ..."), which credits a non-act.
 *
 * Not read: the h6 tagline (it mixes tour names with house marks such as
 * "Local Show"), and doors, show time, price and age, which the month page
 * does not print.
 */
import { cleanHtmlText, decodeEntities, feedId, httpUrl, titleBeyondAct } from "./fields";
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
    return withStartDate(recipe.url, { year: Number(runDate.slice(0, 4)), month: Number(runDate.slice(5, 7)) });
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
    const page: FeedPage = { events: cards.map((card) => toEvent(card, requested)) };
    const next = followingMonth(requested);
    if (firstDay(next) < context.window.boundDay) page.nextUrl = withStartDate(context.url, next);
    return page;
  },
};

// --- Months and URLs ---

function withStartDate(url: string, month: Month): string {
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    throw new FeedError(`${KIND}: the recipe URL is not a valid URL`);
  }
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
 * that close the list, so nothing after the list is read as a card's.
 */
function showCards(body: string): Card[] {
  const opens = [...body.matchAll(CARD_OPEN)];
  return opens.map((open, i) => {
    const start = open.index + open[0].length;
    let end = i + 1 < opens.length ? opens[i + 1].index : body.indexOf("month_pagination", start);
    if (end < 0) end = body.length;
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
  const status = htmlText(firstMatch(card.html, /<div\b[^>]*\bclass="status badge\b[^"]*"[^>]*>([\s\S]*?)<\/div>/i) ?? "");
  if (/^(?:cancell?ed|postponed)$/i.test(status)) event.feedExcluded = status.toLowerCase();
  const ticketUrl = ticketLink(card.html);
  if (ticketUrl) event.ticketUrl = ticketUrl;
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
  const offset = month - page.month;
  const year = page.year + (offset < -6 ? 1 : offset > 6 ? -1 : 0);
  return `${year}-${String(month).padStart(2, "0")}-${dayText.padStart(2, "0")}`;
}

function ticketLink(html: string): string | undefined {
  for (const link of html.matchAll(/<a\b([^>]*)>([\s\S]*?)<\/a>/gi)) {
    if (!/^buy tickets$/i.test(htmlText(link[2]))) continue;
    const href = /\bhref="([^"]*)"/i.exec(link[1])?.[1];
    return href === undefined ? undefined : httpUrl(decodeEntities(href));
  }
  return undefined;
}

// --- Bill ---

/** Not global: test() on a global pattern keeps state between calls; split() splits at every match regardless. */
const MARKED_AND = /<em>\s*and\s*<\/em>/i;
const MARKED_MORE = /<em>\s*and(?:\s|&nbsp;)+more!?\s*<\/em>/gi;
const MARKED_WITH = /^(?:\s|&nbsp;)*<em>\s*with\s*<\/em>/i;
const MARKED_LABEL_START = /^(?:\s|&nbsp;)*<em>/i;
const SUBTITLE_DASH = /\s⏤\s/g;

/** The headline's acts: a list when it marks an "and", else the shared rule on the text before its subtitle. */
function headlineParts(html: string): BillPart[] {
  const pieces = MARKED_AND.test(html) ? listPieces(html) : [html];
  return pieces.flatMap((piece) => splitBill(textBeforeSubtitle(htmlText(piece).replace(SUBTITLE_DASH, " – "))));
}

/** The support line's acts, each support unless it reads as a special guest. */
function supportParts(html: string): BillPart[] {
  return listPieces(html.replace(MARKED_WITH, ""))
    .filter((piece) => !MARKED_LABEL_START.test(piece))
    .flatMap((piece) => splitBill(htmlText(piece)))
    .map((part) => ({ name: part.name, role: part.role === "special_guest" ? "special_guest" : "support" }));
}

/** A list line's pieces: split at each marked "and" and each comma, with a marked "and more!" dropped. */
function listPieces(html: string): string[] {
  return html
    .replace(MARKED_MORE, "")
    .split(MARKED_AND)
    .flatMap((piece) => piece.split(","));
}

// --- Markup ---

function firstMatch(html: string, pattern: RegExp): string | undefined {
  return pattern.exec(html)?.[1];
}

/** A fragment's text: tags removed (a <br> reads as a space), entities decoded, spacing collapsed. */
function htmlText(fragment: string): string {
  return cleanHtmlText(fragment.replace(/<br\s*\/?>/gi, " ").replace(/<[^>]*>/g, ""));
}
