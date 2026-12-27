import { describe, test, expect } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  PLACEHOLDER_ARTIST_NAMES,
  isPlaceholderArtistName,
  resolvableByName,
} from "../src/lib/placeholderArtists";

const corpus = JSON.parse(
  readFileSync(
    join(import.meta.dir, "../../backend/internal/services/catalog/testdata/placeholder_artist_names.json"),
    "utf8",
  ),
) as { names: string[]; cases: { name: string; placeholder: boolean }[] };

describe("placeholder artist names", () => {
  test("are the backend list", () => {
    expect(corpus.names).toHaveLength(9);
    expect([...PLACEHOLDER_ARTIST_NAMES] as string[]).toEqual(corpus.names);
  });

  test("are recognised as the backend recognises them", () => {
    expect(corpus.cases.length).toBeGreaterThan(0);
    for (const { name, placeholder } of corpus.cases) {
      expect({ name, placeholder: isPlaceholderArtistName(name) }).toEqual({ name, placeholder });
    }
  });

  test("a value that is not a string is not a placeholder", () => {
    expect(isPlaceholderArtistName(undefined)).toBe(false);
  });
});

describe("resolvableByName", () => {
  const results = [{ name: "Various Artists" }, { name: "Unknown Mortal Orchestra" }];

  test("a placeholder credit resolves to nothing, whatever the search returned", () => {
    for (const name of PLACEHOLDER_ARTIST_NAMES) expect(resolvableByName(name, results)).toEqual([]);
  });

  test("another credit never resolves to an artist named as a placeholder", () => {
    expect(resolvableByName("Various Artist", results)).toEqual([{ name: "Unknown Mortal Orchestra" }]);
  });
});
