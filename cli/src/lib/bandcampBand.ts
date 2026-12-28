/**
 * Whether a Bandcamp page belongs to the artist we store its address on.
 *
 * Two bands can share a name, so a stored address is not proof. A page is the
 * same band when a title on it equals a title we hold from another source, or
 * when it shows the artist's home city. Everything else is held for a person.
 *
 * Pure: the caller loads both sides.
 */
import { normalizeForComparison } from "./duplicates";
import { compareCity, type HomePlace } from "./sameCity";

export interface PageRelease {
  title: string;
  url: string;
}

/** One artist's Bandcamp page as the release pass saved it. */
export interface BandcampPage {
  artist_id: number;
  artist_name: string;
  page_url: string;
  page_name: string;
  /** The place exactly as the page shows it; null when it shows none. */
  page_location: string | null;
  releases: PageRelease[];
}

export interface OurArtist extends HomePlace {
  name: string;
  /** The Bandcamp address stored on the artist. */
  bandcamp?: string | null;
}

export interface OurRelease {
  id: number;
  title: string;
}

export interface Judgement {
  same: boolean;
  /** The signal that confirmed the page; null when it is held. */
  by: "title" | "city" | null;
  /** One line per signal: the one that confirmed, or why neither did. */
  reasons: string[];
}

/** Titles compare without case, accents, spaces or punctuation. Null when nothing comparable is left. */
export function titleKey(title: string): string | null {
  const key = normalizeForComparison(title).replace(/[^\p{L}\p{N}\p{M}]+/gu, "");
  return /[\p{L}\p{N}]/u.test(key) ? key : null;
}

function words(s: string): string[] {
  return normalizeForComparison(s).split(/[^\p{L}\p{N}\p{M}]+/u).filter((w) => w !== "");
}

/** Words that name a format or an occasion. A title made only of these says nothing about whose it is. */
const GENERIC_WORDS = new Set(
  (
    "a an the and of at in on from our my s t e p l " +
    "demo demos demonstration ep eps lp lps album albums single singles split tape tapes cassette cd vinyl " +
    "7 10 12 inch side sides promo promotional preview sampler compilation comp collection anthology " +
    "discography b live session sessions set concert show tour radio studio recording recordings recorded " +
    "track tracks song songs tune tunes music mix mixes mixtape remix remixes remixed remaster remastered " +
    "instrumental instrumentals acoustic cover covers version versions rarities outtakes unreleased " +
    "early old new first second third fourth debut latest best greatest hits " +
    "untitled titled self vol volume pt part no number edition deluxe bonus " +
    "one two three four five six seven eight nine ten " +
    "january february march april may june july august september october november december " +
    "jan feb mar apr jun jul aug sep sept oct nov dec " +
    "spring summer autumn fall winter " +
    "intro outro interlude rough digital full"
  ).split(" "),
);

/** Digits, an ordinal, or a Roman numeral up to 39: many bands number their records. */
const NUMERAL = /^(?:\d+(?:st|nd|rd|th)?|(?=.)x{0,3}(?:ix|iv|v?i{0,3}))$/;

export function isGenericTitle(title: string): boolean {
  const generic = (w: string): boolean => GENERIC_WORDS.has(w) || NUMERAL.test(w);
  // "EP1" and "Demo2" are a generic word and a number.
  return words(title).every((w) => generic(w) || (w.match(/\d+|\D+/g) ?? []).every(generic));
}

/** Whether a title is the band's own name, alone or with only generic words around it. */
export function isSelfTitled(title: string, bandName: string): boolean {
  const dropThe = (list: string[]): string[] => (list[0] === "the" && list.length > 1 ? list.slice(1) : list);
  const name = dropThe(words(bandName));
  if (name.length === 0) return titleKey(title) === null;
  if (titleKey(title) === name.join("") || titleKey(title) === `the${name.join("")}`) return true;
  const inTitle = words(title);
  for (let i = 0; i + name.length <= inTitle.length; i++) {
    if (name.every((w, j) => inTitle[i + j] === w)) {
      const rest = [...inTitle.slice(0, i), ...inTitle.slice(i + name.length)];
      if (isGenericTitle(rest.join(" "))) return true;
    }
  }
  return false;
}

/** Whether the page carries our artist's name, article aside. A label's page does not. */
export function namesAgree(page: BandcampPage, artist: OurArtist): boolean {
  const key = (name: string): string | null => titleKey(name.trim().replace(/^the\s+(?=\S)/i, ""));
  return key(page.page_name) === key(artist.name);
}

export interface TitleMatch {
  pageTitle: string;
  release: OurRelease;
}

/** Whether a title on the page can identify a band at all. */
function identifies(title: string, page: BandcampPage, artist: OurArtist): boolean {
  return (
    titleKey(title) !== null &&
    !isGenericTitle(title) &&
    !isSelfTitled(title, artist.name) &&
    !isSelfTitled(title, page.page_name)
  );
}

/** Our releases whose title is on the page, leaving out titles that identify no band. */
export function matchingTitles(page: BandcampPage, artist: OurArtist, ours: OurRelease[]): TitleMatch[] {
  const onPage = new Map<string, string>();
  for (const { title } of page.releases) {
    const key = titleKey(title);
    if (key !== null && identifies(title, page, artist)) onPage.set(key, title);
  }
  return ours.flatMap((release) => {
    const key = titleKey(release.title);
    const pageTitle = key === null ? undefined : onPage.get(key);
    return pageTitle === undefined ? [] : [{ pageTitle, release }];
  });
}

/** The host of an http(s) address, or null. An address with no scheme is read as https. */
export function hostOf(url: string | null | undefined): string | null {
  if (!url) return null;
  try {
    const address = url.trim();
    const parsed = new URL(/^[a-z][a-z0-9+.-]*:/i.test(address) ? address : `https://${address}`);
    if (parsed.protocol !== "https:" && parsed.protocol !== "http:") return null;
    const host = parsed.hostname.toLowerCase().replace(/\.$/, "").replace(/^www\./, "");
    // A relative path ("/album/x") parses as a host with no dot.
    return host.includes(".") ? host : null;
  } catch {
    return null;
  }
}

function isBandcampHost(host: string): boolean {
  return host === "bandcamp.com" || host.endsWith(".bandcamp.com");
}

/**
 * Whether we hold a release from somewhere other than this page, judged by its
 * links: it has one that leads elsewhere, or it has none. The release pass
 * writes a link with every release, so one without came another way, unless its
 * link was removed since; judgePage says so when it relies on such a release.
 *
 * A page can answer to several addresses, so the stored address and the page's
 * own release links count as the page too. When none of those is a
 * *.bandcamp.com address (a page on its own domain), no Bandcamp link can be
 * told apart from the page, so none counts as elsewhere.
 */
export function heldFromElsewhere(links: string[], page: BandcampPage, artist: OurArtist): boolean {
  if (links.length === 0) return true;
  const pageHosts = new Set(
    [page.page_url, artist.bandcamp, ...page.releases.map((r) => r.url)]
      .map(hostOf)
      .filter((h): h is string => h !== null),
  );
  const addressKnown = [...pageHosts].some((h) => h.endsWith(".bandcamp.com"));
  return links.some((link) => {
    const host = hostOf(link);
    if (host === null || pageHosts.has(host)) return false;
    if (!isBandcampHost(host)) return true;
    return addressKnown && host !== "bandcamp.com";
  });
}

/**
 * Judge a page. `linksOf` holds the external links of every release in
 * matchingTitles(page, artist, ours).
 */
export function judgePage(
  page: BandcampPage,
  artist: OurArtist,
  ours: OurRelease[],
  linksOf: ReadonlyMap<number, string[]>,
): Judgement {
  const nameNote = namesAgree(page, artist) ? [] : [`note: the page is named "${page.page_name}"`];
  const matches = matchingTitles(page, artist, ours);
  const linksFor = ({ release }: TitleMatch): string[] => {
    const links = linksOf.get(release.id);
    if (links === undefined) throw new Error(`the links of release ${release.id} were not loaded`);
    return links;
  };
  const elsewhere = matches.filter((m) => heldFromElsewhere(linksFor(m), page, artist));
  const fromElsewhere = elsewhere.find((m) => linksFor(m).length > 0) ?? elsewhere[0];
  if (fromElsewhere) {
    const unsourced = linksFor(fromElsewhere).length === 0 ? ", which has no link to show its source" : "";
    return {
      same: true,
      by: "title",
      reasons: [
        `same title: "${fromElsewhere.pageTitle}" (our release ${fromElsewhere.release.id}${unsourced})`,
        ...nameNote,
      ],
    };
  }

  const city = compareCity(page.page_location, artist);
  if (city.same) return { same: true, by: "city", reasons: [city.detail, ...nameNote] };

  return { same: false, by: null, reasons: [titleReason(page, matches, ours), city.detail, ...nameNote] };
}

function titleReason(page: BandcampPage, matches: TitleMatch[], ours: OurRelease[]): string {
  if (matches.length > 0) {
    const titles = matches.map((m) => `"${m.pageTitle}"`).join(", ");
    return `every shared title is one we have only from this page: ${titles}`;
  }
  if (page.releases.length === 0) return "the page lists no titles";
  if (ours.length === 0) return "we have no titles";
  const ourKeys = new Set(ours.map((r) => titleKey(r.title)));
  const shared = page.releases.filter((r) => titleKey(r.title) !== null && ourKeys.has(titleKey(r.title)));
  if (shared.length > 0) {
    return `the only shared titles are generic or self-titled: ${shared.map((r) => `"${r.title}"`).join(", ")}`;
  }
  return "no title in common";
}
