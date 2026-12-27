/**
 * rhp-events: the event list page (<site>/events/ or similar) of the Rockhouse
 * Partners / Etix events WordPress plugin, read as HTML: the plugin exposes its
 * events through no REST route or JSON document.
 *
 * Only the list layout is read. Each `.rhp-event__single-event--list` element
 * is one event, and `.rhp-events-list-separator-month` headings ("January
 * 2027") come before the cards of each month. The grid layout states days with
 * no year and has no headings, so a page of grid cards is refused rather than
 * dated by guess, as is a page with neither cards nor the list container (a
 * block page, or a page with only the plugin's sidebar widget).
 *
 * Fields read, per card:
 *  - #eventDate ("Sat, Jan 09", or "Sat, Jan 09, 2027"): the day. With no year
 *    stated, the year is the heading the card sits under, which must name the
 *    card's month. A stated weekday must match the day. A day that fails any
 *    of these (a card with no heading above it on its page included) is
 *    passed on as written, so the runner's date check reports it.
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
 *    (/event/<slug>/...), else "etix:<id>" from an Etix performance ticket
 *    link (/ticket/p/<id>; other Etix paths are packages that span nights).
 *
 * Text is decoded with the shared entity table: numeric entities (which
 * WordPress writes for punctuation) and the table's named ones; any other
 * named entity stays as written.
 *
 * Pagination: the page's <link rel="next">. On every site checked the list
 * ignores the page number: page 2, 3, ... repeat page 1, each linking the
 * next. The adapter sets repeatsPages, so readFeed stops at the first page
 * that repeats an event, keeping none of that page.
 */
import { cleanHtmlText, decodeEntities, httpUrl, positivePrice, titleBeyondAct, twelveHourClock } from "./fields";
import { dedupeParts, readSupportLine, splitBill, textBeforeSubtitle, type BillPart } from "./lineup";
import { FeedError, type FeedAct, type FeedAdapter, type FeedEvent, type FeedPage } from "./types";

const KIND = "rhp-events";

/** Text fields gathered from one card's markup, still HTML-encoded. */
interface CardMarkup {
  /** Index into the page's month headings of the one in force when the card opened, or -1. */
  headingIndex: number;
  date: string;
  title: string;
  subheader: string;
  times: string;
  age: string;
  cost: string;
  venueText: string;
  venueTitle?: string;
  /** The detail page's slug: from a#eventTitle, else the first a.url that has one. */
  detailSlug?: string;
  ticketUrl?: string;
  ctaClasses: string[];
}

type TextField = "date" | "title" | "subheader" | "times" | "age" | "cost" | "venueText";

interface PageMarkup {
  headings: string[];
  cards: CardMarkup[];
  gridCards: number;
  /** `.rhp-desktop-list` / `.rhp-mobile-list` elements: the list layout's container. */
  listContainers: number;
  nextUrl?: string;
}

export const rhpEventsAdapter: FeedAdapter = {
  kind: KIND,
  repeatsPages: true,
  firstUrl: (recipe) => recipe.url,
  parsePage(body: string): FeedPage {
    const markup = readMarkup(body);
    if (markup.cards.length === 0) {
      if (markup.gridCards > 0) {
        throw new FeedError(`${KIND}: the page shows the grid layout, whose days state no year; only the list layout is read`);
      }
      if (markup.listContainers === 0) throw new FeedError(`${KIND}: the page has no Rockhouse event list`);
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
  const page: PageMarkup = { headings: [], cards: [], gridCards: 0, listContainers: 0 };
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
    .on(".rhp-desktop-list", {
      element() {
        page.listContainers++;
      },
    })
    .on(".rhp-mobile-list", {
      element() {
        page.listContainers++;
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
          headingIndex: page.headings.length - 1,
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
        const slug = detailSlug(attribute(element, "href"));
        if (card && slug) card.detailSlug = slug;
      },
    })
    .on("a.url", {
      element(element) {
        if (card) card.detailSlug ??= detailSlug(attribute(element, "href"));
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
  const heading = card.headingIndex >= 0 ? cleanHtmlText(headings[card.headingIndex]) : undefined;
  const event: FeedEvent = { date: cardDay(cleanHtmlText(card.date), heading), acts };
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
  const id = card.detailSlug ?? etixKey(card.ticketUrl);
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

const MONTH_HEADING = /^([a-z]+)\s*,?\s+(\d{4})$/i;
const CARD_DAY = /^(?:([a-z]+)\.?\s*,?\s+)?([a-z]+)\.?\s+(\d{1,2})(?:\s*,?\s+(\d{4}))?$/i;

/** The year a month heading ("January 2027") gives a card of `month` (1 to 12): undefined unless it names that month. */
function headingYear(heading: string | undefined, month: number): number | undefined {
  const match = heading === undefined ? null : MONTH_HEADING.exec(heading);
  return match && nameIndex(MONTH_NAMES, match[1]) + 1 === month ? Number(match[2]) : undefined;
}

/**
 * The card's day as YYYY-MM-DD, null when the card states none, or the text as
 * written when it cannot be read as one day (see the header for the rules).
 */
function cardDay(text: string, heading: string | undefined): string | null {
  if (text === "") return null;
  const match = CARD_DAY.exec(text);
  if (!match) return text;
  const month = nameIndex(MONTH_NAMES, match[2]) + 1;
  if (month === 0) return text;
  const year = match[4] !== undefined ? Number(match[4]) : headingYear(heading, month);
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
const ETIX_TICKET = /^https?:\/\/(?:www\.)?etix\.com\/ticket\/p\/(\d+)/i;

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

/** The slug of an /event/<slug>/ detail link, absolute or site-relative, or undefined. */
function detailSlug(href: string | undefined): string | undefined {
  return href === undefined ? undefined : DETAIL_SLUG.exec(linkPath(href))?.[1] || undefined;
}

/** "etix:<id>" from an Etix performance link, or undefined. */
function etixKey(ticketUrl: string | undefined): string | undefined {
  const id = ticketUrl === undefined ? undefined : ETIX_TICKET.exec(ticketUrl)?.[1];
  return id === undefined ? undefined : `etix:${id}`;
}
