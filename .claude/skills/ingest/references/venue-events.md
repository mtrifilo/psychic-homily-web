# Venue events-page periodic ingest

Keep a venue's whole calendar current (re-run every few weeks).

**Design principle: call the known feed, do not work it out again.** The stored recipe (`ph sources show venue <id>`) and the venue's page in [the registry](#venue-registry) keep the per-venue *config* (feed URL, pagination, room→city map). Where a script reads the source's kind, `ph sources run` detects changes and an agent does the import ([catalog-refresh.md](catalog-refresh.md)). Re-runs are idempotent.

## Invoking

- **Add venue:** `/ingest <env> — add a new venue from its events page: <URL>. Extract all upcoming months, music only, dry-run + both QA scans, pause for OK, write, registry page, register source.`
- **Refresh:** `/ingest <env> — refresh <venue name>'s listings using its registry page.` If its registered kind has an adapter, use `ph venue refresh` ([catalog-refresh.md](catalog-refresh.md#refresh-with-ph-venue-refresh)) instead of the workflow below. If it has none, read the calendar by steps 1 to 4 below, then compare it with [a prepared list](catalog-refresh.md#refresh-from-a-prepared-list) instead of steps 5 to 7. Leave none of the excluded kinds of event out of that list: the refresh asks about them.

Always dry-run + two QA scans + explicit OK before `--confirm`. Only when the owner explicitly says to auto-confirm may `--confirm` follow without a pause, and only after the dry run and both QA scans were checked.

## Workflow

1. **Call the documented feed with curl.** Fetch what the stored recipe names, else what the venue's page names, and do not open the public calendar to rediscover it. With neither, grep the page and its JS for an upstream feed (Plot, WordPress REST, DICE, SeeTickets, Ticketmaster) or read the cards when the page is server-rendered. Use a browser only when the page answers normally but its calendar is drawn by JS and no feed is found, never after a refusal (step 2). Ticketmaster (Empty Bottle, Thalia Hall and Tack Room): only by hand, in a refresh the owner asked for; no script and no scheduled refresh calls it (owner, 2026-12-28).
2. **A Cloudflare challenge page is a stop.** It is the page titled `Just a moment...`, usually with HTTP 403. No retry. Do not open a browser, headed or headless, and do not click the checkbox. Use the fallback feed when the venue's page names one; otherwise do not import from an older saved copy and do not stamp the source: record it with `ph sources fail`. Go by the title: a page that has its events can still name `challenges.cloudflare.com` or load a `/cdn-cgi/challenge-platform/` script (Baby's All Right does both).

   **A site that refuses with any other 403 or 406 gets one retry that says it is a script, then stop** (owner, 2026-12-28): `curl -A "calendar-check/1.0"`, with the headers the recipe names, if any. If that is refused too, do not stamp the source, record it with `ph sources fail` (unless the run already did) and report it. No browser, no browser User-Agent, no further try.
3. **Discover structure once** — card selector, pagination, date format.
4. **Extract all pages** — loop pagination; infer the year when the month rolls Dec→Jan, check it against a printed weekday, and drop dates already past. Stop when a page repeats the one before it: Rockhouse Partners `/events/page/N/` often serves page 1 again. Save scratch to workspace path (not `/tmp` for MCP `filePath`); **delete before commit**. Parallel refreshes need a different batch file name each, not the skeleton's shared `/tmp/ph-ingest.json`, or they overwrite each other.
5. **Transform programmatically** — skeleton below; the show item's fields and the bill-role rule are in [screenshot-batch.md](screenshot-batch.md#entity-schemas); room→city map; music-only filters; don't auto-split `and`/`&` in band names, nor `with` inside one (Sleeping With Sirens). The skeleton's `\bdrag\b` exclusion also drops the band Drag the River: keep it. A source's own genre/category/tag field is a **hint, not a clean filter** — cross-check per title (Pabst `Category` files a jazz fest and a wine tasting under the same codes; LH-ST `data-tags`). Titles carrying no identifiable artist (battle-of-the-bands, a bare festival name) → **skip, don't invent an artist**. A party or dance night, and film or game music in concert that names no orchestra, are the exceptions: they are [listed by their title](screenshot-batch.md#party-nights-and-text-only-names), with no artist, and only the party is a party night.
6. **Dry-run + two QA scans:** (a) artist-skip false-positives — pre-create via `POST /admin/artists` (also when the *existing* match is itself a malformed co-bill mashup, e.g. "Blimey and Tommy Oeffling and The B-Team" — pre-create the clean act, flag the mashup for split); (b) headliner sanity — grep for `presents|featuring| with |aftershow|pass$|hosted by`.
7. **Confirm + ingest.** 0-show → site changed, re-inspect.
8. **Register + stamp:**
   ```bash
   bun run src/entry.ts --env <env> search venue "<name>"
   bun run src/entry.ts --env <env> sources register venue <id> "<events_url>"
   # the recipe, when the real fetch differs from the public URL or a scripted reader fits the feed:
   bun run src/entry.ts --env <env> sources recipe venue <id> --kind <kind> --config-file <file>
   # stamp a source no script reads:
   bun run src/entry.ts --env <env> sources refresh venue <id>
   ```
   What goes in a recipe: [catalog-refresh.md](catalog-refresh.md#fetch-recipes). A source with a scripted reader is stamped with `sources run venue <id> --json`, then `--mark-refreshed <content_hash>`, as [The loop](catalog-refresh.md#the-loop) says.
   Multi-room org: register each **core** venue entity against the shared URL. **Off-site co-promotions** — a show the org presents at a venue whose own calendar lives elsewhere (Cactus Club→Anodyne, Pabst→Mo's Irish Pub/Fiserv Forum) — create the venue but do **not** register it against this URL.

Manual fix-ups: `PATCH /admin/artists/{id}`, `PUT /shows/{id}`, `POST /admin/artists`, `DELETE /artists/{id}`.

After ingest: [link-enrichment.md](link-enrichment.md) for names-only artists / venue socials.

See [troubleshooting.md](troubleshooting.md) for show dedup, timezone, verify endpoints.

## Transform skeleton + shared rulesets

- **Exclude:** `private event, trivia, bingo, sing-along, drag, burlesque, wrestling, comedy, zine fest, *moved to*, two day pass, cancelled`. Drag and cabaret by a performer who has released their own music count as concerts: put those back by hand.
- **Party nights** (`karaoke, dance party, DJ night, pride party`): not a concert, but they may be listed, by title and with `"is_party_night": true`, never with the party as an artist. The rules are in [party nights and text-only names](screenshot-batch.md#party-nights-and-text-only-names). **Keep** `★ Local Show ★`, free residency nights.
- **Clean names** — strip presents/anniversary/afterparty suffixes; drop presenter tokens; comma-split joined acts.
- **Door / music times**, emit `doors_at` / `music_at` on the show item when the source NAMES which time it is. Two ways it can name one: a visible `Doors` / `Show` label, or a field that publishes the event's START (`doors`, `.start-time`, `dates.start.localTime`, `StartDateTime`, `.eventTime`, a Plot `dateTime`'s first half). **Owner decision 2026-09-04: a published event START time IS `music_at`.** PSY-1699's explicit-only rule forbids DERIVING a time, not reading one the source states; a start field states one. Read the START half only, never a range's end, and leave `doors_at` absent unless a doors field exists. A clock with no label AND no field naming its role stays unemitted. Values are the venue-LOCAL wall clock as printed (`"7:30PM"`, `"19:00"`), never an instant and never a date. The parser reads `H:MM AM/PM` and an unambiguous 24-hour `HH:MM` (hour `00` or `13`-`23`); it refuses hours `1`-`12` with no meridiem, because a bare `11:30` names either half of the day. So a 24-hour feed needs its seconds trimmed (`20:00:00` to `20:00`) and only its 1-12 hours re-rendered `H:MM AM/PM`. A source printing a labelled hour with no minutes (`Show: 8 pm`) needs them (`8:00 pm`): that states nothing the source did not. `music_at` is the show's start and anchors `event_date`, EXCEPT below 06:00 venue-local on a date-only listing, where the day it belongs to is not stated and both times are refused. Doors alone is never stored. Each venue's page says what its source states and what to emit.

```js
// The rules only: read <venue>-raw.json [{date, acts:[...]}] and write your own batch file around them.
const VENUE = {name:'', city:'', state:'', address:'', website:''};
const reExclude = /private event|trivia|bingo|sing-?along|\bdrag\b|burlesque|wrestling|comedy|zine fest|two day pass|\*moved to|cancelled/i;
// These go in the file by title, with is_party_night and only named performers in artists.
const rePartyNight = /karaoke|dance party|\bdj night\b|pride (party|edition)/i;
const cleanAct = s => s.replace(/^\*[^*]+\*\s*/,'').replace(/^:\s*/,'')
  .replace(/\s*\((album release|record release|ep release|of [^)]+|[^)]*afterparty|sold out)\)\s*$/ig,'')
  .replace(/\s*\+\s*more\s*$/i,'').replace(/\s+/g,' ').trim();
const isJunk = s => !s || /\bpresents$|^free monday\s*w\/?$|two day pass$/i.test(s.trim());
```

The rule above governs the TRANSFORM path, which reads named source fields. The vision path (`/ingest` from a
screenshot) is deliberately stricter: a rendered card shows no field names, so `cli/eval/extraction-prompt.md`
rule 6 emits a time only for a visible `Doors` / `Show` word. The same Empty Bottle show therefore gets a
`music_at` through a transform and none through a screenshot, on purpose.

## Venue registry

One page per venue org: its feed, pagination, rooms, how to read and filter the events, acts that match the wrong artist, what the owner decided there, and which door and music times to emit. Read the venue's page before you fetch anything. A refresh that inspects a source again updates its page.

| Venue org | Place | Page | Scripted reader |
| --- | --- | --- | --- |
| **First Avenue and its rooms** | Minneapolis and St. Paul, MN | [venues/first-avenue.md](venues/first-avenue.md) | `first-avenue-shows`; Armory and State Theatre: none |
| **Empty Bottle** | Chicago, IL | [venues/empty-bottle.md](venues/empty-bottle.md) | none, by owner decision (2026-12-21) |
| **Thalia Hall + Tack Room** | Chicago, IL | [venues/thalia-hall.md](venues/thalia-hall.md) | Tack Room: `squarespace-events`; Thalia Hall: none stated |
| **Club Congress + Plaza Stage** | Tucson, AZ | [venues/club-congress.md](venues/club-congress.md) | none |
| **Schubas + Lincoln Hall** | Chicago, IL | [venues/schubas-lincoln-hall.md](venues/schubas-lincoln-hall.md) | none stated |
| **Sleeping Village** | Chicago, IL | [venues/sleeping-village.md](venues/sleeping-village.md) | none stated |
| **Metro Baltimore** | Baltimore, MD | [venues/metro-baltimore.md](venues/metro-baltimore.md) | none stated |
| **Zebulon** | Los Angeles, CA | [venues/zebulon.md](venues/zebulon.md) | none stated |
| **Cactus Club** | Milwaukee, WI | [venues/cactus-club.md](venues/cactus-club.md) | none stated |
| **Pabst Theater Group** | Milwaukee, WI | [venues/pabst-theater-group.md](venues/pabst-theater-group.md) | `carbonhouse-events` (five core rooms) |
| **Lodge Room** | Los Angeles, CA | [venues/lodge-room.md](venues/lodge-room.md) | none stated |
| **Baby's All Right** | Brooklyn, NY | [venues/babys-all-right.md](venues/babys-all-right.md) | none; page 2 of its calendar is unsolved |
| **Hotel Vegas** | Austin, TX | [venues/hotel-vegas.md](venues/hotel-vegas.md) | none; its own site is a Cloudflare stop, use Do512 |
| **Mama Tried** | Brooklyn, NY | [venues/mama-tried.md](venues/mama-tried.md) | `squarespace-events` |
| **The Sinkhole** | St. Louis, MO | [venues/the-sinkhole.md](venues/the-sinkhole.md) | none stated |

"None stated" means the page does not say; `ph sources show venue <id>` gives the stored kind. Most registered venues have no page here: their stored recipe is the whole record.

The pages are hints: on refresh, check that the documented feed still returns this venue's events, and work it out again only when it does not. Where a page and the stored recipe differ, the recipe is what the script uses; fix whichever is wrong. Entity ids in a page belong to the environment its first run names, or to one the page does not state; look an id up with `ph search venue` before you use it.

Door and music times were surveyed 2026-09-04, later where a page says so; check them again on refresh like the rest.

A new venue whose feed needs more than its recipe can say gets a page with the same headings and a row in this table. These pages are tracked files: change them in a worktree and a PR, after the ingest.
