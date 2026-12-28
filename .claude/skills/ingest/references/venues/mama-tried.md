# Mama Tried (Brooklyn, NY)

**Calendar:** `https://mamatriedbk.com/upcoming-events`

## Source

**Squarespace events** — plain `curl` SSR + `?format=json`.

## Pages

Single page `upcoming` array (~33); dates are epoch ms → convert with `America/New_York`.

## Rooms

Single venue → **Brooklyn, NY** (787 3rd Avenue; id **200**; IG `@mamatriedbk`).

Register vs upcoming-events URL.

## Reading the events

Title is comma-separated lineup (keep `&`/`and`).

Override `Heads Happenings` → Sloppy Heads (from body).

Exclude Drink and Draw, Lonely Hearts karaoke, empty `Dot Dash Presents…`. Named tributes kept (Thick Lizzy, Dark Streets, Without A Net).

Pre-created **Lipo Citta** (5902) / **Means** (5903) vs Lupo Citta / Beans fuzzy.

First run 2026-07-28 (→ production): **21 shows**.

## Door and music times

- **The source states:** Squarespace `startDate` epoch ms
- **Emit:** `music_at`, converted through `America/New_York`
