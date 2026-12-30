import { Command, Option } from "commander";
import { version } from "../package.json";
import { readConfig, resolveEnvironment, suggestEnvironment } from "./lib/config";
import { APIError } from "./lib/api";
import * as display from "./lib/display";
import { runInit } from "./commands/init";
import { runConfigShow, runConfigSet } from "./commands/config";
import { runSearch } from "./commands/search";
import { runSubmitArtist } from "./commands/submit-artist";
import { runSubmitVenue } from "./commands/submit-venue";
import { runSubmitShow } from "./commands/submit-show";
import { submitReleases } from "./commands/submit-release";
import { runSubmitLabel } from "./commands/submit-label";
import { runSubmitFestival } from "./commands/submit-festival";
import { runBatch } from "./commands/batch";
import { runBandcampCheck, type CheckOptions } from "./commands/bandcamp";
import { SHOW_EVENT_DATE_BOUND_MONTHS } from "./lib/dateBound";
import { runStatus } from "./commands/status";
import { runFestivalCancel, runFestivalUncancel } from "./commands/festival-cancel";
import { runFestivalLinkArtists, runFestivalUnlinkArtist } from "./commands/festival";
import {
  runShowAddArtist,
  runShowRemoveArtist,
  runShowTicketLink,
} from "./commands/show";
import {
  runSourcesStale,
  runSourcesRegister,
  runSourcesRefresh,
  runSourcesShow,
  runSourcesRecipe,
  runSourcesFail,
  MAX_FAILURE_REASON_LENGTH,
  MAX_FETCH_CONFIG_BYTES,
} from "./commands/sources";
import { runSourcesRun, type RunOptions } from "./commands/sources-run";
import { runVenueRefresh } from "./commands/venue-refresh";
import { runVenueTwins } from "./commands/venue-twins";
import { runVenueApply } from "./commands/venue-apply";
import {
  runRadioArtistCandidates,
  runRadioLabelCandidates,
  runRadioRematch,
  runRadioTrackCandidates,
} from "./commands/radio";
import { LabelRules } from "./lib/labels";
import { flushRevalidation } from "./lib/revalidate";
import { SET_TYPE_VOCABULARY_CSV } from "./lib/setType";

const program = new Command();

program
  .name("ph")
  .description("CLI for rapid knowledge graph data entry into Psychic Homily")
  .version(version, "-V, --version")
  .option("--env <environment>", "Target environment (default: from config)")
  .option("-v, --verbose", "Log full HTTP request/response details to stderr")
  .addHelpText(
    "after",
    `
Exit codes (ph submit, ph batch):
  Each item stands alone: an invalid or failed item is reported and the others
  are still previewed or written. The exit code is 1 when any item was invalid
  or failed, in a dry run too, and 0 otherwise. An item that already exists is
  not a failure. ph status exits 1 unless the API answers and accepts the token.`,
  )
  .showHelpAfterError();

// ─── ph init ───────────────────────────────────────────────────────────────────

program
  .command("init")
  .description("Configure an API environment (URL + token)")
  .requiredOption("--url <url>", "API base URL")
  .requiredOption("--token <token>", "API token (phk_...)")
  .option("--name <name>", "Environment name", "production")
  .option("--set-default", "Set this environment as the default")
  .action(async function (this: Command) {
    await runInit(this.opts());
  });

// ─── ph config ─────────────────────────────────────────────────────────────────

const configCmd = program
  .command("config")
  .description("View or edit CLI configuration");

configCmd
  .command("show")
  .description("Display current configuration")
  .action(async () => {
    await runConfigShow();
  });

configCmd
  .command("set <key> <value>")
  .description("Set a configuration value (e.g., default_environment)")
  .action(async (key: string, value: string) => {
    await runConfigSet(key, value);
  });

// ─── ph search ─────────────────────────────────────────────────────────────────

program
  .command("search <entity-type> <query>")
  .description(
    "Search for existing entities (artist, venue, release, label, festival, show)",
  )
  .action(async (entityType: string, query: string) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runSearch(entityType, query, env);
  });

// ─── ph submit ────────────────────────────────────────────────────────────────

const ALLOW_LABEL_HELP =
  "Accept this label although an artist has the same name (repeatable; exact name). A distributor placeholder is never accepted";
const collect = (value: string, prev: string[] | undefined) => [...(prev ?? []), value];

const SUBMIT_TYPES = ["artist", "venue", "show", "release", "label", "festival"];

program
  .command("submit <entity-type> [json]")
  .description("Submit entities for creation/update (artist, venue, show, release, label, festival)")
  .option("--confirm", "Actually submit (default is dry-run)")
  .option("--force", "Skip duplicate checking and always create (artist only)")
  .option("--overwrite-catalog", "Overwrite existing release↔label catalog numbers (release only; default is write-once)")
  .option("--allow-far-future", `Send the override for shows dated more than ${SHOW_EVENT_DATE_BOUND_MONTHS} months ahead that carry "allow_far_future_date": true (show only; admin)`)
  .option("--allow-label <name>", `${ALLOW_LABEL_HELP} (artist, release and label only)`, collect)
  .action(async (entityType: string, json: string | undefined, opts: { confirm?: boolean; force?: boolean; overwriteCatalog?: boolean; allowFarFuture?: boolean; allowLabel?: string[] }) => {
    if (!SUBMIT_TYPES.includes(entityType)) {
      display.error(
        `Invalid entity type "${entityType}". Must be one of: ${SUBMIT_TYPES.join(", ")}`,
      );
      process.exit(1);
    }

    const env = await resolveEnvOrExit(program.opts().env);

    switch (entityType) {
      case "artist":
        await runSubmitArtist(json, env, {
          confirm: opts.confirm,
          force: opts.force,
          labelRules: new LabelRules(opts.allowLabel),
        });
        break;
      case "venue":
        await runSubmitVenue(json, opts, env);
        break;
      case "show":
        await runSubmitShow(json, env, !!opts.confirm, { allowFarFuture: !!opts.allowFarFuture });
        break;
      case "release": {
        const { errors } = await submitReleases(
          json ?? "", env, !!opts.confirm, !!opts.overwriteCatalog, new LabelRules(opts.allowLabel),
        );
        // `process.exitCode`, not `process.exit()`: revalidation still has to be flushed.
        if (errors > 0) process.exitCode = 1;
        break;
      }
      case "label":
        await runSubmitLabel(json, opts, env);
        break;
      case "festival":
        await runSubmitFestival(json, env, !!opts.confirm);
        break;
      default:
        display.warn(
          `"ph submit ${entityType}" is not yet implemented.`,
        );
        process.exit(1);
    }
  });

// ─── ph batch ────────────────────────────────────────────────────────────────

program
  .command("batch <file>")
  .description("Submit a mixed-entity JSON file for batch creation/update")
  .option("--confirm", "Actually submit (default is dry-run)")
  .option("--allow-far-future", `Send the override for shows dated more than ${SHOW_EVENT_DATE_BOUND_MONTHS} months ahead that carry "allow_far_future_date": true (admin)`)
  .option("--allow-label <name>", ALLOW_LABEL_HELP, collect)
  .action(async (file: string, opts: { confirm?: boolean; allowFarFuture?: boolean; allowLabel?: string[] }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runBatch(file, env, !!opts.confirm, { allowFarFuture: !!opts.allowFarFuture }, opts.allowLabel);
  });

// ─── ph bandcamp ─────────────────────────────────────────────────────────────

program
  .command("bandcamp")
  .description("Work with Bandcamp pages the release pass has saved")
  .command("check <pages-file>")
  .description("Check each saved page is the same band as our artist; hold the rest. Reads only, and never requests Bandcamp")
  .option("--out <file>", "Write the pages that pass to this file, in the shape they were saved in")
  .option("--allow <artist-ids>", "Comma-separated: pass these artists even when the check holds them (after the owner's yes)")
  .option("--json", "Print the full result per page as JSON on stdout")
  .action(async (pagesFile: string, opts: CheckOptions) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runBandcampCheck(pagesFile, env, opts);
  });

// ─── ph sources ──────────────────────────────────────────────────────────────

const sourcesCmd = program
  .command("sources")
  .description("Manage the source-config registry (stale-first roster/calendar refresh)");

sourcesCmd
  .command("stale")
  .description("List registered sources, stalest first (never-refreshed first)")
  .option("--limit <n>", "Max rows to return")
  .option("--max-failures <n>", "Exclude sources at or over this consecutive-failure count")
  .action(async (opts: { limit?: string; maxFailures?: string }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runSourcesStale(env, { limit: opts.limit, maxFailures: opts.maxFailures });
  });

sourcesCmd
  .command("register <entity-type> <entity-id> [source-url]")
  .description("Register or update a source (venue|label) for refresh tracking")
  .action(async (entityType: string, entityId: string, sourceUrl: string | undefined) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runSourcesRegister(entityType, entityId, sourceUrl, env);
  });

sourcesCmd
  .command("refresh <entity-type> <entity-id>")
  .description("Stamp a successful refresh (sets last_refreshed_at, resets failures)")
  .option("--content-hash <hash>", "Optional content hash for change detection")
  .action(async (entityType: string, entityId: string, opts: { contentHash?: string }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runSourcesRefresh(entityType, entityId, env, { contentHash: opts.contentHash });
  });

sourcesCmd
  .command("show <entity-type> <entity-id>")
  .description("Show one source with its fetch recipe and failure state")
  .option("--json", "Print the raw row as JSON")
  .action(async (entityType: string, entityId: string, opts: { json?: boolean }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runSourcesShow(entityType, entityId, env, { json: !!opts.json });
  });

sourcesCmd
  .command("recipe <entity-type> <entity-id>")
  .description("Set how a source is really fetched (replaces its whole recipe and stamps it as checked)")
  .requiredOption("--kind <kind>", "Fetch kind: lower case, using a-z, 0-9, _ and -")
  .requiredOption(
    "--config-file <path>",
    `JSON file with one object of settings for the kind, at most ${MAX_FETCH_CONFIG_BYTES / 1024} KiB ({} for none). ` +
      "It may hold a key the venue's public page hands to every browser; it must never hold a private credential",
  )
  .action(async (entityType: string, entityId: string, opts: { kind: string; configFile: string }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runSourcesRecipe(entityType, entityId, env, { kind: opts.kind, configFile: opts.configFile });
  });

sourcesCmd
  .command("fail <entity-type> <entity-id>")
  .description("Record a failed refresh (raises the failure count, stores the reason)")
  .option(
    "--reason <text>",
    `Why the refresh failed, at most ${MAX_FAILURE_REASON_LENGTH} characters; without one, an older reason is cleared`,
  )
  .action(async (entityType: string, entityId: string, opts: { reason?: string }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runSourcesFail(entityType, entityId, env, { reason: opts.reason });
  });

sourcesCmd
  .command("run [entity-type] [entity-id]")
  .description(
    "Check venue sources against their stored recipe by script: fetch, check, hash, and compare with the stored hash. " +
      "Never imports: a changed source is left stale for an agent's refresh. Writes nothing without --confirm or " +
      "--mark-refreshed. Sources whose kind has no adapter are skipped",
  )
  .option("--stale <n>", "Run the N stalest venue sources whose kind has an adapter (instead of one source)")
  .option("--max-failures <n>", "With --stale, pass over sources at or over this consecutive-failure count")
  .option("--confirm", "Stamp an unchanged source's refresh with its content hash, or record a failure; a changed source is not stamped")
  .option(
    "--mark-refreshed <content-hash>",
    "After an agent has refreshed this one source against <content-hash> (content_hash in the run report): stamp the refresh " +
      "if the feed passes the checks and still hashes to it",
  )
  .option("--json", "Print the per-source report as JSON on stdout")
  .addOption(
    new Option("--allow-loopback-feeds", "Permit an http or loopback feed URL for one named source, for a feed served on this machine").hideHelp(),
  )
  .action(
    async (
      entityType: string | undefined,
      entityId: string | undefined,
      opts: Omit<RunOptions, "entityType" | "entityId">,
    ) => {
      const env = await resolveEnvOrExit(program.opts().env);
      await runSourcesRun(env, { entityType, entityId, ...opts });
    },
  );

// ─── ph festival ─────────────────────────────────────────────────────────────

const festivalCmd = program
  .command("festival")
  .description("Manage festival lineups and cancellations");

festivalCmd
  .command("link-artists <festival> [json]")
  .description("Link artists to an existing festival by slug or ID")
  .option("--file <path>", "Read artist JSON from file")
  .option("--replace", "Remove existing artist links first")
  .option("--confirm", "Execute changes (default is dry-run)")
  .action(async (festival: string, json: string | undefined, opts: { file?: string; replace?: boolean; confirm?: boolean }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runFestivalLinkArtists(festival, json, env, opts);
  });

festivalCmd
  .command("unlink-artist <festival> <artist>")
  .description("Remove an artist from a festival's lineup: every day they played, or one with --day")
  .option("--day <date>", "Remove only the entry for this day (YYYY-MM-DD)")
  .option("--confirm", "Execute changes (default is dry-run)")
  .action(async (festival: string, artist: string, opts: { day?: string; confirm?: boolean }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runFestivalUnlinkArtist(festival, artist, env, !!opts.confirm, opts.day);
  });

festivalCmd
  .command("cancel <festival>")
  .description("Mark an act (--act), a day (--day) or the whole edition as cancelled")
  .requiredOption("--source <url>", "The page that says so (http or https)")
  .option("--act <name>", "The act, by its name in the lineup or its artist ID: every day it is listed on, or one with --day")
  .option("--day <date>", "The day (YYYY-MM-DD)")
  .option("--confirm", "Execute changes (default is dry-run)")
  .action(async (festival: string, opts: { source: string; act?: string; day?: string; confirm?: boolean }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runFestivalCancel(festival, opts.source, { act: opts.act, day: opts.day }, env, !!opts.confirm);
  });

festivalCmd
  .command("uncancel <festival>")
  .description("Remove the cancelled mark of an act (--act), a day (--day) or the whole edition (--status)")
  .option("--act <name>", "The act, by its name in the lineup or its artist ID: every day it is listed on, or one with --day")
  .option("--day <date>", "The day (YYYY-MM-DD)")
  .option("--status <status>", "The edition's new status: announced, confirmed or completed")
  .option("--confirm", "Execute changes (default is dry-run)")
  .action(async (festival: string, opts: { act?: string; day?: string; status?: string; confirm?: boolean }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runFestivalUncancel(festival, { act: opts.act, day: opts.day, status: opts.status }, env, !!opts.confirm);
  });

// ─── ph show ─────────────────────────────────────────────────────────────────

const showCmd = program
  .command("show")
  .description("Manage show artist links");

showCmd
  .command("add-artist <show-id> [json]")
  .description("Add artists to an existing show by ID")
  .option("--file <path>", "Read artist JSON from file")
  .option(
    "--role <role>",
    `Bill role for added acts that state no set_type of their own (${SET_TYPE_VOCABULARY_CSV})`,
  )
  .option("--confirm", "Execute changes (default is dry-run)")
  .action(async (showId: string, json: string | undefined, opts: { file?: string; confirm?: boolean; role?: string }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runShowAddArtist(showId, json, env, opts);
  });

showCmd
  .command("remove-artist <show-id> <artist>")
  .description("Remove an artist from a show")
  .option("--confirm", "Execute changes (default is dry-run)")
  .action(async (showId: string, artist: string, opts: { confirm?: boolean }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runShowRemoveArtist(showId, artist, env, !!opts.confirm);
  });

showCmd
  .command("ticket-link <show-id> <on|off>")
  .description("Approve a show's exact ticket link for its page, or withdraw the approval (admin only)")
  .option("--confirm", "Execute changes (default is dry-run)")
  .action(async (showId: string, state: string, opts: { confirm?: boolean }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runShowTicketLink(showId, state, env, !!opts.confirm);
  });

// ─── ph venue ────────────────────────────────────────────────────────────────

const venueCmd = program
  .command("venue")
  .description("Bring a registered venue's stored shows up to date with its calendar, and list possible twins");

venueCmd
  .command("refresh <venue-id...>")
  .description(
    "Compare venues' calendars with their stored shows and write files to review: a batch file of new shows, " +
      "a changes file for stored shows, and a report. Writes nothing to the site",
  )
  .requiredOption("--out <dir>", "Folder for the files; a venue's older files there are replaced")
  .option("--decisions <file>", "JSON file with your answers to the questions in an earlier report")
  .option("--listings <file>", "JSON file with the venues' events, by venue id, to compare in place of their calendars; nothing is fetched from the venues")
  .action(async (venueIds: string[], opts: { out: string; decisions?: string; listings?: string }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runVenueRefresh(venueIds, env, opts);
  });

venueCmd
  .command("apply <changes-file>")
  .description("Add acts and correct or fill times on stored shows, from a reviewed changes file")
  .option("--confirm", "Execute changes (default is dry-run)")
  .action(async (file: string, opts: { confirm?: boolean }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runVenueApply(file, env, !!opts.confirm);
  });

venueCmd
  .command("twins")
  .description("List pairs of stored venues that may be one room (admin only). Changes nothing")
  .option("--json", "Print the pairs as JSON")
  .action(async (opts: { json?: boolean }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runVenueTwins(env, opts);
  });

// ─── ph radio ────────────────────────────────────────────────────────────────

const radioCmd = program
  .command("radio")
  .description("Radio playlist operations (admin)");

radioCmd
  .command("rematch")
  .description(
    "Rematch unmatched radio plays to the KG in per-name chunks (avoids full-table timeout)",
  )
  .option("--station <id>", "Limit to unmatched groups on one station ID")
  .option("--show <slug>", "Limit to unmatched artist names on one radio show")
  .option(
    "--artist-name <name>",
    "Rematch one artist_name only (repeatable)",
    (value: string, prev: string[] | undefined) => [...(prev ?? []), value],
  )
  .option("--limit <n>", "Cap how many distinct artist names to process")
  .option("--dry-run", "List names that would be rematched without POSTing")
  .action(async (opts: {
    station?: string;
    show?: string;
    artistName?: string[];
    limit?: string;
    dryRun?: boolean;
  }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runRadioRematch(env, {
      stationId: opts.station,
      showSlug: opts.show,
      artistName: opts.artistName,
      limit: opts.limit,
      dryRun: opts.dryRun,
    });
  });

const radioCandidatesCmd = radioCmd
  .command("candidates")
  .description("Enrichment candidate reports (read-only; nothing is created)");

radioCandidatesCmd
  .command("artists")
  .description(
    "Unmatched artist names that clear the multi-station and play floors, ranked with evidence and a lane (auto|human)",
  )
  .option("--lane <lane>", "auto, human or all")
  .option("--sort <sort>", "score, plays or stations")
  .option("--limit <n>", "Candidates to print")
  .option("--json", "Print the raw listing as JSON")
  .action(async (opts: { lane?: string; sort?: string; limit?: string; json?: boolean }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runRadioArtistCandidates(env, opts);
  });

radioCandidatesCmd
  .command("labels")
  .description(
    "Unlinked label names on at least two station rows and gaining play, ranked with evidence and a lane (auto|human)",
  )
  .option("--lane <lane>", "auto, human or all (plays carry no MusicBrainz label id today, so the auto lane is empty)")
  .option("--sort <sort>", "score, plays, stations or velocity")
  .option("--limit <n>", "Candidates to print")
  .option("--json", "Print the raw listing as JSON")
  .action(async (opts: { lane?: string; sort?: string; limit?: string; json?: boolean }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runRadioLabelCandidates(env, opts);
  });

radioCandidatesCmd
  .command("tracks")
  .description(
    "Tracks that clear the multi-station and play floors, in one view, ranked with evidence and a lane (auto|human). unlinked: a counted play is linked to a catalog artist and no play of the track, at any time, is linked to a release credited to that play's artist. unmatched: no counted play is linked to an artist and an artist key is an artist candidate.",
  )
  .requiredOption("--view <view>", "unlinked or unmatched")
  .option("--lane <lane>", "auto, human or all")
  .option("--sort <sort>", "score, plays or stations")
  .option("--limit <n>", "Candidates to print")
  .option("--json", "Print the raw listing as JSON")
  .action(async (opts: { view?: string; lane?: string; sort?: string; limit?: string; json?: boolean }) => {
    const env = await resolveEnvOrExit(program.opts().env);
    await runRadioTrackCandidates(env, opts);
  });

// ─── ph status ───────────────────────────────────────────────────────────────

program
  .command("status")
  .description("Show CLI configuration, API connectivity, and auth status")
  .action(async () => {
    await runStatus(program.opts().env, program.opts().verbose);
  });

// ─── Helpers ───────────────────────────────────────────────────────────────────

async function resolveEnvOrExit(
  envOverride?: string,
): Promise<{ url: string; token: string; verbose?: boolean }> {
  const config = await readConfig();
  const resolved = resolveEnvironment(config, envOverride);

  if (!resolved) {
    const envName = envOverride || config.default_environment || "(not set)";
    const configured = Object.keys(config.environments);
    if (configured.length === 0) {
      display.error(
        `Environment "${envName}" not found. Run "ph init" to configure one.`,
      );
    } else {
      const suggestion = suggestEnvironment(envName, configured);
      const hint = suggestion ? ` Did you mean "${suggestion}"?` : "";
      display.error(
        `Environment "${envName}" not found.${hint} Configured: ${configured.join(", ")}.`,
      );
    }
    process.exit(1);
  }

  const verbose = program.opts().verbose ?? false;
  return { ...resolved.env, verbose };
}

// ─── Run ───────────────────────────────────────────────────────────────────────

let exitCode = 0;

try {
  await program.parseAsync();
} catch (err) {
  if (err instanceof APIError) {
    display.error(`API error (${err.status}): ${err.message}`);
    if (err.requestId) {
      display.kv("Request ID", err.requestId);
    }
  } else {
    const message =
      err instanceof Error ? err.message : "Unexpected error.";
    display.error(message);
  }
  exitCode = 1;
}

// Push ISR revalidation for whatever this run touched (PSY-1691), including
// after a partial failure — entities written before the error are already live
// and their pages are already stale. Never throws.
//
// This is why the submit/link commands signal failure with `process.exitCode`
// instead of `process.exit()`: an immediate exit would kill the process before
// the flush. The `process.exit()` calls left in commands/ either run before
// the first mutation or belong to commands that record nothing (`ph sources`).
await flushRevalidation();

if (exitCode !== 0) {
  process.exit(exitCode);
}
