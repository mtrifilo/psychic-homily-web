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
import { normalizeForComparison } from "./duplicates";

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

/** One meaning of a region's name: a country, or a state, province or nation within one. */
interface Reading {
  country: string;
  state?: string;
}

const STATES: Record<string, Record<string, string>> = {
  US: {
    al: "Alabama", ak: "Alaska", az: "Arizona", ar: "Arkansas", ca: "California", co: "Colorado",
    ct: "Connecticut", de: "Delaware", dc: "District of Columbia", fl: "Florida", ga: "Georgia",
    hi: "Hawaii", id: "Idaho", il: "Illinois", in: "Indiana", ia: "Iowa", ks: "Kansas",
    ky: "Kentucky", la: "Louisiana", me: "Maine", md: "Maryland", ma: "Massachusetts",
    mi: "Michigan", mn: "Minnesota", ms: "Mississippi", mo: "Missouri", mt: "Montana",
    ne: "Nebraska", nv: "Nevada", nh: "New Hampshire", nj: "New Jersey", nm: "New Mexico",
    ny: "New York", nc: "North Carolina", nd: "North Dakota", oh: "Ohio", ok: "Oklahoma",
    or: "Oregon", pa: "Pennsylvania", pr: "Puerto Rico", ri: "Rhode Island",
    sc: "South Carolina", sd: "South Dakota", tn: "Tennessee", tx: "Texas", ut: "Utah",
    vt: "Vermont", va: "Virginia", wa: "Washington", wv: "West Virginia", wi: "Wisconsin",
    wy: "Wyoming",
  },
  CA: {
    ab: "Alberta", bc: "British Columbia", mb: "Manitoba", nb: "New Brunswick",
    nl: "Newfoundland and Labrador", ns: "Nova Scotia", nt: "Northwest Territories",
    nu: "Nunavut", on: "Ontario", pe: "Prince Edward Island", qc: "Quebec",
    sk: "Saskatchewan", yt: "Yukon",
  },
  AU: {
    act: "Australian Capital Territory", nsw: "New South Wales", nt: "Northern Territory",
    qld: "Queensland", sa: "South Australia", tas: "Tasmania", vic: "Victoria",
    wa: "Western Australia",
  },
  GB: { eng: "England", sct: "Scotland", wls: "Wales", nir: "Northern Ireland" },
};

/** Country names in use that differ from the ones Intl gives. */
const COUNTRY_ALIASES: Record<string, string> = {
  usa: "US", "united states of america": "US", "great britain": "GB", "the netherlands": "NL",
  holland: "NL", "czech republic": "CZ", turkey: "TR", "hong kong": "HK", macau: "MO",
  myanmar: "MM", palestine: "PS", "ivory coast": "CI",
};

/** Lower case, no accents, dots dropped ("D.C."), no "and", other punctuation as one space. */
function placeKey(s: string | null | undefined): string {
  return normalizeForComparison(s ?? "")
    .replace(/\./g, "")
    .replace(/[^\p{L}\p{N}\p{M}]+/gu, " ")
    .replace(/\band\b/g, " ")
    .replace(/\s+/g, " ")
    .trim();
}

const COUNTRY_READINGS = new Map<string, Reading[]>();
const STATE_READINGS = new Map<string, Reading[]>();

function addReading(map: Map<string, Reading[]>, key: string, reading: Reading): void {
  map.set(key, [...(map.get(key) ?? []), reading]);
}

const countryNames = new Intl.DisplayNames(["en"], { type: "region", fallback: "none" });
const LETTERS = [..."ABCDEFGHIJKLMNOPQRSTUVWXYZ"];
for (const code of LETTERS.flatMap((a) => LETTERS.map((b) => a + b))) {
  const name = countryNames.of(code);
  if (!name) continue;
  const country = placeKey(name);
  addReading(COUNTRY_READINGS, code.toLowerCase(), { country });
  if (!COUNTRY_READINGS.has(country)) addReading(COUNTRY_READINGS, country, { country });
}
for (const [alias, code] of Object.entries(COUNTRY_ALIASES)) {
  addReading(COUNTRY_READINGS, alias, { country: placeKey(countryNames.of(code)) });
}
for (const [countryCode, states] of Object.entries(STATES)) {
  const country = placeKey(countryNames.of(countryCode));
  for (const [code, name] of Object.entries(states)) {
    const reading = { country, state: placeKey(name) };
    addReading(STATE_READINGS, code, reading);
    addReading(STATE_READINGS, reading.state, reading);
  }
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
  const parts = (pageLocation ?? "").split(",").map(placeKey).filter((p) => p !== "");
  const ourCity = placeKey(home.city);
  if (parts.length === 0) return { same: false, detail: "the page shows no place" };
  if (ourCity === "") return { same: false, detail: "we have no home city" };
  const theirs = `the page says ${pageLocation}, we have ${placeText(home)}`;
  // A lone name may be a state or a country ("New York", "Georgia").
  if (parts.length === 1) {
    return { same: false, detail: `the page's place does not say which part is the city: ${theirs}` };
  }
  const [pageCity, ...pageRegions] = parts;
  if (pageCity !== ourCity) return { same: false, detail: `different city: ${theirs}` };

  const state = placeKey(home.state);
  const country = placeKey(home.country);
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
