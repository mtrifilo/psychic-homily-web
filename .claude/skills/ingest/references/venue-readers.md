# Scripted venue readers: what each one needs

Read this when you write or fix a venue's stored recipe, when a room or date check fails, or when you change a reader. How to handle a failed check, step by step, is in [The loop](catalog-refresh.md#the-loop): never import while the venue check fails, and report a venue check that names another venue to the owner. The readers are in `cli/src/lib/feeds/`; the list in `index.ts` there is the full set of kinds, and a kind with no section here has no note beyond its code.

## Rooms

When a feed files events under more than one room, set `fetch_config.room_name` to this venue's room, or to a list of rooms when several are all this venue (`"room_name": ["Mohawk Indoor", "Mohawk Outdoor"]`). Listed rooms are kept, hashed and listed; every other room is dropped and counted as `other_room`. Names match with case and spacing ignored, and a list naming one room twice is refused.

With two or more rooms listed, the room check prints each listed room's count (events of any date), every dropped room with its count, and how many dropped events name no room.

When a stored event that would read as gone turns up in a dropped room (a listed room the feed renamed or stopped naming), the room check fails and names that room and the count, single `room_name` included: fix `room_name` rather than treating those shows as gone, or, if those shows really are not this venue's (a room taken off `room_name` on purpose, a show moved to another venue on the feed), clear the stored list with a plain `ph sources refresh venue <id>`, then rerun and refresh the source as a changed one.

A dropped room holding no stored event (another venue's room, a new room) and a listed room with no events pass, but the check cannot see a rename on a source with no stored event list, or on events with no feed id that also changed in any other way, so there a listed room with few or no events next to a dropped room you do not recognise, or next to events naming no room, still needs checking before its stored shows are treated as gone.

With no `room_name`, a feed naming more than one room fails the room check and names the rooms. There is no key for marking a room as another venue's: it is simply not listed. A CLI older than the room-list change refuses a list and records a failure, so run `sources run` only from a current checkout once any recipe stores a list.

## Shared feeds

In one run, sources whose recipes make the same first request share its requests: each request URL is sent once (every recipe fetch is a GET, so the URL is the request). A `tribe-events-rest` recipe's recorded `start_date` does not matter, since the run replaces it with the venue's local date; venues whose local dates differ (different time zones around midnight) therefore fetch separately, and on the same local date they share the request. Each source still applies its own room filter, hash, comparison and checks. A failed shared fetch fails every source that uses it, each with the same reason, so several venues failing together on one operator's calendar is one broken feed, not several.

## User-Agent

Every scripted request sends `User-Agent: calendar-check/1.0` with `Accept: application/json, */*;q=0.5`. To see a page the way the script does, fetch it with the same User-Agent (`curl -A "calendar-check/1.0" <url>`): TicketWeb list pages answer HTTP 403 to a bare `Mozilla/5.0`.

## `squarespace-events`

A `squarespace-events` recipe's URL is the events collection page (the run adds `?format=json`), and only its `upcoming[]` list is read, in one request, with each `startDate` turned into the venue's local day and time and `location.addressTitle` as the room. A title is the bill by the shared split rule, except a title that is a date (as The Smell titles every night) or a date before a subtitle: its acts are the excerpt's lines above a line that is only a clock ("8:00 pm"), leaving out text in italics; with no such line it has no acts and is still counted. Its title is the excerpt (for a date alone) or the whole title then the excerpt, as plain text up to 200 characters, so a bill edit within those characters shows as changed.

## `ticketweb-list`

A `ticketweb-list` recipe (the plugin's GET list of `div.tw-section` cards, paged by its Next link; a `ticketmaster-wordpress` source of that shape is scripted only once re-kinded to it) must set `fetch_config.date_format` to how its `.tw-event-date` reads: `month-day-year` ("Dec 23, 2026"), `month-comma-day-year` ("Mon Dec, 21 2026"), `month-day` ("Thu, December 31") or `numeric-month-day` ("12.20"), with a leading weekday allowed in the month-name formats and a trailing "@" in all. A format with no year takes the venue's current year, or next year when the month and day fall before today's, "TBA" counts as undated, and a date in any other shape fails the dates check. Where `.tw-attractions` marks each act with its own `<span>`, each span is one act, and a title that repeats those acts is split on its commas. A clock the page labels "Doors:" is a doors time, never the start.

## `rhp-events`

`rhp-events` (the Rockhouse Partners / Etix WordPress plugin) is read from its list page's HTML: only the list layout, whose month headings give each day its year (a grid layout page fails), with each card's venue link title, else its venue text, as the room, so `room_name` must spell it as the site does, curly apostrophe included ("Cat’s Cradle"; case and spacing are ignored as for any room). Its rel=next pages repeat page 1 on the sites checked, so the run stops at the first page that repeats any event (or gives none) and keeps nothing from that page.

## `first-avenue-shows`

Reads first-avenue.com/shows/ one month a page, from the run date's month to the bound (the recipe's `start_date` is replaced), and fails a page whose "Viewing N shows in <Month> <YYYY>" heading names another month or another card count. One calendar serves every First Avenue room, so each venue's recipe sets `room_name` to the card label as printed (for example "7th St Entry", "The Fitzgerald Theater").

## `carbonhouse-events`

`carbonhouse-events` (the Carbonhouse / AXS venue CMS) reads `div.eventItem` and older-theme `div.entry` cards from either shape the CMS serves: a full events page (`/events`, `/events/all`, `/venues/<venue>`), or its load-more route `/events/events_ajax/<offset>?...`, whose body is a JSON string of card markup and the empty string past the end.

A recipe may write `{offset}` as that path segment (the run starts it at 0); a literal offset is read as written. Each events_ajax page that gives cards asks for the next offset, this one plus the URL's `per_page` (the site's own step; a URL with no `per_page` fails), until an empty answer, a page shorter than `per_page` or a card on or after the bound, under the page cap of 20, so a venue's upcoming list must fit in 20 pages of its `per_page`, and `per_page` must be a value the server honours: a server that caps a page below it reads as a list that ends there.

Neumos answered any offset that is not a multiple of `per_page` with the first page again, so an offset that is not a multiple of it fails.

A full page with the CMS's "More Events" button goes on to events_ajax with the button's offset and filters; an older-theme button with no `data-increment` fails, so point such a recipe at events_ajax instead. Requests carry the fixed headers only: an events_ajax route that answers 403 "Referrer header is missing" fails the source.

The day comes from the date block's aria-label, else its text: a range ("December 22 to December 24 2026") gives its first day only (a range with no year takes its year from its last day, so a run still on is this year's), a date with no year takes the one year from last year to the year after next its printed weekday fits (with no weekday, this year, or next year once the day has passed, as `ticketweb-list` does), and a stated weekday must match.

The room is the card's `.location`, else its `.venue` line without the "@", so a page that lists several venues (Showbox's `/events/all`, Barboza's `/events`) needs `room_name`.

Support acts come from the card's first h4 only (a leading "support from" or "supported by" taken off): an `h4.supporting` or `h4.animated` (the older theme, recorded holding only support lines) is always read, and any other h4, the newer theme's `h4.tagline` among them (it mixes tour names, blurbs and support lines), only when it opens with "with", "w/", a special guest label, "support from" or "supported by".

Nothing is filtered by title: an arena's games and a "CLOSED FOR THE HOLIDAYS" card are events like any other, and a category filter is kept only where the recipe's URL already has one.

## Writing or changing a reader

Besides each page's body, the runner hands an adapter the URL that answered, the venue's zone and date window (today up to the API's 18-month bound) and the parsed recipe, so a reader can page by month or offset or read epoch dates; a recipe key a reader needs is parsed and checked in `parseRecipe`. A date-paged reader stops at the bound itself; the page cap (20) is exactly the longest month-by-month walk over the 18-month window, so a reader that walks one page past its bound can fail on a few days a year, and a next-link or offset reader's page size must keep a venue's feed under 20 pages.
