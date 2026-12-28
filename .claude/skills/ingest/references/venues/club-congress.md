# Club Congress + Plaza Stage (Tucson, AZ)

**Calendar:** `https://hotelcongress.com/calendar/`

## Source

**Server-rendered WordPress** (DICE.fm ticketing), kind `wordpress-html`: no script reads it.

Rechecked 2026-12-26: plain `curl` returned 117 cards (Club Congress 31, Plaza Stage 18, The Century Room 68), so the empty shell seen on 2026-09-04 is gone. No browser.

## Pages

None: one page lists all upcoming (Dec 26 to Apr 12 on 2026-12-26)

## Rooms

Club Congress (indoor) + **Plaza Stage** (outdoor) → one **Club Congress**, Tucson AZ (311 E Congress St).

**The Century Room** (jazz) + **Tiger's Taproom** (open mics) are distinct rooms in the same building → exclude

## Reading the events

Each `div.single-event` has schema.org microdata: `id="event-NNNNN"` (dedup key), the **room slug in its CSS class** (`club-congress`/`plaza-stage`/`the-century-room`/`tigers-taproom`; some Plaza Stage cards also carry `club-congress`, so tell rooms apart by the venue name), `.venue [itemprop=name]` + address, `[itemprop=startDate] content="YYYY-MM-DD HH:MM:SS"` (the date; its clock is usually DOORS, see the times below), `<h4 itemprop=name>` title, DICE ticket `<a href>`.

**Heavy non-concert programming** — exclude hotel tours, markets, FIFA/World-Cup watch parties, trivia/Jeopardy, paint nights, poetry/open mics, one-woman/theater shows, and **DJ/dance residencies** (Tempo, PURR!, Alchemy, the "No Skip Summer" series, Y2K Perreo, Retromania) + cancelled.

Title cleaning: strip flags (`*RESCHEDULED*`), tour suffixes after ` – `/`: `, and series prefixes ("Sunday Sunset Mariachi with X", pipe-split "Congress After Dark with X | Y | Z"); some band names sit mid-title (TsuShiMaMiRe) → override.

**Run the artist-skip QA scan** — the 0.6 fuzzy matcher conflated "Hippie Death Cult" with the existing "Iguana Death Cult"; pre-create the distinct act via `POST /admin/artists` so its 1.0 match wins.

## Door and music times

- **The source states:** the card's body prints `Doors 7pm | Show 7:30pm` on most concerts. Rechecked 2026-12-26: `[itemprop=startDate]` holds the DOORS clock on nearly all of those, not the show's start
- **Emit:** BOTH from the printed line, minutes added (`7:00 pm`); neither when no line is printed. Never `music_at` from `startDate`
