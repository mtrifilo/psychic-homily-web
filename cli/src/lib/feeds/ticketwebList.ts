/**
 * ticketweb-list: the server-rendered event list of TicketWeb's "Event
 * Discovery" WordPress plugin, one div.tw-section card per event, paged by
 * the WordPress "Next" link (a.next.page-numbers, to /page/N/). A page whose
 * .tw-paginate pager carries other links is refused rather than read as the
 * whole list. The same plugin's admin-ajax calendar and the themes that
 * rewrap its classes are other shapes, so this reader has a kind of its own.
 *
 * Fields read, each from its first occurrence in a card (some themes render a
 * card's name and date twice, for phones and for desktops):
 *  - .tw-name: the title, and the bill (the text before its subtitle, split by
 *    the shared rule, with no slots stated);
 *  - .tw-opening-act and .tw-attractions: support acts, split by the shared
 *    rule (a comma is not a separator there);
 *  - .tw-event-date: the day, read in the recipe's date_format;
 *  - .tw-event-door-time (doors_at) and .tw-event-time (music_at);
 *  - .tw-venue-name (the room; many sites leave it empty);
 *  - .tw-age-restriction, .tw-price (only above $0: the plugin prints "$0.00"
 *    when no price is set) and the link in .tw-info-price-buy-tix (tickets);
 *  - the event's key: the /tm-event/<slug>/ path of the .tw-name link, else
 *    the TicketWeb event id ending a ticketweb.com/event/... link. The slug
 *    comes first because it is on the card whether or not tickets are linked.
 *
 * Not read: .tw-name-presenting and .tw-prefix-text, which are presenter and
 * blurb lines, not a lineup.
 */
import { cleanHtmlText, decodeEntities, httpUrl, positivePrice, titleBeyondAct, twelveHourClock } from "./fields";
import { dedupeParts, readSupportLine, splitBill, textBeforeSubtitle, type BillPart } from "./lineup";
import { FeedError, type FeedAct, type FeedAdapter, type FeedEvent, type FeedPage, type PageContext, type Recipe } from "./types";

const KIND = "ticketweb-list";

const MONTHS = [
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

const WEEKDAY = String.raw`(?:(?:mon|tue|wed|thu|fri|sat|sun)[a-z]*\.?,?\s+)?`;
const MONTH_NAME = String.raw`([a-z]+)\.?`;
const DAY = String.raw`(\d{1,2})(?:st|nd|rd|th)?`;

interface DateShape {
  /** Groups: month, day, then the year where the format has one. */
  pattern: RegExp;
  monthIsNumber: boolean;
}

/**
 * The date_format names a recipe may give: each is one shape of the
 * .tw-event-date text. Every name-of-month format allows a leading weekday
 * ("Mon", "Mon,"), and every format a trailing "@". A format without a year
 * takes the run date's year, or the next year when its month and day fall
 * before the run date's. A fixed set rather than a pattern language: each
 * shape is tested, and a recipe naming anything else is refused.
 */
const DATE_FORMATS: Record<string, DateShape> = {
  /** "Dec 23, 2026", "Tue Dec 29, 2026", "January 13, 2027" */
  "month-day-year": { pattern: new RegExp(`^${WEEKDAY}${MONTH_NAME}\\s+${DAY},?\\s+(\\d{4})$`, "i"), monthIsNumber: false },
  /** "Mon Dec, 21 2026" */
  "month-comma-day-year": { pattern: new RegExp(`^${WEEKDAY}${MONTH_NAME},\\s*${DAY}\\s+(\\d{4})$`, "i"), monthIsNumber: false },
  /** "Thu, December 31", "Jan 15", "Mon, Dec 21" */
  "month-day": { pattern: new RegExp(`^${WEEKDAY}${MONTH_NAME}\\s+${DAY}$`, "i"), monthIsNumber: false },
  /** "12.20" */
  "numeric-month-day": { pattern: /^(\d{1,2})\.(\d{1,2})$/, monthIsNumber: true },
};

/** The date_format names this reader knows, for messages and docs. */
export const TICKETWEB_DATE_FORMATS: readonly string[] = Object.keys(DATE_FORMATS);

function dateShape(recipe: Recipe): DateShape {
  const name = recipe.dateFormat;
  const shape = name === undefined ? undefined : DATE_FORMATS[name];
  if (shape === undefined) {
    const known = TICKETWEB_DATE_FORMATS.join(", ");
    throw new FeedError(
      name === undefined
        ? `${KIND}: the recipe has no date_format; name one of ${known}`
        : `${KIND}: the recipe's date_format "${name}" is not one of ${known}`,
    );
  }
  return shape;
}

export const ticketwebListAdapter: FeedAdapter = {
  kind: KIND,
  repeatsEvents: true,
  firstUrl(recipe: Recipe): string {
    dateShape(recipe);
    return recipe.url;
  },
  parsePage(body: string, context?: PageContext): FeedPage {
    if (context === undefined) throw new Error(`${KIND}: parsePage needs the page context`);
    const shape = dateShape(context.recipe);
    const { cards, hasList, nextHref, otherPager } = readCards(body);
    if (!hasList && cards.length === 0) throw new FeedError(`${KIND}: the page has no TicketWeb event list`);
    if (otherPager) throw new FeedError(`${KIND}: the page links to more pages by a pager this reader does not follow`);
    const page: FeedPage = { events: cards.map((card) => toEvent(card, shape, context.runDate)) };
    if (nextHref) page.nextUrl = nextHref;
    return page;
  },
};

// --- Reading the cards ---

type Field = "name" | "date" | "doors" | "show" | "room" | "age" | "price" | "openingAct" | "attractions";

const FIELD_CLASSES: Record<Field, string> = {
  name: "tw-name",
  date: "tw-event-date",
  doors: "tw-event-door-time",
  show: "tw-event-time",
  room: "tw-venue-name",
  age: "tw-age-restriction",
  price: "tw-price",
  openingAct: "tw-opening-act",
  attractions: "tw-attractions",
};

interface Card {
  /** Each field's raw text (entities not yet decoded), from its first element in the card. */
  text: Partial<Record<Field, string>>;
  nameHref?: string;
  ticketHref?: string;
  ticketwebId?: string;
}

/**
 * Every card on the page, whether the plugin's list container is there, the
 * next-page link, and whether the plugin's own pager (.tw-paginate) links
 * anywhere other than by WordPress page-numbers links, which this reader
 * cannot follow. An element with no content (a void tag carrying a tw-
 * class) opens no card and no field.
 */
function readCards(body: string): { cards: Card[]; hasList: boolean; nextHref?: string; otherPager: boolean } {
  const cards: Card[] = [];
  let card: Card | undefined;
  let hasList = false;
  let nextHref: string | undefined;
  let otherPager = false;

  let rewriter = new HTMLRewriter()
    .on(".tw-plugin-upcoming-event-list", {
      element() {
        hasList = true;
      },
    })
    .on(".tw-section", {
      element(el) {
        if (!el.canHaveContent) return;
        const opened: Card = { text: {} };
        cards.push(opened);
        card = opened;
        el.onEndTag(() => {
          if (card === opened) card = undefined;
        });
      },
    })
    .on(".tw-section .tw-name a[href]", {
      element(el) {
        if (card && card.nameHref === undefined) card.nameHref = attribute(el, "href");
      },
    })
    .on(".tw-section .tw-info-price-buy-tix a[href]", {
      element(el) {
        if (card && card.ticketHref === undefined) card.ticketHref = attribute(el, "href");
      },
    })
    .on(".tw-section a[href]", {
      element(el) {
        if (card && card.ticketwebId === undefined) card.ticketwebId = ticketwebEventId(attribute(el, "href"));
      },
    })
    .on("a.next.page-numbers[href]", {
      element(el) {
        nextHref ??= attribute(el, "href");
      },
    })
    .on(".tw-paginate a[href]", {
      element(el) {
        if (!/(?:^|\s)page-numbers(?:\s|$)/.test(el.getAttribute("class") ?? "")) otherPager = true;
      },
    });

  for (const [field, className] of Object.entries(FIELD_CLASSES) as [Field, string][]) {
    let open: { card: Card; parts: string[] } | undefined;
    rewriter = rewriter.on(`.tw-section .${className}`, {
      element(el) {
        if (!el.canHaveContent || card === undefined || open !== undefined || card.text[field] !== undefined) return;
        const capture = { card, parts: [] as string[] };
        open = capture;
        el.onEndTag(() => {
          capture.card.text[field] = capture.parts.join("");
          open = undefined;
        });
      },
      text(chunk) {
        open?.parts.push(chunk.text);
      },
    });
  }

  rewriter.transform(body);
  return { cards, hasList, nextHref, otherPager };
}

function attribute(el: HTMLRewriterTypes.Element, name: string): string | undefined {
  const value = el.getAttribute(name);
  return value === null ? undefined : decodeEntities(value).trim();
}

// --- Fields ---

function toEvent(card: Card, shape: DateShape, runDate: string): FeedEvent {
  const name = cleanHtmlText(card.text.name);
  const acts = billActs(name, [card.text.openingAct, card.text.attractions]);
  const event: FeedEvent = { date: readDay(cleanHtmlText(card.text.date), shape, runDate), acts };
  const title = titleBeyondAct(name, acts[0]?.name);
  if (title) event.title = title;
  const doors = readClock(cleanHtmlText(card.text.doors));
  if (doors) event.doorsAt = doors;
  const show = readClock(cleanHtmlText(card.text.show));
  if (show) event.musicAt = show;
  const price = positivePrice(cleanHtmlText(card.text.price));
  if (price !== undefined) event.price = price;
  const ticketUrl = httpUrl(card.ticketHref);
  if (ticketUrl) event.ticketUrl = ticketUrl;
  const age = cleanHtmlText(card.text.age);
  if (age) event.ageRequirement = age;
  const room = cleanHtmlText(card.text.room);
  if (room) event.room = room;
  const id = eventKey(card);
  if (id !== undefined) event.feedId = id;
  return event;
}

function billActs(name: string, supportTexts: (string | undefined)[]): FeedAct[] {
  const parts: BillPart[] = splitBill(textBeforeSubtitle(name));
  for (const raw of supportTexts) {
    const text = cleanHtmlText(raw);
    if (!text) continue;
    const line = readSupportLine(text);
    for (const part of splitBill(line.body)) {
      parts.push({ name: part.name, role: line.specialGuest || part.role === "special_guest" ? "special_guest" : "support" });
    }
  }
  return dedupeParts(parts).map((part) => (part.role === "special_guest" ? { name: part.name, setType: "special_guest" } : { name: part.name }));
}

/**
 * The card's day as YYYY-MM-DD, null when the card prints no date, or the
 * text as printed when it is not in the recipe's format (the runner's date
 * check then reports it). An impossible day ("2.30") is left for that check
 * too.
 */
function readDay(text: string, shape: DateShape, runDate: string): string | null {
  const printed = text.replace(/\s*@$/, "");
  if (printed === "") return null;
  const match = shape.pattern.exec(printed);
  if (!match) return printed;
  const month = shape.monthIsNumber ? Number(match[1]) : monthNumber(match[1]);
  if (month === undefined) return printed;
  const day = Number(match[2]);
  const year = match[3] !== undefined ? Number(match[3]) : rolledYear(month, day, runDate);
  return `${year}-${pad(month)}-${pad(day)}`;
}

/** The run date's year, or the next when month and day fall before the run date's. */
function rolledYear(month: number, day: number, runDate: string): number {
  const [year, runMonth, runDay] = runDate.split("-").map(Number);
  return month < runMonth || (month === runMonth && day < runDay) ? year + 1 : year;
}

/** 1 to 12 for a month name or an abbreviation of at least three letters. */
function monthNumber(word: string): number | undefined {
  const lower = word.toLowerCase();
  if (lower.length < 3) return undefined;
  const index = MONTHS.findIndex((m) => m.startsWith(lower));
  return index === -1 ? undefined : index + 1;
}

function pad(n: number): string {
  return String(n).padStart(2, "0");
}

const CLOCK = /^(\d{1,2})(?::(\d{2}))?\s*([ap])\.?\s*m\.?$/i;

/** "7:00 pm", "06:00 PM" or "8 PM" as "7:00 PM"; undefined for anything else. */
function readClock(text: string): string | undefined {
  const match = CLOCK.exec(text);
  if (!match) return undefined;
  const hour = Number(match[1]);
  if (hour < 1 || hour > 12) return undefined;
  return twelveHourClock((hour % 12) + (match[3].toLowerCase() === "p" ? 12 : 0), Number(match[2] ?? "0"));
}

const TM_EVENT_PATH = /^\/tm-event\/([^/]+)\/?$/;
const TICKETWEB_EVENT_PATH = /^\/event\/(?:[^/]+\/)*(\d+)\/?$/;

function eventKey(card: Card): string | undefined {
  const slug = card.nameHref ? TM_EVENT_PATH.exec(pathOf(card.nameHref) ?? "")?.[1] : undefined;
  if (slug) return `tm-event:${slug}`;
  return card.ticketwebId ? `ticketweb:${card.ticketwebId}` : undefined;
}

/** The numeric event id of a ticketweb.com/event/... link, or undefined. */
function ticketwebEventId(href: string | undefined): string | undefined {
  if (!href) return undefined;
  let url: URL;
  try {
    url = new URL(href);
  } catch {
    return undefined;
  }
  const host = url.hostname.toLowerCase();
  if (host !== "ticketweb.com" && !host.endsWith(".ticketweb.com")) return undefined;
  return TICKETWEB_EVENT_PATH.exec(url.pathname)?.[1];
}

/** A link's path, relative links read against any origin; undefined when it does not parse. */
function pathOf(href: string): string | undefined {
  try {
    return new URL(href, "https://relative.invalid/").pathname;
  } catch {
    return undefined;
  }
}
