# Sleeping Village (Chicago, IL)

**Calendar:** `https://sleeping-village.com/events/` (WordPress, "built with Plot")

## Source

**Upstream Plot CMS API, NOT the DICE widget.** Page embeds a DICE *ticketing* widget, but the events load from a same-origin Plot REST route. That route is already captured below, so no browser is needed to find it (the DICE widget JS only supplies ticket links).

## Pages

`GET https://sleeping-village.com/api/plot/v1/listings?currentpage=1&notLoaded=false&listingsPerPage=48&_locale=user` — single call, `maxPages:1` (47 listings / ~5 months); returns a JSON **object keyed `"0".."N"`** (not an array). No auth beyond same-origin.

## Rooms

Single venue → **Chicago, IL** (3734 W. Belmont Ave., 60618).

**Set `website`+`instagram` (`@sl33pingvillag3`)** — SV already existed (ID 112) from the LH-ST co-presented ingest *without* a website, so this run **enriches** it (1 venue updated).

## Reading the events

Each listing: `title` (billing string), `dateTime` (`<span>Thu, Jun 11 9pm - 1am</span>` — **no year, infer by month-decrease**), `lineup.standard[]` (`{title,time}`), `venue`, `fromPrice` (`"Tickets from $15.00"` → number), `ticket.link` (dice.fm → `ticket_url`), `permalink`. **`lineup.standard` is clean but INCOMPLETE — it drops `w/` openers (sometimes empty entirely) and over-adds (David Bazan *and* Pedro the Lion).** So **parse `title` as the authoritative full lineup**; use `lineup.standard` only to resolve `&`/`and` splits (API lists "The Well"+"Moon Destroys" & "upsammy"+"Valentina Magaletti" separate → split; "Pearl & The Oysters"/"Runner and Bobby" one entry → keep whole).

Title cleaning: strip presenter prefixes (`<x> Presents:/Present…`, "Metro/LH-ST/Forever Deaf/Kickstand/Amplified Chicago/Sleeping Village and C3 Presents:"), strip `Official Lollapalooza Aftershow` suffix + `: Nth Anniversary Show` theme + per-act `(solo)`/`(DJ Set)` + "special guests"; split headliner/supports on ` w/ `, each side on `+`,`/`,`,` (NOT &/and — guard via API).

**Heavy non-music — exclude** dance parties / DJ residencies (Lover's Lounge, Omar's World, WIGS, The Groove, Umbra Ground, DJ Max + Fingy, Industry Night, Tokyo Disco), book launches/clubs, burlesque (Club Chiffon), expos, talent shows (Dykes Got Talent), readings/markets, plant workshops; **kept** named-artist DJ-set aftershows (Vandelux, Scary Lady Sarah on a band bill).

**Normalize curly apostrophes (U+2019)→`'` before the exclusion regex** (else "Omar's"/"Lover's" slip through), and **un-anchor** night-name regex (presenter prefixes precede them, e.g. "Trak Qwn Presents: WIGS").

**Artist-skip QA scan: pre-created "Bellows" via `POST /admin/artists`** (ID 1504) to beat a 71% fuzzy false-match to existing "Belles"; "Mamas Gun"→existing "Mama's Gun" (90%, same UK band) is correct.

First run 2026-06-08 (→ stage): 47 listings → 30 shows (29 new + 1 idempotent Seedhe Maut already moved Schubas→SV), 17 excluded.

## Door and music times

- **The source states:** `dateTime` `Thu, Jun 11 9pm - 1am`; the FIRST half is the published event start, the second is a close time. `lineup.standard[].time` is a per-ACT set time, not the night's start
- **Emit:** `music_at` from the start half only
