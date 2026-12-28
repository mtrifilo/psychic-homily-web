# Metro Baltimore (Baltimore, MD)

**Calendar:** `https://metrobmore.com/events/` (WordPress, "built with Plot")

## Source

**Same Plot CMS platform as Sleeping Village** — events come from the same-origin Plot API, not the DICE widget.

## Pages

`GET https://metrobmore.com/api/plot/v1/listings?currentpage=1&notLoaded=false&listingsPerPage=48&_locale=user` — **plain `curl` works, no nonce/browser needed**; single call, `maxPages:1` (45 listings / ~4 months).

## Rooms

Mostly **Metro Baltimore** (1700 North Charles St, 21201; IG `@metro_baltimore`); **honor the per-listing `e.venue`** — one offsite Metro-promoted show came back as **Holy Frijoles** (also Baltimore, MD; no website).

## Reading the events

Same Plot fields + title-authoritative-lineup rule as the [Sleeping Village page](sleeping-village.md), plus **Metro deltas**:

1. **headliners are ALL-CAPS in `title`** (supports are proper-case) → title-case the head only (preserve `S.G.`/`AC/DC`-style period/slash tokens, lowercase mid-name `and`/`of`/`the`/`&`).

2. Strip album/tour/anniversary theming from the head: quoted `'…'` segments, `Record Release Show`, `– … Tour`, `N Year Anniversary Show`, `(Early/Late Show)`.

3. **Supports use `" and "` as a list separator** (`"Cataclysmic, Aisle 19 and Muscipula"`) → split supports on `,`/` and `/`/`/`+`, **but KEEP `&`** (band names: `Jeffrey Lewis & The Voltage`, `Conor & the Wild Hunt`, `Ebban & Ephraim Dorsey`).

4. Supports come from `title` (complete); fall back to `lineup.standard` only when there's no ` w/ ` (`PLOSIVS`→Hammered Hulls, `SINCERE ENGINEER`→Stay Inside/Smug).

5. **Per-id overrides** for event-name titles whose acts aren't in the title — `Labor Daze: The Second Dose`→5 bands, `Queer Rodeo 2`→Sparkle Carcass/Goatroper (Goatroper from the description).

6. Normalize stylization, after the title-casing in 1: `BIG ‡ BRAVE`→`BIG|BRAVE`.

**Exclude** Pride/rave/DJ dance parties (Sweet Spot Pride, B-Valley, Metroschock) + student showcase (School of Rock Allstars).

**Flag for manual entry:** multi-band DIY reunions whose lineup is only in a **truncated, delimiter-less description** (Charm City Art Space Reunion — ~10 bands, unparseable).

**Artist-skip QA: pre-created Demiser / Flesher / Flowerbomb / The Silver** to beat 70–93% fuzzy false-matches to Debaser / Fleshwater / Flowerbabe / The Silver Palms.

First run 2026-06-08 (→ stage): 45 listings → 40 shows (39 Metro + 1 Holy Frijoles), 5 excluded; venues 113/114.

## Door and music times

- **The source states:** same Plot widget, `dateTime` `Fri, Sep 4 7:00PM`, one published start
- **Emit:** `music_at`
