# Hotel Vegas (Austin, TX)

**Calendar:** `https://texashotelvegas.com/calendar/` (registered page; do not fetch it)

## Source

**Do512 as the fallback feed**; the source's kind is `unknown`, so no script reads it.

Rechecked 2026-12-26: the venue's calendar answers `curl` with a Cloudflare challenge page (403), as it did on 2026-10-11 and 2026-10-23: stop there, no browser. Do512 answered 200 with server-rendered cards.

## Pages

`GET https://do512.com/venues/hotel-vegas-the-volstead-lounge`, then `?page=2` and on: 10 cards a page, "28 upcoming" on 2026-12-26 (only page 1 was fetched)

## Rooms

Single venue → **Austin, TX** (1502 E 6th St; id **57**). Patio, inside and Volstead bills stay on this id.

## Reading the events

Do512 was rebuilt since October, so the old `ds-listing event-card` selectors are gone.

Card `[data-card-kind="event"]`: title `h3`, date from the link (`/events/YYYY/M/D/<slug>`; the printed date can read "Today" or "Tomorrow"), category first in `p.enrichment`.

Keep `Live Music` only and drop `DJ's + Parties`, `TV Party`, drag and karaoke/trivia; still check each title (an ABBA tribute night is filed under Live Music).

The title is the lineup (`ft.` / `with` / commas; keep `&`/`and`), after any series name ("Free Week 2027", "MATINEE").

## Door and music times

- **The source states:** Do512 prints one clock range (`8 pm - 10:30 pm`). In October 2026 its start matched the venue's doors time on the show checked, so it is not a stated show start
- **Emit:** neither: date only
