/** What a refresh leaves behind for one venue: the batch file, the changes file and the report. */
import { basename } from "node:path";
import type { AddedAct, ChangesFile, ShowChange } from "./changes";
import type { DroppedCounts } from "../feeds/screen";
import { listingText, storedClock, type StoredShow } from "./compare";
import { textOnlyLabel } from "../festivalLineup";
import type { PreparedList } from "./listings";
import { describe, type NewShow, type RefreshPlan, type RefreshVenue } from "./plan";

/** Query parameters that say where a click came from, not which event it is for. */
const TRACKING_PARAM = /^(?:skin|pl|refid|irgwc|clickid|came_?from|brand|wt\.mc_id|utm_.*|_ga.*|affil.*)$/i;

/** A ticket link without the venue's own click tracking. */
export function plainTicketUrl(link: string): string {
  const url = new URL(link);
  const tracking = [...url.searchParams.keys()].filter((key) => TRACKING_PARAM.test(key));
  if (tracking.length === 0) return link;
  for (const key of tracking) url.searchParams.delete(key);
  return url.toString();
}

/** The `ph batch` item that creates a show. Every act is settled, so the batch does not match names again. */
export function batchItem({ listing, acts, title, isPartyNight, nightKind, musicAt, doorsAt }: NewShow, venue: RefreshVenue): Record<string, unknown> {
  const { event, date } = listing;
  return {
    entity_type: "show",
    ...(title ? { title } : {}),
    ...(isPartyNight ? { is_party_night: true } : {}),
    ...(nightKind ? { night_kind: nightKind } : {}),
    event_date: date,
    city: venue.city,
    state: venue.state,
    artists: acts,
    venues: [{ name: venue.name, city: venue.city, state: venue.state }],
    ...(musicAt ? { music_at: musicAt } : {}),
    ...(doorsAt ? { doors_at: doorsAt } : {}),
    ...(event.price !== undefined ? { price: event.price } : {}),
    ...(event.doorPrice !== undefined ? { door_price: event.doorPrice } : {}),
    ...(event.ticketUrl ? { ticket_url: plainTicketUrl(event.ticketUrl) } : {}),
    ...(event.ageRequirement ? { age_requirement: event.ageRequirement } : {}),
  };
}

export function changesFile(plan: RefreshPlan, venue: RefreshVenue): ChangesFile {
  return { venue: { id: venue.id, name: venue.name }, shows: plan.changes };
}

const marksNight = (change: ShowChange) => change.is_party_night !== undefined || change.night_kind !== undefined;

/** The report's groups and how many each holds, in the report's order. */
export function groupCounts(plan: RefreshPlan): [string, number][] {
  return [
    ["new shows", plan.newShows.length],
    ["already stored", plan.storedCount],
    ["times to fill", plan.timesToFill.length],
    ["start time differs", plan.startDiffers.length],
    ["support acts missing", plan.changes.filter((c) => c.add_artists).length],
    ["need a decision", plan.questions.length],
    ["gone from the feed", plan.gone.length],
    ["moved or cancelled", plan.calledOff.length],
    ["stored twice", plan.storedTwice.length],
    ["names that differ", plan.differs.length],
    ["skipped", plan.skipped.length],
    // Counted only when there are any, since few venues have party nights.
    ...(plan.changes.some(marksNight) ? [["party marks to set", plan.changes.filter(marksNight).length] as [string, number]] : []),
  ];
}

/** Feed text inside a Markdown line: no line breaks or markup, and a mark where a character would show nothing. */
function plain(text: string): string {
  return text.replace(/[\p{Cc}\p{Zl}\p{Zp}]+/gu, " ").replace(/\p{Cf}/gu, "\uFFFD").replace(/([\\`*_[\]<>|])/g, "\\$1");
}

/** An act as the report lists it: the stored artist's id, that it is new, or that it is text only. */
function actText(act: AddedAct): string {
  return `${plain(act.name)}${act.text_only ? ` (${plain(textOnlyLabel(act))})` : act.id ? ` #${act.id}` : " (new artist)"}`;
}

/** A decisions-file key as code, so it can be copied whole. */
function code(key: string): string {
  return `\`${key.replace(/[`\p{Cc}\p{Zl}\p{Zp}]/gu, " ")}\``;
}

export interface ReportContext {
  venue: RefreshVenue;
  zone: string;
  readAt: Date;
  contentHash: string;
  /** The prepared list the events came from, when no feed was read. */
  prepared?: PreparedList;
  inFeed: number;
  /** Events the feed gave that are not among the upcoming ones. */
  dropped: DroppedCounts | null;
  files: { batch: string; changes: string };
}

export function report(plan: RefreshPlan, context: ReportContext): string {
  const { venue, zone, files, prepared } = context;
  const lines: string[] = [];
  const section = (title: string, intro: string, rows: string[]) => {
    if (rows.length > 0) lines.push("", `## ${title} (${rows.length})`, "", ...(intro ? [intro, ""] : []), ...rows.map((row) => `- ${row}`));
  };
  const show = (s: StoredShow) => plain(describe(s));

  lines.push(`# ${plain(venue.name)} (venue ${venue.id})`, "", `${prepared ? "Compared" : "Read"} ${context.readAt.toISOString()}. Nothing was written to the site.`, "");
  if (prepared) lines.push(`The events came from a prepared list, read ${prepared.readAt.toISOString()} from ${code(prepared.sourceUrl)}. The feed below means that list.`, "");
  const dropped = Object.entries(context.dropped ?? {}).filter(([, count]) => count > 0);
  const left = dropped.map(([why, count]) => `${count} ${why.replaceAll("_", " ")}`).join(", ");
  lines.push(`- ${context.inFeed} upcoming listings in the feed${left ? ` (left out: ${left})` : ""}`, ...groupCounts(plan).map(([name, count]) => `- ${count} ${name}`));

  section(
    "Needs a decision",
    "None of these is in the files. Put the answers in a decisions file, by the key shown, and run the command again.",
    plan.questions.map((q) => `${q.date} ${plain(q.text)}${q.showId ? ` (show #${q.showId})` : ""}\n  - key: ${code(q.key)}${q.reasons.map((r) => `\n  - ${plain(r)}`).join("")}`),
  );
  section(
    "New shows",
    `In \`${basename(files.batch)}\`. Check that each is a concert: a stored first act does not prove it. An event name is stored only when a decision gives a title.`,
    plan.newShows.map(({ listing, acts, title, isPartyNight, nightKind, musicAt, doorsAt }) => {
      const { event } = listing;
      const bill = acts.map(actText).join(", ") || "nobody named";
      const night = `${isPartyNight ? "; party night" : ""}${nightKind ? `; kind "${plain(nightKind)}"` : ""}`;
      const times = [doorsAt && `doors ${doorsAt}`, musicAt ? `music ${musicAt}` : "no start stated"].filter(Boolean).join(", ");
      const link = event.ticketUrl ? `tickets at ${new URL(event.ticketUrl).host}` : "";
      const terms = [event.price !== undefined && `$${event.price}`, event.doorPrice !== undefined && `$${event.doorPrice} at the door`, event.ageRequirement, link].filter(Boolean).join(", ");
      return `${listing.date} ${bill}; ${times}${terms ? `; ${plain(terms)}` : ""}${title ? `; title "${plain(title)}"` : ""}${night}${event.title ? `; listed as "${plain(event.title)}"` : ""}`;
    }),
  );
  section(
    "Support acts missing",
    `In \`${basename(files.changes)}\`.`,
    plan.changes.flatMap((c) =>
      c.add_artists ? [`${c.date} #${c.show_id} (${plain((c.bill ?? []).join(", "))}): add ${c.add_artists.map(actText).join(", ")}`] : [],
    ),
  );
  section(
    "Party marks to set",
    `In \`${basename(files.changes)}\`.`,
    plan.changes.filter(marksNight).map((c) => {
      const marks = [c.is_party_night !== undefined && (c.is_party_night ? "a party night" : "not a party night"), c.night_kind !== undefined && `kind "${plain(c.night_kind)}"`];
      return `${c.date} #${c.show_id} (${plain((c.bill ?? []).join(", "))}): ${marks.filter(Boolean).join(", ")}`;
    }),
  );
  section(
    "Start time differs",
    `Corrected in \`${basename(files.changes)}\` unless a reason is given.`,
    plan.startDiffers.map((d) => `${d.date} ${show(d.show)}: stored ${d.stored}, feed ${d.feed}${d.doors ? `; doors set to ${d.doors}` : ""}${d.notProposed ? `. Not in the file: ${d.notProposed}. Key: ${code(d.key)}` : ""}`),
  );
  section(
    "Times to fill",
    `In \`${basename(files.changes)}\`. Only empty fields are filled.`,
    plan.timesToFill.map((t) => `${t.date} ${show(t.show)}: ${[t.music && `music ${t.music}`, t.doors && `doors ${t.doors}`].filter(Boolean).join(", ")}`),
  );
  section(
    "Gone from the feed",
    "Reported only. The show may be cancelled or moved.",
    plan.gone.map((g) => `${g.date} ${storedClock(g.show, zone)} ${show(g.show)}${g.show.is_cancelled ? ", already marked cancelled" : ""}${g.notes.map((n) => `; ${plain(n)}`).join("")}`),
  );
  section("Moved or cancelled in the feed", "Reported only.", plan.calledOff.map((c) => `${c.date} ${show(c.show)}: "${plain(c.text)}"`));
  section(
    "Stored twice",
    "Reported only. Neither copy is changed until one is removed.",
    plan.storedTwice.map(({ date, shows: [a, b] }) => `${date} ${show(a)} ${storedClock(a, zone)} and ${show(b)} ${storedClock(b, zone)}`),
  );
  section(
    "Names that differ",
    "Reported only. To use another bill, answer with `acts` under the key.",
    plan.differs.map((d) => `${d.date} ${show(d.show)}: ${d.notes.map(plain).join("; ")}\n  - key: ${code(d.key)}`),
  );
  section("Skipped by decision", "", plan.skipped.map((s) => `${s.listing.date} ${plain(listingText(s.listing.event))}: ${plain(s.reason)}`));
  section("Decisions that matched nothing", "Check the spelling.", plan.unusedDecisions.map(plain));

  lines.push(
    "",
    "## Next",
    "",
    `1. New shows: \`ph batch ${files.batch}\`, then the same with \`--confirm\`.`,
    `2. Changes to stored shows: \`ph venue apply ${files.changes}\`, then the same with \`--confirm\`.`,
    // The hash is of the feed as its script reads it, which a prepared list is not.
    ...(prepared ? [] : [`3. When everything above is settled: \`ph sources run venue ${venue.id} --mark-refreshed ${context.contentHash}\`. Later checks then report only new changes.`]),
    "",
  );
  return lines.join("\n");
}
