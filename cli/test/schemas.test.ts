import { describe, test, expect } from "bun:test";
import { readFileSync } from "fs";
import { join } from "path";
import {
  ARTIST_LIMITS,
  MAX_SHOW_ARTISTS,
  MAX_SHOW_PRICE,
  MAX_SHOW_VENUES,
  MIN_SHOW_PRICE,
  SHOW_ARTIST_LIMITS,
  SHOW_LIMITS,
  SHOW_VENUE_LIMITS,
  STATE_MAX_LENGTH,
  VENUE_LIMITS,
  validateArtist,
  validateVenue,
  validateShow,
  validateRelease,
  validateLabel,
  validateFestival,
  validateEntity,
} from "../src/lib/schemas";

describe("validateArtist", () => {
  test("passes with valid data", () => {
    const result = validateArtist({ name: "Radiohead" });
    expect(result.valid).toBe(true);
    expect(result.errors).toHaveLength(0);
  });

  test("fails when name is missing", () => {
    const result = validateArtist({});
    expect(result.valid).toBe(false);
    expect(result.errors).toHaveLength(1);
    expect(result.errors[0].field).toBe("name");
  });

  test("fails when name is empty string", () => {
    const result = validateArtist({ name: "" });
    expect(result.valid).toBe(false);
    expect(result.errors[0].field).toBe("name");
  });

  test("fails when name is whitespace only", () => {
    const result = validateArtist({ name: "   " });
    expect(result.valid).toBe(false);
  });

  test("fails when data is null", () => {
    const result = validateArtist(null);
    expect(result.valid).toBe(false);
    expect(result.errors[0].field).toBe("_root");
  });

  test("fails when data is not an object", () => {
    const result = validateArtist("string");
    expect(result.valid).toBe(false);
  });

  test("passes with extra fields", () => {
    const result = validateArtist({ name: "Radiohead", city: "Oxford", website: "https://radiohead.com" });
    expect(result.valid).toBe(true);
  });
});

describe("validateVenue", () => {
  test("passes with valid data", () => {
    const result = validateVenue({ name: "The Rebel Lounge", city: "Phoenix", state: "AZ" });
    expect(result.valid).toBe(true);
    expect(result.errors).toHaveLength(0);
  });

  test("fails when name is missing", () => {
    const result = validateVenue({ city: "Phoenix", state: "AZ" });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "name")).toBe(true);
  });

  test("fails when city is missing", () => {
    const result = validateVenue({ name: "The Rebel Lounge", state: "AZ" });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "city")).toBe(true);
  });

  test("fails when state is missing", () => {
    const result = validateVenue({ name: "The Rebel Lounge", city: "Phoenix" });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "state")).toBe(true);
  });

  test("fails when all required fields missing", () => {
    const result = validateVenue({});
    expect(result.valid).toBe(false);
    expect(result.errors).toHaveLength(3);
  });
});

describe("validateShow", () => {
  test("passes with valid data", () => {
    const result = validateShow({
      event_date: "2026-03-15",
      city: "Phoenix",
      state: "AZ",
      artists: [{ name: "Radiohead" }],
      venues: [{ name: "The Rebel Lounge", city: "Phoenix", state: "AZ" }],
    });
    expect(result.valid).toBe(true);
  });

  test("fails when event_date is missing", () => {
    const result = validateShow({
      city: "Phoenix",
      state: "AZ",
      artists: [{ name: "Radiohead" }],
      venues: [{ name: "The Rebel Lounge", city: "Phoenix", state: "AZ" }],
    });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "event_date")).toBe(true);
  });

  test("fails when city is missing", () => {
    const result = validateShow({
      event_date: "2026-03-15",
      state: "AZ",
      artists: [{ name: "Radiohead" }],
      venues: [{ name: "The Rebel Lounge", city: "Phoenix", state: "AZ" }],
    });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "city")).toBe(true);
  });

  test("fails when state is missing", () => {
    const result = validateShow({
      event_date: "2026-03-15",
      city: "Phoenix",
      artists: [{ name: "Radiohead" }],
      venues: [{ name: "The Rebel Lounge", city: "Phoenix", state: "AZ" }],
    });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "state")).toBe(true);
  });

  test("fails when artists array is empty", () => {
    const result = validateShow({
      event_date: "2026-03-15",
      city: "Phoenix",
      state: "AZ",
      artists: [],
      venues: [{ name: "The Rebel Lounge", city: "Phoenix", state: "AZ" }],
    });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "artists")).toBe(true);
  });

  test("fails when artists is missing", () => {
    const result = validateShow({
      event_date: "2026-03-15",
      city: "Phoenix",
      state: "AZ",
      venues: [{ name: "The Rebel Lounge", city: "Phoenix", state: "AZ" }],
    });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "artists")).toBe(true);
  });

  test("fails when venues array is empty", () => {
    const result = validateShow({
      event_date: "2026-03-15",
      city: "Phoenix",
      state: "AZ",
      artists: [{ name: "Radiohead" }],
      venues: [],
    });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "venues")).toBe(true);
  });

  test("fails when all required fields are missing", () => {
    const result = validateShow({});
    expect(result.valid).toBe(false);
    expect(result.errors).toHaveLength(5);
  });
});

describe("validateRelease", () => {
  const errorsFor = (labels: unknown) =>
    validateRelease({ title: "OK Computer", artists: ["Radiohead"], labels }).errors.map((e) => e.field);

  test("accepts labels by name, and with the address of a page", () => {
    for (const source_url of ["https://sub.pop/a?b=1#c", " http://sub.pop ", "https://-x.tumblr.com/a", "https://fa.wikipedia.org/wiki/می\u200cخواهم", "", null, undefined]) {
      expect(errorsFor(["K Records", { name: "Sub Pop", source_url }])).toEqual([]);
    }
  });

  test("refuses a label address that is not a full http or https one, and names the label", () => {
    for (const source_url of ["sub.pop/a", "ftp://sub.pop/a", "https:sub.pop", "https://a b", "https://...", "https://a.com/\u202emoc", "https://a.com/\u009b", "https://a.com/\u180e", "https://a.com/\u{e0041}", "the label's site", 7, ["https://sub.pop"]]) {
      expect(errorsFor(["K Records", { name: "Sub Pop", source_url }])).toEqual(["labels[1].source_url"]);
    }
  });

  test("refuses a label without a name", () => {
    for (const label of [null, 7, {}, { source_url: "https://sub.pop" }, { name: " " }]) {
      expect(errorsFor([label])).toEqual(["labels"]);
    }
  });

  test("passes with valid data", () => {
    const result = validateRelease({ title: "OK Computer", artists: ["Radiohead"] });
    expect(result.valid).toBe(true);
  });

  test("fails when title is missing", () => {
    const result = validateRelease({ artists: ["Radiohead"] });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "title")).toBe(true);
  });

  test("fails when artists is missing", () => {
    const result = validateRelease({ title: "OK Computer" });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "artists")).toBe(true);
  });

  test("fails when both missing", () => {
    const result = validateRelease({});
    expect(result.valid).toBe(false);
    expect(result.errors).toHaveLength(2);
  });
});

describe("validateLabel", () => {
  test("passes with valid data", () => {
    const result = validateLabel({ name: "Sacred Bones Records" });
    expect(result.valid).toBe(true);
  });

  test("fails when name is missing", () => {
    const result = validateLabel({});
    expect(result.valid).toBe(false);
    expect(result.errors[0].field).toBe("name");
  });

  test("fails when name is empty", () => {
    const result = validateLabel({ name: "" });
    expect(result.valid).toBe(false);
  });
});

describe("validateFestival", () => {
  test("passes with valid data", () => {
    const result = validateFestival({
      name: "M3F Festival 2026",
      series_slug: "m3f-festival",
      edition_year: 2026,
      start_date: "2026-03-01",
      end_date: "2026-03-02",
    });
    expect(result.valid).toBe(true);
  });

  test("fails when name is missing", () => {
    const result = validateFestival({
      series_slug: "m3f-festival",
      edition_year: 2026,
      start_date: "2026-03-01",
      end_date: "2026-03-02",
    });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "name")).toBe(true);
  });

  test("fails when series_slug is missing", () => {
    const result = validateFestival({
      name: "M3F Festival 2026",
      edition_year: 2026,
      start_date: "2026-03-01",
      end_date: "2026-03-02",
    });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "series_slug")).toBe(true);
  });

  test("fails when edition_year is missing", () => {
    const result = validateFestival({
      name: "M3F Festival 2026",
      series_slug: "m3f-festival",
      start_date: "2026-03-01",
      end_date: "2026-03-02",
    });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "edition_year")).toBe(true);
  });

  test("fails when start_date is missing", () => {
    const result = validateFestival({
      name: "M3F Festival 2026",
      series_slug: "m3f-festival",
      edition_year: 2026,
      end_date: "2026-03-02",
    });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "start_date")).toBe(true);
  });

  test("fails when end_date is missing", () => {
    const result = validateFestival({
      name: "M3F Festival 2026",
      series_slug: "m3f-festival",
      edition_year: 2026,
      start_date: "2026-03-01",
    });
    expect(result.valid).toBe(false);
    expect(result.errors.some((e) => e.field === "end_date")).toBe(true);
  });

  test("fails when all required fields are missing", () => {
    const result = validateFestival({});
    expect(result.valid).toBe(false);
    expect(result.errors).toHaveLength(5);
  });
});

describe("validateEntity", () => {
  test("dispatches to artist validator", () => {
    expect(validateEntity("artist", { name: "Test" }).valid).toBe(true);
    expect(validateEntity("artist", {}).valid).toBe(false);
  });

  test("dispatches to venue validator", () => {
    expect(validateEntity("venue", { name: "Test", city: "Phoenix", state: "AZ" }).valid).toBe(true);
    expect(validateEntity("venue", {}).valid).toBe(false);
  });

  test("dispatches to show validator", () => {
    expect(
      validateEntity("show", {
        event_date: "2026-03-15",
        city: "Phoenix",
        state: "AZ",
        artists: [{ name: "Test" }],
        venues: [{ name: "Test", city: "Phoenix", state: "AZ" }],
      }).valid,
    ).toBe(true);
    expect(validateEntity("show", {}).valid).toBe(false);
  });

  test("dispatches to release validator", () => {
    expect(validateEntity("release", { title: "Test", artists: ["Test"] }).valid).toBe(true);
    expect(validateEntity("release", {}).valid).toBe(false);
  });

  test("dispatches to label validator", () => {
    expect(validateEntity("label", { name: "Test" }).valid).toBe(true);
    expect(validateEntity("label", {}).valid).toBe(false);
  });

  test("dispatches to festival validator", () => {
    expect(
      validateEntity("festival", {
        name: "Test",
        series_slug: "test",
        edition_year: 2026,
        start_date: "2026-01-01",
        end_date: "2026-01-02",
      }).valid,
    ).toBe(true);
    expect(validateEntity("festival", {}).valid).toBe(false);
  });
});

describe("values the API refuses", () => {
  const artist = { name: "Act" };
  const venue = { name: "Room", city: "Phoenix", state: "AZ" };
  const show = { event_date: "2026-12-30", city: "Phoenix", state: "AZ", artists: [artist], venues: [venue] };
  const fields = (result: { errors: { field: string }[] }) => result.errors.map((e) => e.field);

  const LONG = "Lower Saxony";
  test.each([
    ["artist", validateArtist({ ...artist, state: LONG }), "state"],
    ["venue", validateVenue({ ...venue, state: LONG }), "state"],
    ["show", validateShow({ ...show, state: LONG }), "state"],
    ["show venue", validateShow({ ...show, venues: [venue, { ...venue, state: LONG }] }), "venues[1].state"],
  ] as const)("an over-long state on a %s is refused, naming the field, the limit and the rule", (_what, result, field) => {
    expect(result.errors).toHaveLength(1);
    expect(result.errors[0].field).toBe(field);
    expect(result.errors[0].message).toContain(`"${LONG}" is 12 characters, the limit is 10`);
    expect(result.errors[0].message).toContain("a country name goes in the venue's or artist's country");
  });

  test("a state at the limit passes, counted in characters; labels have no such limit", () => {
    const state = "é".repeat(STATE_MAX_LENGTH);
    expect(validateVenue({ ...venue, state }).valid).toBe(true);
    expect(validateShow({ ...show, state, venues: [{ ...venue, state }] }).valid).toBe(true);
    expect(validateArtist({ ...artist, state }).valid).toBe(true);
    expect(validateLabel({ name: "L", state: LONG }).valid).toBe(true);
  });

  test("an empty state passes for a place outside the US", () => {
    expect(validateVenue({ ...venue, city: "London", state: "", country: "England" }).valid).toBe(true);
    expect(validateShow({ ...show, state: "", venues: [{ ...venue, state: "" }] }).valid).toBe(true);
    expect(validateArtist({ ...artist, state: "", country: "England" }).valid).toBe(true);
  });

  test.each([undefined, "", "US", "usa", "United States"])("a venue with an empty state and country %p is refused", (country) => {
    expect(fields(validateVenue({ ...venue, state: "", country }))).toEqual(["state"]);
  });

  test("a state that is not stated is refused", () => {
    const { state: _state, ...stateless } = venue;
    expect(fields(validateVenue({ ...stateless, country: "England" }))).toEqual(["state"]);
    expect(fields(validateShow({ ...show, state: undefined }))).toEqual(["state"]);
    expect(fields(validateShow({ ...show, venues: [stateless] }))).toEqual(["venues[0].state"]);
  });

  test("a show venue needs a name and a city", () => {
    expect(fields(validateShow({ ...show, venues: [{ state: "AZ" }] }))).toEqual(["venues[0]", "venues[0].city"]);
  });

  test.each(["price", "door_price"])("%s must be a number in the API's range when present", (field) => {
    for (const value of [0, 12.5, 10000, null]) expect(validateShow({ ...show, [field]: value }).valid).toBe(true);
    for (const value of ["$15", "15", NaN, Infinity, -1, 10001]) {
      expect(fields(validateShow({ ...show, [field]: value }))).toEqual([field]);
    }
    expect(validateShow({ ...show, [field]: "$15" }).errors[0].message).toContain('got "$15"');
  });

  test.each(["garbage", "2026-13-45", "12/30/2026", "2026-12-30 20:00"])("event_date %p is refused", (event_date) => {
    expect(fields(validateShow({ ...show, event_date }))).toEqual(["event_date"]);
  });

  test("other fields are held to the API's limits, and must be text", () => {
    expect(fields(validateArtist({ name: "x".repeat(256), website: `https://${"x".repeat(250)}`, city: 5 }))).toEqual(["name", "city", "website"]);
    expect(fields(validateVenue({ ...venue, zipcode: "x".repeat(21), address: "x".repeat(501) }))).toEqual(["address", "zipcode"]);
    expect(fields(validateShow({ ...show, title: "x".repeat(256), artists: [{ name: "x".repeat(256) }] }))).toEqual(["title", "artists[0].name"]);
  });

  test("text the API counts in bytes is counted in bytes", () => {
    expect(fields(validateShow({ ...show, title: "é".repeat(128) }))).toEqual(["title"]);
    expect(validateShow({ ...show, title: "é".repeat(127) }).valid).toBe(true);
    expect(fields(validateArtist({ ...artist, description: "é".repeat(2501) }))).toEqual(["description"]);
    expect(validateArtist({ name: "é".repeat(255) }).valid).toBe(true);
  });

  test("a social link must be a full URL", () => {
    expect(fields(validateArtist({ ...artist, instagram: "@act", website: "act.example" }))).toEqual(["instagram", "website"]);
    expect(fields(validateVenue({ ...venue, twitter: "@room" }))).toEqual(["twitter"]);
    expect(validateArtist({ ...artist, instagram: "https://instagram.com/act", website: "" }).valid).toBe(true);
  });

  test("a show has a limit on its acts and venues, and on its ticket link", () => {
    const acts = (n: number) => Array.from({ length: n }, (_, i) => ({ name: `Act ${i}` }));
    expect(validateShow({ ...show, artists: acts(50), venues: Array(10).fill(venue) }).valid).toBe(true);
    expect(fields(validateShow({ ...show, artists: acts(51), venues: Array(11).fill(venue) }))).toEqual(["artists", "venues"]);
    expect(fields(validateShow({ ...show, ticket_url: `https://t.example/${"x".repeat(500)}` }))).toEqual(["ticket_url"]);
  });

  describe("limits copied from the backend", () => {
    const backend = (path: string) => readFileSync(join(import.meta.dir, "../../backend/internal", path), "utf8");
    const max = (limit: number | { bytes: number }) => (typeof limit === "number" ? limit : limit.bytes);
    const struct = (source: string, name: string) => {
      const start = source.indexOf(`type ${name} struct`);
      expect(start).toBeGreaterThan(-1);
      return source.slice(start, source.indexOf("\n}", start));
    };
    const tagged = (body: string, field: string) =>
      Number(body.match(new RegExp(`json:"${field}[",][^\\n]*maxLength:"(\\d+)"`))?.[1]);

    test("artist and venue fields match the create bodies", () => {
      for (const [file, name, limits] of [
        ["artist.go", "AdminCreateArtistRequest", ARTIST_LIMITS],
        ["venue.go", "AdminCreateVenueRequest", VENUE_LIMITS],
      ] as const) {
        const body = struct(backend(`api/handlers/catalog/${file}`), name);
        for (const [field, limit] of Object.entries(limits)) expect([field, tagged(body, field)]).toEqual([field, max(limit)]);
      }
    });

    test("show fields, counts and prices match the show handler", () => {
      const source = backend("api/handlers/catalog/show.go");
      expect(tagged(struct(source, "CreateShowRequestBody"), "state")).toBe(SHOW_LIMITS.state);
      expect(tagged(struct(source, "Venue"), "state")).toBe(SHOW_VENUE_LIMITS.state);
      for (const [expression, limit] of [
        ["*r.Title", SHOW_LIMITS.title],
        ["*r.Description", SHOW_LIMITS.description],
        ["*r.AgeRequirement", SHOW_LIMITS.age_requirement],
        ["*venue.Name", SHOW_VENUE_LIMITS.name],
        ["*artist.Name", SHOW_ARTIST_LIMITS.name],
      ] as const) {
        expect(source).toContain(`len(${expression}) > ${limit.bytes}`);
      }
      expect(source).toMatch(new RegExp(`maxShowArtists = ${MAX_SHOW_ARTISTS}\\b`));
      expect(source).toMatch(new RegExp(`maxShowVenues += ${MAX_SHOW_VENUES}\\b`));
      expect(backend("utils/url.go")).toMatch(new RegExp(`MaxTicketURLLen = ${SHOW_LIMITS.ticket_url.bytes}\\b`));
      const contracts = backend("services/contracts/catalog.go");
      expect(contracts).toMatch(new RegExp(`MinShowPrice = ${MIN_SHOW_PRICE}\\b`));
      expect(contracts).toMatch(new RegExp(`MaxShowPrice = ${MAX_SHOW_PRICE}\\b`));
    });

    test("the extraction schema has the same limits", () => {
      const { definitions } = JSON.parse(readFileSync(join(import.meta.dir, "../eval/batch-schema.json"), "utf8"));
      const properties = definitions.show.properties;
      for (const { state } of [definitions.artist.properties, definitions.venue.properties, properties, properties.venues.items.properties]) {
        expect(state.maxLength).toBe(STATE_MAX_LENGTH);
        expect(state.minLength).toBeUndefined();
      }
      for (const field of ["price", "door_price"]) {
        expect(properties[field]).toMatchObject({ type: "number", minimum: MIN_SHOW_PRICE, maximum: MAX_SHOW_PRICE });
      }
    });
  });
});
