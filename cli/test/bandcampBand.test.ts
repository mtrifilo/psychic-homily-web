import { describe, expect, test } from "bun:test";
import {
  heldFromElsewhere,
  isGenericTitle,
  isSelfTitled,
  judgePage,
  matchingTitles,
  titleKey,
  type BandcampPage,
  type OurArtist,
} from "../src/lib/bandcampBand";

const PAGE_LINK = "https://somaband.bandcamp.com/album/x";
const ELSEWHERE = "https://open.spotify.com/album/abc";

function page(titles: string[], over: Partial<BandcampPage> = {}): BandcampPage {
  return {
    artist_id: 1,
    artist_name: "Soma Band",
    page_url: "https://somaband.bandcamp.com",
    page_name: "Soma Band",
    page_location: null,
    releases: titles.map((title) => ({ title, url: PAGE_LINK })),
    ...over,
  };
}

const artist: OurArtist = { name: "Soma Band", bandcamp: "https://somaband.bandcamp.com" };

/** Judge a page against our titles, each held with the given links. */
function judge(p: BandcampPage, ourTitles: string[], links: string[] = [ELSEWHERE], who: OurArtist = artist) {
  const ours = ourTitles.map((title, i) => ({ id: i + 1, title }));
  return judgePage(p, who, ours, new Map(ours.map((r) => [r.id, links])));
}

describe("judgePage", () => {
  test("a title we hold from elsewhere confirms on its own", () => {
    const result = judge(page(["Glass Harbor"]), ["Other", "GLASS  harbor!"]);
    expect(result.same).toBe(true);
    expect(result.reasons).toEqual(['same title: "Glass Harbor" (our release 2)']);
  });

  test("the home city confirms on its own", () => {
    const result = judge(page([], { page_location: "Austin, Texas" }), [], [], { ...artist, city: "Austin", state: "TX" });
    expect(result.same).toBe(true);
  });

  test("a title whose only link is the page does not confirm", () => {
    const result = judge(page(["Glass Harbor"]), ["Glass Harbor"], [PAGE_LINK]);
    expect(result.same).toBe(false);
    expect(result.reasons[0]).toContain('only from this page: "Glass Harbor"');
  });

  test("a match with no links says so, and a linked match is preferred", () => {
    expect(judge(page(["Glass Harbor"]), ["Glass Harbor"], []).reasons[0]).toContain("no link to show its source");
    const ours = [{ id: 1, title: "Glass Harbor" }, { id: 2, title: "Low Tide" }];
    const links = new Map([[1, []], [2, [ELSEWHERE]]]);
    expect(judgePage(page(["Glass Harbor", "Low Tide"]), artist, ours, links).reasons).toEqual(['same title: "Low Tide" (our release 2)']);
  });

  test("a release both sides have only on a label's Bandcamp page does not confirm", () => {
    const label = "https://somelabel.bandcamp.com/album/glass-harbor";
    const p = page([], { releases: [{ title: "Glass Harbor", url: label }] });
    expect(judge(p, ["Glass Harbor"], [label]).same).toBe(false);
  });

  test("one title from elsewhere confirms although another came from the page", () => {
    const ours = [{ id: 1, title: "Glass Harbor" }, { id: 2, title: "Low Tide" }];
    const links = new Map([[1, [PAGE_LINK]], [2, [ELSEWHERE]]]);
    expect(judgePage(page(["Glass Harbor", "Low Tide"]), artist, ours, links).same).toBe(true);
  });

  test.each(["Demo", "Live", "EP", "Demo 2019", "VI", "Soma Band", "Soma Band EP"])("the title %s does not confirm", (title: string) => {
    const result = judge(page([title]), [title]);
    expect(result.same).toBe(false);
    expect(result.reasons[0]).toContain("generic or self-titled");
  });

  test.each([
    ["state", { state: "TX" }],
    ["country", { country: "United States" }],
  ])("the same %s alone does not confirm", (_: string, place: Partial<OurArtist>) => {
    expect(judge(page([], { page_location: "Austin, Texas" }), [], [], { ...artist, ...place }).same).toBe(false);
  });

  test("an artist with no city and no titles is held, with a reason per signal", () => {
    const result = judge(page(["Glass Harbor"], { page_location: "Austin, Texas" }), []);
    expect(result).toEqual({ same: false, by: null, reasons: ["we have no titles", "we have no home city"] });
  });

  test("a page under another name is noted, whatever the verdict", () => {
    const note = 'note: the page is named "Big Label"';
    expect(judge(page(["Glass Harbor"], { page_name: "Big Label" }), ["Glass Harbor"])).toEqual({
      same: true,
      by: "title",
      reasons: ['same title: "Glass Harbor" (our release 1)', note],
    });
    expect(judge(page(["Glass Harbor"], { page_name: "Big Label" }), []).reasons).toContain(note);
    expect(judge(page(["Glass Harbor"], { page_name: "The Soma Band" }), ["Glass Harbor"]).reasons).toHaveLength(1);
  });

  test("a match whose links were not loaded is an error, not a verdict", () => {
    expect(() => judgePage(page(["Glass Harbor"]), artist, [{ id: 9, title: "Glass Harbor" }], new Map())).toThrow("release 9");
  });
});

describe("titles", () => {
  test("compare without case, accents, spaces and punctuation", () => {
    expect(titleKey("So Be It (C&S Cover)")).toBe(titleKey("so be it - c & s cóver"));
    expect(titleKey("Glass Harbor II")).not.toBe(titleKey("Glass Harbor"));
  });

  test("a title with no letters or digits never matches", () => {
    expect(titleKey("!!!")).toBeNull();
    expect(judge(page(["???"]), ["!!!"]).same).toBe(false);
  });

  test("titles in other scripts match", () => {
    expect(judge(page(["Кино"]), ["кино"]).same).toBe(true);
  });

  test.each(["Demos", "Live Session", "E.P.", "S/T", "Self-Titled", "Untitled", "Vol. 2", "The Singles", "1984", "XIV", "Demo (March 2020)", "EP1", "Demo2", "1st Demo", "B-Sides", "Discography", "Intro", "Rough Mixes", "Demo Sept 2019"])(
    "%s is generic",
    (title: string) => {
      expect(isGenericTitle(title)).toBe(true);
    },
  );

  test.each(["The Womb", "Kill the Kool", "Live at the Smell", "Closure", "Civic", "Demolition", "Area51"])("%s is not generic", (title: string) => {
    expect(isGenericTitle(title)).toBe(false);
  });

  test("self-titled covers the name with and without its article", () => {
    expect(isSelfTitled("Spits", "The Spits")).toBe(true);
    expect(isSelfTitled("The Spits (Live)", "Spits")).toBe(true);
    expect(isSelfTitled("SpahnRanch", "Spahn Ranch")).toBe(true);
    expect(isSelfTitled("Spits in the Wind", "The Spits")).toBe(false);
  });

  test("the page's own band name counts as self-titled too", () => {
    expect(matchingTitles(page(["Other Name"], { page_name: "Other Name" }), artist, [{ id: 1, title: "Other Name" }])).toEqual([]);
  });
});

describe("heldFromElsewhere", () => {
  test("a release with no links did not come from the release pass", () => {
    expect(heldFromElsewhere([], page([]), artist)).toBe(true);
  });

  test("one link leading elsewhere is enough", () => {
    expect(heldFromElsewhere([PAGE_LINK, ELSEWHERE], page([]), artist)).toBe(true);
  });

  test("another Bandcamp page is elsewhere", () => {
    expect(heldFromElsewhere(["https://somelabel.bandcamp.com/album/x"], page([]), artist)).toBe(true);
  });

  test.each(["http://WWW.somaband.bandcamp.com/track/y", "https://bandcamp.com/EmbeddedPlayer/album=1", "not a url", "mailto:a@b.co"])(
    "%s is not elsewhere",
    (link: string) => {
      expect(heldFromElsewhere([link], page([]), artist)).toBe(false);
    },
  );

  test("the stored address and the page's release links are the same page", () => {
    const moved = page([], { page_url: "https://music.somaband.com", releases: [{ title: "x", url: "https://soma2.bandcamp.com/album/x" }] });
    expect(heldFromElsewhere([PAGE_LINK], moved, artist)).toBe(false);
    expect(heldFromElsewhere(["https://soma2.bandcamp.com/album/x"], moved, artist)).toBe(false);
    expect(heldFromElsewhere([PAGE_LINK], moved, { ...artist, bandcamp: "somaband.bandcamp.com" })).toBe(false);
  });

  test("with only an own-domain address known, no Bandcamp link counts as elsewhere", () => {
    const own = page([], { page_url: "https://music.somaband.com" });
    const noAddress = { ...artist, bandcamp: null };
    expect(heldFromElsewhere([PAGE_LINK], own, noAddress)).toBe(false);
    expect(heldFromElsewhere([ELSEWHERE], own, noAddress)).toBe(true);
  });
});
