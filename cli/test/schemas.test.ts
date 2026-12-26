import { describe, test, expect } from "bun:test";
import { join } from "path";
import {
  STATE_MAX_LENGTH,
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
    for (const value of [0, 12.5, 10000]) expect(validateShow({ ...show, [field]: value }).valid).toBe(true);
    for (const value of ["$15", "15", null, NaN, Infinity, -1, 10001]) {
      expect(fields(validateShow({ ...show, [field]: value }))).toEqual([field]);
    }
    expect(validateShow({ ...show, [field]: "$15" }).errors[0].message).toContain('got "$15"');
  });

  test.each(["garbage", "2026-13-45", "12/30/2026", "2026-12-30 20:00"])("event_date %p is refused", (event_date) => {
    expect(fields(validateShow({ ...show, event_date }))).toEqual(["event_date"]);
  });

  test("other fields are held to the API's limits, and must be text", () => {
    expect(fields(validateArtist({ name: "x".repeat(256), website: "x".repeat(256), city: 5 }))).toEqual(["name", "city", "website"]);
    expect(fields(validateVenue({ ...venue, zipcode: "x".repeat(21), address: "x".repeat(501) }))).toEqual(["address", "zipcode"]);
    expect(fields(validateShow({ ...show, title: "x".repeat(256), artists: [{ name: "x".repeat(256) }] }))).toEqual(["title", "artists[0].name"]);
  });

  test("the limit on state is the one in the API's schema tags and the extraction schema", async () => {
    const handlers = join(import.meta.dir, "../../backend/internal/api/handlers/catalog");
    for (const file of ["artist.go", "venue.go", "show.go"]) {
      const tags = (await Bun.file(join(handlers, file)).text()).match(/json:"state[^`]*maxLength:"(\d+)"/g) ?? [];
      expect(tags.length).toBeGreaterThan(0);
      for (const tag of tags) expect(tag).toContain(`maxLength:"${STATE_MAX_LENGTH}"`);
    }
    const { definitions } = await Bun.file(join(import.meta.dir, "../eval/batch-schema.json")).json();
    for (const { state } of [
      definitions.artist.properties,
      definitions.venue.properties,
      definitions.show.properties,
      definitions.show.properties.venues.items.properties,
    ]) {
      expect(state.maxLength).toBe(STATE_MAX_LENGTH);
      expect(state.minLength).toBeUndefined();
    }
  });
});
