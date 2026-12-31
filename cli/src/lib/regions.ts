/**
 * States, provinces and countries by name and code. A leaf module: the tables
 * are built while it loads.
 */

/** Names of states, provinces and nations by their code, under the code of their country. */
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
  GB: { eng: "England", sct: "Scotland", wls: "Wales", nir: "Northern Ireland", ni: "Northern Ireland" },
};

/** One meaning of a region's name: a country, or a state, province or nation within one. */
export interface Reading {
  country: string;
  state?: string;
  /** The state's code. */
  code?: string;
}

/** Country names in use that differ from the ones Intl gives. */
const COUNTRY_ALIASES: Record<string, string> = {
  usa: "US", "united states of america": "US", "the united states": "US", "the united states of america": "US", "great britain": "GB", "the netherlands": "NL",
  holland: "NL", "czech republic": "CZ", turkey: "TR", "hong kong": "HK", macau: "MO",
  myanmar: "MM", burma: "MM", palestine: "PS", "ivory coast": "CI", "republic of ireland": "IE", korea: "KR",
  "viet nam": "VN", "the bahamas": "BS", bosnia: "BA", macedonia: "MK", china: "CN", swaziland: "SZ",
};

/** A region's name for lookup: lower case, no accents, dots dropped ("D.C."), no "and", other punctuation as one space. */
export function regionName(s: unknown): string {
  if (typeof s !== "string") return "";
  return s
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase()
    .replace(/\./g, "")
    .replace(/[^\p{L}\p{N}\p{M}]+/gu, " ")
    .replace(/\band\b/g, " ")
    .replace(/\s+/g, " ")
    .trim();
}

/** Meanings by code and by name. A short code can have several ("wa" is Washington and Western Australia). */
export const COUNTRY_READINGS = new Map<string, Reading[]>();
export const STATE_READINGS = new Map<string, Reading[]>();

function addReading(map: Map<string, Reading[]>, key: string, reading: Reading): void {
  map.set(key, [...(map.get(key) ?? []), reading]);
}

const countryNames = new Intl.DisplayNames(["en"], { type: "region", fallback: "none" });
const LETTERS = [..."ABCDEFGHIJKLMNOPQRSTUVWXYZ"];
for (const code of LETTERS.flatMap((a) => LETTERS.map((b) => a + b))) {
  const name = countryNames.of(code);
  if (!name) continue;
  const country = regionName(name);
  addReading(COUNTRY_READINGS, code.toLowerCase(), { country });
  if (!COUNTRY_READINGS.has(country)) addReading(COUNTRY_READINGS, country, { country });
}
for (const [alias, code] of Object.entries(COUNTRY_ALIASES)) {
  addReading(COUNTRY_READINGS, alias, { country: regionName(countryNames.of(code)) });
}
for (const [countryCode, states] of Object.entries(STATES)) {
  const country = regionName(countryNames.of(countryCode));
  for (const [code, name] of Object.entries(states)) {
    const reading = { country, state: regionName(name), code };
    addReading(STATE_READINGS, code, reading);
    addReading(STATE_READINGS, reading.state, reading);
  }
}

/** Whether a stated country is the United States. */
export function isUnitedStates(country: string): boolean {
  const us = COUNTRY_READINGS.get("us")![0].country;
  return (COUNTRY_READINGS.get(regionName(country)) ?? []).some((reading) => reading.country === us);
}
