/**
 * The shapes every feed adapter shares. An adapter turns one platform's
 * response into FeedEvents; everything after that (checks, hashing) is
 * platform-blind.
 */
import type { DateWindow } from "./screen";

/** One act on a bill, in the order the feed lists it. */
export interface FeedAct {
  name: string;
  /**
   * Set only where the feed itself states the slot. Absent means unknown.
   */
  setType?: "headliner" | "special_guest";
}

/** One event as a feed states it, before any check or filter. */
export interface FeedEvent {
  /**
   * The venue-local day as the feed states it (normally YYYY-MM-DD), or null
   * when the feed states no day at all. Not validated here: the runner's date
   * check reads it.
   */
  date: string | null;
  title?: string;
  acts: FeedAct[];
  /** Wall clocks as "7:30 PM", only where the feed names the field's role. */
  doorsAt?: string;
  musicAt?: string;
  price?: number;
  doorPrice?: number;
  ticketUrl?: string;
  ageRequirement?: string;
  /** The room the feed files the event under, when it names one. */
  room?: string;
  /** Why the feed itself takes the event off (inactive, cancelled), if it does. */
  feedExcluded?: string;
  /**
   * The feed's own identifier for the event, where the platform gives one.
   * It keys the event in a source's stored event list; it is never imported.
   */
  feedId?: string;
}

/** One fetched page: its events and, for a paginated feed, the next page. */
export interface FeedPage {
  events: FeedEvent[];
  /**
   * The next request, absolute or relative to the URL that answered. The
   * runner follows it while it is given, so a paged adapter stops its own walk
   * at context.window.boundDay: a date-paged one (a month a page) omits it once
   * the next page would start on or after that day; an offset-paged one over a
   * date-ordered feed omits it once this page is short or its last event falls
   * on or after it. MAX_FEED_PAGES caps every walk, legitimate or not.
   */
  nextUrl?: string;
}

/**
 * The machine-readable part of a stored recipe that the runner and adapters
 * read. Every other recipe field is prose for agents and is ignored.
 */
export interface Recipe {
  /** fetch_config.fetch[0].url */
  url: string;
  /**
   * fetch_config.room_name, one name or a list: keep only events whose room
   * equals one of these names (case and spacing ignored). Needed when a feed
   * serves several rooms. Never empty when present.
   */
  roomNames?: string[];
  /**
   * fetch_config.date_format, trimmed: the name of the way a page prints
   * its dates, for an adapter that reads dates as text. That adapter names
   * the formats it knows and refuses any other.
   */
  dateFormat?: string;
}

/** What a run knows about the source whose feed it reads: the same on every page. */
export interface FeedRun {
  /** The venue-local days the run covers. window.today is the run date firstUrl gets. */
  window: DateWindow;
  /** The venue's IANA time zone: the one the runner's date checks use. */
  zone: string;
}

/**
 * What the runner hands an adapter with each page's body: a copy per page, so
 * an adapter that changes it changes nothing the runner reads.
 */
export interface FeedPageContext extends FeedRun {
  /** The URL that answered this page, after redirects. */
  url: string;
  /**
   * The source's recipe as parseRecipe read it. A recipe key an adapter needs
   * is a Recipe field, checked there, never read from the raw fetch_config.
   */
  recipe: Recipe;
}

/**
 * One feed platform. Implementations hide every platform detail: response
 * shape, field names, pagination links and lineup conventions. The runner
 * reads every adapter through this shape; one whose pages need nothing but
 * the body is a FeedAdapter.
 */
export interface ContextFeedAdapter {
  readonly kind: string;
  /**
   * The URL of the first page, given the recipe and the venue-local run date
   * and nothing else: sharedFetchPlan groups sources that share a feed by this
   * URL before any venue is looked up, so there is no zone or window to give.
   * A first request that needs a recipe key reads it from a Recipe field.
   */
  firstUrl(recipe: Recipe, runDate: string): string;
  /** Parse one page. Throws FeedError when the body is not this platform's shape. */
  parsePage(body: string, context: FeedPageContext): FeedPage;
  /**
   * Set when the feed gives events again on later pages (some list the same
   * events under every page URL): readFeed ends the walk, keeping none of its
   * events, at the first page that gives no event or repeats any event an
   * earlier page gave (the same feedId and date, or, with no feedId, the same
   * room and hashed row).
   */
  readonly repeatsPages?: true;
  /**
   * Event-level dedupe, set when the platform can list one event more than
   * once in a read (twice on a page, or again on a later page): readFeed then
   * keeps only the first event with each feedId on each date. The date is part
   * of the key because a platform may reuse one id across the nights of a run.
   */
  readonly repeatsEvents?: true;
}

/**
 * A body-only adapter: it reads each page from the body alone. The runner
 * still passes the context, which it ignores; this narrower type is what lets
 * the adapter's own tests call parsePage(body).
 */
export interface FeedAdapter extends ContextFeedAdapter {
  parsePage(body: string): FeedPage;
}

/**
 * A failure that belongs to the source: its feed, its recipe, the path to the
 * feed (including this machine's own DNS or network), or its venue no longer
 * existing. Other failures of our own API are not FeedErrors. What the runner
 * records against a source is listed on `checkSource`.
 */
export class FeedError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "FeedError";
  }
}

export interface FeedResponse {
  body: string;
  /** The URL that answered, after redirects: relative next-page links resolve against it. */
  url: string;
}

/**
 * Fetch a feed URL. Throws FeedError on any failure. A request is named by its
 * URL alone (every feed request is a GET with no body and fixed headers):
 * shareFeedFetches gives one URL's answer to every caller, so a fetch that
 * ever varies by anything else (a per-recipe header, say) must change that
 * sharing key too.
 */
export type FeedFetcher = (url: string) => Promise<FeedResponse>;
