/**
 * Whether the place a Bandcamp page shows is an artist's home city.
 *
 * Bandcamp writes a place as "City, Region" ("Austin, Texas", "London, UK").
 * The city has to match; a state or country alone never does. Two places that
 * share a city name but not a region ("Portland, Maine" and Portland, OR) are
 * different cities, so a city name counts only when something we hold settles
 * which city it is.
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

const US_STATES: Record<string, string> = {
  al: "alabama", ak: "alaska", az: "arizona", ar: "arkansas", ca: "california", co: "colorado",
  ct: "connecticut", de: "delaware", dc: "district of columbia", fl: "florida", ga: "georgia",
  hi: "hawaii", id: "idaho", il: "illinois", in: "indiana", ia: "iowa", ks: "kansas",
  ky: "kentucky", la: "louisiana", me: "maine", md: "maryland", ma: "massachusetts",
  mi: "michigan", mn: "minnesota", ms: "mississippi", mo: "missouri", mt: "montana",
  ne: "nebraska", nv: "nevada", nh: "new hampshire", nj: "new jersey", nm: "new mexico",
  ny: "new york", nc: "north carolina", nd: "north dakota", oh: "ohio", ok: "oklahoma",
  or: "oregon", pa: "pennsylvania", ri: "rhode island", sc: "south carolina",
  sd: "south dakota", tn: "tennessee", tx: "texas", ut: "utah", vt: "vermont", va: "virginia",
  wa: "washington", wv: "west virginia", wi: "wisconsin", wy: "wyoming",
};

const CA_PROVINCES: Record<string, string> = {
  ab: "alberta", bc: "british columbia", mb: "manitoba", nb: "new brunswick",
  nl: "newfoundland and labrador", ns: "nova scotia", nt: "northwest territories",
  nu: "nunavut", on: "ontario", pe: "prince edward island", qc: "quebec", sk: "saskatchewan",
  yt: "yukon",
};

const UK_NATIONS = ["england", "scotland", "wales", "northern ireland"];

const COUNTRIES: Record<string, string> = {
  us: "united states", usa: "united states", "united states of america": "united states",
  uk: "united kingdom", gb: "united kingdom", "great britain": "united kingdom",
  ca: "canada", au: "australia", nz: "new zealand", ie: "ireland", de: "germany", fr: "france",
  es: "spain", it: "italy", nl: "netherlands", "the netherlands": "netherlands", be: "belgium",
  se: "sweden", no: "norway", dk: "denmark", fi: "finland", jp: "japan", mx: "mexico",
  br: "brazil", ar: "argentina", cl: "chile", at: "austria", ch: "switzerland", pl: "poland",
  pt: "portugal", ua: "ukraine",
};

/** The country a state, province or nation belongs to, by its full name. */
const COUNTRY_OF_REGION = new Map<string, string>([
  ...Object.values(US_STATES).map((s): [string, string] => [s, "united states"]),
  ...Object.values(CA_PROVINCES).map((s): [string, string] => [s, "canada"]),
  ...UK_NATIONS.map((s): [string, string] => [s, "united kingdom"]),
]);

/** Lower case, no accents, dots dropped ("D.C."), other punctuation as one space. */
function placeKey(s: string | null | undefined): string {
  return normalizeForComparison(s ?? "")
    .replace(/\./g, "")
    .replace(/[^\p{L}\p{N}\p{M}]+/gu, " ")
    .trim();
}

function stateName(key: string): string {
  return US_STATES[key] ?? CA_PROVINCES[key] ?? key;
}

function countryName(key: string): string {
  return COUNTRIES[key] ?? key;
}

/** Whether the region a page shows is our state, or our country. */
function regionAgrees(pageRegion: string, state: string, country: string): boolean {
  const asState = stateName(pageRegion);
  const asCountry = countryName(pageRegion);
  if (state && asState === stateName(state)) return true;
  const ourCountry = country ? countryName(country) : COUNTRY_OF_REGION.get(stateName(state));
  return ourCountry !== undefined && asCountry === ourCountry;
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
  if (parts[0] !== ourCity) return { same: false, detail: `different city: ${theirs}` };
  const state = placeKey(home.state);
  const country = placeKey(home.country);
  if (!regionAgrees(parts[1], state, country)) {
    const needsState = !state && (!country || COUNTRY_OF_REGION.get(stateName(parts[1])) === countryName(country));
    const why = needsState ? "we hold no state or country that settles which city" : "the region does not match";
    return { same: false, detail: `same city name, but ${why}: ${theirs}` };
  }
  return { same: true, detail: `same city: ${theirs}` };
}
