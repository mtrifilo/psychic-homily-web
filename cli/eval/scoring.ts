/**
 * Pure scoring logic for /ingest extraction evals.
 *
 * Compares a model's extracted batch JSON against a human-verified golden batch
 * JSON and produces per-entity accuracy metrics: artists found / missed /
 * hallucinated, venue correctness, festival field correctness, billing-tier
 * agreement, show recall, and show price + bill-role agreement (which compare
 * absence as well as value). Kept free of any promptfoo / I/O dependency so it
 * is unit-testable
 * with `bun test` (cli/test/eval-scoring.test.ts) and reusable by a fallback
 * harness if promptfoo is ever dropped. The one CLI import is pure: it is the
 * product's definition of "this act states no slot", nothing more.
 */
import { statesASlot } from "../src/lib/setType.ts";

import { parseClockTime } from "../src/lib/showTimes";

export interface BatchItem {
  entity_type: string;
  name?: string;
  title?: string;
  city?: string;
  state?: string;
  series_slug?: string;
  edition_year?: number;
  start_date?: string;
  end_date?: string;
  artists?: Array<{
    name: string;
    billing_tier?: string;
    is_headliner?: boolean;
    set_type?: string;
  }>;
  venues?: Array<{ name?: string; city?: string; state?: string; is_primary?: boolean }>;
  price?: number | string;
  door_price?: number | string;
  /**
   * Declared, not left to the index signature below: `scheduleKey` and `showKey`
   * read these, and through `[key: string]: unknown` a typo compiles and turns
   * every schedule into the all-absent key, which scores as perfect agreement.
   */
  event_date?: string;
  doors_at?: string;
  music_at?: string;
  [key: string]: unknown;
}

export interface EntityScore {
  /** count present in the golden set */
  expected: number;
  /** count correctly produced */
  found: number;
  /** golden items the model failed to produce */
  missed: string[];
  /** model items not in the golden set (false positives) */
  hallucinated: string[];
  /** found / expected, in [0, 1]; 1.0 when expected is 0 */
  recall: number;
}

export interface FestivalFieldScore {
  field: string;
  expected: unknown;
  actual: unknown;
  correct: boolean;
}

/** matched / comparable agreement on one family of fields, in [0, 1]. */
export interface FieldAgreement {
  matched: number;
  comparable: number;
  rate: number;
  /** One line per disagreement, for the eval report. */
  mismatches: string[];
}

export interface ShowFieldScore {
  /**
   * Golden shows the model produced at all (matched on date + venue), plus the
   * shows it produced that no golden show claims. Carries a rate like every
   * other metric, so no consumer re-derives the ratio.
   *
   * The price and bill-role rates below are computed only over MATCHED shows,
   * so a missed show leaves them with nothing to compare and a vacuous 1. Any
   * gate on those two must therefore also require `missed` to be empty, or a
   * model that emits the wrong date passes rules it never obeyed.
   */
  shows: {
    expected: number;
    matched: number;
    missed: string[];
    hallucinated: string[];
    rate: number;
  };
  /**
   * `price` and `door_price` compared INCLUDING absence: a show the source
   * states one price for must carry no `door_price` at all.
   */
  prices: FieldAgreement;
  /**
   * `set_type` compared INCLUDING absence, over the acts the model produced.
   * A slot the source never stated must come back unstated.
   */
  billRoles: FieldAgreement;
}

export interface ShowTimesScore {
  /** count of golden shows, each of which states one schedule */
  expected: number;
  /** count of golden schedules the model reproduced */
  found: number;
  /** golden schedules the model did not produce */
  missed: string[];
  /** schedules the model produced that no golden show states */
  invented: string[];
  /** found / expected, in [0, 1]; 1.0 when there are no golden shows */
  recall: number;
}

export interface ExtractionScore {
  artists: EntityScore;
  venues: EntityScore;
  /** Agreement between the golden shows' stated schedules and the model's. */
  showTimes: ShowTimesScore;
  /** Per-festival field correctness (name, dates, slug, year). */
  festivalFields: FestivalFieldScore[];
  /** Fraction of golden lineup artists whose billing_tier matches in the model output. */
  billingTierAgreement: FieldAgreement;
  /** Show price + bill-role agreement, both scored on absence as well as value. */
  showFields: ShowFieldScore;
  /** Weighted overall score in [0, 1]. */
  overall: number;
}

/** Case-insensitive, whitespace-trimmed key for name matching. Preserves accents. */
export function normalizeName(name: string): string {
  return name.trim().toLowerCase().replace(/\s+/g, " ");
}

function itemsOfType(batch: BatchItem[], type: string): BatchItem[] {
  return batch.filter((x) => x.entity_type === type);
}

/**
 * Score a single entity type (artist/venue) by name-set recall and false positives.
 *
 * Names are matched on a normalized key (case/whitespace-insensitive), so two
 * golden entries that normalize to the same key collapse to one — `expected`
 * counts UNIQUE normalized names, not raw rows. Today's fixtures have no such
 * collisions; if a future fixture has a legitimately duplicated name, count it
 * once in the golden or this metric will report fewer expected than rows.
 */
export function scoreEntitySet(
  expected: BatchItem[],
  actual: BatchItem[],
  nameKey: "name" | "title" = "name",
): EntityScore {
  const expectedNames = new Map<string, string>();
  for (const e of expected) {
    const raw = e[nameKey] as string | undefined;
    if (raw) expectedNames.set(normalizeName(raw), raw);
  }
  const actualNames = new Map<string, string>();
  for (const a of actual) {
    const raw = a[nameKey] as string | undefined;
    if (raw) actualNames.set(normalizeName(raw), raw);
  }

  const missed: string[] = [];
  let found = 0;
  for (const [key, raw] of expectedNames) {
    if (actualNames.has(key)) found++;
    else missed.push(raw);
  }

  const hallucinated: string[] = [];
  for (const [key, raw] of actualNames) {
    if (!expectedNames.has(key)) hallucinated.push(raw);
  }

  const expectedCount = expectedNames.size;
  return {
    expected: expectedCount,
    found,
    missed,
    hallucinated,
    recall: expectedCount === 0 ? 1 : found / expectedCount,
  };
}

/** Compare a festival's scalar fields against the golden festival. */
export function scoreFestivalFields(
  expected: BatchItem | undefined,
  actual: BatchItem | undefined,
): FestivalFieldScore[] {
  if (!expected) return [];
  const fields = ["name", "series_slug", "edition_year", "start_date", "end_date"] as const;
  return fields.map((field) => {
    const exp = expected[field];
    const act = actual?.[field];
    const correct =
      act !== undefined &&
      String(act).trim().toLowerCase() === String(exp).trim().toLowerCase();
    return { field, expected: exp, actual: act, correct };
  });
}

function agreement(matched: number, comparable: number, mismatches: string[]): FieldAgreement {
  return { matched, comparable, rate: comparable === 0 ? 1 : matched / comparable, mismatches };
}

/** One entry on a bill or a lineup, as far as the per-act metrics are concerned. */
type Act = NonNullable<BatchItem["artists"]>[number];

/**
 * Agreement on one per-act field, over the acts the model actually produced.
 *
 * An act the model omitted entirely is skipped rather than counted wrong: that
 * is a recall miss, and recall is the metric that owns it.
 *
 * `stated` reads the value to compare. `undefined` on a GOLDEN act means this
 * metric cannot judge that act. Neither billing tiers nor bill roles return it,
 * because absence is one of the values each compares.
 */
function scoreActField(
  expectedActs: readonly Act[],
  actualActs: readonly Act[],
  stated: (act: Act) => string | null | undefined,
  context: string,
): FieldAgreement {
  const actByName = new Map<string, Act>();
  for (const a of actualActs) {
    if (a.name) actByName.set(normalizeName(a.name), a);
  }

  let matched = 0;
  let comparable = 0;
  const mismatches: string[] = [];
  for (const e of expectedActs) {
    if (!e.name) continue;
    const expValue = stated(e);
    if (expValue === undefined) continue;
    const a = actByName.get(normalizeName(e.name));
    if (!a) continue;
    comparable++;
    const actValue = stated(a) ?? null;
    if (expValue === actValue) matched++;
    else mismatches.push(`${context}${e.name}: expected ${expValue}, got ${actValue}`);
  }
  return agreement(matched, comparable, mismatches);
}

/**
 * Fraction of golden lineup artists whose billing_tier matches the model's.
 *
 * An absent level is `not_stated`, on either side, because that is what the
 * API stores for it: a golden act with no level is a claim that the source
 * states none, and a model that invents one (a headliner off type size, an old
 * guessed level) is wrong about it.
 */
export function scoreBillingTiers(
  expectedFestival: BatchItem | undefined,
  actualFestival: BatchItem | undefined,
): FieldAgreement {
  return scoreActField(
    expectedFestival?.artists ?? [],
    actualFestival?.artists ?? [],
    act => act.billing_tier || "not_stated",
    "",
  );
}

/**
 * A show's identity for matching a model's shows against the golden ones:
 * the date it happens and the venue it happens at. A tour post emits one show
 * per date, so the date alone is nearly always enough; the venue disambiguates
 * two shows on the same night.
 */
function showKey(show: BatchItem): string {
  const first = show.venues?.[0];
  const venue = first?.name ? normalizeName(first.name) : "";
  return `${String(show.event_date ?? "").trim()}|${venue}`;
}

/**
 * The value a show states for a price field, or `null` when it states none.
 *
 * Absence is one of the compared values: the extraction rules forbid deriving
 * `door_price` from `price`, so a show whose source names one price must carry
 * no `door_price` key at all.
 *
 * Anything present that is not a readable amount yields `NaN`, which equals
 * nothing, itself included. The empty test is applied AFTER stripping currency
 * punctuation, because `Number("")` is 0: without it `"$"` and `"   "` would
 * score as a stated free show. A non-string, non-number (an array, an object)
 * is unreadable for the same reason.
 */
function statedPrice(show: BatchItem, field: "price" | "door_price"): number | null {
  const raw = show[field];
  if (raw === undefined || raw === null) return null;
  if (typeof raw === "number") return raw;
  if (typeof raw !== "string") return NaN;
  const stripped = raw.replace(/[$,\s]/g, "");
  if (stripped === "") return raw.trim() === "" ? null : NaN;
  const parsed = Number(stripped);
  return Number.isFinite(parsed) ? parsed : NaN;
}

/**
 * The bill slot an act states, AS WRITTEN, or `null` when it states none.
 *
 * Named apart from setType.ts's `statedSlot` because it answers a deliberately
 * different question. That one resolves the role the CLI would SEND, so it
 * drops anything outside the vocabulary; this one compares what the model
 * WROTE against what the golden wrote, so an out-of-vocabulary role is a
 * disagreement rather than silence, and stray whitespace around a role is not.
 *
 * `statesASlot` is the product's definition of silence, so `performer`, blank
 * and absent all read the same here as they do at the write paths.
 *
 * Reading `is_headliner` is what makes the metric catch the failure the rules
 * exist to prevent: a model that designates the top of the poster reports a
 * slot the source never stated.
 */
function statedSlotAsWritten(act: Act): string | null {
  if (statesASlot(act.set_type)) return act.set_type.trim();
  return act.is_headliner === true ? "headliner" : null;
}

/**
 * Score the show fields the extraction rules govern by an "only when stated"
 * rule: the split advance/door price, and the curated bill role.
 *
 * Scored over the golden shows the model actually produced. A golden show the
 * model missed entirely is reported as missed and contributes nothing to the
 * field rates, mirroring how billing-tier agreement leaves a missing artist to
 * the recall metric.
 */
export function scoreShowFields(expected: BatchItem[], actual: BatchItem[]): ShowFieldScore {
  const expectedShows = itemsOfType(expected, "show");
  // Keyed by date + venue, but a key can legitimately repeat (an early and a
  // late show in one room), so each side holds a QUEUE and a match consumes one
  // entry. Matching against a shared entry would let one produced show satisfy
  // two golden shows and be graded twice.
  const actualByKey = new Map<string, BatchItem[]>();
  for (const show of itemsOfType(actual, "show")) {
    const key = showKey(show);
    const bucket = actualByKey.get(key);
    if (bucket) bucket.push(show);
    else actualByKey.set(key, [show]);
  }

  const missed: string[] = [];
  let matchedShows = 0;
  let priceMatched = 0;
  let priceComparable = 0;
  const priceMismatches: string[] = [];
  let roleMatched = 0;
  let roleComparable = 0;
  const roleMismatches: string[] = [];

  for (const exp of expectedShows) {
    const key = showKey(exp);
    const act = actualByKey.get(key)?.shift();
    if (!act) {
      missed.push(key);
      continue;
    }
    matchedShows++;

    for (const field of ["price", "door_price"] as const) {
      priceComparable++;
      const e = statedPrice(exp, field);
      const a = statedPrice(act, field);
      if (e === a) priceMatched++;
      else priceMismatches.push(`${key} ${field}: expected ${e}, got ${a}`);
    }

    const roles = scoreActField(
      exp.artists ?? [],
      act.artists ?? [],
      statedSlotAsWritten,
      `${key} `,
    );
    roleMatched += roles.matched;
    roleComparable += roles.comparable;
    roleMismatches.push(...roles.mismatches);
  }

  // Whatever is left unconsumed is a show no golden show claims. Recall alone
  // would score a run that invented three tour dates as perfect.
  const hallucinated: string[] = [];
  for (const [key, bucket] of actualByKey) {
    for (let i = 0; i < bucket.length; i++) hallucinated.push(key);
  }

  return {
    shows: {
      expected: expectedShows.length,
      matched: matchedShows,
      missed,
      hallucinated,
      rate: expectedShows.length === 0 ? 1 : matchedShows / expectedShows.length,
    },
    prices: agreement(priceMatched, priceComparable, priceMismatches),
    billRoles: agreement(roleMatched, roleComparable, roleMismatches),
  };
}

/**
 * One stated time as the fact it names rather than as it was typed: the clock
 * "HH:MM" when the time is readable, "?" plus the raw text when the source
 * stated something unreadable, and "" when nothing was stated.
 *
 * Read through the same parser the ingest path uses, so a model that writes
 * "7:30 PM" for an image reading "7:30PM" agrees with the golden: both reach
 * `shows.doors_at` as the same instant, and a spacing difference is not an
 * extraction error. A stated-but-unreadable value stays distinct from an absent
 * one because those are different claims about the source.
 */
function scheduleKeyPart(value: unknown): string {
  if (typeof value !== "string" || value.trim() === "") return "none";
  const clock = parseClockTime(value);
  if (clock === null) return `?${value.trim().toLowerCase()}`;
  return `${String(clock.hour).padStart(2, "0")}:${String(clock.minute).padStart(2, "0")}`;
}

/**
 * The pair of times one show states, as a single comparable key.
 *
 * Spelled `doors=X music=Y` rather than `X|Y` because these keys are printed
 * back to a human in the assertion's reason, and the case the door-time fixtures
 * exist to report is the all-absent one, which rendered as a bare `|`.
 */
function scheduleKey(show: BatchItem): string {
  return `doors=${scheduleKeyPart(show.doors_at)} music=${scheduleKeyPart(show.music_at)}`;
}

/**
 * Compare the schedules the golden shows state against the model's, as
 * MULTISETS rather than per show.
 *
 * The two failure modes these fixtures exist to catch are both answerable
 * without deciding which extracted show is which: a labelled door/show time the
 * model dropped, and a time the model invented from a listing that labelled
 * none. Matching show-to-show would need a key built from the event date or the
 * bill, which would make a year the source never printed, or one misread band
 * name, read as a missing TIME. Multiset comparison keeps this metric about the
 * clocks.
 *
 * A golden show whose listing states no time contributes the empty schedule, so
 * a model that invents one for it scores zero here and the invented value is
 * named in `invented`.
 *
 * The denominator is every golden show, which folds one MISSING show into this
 * metric as a missing schedule; `artists` already reports what was dropped, so
 * the two together say which happened. `invented` collects every extra schedule
 * the model produced, INCLUDING an all-absent one from a spurious extra show, so
 * a non-empty `invented` means "produced a schedule the golden does not have",
 * not always "made a time up" - read the key it names.
 */
export function scoreShowTimes(expected: BatchItem[], actual: BatchItem[]): ShowTimesScore {
  const expectedKeys = itemsOfType(expected, "show").map(scheduleKey);
  const remaining = new Map<string, number>();
  for (const key of expectedKeys) remaining.set(key, (remaining.get(key) ?? 0) + 1);

  const invented: string[] = [];
  let found = 0;
  for (const key of itemsOfType(actual, "show").map(scheduleKey)) {
    const left = remaining.get(key) ?? 0;
    if (left > 0) {
      remaining.set(key, left - 1);
      found++;
    } else {
      invented.push(key);
    }
  }

  const missed: string[] = [];
  for (const [key, count] of remaining) {
    for (let i = 0; i < count; i++) missed.push(key);
  }

  return {
    expected: expectedKeys.length,
    found,
    missed,
    invented,
    recall: expectedKeys.length === 0 ? 1 : found / expectedKeys.length,
  };
}

/**
 * Score a model's extraction against the golden batch.
 *
 * `overall` weights artist recall most heavily (it is the dominant correctness
 * signal for a lineup) and folds in venue recall, festival-field correctness,
 * and billing-tier agreement. Hallucinations apply a proportional penalty to the
 * artist component so a model that invents artists cannot score a perfect recall.
 */
export function scoreExtraction(expected: BatchItem[], actual: BatchItem[]): ExtractionScore {
  const artists = scoreEntitySet(itemsOfType(expected, "artist"), itemsOfType(actual, "artist"));
  const venues = scoreEntitySet(itemsOfType(expected, "venue"), itemsOfType(actual, "venue"));

  const expFestival = itemsOfType(expected, "festival")[0];
  const actFestival = itemsOfType(actual, "festival")[0];
  const festivalFields = scoreFestivalFields(expFestival, actFestival);
  const billingTierAgreement = scoreBillingTiers(expFestival, actFestival);

  // Artist component: recall minus a hallucination penalty proportional to
  // false positives relative to the expected count (capped so it can't go below 0).
  const hallucPenalty =
    artists.expected === 0 ? 0 : Math.min(artists.recall, artists.hallucinated.length / artists.expected);
  const artistComponent = Math.max(0, artists.recall - hallucPenalty);

  const venueComponent = venues.recall;
  const festivalComponent =
    festivalFields.length === 0
      ? 1
      : festivalFields.filter((f) => f.correct).length / festivalFields.length;
  const billingComponent = billingTierAgreement.rate;
  const showTimes = scoreShowTimes(expected, actual);

  // Weights: artists dominate; venue/festival/billing are secondary signals.
  //
  // Show-field agreement and show-time agreement are reported BESIDE `overall`
  // rather than folded into it: a fixture with no golden shows would otherwise
  // gain a vacuous perfect component and drift upward, and every fixture's score
  // would stop being comparable with the number it scored before. Pinned by the
  // "do not move overall" test in cli/test/eval-scoring.test.ts.
  const overall =
    0.55 * artistComponent +
    0.1 * venueComponent +
    0.2 * festivalComponent +
    0.15 * billingComponent;

  return {
    artists,
    venues,
    showTimes,
    festivalFields,
    billingTierAgreement,
    showFields: scoreShowFields(expected, actual),
    overall,
  };
}

/** Mismatch lines past this are summarised as a count. */
export const MAX_REPORTED_MISMATCHES = 10;

/**
 * A metric's mismatch lines, capped.
 *
 * A 102-artist lineup can disagree on every act, and both readers of these
 * lines are one-screen surfaces: the eval summary and a promptfoo table cell.
 * The count is what tells a reader the list was cut.
 */
export function listMismatches(a: FieldAgreement): string[] {
  if (a.mismatches.length <= MAX_REPORTED_MISMATCHES) return a.mismatches;
  const shown = a.mismatches.slice(0, MAX_REPORTED_MISMATCHES);
  return [...shown, `and ${a.mismatches.length - MAX_REPORTED_MISMATCHES} more`];
}

/** Human-readable one-screen summary of an ExtractionScore. */
export function formatScore(score: ExtractionScore): string {
  const lines: string[] = [];
  const a = score.artists;
  lines.push(
    `Artists: ${a.found}/${a.expected} found (recall ${(a.recall * 100).toFixed(1)}%), ` +
      `${a.missed.length} missed, ${a.hallucinated.length} hallucinated`,
  );
  if (a.missed.length) lines.push(`  missed: ${a.missed.join(", ")}`);
  if (a.hallucinated.length) lines.push(`  hallucinated: ${a.hallucinated.join(", ")}`);

  const v = score.venues;
  lines.push(`Venues: ${v.found}/${v.expected} found (recall ${(v.recall * 100).toFixed(1)}%)`);
  if (v.missed.length) lines.push(`  missed: ${v.missed.join(", ")}`);
  if (v.hallucinated.length) lines.push(`  hallucinated: ${v.hallucinated.join(", ")}`);

  const t = score.showTimes;
  if (t.expected > 0) {
    lines.push(
      `Show times: ${t.found}/${t.expected} schedules matched (${(t.recall * 100).toFixed(1)}%)`,
    );
    if (t.missed.length) lines.push(`  missed: ${t.missed.join(", ")}`);
    if (t.invented.length) lines.push(`  invented: ${t.invented.join(", ")}`);
  }

  lines.push("Festival fields:");
  for (const f of score.festivalFields) {
    const mark = f.correct ? "ok " : "MISS";
    lines.push(`  [${mark}] ${f.field}: expected ${JSON.stringify(f.expected)}, got ${JSON.stringify(f.actual)}`);
  }

  const pushAgreement = (label: string, a: FieldAgreement) => {
    lines.push(`${label}: ${a.matched}/${a.comparable} (${(a.rate * 100).toFixed(1)}%)`);
    for (const m of listMismatches(a)) lines.push(`  ${m}`);
  };

  pushAgreement("Billing-tier agreement", score.billingTierAgreement);

  const s = score.showFields;
  if (s.shows.expected > 0 || s.shows.hallucinated.length > 0) {
    lines.push(
      `Shows: ${s.shows.matched}/${s.shows.expected} matched, ` +
        `${s.shows.hallucinated.length} hallucinated`,
    );
    if (s.shows.missed.length) lines.push(`  missed: ${s.shows.missed.join(", ")}`);
    if (s.shows.hallucinated.length) {
      lines.push(`  hallucinated: ${s.shows.hallucinated.join(", ")}`);
    }
    pushAgreement("Show prices (absence included)", s.prices);
    pushAgreement("Bill roles (absence included)", s.billRoles);
  }

  lines.push(`Overall score: ${(score.overall * 100).toFixed(1)}%`);
  return lines.join("\n");
}

/**
 * Extract a JSON array from a model response that may be wrapped in markdown
 * fences or surrounded by prose. Returns the parsed array, or throws.
 */
export function parseModelBatch(output: string): BatchItem[] {
  let text = output.trim();
  // Strip ```json ... ``` or ``` ... ``` fences.
  const fenceMatch = text.match(/```(?:json)?\s*([\s\S]*?)```/);
  if (fenceMatch) text = fenceMatch[1].trim();
  // If there is leading/trailing prose, grab the outermost array.
  if (!text.startsWith("[")) {
    const start = text.indexOf("[");
    const end = text.lastIndexOf("]");
    if (start !== -1 && end !== -1 && end > start) {
      text = text.slice(start, end + 1);
    }
  }
  const parsed = JSON.parse(text);
  if (!Array.isArray(parsed)) {
    throw new Error("model output is not a JSON array");
  }
  return parsed as BatchItem[];
}
