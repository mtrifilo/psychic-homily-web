# Baby's All Right (Brooklyn, NY)

**Calendar:** `https://wl.eventim.us/BabysAllRightBrooklyn` (official calendar; site only deep-links here)

## Source

**Eventim / See Tickets white-label**, kind `eventim-storefront`: no script reads it.

Rechecked 2026-12-26: plain `curl` answered 200 with 12 cards, Dec 31 to Jan 21, no challenge page. It answered 403 on 2026-10-11, so if it does again, do what step 2 of [venue-events.md](../venue-events.md#workflow) says.

## Pages

12 per page. The pager links `/wafform.aspx?…&_sea=WhiteLabelEventSearchNdV3&ProfileID=6066969&WhiteLabelKey=BabysAllRightBrooklyn&…&_lfv={12,24,…,60}`.

**Page 2 is unsolved:** on 2026-12-26 a plain `curl` of the pager's `&FetchSize=12&_lfv=12&AJAX=1` address answered 200 with a blank body, so do not treat the first page as the whole calendar. The pager's plain links (the same address without `FetchSize` and `AJAX`) were not tried: try one first. If only page 1 can be read, do not stamp the source, and report the gap. Optional times from each `/event/…` page's JSON-LD `startDate` (not rechecked; some links redirect to DICE).

## Rooms

Single venue → **Brooklyn, NY** (146 Broadway; id **199**; IG `@babysallright`; website `babysallright.com`).

Register vs Eventim URL.

## Reading the events

List cards: `aria-label="Buy tickets for {title} on {Month D YYYY}"`.

Title-first lineup (comma/`+`/` x ` split; keep `&`/`and`); desc `with` openers for single-act titles only.

Exclude Niche Night / Club Slayyy / talk show / rave / nameless benefits.

Overrides for WORMFEST + multi-act bills Eventim truncates.

Pre-created **Covey** (5827) vs Covet 80% fuzzy.

First run 2026-07-28 (→ production): **97 shows**.

## Door and music times

- **The source states:** list cards carry the date only; the detail page's JSON-LD `startDate` has the time
- **Emit:** `music_at`, only on the optional detail-enrichment pass (not rechecked 2026-12-26)
