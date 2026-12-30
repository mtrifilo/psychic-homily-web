# Lodge Room (Los Angeles / Highland Park, CA)

**Calendar:** `https://www.lodgeroomhlp.com/` (homepage is the full calendar)

## Source

**WordPress + Tessera** — plain `curl` SSR. Events embedded as `eventObjects.push({…})` on the homepage (`/shows`/`/events` soft-404). Ticketing: `tickets.lodgeroomhlp.com/tessera/`.

## Pages

None — homepage lists all upcoming (~105).

## Rooms

Single venue → **Los Angeles, CA** (104 N Ave 56; id **198**; IG `@lodgeroomhlp`).

Register vs homepage.

## Reading the events

Fields: `eventDate` (`09/04/2026 8:30 pm`, date AND show time), `doors` (`7:30 pm`), `mainArtist[]`, `additionalArtists[]`, `link` (verified 2026-09-04).

Strip tour/anniversary suffixes; `An evening with X` → X; `A presents:` → A; `$ha` → `Sha`.

Dedup same-day same-headliner.

Exclude comedy (Varietopia, Bitchuation Room), wedding receptions.

First run 2026-07-26 (→ production): **97 shows**.

## Door and music times

- **The source states:** `eventDate` `09/04/2026 8:30 pm` AND `doors` `7:30 pm` in the same `eventObjects.push`
- **Emit:** BOTH
