/**
 * The time zone a venue's shows are written in, decided before anything is
 * written. Every writer of a show's times asks here, so none of them stores a
 * local date or clock in a zone nobody stated: when no zone is known, the
 * answer says so and the caller leaves the show, or its times, out.
 */
import { APIError, type APIClient } from "./api";
import { isUnitedStates, regionName, STATE_READINGS } from "./regions";
import { lookup, once } from "./lookup";
import { hasTimezoneForState, isUSZone, knownTimezone } from "./timezone";
import { placeLabel } from "./venueMatch";

/** A venue's place as its row holds it, or as it will when the venue is created. */
export interface ZonePlace {
  city?: string;
  state?: string;
  country?: string;
  /** A country the file states and the API is not given, so that its answer can be of another country's city. */
  unsentCountry?: string;
  /** The zone stored on the venue, when it has one. */
  timezone?: string | null;
}

/** `lookup` is the zone the API gives a venue at that place; `noLookup` marks an API that cannot say. */
export type VenueZone =
  | { timezone: string; source: "venue" | "state" | "lookup" }
  | { timezone?: undefined; source?: undefined; why: string; noLookup?: boolean };

/**
 * Answers for a place. A stored zone counts first, then a US state code, then
 * the API's lookup. With `savedFirst` the lookup counts first: the run stores
 * that venue, or its corrected place, zone and all, before its shows.
 */
export type ZoneOf = (place: ZonePlace, savedFirst?: boolean) => Promise<VenueZone>;

/** The country a place is in when the API is not told: the stated one, else the only one with such a state. */
function untoldCountry({ state, country, unsentCountry }: ZonePlace): string | undefined {
  if (country?.trim()) return undefined;
  if (unsentCountry?.trim()) return unsentCountry;
  const countries = new Set((STATE_READINGS.get(regionName(state)) ?? []).map((reading) => reading.country));
  return countries.size === 1 ? [...countries][0] : undefined;
}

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
          if (err instanceof APIError && err.status === 404) return { why: "this API cannot look up a time zone", noLookup: true };
          throw err;
        }
      }),
    ({ city, state, country }) => JSON.stringify([city, state, country]),
  );

  return async (place, savedFirst = false) => {
    const stored = knownTimezone({ timezone: place.timezone });
    // The API reads a US state code as the US whatever the country, for the zone
    // it stores and for its lookup: Milan, MI, Italy gets Milan in Michigan's.
    const country = place.country?.trim() || place.unsentCountry?.trim();
    const misread = !!country && !isUnitedStates(country) && hasTimezoneForState(place.state);
    if (misread && (!stored || isUSZone(stored))) {
      return { why: `its state "${place.state}" is a US state code, and its country is not the US` };
    }
    if (stored && !savedFirst) return { timezone: stored, source: "venue" };
    const byState = knownTimezone({ state: place.state, country: place.country });
    if (byState && !savedFirst) return { timezone: byState, source: "state" };
    const found = place.city ? await ask(place) : { why: "it has no city" };
    if (found.timezone === undefined) return byState ? { timezone: byState, source: "state" } : found;
    // Without a country the API takes the largest city of the name in the world:
    // Perth, Scotland gets the Australian one.
    const untold = hasTimezoneForState(place.state) ? undefined : untoldCountry(place);
    if (untold && (await ask({ ...place, country: untold })).timezone !== found.timezone) {
      return { why: `without its country the API takes it for another city than the one in ${untold}` };
    }
    return found;
  };
}
