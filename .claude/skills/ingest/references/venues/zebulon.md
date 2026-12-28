# Zebulon (Los Angeles, CA)

**Calendar:** `https://zebulon.la/` (homepage embeds a **Dice.fm** widget)

## Source

**Skip the JS widget — hit Dice's partners API directly (no browser MCP).** `grep` the raw HTML for `DiceEventListWidget.create({…})`; its init JSON exposes `partnerId`, `apiKey`, `venues[]`, `promoters[]`.

## Pages

`GET https://partners-endpoint.dice.fm/api/v2/events?page[size]=24&page[number]=N&types=linkout,event&filter[venues][]=…&filter[promoters][]=…` with header `x-api-key:<apiKey>`; loop `page[number]` until `data:[]` is empty (2026-06: 110 events / 5 pages, Jun–Nov).

**This pattern works for ANY Dice-powered venue site** — just re-read the widget config for the current key/filters.

## Rooms

Single venue → **Los Angeles, CA** (2478 Fletcher Dr, 90039). Widget config also lists Monty Bar / The Moroccan Lounge but they had 0 current events; each event's true venue is in `.venue` / `.location` — honor it if those rooms reappear.

## Reading the events

**Rich JSON, but `artists[]` is UNRELIABLE — it repeatedly drops the headliner (TsuShiMaMiRe, Ak'chamel, Party Dozen, Rearranged Face…) and carries artifacts (`BIG|BRAVE`, unicode hyphen in `ESCAPE‐ISM`, a stray "sahn").** Treat `name` (the billing string) as the lineup authority and override `artists[]` per-show where they disagree (≈24 of 77 needed it). `date` is **UTC** → convert to venue-local date via `location.place` (`2026-06-09T03:00Z` → `2026-06-08`; backend re-stores local-20:00→UTC, so it round-trips). `url` = the dice ticket link (`ticket_url`). All events are `type_tags:music:gig`, so **filter non-music by `name`**: dance parties / DJ nights / film screenings / sports watch parties / 2-day-pass bundles (≈32 of 110). **33 events have empty `artists[]`** — mostly the non-music ones, but a few are real bands (Mama's Gun) → parse `name`.

First run 2026-06-08 (→ stage): 110 events → 77 shows, 33 excluded; **pre-created Al Lover / Dave Harrington / Nick Waterhouse via `POST /admin/artists`** to beat 0.73–0.75 fuzzy false-matches to Ex Lover / Goose Harrington / Suki Waterhouse.

## Door and music times

- **The source states:** Dice `date` / `date_end`; a start-and-end pair, structurally the same statement as the Plot `dateTime` range, published as instants plus a `timezone`
- **Emit:** `music_at` from `date`, converted to the venue's local clock; no doors field
