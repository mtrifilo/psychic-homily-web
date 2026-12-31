/**
 * `ph venue apply`: write a reviewed changes file onto shows that are already
 * stored. It adds acts and text-only names, corrects start times, fills empty
 * times and sets the marks of a party night, and nothing else. A dry run unless --confirm.
 *
 * Running a file twice changes nothing the second time: each step first reads
 * the show and leaves alone what is already so.
 */
import { APIClient } from "../lib/api";
import { gray, green } from "../lib/ansi";
import * as display from "../lib/display";
import { lookup, once } from "../lib/lookup";
import { printable } from "../lib/radio";
import { marksNight, parseChanges, type AddedAct, type ChangesFile, type ShowChange } from "../lib/refresh/changes";
import { sameArtistName } from "../lib/refresh/names";
import { dayInZone, resolveShowTimes, type ShowTimes } from "../lib/showTimes";
import { textOnlyLabel } from "../lib/festivalLineup";
import { artistsNamed, billOf, hasArtistPageWarning, textActsBody, type ArtistsNamed, type BillEntry, type StoredBill } from "../lib/textActs";
import { knownTimezone, resolveVenueTimezone } from "../lib/timezone";
import { venueZones, type VenueZone, type ZonePlace } from "../lib/venueZone";
import type { EnvironmentConfig } from "../lib/types";
import { addArtistsToShow, getShow } from "./show";
import { backfillShowTimes, describeShowTimeRefusal, timesToBackfill } from "./submit-show";

/** The parts of GET /shows/{id} an edit is checked against. */
interface ShowRow extends StoredBill {
  id: number;
  event_date: string;
  doors_at?: string | null;
  music_at?: string | null;
  is_cancelled?: boolean;
  is_party_night?: boolean;
  night_kind?: string | null;
  venues?: { id: number; timezone?: string | null }[];
}

export interface ApplyResult {
  changed: number;
  unchanged: number;
  failed: number;
}

const sameInstant = (a: string | null | undefined, b: string | null | undefined): boolean => !!a && !!b && Date.parse(a) === Date.parse(b);

/** The zone of the file's venue, by the show's copy of it or, when that has none, by the venue itself. */
type VenueZoneOf = (venue: { id: number; timezone?: string | null }) => Promise<VenueZone>;

function fileVenueZone(client: APIClient): VenueZoneOf {
  const zoneOf = venueZones(client);
  const byRow = once(
    async (id: number) => zoneOf(await lookup(`venue ${id}`, () => client.get<ZonePlace>(`/venues/${id}`))),
  );
  return (venue) => (knownTimezone({ timezone: venue.timezone }) ? zoneOf(venue) : byRow(venue.id));
}

/** The show a change is for, checked to still be the one that was reviewed. */
async function reviewedShow(client: APIClient, change: ShowChange, venueId: number, zoneOf: VenueZoneOf): Promise<{ show: ShowRow; zone: VenueZone }> {
  const show = (await lookup(`show ${change.show_id}`, () => getShow(client, String(change.show_id)))) as ShowRow | null;
  if (!show) throw new Error("the show is no longer stored");
  const venue = show.venues?.find((v) => v.id === venueId);
  if (!venue) throw new Error(`the show is not at venue ${venueId}`);
  const zone = await zoneOf(venue);
  const day = dayInZone(Date.parse(show.event_date), zone.timezone ?? resolveVenueTimezone());
  if (day !== change.date) throw new Error(`the show is now on ${day}, not ${change.date}`);
  if (show.is_cancelled) throw new Error("the show is marked cancelled");
  return { show, zone };
}

/** Refuses a show that no longer starts when it did in the file, unless the file's own correction is why. */
function checkStart(show: ShowRow, change: ShowChange, times?: ShowTimes): void {
  if (sameInstant(show.event_date, change.event_date) || (change.start && sameInstant(show.event_date, times?.musicAt))) return;
  throw new Error(`the start changed since the file was made: it is ${show.event_date}, not ${change.event_date}`);
}

/**
 * Move a show's start to the reviewed clock. event_date and music_at are
 * written together, because the show page prints both as the start. Returns
 * whether an empty doors time is set too, or null when the show already starts then.
 */
async function correctStart(client: APIClient, show: ShowRow, times: ShowTimes, confirm: boolean): Promise<{ doors: boolean } | null> {
  const to = times.musicAt!;
  const { event_date, music_at, doors_at } = show;
  if (sameInstant(event_date, to) && sameInstant(music_at, to)) return null;
  if (music_at && !sameInstant(music_at, event_date) && !sameInstant(music_at, to)) {
    throw new Error(`the show has its own music time, ${music_at}; correct it on the site`);
  }
  const doors = doors_at ?? times.doorsAt;
  if (doors && Date.parse(doors) > Date.parse(to)) throw new Error(`doors at ${doors} would be after the new start; correct it on the site`);
  const setsDoors = !doors_at && times.doorsAt !== undefined;
  if (confirm) {
    await client.put(`/shows/${show.id}`, { event_date: to, music_at: to, ...(setsDoors ? { doors_at: times.doorsAt } : {}) });
  }
  return { doors: setsDoors };
}

/** `names` are the text-only names to add, each with the artist that the change bills after it, if any. */
type NightEdits = Pick<ShowChange, "is_party_night" | "night_kind"> & { names: (AddedAct & { before?: AddedAct })[] };

/** What a change writes besides artists and times: text-only names the bill lacks, and night marks the show does not have. Null when there is nothing. */
function nightEdits(show: ShowRow, change: ShowChange): NightEdits | null {
  const bill = billOf(show);
  const names = (change.add_artists ?? []).flatMap((act, index, acts) => {
    if (!act.text_only || bill.some((other) => sameArtistName(other.name, act.name))) return [];
    return [{ ...act, before: acts.slice(index).find((later) => !later.text_only) }];
  });
  const edits: NightEdits = { names };
  if (change.is_party_night !== undefined && change.is_party_night !== (show.is_party_night ?? false)) edits.is_party_night = change.is_party_night;
  // The site stores it without the space around it.
  const kind = change.night_kind?.trim();
  if (kind !== undefined && kind !== show.night_kind) edits.night_kind = kind;
  return edits.names.length > 0 || marksNight(edits) ? edits : null;
}

/** The show's whole bill with the new text-only names on it: each before the artist it precedes in the change, or last. */
function billWith(show: ShowRow, names: NightEdits["names"]): BillEntry[] {
  const bill = billOf(show);
  for (const { name, act_kind, before } of names) {
    const at = before ? bill.findIndex((act) => !("text_only" in act) && (act.id === before.id || sameArtistName(act.name, before.name))) : -1;
    bill.splice(at === -1 ? bill.length : at, 0, { name, text_only: true, ...(act_kind ? { act_kind } : {}) });
  }
  return bill;
}

/** Writes nightEdits in one request, or in a dry run says what it would write. */
async function applyNight(client: APIClient, show: ShowRow, { names, ...marks }: NightEdits, pages: Map<string, { id: number; name: string }[]>, confirm: boolean): Promise<void> {
  if (confirm) {
    // text_acts replaces the stored names, so it is sent only when one is added, and then as the whole bill.
    await client.put(`/shows/${show.id}`, { ...(names.length > 0 ? { text_acts: textActsBody(billWith(show, names)) } : {}), ...marks });
  }
  const verb = confirm ? "" : "would be ";
  for (const act of names) {
    display.info(`  ${green("ADD")} "${printable(act.name)}" ${verb}added (${printable(textOnlyLabel(act))}); no artist page is made`);
    const stored = pages.get(act.name) ?? [];
    if (stored.length > 0) display.warn(`  ${printable(hasArtistPageWarning(act.name, stored))}`);
  }
  if (marks.is_party_night !== undefined) display.info(`  ${green("PARTY NIGHT")} ${verb}${marks.is_party_night ? "marked" : "unmarked"}`);
  if (marks.night_kind !== undefined) display.info(`  ${green("KIND OF NIGHT")} ${verb}set to "${printable(marks.night_kind)}"`);
}

/** Apply one show's change. Returns whether anything was, or in a dry run would be, written. Throws when it cannot be. */
async function applyChange(client: APIClient, env: EnvironmentConfig, change: ShowChange, venueId: number, zoneOf: VenueZoneOf, pagesNamed: ArtistsNamed, confirm: boolean): Promise<boolean> {
  const { show, zone } = await reviewedShow(client, change, venueId, zoneOf);
  const verb = confirm ? "" : "would be ";
  let wrote = false;

  // All that can stop the change is read and checked before its first write.
  const billed = show.artists ?? [];
  const absent = (change.add_artists ?? []).filter((act) => !act.text_only && !billed.some((artist) => artist.id === act.id || sameArtistName(artist.name, act.name)));
  const asText = absent.find((act) => (show.text_acts ?? []).some((text) => sameArtistName(text.name, act.name)));
  if (asText) throw new Error(`"${asText.name}" is on the bill as text only; make it an artist on the site`);
  const night = nightEdits(show, change);
  const pages = new Map<string, Awaited<ReturnType<ArtistsNamed>>>();
  for (const { name } of night?.names ?? []) pages.set(name, await pagesNamed(name));

  const clocks = change.start ? { music: change.start.to, doors: change.start.doors_at } : change.fill_times && { music: change.fill_times.music_at, doors: change.fill_times.doors_at };
  if (clocks) {
    const times = resolveShowTimes({
      eventDate: change.date,
      statedMusic: clocks.music,
      statedDoors: clocks.doors,
      timezone: zone.timezone,
    });
    if (zone.timezone === undefined) throw new Error(`no time zone is known for the venue: ${zone.why}. Correct its city, state and country on the site`);
    if (times.refusals.length > 0) throw new Error(times.refusals.map(describeShowTimeRefusal).join("; "));
    checkStart(show, change, times);
    if (change.start) {
      const corrected = await correctStart(client, show, times, confirm);
      if (corrected) {
        const from = change.start.from ? ` from ${printable(change.start.from)}` : "";
        const doors = corrected.doors ? `, and doors set to ${change.start.doors_at}` : "";
        display.info(`  ${green("START")} ${verb}corrected${from} to ${change.start.to}${doors} (${zone.timezone})`);
        wrote = true;
      } else display.info(`  ${gray("SKIP")} it already starts at ${change.start.to}`);
    } else {
      // Filling a music time other than the start would print two starts on the page.
      if (!sameInstant(show.event_date, times.musicAt)) throw new Error(`the show starts at ${show.event_date}, not at the music time ${clocks.music}`);
      const fill = timesToBackfill(show, times);
      if (fill && confirm) await backfillShowTimes(client, show.id, times);
      if (fill) {
        display.info(`  ${green("TIMES")} ${verb}filled: ${[fill.musicAt && `music ${clocks.music}`, fill.doorsAt && `doors ${clocks.doors}`].filter(Boolean).join(", ")} (${zone.timezone})`);
        wrote = true;
      } else display.info(`  ${gray("SKIP")} it has no empty time to fill`);
    }
  } else checkStart(show, change);

  if (change.add_artists?.length && absent.length === 0 && !night?.names.length) display.info(`  ${gray("SKIP")} the acts are already on the bill`);
  if ((change.is_party_night ?? show.is_party_night) && (absent.length > 0 || (night?.is_party_night && billed.length > 0))) {
    display.warn("  with an artist on its bill, the show is listed as a concert, whatever its party mark says");
  }
  if (absent.length > 0) {
    const results = await addArtistsToShow(String(show.id), absent, env, confirm);
    const failure = results.find((r) => r.action === "error" || r.action === "not_found");
    if (failure) throw new Error(`"${failure.name}" was not added${failure.error ? `: ${failure.error}` : ""}${wrote && confirm ? " (its start or times were written)" : ""}`);
    // A dry run returns no results; its preview above says what it would add.
    if (!confirm || results.some((r) => r.action === "added")) wrote = true;
  }
  if (!night) return wrote;
  try {
    // The artists just added moved the places of the text-only names.
    const current = confirm && absent.length > 0 && night.names.length > 0 ? ((await lookup(`show ${show.id}`, () => getShow(client, String(show.id)))) as ShowRow | null) : show;
    if (!current) throw new Error("the show is no longer stored");
    await applyNight(client, current, night, pages, confirm);
  } catch (err) {
    if (!wrote || !confirm) throw err;
    throw new Error(`${err instanceof Error ? err.message : String(err)} (its artists or times were written; its text-only names and night marks were not)`);
  }
  return true;
}

export async function applyChanges(file: ChangesFile, env: EnvironmentConfig, confirm: boolean): Promise<ApplyResult> {
  const client = new APIClient(env);
  const pagesNamed = once((name) => artistsNamed(client, name));
  const zoneOf = fileVenueZone(client);
  const result: ApplyResult = { changed: 0, unchanged: 0, failed: 0 };
  for (const [index, change] of file.shows.entries()) {
    display.header(`Show ${change.show_id} on ${change.date} [${index + 1}/${file.shows.length}]`);
    if (change.listing) display.info(`  In the feed: ${printable(change.listing)}`);
    try {
      if (await applyChange(client, env, change, file.venue.id, zoneOf, pagesNamed, confirm)) result.changed++;
      else result.unchanged++;
    } catch (err) {
      result.failed++;
      display.error(`Show ${change.show_id}: ${printable(err instanceof Error ? err.message : String(err))}`);
    }
  }
  return result;
}

/** The command. Each show stands alone; the exit code is 1 when any failed. */
export async function runVenueApply(path: string, env: EnvironmentConfig, confirm: boolean): Promise<void> {
  const file = Bun.file(path);
  if (!(await file.exists())) throw new Error(`File not found: ${path}`);
  const changes = parseChanges(await file.text());
  if (changes.shows.length === 0) {
    display.warn("The file has no changes.");
    return;
  }
  const { changed, unchanged, failed } = await applyChanges(changes, env, confirm);
  display.header("Summary");
  display.info(`${changed} show(s) ${confirm ? "changed" : "to change"}, ${unchanged} already up to date, ${failed} failed`);
  if (!confirm) display.warn("Dry run. Pass --confirm to write.");
  // Not process.exit(): pages of shows already written still have to be refreshed at the end of the run.
  if (failed > 0) process.exitCode = 1;
}
