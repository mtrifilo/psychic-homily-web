import { FeedError } from "./types";

export type JSONObject = Record<string, unknown>;

export function isObject(value: unknown): value is JSONObject {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

/** Parse a feed body as JSON, failing as the source's fault when it is not. */
export function parseFeedJSON(body: string, kind: string): unknown {
  try {
    return JSON.parse(body);
  } catch {
    throw new FeedError(`${kind}: the response is not valid JSON`);
  }
}

/** The value as an object, or an empty one, for reading optional nested fields. */
export function objectOrEmpty(value: unknown): JSONObject {
  return isObject(value) ? value : {};
}
