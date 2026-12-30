import { afterEach, describe, expect, spyOn, test } from "bun:test";
import { runVenueTwins, twinReport } from "../src/commands/venue-twins";
import { APIClient } from "../src/lib/api";

const ENV = { url: "http://localhost:8080", token: "phk_test" };

const venue = (id: number, name: string, over: object = {}) => ({
  id, name, city: "San Diego", state: "CA", address: "", verified: true, has_calendar_source: false, show_count: 0, ...over,
});
const CASBAH = {
  reason: "same_name",
  first: venue(10, "The Casbah", { address: "2501 Kettner Blvd", has_calendar_source: true, show_count: 40 }),
  second: venue(20, "Casbah", { verified: false, show_count: 1 }),
};

const spies: { mockRestore(): void }[] = [];
afterEach(() => spies.splice(0).forEach((s) => s.mockRestore()));

describe("ph venue twins", () => {
  test("each pair is under its reason with what decides which row to keep", () => {
    const text = twinReport([
      CASBAH,
      { reason: "same_address", first: venue(1, "Belly Up"), second: venue(2, "Upstairs") },
    ]);
    expect(text).toContain("Same city and the same name, spelled differently: 1");
    expect(text).toContain("10  The Casbah | San Diego, CA | 2501 Kettner Blvd | 40 shows | verified | calendar registered");
    expect(text).toContain("20  Casbah | San Diego, CA | no address | 1 show | not verified");
    expect(text.indexOf("The Casbah")).toBeLessThan(text.indexOf("Belly Up"));
  });

  test("a reason this version does not know is still listed", () => {
    expect(twinReport([{ ...CASBAH, reason: "same_phone" }])).toContain("same_phone: 1");
  });

  test("a stored name cannot drive the terminal", () => {
    expect(twinReport([{ ...CASBAH, second: venue(20, "Cas\u001b[2Jbah") }])).not.toContain("\u001b");
  });

  test("it only reads, and --json prints the pairs as they came", async () => {
    const hostile = { ...CASBAH, second: venue(20, "Cas\u009b2J\u202ebah") };
    const get = spyOn(APIClient.prototype, "get").mockResolvedValue({ pairs: [hostile] } as never);
    const post = spyOn(APIClient.prototype, "post");
    const log = spyOn(console, "log").mockImplementation(() => {});
    spies.push(get, post, log);
    await runVenueTwins(ENV, { json: true });
    expect(get.mock.calls.map(([path]) => path)).toEqual(["/admin/venues/possible-twins"]);
    expect(post).not.toHaveBeenCalled();
    expect(JSON.parse(String(log.mock.calls[0][0]))).toEqual([hostile]);
    expect(String(log.mock.calls[0][0])).not.toMatch(/[\u009b\u202e]/);
  });

  test("a failed read is an error, not an empty report", async () => {
    spies.push(spyOn(APIClient.prototype, "get").mockRejectedValue(new Error("boom")));
    await expect(runVenueTwins(ENV, {})).rejects.toThrow("the possible venue twins");
  });
});
