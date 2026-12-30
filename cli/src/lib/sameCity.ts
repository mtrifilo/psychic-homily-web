/**
 * Whether the place a Bandcamp page shows is an artist's home city.
 *
 * Bandcamp writes a place as "City, Region" ("Austin, Texas", "London, UK").
 * The city names have to be equal; a state or country alone never matches.
 * Many of our records have a city with no state or country, so a missing region
 * is no reason to refuse. Only a region we hold that contradicts the page's is:
 * "Portland, Maine" is not Portland, OR.
 *
 * A short code can name two places ("CA" is California and Canada). Every
 * reading is kept, and two regions contradict each other only when no reading
 * of one fits any reading of the other.
 */
import { COUNTRY_READINGS, regionName, STATE_READINGS, type Reading } from "./regions";

export interface HomePlace {
  city?: string | null;
  state?: string | null;
  country?: string | null;
}

export interface CityComparison {
  same: boolean;
  /** Why, in words a reviewer can check against both sides. */
  detail: string;
}

/** Every meaning of a region that may be a state or a country; none when it is not recognised. */
function readingsOf(key: string): Reading[] {
  return [...(STATE_READINGS.get(key) ?? []), ...(COUNTRY_READINGS.get(key) ?? [])];
}

/** The meanings of our country field. It holds a nation ("Scotland") only when no country has that name. */
function countryReadings(key: string): Reading[] {
  return COUNTRY_READINGS.get(key) ?? STATE_READINGS.get(key) ?? [];
}

function fits(a: Reading, b: Reading): boolean {
  return a.country === b.country && (!a.state || !b.state || a.state === b.state);
}

export function placeText(place: HomePlace): string {
  return [place.city, place.state, place.country].filter((p) => p && p.trim() !== "").join(", ");
}

export function compareCity(pageLocation: string | null, home: HomePlace): CityComparison {
  const parts = (pageLocation ?? "").split(",").map(regionName).filter((p) => p !== "");
  const ourCity = regionName(home.city);
  if (parts.length === 0) return { same: false, detail: "the page shows no place" };
  if (ourCity === "") return { same: false, detail: "we have no home city" };
  const theirs = `the page says ${pageLocation}, we have ${placeText(home)}`;
  // A lone name may be a state or a country ("New York", "Georgia").
  if (parts.length === 1) {
    return { same: false, detail: `the page's place does not say which part is the city: ${theirs}` };
  }
  const [pageCity, ...pageRegions] = parts;
  if (pageCity !== ourCity) return { same: false, detail: `different city: ${theirs}` };

  const state = regionName(home.state);
  const country = regionName(home.country);
  if (!state && !country) {
    return { same: true, detail: `same city, and we hold no state or country: ${theirs}` };
  }
  const recognised = (list: Reading[][]): Reading[][] => list.filter((readings) => readings.length > 0);
  const ours = recognised([readingsOf(state), countryReadings(country)]);
  const page = recognised(pageRegions.map(readingsOf));
  if (ours.length === 0 || page.length === 0) {
    return { same: true, detail: `same city, but the regions could not be compared: ${theirs}` };
  }
  const contradicted = ours.some((o) => page.some((p) => !o.some((a) => p.some((b) => fits(a, b)))));
  return contradicted
    ? { same: false, detail: `same city name in a different state or country: ${theirs}` }
    : { same: true, detail: `same city: ${theirs}` };
}
