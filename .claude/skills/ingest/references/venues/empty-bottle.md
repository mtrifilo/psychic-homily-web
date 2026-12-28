# Empty Bottle (Chicago, IL)

**Calendar:** `https://www.emptybottle.com/` (homepage; `/ebp-events` is empty)

## Source

**Ticketmaster Discovery through the site's widget** (16-on-Center family, see [Thalia Hall](thalia-hall.md)). Kind `ticketmaster-discovery`: no script reads it, by owner decision (2026-12-21).

Rechecked 2026-12-26: the homepage is a JS shell with no cards, and its `/s/event-feed-widget.js` calls Ticketmaster (that API was not called in the recheck; on 2026-10-11 it gave 76 shows).

By owner decision (2026-12-28) an agent may call this Ticketmaster feed by hand in a refresh the owner asked for. No script reads it, and no scheduled refresh calls it.

## Pages

Two requests, in the widget's `getEvents()` branch `venue === 'empty-bottle'`: `discovery/v2/events.json?size=200&venueId=rZ7HnEZ178gfg,KovZpZAId16A,rZ7HnEZ17aJ47&source=ticketmaster,ticketweb`, and `promoterId=6084` (add `size=200`).

Read the ids and the `apikey` from that branch each time; do not write the key down here.

Dedupe by event id.

## Rooms

Single venue → Chicago, IL (1035 N Western Ave)

## Reading the events

The promoter request also returns shows at other rooms: keep events whose `_embedded.venues[].name`, trimmed and ignoring case, is `Empty Bottle` or `The Empty Bottle` (the widget's own two names).

Fields and filters as in the [Thalia Hall page](thalia-hall.md).

The rules below are for the card the widget draws, and for the same presenter lines when they turn up in a Ticketmaster `name`: card `.show-details`; date `.date`+`.start-time`, lineup `ul.performing li` (first li = headliner, rest = supports).

**Messier than First Avenue — the `li` list mixes in presenter/theme lines** (e.g. "FREE MONDAY w", "X presents", "Empty Bottle and c3 Present:", album-anniversary billings, "- Lollapalooza Aftershow", "+more", "Plantasia TWO DAY PASS").

Strip those prefixes/suffixes, drop presenter/junk lis and promote the real first act, comma-split joined acts, and exclude drag/zine-fest/ticket-bundle/`*MOVED TO*` rows. ALWAYS dry-run and scan for leaked "presents/featuring/with/aftershow/pass" headliners before `--confirm`.

## Door and music times

- **The source states:** Ticketmaster `dates.start.localTime`, as Thalia Hall. The widget draws it bare in `.start-time` on `.eb-item`
- **Emit:** `music_at` only (no doors field), seconds trimmed and re-rendered `H:MM AM/PM`
