# Thalia Hall + Tack Room (Chicago, IL)

**Calendar:** `https://www.thaliahallchicago.com/shows`

## Source

**Upstream API, not DOM** (2026-06-07, 64 shows) — Squarespace shell injects events via `/s/event-feed-widget.js`

By owner decision (2026-12-28) an agent may call this Ticketmaster feed by hand in a refresh the owner asked for. No script reads it, and no scheduled refresh calls it. This covers Thalia Hall and Tack Room.

Tack Room also has a scripted source that does not use Ticketmaster: its stored kind is `squarespace-events` (seen in the run of 2026-12-28), so refresh it with `ph venue refresh`.

## Pages

Single Ticketmaster call, `size=200`, one page

## Rooms

Thalia Hall (1807 S Allport St) + the small **Tack Room** (1227 W 18th St) come back as distinct TM venues → both Chicago, IL

## Reading the events

**16-on-Center family** (Thalia Hall, Empty Bottle, Promontory, Space, Salt Shed, Three Top, Cahn) all share that widget → the **Ticketmaster Discovery API**.

Read the `getEvents()` switch in the widget JS for each venue's venueIds + (public) apikey — some also concat a `promoterId` feed + an Eventbrite `apiEvents` feed, deduped by name.

Thalia call: `app.ticketmaster.com/discovery/v2/events.json?size=200&apikey=<apikey>&venueId=rZ7HnEZ17aJq7&venueId=rZ7HnEZ17aJq0&venueId=KovZpZAktlaA&source=ticketweb`.

Fields: `_embedded.attractions` ([0]=headliner, pre-split & cased — **but sometimes misses small openers that are only in `name`, and normalizes stylizations** e.g. DeVotchKa→"Devotchka", LITE→"Lite"; parse `name` too & let attraction casing win on merge except known stylizations), `dates.start.localDate/localTime`, `priceRanges[0].min` (emit as a **number** — backend `price` is `*float64`), `url` (ticket link), `classifications` (genre).

Filter `dates.status.code==='cancelled'`; exclude comedy/podcast/variety/camp/`TWO DAY PASS`.

The apikey is a public widget key and may rotate: read it from the JS each time, and do not write it down here. A 403 can mean an old key: read it again and use the new one for the one retry that step 2 of [venue-events.md](../venue-events.md#workflow) allows, then stop.

## Door and music times

- **The source states:** `dates.start.localTime`, `"20:00:00"`, 24-hour by contract, no `doorsTime` in the payload
- **Emit:** `music_at` only, seconds trimmed and re-rendered `H:MM AM/PM`
