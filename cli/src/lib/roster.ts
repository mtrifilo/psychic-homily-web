/**
 * Inline label-roster expansion.
 *
 * A label page (e.g. a record label's "Artists" page) is naturally expressed as
 * one label plus a roster of artists. This module lets a single batch item carry
 * that roster inline:
 *
 *   { "entity_type": "label", "name": "Sacred Bones Records",
 *     "artists": [{ "name": "Anika" }, { "name": "Amen Dunes" }] }
 *
 * rather than repeating `"label": "Sacred Bones Records"` on every artist item.
 *
 * Expansion is pure sugar: it rewrites the inline form into the flat form the
 * rest of the pipeline already understands — the label item (minus `artists`)
 * plus one `artist` item per roster entry, each with `label` injected. The
 * existing batch processing order (labels before artists) then creates the label
 * first and links each artist to it via the existing `artist.label` path.
 */

export interface RosterItem {
  entity_type?: string;
  name?: unknown;
  artists?: unknown;
  label?: unknown;
  [key: string]: unknown;
}

export interface RosterExpansion {
  items: RosterItem[];
  /** How many label items carried a non-empty inline roster. */
  expandedLabels: number;
  /** How many artist items were produced from those rosters. */
  expandedArtists: number;
}

/**
 * Normalize one roster entry into a flat artist batch item.
 *
 * Accepts either a bare name string (`"Anika"`) or a full artist object
 * (`{ name, city, tags, ... }`). The label name is injected as `label` unless
 * the entry already specifies its own (an explicit override wins). Any other
 * entry becomes an artist item with no usable name, so artist validation reports
 * it instead of it disappearing silently.
 */
function toArtistItem(
  entry: unknown,
  labelName: string | undefined,
): RosterItem {
  if (typeof entry === "string") {
    const name = entry.trim();
    const item: RosterItem = { entity_type: "artist", name };
    if (labelName) item.label = labelName;
    return item;
  }

  if (entry && typeof entry === "object") {
    const obj = entry as Record<string, unknown>;
    const item: RosterItem = { ...obj, entity_type: "artist" };
    const hasOwnLabel = typeof item.label === "string" && item.label;
    if (!hasOwnLabel && labelName) {
      item.label = labelName;
    }
    return item;
  }

  return { entity_type: "artist", name: entry };
}

/**
 * Expand any label items that carry an inline `artists` roster into a flat list
 * of label + artist items. Non-label items, and label items without a roster,
 * pass through unchanged. The `artists` key is stripped from label items, except
 * a malformed one, which label validation refuses.
 */
export function expandInlineRosters(items: RosterItem[]): RosterExpansion {
  const out: RosterItem[] = [];
  let expandedLabels = 0;
  let expandedArtists = 0;

  for (const item of items) {
    const isLabel = item?.entity_type === "label";
    const roster = isLabel ? item.artists : undefined;

    if (isLabel && Array.isArray(roster) && roster.length > 0) {
      const labelName = typeof item.name === "string" ? item.name : undefined;
      const { artists: _omit, ...labelItem } = item;
      out.push(labelItem);

      for (const entry of roster) {
        out.push(toArtistItem(entry, labelName));
        expandedArtists++;
      }
      expandedLabels++;
    } else if (isLabel && "artists" in item && (item.artists == null || Array.isArray(item.artists))) {
      // An empty roster: drop the key so it never hits the label API. Any other
      // value stays, and label validation refuses it.
      const { artists: _omit, ...labelItem } = item;
      out.push(labelItem);
    } else {
      out.push(item);
    }
  }

  return { items: out, expandedLabels, expandedArtists };
}

/**
 * Every artist name flat items state: the artist items themselves and the acts
 * other items credit, because a show creates its acts by name. A text-only act
 * is not an artist.
 */
export function artistNamesIn(items: RosterItem[]): string[] {
  return items.flatMap((item) => {
    const entries: unknown[] = item.entity_type === "artist" ? [item] : Array.isArray(item.artists) ? item.artists : [];
    return entries.flatMap((entry) => {
      const act = entry as { name?: unknown; text_only?: unknown } | string | null;
      const name = act && typeof act === "object" ? (act.text_only ? undefined : act.name) : act;
      return typeof name === "string" && name.trim() ? [name] : [];
    });
  });
}
