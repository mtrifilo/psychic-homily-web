/**
 * The adapter registry and the platform-blind feed reader. A kind is scripted
 * exactly when it has an entry here; per-venue detail is recipe data.
 */
import { aegJsonAdapter } from "./aegJson";
import { carbonhouseEventsAdapter } from "./carbonhouseEvents";
import { firstAvenueShowsAdapter } from "./firstAvenueShows";
import { canonicalRow } from "./contentHash";
import { isObject } from "./json";
import { prekindleJsonAdapter } from "./prekindleJson";
import { rhpEventsAdapter } from "./rhpEvents";
import { roomKey } from "./screen";
import { squarespaceEventsAdapter } from "./squarespaceEvents";
import { ticketwebListAdapter } from "./ticketwebList";
import { tribeEventsRestAdapter } from "./tribeEventsRest";
import { FeedError, type ContextFeedAdapter, type FeedEvent, type FeedFetcher, type FeedRun, type Recipe } from "./types";

const ADAPTERS: readonly ContextFeedAdapter[] = [
  aegJsonAdapter,
  carbonhouseEventsAdapter,
  firstAvenueShowsAdapter,
  prekindleJsonAdapter,
  rhpEventsAdapter,
  squarespaceEventsAdapter,
  ticketwebListAdapter,
  tribeEventsRestAdapter,
];

/** The adapter for a fetch kind, or undefined when the kind is not scripted. */
export function adapterFor(kind: string | null | undefined): ContextFeedAdapter | undefined {
  return kind ? ADAPTERS.find((a) => a.kind === kind) : undefined;
}

/** Every scripted kind, for reports. */
export function scriptedKinds(): string[] {
  return ADAPTERS.map((a) => a.kind);
}

/**
 * Most pages one source may span: a stop against a feed whose next link never
 * ends, and also a hard limit on a legitimate walk. It covers a month a page
 * across the run's window (the run's month, the date bound's months, and one
 * more when the bound overflows a short month, Aug 31 to Mar 2), which a test
 * holds it to. A next-link or offset reader's walk is its upcoming events over
 * its page size, so its page size must keep a venue's feed under this.
 */
export const MAX_FEED_PAGES = 20;

/**
 * Read the machine fields of a stored fetch_config. Only fetch[0].url (and its
 * method, which must be GET when given), room_name (one name or a list of
 * names) and date_format (a non-empty string) are read; prose fields
 * are ignored. A recipe listing more than one fetch is refused rather than
 * half-read.
 */
export function parseRecipe(config: Record<string, unknown> | null): Recipe {
  if (!isObject(config)) throw new FeedError("the recipe has no fetch_config");
  const fetches = config.fetch;
  if (!Array.isArray(fetches) || fetches.length === 0) throw new FeedError("the recipe has no fetch[] entry");
  if (fetches.length > 1) {
    throw new FeedError(`the recipe lists ${fetches.length} fetches; the script reads exactly one`);
  }
  const first = fetches[0];
  if (!isObject(first) || typeof first.url !== "string" || first.url.trim() === "") {
    throw new FeedError("the recipe's fetch[0].url is missing");
  }
  if (first.method !== undefined && (typeof first.method !== "string" || first.method.toUpperCase() !== "GET")) {
    throw new FeedError("the recipe's fetch[0].method is not GET");
  }
  const recipe: Recipe = { url: first.url.trim() };
  const roomNames = recipeRoomNames(config);
  if (roomNames !== undefined) recipe.roomNames = roomNames;
  if (config.date_format !== undefined) {
    if (typeof config.date_format !== "string" || config.date_format.trim() === "") {
      throw new FeedError("the recipe's date_format is not a non-empty string");
    }
    recipe.dateFormat = config.date_format.trim();
  }
  return recipe;
}

/**
 * A recipe's room_name, or undefined when it has none. It is one non-empty
 * name or a non-empty list of them; every name counts as this venue. Two
 * names that match the same room (roomKey) are refused, so each listed name
 * stands for a distinct room.
 */
export function recipeRoomNames(config: Record<string, unknown> | null): string[] | undefined {
  const value = config?.room_name;
  if (value === undefined) return undefined;
  const names = Array.isArray(value) ? value : [value];
  if (names.length === 0 || !names.every((n) => typeof n === "string" && n.trim() !== "")) {
    throw new FeedError("the recipe's room_name is not a non-empty string or a non-empty list of them");
  }
  const trimmed = names.map((n: string) => n.trim());
  const seen = new Set<string>();
  for (const name of trimmed) {
    if (seen.has(roomKey(name))) throw new FeedError(`the recipe's room_name lists "${name}" twice (case and spacing ignored)`);
    seen.add(roomKey(name));
  }
  return trimmed;
}

/**
 * Fetch and parse every page of a source. A next-page link must stay on the
 * origin that answered the first page (after its redirects, so a recipe that
 * names the bare domain of a site serving from www still pages), so a feed
 * cannot steer the fetcher to another host. Each page is parsed with the run,
 * the recipe and the URL that answered it; the fetch itself is named by its
 * URL alone, so sources sharing a fetcher still share each request.
 *
 * For an adapter that sets repeatsPages, the first page that gives no event
 * or repeats any event an earlier page gave (givenKey) ends the walk, and none
 * of its events are kept: a repeat page is a copy, possibly stale, of a page
 * already read. Events repeated within one page are kept.
 */
export async function readFeed(
  adapter: ContextFeedAdapter,
  recipe: Recipe,
  run: FeedRun,
  fetchText: FeedFetcher,
): Promise<{ events: FeedEvent[]; pages: number }> {
  const seen = new Set<string>();
  const given = new Set<string>();
  const seenEvents = new Set<string>();
  const events: FeedEvent[] = [];
  let origin: string | undefined;
  let url: string | undefined = adapter.firstUrl(structuredClone(recipe), run.window.today);
  let pages = 0;
  while (url !== undefined) {
    if (pages >= MAX_FEED_PAGES) throw new FeedError(`the feed runs past ${MAX_FEED_PAGES} pages`);
    if (seen.has(url)) throw new FeedError("the feed's next-page link repeats a page");
    seen.add(url);
    const response = await fetchText(url);
    origin ??= originOf(response.url);
    const context = structuredClone({ ...run, recipe, url: response.url });
    const page = adapter.parsePage(response.body, context);
    pages++;
    if (adapter.repeatsPages) {
      if (page.events.length === 0 || page.events.some((e) => given.has(givenKey(e)))) break;
      for (const e of page.events) given.add(givenKey(e));
    }
    for (const event of page.events) {
      if (adapter.repeatsEvents && event.feedId !== undefined) {
        const key = JSON.stringify([event.feedId, event.date]);
        if (seenEvents.has(key)) continue;
        seenEvents.add(key);
      }
      events.push(event);
    }
    if (page.nextUrl !== undefined) {
      const next = resolveUrl(page.nextUrl, response.url);
      if (originOf(next) !== origin) throw new FeedError("the feed's next-page link leaves the feed's host");
      url = next;
    } else {
      url = undefined;
    }
  }
  return { events, pages };
}

/**
 * What makes an event the same one a page already gave: its feed id and date
 * (a feed id may be shared by events on different dates), or, with no feed id,
 * its room and every hashed field.
 */
function givenKey(event: FeedEvent): string {
  return event.feedId !== undefined
    ? `id\n${event.feedId}\n${event.date}`
    : `row\n${event.room ?? ""}\n${canonicalRow(event)}`;
}

function originOf(url: string): string {
  try {
    return new URL(url).origin;
  } catch {
    throw new FeedError("the feed URL is not a valid URL");
  }
}

function resolveUrl(link: string, base: string): string {
  try {
    return new URL(link, base).toString();
  } catch {
    throw new FeedError("the feed's next-page link is not a valid URL");
  }
}

export { FeedError } from "./types";
export type { ContextFeedAdapter, FeedAdapter, FeedEvent, FeedFetcher, FeedPageContext, FeedResponse, FeedRun, Recipe } from "./types";
