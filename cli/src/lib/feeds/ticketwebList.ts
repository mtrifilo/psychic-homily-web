/**
 * ticketweb-list: the server-rendered event list of TicketWeb's "Event
 * Discovery" WordPress plugin, one div.tw-section card per event, paged by
 * the WordPress "Next" link (a.next.page-numbers, to /page/N/). A page with
 * no Next link that still links a later page (a numbered page-numbers link
 * above the current page, or any other link in .tw-paginate or .tm-paginate)
 * is refused rather than read as the whole list. Cards are read wherever they
 * sit on the page; the list container only lets a page with no cards pass.
 * The same plugin's admin-ajax calendar and the themes that rewrap its
 * classes are other shapes, so this reader has a kind of its own.
 *
 * One event can appear twice in a read (a recipe note records a card repeated
 * on one page, and a list that changes while the pages are walked shifts
 * cards from one page to the next), so the adapter sets repeatsEvents: the
 * first card with each key is kept.
 *
 * Fields read, each from its first non-empty occurrence in a card (some
 * themes render a card's name and date twice, for phones and for desktops).
 * A field's text joins its descendants' text with spaces, without script or
 * style content:
 *  - .tw-name: the title, and the bill (the text before its subtitle, split by
 *    the shared rule, with no slots stated);
 *  - .tw-opening-act and .tw-attractions: support acts, split by the shared
 *    rule (a comma is not a separator there);
 *  - .tw-event-date: the day, read in the recipe's date_format ("TBA" and the
 *    like are undated);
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
import { parseClockTime } from "../showTimes";
import { cleanHtmlText, decodeEntities, httpUrl, isNotYetDated, positivePrice, titleBeyondAct, twelveHourClock } from "./fields";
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

/** The date_format names this reader knows, in the order messages list them. */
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
    const { cards, hasList, nextHref, laterPageLinked } = readCards(body);
    if (!hasList && cards.length === 0) throw new FeedError(`${KIND}: the page has no TicketWeb event list`);
    if (nextHref === undefined && laterPageLinked) {
      throw new FeedError(`${KIND}: the page links to a later page but has no Next link this reader follows`);
    }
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
 * Next link, and whether the pager links a later page by any other link. An
 * element with no content (a void tag carrying a tw- class) opens no card and
 * no field.
 */
function readCards(body: string): { cards: Card[]; hasList: boolean; nextHref?: string; laterPageLinked: boolean } {
  const cards: Card[] = [];
  let card: Card | undefined;
  let hasList = false;
  let nextHref: string | undefined;
  let otherPagerLink = false;
  let currentPage = 1;
  let highestLinkedPage = 0;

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
    .on(".page-numbers.current", {
      text(chunk) {
        const n = Number(chunk.text.trim());
        if (Number.isInteger(n) && n > 0) currentPage = n;
      },
    })
    .on("a.page-numbers[href]", {
      text(chunk) {
        const n = Number(chunk.text.trim());
        if (Number.isInteger(n) && n > highestLinkedPage) highestLinkedPage = n;
      },
    });
  for (const pager of [".tw-paginate", ".tm-paginate"]) {
    rewriter = rewriter.on(`${pager} a[href]`, {
      element(el) {
        if (!/(?:^|\s)page-numbers(?:\s|$)/.test(el.getAttribute("class") ?? "")) otherPagerLink = true;
      },
    });
  }

  for (const [field, className] of Object.entries(FIELD_CLASSES) as [Field, string][]) {
    rewriter = captureField(rewriter, field, `.tw-section .${className}`, () => card);
  }

  rewriter.transform(body);
  return { cards, hasList, nextHref, laterPageLinked: otherPagerLink || highestLinkedPage > currentPage };
}

/**
 * Capture one field's text into the open card: the first element matching
 * `selector` whose text is not blank wins. Child elements add a space at each
 * edge, so "A<br>with B" stays two words; script and style text is skipped.
 */
function captureField(rewriter: HTMLRewriter, field: Field, selector: string, openCard: () => Card | undefined): HTMLRewriter {
  let open: { card: Card; parts: string[]; skipping: number } | undefined;
  const separate = (el: HTMLRewriterTypes.Element) => {
    if (open === undefined) return;
    const capture = open;
    capture.parts.push(" ");
    if (el.canHaveContent) el.onEndTag(() => void capture.parts.push(" "));
  };
  const skip = (el: HTMLRewriterTypes.Element) => {
    if (open === undefined || !el.canHaveContent) return;
    const capture = open;
    capture.skipping++;
    el.onEndTag(() => void capture.skipping--);
  };
  return rewriter
    .on(selector, {
      element(el) {
        const card = openCard();
        if (!el.canHaveContent || card === undefined || open !== undefined || card.text[field] !== undefined) return;
        const capture = { card, parts: [] as string[], skipping: 0 };
        open = capture;
        el.onEndTag(() => {
          const text = capture.parts.join("");
          if (cleanHtmlText(text) !== "") capture.card.text[field] = text;
          open = undefined;
        });
      },
      text(chunk) {
        if (open !== undefined && open.skipping === 0) open.parts.push(chunk.text);
      },
    })
    .on(`${selector} *`, { element: separate })
    .on(`${selector} script`, { element: skip })
    .on(`${selector} style`, { element: skip });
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
 * The card's day as YYYY-MM-DD, null when the card prints no date or a
 * "no date yet" placeholder ("TBA"), or the
 * text as printed when it is not in the recipe's format (the runner's date
 * check then reports it). An impossible day ("2.30") is left for that check
 * too.
 */
function readDay(text: string, shape: DateShape, runDate: string): string | null {
  const printed = text.replace(/\s*@$/, "");
  if (printed === "" || isNotYetDated(printed)) return null;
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

/** A clock the shared show-time reader accepts ("7:00 pm", "06:00 PM", "19:00"), as "7:00 PM"; undefined for anything else. */
function readClock(text: string): string | undefined {
  const clock = parseClockTime(text);
  return clock === null ? undefined : twelveHourClock(clock.hour, clock.minute);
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
