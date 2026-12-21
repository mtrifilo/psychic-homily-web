/**
 * rhp-events: the event list page (<site>/events/ or similar) of the Rockhouse
 * Partners / Etix events WordPress plugin, read as HTML: the plugin exposes its
 * events through no REST route or JSON document.
 *
 * Only the list layout is read. Each `.rhp-event__single-event--list` element
 * is one event, and `.rhp-events-list-separator-month` headings ("January
 * 2027") come before the cards of each month. The grid layout states days with
 * no year and has no headings, so a page of grid cards is refused rather than
 * dated by guess.
 *
 * Fields read, per card:
 *  - #eventDate ("Sat, Jan 09", or "Sat, Jan 09, 2027"): the day. With no year
 *    stated, the year is the heading the card sits under, which must name the
 *    card's month (a card above the page's first heading: see cardYear). A
 *    stated weekday must match the day. A day that fails any
 *    of these is passed on as written, so the runner's date check reports it.
 *  - .rhp-event__title--list: the title, and the bill's lead acts (the text
 *    before its subtitle, split by the shared rule).
 *  - .rhp-event__subheader--list: support acts, split by the shared rule. It
 *    is free text the venue types, so commas do not split it.
 *  - .rhp-event__time-text--list ("Doors: 7 pm // Show: 8 pm"): doors_at and
 *    music_at, each only where its label is printed.
 *  - .rhp-event__age-restriction--list and .rhp-event__cost-text--list: the
 *    age requirement and the price (a single amount only).
 *  - .rhp-event-cta: the first http(s) link is the ticket link; a "Canceled"
 *    class marks the event off.
 *  - .rhpVenueContent a.venueLink title (else the venue text): the room.
 *  - The event's key in the stored event list: the slug of its detail page
 *    (/event/<slug>/...), else "etix:<id>" from an Etix ticket link.
 *
 * Pagination: the page's <link rel="next">. On the recorded sites the list
 * ignores the page number (page 2 repeats page 1 under a new URL), and
 * readFeed ends a feed at a page that only repeats events it already gave.
 */
import { cleanHtmlText, decodeEntities, httpUrl, positivePrice, titleBeyondAct, twelveHourClock } from "./fields";
import { dedupeParts, readSupportLine, splitBill, textBeforeSubtitle, type BillPart } from "./lineup";
import { FeedError, type FeedAct, type FeedAdapter, type FeedEvent, type FeedPage } from "./types";

const KIND = "rhp-events";

/** Text fields gathered from one card's markup, still HTML-encoded. */
interface CardMarkup {
  /** Index into the page's month headings of the one in force when the card opened, or -1. */
  heading: number;
  date: string;
  title: string;
  subheader: string;
  times: string;
  age: string;
  cost: string;
  venueText: string;
  venueTitle?: string;
  detailUrl?: string;
  ticketUrl?: string;
  ctaClasses: string[];
}

type TextField = "date" | "title" | "subheader" | "times" | "age" | "cost" | "venueText";

interface PageMarkup {
  headings: string[];
  cards: CardMarkup[];
  gridCards: number;
  nextUrl?: string;
}

export const rhpEventsAdapter: FeedAdapter = {
  kind: KIND,
  firstUrl: (recipe) => recipe.url,
  parsePage(body: string): FeedPage {
    const markup = readMarkup(body);
    if (markup.cards.length === 0) {
      if (markup.gridCards > 0) {
        throw new FeedError(`${KIND}: the page shows the grid layout, whose days state no year; only the list layout is read`);
      }
      if (!body.includes("rhp-event")) throw new FeedError(`${KIND}: the page carries no Rockhouse events markup`);
    }
    const page: FeedPage = { events: markup.cards.map((card) => toEvent(card, markup.headings)) };
    const next = markup.nextUrl === undefined ? "" : cleanHtmlText(markup.nextUrl);
    if (next !== "") page.nextUrl = next;
    return page;
  },
};

/**
 * One pass over the page. Card fields are taken only inside a list card, so
 * the same classes in a sidebar widget or a grid card are never read.
 * Separate text nodes are joined with a space, so a <br> between words keeps
 * them apart.
 */
function readMarkup(body: string): PageMarkup {
  const page: PageMarkup = { headings: [], cards: [], gridCards: 0 };
  let card: CardMarkup | undefined;
  const textInto = (field: TextField): HTMLRewriterTypes.HTMLRewriterElementContentHandlers => ({
    text(chunk) {
      if (card) card[field] += chunk.lastInTextNode ? `${chunk.text} ` : chunk.text;
    },
  });
  const attribute = (element: HTMLRewriterTypes.Element, name: string): string | undefined =>
    element.getAttribute(name) ?? undefined;

  const rewriter = new HTMLRewriter()
    .on('link[rel="next"]', {
      element(element) {
        page.nextUrl ??= attribute(element, "href");
      },
    })
    .on(".rhp-events-list-separator-month", {
      element() {
        page.headings.push("");
      },
      text(chunk) {
        page.headings[page.headings.length - 1] += chunk.lastInTextNode ? `${chunk.text} ` : chunk.text;
      },
    })
    .on(".rhp-event__single-event--grid", {
      element() {
        page.gridCards++;
      },
    })
    .on(".rhp-event__single-event--list", {
      element(element) {
        const opened: CardMarkup = {
          heading: page.headings.length - 1,
          date: "",
          title: "",
          subheader: "",
          times: "",
          age: "",
          cost: "",
          venueText: "",
          ctaClasses: [],
        };
        page.cards.push(opened);
        card = opened;
        element.onEndTag(() => {
          card = undefined;
        });
      },
    })
    .on("#eventDate", textInto("date"))
    .on(".rhp-event__title--list", textInto("title"))
    .on(".rhp-event__subheader--list", textInto("subheader"))
    .on(".rhp-event__time-text--list", textInto("times"))
    .on(".rhp-event__age-restriction--list", textInto("age"))
    .on(".rhp-event__cost-text--list", textInto("cost"))
    .on(".rhpVenueContent", textInto("venueText"))
    .on(".rhpVenueContent a.venueLink", {
      element(element) {
        if (card) card.venueTitle ??= attribute(element, "title");
      },
    })
    .on("a#eventTitle", {
      element(element) {
        if (card) card.detailUrl = attribute(element, "href") ?? card.detailUrl;
      },
    })
    .on("a.url", {
      element(element) {
        if (card) card.detailUrl ??= attribute(element, "href");
      },
    })
    .on(".rhp-event-cta", {
      element(element) {
        if (card) card.ctaClasses.push(...(attribute(element, "class") ?? "").split(/\s+/).filter(Boolean));
      },
    })
    .on(".rhp-event-cta a", {
      element(element) {
        if (!card || card.ticketUrl !== undefined) return;
        const href = httpUrl(decodeEntities(attribute(element, "href") ?? ""));
        if (href) card.ticketUrl = href;
      },
    });
  try {
    rewriter.transform(body);
  } catch {
    throw new FeedError(`${KIND}: the page could not be parsed as HTML`);
  }
  return page;
}

function toEvent(card: CardMarkup, headings: string[]): FeedEvent {
  const title = cleanHtmlText(card.title);
  const acts = billActs(title, cleanHtmlText(card.subheader));
  const dayText = cleanHtmlText(card.date);
  const event: FeedEvent = { date: cardDay(dayText, cardYear(dayText, card.heading, headings)), acts };
  const eventTitle = titleBeyondAct(title, acts[0]?.name);
  if (eventTitle) event.title = eventTitle;
  const times = cleanHtmlText(card.times);
  const doorsAt = labelledClock(times, DOORS_CLOCK);
  if (doorsAt) event.doorsAt = doorsAt;
  const musicAt = labelledClock(times, SHOW_CLOCK);
  if (musicAt) event.musicAt = musicAt;
  const price = positivePrice(cleanHtmlText(card.cost));
  if (price !== undefined) event.price = price;
  if (card.ticketUrl) event.ticketUrl = card.ticketUrl;
  const age = cleanHtmlText(card.age);
  if (age) event.ageRequirement = age;
  const room = cleanHtmlText(card.venueTitle ?? "") || cleanHtmlText(card.venueText);
  if (room) event.room = room;
  if (card.ctaClasses.some((c) => /^cancell?ed$/i.test(c))) event.feedExcluded = "cancelled";
  const id = eventKey(card.detailUrl, card.ticketUrl);
  if (id !== undefined) event.feedId = id;
  return event;
}

function billActs(title: string, support: string): FeedAct[] {
  const parts: BillPart[] = splitBill(textBeforeSubtitle(title));
  if (support) {
    const line = readSupportLine(support);
    for (const part of splitBill(line.body)) {
      parts.push({ name: part.name, role: line.specialGuest || part.role === "special_guest" ? "special_guest" : "support" });
    }
  }
  return dedupeParts(parts).map((part) =>
    part.role === "special_guest" ? { name: part.name, setType: "special_guest" } : { name: part.name },
  );
}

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
const WEEKDAY_NAMES = ["sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"];

/** 0-based index of a name or its abbreviation of at least three letters ("Sept" too), or -1. */
function nameIndex(names: string[], text: string): number {
  const key = text.toLowerCase();
  return key.length < 3 ? -1 : names.findIndex((name) => name.startsWith(key));
}

interface MonthHeading {
  /** 1 to 12. */
  month: number;
  year: number;
}

const MONTH_HEADING = /^([a-z]+)\s+(\d{4})$/i;

/** "January 2027" -> {month: 1, year: 2027}; undefined for any other text. */
function monthHeading(text: string): MonthHeading | undefined {
  const match = MONTH_HEADING.exec(text);
  if (!match) return undefined;
  const month = nameIndex(MONTH_NAMES, match[1]) + 1;
  return month > 0 ? { month, year: Number(match[2]) } : undefined;
}

/**
 * The month and year a card is dated under: the heading in force above it.
 * A card above the page's first heading (a later page that starts mid-month)
 * takes the first heading's year when its month is not after that heading's,
 * else the year before: the list runs in date order.
 */
function cardYear(dayText: string, index: number, headings: string[]): MonthHeading | undefined {
  if (index >= 0) return monthHeading(cleanHtmlText(headings[index]));
  const first = headings.length > 0 ? monthHeading(cleanHtmlText(headings[0])) : undefined;
  const month = nameIndex(MONTH_NAMES, CARD_DAY.exec(dayText)?.[2] ?? "") + 1;
  if (first === undefined || month === 0) return undefined;
  return { month, year: month <= first.month ? first.year : first.year - 1 };
}

const CARD_DAY = /^(?:([a-z]+)\.?,?\s+)?([a-z]+)\.?\s+(\d{1,2})(?:,?\s+(\d{4}))?$/i;

/**
 * The card's day as YYYY-MM-DD, null when the card states none, or the text as
 * written when it cannot be read as one day (see the header for the rules).
 */
function cardDay(text: string, heading: MonthHeading | undefined): string | null {
  if (text === "") return null;
  const match = CARD_DAY.exec(text);
  if (!match) return text;
  const month = nameIndex(MONTH_NAMES, match[2]) + 1;
  if (month === 0) return text;
  const year = match[4] !== undefined ? Number(match[4]) : heading?.month === month ? heading.year : undefined;
  if (year === undefined) return text;
  const day = Number(match[3]);
  const at = new Date(Date.UTC(year, month - 1, day));
  if (at.getUTCMonth() !== month - 1 || at.getUTCDate() !== day) return text;
  if (match[1] !== undefined && nameIndex(WEEKDAY_NAMES, match[1]) !== at.getUTCDay()) return text;
  return `${String(year).padStart(4, "0")}-${String(month).padStart(2, "0")}-${String(day).padStart(2, "0")}`;
}

const DOORS_CLOCK = /\bdoors?\s*:?\s*(\d{1,2})(?::(\d{2}))?\s*([ap])\.?\s*m\b/i;
const SHOW_CLOCK = /\bshow\s*:?\s*(\d{1,2})(?::(\d{2}))?\s*([ap])\.?\s*m\b/i;

/** The clock printed after a label ("Show: 8:30 pm" -> "8:30 PM"), or undefined. */
function labelledClock(text: string, pattern: RegExp): string | undefined {
  const match = pattern.exec(text);
  if (!match) return undefined;
  const hour = Number(match[1]);
  if (hour < 1 || hour > 12) return undefined;
  return twelveHourClock((hour % 12) + (match[3].toLowerCase() === "p" ? 12 : 0), Number(match[2] ?? "0"));
}

const DETAIL_SLUG = /\/event\/([^/?#]+)/;
const ETIX_TICKET = /^https?:\/\/(?:www\.)?etix\.com\/ticket\/[a-z]\/(\d+)/i;

/** The path of an absolute or site-relative link, or "" when it is neither. */
function linkPath(href: string): string {
  const link = cleanHtmlText(href);
  if (!/^(?:https?:\/\/|\/)/i.test(link)) return "";
  try {
    return new URL(link, "https://relative.invalid/").pathname;
  } catch {
    return "";
  }
}

/** The detail page's slug, else "etix:<id>" from an Etix ticket link, else undefined. */
function eventKey(detailUrl: string | undefined, ticketUrl: string | undefined): string | undefined {
  const slug = detailUrl === undefined ? undefined : DETAIL_SLUG.exec(linkPath(detailUrl))?.[1];
  if (slug) return slug;
  const etix = ticketUrl === undefined ? undefined : ETIX_TICKET.exec(ticketUrl)?.[1];
  return etix === undefined ? undefined : `etix:${etix}`;
}
