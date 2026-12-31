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

`sources run` checks venue sources whose kind has an adapter. It never imports: its `--confirm` writes only refresh stamps and failure records, so it comes before the dry run of an import, not instead of it. It fetches the feed, runs the broken-feed checks (fetch, room, dates, upcoming, venue, count) and compares the feed's upcoming events with the event list the source's last stamp recorded. An event is **new** when its key is not in that list, **changed** when its key is there with different fields, and **gone** when a stored event dated today or later is no longer upcoming in the feed (removed, or marked off by the feed, as a late cancellation is). Any of the three makes the source changed; a stored event whose date has passed is ignored. With `--confirm`: **unchanged** is stamped with its `content_hash` and the new event list, **failed** has its failure recorded, **changed** is left unstamped, so it stays stale for an agent. Without `--confirm` it writes nothing. A source whose last stamp recorded no list (every source until its first stamp by `sources run`) is compared by its stored hash instead: changed unless the hash matches, or the feed and the venue have no upcoming events. A feed with no upcoming events fails when the venue has upcoming shows stored. A feed with more than 1000 upcoming events fails: a stored list holds at most 1000. Against a backend that does not store lists yet (its source read has no `last_events`), the run compares by hash and stamps the hash alone.

What each reader needs from a recipe (rooms, date formats, page sizes) and what a failed room check means is in [venue-readers.md](venue-readers.md).

Work from that run's report, not from a fresh `sources stale` list (which also holds sources the run did not check):

- `outcome` "changed": a venue to refresh; note its `entity_id` and `content_hash`. `compared_with` says what it was compared with ("event list" or "content hash"); with an event list, `event_changes` gives the `count` of new, changed and gone events and a `sample` of up to three of each (date and title, earliest first). The text report prints the same counts and samples on its `changes` lines.
- `outcome` "failed": a venue whose feed failed a check; it never carries a `content_hash`. With `--confirm` the run has already recorded the failure (`failure_recorded: true`), so do not also run `sources fail` for it. See step 1.
- `outcome` "error": our own API failed and nothing was recorded. Rerun that one source (`sources run venue <id> --json`); if it keeps erroring, report it rather than refreshing it.
- `no_adapter`: every registered source the script cannot read (labels, venue kinds with no adapter), stalest first, whatever N is. Take only the first N.

Changed sources stay at the top of the stale list until they are refreshed, and failed ones until they reach `--max-failures`, so the next `--stale N` run checks them again first: refresh the changed ones before running it again.

For each of those sources:

1. **Run matching workflow.** Read the stored recipe first (`sources show <venue|label> <id>`) and fetch the way it says instead of working it out again:
   - venue whose kind has an adapter → [Refresh with `ph venue refresh`](#refresh-with-ph-venue-refresh) below
   - any other venue → [venue-events.md](venue-events.md) to read its calendar, then [Refresh from a prepared list](#refresh-from-a-prepared-list) to compare it. A Cloudflare challenge page (`Just a moment...`) is a stop: no retry, no browser. If the venue's page names a fallback feed, import from it and stamp as in step 2; else do not stamp, and record the failure (unless the run already did). Any other 403 or 406 gets the one retry that venue-events.md allows, then the same: no stamp, record it, report it.
   - label → [label-roster.md](label-roster.md)
   Dry-run + QA scans, OK, `--confirm` (idempotent). For a failed venue, deal with the failed check first. If the recipe is the cause, fix it (`sources recipe`), rerun `sources run venue <id> --json` until it reports changed or unchanged with a `content_hash`, and only then import. If a recipe cannot fix it (the feed is down or truncated, or the venue check names another venue), leave it: the failure is recorded, the source drops out after `--max-failures` runs, and it does not block the next run. Report a venue check that names another venue to the owner. Never import while the venue check fails: the import would use a different venue, or create a second one.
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

For registered venues whose kind has an adapter, and for any other registered venue with [a prepared list](#refresh-from-a-prepared-list). It reads the calendar with the same reader and checks as `sources run`, compares it night by night with the stored shows, and writes files to review. It never writes to the site.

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
- `<id>.batch.json`: new shows. Each act has the stored artist's `id`, `"new": true` or `"text_only": true`, so `ph batch` does not match its name again.
- `<id>.changes.json`: for stored shows, acts to add (text-only names among them), a corrected start, empty times to fill, or the marks of a night (party, kind). Delete any entry you do not want; `venue apply` refuses a show that moved, was cancelled or changed its start since the file was made, and changes nothing on a second run.

**Questions.** An act whose name is close to a stored artist but not the same (Rocco and Rocko), a listing whose first act is not stored, an event that may not be a concert, a second show of one act that night, an act whose stored show on another date is gone from the feed, and a listing that may or may not be a stored show are left out of the files until you answer. Read the event page, then answer in the decisions file, by the key the report prints:

```json
{
  "34": {
    "listings": {
      "2027-01-15 tm-event:elevated": { "skip": "drag show" },
      "2027-02-12 tm-event:flirt-season": { "acts": ["Cuuhraig", "Juno June"], "title": "Flirt Season" },
      "2027-02-20 tm-event:jose-james": { "show": 18220 },
      "2027-02-26 tm-event:emo-night": { "acts": ["DJ Example"], "title": "Emo Night", "is_party_night": true, "night_kind": "dance party" },
      "2027-02-27 tm-event:karaoke": { "acts": [], "title": "Karaoke Hour", "is_party_night": true }
    },
    "artists": { "Space Kid": "new", "tearyeyes": 16078, "DJ Example": { "text_only": true, "act_kind": "DJ set" }, "MC Sample": "text_only" },
    "ignore_times": true
  }
}
```

`acts` replaces the feed's bill (for a stored show too), `title` gives a new show its own title (none is stored otherwise), `show` says which stored show a listing is, or `"new"` when it is none of them, and `ignore_times` is for a venue whose feed clock is not the start.

**A party night, or a name without an artist page:** [the rules](screenshot-batch.md#party-nights-and-text-only-names) say which is which. Answer a name with `"text_only"`, or with `{"text_only": true, "act_kind": "<the source's words>"}` when the source says what the act is. In a listing, give the night's name as `title`, only the performers in `acts` (`[]` when nobody is named), and `is_party_night` when it is a party: the refresh never sets that by itself. For a stored show, `is_party_night` and `night_kind` go in the changes file. A stored show without an artist is recognised by its title, so keep the decisions file when you gave a title the calendar does not use. A name the feed adds to such a show is a question, because an artist on its bill makes the night a concert.

**Only reported:** shows gone from the feed, moved or cancelled, stored twice, or with names that differ. Fix those by hand.

**Failures:** a failed check or lookup stops that venue, empties its two files and makes the command exit 1. The other venues go on. Run the failed ones again.

### Refresh from a prepared list

For a registered venue whose calendar no script reads: read the calendar as its recipe says, write its events to a file, and give the file with `--listings`. Nothing is fetched from the venue. The checks, the date window, `room_name`, the questions, the decisions file and the three output files are the same as above.

```bash
bun run src/entry.ts --env <env> venue refresh 34 131 --listings <file> --out <dir> [--decisions <file>]
```

```json
{
  "34": {
    "source_url": "https://hall.example/calendar",
    "read_at": "2026-12-30T18:00:00Z",
    "events": [
      { "date": "2027-01-15", "title": "Moon Party Night", "acts": [{ "name": "Moon", "setType": "headliner" }, { "name": "Owls" }], "doorsAt": "7:00 PM", "musicAt": "8:00 PM", "price": 25, "ticketUrl": "https://tix.example/1" },
      { "date": "2027-01-16", "title": "An Evening of Song", "acts": [], "doorsAt": "6:30 PM" }
    ]
  }
}
```

- One file may hold one venue or several. Every venue named in the command must be in it; others in it are ignored.
- `source_url` must be on the host of the venue's registered address (`www.` aside). When the events come from an API on another host, give the calendar page's own address. Two venues on one site are not told apart by this check: make sure each list is under its own venue's id.
- `read_at` is when the calendar was read, with its zone. The report repeats it; compare a fresh list, since an old one proposes shows that have been cancelled since.
- `date` and `acts` are required: `date` is the venue's local day, or `null` when the page states none, and `acts` is `[]` when the page gives only a title. An event needs a title or an act. With `acts` empty, the title is read as the bill, as a scripted reader reads one: the text before a spaced dash or a colon, split at "with", "w/" and a slash, never at "and", "&" or a comma. The show is proposed without a question when the first act read this way is a stored artist's exact name and nothing else raises a doubt; its later acts may be proposed as new artists. So check the acts under "New shows" in the report against the title printed beside them. Do not split a title yourself; acts you do give are used as they are.
- Optional: `title`, `doorsAt`, `musicAt` (only a stated start), `price`, `doorPrice`, `ticketUrl`, `ageRequirement`, `room` (on every event when the recipe has a `room_name`: an event without it is left out as another room's), `feedExcluded` (why the page takes the event off, such as "cancelled") and `feedId`. Leave out what the page does not state: `null` and empty text are refused. Keep cancelled events in, with `feedExcluded`.
- List the whole calendar. A stored show the list lacks is reported as gone, and a list with under half as many upcoming events as the venue has stored fails.
- An unknown key or a value that does not read stops that venue, and the error names the event.

The report has no `--mark-refreshed` step, because no feed was hashed. When everything is settled, stamp a venue whose kind has no adapter with `sources refresh venue <id>`.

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

`--kind` is lower case (`a-z0-9_-`); use a [scripted reader](venue-readers.md)'s kind when one fits the feed, else name it for how the fetch works. `--config-file` is required: one JSON object, at most 16 KiB (`{}` when the kind needs no settings), numbers written plainly (`1000`, not `1e3`). A scripted reader needs exactly one GET in `fetch`, for example `{"fetch": [{"url": "https://example.com/events", "method": "GET"}], "room_name": "Main Room"}` (`room_name` only when the feed names several rooms). It may hold a key the venue's public page hands to every browser; never a private credential. Setting a recipe replaces the whole recipe and stamps it as checked. Re-registering a source keeps its recipe.

## Scheduled run

A LaunchAgent on the owner's Mac runs `sources run --stale <STALE_SOURCES> --confirm --json` against production every Monday and Thursday at 08:00 local time, from `cli/` at the freshly fetched origin/main, so the CLI is always current. `STALE_SOURCES` in the script is set above every registered venue source, so every adapter-backed one is checked on every run while the registry stays below it. A run that checks every one of its N logs a note to raise it; nothing warns as the registry nears it. Every run appends one entry to `docs/research/source-refresh/source-refresh-job.log`. A run that gets a report from the CLI also writes a summary, `docs/research/source-refresh/source-refresh-<UTC start>.md` (changed sources with their event changes and `content_hash`, failed ones with their reasons, any that met an API error, and the share unchanged), with the raw `--json` output beside it as `.json`. `outcome=checked` is a good run even when sources changed or failed. `outcome=skipped` means another run held the lock. `outcome=failed` means the job, the CLI or our API failed, with the reason in the entry. An entry's `report=` with counts is a complete report, even when the entry says failed; `report=` with `checked=-` is a refused run, and holds only the CLI's error; an entry with no `report=` may still have checked and recorded sources (a run stopped at its time limit, say), so read its reason. To pick a run up, read the last entries (`grep -E '^[0-9TZ:-]+ commit=[0-9a-f-]+ outcome=' docs/research/source-refresh/source-refresh-job.log | tail -n 3`), open the report the newest one names, and work its changed and failed lists as [The loop](#the-loop) describes, and its API-error list as The loop's `outcome` "error" bullet says. The failures are already recorded, so do not run `sources fail` for them. `scripts/source-refresh-job.sh`'s header is the reference: install, status, the log format, the outcomes and the limits.
