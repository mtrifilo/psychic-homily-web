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
 *    Its class does not say which (a cancelled show carries badge-sold-out),
 *    so every badge on the card is read. This is the one field no check
 *    guards: a badge the reader stops finding lists a cancelled show as on.
 *
 * Bill: the feed sets the "and" of a list in <em>, apart from an "and" or "&"
 * inside a name, so a marked "and" or "and more!" (not an act) separates
 * acts. A line with one of those, or with an "and special guest(s)" label,
 * is a list, whose commas also separate acts. Any other line is never split
 * at a comma ("Black Country, New Road"); a comma inside a name on a list
 * line is still split, which the markup cannot tell apart. Every other
 * marked word is a label, never part of a list split or a subtitle cut:
 *  - "with", "featuring" (or "feat.", "ft.") and a special guest label
 *    separate acts; the acts after a special guest label are special guests.
 *  - in the headline, a label leading an act presents it ("<em>X
 *    presents</em> Nutcracker") and is dropped; before the first act this
 *    holds even for credit wording ("<em>Presented by Y</em> Foo").
 *  - a label with "from" or "by" in it otherwise credits a non-act
 *    ("<em>lights from</em> ...", "<em>visuals by Foo</em>"): it and the text
 *    after it are dropped up to the next list separator or separating label.
 *  - any other label after an act's name ends that name in the headline
 *    ("A <em>in concert</em>" reads A), and stays part of the name in the
 *    support line ("<em>DJ</em> Shane").
 * The headline's subtitle is cut from its text before any of this. Each
 * act's text is then read by the shared splitBill, so its unmarked "with",
 * "w/" and spaced slash also separate acts.
 *
 * Not read: the h6 tagline (it mixes tour names with house marks such as
 * "Local Show"); the "Buy Tickets" link, which the site removes once a show
 * has passed, so reading it would change a show's hash on its own day; and
 * doors, show time, price and age, which the month page does not print.
 */
import { cleanHtmlText, cleanText, feedId, titleBeyondAct } from "./fields";
import { dedupeParts, splitBill, textBeforeSubtitle, type BillPart, type BillRole } from "./lineup";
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
  if (parsed.protocol !== "https:" && parsed.protocol !== "http:") throw new FeedError(`${KIND}: the recipe URL is not an http(s) URL`);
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
  const parts = dedupeParts([
    ...billParts(beforeSubtitle(billTokens(headline)), "headline"),
    ...(support === undefined ? [] : billParts(billTokens(support), "support")),
  ]);
  const acts: FeedAct[] = parts.map((part) =>
    part.role === "special_guest" ? { name: part.name, setType: "special_guest" } : { name: part.name },
  );

  const event: FeedEvent = { date: cardDate(card.html, page), acts };
  const eventTitle = titleBeyondAct(title, acts[0]?.name);
  if (eventTitle) event.title = eventTitle;
  const room = htmlText(firstMatch(card.html, /<div\b[^>]*\bclass="venue_name"[^>]*>([\s\S]*?)<\/div>/i) ?? "");
  if (room) event.room = room;
  for (const badge of card.html.matchAll(/<div\b[^>]*\bclass="[^"]*\bbadge\b[^"]*"[^>]*>([\s\S]*?)<\/div>/gi)) {
    const status = htmlText(badge[1]);
    if (/^(?:cancell?ed|postponed)$/i.test(status)) {
      event.feedExcluded = status.toLowerCase();
      break;
    }
  }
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

/** A bill line read as the feed marks it: text runs, its list separators and its other labels. */
type BillToken = { kind: "text"; text: string } | { kind: "and" } | { kind: "more" } | { kind: "label"; text: string };

const MARKED = /<em\b[^>]*>([\s\S]*?)<\/em>/gi;
const GUEST_LIST_LABEL = /^(?:&|and)\s+special\s+guests?\b/i;
const SPECIAL_GUEST_LABEL = /^(?:with\s+)?(?:(?:&|and)\s+)?special\s+guests?\s*:?$/i;
const SEPARATOR_LABEL = /^(?:with|featuring|feat\.?|ft\.?)$/i;
const CREDIT_LABEL = /\b(?:from|by)\b/i;
const SUBTITLE_DASH = /\s\u23e4\s/g;
/** A run trimmed against a following label can end in its subtitle's dash or colon, which the shared rule needs spaced. */
const RUN_ENDS_IN_SUBTITLE_START = /(?:^|\s)[-\u2013\u2014\u23e4]$|:$/;

/** Each text run and each label is decoded on its own, so a label's text never splits a list or starts a subtitle. */
function billTokens(html: string): BillToken[] {
  const tokens: BillToken[] = [];
  let at = 0;
  for (const em of html.matchAll(MARKED)) {
    tokens.push({ kind: "text", text: htmlText(html.slice(at, em.index)) });
    const label = htmlText(em[1]);
    if (/^and$/i.test(label)) tokens.push({ kind: "and" });
    else if (/^and more!?$/i.test(label)) tokens.push({ kind: "more" });
    else tokens.push({ kind: "label", text: label });
    at = em.index + em[0].length;
  }
  tokens.push({ kind: "text", text: htmlText(html.slice(at)) });
  return tokens;
}

/** The tokens up to the first subtitle start in a text run, by the shared rule. */
function beforeSubtitle(tokens: BillToken[]): BillToken[] {
  const kept: BillToken[] = [];
  for (const token of tokens) {
    if (token.kind !== "text") {
      kept.push(token);
      continue;
    }
    const text = token.text.replace(SUBTITLE_DASH, " \u2013 ");
    const head = textBeforeSubtitle(text);
    if (head !== cleanText(text)) {
      kept.push({ kind: "text", text: head });
      break;
    }
    if (token !== tokens.at(-1) && RUN_ENDS_IN_SUBTITLE_START.test(head)) {
      kept.push({ kind: "text", text: head.replace(RUN_ENDS_IN_SUBTITLE_START, "") });
      break;
    }
    kept.push({ kind: "text", text: head });
  }
  return kept;
}

/**
 * The acts of one bill line, by the rules in the header. A line is a list
 * (commas in its text runs separate acts) when it has a marked "and", a
 * marked "and more!" or an "and special guest(s)" label.
 */
function billParts(tokens: BillToken[], line: "headline" | "support"): BillPart[] {
  const isList = tokens.some((t) => t.kind === "and" || t.kind === "more" || (t.kind === "label" && GUEST_LIST_LABEL.test(t.text)));
  const parts: BillPart[] = [];
  let name = "";
  let guests = false;
  let support = line === "support";
  /** Set by a credit, or by a label that ends a headline act: text is dropped up to the next separator. */
  let dropping = false;
  const flush = () => {
    for (const part of splitBill(name)) {
      const role: BillRole = guests || part.role === "special_guest" ? "special_guest" : support ? "support" : part.role;
      parts.push({ name: part.name, role });
    }
    name = "";
  };
  const nextAct = () => {
    flush();
    dropping = false;
  };
  for (const token of tokens) {
    if (token.kind === "and" || token.kind === "more") {
      nextAct();
    } else if (token.kind === "text") {
      (isList ? token.text.split(",") : [token.text]).forEach((piece, index) => {
        if (index > 0) nextAct();
        if (!dropping) name = `${name} ${piece}`;
      });
    } else if (SPECIAL_GUEST_LABEL.test(token.text)) {
      nextAct();
      guests = true;
    } else if (SEPARATOR_LABEL.test(token.text)) {
      nextAct();
      support = true;
    } else if (dropping) {
      continue;
    } else if (line === "headline" && name.trim() === "" && (parts.length === 0 || !CREDIT_LABEL.test(token.text))) {
      // A headline label leading an act presents it; after the first act, a credit still credits.
      continue;
    } else if (CREDIT_LABEL.test(token.text)) {
      flush();
      dropping = true;
    } else if (line === "support") {
      name = `${name} ${token.text}`;
    } else {
      flush();
      dropping = true;
    }
  }
  flush();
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
