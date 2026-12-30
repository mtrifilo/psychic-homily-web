/** Reading the JSON files a person or an agent writes. */

export type Json = Record<string, unknown>;

export const isObject = (value: unknown): value is Json => value !== null && typeof value === "object" && !Array.isArray(value);
export const isId = (value: unknown): value is number => Number.isSafeInteger(value) && (value as number) > 0;

/** What is wrong with an object's keys, or null. A misspelled key would otherwise drop what it says without a word. */
export function unknownKey(value: Json, known: string[]): string | null {
  const unknown = Object.keys(value).find((key) => !known.includes(key));
  return unknown === undefined ? null : `"${unknown}" is not one of ${known.join(", ")}`;
}

export function object(value: unknown, where: string): Json {
  if (!isObject(value)) throw new Error(`${where} must be an object`);
  return value;
}

export function onlyKeys(value: Json, known: string[], where: string): void {
  const problem = unknownKey(value, known);
  if (problem) throw new Error(`${where}: ${problem}`);
}

export function parseJSON(text: string, what: string): unknown {
  try {
    return JSON.parse(text);
  } catch (err) {
    throw new Error(`the ${what} file is not JSON: ${err instanceof Error ? err.message : String(err)}`);
  }
}

/** The entries of a JSON file that is keyed by venue id, unchecked. Throws when the file is anything else. */
export function venueEntries(text: string, what: string): Map<number, unknown> {
  const venues = new Map<number, unknown>();
  for (const [id, value] of Object.entries(object(parseJSON(text, what), `the ${what} file`))) {
    if (!/^[1-9]\d*$/.test(id)) throw new Error(`the ${what} file: "${id}" is not a venue id`);
    venues.set(Number(id), value);
  }
  return venues;
}
