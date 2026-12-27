import { describe, expect, test } from "bun:test";
import { compareCity, type HomePlace } from "../src/lib/sameCity";

describe("compareCity", () => {
  const same: Array<[string, HomePlace]> = [
    ["Los Angeles, California", { city: "Los Angeles", state: "CA" }],
    ["Los Angeles, California", { city: "Los Angeles", country: "United States" }],
    ["los angeles, california", { city: "Los Angeles", state: "California", country: "US" }],
    ["Austin, United States", { city: "Austin", state: "TX" }],
    ["Washington, D.C.", { city: "Washington", state: "DC" }],
    ["St Louis, Missouri", { city: "St. Louis", state: "MO" }],
    ["San Juan, Puerto Rico", { city: "San Juan", country: "United States" }],
    ["Montreal, Québec", { city: "Montréal", state: "QC", country: "Canada" }],
    ["London, UK", { city: "London", state: "England" }],
    ["London, UK", { city: "London", country: "GB" }],
    ["London, England, UK", { city: "London", country: "United Kingdom" }],
    ["Glasgow, UK", { city: "Glasgow", country: "Scotland" }],
    ["Prague, Czech Republic", { city: "Prague", country: "CZ" }],
    ["Tokyo, Japan", { city: "Tokyo", country: "JP" }],
  ];
  test.each(same)("%s is the home city %o", (page: string, home: HomePlace) => {
    const result = compareCity(page, home);
    expect(result.same).toBe(true);
    expect(result.detail).toStartWith("same city: ");
  });

  const twoMeanings: Array<[string, HomePlace]> = [
    ["Toronto, Ontario", { city: "Toronto", state: "CA" }],
    ["Toronto, Ontario", { city: "Toronto", country: "CA" }],
    ["Toronto, Ontario", { city: "Toronto", state: "CA", country: "Canada" }],
    ["Berlin, Germany", { city: "Berlin", state: "DE" }],
    ["Perth, Australia", { city: "Perth", state: "WA" }],
    ["Tbilisi, Georgia", { city: "Tbilisi", country: "Georgia" }],
    ["Atlanta, Georgia", { city: "Atlanta", country: "US" }],
  ];
  test.each(twoMeanings)("a name with two meanings does not contradict: %s and %o", (page: string, home: HomePlace) => {
    expect(compareCity(page, home).same).toBe(true);
  });

  test("a match with nothing to compare says so", () => {
    expect(compareCity("Portland, Oregon", { city: "Portland" })).toEqual({
      same: true,
      detail: "same city, and we hold no state or country: the page says Portland, Oregon, we have Portland",
    });
    const unknown = compareCity("Munich, Germany", { city: "Munich", state: "Bavaria" });
    expect(unknown.same).toBe(true);
    expect(unknown.detail).toContain("could not be compared");
  });

  const different: Array<[string | null, HomePlace, string]> = [
    ["Detroit, Michigan", { city: "Los Angeles", state: "CA" }, "different city"],
    ["San Diego, California", { city: "Los Angeles", state: "CA" }, "different city"],
    ["Osaka, Japan", { city: "Tokyo", country: "Japan" }, "different city"],
    ["Texas", { state: "TX" }, "no home city"],
    ["Austin, Texas", { state: "TX", country: "US" }, "no home city"],
    ["New York", { city: "New York", state: "NY" }, "does not say which part is the city"],
    [null, { city: "Austin", state: "TX" }, "shows no place"],
    ["  ", { city: "Austin", state: "TX" }, "shows no place"],
    ["Portland, Maine", { city: "Portland", state: "OR" }, "different state or country"],
    ["Portland, Oregon", { city: "Portland", state: "ME" }, "different state or country"],
    ["Portland, Maine, USA", { city: "Portland", state: "OR", country: "US" }, "different state or country"],
    ["London, UK", { city: "London", state: "Ontario" }, "different state or country"],
    ["London, UK", { city: "London", country: "Canada" }, "different state or country"],
    ["London, Ontario", { city: "London", country: "UK" }, "different state or country"],
    ["Paris, Texas", { city: "Paris", country: "France" }, "different state or country"],
    ["Athens, Greece", { city: "Athens", state: "GA" }, "different state or country"],
    ["Athens, Georgia", { city: "Athens", country: "Greece" }, "different state or country"],
    ["Ontario, Canada", { city: "Ontario", state: "CA", country: "US" }, "different state or country"],
  ];
  test.each(different)("%s is not the home city %o", (page: string | null, home: HomePlace, why: string) => {
    const result = compareCity(page, home);
    expect(result.same).toBe(false);
    expect(result.detail).toContain(why);
  });
});
