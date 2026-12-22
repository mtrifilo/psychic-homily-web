/**
 * The billing levels the API accepts on `festival_artists.billing_tier`.
 *
 * A client-side mirror of the backend's `catalog.BillingTiers` (headliner
 * first). The backend is the enforcement point and answers anything else with
 * 422; validating here names the vocabulary before a request goes out.
 *
 * `headliner` is stated only by the official poster's top line, the separate
 * top line on the festival's own lineup page, or the festival or press saying
 * "headlined by" / "headlining". `dj` and `host` only when the source names
 * the act as one. Every other act is `not_stated`, which is also what an
 * absent key means: the API defaults to it.
 */
export const BILLING_TIER_VOCABULARY = ["headliner", "not_stated", "dj", "host"] as const;

/** Whether `value` is exactly one of the accepted billing levels. */
export function isValidBillingTier(value: string): boolean {
  return (BILLING_TIER_VOCABULARY as readonly string[]).includes(value);
}

/**
 * What a festival's lineup positions mean, mirroring the backend's
 * `festivals.lineup_order`: `source` when the artists are listed in the order
 * of the poster or the festival's own lineup page, `unknown` when no order is
 * known (the lineup then reads A to Z). The API defaults to `unknown`.
 */
export const LINEUP_ORDER_VOCABULARY = ["source", "unknown"] as const;

/** Whether `value` is exactly one of the accepted lineup orders. */
export function isValidLineupOrder(value: string): boolean {
  return (LINEUP_ORDER_VOCABULARY as readonly string[]).includes(value);
}

/**
 * The position to send for the act at `index` in the input's artists array.
 *
 * With `lineup_order: "source"` the array IS the source's order, so an act
 * with no explicit position takes its index. Otherwise only an explicit
 * position is sent; without one the API puts the act after the current last
 * act when the festival's stored order is "source", and at 0 otherwise.
 */
export function lineupPosition(
  lineupOrder: string | undefined,
  explicitPosition: number | undefined,
  index: number,
): number | undefined {
  if (explicitPosition !== undefined) return explicitPosition;
  return lineupOrder === "source" ? index : undefined;
}
