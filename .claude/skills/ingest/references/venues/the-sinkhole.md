# The Sinkhole (St. Louis, MO)

**Calendar:** `https://sinkholerecords.com/events/`

## Source

**WordPress + RHP Events** — plain `curl` SSR. `/events/page/N/` soft-404s (same 33 cards). Etix CTAs when on-sale.

## Pages

None — page 1 lists all upcoming (~33). Dates are `Wed, Jul 29` (no year; infer 2026+).

## Rooms

Single venue → **St. Louis, MO** (7423 S Broadway; id **12**; IG/Twitter `@sinkholestl`).

Register vs events URL.

Enrich address/website/socials on refresh.

## Reading the events

Card `#eventTitle h2` + `#eventDate`; split lineup on ` w/ ` then commas (keep `&`/`and`).

Strip `: … tour` / anniversary suffixes.

Prefer `etix.com` CTA as `ticket_url` (ignore more-info event permalinks).

Pre-created **Wic Whitney** / **Dan Spencer** / **Still** vs Whitney / Jon Spencer / Still Do fuzzy.

First run 2026-07-29 (→ production): **33 shows**.

## Door and music times

- **The source states:** `Doors: 7:30 pm // Show:  8 pm`, both labelled, minutes omitted on some rows
- **Emit:** BOTH, after adding the `:00` the parser requires
