import * as display from "./display";
import { normalizeForComparison } from "./duplicates";

type NamedType = "label" | "artist" | "venue";

/**
 * The labels, artists and venues of one run whose lookup failed, so that no
 * later item naming one is written. By then the API may answer again: the name
 * would read as "not found", and a release would be created without that
 * artist, which no later run repairs.
 */
export class FailedItems {
  private keys = new Set<string>();

  add(type: string, name: unknown): void {
    this.keys.add(key(type, name));
  }

  /** The items that name nothing in this set; each of the others is reported as an error. */
  clear(type: string, items: Record<string, unknown>[]): Record<string, unknown>[] {
    return items.filter((item) => {
      const blocker = references(item).find(([t, name]) => this.keys.has(key(t, name)));
      if (!blocker) return true;
      const name = item.name ?? item.title ?? item.event_date ?? "(unnamed)";
      display.error(`${type} "${name}" not submitted: the ${blocker[0]} "${blocker[1]}" it names failed earlier in this run`);
      this.add(type, name);
      return false;
    });
  }
}

function key(type: string, name: unknown): string {
  return `${type}:${normalizeForComparison(String(name ?? ""))}`;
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
