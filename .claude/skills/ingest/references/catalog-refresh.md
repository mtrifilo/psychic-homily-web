# Stale-first catalog refresh

Once sources are registered (PSY-1149), refresh the **stalest first** instead of by hand.

## Invoking

> `/ingest <env> — refresh the N stalest registered sources`

Agent runs: `ph sources run --stale N --confirm` to detect changes by script → matching ingest for each source the run reports as changed or failed, plus up to N it cannot read → stamp. Pause for OK at each dry-run. Only when the owner explicitly says to auto-confirm may `--confirm` follow without a pause, and only after the dry run and its QA scans were checked. Agents refreshing in parallel each use their own batch file name in `/tmp`.

## The loop

```bash
cd /Users/mtrifilo/dev/psychic-homily-web/cli
bun run src/entry.ts --env <env> sources run --stale 20 --max-failures 5 --confirm --json
```

`sources run` checks venue sources whose kind has an adapter. It never imports. It fetches the feed, runs the broken-feed checks (fetch, room, dates, upcoming, venue, count) and compares the feed's upcoming events with the event list the source's last stamp recorded. An event is **new** when its key is not in that list, **changed** when its key is there with different fields, and **gone** when a stored event dated today or later is no longer upcoming in the feed (removed, or marked off by the feed, as a late cancellation is). Any of the three makes the source changed; a stored event whose date has passed is ignored. With `--confirm`: **unchanged** is stamped with its `content_hash` and the new event list, **failed** has its failure recorded, **changed** is left unstamped, so it stays stale for an agent. Without `--confirm` it writes nothing. A source whose last stamp recorded no list (every source until its first stamp by `sources run`) is compared by its stored hash instead: changed unless the hash matches, or the feed and the venue have no upcoming events. A feed with no upcoming events fails when the venue has upcoming shows stored. A feed with more than 1000 upcoming events fails: a stored list holds at most 1000. Against a backend that does not store lists yet (its source read has no `last_events`), the run compares by hash and stamps the hash alone.

**Adapter context:** besides each page's body, the runner hands an adapter the URL that answered, the venue's zone and date window (today up to the API's 18-month bound) and the parsed recipe, so a reader can page by month or offset or read epoch dates; a recipe key a reader needs is parsed and checked in `parseRecipe`. A date-paged reader stops at the bound itself; the page cap (20) is exactly the longest month-by-month walk over the 18-month window, so a reader that walks one page past its bound can fail on a few days a year, and a next-link or offset reader's page size must keep a venue's feed under 20 pages.

**rhp-events** (the Rockhouse Partners / Etix WordPress plugin) is read from its list page's HTML: only the list layout, whose month headings give each day its year (a grid layout page fails), with each card's venue link title, else its venue text, as the room, so `room_name` must spell it as the site does, curly apostrophe included ("Cat’s Cradle"; case and spacing are ignored as for any room). Its rel=next pages repeat page 1 on the sites checked, so the run stops at the first page that repeats any event (or gives none) and keeps nothing from that page.

**Squarespace:** a `squarespace-events` recipe's URL is the events collection page (the run adds `?format=json`), and only its `upcoming[]` list is read, in one request, with each `startDate` turned into the venue's local day and time and `location.addressTitle` as the room. A title is the bill by the shared split rule, except a title that is a date (as The Smell titles every night) or a date before a subtitle: its acts are the excerpt's lines above a line that is only a clock ("8:00 pm"), leaving out text in italics; with no such line it has no acts and is still counted. Its title is the excerpt (for a date alone) or the whole title then the excerpt, as plain text up to 200 characters, so a bill edit within those characters shows as changed.

**`first-avenue-shows`:** reads first-avenue.com/shows/ one month a page, from the run date's month to the bound (the recipe's `start_date` is replaced), and fails a page whose "Viewing N shows in <Month> <YYYY>" heading names another month or another card count. One calendar serves every First Avenue room, so each venue's recipe sets `room_name` to the card label as printed (for example "7th St Entry", "The Fitzgerald Theater").

**`carbonhouse-events`** (the Carbonhouse / AXS venue CMS) reads `div.eventItem` and older-theme `div.entry` cards from either shape the CMS serves: a full events page (`/events`, `/events/all`, `/venues/<venue>`), or its load-more route `/events/events_ajax/<offset>?...`, whose body is a JSON string of card markup and the empty string past the end. A recipe may write `{offset}` as that path segment (the run starts it at 0); a literal offset is read as written. Each events_ajax page that gives cards asks for the next offset, this one plus the URL's `per_page` (the site's own step; a URL with no `per_page` fails), until an empty answer, a page shorter than `per_page` or a card on or after the bound, under the page cap of 20, so a venue's upcoming list must fit in 20 pages of its `per_page`, and `per_page` must be a value the server honours: a server that caps a page below it reads as a list that ends there. Neumos answered any offset that is not a multiple of `per_page` with the first page again, so an offset that is not a multiple of it fails. A full page with the CMS's "More Events" button goes on to events_ajax with the button's offset and filters; an older-theme button with no `data-increment` fails, so point such a recipe at events_ajax instead. Requests carry the fixed headers only: an events_ajax route that answers 403 "Referrer header is missing" fails the source. The day comes from the date block's aria-label, else its text: a range ("December 22 to December 24 2026") gives its first day only (a range with no year takes its year from its last day, so a run still on is this year's), a date with no year takes the one year from last year to the year after next its printed weekday fits (with no weekday, this year, or next year once the day has passed, as `ticketweb-list` does), and a stated weekday must match. The room is the card's `.location`, else its `.venue` line without the "@", so a page that lists several venues (Showbox's `/events/all`, Barboza's `/events`) needs `room_name`. Support acts come from the card's first h4 only (a leading "support from" or "supported by" taken off): an `h4.supporting` or `h4.animated` (the older theme, recorded holding only support lines) is always read, and any other h4, the newer theme's `h4.tagline` among them (it mixes tour names, blurbs and support lines), only when it opens with "with", "w/", a special guest label, "support from" or "supported by". Nothing is filtered by title: an arena's games and a "CLOSED FOR THE HOLIDAYS" card are events like any other, and a category filter is kept only where the recipe's URL already has one.

**Rooms:** when a feed files events under more than one room, set `fetch_config.room_name` to this venue's room, or to a list of rooms when several are all this venue (`"room_name": ["Mohawk Indoor", "Mohawk Outdoor"]`). Listed rooms are kept, hashed and listed; every other room is dropped and counted as `other_room`. Names match with case and spacing ignored, and a list naming one room twice is refused. With two or more rooms listed, the room check prints each listed room's count (events of any date), every dropped room with its count, and how many dropped events name no room. When a stored event that would read as gone turns up in a dropped room (a listed room the feed renamed or stopped naming), the room check fails and names that room and the count, single `room_name` included: fix `room_name` rather than treating those shows as gone, or, if those shows really are not this venue's (a room taken off `room_name` on purpose, a show moved to another venue on the feed), clear the stored list with a plain `ph sources refresh venue <id>`, then rerun and refresh the source as a changed one. A dropped room holding no stored event (another venue's room, a new room) and a listed room with no events pass, but the check cannot see a rename on a source with no stored event list, or on events with no feed id that also changed in any other way, so there a listed room with few or no events next to a dropped room you do not recognise, or next to events naming no room, still needs checking before its stored shows are treated as gone. With no `room_name`, a feed naming more than one room fails the room check and names the rooms. There is no key for marking a room as another venue's: it is simply not listed. A CLI older than the room-list change refuses a list and records a failure, so run `sources run` only from a current checkout once any recipe stores a list.

**Shared feeds:** in one run, sources whose recipes make the same first request share its requests: each request URL is sent once (every recipe fetch is a GET, so the URL is the request). A `tribe-events-rest` recipe's recorded `start_date` does not matter, since the run replaces it with the venue's local date; venues whose local dates differ (different time zones around midnight) therefore fetch separately, and on the same local date they share the request. Each source still applies its own room filter, hash, comparison and checks. A failed shared fetch fails every source that uses it, each with the same reason, so several venues failing together on one operator's calendar is one broken feed, not several.

**User-Agent:** every scripted request sends `User-Agent: calendar-check/1.0` with `Accept: application/json, */*;q=0.5`. To see a page the way the script does, fetch it with the same User-Agent (`curl -A "calendar-check/1.0" <url>`): TicketWeb list pages answer HTTP 403 to a bare `Mozilla/5.0`.

**TicketWeb lists:** a `ticketweb-list` recipe (the plugin's GET list of `div.tw-section` cards, paged by its Next link; a `ticketmaster-wordpress` source of that shape is scripted only once re-kinded to it) must set `fetch_config.date_format` to how its `.tw-event-date` reads: `month-day-year` ("Dec 23, 2026"), `month-comma-day-year` ("Mon Dec, 21 2026"), `month-day` ("Thu, December 31") or `numeric-month-day` ("12.20"), with a leading weekday allowed in the month-name formats and a trailing "@" in all. A format with no year takes the venue's current year, or next year when the month and day fall before today's, "TBA" counts as undated, and a date in any other shape fails the dates check. Where `.tw-attractions` marks each act with its own `<span>`, each span is one act, and a title that repeats those acts is split on its commas. A clock the page labels "Doors:" is a doors time, never the start.

Work from that run's report, not from a fresh `sources stale` list (which also holds sources the run did not check):

- `outcome` "changed": a venue to refresh; note its `entity_id` and `content_hash`. `compared_with` says what it was compared with ("event list" or "content hash"); with an event list, `event_changes` gives the `count` of new, changed and gone events and a `sample` of up to three of each (date and title, earliest first). The text report prints the same counts and samples on its `changes` lines.
- `outcome` "failed": a venue whose feed failed a check; it never carries a `content_hash`. With `--confirm` the run has already recorded the failure (`failure_recorded: true`), so do not also run `sources fail` for it. See step 1.
- `outcome` "error": our own API failed and nothing was recorded. Rerun that one source (`sources run venue <id> --json`); if it keeps erroring, report it rather than refreshing it.
- `no_adapter`: every registered source the script cannot read (labels, venue kinds with no adapter), stalest first, whatever N is. Take only the first N.

Changed sources stay at the top of the stale list until they are refreshed, and failed ones until they reach `--max-failures`, so the next `--stale N` run checks them again first: refresh the changed ones before running it again.

For each of those sources:

1. **Run matching workflow.** Read the stored recipe first (`sources show <venue|label> <id>`) and fetch the way it says instead of working it out again:
   - venue whose kind has an adapter → [Refresh with `ph venue refresh`](#refresh-with-ph-venue-refresh) below
   - any other venue → [venue-events.md](venue-events.md). A Cloudflare challenge page (`Just a moment...`) is a stop: no browser. If the venue row names a fallback feed, import from it and stamp as in step 2; else do not stamp, and record the failure (unless the run already did).
   - label → [label-roster.md](label-roster.md)
   Dry-run + QA scans, OK, `--confirm` (idempotent). For a failed venue, deal with the failed check first. If the recipe is the cause, fix it (`sources recipe`), rerun `sources run venue <id> --json` until it reports changed or unchanged with a `content_hash`, and only then import. If a recipe cannot fix it (the feed is down or truncated, or the venue check names another venue), leave it: the failure is recorded, the source drops out after `--max-failures` runs, and it does not block the next run. Report a venue check that names another venue to the owner. Never import while the venue check fails: the import would match a different venue by name.
2. **Stamp refresh**, only once the import in step 1 succeeded:
   ```bash
   # a venue whose kind has an adapter: stamps the refresh only if the checks pass and the upcoming
   # events still hash to <content_hash>; exits 1 and prints why otherwise
   bun run src/entry.ts --env <env> sources run venue <id> --mark-refreshed <content_hash>
   # any other source:
   bun run src/entry.ts --env <env> sources refresh <venue|label> <id>
   # on failure (raises FAILS, stores the reason; a later refresh clears both):
   bun run src/entry.ts --env <env> sources fail <venue|label> <id> --reason "<why>"
   ```
   `--mark-refreshed` stamps the event list together with the hash. When it refuses because the hash moved, either the feed changed or the venue's day moved on (an event passed) since the hash was taken. The report's `event_changes` names only a sample, so re-read the feed with the stored recipe ([venue-events.md](venue-events.md)), compare it with what you imported, import anything new, then rerun `sources run venue <id> --json` and mark with the `content_hash` it reports. When it refuses on a failed check, handle it as in step 1. `sources refresh` keeps the old hash and clears the stored event list, so the next scripted run compares by that old hash and reads the venue as changed again.

## Refresh with `ph venue refresh`

For registered venues whose kind has an adapter. It reads the calendar with the same reader and checks as `sources run`, compares it night by night with the stored shows, and writes files to review. It never writes to the site.

```bash
# 1. Read and compare. Rerun after each edit of the decisions file.
bun run src/entry.ts --env <env> venue refresh 34 131 --out <dir> [--decisions <file>]
# 2. New shows, then changes to stored shows: dry run, OK, then the same with --confirm.
bun run src/entry.ts --env <env> batch <dir>/34.batch.json
bun run src/entry.ts --env <env> venue apply <dir>/34.changes.json
# 3. When the whole report is settled:
bun run src/entry.ts --env <env> sources run venue 34 --mark-refreshed <content_hash from the report>
```

Per venue, `<dir>` gets:

- `<id>.report.md`: every group, and the questions.
- `<id>.batch.json`: new shows. Each act has the stored artist's `id`, or `"new": true`, so `ph batch` does not match its name again.
- `<id>.changes.json`: for stored shows, acts to add, a corrected start, or empty times to fill. Delete any entry you do not want; `venue apply` refuses a show that moved, was cancelled or changed its start since the file was made, and changes nothing on a second run.

**Questions.** An act whose name is close to a stored artist but not the same (Rocco and Rocko), a listing whose first act is not stored, an event that may not be a concert, a second show of one act that night, an act whose stored show on another date is gone from the feed, and a listing that may or may not be a stored show are left out of the files until you answer. Read the event page, then answer in the decisions file, by the key the report prints:

```json
{
  "34": {
    "listings": {
      "2027-01-15 tm-event:elevated": { "skip": "drag show" },
      "2027-02-12 tm-event:flirt-season": { "acts": ["Cuuhraig", "Juno June"], "title": "Flirt Season" },
      "2027-02-20 tm-event:jose-james": { "show": 18220 }
    },
    "artists": { "Space Kid": "new", "tearyeyes": 16078 },
    "ignore_times": true
  }
}
```

`acts` replaces the feed's bill (for a stored show too), `title` gives a new show its own title (none is stored otherwise), `show` says which stored show a listing is, or `"new"` when it is none of them, and `ignore_times` is for a venue whose feed clock is not the start.

**Only reported:** shows gone from the feed, moved or cancelled, stored twice, or with names that differ. Fix those by hand.

**Failures:** a failed check or lookup stops that venue, empties its two files and makes the command exit 1. The other venues go on. Run the failed ones again.

## Seeding the registry

```bash
bun run src/entry.ts --env <env> search venue "Empty Bottle"
bun run src/entry.ts --env <env> sources register venue <id> "https://www.emptybottle.com/"
bun run src/entry.ts --env <env> sources register label <id> "https://www.sacredbonesrecords.com/pages/artists"
```

Seed from venue registry ([venue-events.md](venue-events.md)) and label registry ([label-roster.md](label-roster.md)). Register is idempotent (upsert).

**Multi-room orgs:** one calendar URL → register **one row per venue entity** that gets shows; stamp each after refresh.

Stage seed (2026-06-21): First Avenue/94, Empty Bottle/14, Thalia Hall/107, Club Congress/109, Schubas/110, Lincoln Hall/111, Sleeping Village/112, Metro Baltimore/113, Zebulon/43, Sacred Bones label/1.

## Fetch recipes

When the real fetch differs from the public URL, store it on the row so the next refresh starts from it:

```bash
cfg=$(mktemp -t ph-recipe.XXXXXX)   # one file per run: parallel agents must not share it
# write the recipe JSON to "$cfg", then:
bun run src/entry.ts --env <env> sources recipe venue <id> --kind <kind> --config-file "$cfg"
bun run src/entry.ts --env <env> sources show venue <id>   # check fetch_config before relying on it
```

`--kind` is lower case (`a-z0-9_-`); no list of known kinds is kept yet, so name it for how the fetch works. `--config-file` is required: one JSON object, at most 16 KiB (`{}` when the kind needs no settings), numbers written plainly (`1000`, not `1e3`). It may hold a key the venue's public page hands to every browser; never a private credential. Setting a recipe replaces the whole recipe and stamps it as checked. Re-registering a source keeps its recipe.

## Scheduled run

A LaunchAgent on the owner's Mac runs `sources run --stale <STALE_SOURCES> --confirm --json` against production every Monday and Thursday at 08:00 local time, from `cli/` at the freshly fetched origin/main, so the CLI is always current. `STALE_SOURCES` in the script is set above every registered venue source, so every adapter-backed one is checked on every run while the registry stays below it. A run that checks every one of its N logs a note to raise it; nothing warns as the registry nears it. Every run appends one entry to `docs/research/source-refresh/source-refresh-job.log`. A run that gets a report from the CLI also writes a summary, `docs/research/source-refresh/source-refresh-<UTC start>.md` (changed sources with their event changes and `content_hash`, failed ones with their reasons, any that met an API error, and the share unchanged), with the raw `--json` output beside it as `.json`. `outcome=checked` is a good run even when sources changed or failed. `outcome=skipped` means another run held the lock. `outcome=failed` means the job, the CLI or our API failed, with the reason in the entry. An entry's `report=` with counts is a complete report, even when the entry says failed; `report=` with `checked=-` is a refused run, and holds only the CLI's error; an entry with no `report=` may still have checked and recorded sources (a run stopped at its time limit, say), so read its reason. To pick a run up, read the last entries (`grep -E '^[0-9TZ:-]+ commit=[0-9a-f-]+ outcome=' docs/research/source-refresh/source-refresh-job.log | tail -n 3`), open the report the newest one names, and work its changed and failed lists as [The loop](#the-loop) describes, and its API-error list as The loop's `outcome` "error" bullet says. The failures are already recorded, so do not run `sources fail` for them. `scripts/source-refresh-job.sh`'s header is the reference: install, status, the log format, the outcomes and the limits.
