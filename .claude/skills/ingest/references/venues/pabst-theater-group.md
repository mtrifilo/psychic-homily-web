# Pabst Theater Group (Milwaukee, WI — multi-venue org)

**Calendar:** `https://www.pabsttheatergroup.com/events`

## Source

**Scripted: kind `carbonhouse-events`** for the five core rooms.

Rechecked 2026-12-26 with `curl -A "calendar-check/1.0"`: both feeds answered 200, so the earlier HTTP 406 needs no browser.

1. The list the script reads: `GET /events/events_ajax/0?category=0&venue=<n>&team=0&exclude=&per_page=100&came_from_page=event-list-page`, a JSON string of `div.eventItem` cards (`venue=16`, Vivarium: 29 cards; the others are Pabst 1, Riverside 2, Turner Hall 3, Miller High Life 8). Its `h4.tagline` can name the openers, and it prints no clock.

2. The month calendar, for start times: `GET /events/calendar/YYYY/MM` → `{events:[{Title, VenueTitle, StartDateTime (venue-LOCAL, take the date part directly, NOT UTC), Category (numeric genre/type code), Description (HTML), URL}]}` (January 2027: 39 events).

## Pages

List: `offset` in steps of `per_page` until an empty answer. Calendar: loop months forward until they return `[]`. The `/events` page shows only a rolling window; `lb-next`/`lb-prev` are a lightbox, NOT a pager.

## Rooms

**Multi-venue** → honor per-event `VenueTitle`: Vivarium / The Pabst Theater / The Riverside Theater / Turner Hall Ballroom / Miller High Life Theatre = core PTG rooms (all Milwaukee, WI; register each vs this URL).

Off-site co-promotions also appear — **Mo's Irish Pub** (bar), **Fiserv Forum** (17k arena), **The Fitzgerald** — create the venue but do NOT register it vs this URL (like Cactus Club's Anodyne).

## Reading the events

**`Category` is a genre HINT, not a clean music filter** — cat 7 = comedy (reliable drop), but cats 0/17/35/39 MIX music with non-music, so cross-check every title.

Music cats kept: 3,4,5,8,11,12,13,15,16,24,26,27,36 (+ per-title keeps from mixed cats).

**Non-music excluded** (~59/162): comedy (cat 7), theatrical/dance/**film-score "In Concert"** (Harry Potter/Outlander/UNDERTALE/My Hero Academia/Sonic/Labyrinth — cats 6/42), podcasts/author talks (Wait Wait, Small Town Murder, Jodi Picoult — cat 2), kids theater (Bluey/Fraggle — cat 10), dance parties/rave/bingo (cat 39, but KEEP real bands like Lords of Acid), wine tasting/BuckFest/Napoleon Dynamite LIVE, Van Ness/Mondo Lucha/Dan & Phil.

**User policy calls this run:** EXCLUDE tribute/cover bands (TUSK, Supertramp Tribute, Android-Paranoid-does-Radiohead, BERTHA Grateful Drag, Leonid & Friends, Houses In Motion — but KEEP real heritage acts Micky Dolenz, Michael Feinstein); INCLUDE "Weird Al" (music act tagged comedy → +Fiserv Forum).

Calendar titles are mostly the **headliner only**: take openers from the list's `h4.tagline` when it opens with `with` (it also holds tour names and blurbs); strip tour/subtitle suffix at first ` - `/` – `/`: `, strip `X presents:`/` In Concert`/trailing tour-year (`Buddy Guy 90`→Buddy Guy); keep band `&`/`and`/`+` whole (Nick Lowe & Los Straitjackets = a real 2-act co-bill, flagged for manual split); hand-override multi-act showcases (`Midwest Americana - Featuring …` → 5 acts).

**SKIP no-identifiable-artist events** (LES PAUL BATTLE OF THE BANDS, Fresh Coast Jazz Festival, Bungalow Collect tour).

First run 2026-07-03/04 (→ stage): 162 → **94 shows / 98 artists**, venue ids Vivarium 123 / Pabst 120 / Riverside 121 / Turner Hall 122 / Miller High Life 118 (registered) + Mo's 119 / Fiserv 117 (off-site, unregistered).

Pre-created **Tommy Oeffling and The B-Team** (2432) to beat a 95% fuzzy match to a malformed prior-ingest mashup entity 556 "Blimey and Tommy Oeffling and The B-Team" (flagged for split-cleanup).

## Door and music times

- **The source states:** `StartDateTime` in the month calendar feed, venue-local; the field names the role. The list the script reads prints no clock
- **Emit:** `music_at`
