/**
 * ticketweb-list: the server-rendered event list of TicketWeb's "Event
 * Discovery" WordPress plugin, one div.tw-section card per event, paged by
 * the WordPress "Next" link (a.next.page-numbers, to /page/N/). A page with
 * no Next link that still links a later page (a numbered page-numbers link
 * above the current page anywhere on the page, or any other link in
 * .tw-paginate or .tm-paginate) is refused rather than read as the whole list. Cards are read wherever they
 * sit on the page; the list container only lets a page with no cards pass.
 * The same plugin's admin-ajax calendar and the themes that rewrap its
 * classes are other shapes, so this reader has a kind of its own.
 *
 * One event can appear twice in a read (a recipe note records a card repeated
 * on one page, and a list that changes while the pages are walked shifts
 * cards from one page to the next), so the adapter sets repeatsEvents: the
 * first card with each key on each date is kept. A card that opens inside
 * another card fails the page: an unclosed card would swallow the rest.
 *
 * Fields read, each from its first non-empty occurrence in a card (some
 * themes render a card's name and date twice, for phones and for desktops).
 * A field's text joins its descendants' text, with a space at each child
 * element's edge except before closing or after opening punctuation, and
 * nothing inside script, style, noscript or template is read:
 *  - .tw-name: the title, and the bill (the text before its subtitle, split by
 *    the shared rule, with no slots stated);
 *  - .tw-opening-act and .tw-attractions: support acts, split by the shared
 *    rule (a comma is not a separator there). Where .tw-attractions marks each
 *    act with its own span, each span is one act;
 *  - .tw-event-date: the day, read in the recipe's date_format ("TBA" and the
 *    like are undated);
 *  - .tw-event-door-time (doors_at) and .tw-event-time (music_at, unless the
 *    page labels that clock "Doors:", inside the field or before it in
 *    .tw-event-time-complete: then doors_at);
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
import { cleanHtmlText, decodeEntities, httpUrl, isNotYetDated, positivePrice, sameName, titleBeyondAct, twelveHourClock } from "./fields";
import { dedupeParts, readSupportLine, splitBill, textBeforeSubtitle, type BillPart } from "./lineup";
import { FeedError, type ContextFeedAdapter, type FeedAct, type FeedEvent, type FeedPage, type FeedPageContext, type Recipe } from "./types";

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

export const ticketwebListAdapter: ContextFeedAdapter = {
  kind: KIND,
  repeatsEvents: true,
  firstUrl(recipe: Recipe): string {
    dateShape(recipe);
    return recipe.url;
  },
  parsePage(body: string, context: FeedPageContext): FeedPage {
    const shape = dateShape(context.recipe);
    const { cards, hasList, nextHref, laterPageLinked, nestedCard } = readCards(body);
    if (!hasList && cards.length === 0) throw new FeedError(`${KIND}: the page has no TicketWeb event list`);
    if (nestedCard) throw new FeedError(`${KIND}: a card opens inside another card, so cards after it would be lost`);
    if (nextHref === undefined && laterPageLinked) {
      throw new FeedError(`${KIND}: the page links to a later page but has no Next link this reader follows`);
    }
    const page: FeedPage = { events: cards.map((card) => toEvent(card, shape, context.window.today)) };
    if (nextHref) page.nextUrl = nextHref;
    return page;
  },
};

// --- Reading the cards ---

type Field = "name" | "date" | "doors" | "show" | "showLine" | "room" | "age" | "price" | "openingAct" | "attractions";

const FIELD_CLASSES: Record<Field, string> = {
  name: "tw-name",
  date: "tw-event-date",
  doors: "tw-event-door-time",
  show: "tw-event-time",
  showLine: "tw-event-time-complete",
  room: "tw-venue-name",
  age: "tw-age-restriction",
  price: "tw-price",
  openingAct: "tw-opening-act",
  attractions: "tw-attractions",
};

interface Card {
  /** Each field's raw text (entities not yet decoded), from its first element in the card. */
  text: Partial<Record<Field, string>>;
  /** The text of each outermost span inside the attractions field. */
  attractionSpans: string[];
  nameHref?: string;
  ticketHref?: string;
  ticketwebId?: string;
}

/** Elements whose content is never read: code, styles and fallbacks. */
const UNREAD_TAGS = new Set(["script", "style", "noscript", "template"]);

/** Marks an element edge inside a field's text until the text is joined. */
const EDGE = "\u0001";

/** Text being collected until its element ends: a card's field, or a pager label. */
interface Capture {
  parts: string[];
}

interface FieldCapture extends Capture {
  card: Card;
  field: Field;
}

/**
 * Every card on the page, whether the plugin's list container is there, the
 * Next link, whether the page links a later page by any other link, and
 * whether a card opened inside another card (an unclosed card would otherwise
 * swallow every card after it).
 *
 * One element handler does all the per-element work (opening a card, opening
 * a field or a pager label, marking edges, entering unread content) and
 * registers at most one end handler: in Bun's HTMLRewriter a second onEndTag
 * on an element replaces the first. An element with no content (a void tag
 * carrying a tw- class) opens nothing. Nothing inside script, style, noscript
 * or template is read.
 */
function readCards(body: string): {
  cards: Card[];
  hasList: boolean;
  nextHref?: string;
  laterPageLinked: boolean;
  nestedCard: boolean;
} {
  const cards: Card[] = [];
  let card: Card | undefined;
  const fields: FieldCapture[] = [];
  const labels: Capture[] = [];
  let span: Capture | undefined;
  let unreadDepth = 0;
  let hasList = false;
  let nestedCard = false;
  let nextHref: string | undefined;
  let otherPagerLink = false;
  let currentPage: number | undefined;
  let highestLinkedPage = 0;

  const onElement = (el: HTMLRewriterTypes.Element) => {
    if (unreadDepth > 0) return;
    const classes = new Set((el.getAttribute("class") ?? "").split(/\s+/).filter(Boolean));
    if (classes.has("tw-plugin-upcoming-event-list")) hasList = true;
    if (!el.canHaveContent) {
      for (const capture of span ? [...fields, span] : fields) capture.parts.push(EDGE);
      return;
    }
    const ends: (() => void)[] = [];

    if (UNREAD_TAGS.has(el.tagName.toLowerCase())) {
      unreadDepth++;
      ends.push(() => void unreadDepth--);
    }

    for (const capture of span ? [...fields, span] : fields) {
      capture.parts.push(EDGE);
      ends.push(() => void capture.parts.push(EDGE));
    }
    const attractions = fields.find((c) => c.field === "attractions");
    if (attractions && span === undefined && unreadDepth === 0 && el.tagName.toLowerCase() === "span") {
      const opened: Capture = { parts: [] };
      span = opened;
      ends.push(() => {
        if (span !== opened) return;
        span = undefined;
        attractions.card.attractionSpans.push(joinFieldText(opened.parts));
      });
    }

    if (classes.has("tw-section") && unreadDepth === 0) {
      if (card !== undefined) {
        nestedCard = true;
      } else {
        const opened: Card = { text: {}, attractionSpans: [] };
        cards.push(opened);
        card = opened;
        ends.push(() => {
          if (card === opened) card = undefined;
          fields.length = 0;
          span = undefined;
        });
      }
    } else if (card !== undefined && unreadDepth === 0) {
      for (const field of FIELDS) {
        if (!classes.has(FIELD_CLASSES[field]) || card.text[field] !== undefined || fields.some((c) => c.field === field)) continue;
        const capture: FieldCapture = { card, field, parts: [] };
        fields.push(capture);
        ends.push(() => {
          const text = joinFieldText(capture.parts);
          if (!isBlankField(field, text)) capture.card.text[field] = text;
          const at = fields.indexOf(capture);
          if (at !== -1) fields.splice(at, 1);
        });
      }
    }

    if (classes.has("page-numbers") && !classes.has("prev") && !classes.has("next") && unreadDepth === 0) {
      const isCurrent = classes.has("current");
      const isLink = el.tagName.toLowerCase() === "a" && el.hasAttribute("href");
      if (isCurrent || isLink) {
        const label: Capture = { parts: [] };
        labels.push(label);
        ends.push(() => {
          const n = pageNumberIn(label.parts.join(""));
          if (n !== undefined && isCurrent) currentPage ??= n;
          if (n !== undefined && isLink && n > highestLinkedPage) highestLinkedPage = n;
          labels.splice(labels.indexOf(label), 1);
        });
      }
    }

    if (ends.length > 0) el.onEndTag(() => ends.forEach((end) => end()));
  };

  const readable = () => unreadDepth === 0;

  new HTMLRewriter()
    .on("*", { element: onElement })
    .on(".tw-section .tw-name a[href]", {
      element(el) {
        if (readable() && card && card.nameHref === undefined) card.nameHref = attribute(el, "href");
      },
    })
    .on(".tw-section .tw-info-price-buy-tix a[href]", {
      element(el) {
        if (readable() && card && card.ticketHref === undefined) card.ticketHref = attribute(el, "href");
      },
    })
    .on(".tw-section a[href]", {
      element(el) {
        if (readable() && card && card.ticketwebId === undefined) card.ticketwebId = ticketwebEventId(attribute(el, "href"));
      },
    })
    .on("a.next.page-numbers[href]", {
      element(el) {
        if (readable()) nextHref ??= attribute(el, "href");
      },
    })
    .on(".tw-paginate a[href], .tm-paginate a[href]", {
      element(el) {
        if (readable() && !/(?:^|\s)page-numbers(?:\s|$)/.test(el.getAttribute("class") ?? "")) otherPagerLink = true;
      },
    })
    .onDocument({
      text(chunk) {
        if (!readable()) return;
        for (const capture of span ? [...fields, span] : fields) capture.parts.push(chunk.text);
        for (const label of labels) label.parts.push(chunk.text);
      },
    })
    .transform(body);

  return { cards, hasList, nextHref, laterPageLinked: otherPagerLink || highestLinkedPage > (currentPage ?? 1), nestedCard };
}

const FIELDS = Object.keys(FIELD_CLASSES) as Field[];

/** Punctuation that closes onto the text before it: no space goes before it. */
const CLOSING = /^[\s.,;:!?)\]}%+'\u2019"\u201d]/u;
/** Punctuation that opens onto the text after it: no space goes after it. */
const OPENING = /[\s(\[{$\u00a3\u20ac\u2018\u201c]$/u;

/**
 * A field's text with each run of element edges made a space ("A<br>with B",
 * "A,<br>B", "<span>C</span><span>D</span>"), except where the text after it
 * closes onto what comes before ("<a>A</a>: Tour", "$25<sup>.00</sup>",
 * "<a>B</a>'s Trio") or the text before it opens onto what follows. Neighbours
 * are judged on decoded text, so "&amp;" or "&#233;" next to an edge counts
 * as the character it stands for.
 */
function joinFieldText(parts: string[]): string {
  const text = parts.join("");
  return text.replace(/\u0001+/g, (run, at: number) => {
    const before = decodeEntities(text.slice(Math.max(0, at - 12), at)).replace(/\u0001/g, "");
    const after = decodeEntities(text.slice(at + run.length, at + run.length + 12)).replace(/\u0001/g, "");
    if (before === "" || after === "" || CLOSING.test(after) || OPENING.test(before)) return "";
    return " ";
  });
}

/**
 * A copy of a field that says nothing: empty, spaces, or, in a date, the bare
 * "@" some themes print after one. An act can be named "@".
 */
function isBlankField(field: Field, text: string): boolean {
  const cleaned = cleanHtmlText(text);
  return cleaned === "" || (field === "date" && cleaned === "@");
}

/** The page number a whole pager label states ("2", "Page 3"), or undefined for anything else ("Next", "&#8592; Prev"). */
function pageNumberIn(label: string): number | undefined {
  const match = /^(?:page\s*)?(\d+)$/i.exec(cleanHtmlText(label));
  return match ? Number(match[1]) : undefined;
}

function attribute(el: HTMLRewriterTypes.Element, name: string): string | undefined {
  const value = el.getAttribute(name);
  return value === null ? undefined : decodeEntities(value).trim();
}

// --- Fields ---

function toEvent(card: Card, shape: DateShape, runDate: string): FeedEvent {
  const name = cleanHtmlText(card.text.name);
  const acts = billActs(name, card);
  const event: FeedEvent = { date: readDay(cleanHtmlText(card.text.date), shape, runDate), acts };
  const title = titleBeyondAct(name, acts[0]?.name);
  if (title) event.title = title;
  const { doorsAt, musicAt } = readTimes(card);
  if (doorsAt) event.doorsAt = doorsAt;
  if (musicAt) event.musicAt = musicAt;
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

function billActs(name: string, card: Card): FeedAct[] {
  const { openingAct, attractions } = card.text;
  const listed = listedActs(card);
  const parts: BillPart[] = splitBill(textBeforeSubtitle(name)).flatMap((part) => splitRepeatedList(part, listed ?? []));
  for (const raw of [openingAct, attractions]) {
    const text = cleanHtmlText(raw);
    if (!text) continue;
    const line = readSupportLine(text);
    const pieces = raw === attractions && listed ? listed.flatMap(splitBill) : splitBill(line.body);
    for (const part of pieces) {
      parts.push({ name: part.name, role: line.specialGuest || part.role === "special_guest" ? "special_guest" : "support" });
    }
  }
  return dedupeParts(parts).map((part) => (part.role === "special_guest" ? { name: part.name, setType: "special_guest" } : { name: part.name }));
}

/** What may stand around the act spans: joining words, a guest marker and punctuation, but no name. */
const BETWEEN_SPANS = /\b(?:w|with|and|plus|very|special|guests?)\b|[^\p{L}\p{N}]+/giu;

/** Whether a span holds only what joins acts: "with", "&", ",". An act may still be called "@" or "!!!". */
function isJoiner(text: string): boolean {
  return /^[\s,&+/|.:\u2013\u2014-]*$/.test(text) || (/[\p{L}\p{N}]/u.test(text) && text.replace(BETWEEN_SPANS, "") === "");
}

/**
 * The acts .tw-attractions marks with a span each, or undefined when it marks
 * none or prints other words outside the spans: those may be acts too, so the
 * whole text is then read as one line.
 */
function listedActs(card: Card): string[] | undefined {
  const names = card.attractionSpans.map(cleanHtmlText).filter((name) => name !== "" && !isJoiner(name));
  if (names.length === 0) return undefined;
  let outside = cleanHtmlText(card.text.attractions);
  for (const name of names) outside = outside.replace(name, " ");
  return outside.replace(BETWEEN_SPANS, "") === "" ? names : undefined;
}

/**
 * A name that repeats the acts the card also lists one by one ("A, B, C" over
 * spans B and C) is that same list, so the listed acts come out of it. The
 * text between them stays whole: its commas may be part of a name.
 */
function splitRepeatedList(part: BillPart, listed: string[]): BillPart[] {
  const pieces = part.name.split(/\s*,\s*/).filter((piece) => piece !== "");
  const isListed = (piece: string) => listed.some((name) => sameName(name, piece));
  if (pieces.length < 2 || !pieces.some(isListed)) return [part];
  const names: string[] = [];
  let open = false;
  for (const piece of pieces) {
    if (open && !isListed(piece)) names[names.length - 1] += `, ${piece}`;
    else names.push(piece);
    open = !isListed(piece);
  }
  return names.map((name) => ({ ...part, name }));
}

const CLOCK_LABEL = /^(doors|show)\b(?:\s*\/\s*show\b)?\s*(?:opens?\b|starts?\b)?\s*(?:at\b|@)?\s*:?\s*/i;
/** The label that ends the text before a clock. */
const LABEL_BEFORE = /\b(doors|show)\b(?:\s*\/\s*show\b)?\s*(?:opens?\b|starts?\b)?\s*(?:at\b|@)?\s*:?\s*$/i;

/** The card's clocks by the role the page gives them; see the header. */
function readTimes(card: Card): { doorsAt?: string; musicAt?: string } {
  const doors = readClock(cleanHtmlText(card.text.doors).replace(CLOCK_LABEL, ""));
  const text = cleanHtmlText(card.text.show);
  const clock = readClock(text.replace(CLOCK_LABEL, ""));
  // The line may print both clocks, so only the label right before this one is its own.
  const line = cleanHtmlText(card.text.showLine);
  const label = CLOCK_LABEL.exec(text) ?? LABEL_BEFORE.exec(line.slice(0, Math.max(0, line.lastIndexOf(text))));
  if (label?.[1].toLowerCase() === "doors") return { doorsAt: doors ?? clock };
  return { doorsAt: doors, musicAt: clock };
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
