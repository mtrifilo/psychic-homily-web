/**
 * carbonhouse-events: the event list of the Carbonhouse (AXS) venue CMS, read
 * as HTML. The CMS serves the same event cards in two shapes:
 *  - a full page (/events, /events/all, /venues/<venue>, ...), the cards
 *    sitting in its event list;
 *  - the list's load-more route, /events/events_ajax/<offset>?..., whose body
 *    is a JSON string of card markup, and the empty string past the end.
 *
 * Requests and paging: a recipe URL may write "{offset}" as the events_ajax
 * path segment; the first request puts 0 there, and a literal offset is read
 * as written. An events_ajax page that gives cards asks for the next offset,
 * this one plus the URL's per_page, with the rest of the URL kept: the site's
 * own script steps the same way. A recorded server (Neumos, Dec 2026) answered
 * every offset that is not a multiple of per_page with the first page again
 * and the multiples past the end with nothing, so stepping by the cards a page
 * gave would loop, and an offset that is not a multiple of per_page fails, as
 * does an events_ajax URL with no per_page. per_page must be one the server
 * honours: a server that caps a page below it reads as a list that ends there.
 * The walk ends at the first empty answer, at a page holding fewer cards than
 * per_page (the end of the list), or once a card on the page falls on or after
 * the run's date bound (the list is in date order); MAX_FEED_PAGES caps it. A
 * full page carrying the CMS's "More Events" button (#loadMoreEvents) goes on
 * to events_ajax at the button's data-offset, with the query the site's own
 * script builds from the button (category, venue, team, exclude, per_page from
 * data-increment, came_from_page). A button with no data-increment (an older
 * theme whose offset does not match its cards) fails the page rather than
 * guess a step; so does an events_ajax answer that is not a JSON string, or
 * is a non-empty string with no card, and a full page with neither cards nor
 * an event list (a block page).
 *
 * repeatsEvents is set because a list that changes while it is walked shifts
 * a card from one offset's page onto the next, and the full page's cards can
 * overlap the first events_ajax page: the first card with each key on each
 * date is kept.
 *
 * Cards: each div carrying class eventItem or entry is one card (the newer
 * theme marks cards with both, the older with entry alone). A card that opens
 * inside another card fails the page. Nothing inside script, style, noscript
 * or template is read (the search overlay's templates hold div.entry too).
 * Every field is read from its first non-empty element in the card (where one
 * sits inside another of the same field before any text, the inner one, once
 * it holds text). Field text joins its text nodes as written, a <br> as a
 * space; a date block is read with each child element's edge as a space,
 * else, when that is not a day, with none:
 *  - the first h3: the title, and the bill's lead acts (the text before its
 *    subtitle, split by the shared rule);
 *  - the card's first h4 only, empty or not: support acts, split by the
 *    shared rule, a leading "support from" or "supported by" taken off. The
 *    classes recorded holding only support lines (the older theme's
 *    h4.supporting and h4.animated) are always read; any other h4, the newer
 *    theme's h4.tagline among them, mixes tour names, blurbs and support
 *    lines, so it is read only when it opens with "with", "w/", a special
 *    guest label, "support from" or "supported by".
 *  - .date: the day, from its aria-label ("January 7 2027", "December 22 to
 *    December 24 2026") when it has one, else its text ("Tue. Dec 22", "Fri,
 *    Jan 1, 2027", "Dec. 21 , 2026 / 6:30 PM"). A range gives its first day
 *    (later nights are not listed apart, so they are not guessed), its year
 *    settled on its last day, so a run still on is this year's. With no
 *    year, a printed weekday picks the one year from last year to the year
 *    after next whose date falls on it (the screen drops one past the bound);
 *    with no weekday either, the year is this year's, or next year's when the
 *    month and day fall before today's, as the ticketweb-list reader does. A
 *    stated weekday must match the day. A day that fails any of this is
 *    passed on as printed, so the runner's date check reports it.
 *  - .time ("Doors: 9:00 PM", "Show 8:00 PM"): doors_at and music_at, each
 *    only where its label is printed;
 *  - .age: the age requirement;
 *  - .location, else .venue without its leading "@": the room;
 *  - a.tickets: the first http(s) link is the ticket link; a data-canceled
 *    "true", or link text reading Cancelled or Postponed, on any of them marks
 *    the event off;
 *  - the event's key in the stored event list: the slug of its first
 *    /events/detail/<slug> link.
 *
 * Not read: the presenter and tour lines (.promotion-text, h5), and the price,
 * which the cards do not print.
 */
import { cleanHtmlText, decodeEntities, httpUrl, isNotYetDated, titleBeyondAct, twelveHourClock } from "./fields";
import { dedupeParts, readSupportLine, splitBill, textBeforeSubtitle, type BillPart } from "./lineup";
import type { DateWindow } from "./screen";
import { FeedError, type ContextFeedAdapter, type FeedAct, type FeedEvent, type FeedPage, type FeedPageContext, type Recipe } from "./types";

const KIND = "carbonhouse-events";

/** Where a recipe URL asks for the paging offset. */
const OFFSET_PLACEHOLDER = "{offset}";

export const carbonhouseEventsAdapter: ContextFeedAdapter = {
  kind: KIND,
  repeatsEvents: true,
  firstUrl(recipe: Recipe): string {
    return firstRequest(recipe.url);
  },
  parsePage(body: string, context: FeedPageContext): FeedPage {
    const slot = ajaxSlot(context.url);
    if (slot !== undefined) return ajaxPage(body, slot, context);
    return fullPage(body, context);
  },
};

// --- Requests and paging ---

/** The recipe URL with "{offset}" set to 0; it may appear only as the events_ajax path segment. */
function firstRequest(url: string): string {
  if (!url.includes(OFFSET_PLACEHOLDER)) return url;
  const first = url.replace(`/events_ajax/${OFFSET_PLACEHOLDER}`, "/events_ajax/0");
  if (first.includes(OFFSET_PLACEHOLDER) || first === url) {
    throw new FeedError(`${KIND}: the recipe URL may write ${OFFSET_PLACEHOLDER} only once, as the events_ajax path segment`);
  }
  return first;
}

/** An events_ajax URL split around its offset segment. */
interface AjaxSlot {
  url: URL;
  /** The path up to and including "/events_ajax/". */
  before: string;
  offset: number;
  /** The path after the offset (the site's promotion segment), or "". */
  after: string;
  /** The URL's per_page: the step from one offset to the next. */
  perPage: number;
}

const AJAX_PATH = /^(.*\/events_ajax\/)(\d+)((?:\/[^/]*)?)$/;

function ajaxSlot(raw: string): AjaxSlot | undefined {
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    throw new FeedError(`${KIND}: the answered URL is not a valid URL`);
  }
  const match = AJAX_PATH.exec(url.pathname);
  if (!match) return undefined;
  const perPage = url.searchParams.get("per_page") ?? "";
  if (!/^[1-9]\d*$/.test(perPage)) throw new FeedError(`${KIND}: the events_ajax URL has no per_page, so the next offset is unknown`);
  const offset = Number(match[2]);
  if (offset % Number(perPage) !== 0) {
    throw new FeedError(`${KIND}: the events_ajax offset ${offset} is not a multiple of per_page ${perPage}; such an offset can be answered with the first page again`);
  }
  return { url, before: match[1], offset, after: match[3], perPage: Number(perPage) };
}

function ajaxUrlAt(slot: AjaxSlot, offset: number): string {
  return `${slot.url.origin}${slot.before}${offset}${slot.after}${slot.url.search}`;
}

function ajaxPage(body: string, slot: AjaxSlot, context: FeedPageContext): FeedPage {
  let markup: unknown;
  try {
    markup = JSON.parse(body);
  } catch {
    throw new FeedError(`${KIND}: the events_ajax answer is not JSON`);
  }
  if (typeof markup !== "string") throw new FeedError(`${KIND}: the events_ajax answer is not a JSON string of card markup`);
  if (markup.trim() === "") return { events: [] };
  const read = readPage(markup);
  if (read.nestedCard) throw new FeedError(`${KIND}: a card opens inside another card, so cards after it would be lost`);
  if (read.cards.length === 0) throw new FeedError(`${KIND}: the events_ajax answer is not empty but holds no event card`);
  const events = read.cards.map((card) => toEvent(card, context.window));
  const page: FeedPage = { events };
  if (read.cards.length >= slot.perPage && !reachesBound(events, context.window.boundDay)) {
    page.nextUrl = ajaxUrlAt(slot, slot.offset + slot.perPage);
  }
  return page;
}

function fullPage(body: string, context: FeedPageContext): FeedPage {
  const read = readPage(body);
  if (read.nestedCard) throw new FeedError(`${KIND}: a card opens inside another card, so cards after it would be lost`);
  if (read.cards.length === 0 && !read.hasList) throw new FeedError(`${KIND}: the page has no Carbonhouse event list`);
  const events = read.cards.map((card) => toEvent(card, context.window));
  const page: FeedPage = { events };
  if (read.loadMore !== undefined && !reachesBound(events, context.window.boundDay)) {
    page.nextUrl = loadMoreUrl(read.loadMore, context.url);
  }
  return page;
}

/**
 * Whether any card on the page is dated on or after the bound: a date-ordered
 * list has nothing in the window past it. Any card, not the last, so an
 * undated or unreadable last card does not keep the walk going.
 */
function reachesBound(events: FeedEvent[], boundDay: string): boolean {
  return events.some((e) => e.date !== null && ISO_DAY.test(e.date) && e.date >= boundDay);
}

/** The #loadMoreEvents button's data attributes, by name without "data-". */
type LoadMore = Record<string, string>;

/**
 * The events_ajax request the site's script makes for the button: the route
 * at the site root, the button's offset and promotion, and its filters with
 * the script's defaults.
 */
function loadMoreUrl(button: LoadMore, pageUrl: string): string {
  const offset = button.offset;
  if (offset === undefined || !/^\d+$/.test(offset)) {
    throw new FeedError(`${KIND}: the page's More Events button has no numeric data-offset`);
  }
  const increment = button.increment;
  if (increment === undefined || !/^[1-9]\d*$/.test(increment)) {
    throw new FeedError(
      `${KIND}: the page's More Events button has no data-increment, so the next offset is unknown; point the recipe at events_ajax/${OFFSET_PLACEHOLDER}`,
    );
  }
  const promotion = button.promotion ? `/${encodeURIComponent(button.promotion)}` : "";
  const query = new URLSearchParams({
    category: button.category || "0",
    venue: button.venue || "0",
    team: button.team || "0",
    exclude: button.exclude ?? "",
    per_page: increment,
    came_from_page: button.camefrom || "event-list-page",
  });
  return `${new URL(pageUrl).origin}/events/events_ajax/${Number(offset)}${promotion}?${query.toString()}`;
}

// --- Reading the cards ---

type Field = "title" | "support" | "date" | "time" | "age" | "location" | "venue";

interface Card {
  /** Each field's raw text (entities not yet decoded), from its first non-empty element in the card. */
  text: Partial<Record<Field, string>>;
  /** Whether the card's first h4 has opened: only that one is read. */
  h4Seen: boolean;
  /** The class tokens of the card's first h4. */
  supportClasses: string[];
  /** The first non-empty aria-label of a .date element. */
  dateLabel?: string;
  detailHref?: string;
  ticketHref?: string;
  /** The text of every a.tickets link, for the cancellation check. */
  ticketTexts: string[];
  canceledFlag: boolean;
}

interface PageRead {
  cards: Card[];
  hasList: boolean;
  loadMore?: LoadMore;
  nestedCard: boolean;
}

/** Elements whose content is never read: code, styles and fallbacks. */
const UNREAD_TAGS = new Set(["script", "style", "noscript", "template"]);

/** Which element starts a field's text, by tag or class. */
function fieldsOf(tag: string, classes: Set<string>): Field[] {
  const fields: Field[] = [];
  if (tag === "h3") fields.push("title");
  if (tag === "h4") fields.push("support");
  if (classes.has("date")) fields.push("date");
  if (classes.has("time")) fields.push("time");
  if (classes.has("age")) fields.push("age");
  if (classes.has("location")) fields.push("location");
  if (classes.has("venue")) fields.push("venue");
  return fields;
}

/** Text being collected until its element ends: a card field, or a ticket link's text. */
interface Capture {
  field: Field | "ticket";
  parts: string[];
  /** Whether any part read so far is more than whitespace. */
  hasText: boolean;
  done(text: string): void;
}

/**
 * Every card, whether the page has an event list, its More Events button and
 * whether a card opened inside another. One element handler does the
 * per-element work and registers at most one end handler: in Bun's
 * HTMLRewriter a second onEndTag on an element replaces the first.
 */
function readPage(html: string): PageRead {
  const cards: Card[] = [];
  let card: Card | undefined;
  const captures: Capture[] = [];
  /** Inside a script, style, noscript or template: no element inside one reaches onElement's work, so a flag is enough. */
  let inUnread = false;
  let hasList = false;
  let nestedCard = false;
  let loadMore: LoadMore | undefined;

  const onElement = (el: HTMLRewriterTypes.Element) => {
    if (inUnread) return;
    const tag = el.tagName.toLowerCase();
    if (!el.canHaveContent) {
      if (tag === "br") for (const capture of captures) capture.parts.push(" ");
      return;
    }
    // A date block's parts may sit in sibling spans ("Jan" "7" "2027"); its child edges are marked for readDateText.
    const dateCapture = captures.find((c) => c.field === "date");
    const classes = new Set((el.getAttribute("class") ?? "").split(/\s+/).filter(Boolean));
    const ends: (() => void)[] = [];
    if (dateCapture !== undefined) {
      dateCapture.parts.push(DATE_EDGE);
      ends.push(() => void dateCapture.parts.push(DATE_EDGE));
    }

    if (UNREAD_TAGS.has(tag)) {
      inUnread = true;
      ends.push(() => void (inUnread = false));
      el.onEndTag(() => ends.forEach((end) => end()));
      return;
    }

    if (classes.has("event_list") || classes.has("eventList__wrapper") || el.getAttribute("id") === "eventsList") hasList = true;
    if (el.getAttribute("id") === "loadMoreEvents" && loadMore === undefined) loadMore = dataAttributes(el);

    if (tag === "div" && (classes.has("eventItem") || classes.has("entry"))) {
      if (card !== undefined) {
        nestedCard = true;
      } else {
        const opened: Card = { text: {}, h4Seen: false, supportClasses: [], ticketTexts: [], canceledFlag: false };
        cards.push(opened);
        card = opened;
        // Every element inside the card, implicitly closed ones included, ends first, so its captures are finished by then.
        ends.push(() => {
          if (card === opened) card = undefined;
        });
      }
    } else if (card !== undefined) {
      const current = card;
      for (const field of fieldsOf(tag, classes)) {
        if (field === "support") {
          if (current.h4Seen) continue;
          current.h4Seen = true;
          current.supportClasses = [...classes];
        }
        if (current.text[field] !== undefined) continue;
        if (continuesInInner(field, ends) || current.text[field] !== undefined) continue;
        const capture: Capture = {
          field,
          parts: [],
          hasText: false,
          done(text) {
            if (cleanHtmlText(text) !== "" && current.text[field] === undefined) current.text[field] = text;
          },
        };
        captures.push(capture);
        ends.push(() => finish(capture));
      }
      if (classes.has("date") && current.dateLabel === undefined) {
        const label = el.getAttribute("aria-label");
        if (label !== null && cleanHtmlText(label) !== "") current.dateLabel = label;
      }
      if (tag === "a") {
        const href = attribute(el, "href");
        if (href !== undefined && current.detailHref === undefined && detailSlug(href) !== undefined) current.detailHref = href;
        if (classes.has("tickets")) {
          if (current.ticketHref === undefined && httpUrl(href)) current.ticketHref = href;
          if ((el.getAttribute("data-canceled") ?? "").trim().toLowerCase() === "true") current.canceledFlag = true;
          if (!continuesInInner("ticket", ends)) {
            const capture: Capture = { field: "ticket", parts: [], hasText: false, done: (text) => void current.ticketTexts.push(text) };
            captures.push(capture);
            ends.push(() => finish(capture));
          }
        }
      }
    }

    if (ends.length > 0) el.onEndTag(() => ends.forEach((end) => end()));
  };

  /**
   * One open capture per field, since each text chunk goes to every open
   * capture and nested copies would make a page quadratic. When a same-field
   * element opens inside an open capture (nested, or after a sibling whose
   * end tag the parser never reported), text already read is the earlier
   * element's and is finished there; else the capture carries on into the
   * inner element and also finishes at its end if that end leaves it with
   * text. True when the capture carries on, false when the caller is to open
   * one (none was open, or the open one was just finished).
   */
  const continuesInInner = (field: Capture["field"], ends: (() => void)[]): boolean => {
    const open = captures.find((c) => c.field === field);
    if (open === undefined) return false;
    if (open.hasText) {
      finish(open);
      return false;
    }
    ends.push(() => {
      if (open.hasText) finish(open);
    });
    return true;
  };

  /** Hand a capture its text once, at the first end that closes it. */
  const finish = (capture: Capture) => {
    const at = captures.indexOf(capture);
    if (at === -1) return;
    captures.splice(at, 1);
    capture.done(capture.parts.join(""));
  };

  try {
    new HTMLRewriter()
      .on("*", { element: onElement })
      .onDocument({
        text(chunk) {
          if (inUnread) return;
          const hasText = cleanHtmlText(chunk.text) !== "";
          for (const capture of captures) {
            capture.parts.push(chunk.text);
            if (hasText) capture.hasText = true;
          }
        },
      })
      .transform(html);
  } catch {
    throw new FeedError(`${KIND}: the page could not be parsed as HTML`);
  }
  return { cards, hasList, loadMore, nestedCard };
}

function dataAttributes(el: HTMLRewriterTypes.Element): LoadMore {
  const data: LoadMore = {};
  for (const [name, value] of el.attributes) {
    if (name.toLowerCase().startsWith("data-")) data[name.slice(5).toLowerCase()] = decodeEntities(value).trim();
  }
  return data;
}

function attribute(el: HTMLRewriterTypes.Element, name: string): string | undefined {
  const value = el.getAttribute(name);
  return value === null ? undefined : decodeEntities(value).trim();
}

// --- Fields ---

function toEvent(card: Card, window: DateWindow): FeedEvent {
  const title = cleanHtmlText(card.text.title);
  const acts = billActs(title, supportLine(card));
  const date = card.dateLabel !== undefined ? readDay(cleanHtmlText(card.dateLabel), window) : readDateText(card.text.date, window);
  const event: FeedEvent = { date, acts };
  const eventTitle = titleBeyondAct(title, acts[0]?.name);
  if (eventTitle) event.title = eventTitle;
  const times = cleanHtmlText(card.text.time);
  const doorsAt = labelledClock(times, DOORS_CLOCK);
  if (doorsAt) event.doorsAt = doorsAt;
  const musicAt = labelledClock(times, SHOW_CLOCK);
  if (musicAt) event.musicAt = musicAt;
  const ticketUrl = httpUrl(card.ticketHref);
  if (ticketUrl) event.ticketUrl = ticketUrl;
  const age = cleanHtmlText(card.text.age);
  if (age) event.ageRequirement = age;
  const room = cleanHtmlText(card.text.location) || cleanHtmlText(card.text.venue).replace(/^@\s*/, "");
  if (room) event.room = room;
  const status = cancellation(card);
  if (status) event.feedExcluded = status;
  const slug = card.detailHref === undefined ? undefined : detailSlug(card.detailHref);
  if (slug !== undefined) event.feedId = slug;
  return event;
}

/** "cancelled" or "postponed" when a ticket link marks the event off, else undefined. */
function cancellation(card: Card): string | undefined {
  if (card.canceledFlag) return "cancelled";
  for (const raw of card.ticketTexts) {
    const text = cleanHtmlText(raw).toLowerCase();
    if (/^cancell?ed$/.test(text)) return "cancelled";
    if (text === "postponed") return "postponed";
  }
  return undefined;
}

/** A line that opens as a support line does: "with", "w/", a special guest label, or "support from" / "supported by". */
const SUPPORT_OPENING = /^(?:with\b|w\/|(?:(?:&|and)\s+)?special\s+guests?\b|support(?:ed)?\s+(?:from|by)\b)/i;
/** "support from" / "supported by" after the shared reader has taken off "with": a label, not part of a name. */
const SUPPORT_LABEL = /^(?:support(?:ed)?\s+(?:from|by)\b\s*:?\s*)/i;
/** The h4 classes recorded holding only support lines (Sinclair's h4.supporting, Showbox's h4.animated). */
const SUPPORT_CLASSES = ["supporting", "animated"];

/** The card's first h4 text when it is a support line (see the header), else "". */
function supportLine(card: Card): string {
  const text = cleanHtmlText(card.text.support);
  if (text === "") return "";
  return card.supportClasses.some((c) => SUPPORT_CLASSES.includes(c)) || SUPPORT_OPENING.test(text) ? text : "";
}

function billActs(title: string, support: string): FeedAct[] {
  const parts: BillPart[] = splitBill(textBeforeSubtitle(title));
  if (support) {
    const line = readSupportLine(support);
    for (const part of splitBill(line.body.replace(SUPPORT_LABEL, ""))) {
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

/** 1-based index of a name or its abbreviation of at least three letters ("Sept" too), or 0. */
function nameNumber(names: string[], text: string): number {
  const key = text.toLowerCase();
  return key.length < 3 ? 0 : names.findIndex((name) => name.startsWith(key)) + 1;
}

/** A trailing unlabelled clock some date blocks print ("/ 6:30 PM"); its role is not stated, so it is not read. */
const TRAILING_CLOCK = String.raw`(?:\s*[/|@,-]?\s*\d{1,2}(?::\d{2})?\s*[ap]\.?\s*m\.?)?`;
const SINGLE_DAY = new RegExp(
  String.raw`^(?:([a-z]+)\.?\s*,?\s+)?([a-z]+)\.?\s+(\d{1,2})(?:st|nd|rd|th)?(?:\s*[,|/]?\s*(\d{4}))?${TRAILING_CLOCK}$`,
  "i",
);
/** A weekday name or its abbreviation, told apart from a month name by its first three letters. */
const RANGE_WEEKDAY = String.raw`((?:sun|mon|tue|wed|thu|fri|sat)[a-z]*)\.?\s*,?\s+`;
const DAY_RANGE = new RegExp(
  String.raw`^(?:${RANGE_WEEKDAY})?([a-z]+)\.?\s+(\d{1,2})(?:\s*,?\s*(\d{4}))?\s*(?:to|through|-|\u2013|\u2014)\s*` +
    String.raw`(?:${RANGE_WEEKDAY})?(?:([a-z]+)\.?\s+)?(\d{1,2})(?:\s*[,|/]?\s*(\d{4}))?${TRAILING_CLOCK}$`,
  "i",
);

/** Marks a child element's edge inside a date block's text; cleanText reads it as a space. */
const DATE_EDGE = "\u0001";

/**
 * A date block's text read with each child edge as a space ("Jan" "7"
 * "2027"), or, when that does not read as a day, with no space there
 * ("Jan 7<sup>th</sup>"). The spaced text is what is passed on when neither
 * reads.
 */
function readDateText(raw: string | undefined, window: DateWindow): string | null {
  const spaced = readDay(cleanHtmlText(raw), window);
  if (spaced === null || ISO_DAY.test(spaced)) return spaced;
  const joined = readDay(cleanHtmlText(raw?.replaceAll(DATE_EDGE, "")), window);
  return joined !== null && ISO_DAY.test(joined) ? joined : spaced;
}

const ISO_DAY = /^\d{4}-\d{2}-\d{2}$/;

/**
 * The card's day as YYYY-MM-DD, null when the card states none (or "TBA"),
 * or the text as printed when it cannot be read as one day (see the header).
 */
function readDay(text: string, window: DateWindow): string | null {
  if (text === "" || isNotYetDated(text)) return null;
  const single = SINGLE_DAY.exec(text);
  if (single) {
    const month = nameNumber(MONTH_NAMES, single[2]);
    if (month === 0) return text;
    return dayOf(month, Number(single[3]), single[4] === undefined ? undefined : Number(single[4]), single[1], window) ?? text;
  }
  const range = DAY_RANGE.exec(text);
  if (range) {
    const [, weekday, monthName, day, yearText, lastWeekday, lastMonthName, lastDay, lastYearText] = range;
    const month = nameNumber(MONTH_NAMES, monthName);
    const lastMonth = lastMonthName === undefined ? month : nameNumber(MONTH_NAMES, lastMonthName);
    if (month === 0 || lastMonth === 0) return text;
    // The year is settled on the last night, so a run that began before today but is still on is this year's.
    const last = dayOf(lastMonth, Number(lastDay), lastYearText === undefined ? undefined : Number(lastYearText), lastWeekday, window);
    if (last === undefined) return text;
    const year = yearText !== undefined ? Number(yearText) : Number(last.slice(0, 4)) - (month > lastMonth ? 1 : 0);
    return dayOf(month, Number(day), year, weekday, window) ?? text;
  }
  return text;
}

/** YYYY-MM-DD for a month and day in the stated year, or the year the header's rule gives; undefined when no real day fits. */
function dayOf(month: number, day: number, year: number | undefined, weekday: string | undefined, window: DateWindow): string | undefined {
  const runDate = window.today;
  const weekdayNumber = weekday === undefined ? undefined : nameNumber(WEEKDAY_NAMES, weekday) - 1;
  if (weekdayNumber === -1) return undefined;
  const fits = (y: number) => realDay(y, month, day) && (weekdayNumber === undefined || utcDate(y, month, day).getUTCDay() === weekdayNumber);
  const runYear = Number(runDate.slice(0, 4));
  let chosen: number | undefined;
  if (year !== undefined) {
    chosen = fits(year) ? year : undefined;
  } else if (weekdayNumber !== undefined) {
    // A date keeps its weekday for no two of four years running, so at most one candidate fits; the screen drops one past the bound.
    const candidates = [runYear - 1, runYear, runYear + 1, runYear + 2].filter(fits);
    chosen = candidates.length === 1 ? candidates[0] : undefined;
  } else {
    const rolled = rolledYear(month, day, runDate);
    chosen = fits(rolled) ? rolled : undefined;
  }
  return chosen === undefined ? undefined : `${String(chosen).padStart(4, "0")}-${pad(month)}-${pad(day)}`;
}

/** The run date's year, or the next when month and day fall before the run date's. */
function rolledYear(month: number, day: number, runDate: string): number {
  const [year, runMonth, runDay] = runDate.split("-").map(Number);
  return month < runMonth || (month === runMonth && day < runDay) ? year + 1 : year;
}

function utcDate(year: number, month: number, day: number): Date {
  const at = new Date(Date.UTC(2000, month - 1, day));
  at.setUTCFullYear(year);
  return at;
}

function realDay(year: number, month: number, day: number): boolean {
  const at = utcDate(year, month, day);
  return at.getUTCFullYear() === year && at.getUTCMonth() === month - 1 && at.getUTCDate() === day;
}

function pad(n: number): string {
  return String(n).padStart(2, "0");
}

const DOORS_CLOCK = /\bdoors?\s*:?\s*(\d{1,2})(?::(\d{2}))?\s*([ap])\.?\s*m\b/i;
const SHOW_CLOCK = /\bshow\s*:?\s*(\d{1,2})(?::(\d{2}))?\s*([ap])\.?\s*m\b/i;

/** The clock printed after a label ("Doors: 9:00 PM" -> "9:00 PM"), or undefined. */
function labelledClock(text: string, pattern: RegExp): string | undefined {
  const match = pattern.exec(text);
  if (!match) return undefined;
  const hour = Number(match[1]);
  if (hour < 1 || hour > 12) return undefined;
  return twelveHourClock((hour % 12) + (match[3].toLowerCase() === "p" ? 12 : 0), Number(match[2] ?? "0"));
}

const DETAIL_SLUG = /\/events\/detail\/([^/?#]+)/;

/** The slug of an /events/detail/<slug> link, absolute or site-relative, or undefined. */
function detailSlug(href: string): string | undefined {
  if (!/^(?:https?:\/\/|\/)/i.test(href)) return undefined;
  try {
    return DETAIL_SLUG.exec(new URL(href, "https://relative.invalid/").pathname)?.[1] || undefined;
  } catch {
    return undefined;
  }
}
