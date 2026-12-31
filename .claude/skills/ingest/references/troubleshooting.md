# Ingest troubleshooting & gotchas

- **`event_date` is stored as a timestamp, not a bare date.** `YYYY-MM-DD` normalizes to **20:00 venue-local → UTC** (PSY-985/986). `2026-07-17` at a CA venue → `2026-07-18T03:00:00Z`. Expected — don't "correct" it.
  **Unless the batch states a `music_at`** (PSY-1947): a stated music time IS the show's start, so it anchors `event_date` in place of the 20:00 convention and the row reads `event_date == music_at`. Shows ingested before that change keep their 20:00 anchor; a re-ingest does not move them, and backfilling them to their stated music times is a separate pass that has not been built.
  The exception's exception: below **06:00 venue-local on a date-only listing** the source has not said which day the clock belongs to, so both times are refused and the 20:00 anchor stands.

- **"This show is left out, because no time zone is known for ..."** `ph` never reads a date or a clock in a guessed zone. It takes the venue's stored zone, else its US state code (not when its `country` is another one: `WA` is also Western Australia), else asks the API for the city's zone. Nothing found: `ph batch` and `ph submit show` leave the show out and exit 1, and `ph venue apply` writes no time. Fix the place, not the date: spell the city as on a map, and outside the US give the venue an empty `state` plus its `country`; a venue already stored has to be corrected on the site. A venue item of the same file is created even when its shows are left out. If the source prints the UTC offset, an `event_date` with it (`2026-06-01T20:00:00+01:00`) needs no zone. Check the zone on the dry run's `Anchored` line for every venue outside the US.

- **`422 SHOW_DUPLICATE` means the show already exists.** Backend enforces unique `(artist, venue, event_date)`. The error prints as "A show with this artist at this venue and time already exists". Re-run with `--verbose` to read the code and, when the refusing check knows it, the existing show's id: `errors[0].value.code` and `errors[0].value.existing_show_id`. Don't re-submit; update that show if it needs a change.
  Because `music_at` can move `event_date` off the 20:00 anchor, that uniqueness key is NOT stable across a change in the times a calendar publishes. The CLI's own day-window duplicate check is what actually guards a re-ingest: it resolves the venue-local day through the same reader and zone the writer uses, so it brackets the instant the writer is about to store even when `event_date` states its own zone.
- **A show with no artist is told by its title.** The API refuses a second one with the same title at the same venue on the same local date, and `ph` skips it as `DUPLICATE`, also when the stored show has that name as an artist. A similar title, or a name that is on both bills and text only on one of them, is only a warning in the dry run.
- **`Add an artist or a show title.`** The show has neither. A text-only name does not count as an artist: give the night's own name as `title`.
- **Sending `text_acts` to `PUT /shows/{id}` by hand** replaces every text-only name. Leave the field out when no name changes: the response gives a name that nobody placed its current place, and sending that back pins it there.
- **`422 SHOW_CREATE_FAILED` with an admin token is NOT a duplicate.** It covers a bill the service refuses (an unknown venue or artist id, an act listed twice) and database faults. The server log has the cause under the `request_id` in the message. A non-admin caller also gets it for a duplicate they may not be told about, such as another person's private show.
- **`state` holds at most 10 characters** on shows, venues and artists; social links hold at most 255. A longer value is a 422 that names the field, for example `body.venues[0].state: expected length <= 10`. The `ph` dry run refuses it first. Don't shorten a value to make it fit: `state` holds a short region code (`NSW`, `ON`) or is empty, and a country name goes in the venue's or artist's `country`. A show cannot create a venue with an empty `state`; add the venue as its own item, with its `country`.

- **Don't verify shows via artist search count.** Use date window or per-artist endpoint:
  ```bash
  curl -s "$URL/shows?from_date=2026-07-18T00:00:00Z&to_date=2026-07-18T23:59:59Z" -H "Authorization: Bearer $TOKEN"
  curl -s "$URL/artists/<id>/shows?time_filter=upcoming&limit=50" -H "Authorization: Bearer $TOKEN"
  ```

- **`search show "<query>"` matches city only** — unreliable for existence checks.

- **Venue/artist show lists:** `GET /venues/{id}/shows` and `GET /artists/{id}/shows` return `total`; `limit` caps at **200**. Over-cap → **HTTP 422**, not truncation. Check HTTP status; naive `curl | node` on 422 reads empty `shows`.

- **Festival-named tour stops are festivals, not venues.** Mosswood Meltdown / Desert Fox Festival → `festival` entity. Pre-party at a real venue → separate titled `show`.

- **Label `twitter` is host-validated** — only `twitter.com` / `x.com`. Bluesky (`bsky.app`) **422s** on `twitter`; omit it.

- **Verify artist links via `GET /artists/{id}` detail** — roster/list projections omit `social`/`bandcamp`.

- **SeeTickets calendars** (e.g. Walter Studios) — list page 1 is SSR; later pages come from `admin-ajax.php?action=get_seetickets_events` with the page-local `seetickets_ajax_obj.nonce`. Don't expect a useful `/wp-json/seetickets` events API. Re-read nonce each run (it rotates).


## Radio playlist linking

- **Orange ● on a playlist row** means `radio_plays.artist_id` is set — not merely that `/artists/{slug}` exists. Matching runs at import time; artists added later stay unlinked until rematch.
- **`batch --confirm`** runs chunked rematch via `ph radio rematch` after creates/updates (per artist name — avoids full-table gateway timeout). Artist/label/alias create also triggers async targeted rematch on the backend.
- **Exact normalized name + aliases** — punctuation variants need an alias (e.g. playlist `Worlds Worst` vs KG `World's Worst`):
  ```bash
  curl -s -X POST "$URL/admin/artists/{id}/aliases" \
    -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
    -d '{"alias":"Worlds Worst"}'
  ```
- **Collab strings** (`Astrid Sonne, Smerz`, `zzzahara, Winter`) — combined artist entity, alias, or the matcher, which splits such names itself. Skip DJ markers (`Music behind DJ: …`).
- **Chunked rematch** (ops / post-backfill) — paginates `/admin/radio/unmatched` and rematches per `artist_name` (stays under gateway timeout):
  ```bash
  cd cli && bun run src/entry.ts --env stage radio rematch
  bun run src/entry.ts --env stage radio rematch --show secret-canine-agents
  bun run src/entry.ts --env stage radio rematch --station 8 --dry-run
  ```
  Scoped single-name API still works: `POST /admin/radio/rematch` with `{"artist_name":"…"}`.
- **WFMU plays have no MusicBrainz artist IDs** — matching by that ID helps KEXP and others, not WFMU.
