import * as display from "./display";
import { normalizeForComparison, similarityScore } from "./duplicates";
import { listedVenue, sameRoom, type WantedVenue } from "./venueMatch";

type NamedType = "label" | "artist" | "venue";

/** Types that only credit an artist by id, so one that is missing is left off. */
const CREDITING_TYPES = ["release", "festival"];

/**
 * The labels, artists and venues of one run that failed, so that no later item
 * naming one is written without it: a release created without an artist is not
 * repaired by a later run.
 *
 * - After a failed lookup, whether the name exists is unknown: every item
 *   naming it is blocked.
 * - An artist that was not created blocks the types that credit it. A show
 *   still goes on, because the API creates its acts by name.
 *
 * Another spelling of a failed name is blocked too, unless it is the name of
 * another item of the run. Pass every group through `clear`, in order: that is
 * how those names are known.
 */
export class FailedItems {
  private failed: { type: string; name: string; creditsOnly: boolean; venue?: WantedVenue }[] = [];
  private named = new Set<string>();

  addFailedLookup(type: string, name: unknown): void {
    this.failed.push({ type, name: String(name ?? ""), creditsOnly: false });
  }

  /** A venue blocks by its room, not by its name: other cities have venues of the same name. */
  addFailedVenue(venue: WantedVenue): void {
    this.failed.push({ type: "venue", name: venue.name, creditsOnly: false, venue });
  }

  addNotCreated(type: string, name: unknown): void {
    this.failed.push({ type, name: String(name ?? ""), creditsOnly: true });
  }

  /** Whether an item of this type with this name failed. */
  has(type: string, name: string): boolean {
    return this.failed.some((f) => f.type === type && key(type, f.name) === key(type, name));
  }

  /** The items that name nothing that failed; each of the others is reported as an error. */
  clear(type: string, items: Record<string, unknown>[]): Record<string, unknown>[] {
    for (const item of items) if (item.name) this.named.add(key(type, item.name));
    return items.filter((item) => {
      for (const [refType, ref, venue] of references(item)) {
        const failedName = venue ? this.failedVenueNameOf(venue) : this.failedNameOf(type, refType, ref);
        if (failedName === undefined) continue;
        const name = item.name ?? item.title ?? item.event_date ?? "(unnamed)";
        const failure = failedName === ref ? "it names" : `it names may be "${failedName}", which`;
        display.error(`${type} "${name}" not submitted: the ${refType} "${ref}" ${failure} failed earlier in this run`);
        if (type === "venue") this.addFailedVenue({ ...item, name: String(name) });
        else this.addFailedLookup(type, name);
        return false;
      }
      return true;
    });
  }

  /** The failed venue that is this room; a venue listed with no city is judged by its name. */
  private failedVenueNameOf(venue: WantedVenue): string | undefined {
    const same = (failed: WantedVenue) =>
      venue.city ? sameRoom(failed, venue) : key("venue", failed.name) === key("venue", venue.name);
    return this.failed.find((f) => f.venue && same(f.venue))?.name;
  }

  /** The failed name that `ref` states or may mean, if it blocks this type of item. */
  private failedNameOf(itemType: string, type: NamedType, ref: string): string | undefined {
    const blocking = this.failed.filter(
      (f) => f.type === type && f.name.trim() && (!f.creditsOnly || CREDITING_TYPES.includes(itemType)),
    );
    const exact = blocking.find((f) => key(type, f.name) === key(type, ref));
    if (exact || this.named.has(key(type, ref))) return exact?.name;
    return blocking.find((f) => maySpellSameName(f.name, ref))?.name;
  }
}

function key(type: string, name: unknown): string {
  return `${type}:${normalizeForComparison(String(name))}`;
}

/**
 * A lookup may take one of these names for the other: they are as similar as an
 * artist search result has to be, or one is whole inside the other, which is
 * enough when a release credits its artists.
 */
function maySpellSameName(a: string, b: string): boolean {
  const [x, y] = [a, b].map((name) => ` ${normalizeForComparison(name)} `);
  return x.includes(y) || y.includes(x) || similarityScore(a, b) >= 0.7;
}

/** Every label, artist and venue an item names, a venue with its place. A text-only act is not an artist. */
function references(item: Record<string, unknown>): [NamedType, string, WantedVenue?][] {
  const list = (type: NamedType, value: unknown): [NamedType, string][] =>
    (Array.isArray(value) ? value : [value]).flatMap((entry): [NamedType, string][] => {
      const named = entry as { name?: unknown; text_only?: unknown } | null | undefined;
      const name = entry && typeof entry === "object" ? (named?.text_only ? "" : named?.name) : entry;
      return name ? [[type, String(name)]] : [];
    });
  return [
    ...list("label", item.label),
    ...list("label", item.labels),
    ...list("artist", item.artists),
    ...(Array.isArray(item.venues) ? item.venues : []).flatMap((entry): [NamedType, string, WantedVenue][] => {
      const name = (entry as { name?: unknown } | null)?.name;
      return name ? [["venue", String(name), listedVenue(item, { ...(entry as object), name: String(name) })]] : [];
    }),
  ];
}
