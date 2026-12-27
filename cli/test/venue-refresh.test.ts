import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { APIClient } from "../src/lib/api";
import { resolveArtists } from "../src/commands/submit-show";
import { runVenueApply } from "../src/commands/venue-apply";
import { runVenueRefresh } from "../src/commands/venue-refresh";
import { validateShow } from "../src/lib/schemas";
import { parseChanges } from "../src/lib/refresh/changes";
import { compareNights, listings, type StoredShow } from "../src/lib/refresh/compare";
import { parseDecisions } from "../src/lib/refresh/decisions";
import { nameKey, nearName, onlyNames } from "../src/lib/refresh/names";
import { plainTicketUrl } from "../src/lib/refresh/output";
import type { FeedEvent } from "../src/lib/feeds/types";

const ENV = { url: "http://localhost:8080", token: "phk_test_token" };
const FEED = "https://hall.example/events?format=json";
const ZONE = "America/Los_Angeles";
const WINDOW = { today: "2026-12-26", boundDay: "2028-06-26" };
const VENUE = { id: 7, name: "The Hall", city: "Los Angeles", state: "CA", timezone: ZONE };

/** An 8 PM Los Angeles start on a January day, as the API stores it. */
const at = (day: number, utcHour = 4) => `2027-01-${String(day + 1).padStart(2, "0")}T${String(utcHour).padStart(2, "0")}:00:00Z`;

interface Show extends StoredShow {
  doors_at?: string | null;
  music_at?: string | null;
}

/** A small stand-in for the API: it stores shows and artists and applies PUT /shows/{id} as the backend does. */
class Server {
  artists: { id: number; name: string }[] = [];
  shows: Show[] = [];
  feed: { id: string; title: string; startDate: number }[] = [];
  aliases: Record<number, string[]> = {};
  /** Paths that answer 500. */
  broken: RegExp | null = null;
  writes: { method: string; path: string; body: Record<string, unknown> }[] = [];

  /** The API's search: a substring or enough shared letter runs, in a name or an alias. */
  private finds(artist: { id: number; name: string }, query: string) {
    const runs = (text: string) => new Set((text.toLowerCase().match(/[\p{L}\p{N}]+/gu) ?? []).flatMap((word) => [...`  ${word} `].map((_, i, all) => all.slice(i, i + 3).join("")).filter((run) => run.length === 3)));
    return [artist.name, ...(this.aliases[artist.id] ?? [])].some((name) => {
      const [a, b] = [runs(name), runs(query)];
      const shared = [...a].filter((run) => b.has(run)).length;
      return name.toLowerCase().includes(query.toLowerCase()) || shared / (a.size + b.size - shared) >= 0.3;
    });
  }

  act(id: number, name: string) {
    const artist = { id, name };
    this.artists.push(artist);
    return artist;
  }

  show(id: number, event_date: string, acts: { id: number; name: string }[], more: Partial<Show> = {}) {
    this.shows.push({ id, title: "", event_date, artists: acts, ...more });
  }

  list(title: string, start: string) {
    this.feed.push({ id: String(this.feed.length + 1).padStart(24, "a"), title, startDate: Date.parse(start) });
  }

  fetch = async (input: unknown, init?: RequestInit): Promise<Response> => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    const path = url.pathname;
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
    if (this.broken?.test(path + url.search)) return json({ detail: "broken" }, 500);
    const showId = /^\/shows\/(\d+)$/.exec(path)?.[1];
    const show = this.shows.find((s) => String(s.id) === showId);
    if (method !== "GET") {
      const body = JSON.parse(String(init?.body ?? "{}"));
      this.writes.push({ method, path, body });
      if (method !== "PUT" || !show) return json({ detail: "refused" }, 422);
      const { artists, ...rest } = body as { artists?: { id?: number; name?: string }[] };
      Object.assign(show, rest);
      if (artists) {
        show.artists = artists.map((a) => {
          const stored = this.artists.find((x) => (a.id ? x.id === a.id : x.name.toLowerCase() === a.name?.toLowerCase()));
          return stored ?? this.act(9000 + this.artists.length, a.name!);
        });
      }
      return json(this.full(show));
    }
    if (path === "/admin/sources/venue/7") {
      return json({ id: 1, entity_type: "venue", entity_id: 7, source_url: FEED, last_content_hash: null, last_events: null, consecutive_failures: 0, fetch_kind: "squarespace-events", fetch_config: { fetch: [{ url: FEED }] } });
    }
    if (path === "/venues/7") return json(VENUE);
    if (path === "/venues/search") return json({ venues: [VENUE] });
    if (path === "/venues/7/shows") return json({ shows: this.shows.map(({ doors_at, music_at, ...row }) => row), total: this.shows.length });
    if (path === "/artists/search") return json({ artists: this.artists.filter((a) => this.finds(a, url.searchParams.get("q") ?? "")) });
    const aliasesOf = /^\/artists\/(\d+)\/aliases$/.exec(path)?.[1];
    if (aliasesOf) return json({ aliases: (this.aliases[Number(aliasesOf)] ?? []).map((alias) => ({ alias })) });
    const artistId = /^\/artists\/(\d+)$/.exec(path)?.[1];
    const artist = this.artists.find((a) => String(a.id) === artistId);
    if (artist) return json(artist);
    if (show) return json(this.full(show));
    return json({ detail: "not found" }, 404);
  };

  full(show: Show) {
    return { doors_at: null, music_at: null, is_cancelled: false, ...show, venues: [VENUE] };
  }
}

let server: Server;
let dir: string;
const realFetch = globalThis.fetch;

beforeEach(() => {
  server = new Server();
  dir = mkdtempSync(join(tmpdir(), "venue-refresh-"));
  globalThis.fetch = server.fetch as typeof fetch;
  process.exitCode = 0;
});
afterEach(() => {
  globalThis.fetch = realFetch;
  rmSync(dir, { recursive: true });
  process.exitCode = 0;
});

async function refresh(decisions?: unknown) {
  let file: string | undefined;
  if (decisions !== undefined) {
    file = join(dir, "decisions.json");
    await Bun.write(file, JSON.stringify(decisions));
  }
  await runVenueRefresh(["7"], ENV, { out: dir, decisions: file }, (env) => ({
    client: new APIClient(env),
    fetchText: async (url) => ({ body: JSON.stringify({ collection: {}, upcoming: server.feed, past: [] }), url }),
    now: new Date("2026-12-26T18:00:00Z"),
  }));
  return {
    batch: await Bun.file(join(dir, "7.batch.json")).json().catch(() => null),
    changes: await Bun.file(join(dir, "7.changes.json")).json().catch(() => null),
    report: await Bun.file(join(dir, "7.report.md")).text(),
  };
}

const apply = (confirm: boolean) => runVenueApply(join(dir, "7.changes.json"), ENV, confirm);

describe("ph venue refresh: which artist a name is", () => {
  test.each([
    ["Rocco", "Rocko"],
    ["Space Kid", "Spare Kid"],
    ["caspia", "Caspian"],
    ["The Shins", "Shins"],
    ["The Owls", "Owls"],
    ["Tiny Vipers (DJ set)", "Tiny Vipers"],
    ["Alex G", "(Sandy) Alex G"],
    ["M.I.A.", "MIA"],
    ["MIA", "M.I.A."],
  ])("%s stops for a decision when only %s is stored", async (feedName: string, storedName: string) => {
    server.act(1, "Headliner");
    server.act(2, storedName);
    server.list(`Headliner w/ ${feedName}`, at(10));
    const { batch, changes, report } = await refresh();
    expect(batch).toEqual([]);
    expect(changes.shows).toEqual([]);
    expect(report).toContain("Needs a decision (1)");
    expect(report).toContain(storedName);
    expect(process.exitCode).toBe(0);
  });

  test("the same names stop as a missing support act on a stored show", async () => {
    server.show(100, at(10), [server.act(1, "Headliner")], { music_at: at(10) });
    server.act(2, "Spare Kid");
    server.list("Headliner w/ Space Kid", at(10));
    const { changes, report } = await refresh();
    expect(changes.shows).toEqual([]);
    expect(report).toContain("(show #100)");
  });

  test("an answer settles it, by id or as new, and the batch file says so", async () => {
    server.act(1, "Headliner");
    server.act(2, "Spare Kid");
    server.list("Headliner w/ Space Kid", at(10));
    expect((await refresh({ "7": { artists: { "Space Kid": "new" } } })).batch[0].artists).toEqual([
      { name: "Headliner", id: 1 },
      { name: "Space Kid", new: true },
    ]);
    const { batch } = await refresh({ "7": { artists: { "space kid": 2 } } });
    expect(batch[0].artists[1]).toEqual({ name: "Spare Kid", id: 2 });
    expect(validateShow(batch[0]).valid).toBe(true);
  });

  test("a name that is a stored artist's alias stops too", async () => {
    server.act(1, "Headliner");
    server.act(2, "Xavier Bar");
    server.aliases[2] = ["DJ Foo"];
    server.list("Headliner w/ DJ Foo", at(10));
    const { batch, report } = await refresh();
    expect(batch).toEqual([]);
    expect(report).toContain('also known as "DJ Foo"');
  });

  test("ph batch keeps a settled act as it is, near name or not", async () => {
    server.act(2, "Spare Kid");
    const client = new APIClient(ENV);
    expect(await resolveArtists(client, [{ name: "Space Kid", new: true }])).toMatchObject([{ name: "Space Kid", status: "new" }]);
    expect(await resolveArtists(client, [{ name: "Spare Kid", id: 2 }])).toMatchObject([{ id: 2, status: "existing" }]);
    await expect(resolveArtists(client, [{ name: "Space Kid", id: 2 }])).rejects.toThrow('artist 2 is "Spare Kid"');
  });

  test("a new name loses characters nobody can see", async () => {
    server.act(1, "Headliner");
    server.list("Headliner w/ Bra\u200bnd New w/ \u202eLive", at(10));
    expect((await refresh()).batch[0].artists.slice(1)).toEqual([
      { name: "Brand New", new: true },
      { name: "Live", new: true },
    ]);
  });

  test("a listing whose first act is not stored is a question", async () => {
    server.list("Rock Night", at(10));
    const { batch, report } = await refresh();
    expect(batch).toEqual([]);
    expect(report).toContain("is it an act, or the event's name");
  });
});

describe("ph venue refresh: failures", () => {
  test.each([
    ["the artist search", /^\/artists\/search/],
    ["the stored shows", /^\/venues\/7\/shows\?.*limit=200/],
    ["one stored show", /^\/shows\/100$/],
  ])("%s failing stops the venue, empties its older files and exits 1", async (_what: string, broken: RegExp) => {
    server.show(100, at(10), [server.act(1, "Headliner")]);
    server.act(2, "Other Band");
    server.list("Headliner w/ Opener", at(10));
    server.list("Other Band", at(12));
    const good = await refresh();
    expect(good.batch).toHaveLength(1);
    expect(good.changes.shows).toHaveLength(1);
    expect(process.exitCode).toBe(0);

    server.broken = broken;
    const bad = await refresh();
    expect(process.exitCode).toBe(1);
    expect(bad.batch).toEqual([]);
    expect(bad.changes.shows).toEqual([]);
    expect(bad.report).toContain("The refresh stopped");
    expect(server.writes).toEqual([]);
  }, 30_000);
});

describe("ph venue refresh, then apply", () => {
  beforeEach(() => {
    server.show(100, at(10), [server.act(1, "Headliner")]);
    server.act(2, "Stored Opener");
    server.list("Headliner w/ Stored Opener w/ Brand New", at(10));
  });

  test("nothing is written without --confirm", async () => {
    const { changes } = await refresh();
    expect(changes.shows[0].add_artists).toEqual([
      { name: "Stored Opener", id: 2 },
      { name: "Brand New", new: true },
    ]);
    await apply(false);
    expect(server.writes).toEqual([]);
    expect(process.exitCode).toBe(0);
  });

  test("each act is added once when the file is applied twice, and a new refresh asks for nothing", async () => {
    await refresh();
    await apply(true);
    const bill = () => server.shows[0].artists.map((a) => a.name);
    expect(bill()).toEqual(["Headliner", "Stored Opener", "Brand New"]);
    expect(server.shows[0].music_at && Date.parse(server.shows[0].music_at)).toBe(Date.parse(at(10)));
    const writes = server.writes.length;
    await apply(true);
    expect(bill()).toEqual(["Headliner", "Stored Opener", "Brand New"]);
    expect(server.writes).toHaveLength(writes);
    expect((await refresh()).changes.shows).toEqual([]);
    expect(process.exitCode).toBe(0);
  });

  test("a failed lookup while applying exits 1", async () => {
    await refresh();
    server.broken = /^\/artists\/search/;
    await apply(true);
    expect(process.exitCode).toBe(1);
  }, 30_000);
});

describe("the answers in a decisions file", () => {
  const key = (n: number, day = 10) => `2027-01-${day} ${String(n).padStart(24, "a")}`;
  const answer = (listings: object, more: object = {}) => ({ "7": { listings, ...more } });

  test("skip leaves a listing out, and it does not keep the show from the real one", async () => {
    server.show(100, at(10), [server.act(1, "Band")]);
    server.list("Band", at(10));
    server.list("Band", at(10));
    const { batch, changes, report } = await refresh(answer({ [key(1)]: { skip: "VIP package" } }));
    expect(batch).toEqual([]);
    expect(changes.shows).toHaveLength(1);
    expect(report).toContain("VIP package");
    expect(report).not.toContain("Needs a decision");
  });

  test("acts and title replace the feed's bill on a new show", async () => {
    server.act(1, "Moon");
    server.list("Moon Party Night", at(10));
    const { batch } = await refresh(answer({ [key(1)]: { acts: ["Moon"], title: "Party Night" } }));
    expect(batch[0]).toMatchObject({ title: "Party Night", artists: [{ name: "Moon", id: 1 }] });
  });

  test("an acts answer does not bring back a listing the feed has called off since", async () => {
    server.act(1, "Moon");
    server.list("CANCELLED: Moon Party Night", at(10));
    const { batch, report } = await refresh(answer({ [key(1)]: { acts: ["Moon"] } }));
    expect(batch).toEqual([]);
    expect(report).toContain('the listing says "CANCELLED"');
  });

  test("an unlike bill is a question that show settles, by id or as new", async () => {
    server.show(100, at(10), [server.act(1, "Comic B"), server.act(2, "Host")]);
    server.act(3, "Headliner");
    server.act(4, "Extra");
    server.list("Headliner w/ Host w/ Extra", at(10, 3));
    const asked = await refresh();
    expect(asked.changes.shows).toEqual([]);
    expect(asked.report).toContain("is it #100 (Comic B, Host), or a new show?");
    const same = await refresh(answer({ [key(1)]: { show: 100 } }));
    expect(same.changes.shows[0].start.to).toBe("7:00 PM");
    const other = await refresh(answer({ [key(1)]: { show: "new" } }));
    expect(other.changes.shows).toEqual([]);
    // It shares Host with #100, so ph batch would not create it.
    expect(other.report).toContain("add it on the site");
  });

  test("an acts answer names one act at a time, so it settles a joined name", async () => {
    server.show(100, at(10), [server.act(1, "Headliner"), server.act(2, "Nathaniel Rateliff")]);
    server.act(3, "Third Act");
    server.list("Headliner w/ Nathaniel Rateliff & The Night Sweats w/ Third Act", at(10));
    expect((await refresh()).report).toContain("Needs a decision (1)");
    const acts = ["Headliner", "Nathaniel Rateliff & The Night Sweats", "Third Act"];
    const { changes, report } = await refresh(answer({ [key(1)]: { acts } }));
    expect(report).not.toContain("Needs a decision (1)");
    expect(changes.shows[0].add_artists).toEqual([{ name: "Third Act", id: 3 }]);
  });

  test("ignore_times leaves every time alone", async () => {
    server.show(100, at(10), [server.act(1, "Band")]);
    server.show(101, at(11), [server.act(2, "Other")]);
    server.act(3, "Third");
    server.list("Band", at(10));
    server.list("Other", at(11, 3));
    server.list("Third", at(12));
    const { batch, changes } = await refresh({ "7": { ignore_times: true } });
    expect(changes.shows).toEqual([]);
    expect(batch[0].music_at).toBeUndefined();
  });

  test("two feed names settled as one artist are billed once", async () => {
    server.act(1, "Headliner");
    server.list("Headliner w/ DJ Someone", at(10));
    expect((await refresh({ "7": { artists: { "DJ Someone": 1 } } })).batch[0].artists).toEqual([{ name: "Headliner", id: 1 }]);
  });
});

describe("more questions", () => {
  test.each([
    ["Band w/ Comedy Night", "is it a concert"],
    ["Band w/ Some One and Some Two", "may be several acts"],
  ])("%s", async (title: string, question: string) => {
    server.act(1, "Band");
    server.list(title, at(10));
    const { batch, report } = await refresh();
    expect(batch).toEqual([]);
    expect(report).toContain(question);
  });

  test("a string that names a stored act and others is a question on the stored show", async () => {
    server.show(100, at(10), [server.act(1, "Headliner"), server.act(2, "Montclair")]);
    server.list("Headliner w/ Montclair, Huffer, and Fortune Teller", at(10));
    expect((await refresh()).report).toContain("seems to name acts the show does not have");
  });

  test("an act gone from another date may have moved", async () => {
    server.show(100, at(10), [server.act(1, "Headliner")]);
    server.list("Headliner", at(12));
    const { batch, report } = await refresh();
    expect(batch).toEqual([]);
    expect(report).toContain("did it move to this date?");
  });
});

describe("start times", () => {
  test("a start under 90 minutes off is corrected with its music time, once", async () => {
    server.show(100, at(10), [server.act(1, "Headliner")], { music_at: at(10) });
    server.list("Headliner", at(10, 3));
    const { changes } = await refresh();
    expect(changes.shows[0].start).toEqual({ from: "8:00 PM", to: "7:00 PM" });
    await apply(true);
    expect(server.writes).toHaveLength(1);
    expect(Date.parse(server.shows[0].event_date)).toBe(Date.parse(at(10, 3)));
    expect(server.shows[0].music_at).toBe(server.shows[0].event_date);
    await apply(true);
    expect(server.writes).toHaveLength(1);
  });

  test("the doors time a correction sets is in the report", async () => {
    server.show(100, at(10), [server.act(1, "Headliner")]);
    server.list("Headliner", at(10, 3));
    const { changes } = await refresh();
    changes.shows[0].start.doors_at = "6:00 PM";
    await Bun.write(join(dir, "7.changes.json"), JSON.stringify(changes));
    await apply(true);
    expect(Date.parse(server.shows[0].doors_at!)).toBe(Date.parse(at(10, 2)));
  });

  test("a stored music time that already is the feed's start does not stop the correction", async () => {
    server.show(100, at(10), [server.act(1, "Headliner")], { music_at: at(10, 3) });
    server.list("Headliner", at(10, 3));
    expect((await refresh()).changes.shows[0].start.to).toBe("7:00 PM");
    await apply(true);
    expect(Date.parse(server.shows[0].event_date)).toBe(Date.parse(at(10, 3)));
  });

  test("a correction the stored doors time rules out is not proposed", async () => {
    server.show(100, at(10), [server.act(1, "Headliner")], { doors_at: "2027-01-11T03:30:00Z" });
    server.list("Headliner", at(10, 3));
    const { changes, report } = await refresh();
    expect(changes.shows).toEqual([]);
    expect(report).toContain("the stored doors time is after the feed's start");
  });

  test("adding an act is refused too when the start moved since", async () => {
    server.show(100, at(10), [server.act(1, "Headliner")], { music_at: at(10) });
    server.act(2, "Opener");
    server.list("Headliner w/ Opener", at(10));
    await refresh();
    server.shows[0].event_date = at(10, 6);
    await apply(true);
    expect(process.exitCode).toBe(1);
    expect(server.writes).toEqual([]);
  });

  test("a start that moved since the file was made, or doors after the new start, is refused", async () => {
    server.show(100, at(10), [server.act(1, "Headliner")], { music_at: at(10) });
    server.list("Headliner", at(10, 3));
    await refresh();
    server.shows[0].event_date = at(10, 5);
    await apply(true);
    expect(process.exitCode).toBe(1);
    server.shows[0].event_date = at(10);
    server.shows[0].doors_at = "2027-01-11T03:30:00Z";
    await apply(true);
    expect(server.writes).toEqual([]);
  });

  test("a start hours apart is only reported, unless the stored one was the placeholder", async () => {
    server.show(100, at(10, 5), [server.act(1, "Headliner")]);
    server.show(101, at(12), [server.act(2, "Other Band")]);
    server.list("Headliner", at(10, 1));
    server.list("Other Band", at(12, 1));
    const { changes, report } = await refresh();
    expect(changes.shows.map((s: { show_id: number }) => s.show_id)).toEqual([101]);
    expect(report).toContain("it may be a second show");
  });
});

describe("what is only reported", () => {
  test("a cancelled, a moved, a gone and a twice stored show get no change", async () => {
    const [a, b, c, d] = ["Band A", "Band B", "Band C", "Band D"].map((name, i) => server.act(i + 1, name));
    server.show(100, at(10), [a], { is_cancelled: true });
    server.show(101, at(11), [b]);
    server.show(102, at(12), [c]);
    server.show(103, at(13), [d]);
    server.show(104, at(13), [d]);
    server.list("Band A w/ Opener", at(10));
    server.list("Band B - MOVED TO THE PALACE", at(11));
    server.list("Band D w/ Opener", at(13));
    server.act(5, "Opener");
    const { batch, changes, report } = await refresh();
    expect(batch).toEqual([]);
    expect(changes.shows).toEqual([]);
    for (const heading of ["Gone from the feed (1)", "Moved or cancelled in the feed (1)", "Stored twice (1)"]) expect(report).toContain(heading);
  });

  test("a show postponed from an older date is on", async () => {
    server.act(1, "Moon");
    server.list("Moon - Postponed from November 3", at(10));
    expect((await refresh()).batch).toHaveLength(1);
  });

  test("a stored music time the feed contradicts is reported and left alone", async () => {
    server.show(100, at(10), [server.act(1, "Band")], { music_at: at(10, 6) });
    server.list("Band", at(10));
    const { changes, report } = await refresh();
    expect(changes.shows).toEqual([]);
    expect(report).toContain("its stored music time is not the 8:00 PM the feed gives");
  });

  test.each(["THE HALL", "THE HALL FROM THE ANNEX", "The Hall on Jan 10", "The Hall from The Annex on Sunday January 10th", "The Hall on 1/10", "The Hall (8:00 PM)", "The Hall, Jan 10"])("a show moved to this very venue is not moved away: %s", async (place: string) => {
    server.show(100, at(10), [server.act(1, "Band B")]);
    server.act(2, "Opener");
    server.list(`Band B w/ Opener - MOVED TO ${place}`, at(10));
    expect((await refresh()).report).not.toContain("Moved or cancelled in the feed");
  });

  test.each(["THE HALL ON JAN 17", "THE HALL ON 1/17", "THE HALL ON MAIN STREET", "THE HALL FROM THE ANNEX ON JAN 17", "THE HALL FROM JAN 10 TO JAN 17", "THE HALL, JAN 17", "THE HALL (JAN 17)", "THE HALL - JAN 17", "THE HALL - NEW DATE JAN 17", "THE HALL | 1/17", "THE HALL FROM THE ANNEX JAN 17", "THE HALL FROM THE ANNEX, NOW JAN 17", "THE HALL, NOW FRIDAY", "THE HALL - NEXT WEEK", "THE HALL FROM THE ANNEX, JANUARY 17TH"])(
    "a show that may be here on another day is not imported on its old one: %s",
    async (place: string) => {
      server.act(1, "Band B");
      server.list(`Band B - MOVED TO ${place}`, at(10));
      const { report, batch } = await refresh();
      expect(report).toContain("MOVED TO");
      expect(batch).toEqual([]);
    },
  );

  test("a name that may be a note about times or prices is never created unasked", async () => {
    server.act(1, "Band B");
    for (const [i, name] of ["9 PM - Zzyx Quorn", "Zzyx Quorn 9pm", "Zzyx Quorn $10", "Doors at noon"].entries()) server.list(`Band B${i} w/ ${name}`, at(10 + i));
    server.act(2, "Band B0");
    server.act(3, "Band B1");
    server.act(4, "Band B2");
    server.act(5, "Band B3");
    const { batch, report } = await refresh();
    expect(batch).toEqual([]);
    expect(report.match(/may be a note about times or prices/g)).toHaveLength(4);
  });

  test("a show moved to a room whose name starts like this one's is moved away", async () => {
    server.show(100, at(10), [server.act(1, "Band B")]);
    server.list("Band B - MOVED TO THE HALL NORTH", at(10));
    const { changes, report } = await refresh();
    expect(changes.shows).toEqual([]);
    expect(report).toContain("Moved or cancelled in the feed (1)");
  });

  test("a cancelled show the feed still lists says so", async () => {
    server.show(100, at(10), [server.act(1, "Band B")], { is_cancelled: true });
    server.list("Band B", at(10));
    expect((await refresh()).report).toContain("marked cancelled here, and the feed still lists it");
  });

  test("a second show of an act that night never reaches the batch file", async () => {
    server.show(100, at(10, 3), [server.act(1, "Headliner")]);
    server.act(2, "Other Band");
    server.list("Headliner", at(10, 3));
    server.list("Headliner", at(10, 6));
    server.list("Other Band", at(14, 3));
    server.list("Other Band", at(14, 6));
    const { batch, report } = await refresh();
    expect(batch).toHaveLength(1);
    expect(batch[0].music_at).toBe("7:00 PM");
    expect(report).toContain("Needs a decision (2)");
  });
});

describe("compareNights", () => {
  const event = (date: string, title: string, acts: string[], musicAt?: string): FeedEvent => ({ date, title, acts: acts.map((name) => ({ name })), musicAt });
  const stored = (id: number, event_date: string, ...names: string[]): StoredShow => ({ id, event_date, artists: names.map((name, i) => ({ id: id * 10 + i, name })) });
  const compare = (upcoming: FeedEvent[], shows: StoredShow[]) => compareNights({ upcoming, all: upcoming, stored: shows, zone: ZONE, window: WINDOW });

  test("an early and a late show of one act each take the nearer start", () => {
    const { matches } = compare(
      [event("2027-01-10", "Band", ["Band"], "10:00 PM"), event("2027-01-10", "Band", ["Band"], "7:00 PM")],
      [stored(1, at(10, 3), "Band"), stored(2, at(10, 6), "Band")],
    );
    expect(matches.map((m) => [m.listing.event.musicAt, m.show.id, m.start])).toEqual([
      ["10:00 PM", 2, undefined],
      ["7:00 PM", 1, undefined],
    ]);
  });

  test("a close name is a difference, not a missing act", () => {
    const [match] = compare([event("2027-01-10", "", ["Band", "Full Circle Boys"])], [stored(1, at(10), "Band", "Full Circle")]).matches;
    expect(match.missing).toEqual([]);
    expect(match.differs).toHaveLength(1);
  });

  test("a short stored name inside a longer one is not that act", () => {
    const low = compare([event("2027-01-10", "", ["Low Cut Connie", "Opener"])], [stored(1, at(10), "Low", "Opener")]).matches[0];
    expect(low.sure).toBe(false);
    const second = compare([event("2027-01-10", "", ["Band", "Low Cut Connie"])], [stored(1, at(10), "Band", "Low")]).matches[0];
    expect(second.differs).toHaveLength(1);
  });

  test("words that mean more to come are not acts", () => {
    const [match] = compare([event("2027-01-10", "", ["Band", "Special Guests", "TBA", "more!"])], [stored(1, at(10), "Band")]).matches;
    expect(match.missing).toEqual([]);
  });

  test("a late show the feed dropped is gone, not a copy of the early one", () => {
    const { gone, storedTwice } = compare([event("2027-01-10", "", ["Band"], "7:00 PM")], [stored(1, at(10, 3), "Band"), stored(2, at(10, 6), "Band")]);
    expect(gone.map((g) => g.show.id)).toEqual([2]);
    expect(storedTwice).toEqual([]);
  });

  test("event text stored as an act is a difference", () => {
    const [match] = compare([event("2027-01-10", "An Evening with Band", ["Band"])], [stored(1, at(10), "An Evening", "Band")]).matches;
    expect(match.differs).toEqual(['the show has "An Evening", which the feed has only inside other text']);
  });

  test("a gone show says where else the feed lists it", () => {
    const { gone } = compare([event("2027-02-10", "", ["Band"])], [stored(1, at(10), "Band")]);
    expect(gone[0].notes).toEqual(["the feed lists it on 2027-02-10"]);
  });

  test("keys are dated, and unique when a night repeats a title", () => {
    const night = event("2027-01-10", "Kids Night", []);
    expect(listings([night, night]).map((l) => l.key)).toEqual(["2027-01-10 kids night", "2027-01-10 kids night #2"]);
  });
});

describe("names", () => {
  test("a key ignores case, accents and punctuation, and keeps a name that is only symbols", () => {
    expect(nameKey("JOS\u00c9 & The  \u201cBand\u201d!")).toBe("jose and the band");
    expect(nameKey("@")).toBe("@");
    expect(nameKey("@")).not.toBe(nameKey("!!!"));
  });

  test("onlyNames reads a joined bill, and near names are found", () => {
    expect(onlyNames("Band A, PeZ and The Owls", ["Band A", "PEZ", "Owls"])).toBe(true);
    expect(onlyNames("Band A, PeZ and Others", ["Band A", "PEZ"])).toBe(false);
    expect(nearName("@", "@ (pronounced 'at')")).toBe(true);
    expect(nearName("Mdou Moctar (solo)", "Mdou Moctar")).toBe(true);
  });
});

describe("the files a person edits", () => {
  test("a decisions file with anything unknown is refused", () => {
    for (const bad of [
      "nope",
      `{"hall":{}}`,
      `{"7":{"listing":{}}}`,
      `{"7":{"listings":{"k":{}}}}`,
      `{"7":{"listings":{"k":{"skip":""}}}}`,
      `{"7":{"listings":{"k":{"acts":["A","a"]}}}}`,
      `{"7":{"artists":{"A":"yes"}}}`,
    ]) {
      expect(() => parseDecisions(bad)).toThrow();
    }
  });

  test("a changes file is refused whole when one part is wrong", () => {
    const file = (show: object) => JSON.stringify({ venue: { id: 7, name: "The Hall" }, shows: [{ show_id: 1, date: "2027-01-10", event_date: at(10), ...show }] });
    expect(parseChanges(file({ add_artists: [{ name: "A", id: 3 }] })).shows).toHaveLength(1);
    for (const bad of [{ add_artists: [{ name: "A" }] }, { add_artists: [{ name: "A", id: 3, new: true }] }, { start: { to: "late" } }, { start: { to: "7:00 PM", door_at: "6:00 PM" } }, { add_artists: [{ name: "A", id: 3, role: "x" }] }, { title: "x" }]) {
      expect(() => parseChanges(file(bad))).toThrow(/shows\[0\]/);
    }
  });

  test("a ticket link loses its click tracking only", () => {
    expect(plainTicketUrl("https://t.example/e/1?pl=hall&REFID=site&utm_source=x&event=9")).toBe("https://t.example/e/1?event=9");
    expect(plainTicketUrl("https://t.example/e/1?a=b%20c")).toBe("https://t.example/e/1?a=b%20c");
  });
});
