# Schubas + Lincoln Hall (Audiotree / "LH-ST", Chicago, IL)

**Calendar:** `https://lh-st.com/` (homepage lists ALL upcoming)

## Source

**Server-rendered (WordPress)** — plain `curl -s -A "Mozilla/5.0"` (no browser MCP needed)

## Pages

None — one page server-renders every upcoming card (~173 over ~7 months)

## Rooms

`Schubas` + `Schubas (Upstairs)` → **Schubas Tavern**, Chicago, IL (upstairs room merged, not a separate venue); `Lincoln Hall` → **Lincoln Hall**, Chicago, IL; `Sleeping Village` → **Sleeping Village**, Chicago, IL (co-presented one-offs at a non-LH-ST room — set no `website`).

## Reading the events

**Cleanest source yet.**

Card `div.tessera-show-card` carries `data-venue`, `data-month`, `data-tags`; **the link slug `/shows/MM-DD-YYYY-…/` has the full date incl. year — no year inference**. Presenter is in its own `.event-header` (e.g. "Audiotree Presents") — **separate from artists, so NO presenter-strip on names needed**.

Artists in `a > h4.card-title` (first = headliner, rest = supports).

Filter non-music two ways: (1) `data-tags` ∈ {`Comedy`,`Wrestling`,`Podcast`}; (2) **untagged event-names-as-artist** the tags miss — `mortified`, `chirp vinyl`/`listening bar`, `friendlyjordies`, `nori is present`, `schubas garden party`, `we rock`/`end-of-camp` (kids camp recital). `windycitycomedy`/`WildChild`/`The Bends` tags are NOT categories — keep (Wild Child, THE BENDS are real bands).

Clean suffixes: `(Solo)`, `(of <band>)`, `for Kids`, `<x> Present(s): <title>` → keep the act.

**Do NOT auto-split "and"/"&"** (AJ Lee & Blue Summit, Teen Jesus and the Jean Teasers, Dana and Alden are single acts).

No price/age/ticket_url in the list (TICKETS button is a dice.fm JS popup).

First run 2026-06-07: 173 cards → 148 shows, 25 excluded (17 tag + 8 name).

## Door and music times

- **The source states:** `.doorsTime` `Doors 7:30PM` and `.showTime` `Show 8:30PM`, both labelled on the card
- **Emit:** BOTH
