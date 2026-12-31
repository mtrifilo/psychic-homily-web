# PH CLI — Knowledge Graph Ingest Tool

CLI for rapidly adding entities (artists, venues, shows, releases, labels, festivals) to the Psychic Homily knowledge graph. Designed for use from Claude Code sessions — Claude extracts structured data from screenshots and text, the CLI validates, detects duplicates, and submits to the API.

## Quick Start

```bash
# 1. Install dependencies
bun install

# 2. Generate an API token (local dev — requires backend + PostgreSQL running)
cd ../backend && go run ./cmd/gen-api-token --make-admin

# 3. Configure the CLI
bun run src/entry.ts init --url http://localhost:8080 --token phk_xxx --name local

# 4. Verify
bun run src/entry.ts status
```

## Usage

### Search for existing entities

```bash
bun run src/entry.ts search artist "Nina Hagen"
bun run src/entry.ts search venue "Crescent"
bun run src/entry.ts search release "Satori"
bun run src/entry.ts search label "Numero"
bun run src/entry.ts search festival "M3F"
```

### Submit entities (single or batch)

Every submit command defaults to **dry-run** — it shows what would happen without making changes. Add `--confirm` to execute.

```bash
# Dry-run (preview only)
bun run src/entry.ts submit artist '[{"name": "Nina Hagen", "city": "Berlin", "tags": ["punk", {"name": "German", "category": "locale"}]}]'

# Execute
bun run src/entry.ts submit artist --confirm '[{"name": "Nina Hagen", "city": "Berlin"}]'

# Pipe from stdin
echo '[{"name": "Artist"}]' | bun run src/entry.ts submit artist --confirm
```

### Batch import (mixed entity types)

```bash
# Dry-run
bun run src/entry.ts batch /tmp/data.json

# Execute
bun run src/entry.ts batch --confirm /tmp/data.json
```

Batch files are JSON arrays with an `entity_type` field on each item. The CLI processes them in dependency order: labels → artists → releases → venues → festivals → shows.

### Show a ticket link

A show page links its ticket seller only when the site is paid for the click or
the show is free. An admin can approve one show's exact link as an exception.
The approval ends if the show's link changes. Needs an admin token.

```bash
# Dry-run: prints the link you would be approving
bun run src/entry.ts show ticket-link 123 on

# Approve it, or withdraw the approval
bun run src/entry.ts show ticket-link 123 on --confirm
bun run src/entry.ts show ticket-link 123 off --confirm
```

### Festival artist management

```bash
# Link artists to an existing festival
bun run src/entry.ts festival link-artists viva-phx-2026 '[{"name": "Pavement", "billing_tier": "headliner"}, {"name": "Devo"}]'

# Link from file
bun run src/entry.ts festival link-artists viva-phx-2026 --file /tmp/artists.json --confirm

# Replace all artists (clear existing, then link new)
bun run src/entry.ts festival link-artists viva-phx-2026 --replace --confirm '[...]'

# Remove a single artist
bun run src/entry.ts festival unlink-artist viva-phx-2026 "Wrong Artist" --confirm

# Remove only one of the days the artist is listed on
bun run src/entry.ts festival unlink-artist viva-phx-2026 "Two Day Act" --day 2026-04-12 --confirm

# A text-only act is removed by its exact name. When a linked artist in the
# lineup has the same name, the artist is removed and the text-only act stays:
# run the command again to remove it too
bun run src/entry.ts festival unlink-artist viva-phx-2026 "Jane Doe" --confirm
```

`--replace` keeps the cancelled mark of an act that the new lineup lists for the same day; a mark with no known day goes to every day the act is listed on, unless the input marks some of those days itself (the preview then prints the mark it replaces). When a marked act has no such entry, nothing changes and the run is an error: list the act, or remove its mark first with `festival uncancel`. `unlink-artist` removes the act's mark with it, and prints the source.

### Festival cancellations

An act, a day and a whole edition are marked apart. Every mark needs `--source`, the full `http` or `https` URL of the page that says so. Never infer a cancellation, for example from an act missing from a later poster.

```bash
# An act: every day it is listed on, or one with --day. The name is the one the
# lineup shows, or the artist ID; a near match is refused
bun run src/entry.ts festival cancel viva-phx-2026 --act "Devo" --source https://example.com/news --confirm

# A whole day, whether or not any act is dated to it
bun run src/entry.ts festival cancel viva-phx-2026 --day 2026-04-12 --source https://example.com/news --confirm

# The whole edition
bun run src/entry.ts festival cancel viva-phx-2026 --source https://example.com/news --confirm

# Remove a mark. An edition needs the status it goes back to
bun run src/entry.ts festival uncancel viva-phx-2026 --act "Devo" --confirm
bun run src/entry.ts festival uncancel viva-phx-2026 --day 2026-04-12 --confirm
bun run src/entry.ts festival uncancel viva-phx-2026 --status confirmed --confirm
```

`cancel` on something already marked replaces its source.

### Venue calendar refresh

```bash
# Compare registered venues' calendars with their stored shows; writes files to review, never to the site
bun run src/entry.ts venue refresh 34 131 --out /tmp/refresh

# The same for a venue whose calendar no script reads, from a file with its events
bun run src/entry.ts venue refresh 34 --listings /tmp/listings/34.json --out /tmp/refresh

# Add acts and text-only names, correct or fill times and mark party nights from a reviewed file (dry run without --confirm)
bun run src/entry.ts venue apply /tmp/refresh/34.changes.json --confirm
```

The whole flow, with the decisions and listings files, is in `.claude/skills/ingest/references/catalog-refresh.md`.

### Verbose debugging

```bash
# Show full HTTP request/response for debugging
bun run src/entry.ts --verbose batch /tmp/data.json
bun run src/entry.ts -v submit artist '[...]'
```

Verbose mode logs method, URL, headers (auth token masked), request body, response status, and full response body. Useful for diagnosing Huma 422 validation errors.

### Retries

A read (GET) that times out, loses its connection, or gets HTTP 429, 502, 503 or 504 is sent again up to 3 times. The waits double from about 1 second, or follow the server's `Retry-After`, and add up to at most 90 seconds per request; a `Retry-After` that does not fit ends the retries at once. Each retry is logged in verbose mode. The `/health` check in `ph init` and `ph status` is the exception: it is sent once. Writes are never sent twice, because a write whose answer was lost may still have been applied.

### Exit codes

Each item of `ph submit` and `ph batch` stands alone. An invalid or failed item is reported, and the others are still previewed or, with `--confirm`, written. The run exits 1 when any item was invalid or failed, in a dry run too, and 0 otherwise. An item that already exists is not a failure. One failure shows only with `--confirm`: a release none of whose artists is found. The dry run prints them as unresolved, because an artist in the same batch file may still be created. So exit 1 means "fix or drop the reported items and run those again", not "nothing happened".

An existing show whose missing times cannot be filled, a venue whose empty address cannot be filled, and a festival act or venue the API refuses to link are failures too. These print a warning and leave the exit code alone: a tag or label link that could not be applied, and a named artist, label or venue that was not found, and a label or catalog number left off a stored release.

In `ph batch`, a release or festival that names an artist whose own item was invalid or could not be created is an error, because it would be written without that artist. The same goes for another spelling of that name, unless another item in the file has that exact name. A show still goes on: the API creates its acts by name.

`ph status` exits 1 unless the API answers and accepts the token.

### Failed lookups

When a lookup still fails after its retries, the item that needed it is an error that names the lookup, in a dry run too. Nothing is written for that item, the other items go on, and the run exits 1; run the failed items again. In `ph batch`, a later release, festival, show or artist that names a label, artist or venue whose lookup failed is an error as well, so run those again too. A search that answers with no matches still plans a create.

`festival link-artists` (with or without `--replace`) and `show add-artist` change nothing when any lookup fails.

A failed tag search is not an error: the tag is applied by name, and the API resolves it.

### Environment targeting

```bash
# Default environment is set during init
bun run src/entry.ts --env local submit artist '[...]'
bun run src/entry.ts --env production submit artist '[...]'

# Change default
bun run src/entry.ts config set default_environment local
```

Environments and their tokens are stored in `~/.psychic-homily/config.json` (`PH_CONFIG_PATH` names another directory). `ph` writes the file readable by its owner only, and warns on stderr when an existing one is open to other users. A config file that exists but cannot be read or parsed stops every command that needs it with exit 1, and is never overwritten: fix it, or move it away and run `ph init` again.

### ISR revalidation (optional but recommended)

The CLI writes straight to the Go API, so it bypasses the frontend proxy that
normally refreshes Next.js ISR pages after a mutation. An ingested change is
then invisible for up to the page's revalidate window (1h for entity pages),
and redeploying does not shorten that — only the timer or an on-demand
revalidate busts the cache.

Set two environment variables and the CLI POSTs the run's touched entities to
the frontend's `/api/internal/revalidate` endpoint once, when the run finishes:

| Variable | Meaning |
| --- | --- |
| `PH_FRONTEND_URL` | Base URL of the Next.js app (`https://psychichomily.com`). Must be https unless it points at localhost |
| `PH_INTERNAL_API_SECRET` | Must equal the `INTERNAL_API_SECRET` set on THAT deployment (>=32 chars). Falls back to `INTERNAL_API_SECRET` when unset |

```bash
export PH_FRONTEND_URL=http://localhost:3000
export PH_INTERNAL_API_SECRET="$INTERNAL_API_SECRET"
bun run src/entry.ts submit show '[...]' --confirm
# → Revalidated 11 ISR paths for 3 entities.
```

Leave them unset (the local-dev default) and the CLI logs a one-line skip
instead. Failures are logged and never fail an ingest run — the data is already
saved either way. Batches over 100 entities are chunked into separate requests.

Not covered yet: mutations whose response carries no slug (label roster links,
festival lineup links and cancelled days, entity tagging) queue nothing, so those pages keep their
previous staleness behaviour.

## Entity Schemas

A dry run refuses these for artists, venues and shows, as the API would: text over the field's limit, a social link that is not a full URL, a `price` or `door_price` that is not a number from 0 to 10000, more than 50 acts or 10 venues on a show, and an `event_date` that is not a date. Whether a social link is on the right site is left to the API.

`state` holds a short region code of at most 10 characters (`AZ`, `NSW`, `ON`), or `""` for a place outside the US that has none. A country name goes in `country`. `ph` never shortens or maps a value. A venue with an empty `state` needs its `country`. A show cannot create such a venue, because its inline venue has no `country` and the API refuses an empty `state` there: add a venue item, before the show or in the same batch file.

### Artist
```json
{"name": "Required", "city": "Optional", "state": "Optional", "instagram": "https://instagram.com/handle", "bandcamp": "url", "spotify": "url", "website": "url", "tags": ["genre", {"name": "Locale", "category": "locale"}]}
```

### Venue
```json
{"name": "Required", "city": "Required", "state": "Required", "country": "Required when state is empty", "address": "Optional", "website": "url"}
```

### Show
```json
{"event_date": "2026-04-15", "city": "Required", "state": "Required", "title": "Optional", "price": 25.00, "doors_at": "7:30PM", "music_at": "8:30PM", "ticket_url": "https://dice.fm/...", "artists": [{"name": "Artist", "is_headliner": true}], "venues": [{"name": "Venue", "city": "City", "state": "ST"}]}
```
- `event_date` accepts `YYYY-MM-DD`, anchored at 20:00 in the venue's timezone unless `music_at` states a time, which anchors it instead
- The venue's timezone is its stored one, else the one of its US state code (only when its country is the US or not stated), else the one the API looks up for its city. For a venue item of the same file, the lookup comes before the state code, since the venue is stored first. An answer for a namesake in another country (`Perth`, `Scotland` without a country finds the Australian one) counts as none. When none is found the show is left out as an error, its venue is not created by it, and the other items go on. The dry run prints the timezone and where it comes from, or that the show is left out. An `event_date` that states its own offset needs no timezone
- `doors_at` / `music_at` are the venue-LOCAL wall clock the source printed (`"7:30PM"`, `"19:00"`), not instants. They are stored only when the source states a readable music time, only when a timezone is known for the venue, and never as a pair whose music time precedes its doors. The dry run names every stated time it is not storing
- Artists and venues are resolved by name search — existing entities use their ID, new ones are created automatically. A venue must also be in the same place: see [Venue matching](#venue-matching)
- A show needs an artist or a `title`; `artists` may be `[]` when it has a title
- `artists[].text_only`: `true` for a performer without an artist page (a DJ, a host or a tribute band with no released music). The name is sent as text, in its place on the bill: no artist is looked up for it to link, created or linked. It takes no `id`, `new`, `set_type` or `is_headliner`. The dry run lists it as `TEXT ONLY`, and warns when an artist page has that name
- `artists[].act_kind`: what the source calls a `text_only` act, in its own words. Omit it when the source states none
- `is_party_night`: `true` for a night known by its name, not by who performs. Always stated, never worked out. It does not count while an artist is on the bill, and the dry run says so
- `night_kind`: the kind of night in the source's own words (`"dance party"`)

```json
{"event_date": "2026-04-17", "city": "Phoenix", "state": "AZ", "title": "Emo Night", "is_party_night": true, "night_kind": "dance party", "artists": [{"name": "DJ Example", "text_only": true, "act_kind": "DJ set"}], "venues": [{"name": "Valley Bar", "city": "Phoenix", "state": "AZ"}]}
```
- **Settled acts**: an artist entry may carry `id` (the stored artist, whose name must match) or `"new": true` (no similar name is this act). Either one turns off the closest-name match for that act.

### Release
```json
{"title": "Required", "release_type": "lp", "release_year": 2025, "artists": [{"name": "Artist"}], "external_links": [{"platform": "bandcamp", "url": "https://..."}], "tags": ["genre"]}
{"title": "With a label", "artists": ["Artist"], "labels": [{"name": "Label Name", "source_url": "https://label.example/releases/album"}], "catalog_number": "LN001"}
```
- `release_type`: `lp`, `ep`, `single`, `compilation`, `live`, `remix`, `demo`
- `labels`: each entry is a name, or `{"name": "Sub Pop", "source_url": "https://..."}`. `source_url` is the address of the page that names the label for this very release: the label's catalogue page or the release's own page, not a roster or a home page. It must be a full `http` or `https` URL, or the release is an error. The CLI does not request the page.
- A release we already have gets a label only when its `source_url` is given. Without one, the label and the `catalog_number` are left off, the dry run and the result say so, and the rest of the item goes ahead: it is not an error. A label the stored release has already needs no address, and is then left as it is. A new release takes labels with or without an address, but give it there too: a second run finds the release stored.
- `catalog_number`: the release's number at its label. It is written only when the release has exactly one label. On a stored release the label needs its `source_url` for this too. When the release is linked to the label already, its number, an empty one too, changes only with `"overwrite_catalog_number": true` as well.
- A release credited only to a placeholder ("Various Artists", "V/A", "Unknown") is created with no artist. Give its `labels` and `release_year`: without an artist, they are what tells it from another release with the same title, and the CLI refuses to create a possible duplicate. A label the catalog does not have yet does not count. A credit that also names real artists keeps those.

### Label
```json
{"name": "Required", "city": "Optional", "state": "Optional", "country": "Optional", "website": "url"}
```
A label is an established record label; a self-release has no label. Two kinds of name are not accepted as labels:

- a distributor placeholder (five or more digits, then "Records", such as `3245973 Records DK`);
- the name of an artist: one on the same release or artist entry, or, for a label entry, one we already have or that the same file names.

A release or artist that names one is imported without the label and without its `catalog_number`, and the run says so. A label entry with such a name is refused and counts as an error, and nothing in the run is linked to it. When a real label shares its name with an artist, pass `--allow-label "<name>"` to `ph submit` or `ph batch`, once per label. A placeholder is never allowed.

### Festival
```json
{"name": "Required", "series_slug": "required-slug", "edition_year": 2026, "start_date": "2026-06-01", "end_date": "2026-06-03", "city": "Optional", "state": "Optional", "lineup_order": "source", "artists": [{"name": "Artist", "billing_tier": "headliner"}, {"name": "Second Act"}], "venues": [{"name": "Venue"}, {"name": "Venue Across Town", "city": "Its city", "state": "ST"}]}
```
- `venues`: linked only when stored, by the rule in [Venue matching](#venue-matching). State the festival's `city` and `state`, or the venue's own.

A festival is taken for a stored one only when `series_slug` and `edition_year` are both the same, or when both dates are the same and one name is whole inside the other ("Riot Fest", "Riot Fest Chicago 2026"). Anything else is a new edition, however close the name. `ph search festival` prints the stored series slug and year. The preview says which edition was matched, why, and what the input says differently.
- `billing_tier`: `headliner`, `not_stated`, `dj`, `host`. Omit it (the API stores `not_stated`) unless the source states the level: `headliner` only for the official poster's top line, the separate top line on the festival's own lineup page, or the festival or press saying "headlined by" / "headlining"; `dj` / `host` only when the source names the act as one. Never read a level off type size.
- `lineup_order`: `source` when `artists` is listed in the poster's or the festival lineup page's order (each act without an explicit `position` then takes its index in the array), `set_time` when the source publishes set times but no billing order and `artists` is listed day by day, earliest to latest within each day (a set after midnight, before 06:00, keeps the day the schedule lists it under and goes last in it; positions as for `source`), `unknown` (the default) when no order is known, in which case list the artists A to Z. It applies only when the CLI creates the festival; on an existing festival with a stored `source` or `set_time` order, a new act without a `position` goes after the current last act, except that in a `set_time` lineup an act with a `set_time` goes among the acts of its `day_date` by that time and the later acts move down.

- `artists[].text_only`: `true` for a non-music person on the lineup (a comedian, a speaker), and for a superjam, a talk or a film. The name is listed as text: no artist is looked up, created or linked. Do not also submit them as an `artist`. A text-only act does not replace a linked artist of the same name, so both would be listed: remove the linked one first with `festival unlink-artist`.
- `artists[].act_kind`: what the source calls a `text_only` act, in its own words (for example `"Comedy"`). Omit it when the source states none.
- `artists[].day_date`: the day the act played (`YYYY-MM-DD`). List an act once per day it played, each with its own `day_date`; omit it when the day is not known. A day outside the festival's dates (a pre-party) is allowed: `submit festival`, `batch` and `festival link-artists` warn about it, compared with the stored dates when the festival exists, and the exit code stays the same. The API refuses a second entry for the same day. It also refuses a dated entry when the act is already listed with no day, and the CLI reports that as an error: set the day on the existing entry in the admin lineup editor, or remove it with `festival unlink-artist`, then link the days. An act marked cancelled loses its mark with the removed entry: give the new entries its `cancelled_source_url`.
- `status`: `announced` (the default), `confirmed`, `cancelled` or `completed`. It applies when the CLI creates the festival; on an existing one only `cancelled` does.
- `cancelled_source_url`: the page that says the edition was cancelled. Required with `"status": "cancelled"`, refused with any other status.
- `cancelled_days`: `[{"day_date": "2026-06-02", "source_url": "https://..."}]`, the days cancelled as a whole. When every day was cancelled, cancel the edition instead.
- `artists[].cancelled_source_url`: the page that says this act was cancelled. The act stays in the lineup, marked. Do not mark the acts of a cancelled day or edition one by one.

Every source is a full `http` or `https` URL. On an existing festival, marks it does not have are added; a stored mark keeps its source, and leaving a mark out never removes one. Use `festival cancel` and `festival uncancel` to change or remove a mark. The run is an error, with nothing written for the festival, when a marked act's name does not match its artist exactly, or when no artist has that name (a dry run only notes the second, because the same batch may create the artist). When the closest artist is someone else, create the act's artist first with `submit artist --force`.

A festival with marks is also refused when it matches a stored one only by name and dates. The error prints the stored `series_slug` and `edition_year`: use them if it is the same festival. If not, create this one in the admin form.

## Tags

Tags can be included on any entity (artist, release, label, festival, venue). They're specified as an array of strings or objects:

```json
"tags": ["punk", "noise rock", {"name": "Japanese", "category": "locale"}]
```

- String tags default to `category: "genre"`
- Object tags specify a category: `genre`, `locale`, `mood`, `era`, `style`, `instrument`, `other`
- The CLI auto-detects existing tags (case-insensitive, with alias resolution)
- Fuzzy duplicates are flagged in dry-run (e.g., "post punk" matches "post-punk")
- New tags are created automatically on `--confirm`
- Tags are applied even when an entity is skipped (already exists)

## Duplicate Detection

The CLI searches for existing entities before creating. For each entity it classifies the action:

- **CREATE** — no match found, will create new entity
- **UPDATE** — match found, proposed data has new fields to add (never overwrites existing values)
- **SKIP** — match found, no new information to add

### Release matching

A release that names an artist matches a stored one only when the title is the same or similar and the stored release credits one of its artists. Case, accents, punctuation and a leading "The" in the artist name make no difference.

- The same title by other artists is another release. The item is a CREATE, the preview names the other release, and nothing is written to it.
- When it is not certain that the artist is the same, the release is refused. That is so when the name matched a stored artist only in part, when one side is a joint name ("A & B") and the other a member, when two stored artists share the name, and when each side names an artist the other lacks. This holds for the very same title; for a similar one the item is a CREATE, and the preview names the stored release.
- Of several stored releases with the title and the artist, the one with the most artists in common, then the same year, then the same type is the match. When that leaves more than one, the release is refused. A single one is a match also when its year or type differs, and the preview then asks whether it is the same release.
- A release is also refused as a possible duplicate when it, or the release it may duplicate, has no artist, and neither label nor year tells the two apart.

A refusal gives the reason on its line. It counts as a skip in the dry run and as an error with `--confirm`, and nothing is written for the item.

The search finds stored titles that contain the item's title as it is spelled. A stored title that is shorter, or differs in an accent, is not found, and the item is a CREATE.

A SKIP still adds the item's tags to the matched release, and the labels and catalog number that [have a source](#release), and links the release's artists to those labels. The preview ends with the labels that stored releases would get, each with its source and the labels the release has now, and then with what is left off and why. The CLI does not read the page at the address, so check them.

### Show deduplication

Before creating a show, the CLI checks if one already exists with the same date + venue + at least one overlapping artist. Duplicates show as `EXISTING (ID: N)` in preview and are skipped during creation. This prevents double-imports when ingesting the same flyer twice.

When one of the two shows has no artist, they are the same show if the title of the one is the title, or an artist, of the other. Case and punctuation do not matter. A similar title is only a warning, and so is a name that is on both bills and text only on one of them.

### Venue matching

Shows, festivals and venue entries find a stored venue by one rule: the same city and region, and the same name. A leading "The", punctuation, accents, common abbreviations ("St" and "Street") and the venue's own city at the end of the name make no difference, so "Tulips Fort Worth" in Fort Worth is the stored "Tulips".

- A venue in another city is never a match, whatever its name, and a venue entry never updates one.
- The catalogue holds one venue per name and city name, whatever the state. A show or venue entry whose name is stored in a same-named city elsewhere (Portland, ME and Portland, OR) is an error. With another spelling of the name ("The Crystal Ballroom"), a show is still an error, because an older API would file it in the other city, and a venue entry creates the venue.
- Two venue entries in one file that are the same room are an error too.
- A similar name is not a match either, because rooms of one building have similar names. The dry run prints it as `Possible twin`. If it is the same room, use the stored name and city in the file.
- A festival's venue is looked for in the festival's `city` and `state`. Give a venue its own `city` and `state` when it is elsewhere. Without any city it is not linked.

The API applies the same rule when a show or a venue is created, so a venue the search missed is still found. `ph venue twins` (admin only, `--json` for the raw pairs) lists the stored venues that may be one room: the same name spelled differently, an equal address, a similar name, or the same name or address in another city of the state. It changes nothing.

### Fuzzy matching rules

These apply to artists, releases and labels.

- Short names (≤3 chars) require exact case-insensitive match
- Short names (4 chars) require word-boundary alignment
- Substring traps are detected (e.g., "DRAM" won't match "DREAM")
- Match confidence is shown in dry-run output for artist resolution

## Agent Usage Guide

### Using the `/ingest` skill

The `/ingest` skill automates the full screenshot-to-knowledge-graph flow. When a user pastes a screenshot (WFMU playlist, show flyer, tour poster, festival lineup), invoke `/ingest` to guide the extraction.

### Common mistakes to avoid

1. **Don't forget `--confirm`** — without it, nothing is submitted. Always dry-run first, then confirm.

2. **Don't skip the dry-run** — show the user the preview before confirming. They need to verify entity names, tag assignments, and duplicate detection results.

3. **Don't guess artist/venue IDs** — let the CLI resolve them by name. Use `name` fields, not `id` fields, unless you've verified the ID via `ph search`.

4. **Don't normalize artist names** — use the exact spelling from the source material. The duplicate detection handles case-insensitive matching.

5. **Event dates are just YYYY-MM-DD** — the CLI normalizes to ISO 8601 automatically. Add a UTC offset only when the source prints one.

6. **Use batch for multi-entity imports** — don't run 20 separate `ph submit` commands. Write a batch JSON file and use `ph batch`. The dependency ordering (labels → artists → releases → venues → festivals → shows) is handled automatically.

7. **Tags are optional but valuable** — add genre and locale tags when you can confidently identify them from the source material. Don't guess genres you're unsure about.

8. **Check for existing entities first** — before a large import, use `ph search` to check if key entities already exist. This helps you anticipate which items will be creates vs updates vs skips.

9. **The CLI needs the backend running** — for local dev, the Go backend must be running on port 8080. Use `ph status` to verify connectivity before starting an import.

10. **Config defaults to production** — make sure `default_environment` is set correctly. Use `ph config show` to check, and `ph config set default_environment local` to change.

### Batch JSON tips for agents

- Put all entities in a single flat array with `entity_type` on each item
- Labels and artists before releases (releases reference artists by name)
- Venues before shows (shows reference venues by name)
- The CLI deduplicates — if the same artist appears in multiple releases, list them once in the artists section
- For WFMU playlists: skip DJ interludes, compilation album entries without distinct artists, and radio commercials
- For release types: use `compilation` for various-artist compilations, `lp` for standard albums, `live` for live recordings/bootlegs

## Development

```bash
bun install          # Install dependencies
bun test             # Run tests
bunx tsc --noEmit    # Type check
bun run src/entry.ts --help  # CLI help
```

## Extraction evals (`/ingest` regression net)

The `ph` *submission* path (validate → dedup → resolve → POST) is covered by the
`bun test` suite. The `/ingest` skill also has an *extraction* step — a vision
model reads a flyer / festival lineup / playlist screenshot and produces batch
JSON — which the test suite cannot exercise. The `eval/` harness covers it.

```bash
export ANTHROPIC_API_KEY="sk-ant-..."   # your key; never commit it
cd cli
bun run eval         # promptfoo eval against the golden fixtures
bun run eval:view    # browse results in the promptfoo UI
```

- **Source of truth:** `eval/extraction-prompt.md` (the extraction prompt, shared
  with `.claude/skills/ingest/references/screenshot-batch.md`) + `eval/batch-schema.json` (output schema).
- **Scoring:** per-entity accuracy — artists found/missed/hallucinated, venue
  correctness, festival fields, billing-tier agreement, show recall, show price
  and bill-role agreement (both compared INCLUDING absence), overall (in
  `eval/scoring.ts`, unit-tested in `test/eval-scoring.test.ts`).
- **Harness:** Promptfoo (its `anthropic:messages:` provider supports base64 image
  inputs). Not wired into CI — run it manually when extraction rules, the prompt,
  or the model change.
- **No accuracy gate:** the eval reports scores; it does not fail a build on low
  accuracy. Threshold-setting is a deliberate later decision.
- **Add a fixture:** see `eval/fixtures/README.md`.

## Architecture

```
cli/
├── src/
│   ├── entry.ts              # Bun shebang entry point
│   ├── cli.ts                # Commander.js command wiring
│   ├── commands/
│   │   ├── init.ts           # ph init (configure environment)
│   │   ├── config.ts         # ph config show/set
│   │   ├── search.ts         # ph search <type> <query>
│   │   ├── status.ts         # ph status (connection check)
│   │   ├── batch.ts          # ph batch <file.json>
│   │   ├── submit-artist.ts  # ph submit artist
│   │   ├── submit-venue.ts   # ph submit venue
│   │   ├── submit-show.ts    # ph submit show
│   │   ├── submit-release.ts # ph submit release
│   │   ├── submit-label.ts   # ph submit label
│   │   ├── submit-festival.ts # ph submit festival
│   │   ├── festival.ts       # ph festival link-artists / unlink-artist
│   │   └── festival-cancel.ts # ph festival cancel / uncancel
│   └── lib/
│       ├── api.ts            # API client (fetch + auth)
│       ├── config.ts         # Config file management
│       ├── types.ts          # Shared TypeScript types
│       ├── display.ts        # Terminal output (tables, diffs, colors)
│       ├── ansi.ts           # ANSI color helpers (NO_COLOR aware)
│       ├── duplicates.ts     # Duplicate detection engine
│       ├── schemas.ts        # Entity validation
│       ├── sourceUrl.ts      # Check of a source page's address
│       └── tags.ts           # Tag resolution (search, create, apply)
└── test/                     # 280 tests across 16 files
```
