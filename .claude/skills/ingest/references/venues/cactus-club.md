# Cactus Club (Milwaukee, WI)

**Calendar:** `https://www.cactusclubmilwaukee.com/` (the **homepage** is the full calendar)

## Source

**Server-rendered (WordPress, `CactusClub_v2` theme)** — plain `curl -A "Mozilla/5.0"` returns every event card; no browser MCP, no API needed. VenuePilot is only the *ticketing* link.

## Pages

None — the homepage lists ALL upcoming on one page (2026-07: 112 cards / Jul–Dec)

## Rooms

Single venue → **Milwaukee, WI** (2496 S. Wentworth Ave; IG `@cactusclubmke`).

**BUT honor per-event venue** — Cactus Club presents occasional off-site shows (an Anodyne, Milwaukee show appeared) → read the venue from the VenuePilot slug (`…-YYYY-MM-DD-<venue>-<hash>`) and create that venue instead. Do NOT register the off-site venue against this URL.

## Reading the events

**Boundary-split cards on `<article class="eventEntry` (a few cards omit the closing `</article>` — matching `…</article>` runs past them).**

Filter by the article's `event_genre-*` class: **keep `music`**; exclude `cactus-plus` (the "Cactus+" open-decks/workshops programming), `comedy`, `artist-pop-up`, `learn`, `non-scripted`.

Fields per card: title `.eventTitle h2 a` (lineup with **`•` separators** — the authority, cleaner than the slug), date `.eventDate` (`Sun MM/DD/YY`, full year), `.eventTime`, `.admittance`, `.eventPrice` (take the first `$N` = ADV; `Free`→0), VenuePilot `.btnWrapper` link (`ticket_url`; long lineups truncate the venue in the slug → those are still Cactus Club).

**Homepage renders some events twice (featured + list) → dedupe by the internal `/events/<slug>/` link.**

Split lineup on `•` ONLY (keep `&`/`and`/`,` whole: "Oh Well, Ok", "Dana and Alden"); strip `[EARLY]`/`[LATE]`, `(Record/Album/EP Release)`, `(Final Show)` annotations and trailing ` – <Tour/theme>` (Sparta "Cut A Silhouette Tour", ILUKA "The Wings Tour"); hand-override presenter/theme prefixes (`One Night Live Presents –`, `Music Go Round x Volta Records Present:`, `Sacred Advisory –`, `Hip Hop 4 Hong –`, `POESAR –` → member credit).

**Within `music`, still exclude** recurring "Sky High Night!" (no lineup), "…: Late Night Spin" DJ filler, dance parties (Queer Twerk Off), sports watch parties (WNBA) — and, per user pref this run, named DJ/club nights (Selecta, Black August, Gigadelic); hip-hop live bills are concerts → keep.

First run 2026-07-03 (→ stage): 112 cards → **53 shows / 133 artists**, venue ids 115 (+Anodyne 116).

Pre-created **Ace Parker / HOLLYY / Lila Rose** (`POST /admin/artists`) to beat fuzzy false-matches to Jeff Parker / Hollyn (83%) / Karla Rose (70%).

**Same-day/same-venue same-headliner collision:** two "snag." record-release shows on 7/18 (Early + Late) → the 2nd 422s on the unique `(headliner, venue, date)` key (Late show not created).

## Door and music times

- **The source states:** `.eventTime` ` 6:30PM`, the card's published event time
- **Emit:** `music_at`
