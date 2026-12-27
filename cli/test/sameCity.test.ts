import { describe, expect, test } from "bun:test";
import { compareCity, type HomePlace } from "../src/lib/sameCity";

describe("compareCity", () => {
  const same: Array<[string, HomePlace]> = [
    ["Los Angeles, California", { city: "Los Angeles", state: "CA" }],
    ["los angeles, california", { city: "Los Angeles", state: "California", country: "United States" }],
    ["Austin, United States", { city: "Austin", state: "TX" }],
    ["Washington, D.C.", { city: "Washington", state: "DC" }],
    ["St Louis, Missouri", { city: "St. Louis", state: "MO" }],
    ["Montreal, Québec", { city: "Montréal", state: "QC", country: "Canada" }],
    ["London, UK", { city: "London", state: "England" }],
    ["London, UK", { city: "London", country: "GB" }],
    ["Tokyo, Japan", { city: "Tokyo", country: "JP" }],
    ["Tbilisi, Georgia", { city: "Tbilisi", country: "Georgia" }],
  ];
  test.each(same)("%s is the home city %o", (page: string, home: HomePlace) => {
    expect(compareCity(page, home).same).toBe(true);
  });

  const different: Array<[string | null, HomePlace, string]> = [
    ["Detroit, Michigan", { city: "Los Angeles", state: "CA" }, "different city"],
    ["San Diego, California", { city: "Los Angeles", state: "CA" }, "different city"],
    ["Osaka, Japan", { city: "Tokyo", country: "Japan" }, "different city"],
    ["Texas", { state: "TX" }, "no home city"],
    ["Austin, Texas", { state: "TX", country: "US" }, "no home city"],
    ["New York", { city: "New York", state: "NY" }, "does not say which part is the city"],
    ["Portland, Maine", { city: "Portland", state: "OR" }, "region does not match"],
    ["Portland, Maine", { city: "Portland", state: "OR", country: "US" }, "region does not match"],
    ["Portland, Maine", { city: "Portland" }, "settles which city"],
    ["Portland, Maine", { city: "Portland", country: "US" }, "settles which city"],
    ["Paris, Texas", { city: "Paris", country: "France" }, "region does not match"],
    [null, { city: "Austin", state: "TX" }, "shows no place"],
    ["  ", { city: "Austin", state: "TX" }, "shows no place"],
  ];
  test.each(different)("%s is not the home city %o", (page: string | null, home: HomePlace, why: string) => {
    const result = compareCity(page, home);
    expect(result.same).toBe(false);
    expect(result.detail).toContain(why);
  });
});
