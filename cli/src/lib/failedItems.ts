import * as display from "./display";
import { similarityScore } from "./duplicates";

type NamedType = "label" | "artist" | "venue";

/** Types that only credit an artist by id, so one that is missing is left off. */
const CREDITING_TYPES = ["release", "festival"];

/** The score from which a lookup takes two names for the same one. */
const SAME_NAME_SCORE = 0.7;

/**
 * The labels, artists and venues of one run that failed, so that no later item
 * naming one is written without it: a release created without an artist is not
 * repaired by a later run.
 *
 * - After a failed lookup, whether the name exists is unknown: every item
 *   naming it is blocked.
 * - An artist that was not created blocks the types that credit it. A show
 *   still goes on, because the API creates its acts by name.
 */
export class FailedItems {
  private failed: { type: string; name: string; creditsOnly: boolean }[] = [];

  addFailedLookup(type: string, name: unknown): void {
    this.failed.push({ type, name: String(name ?? ""), creditsOnly: false });
  }

  addNotCreated(type: string, name: unknown): void {
    this.failed.push({ type, name: String(name ?? ""), creditsOnly: true });
  }

  private blocks(itemType: string, type: NamedType, name: string): boolean {
    return this.failed.some(
      (f) =>
        f.type === type &&
        (!f.creditsOnly || CREDITING_TYPES.includes(itemType)) &&
        similarityScore(f.name, name) >= SAME_NAME_SCORE,
    );
  }

  /** The items that name nothing in this set; each of the others is reported as an error. */
  clear(type: string, items: Record<string, unknown>[]): Record<string, unknown>[] {
    return items.filter((item) => {
      const blocker = references(item).find(([t, name]) => this.blocks(type, t, name));
      if (!blocker) return true;
      const name = item.name ?? item.title ?? item.event_date ?? "(unnamed)";
      display.error(`${type} "${name}" not submitted: the ${blocker[0]} "${blocker[1]}" it names failed earlier in this run`);
      this.addFailedLookup(type, name);
      return false;
    });
  }
}

/** Every label, artist and venue an item names. A text-only act is not an artist. */
function references(item: Record<string, unknown>): [NamedType, string][] {
  const list = (type: NamedType, value: unknown): [NamedType, string][] =>
    (Array.isArray(value) ? value : [value]).flatMap((entry): [NamedType, string][] => {
      if (typeof entry === "string") return entry ? [[type, entry]] : [];
      const named = entry as { name?: unknown; text_only?: unknown } | null | undefined;
      return typeof named?.name === "string" && !named.text_only ? [[type, named.name]] : [];
    });
  return [
    ...list("label", item.label),
    ...list("label", item.labels),
    ...list("artist", item.artists),
    ...list("venue", item.venues),
  ];
}
