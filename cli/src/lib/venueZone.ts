/**
 * The time zone a venue's shows are written in, decided before anything is
 * written. Every writer of a show's times asks here, so none of them stores a
 * local date or clock in a zone nobody stated: when no zone is known, the
 * answer says so and the caller leaves the show, or its times, out.
 */
import { APIError, type APIClient } from "./api";
import { lookup, once } from "./lookup";
import { hasTimezoneForState, knownTimezone } from "./timezone";
import { placeLabel } from "./venueMatch";

/** A venue's place as its row holds it, or as it will when the venue is created. */
export interface ZonePlace {
  city?: string;
  state?: string;
  country?: string;
  /** The zone stored on the venue, when it has one. */
  timezone?: string | null;
}

/** `lookup` is the zone the API gives a venue at that place. */
export type VenueZone =
  | { timezone: string; source: "venue" | "state" | "lookup" }
  | { timezone?: undefined; source?: undefined; why: string };

/**
 * Answers for a place. A stored zone counts first, then a US state code, then
 * the API's lookup. With `createdFirst` the lookup counts before the state
 * code: that venue is stored, zone and all, before its shows are written.
 */
export type ZoneOf = (place: ZonePlace, createdFirst?: boolean) => Promise<VenueZone>;

/** The answers of one run; each place is looked up once. Rejects with a LookupError when the lookup fails. */
export function venueZones(client: APIClient): ZoneOf {
  const ask = once(
    ({ city, state, country }: ZonePlace) =>
      lookup(`time zone of ${placeLabel({ city, state, country })}`, async (): Promise<VenueZone> => {
        try {
          const params = { city: city ?? "", state: state ?? "", ...(country ? { country } : {}) };
          const { timezone } = await client.get<{ timezone?: string | null }>("/admin/venues/timezone", params);
          const known = knownTimezone({ timezone });
          return known ? { timezone: known, source: "lookup" } : { why: "the API does not find the city" };
        } catch (err) {
          // An API without this route answers 404; a place it does not find is a 200.
          if (err instanceof APIError && err.status === 404) return { why: "this API cannot look up a time zone" };
          throw err;
        }
      }),
    ({ city, state, country }) => JSON.stringify([city, state, country]),
  );

  return async (place, createdFirst = false) => {
    const stored = knownTimezone({ timezone: place.timezone });
    if (stored) return { timezone: stored, source: "venue" };
    const byState = knownTimezone({ state: place.state, country: place.country });
    if (byState && !createdFirst) return { timezone: byState, source: "state" };
    // The API reads such a state as the US one whatever the country, so its
    // answer would be the zone of a town in the wrong country.
    if (!byState && hasTimezoneForState(place.state)) return { why: `its state "${place.state}" is a US state code, and its country is not the US` };
    const found = place.city ? await ask(place) : { why: "it has no city" };
    return found.timezone === undefined && byState ? { timezone: byState, source: "state" } : found;
  };
}
