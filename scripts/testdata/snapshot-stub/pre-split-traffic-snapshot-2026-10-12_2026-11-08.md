# Traffic snapshot — captured 2026-12-12

**Window:** 2026-10-12 → 2026-11-08 (28 days, inclusive).
Source: Vercel Web Analytics REST API, captured by `scripts/traffic-snapshot.sh`.
The default window ends three days before capture to align with the paired
GSC capture's data lag — Vercel itself serves data through the capture date,
so a gap before "captured" above is deliberate, not a failed run (pass an
explicit `--until` for an unpaired right-up-to-now read).

Vercel serves only a bounded trailing window of analytics data, so this file is
the durable record. Re-run the script monthly, before the window rolls past the
month you want to keep.

---

## Read this before quoting any number

1. **"Visitors" dedupe per DAY, not per window.** One person visiting daily
   contributes up to one "visitor" per day to the window total. No visitor
   count here is a count of unique humans, and the longer the window, the more
   inflated it is.
2. **Check the automation segments before trusting anything.** The browser and
   OS tables below exist for this. A single browser or OS row holding a large
   share of pageviews against a small visitor count is a crawler, not an
   audience.
3. **Country segments at exactly 1.0 pageviews per visitor are crawlers.**
   Datacenter traffic that executes JS registers as a visitor, loads one page,
   and leaves. An exact 1.0 ratio across dozens of visitors is a signature, not
   a coincidence.
4. **A stealth crawler with an Android / Chrome Mobile user agent has been
   active since 2026-08.** It runs real Chrome with `navigator.webdriver`
   false and no referrer, sweeping long-tail entity pages around the clock, so
   Vercel's bot suppression does not catch it. Expect it to dominate raw
   pageviews. Subtract it before quoting growth.
5. **A client-side pageview cap (PSY-1863, PR #1917) suppresses events past
   150 per browser per UTC day.** Where it is live, no browser can contribute
   more than 150 pageviews in a day, so per-visit fingerprints above that
   ceiling cannot appear and heavy-crawler pageview totals are floored rather
   than measured. It had NOT shipped to production when this script was written
   (2026-08-18), so check whether it deployed during this window before
   comparing against a snapshot from the other side of that change.
6. **Sections do not all cover an identical window.** Vercel reads `until`
   as end-of-day for totals and daily series, but as 01:00 on the `until` day
   for breakdowns by page, referrer, browser, OS, and country. This script
   compensates by sending the following day to the breakdown queries, which
   leaves them with a one-hour overhang past the window end. Each section
   records the window the API actually used; trust that line over the header
   when reconciling.
7. **Pages per visit is ambiguous on its own.** The Depth table under Google
   organic divides pageviews by visitors (visitor-days, per trap 1). A search
   visitor who leaves after one page may have been answered (a successful
   snack) or failed by the landing, and the figure cannot tell those apart,
   so it stays ambiguous until landings are honest in the first paint
   (`growth-and-return-2026-09.md`). Quote the google.com row. The
   all-traffic row is there as context only and includes crawlers: quote
   Google organic + GSC, never raw Vercel totals.

---

## Headline totals

**840 visitors · 840 pageviews** (raw, uncorrected).

Effective window: `2026-10-12T00:00:00.000Z → 2026-11-08T00:00:00.000Z`

## By referrer

Effective window: `2026-10-12T00:00:00.000Z → 2026-11-09T00:00:00.000Z`

| Referrer | Visitors | Pageviews |
| --- | ---: | ---: |
| _no data in this window_ | | |

## Top pages

**This table is the least complete thing in this document.** Vercel caps
`limit` at 100 and folds everything else into one "Others" row, and the
crawler above sweeps thousands of distinct long-tail paths, so the named rows
routinely account for under 1% of window pageviews. Read this as "which pages
rank", never as a distribution of traffic, and do not compute shares from it.

Effective window: `2026-10-12T00:00:00.000Z → 2026-11-09T00:00:00.000Z`

| Path | Visitors | Pageviews |
| --- | ---: | ---: |
| _no data in this window_ | | |

## Daily series

Effective window: `2026-10-12T00:00:00.000Z → 2026-11-08T00:00:00.000Z`

| Date | Visitors | Pageviews |
| --- | ---: | ---: |
| 2026-10-12 | 30 | 30 |
| 2026-10-13 | 30 | 30 |
| 2026-10-14 | 30 | 30 |
| 2026-10-15 | 30 | 30 |
| 2026-10-16 | 30 | 30 |
| 2026-10-17 | 30 | 30 |
| 2026-10-18 | 30 | 30 |
| 2026-10-19 | 30 | 30 |
| 2026-10-20 | 30 | 30 |
| 2026-10-21 | 30 | 30 |
| 2026-10-22 | 30 | 30 |
| 2026-10-23 | 30 | 30 |
| 2026-10-24 | 30 | 30 |
| 2026-10-25 | 30 | 30 |
| 2026-10-26 | 30 | 30 |
| 2026-10-27 | 30 | 30 |
| 2026-10-28 | 30 | 30 |
| 2026-10-29 | 30 | 30 |
| 2026-10-30 | 30 | 30 |
| 2026-10-31 | 30 | 30 |
| 2026-11-01 | 30 | 30 |
| 2026-11-02 | 30 | 30 |
| 2026-11-03 | 30 | 30 |
| 2026-11-04 | 30 | 30 |
| 2026-11-05 | 30 | 30 |
| 2026-11-06 | 30 | 30 |
| 2026-11-07 | 30 | 30 |
| 2026-11-08 | 30 | 30 |

## Google organic

**84 google.com-referred visitors**, summed from the daily
series below. The `google.com` row in the referrer table above is queried over
the slightly wider breakdown window, so the two can differ by any referral
landing in that one-hour overhang. Cite this figure with the daily series, not
against the referrer table.

Filter: `referrerHostname eq 'google.com'`

### Depth

Pages per visit is pageviews divided by visitors. The google.com rows sum the
daily series below, so numerator and denominator cover the same window; the
all-traffic rows are the raw headline totals. Read trap 7 before quoting
either.

| Cohort | Window | Visitors | Pageviews | Pages per visit |
| --- | --- | ---: | ---: | ---: |
| google.com | 2026-10-12 → 2026-11-08 | 84 | 84 | 1.00 |
| All traffic, raw (includes crawlers) | 2026-10-12 → 2026-11-08 | 840 | 840 | 1.00 |

Prior capture: none found alongside this file (no 28-day `traffic-snapshot-<since>_<until>.md` ending before 2026-11-08), so there is no prior figure.

### Daily

Effective window: `2026-10-12T00:00:00.000Z → 2026-11-08T00:00:00.000Z`

| Date | Visitors | Pageviews |
| --- | ---: | ---: |
| 2026-10-12 | 3 | 3 |
| 2026-10-13 | 3 | 3 |
| 2026-10-14 | 3 | 3 |
| 2026-10-15 | 3 | 3 |
| 2026-10-16 | 3 | 3 |
| 2026-10-17 | 3 | 3 |
| 2026-10-18 | 3 | 3 |
| 2026-10-19 | 3 | 3 |
| 2026-10-20 | 3 | 3 |
| 2026-10-21 | 3 | 3 |
| 2026-10-22 | 3 | 3 |
| 2026-10-23 | 3 | 3 |
| 2026-10-24 | 3 | 3 |
| 2026-10-25 | 3 | 3 |
| 2026-10-26 | 3 | 3 |
| 2026-10-27 | 3 | 3 |
| 2026-10-28 | 3 | 3 |
| 2026-10-29 | 3 | 3 |
| 2026-10-30 | 3 | 3 |
| 2026-10-31 | 3 | 3 |
| 2026-11-01 | 3 | 3 |
| 2026-11-02 | 3 | 3 |
| 2026-11-03 | 3 | 3 |
| 2026-11-04 | 3 | 3 |
| 2026-11-05 | 3 | 3 |
| 2026-11-06 | 3 | 3 |
| 2026-11-07 | 3 | 3 |
| 2026-11-08 | 3 | 3 |

### Landing pages

Effective window: `2026-10-12T00:00:00.000Z → 2026-11-09T00:00:00.000Z`

| Path | Visitors | Pageviews |
| --- | ---: | ---: |
| _no data in this window_ | | |

## Automation segments

Captured so trap 2 and trap 3 above stay checkable after the window expires.

### By browser

| Browser | Visitors | Pageviews |
| --- | ---: | ---: |
| _no data in this window_ | | |

### By OS

| OS | Visitors | Pageviews |
| --- | ---: | ---: |
| _no data in this window_ | | |

### By country

| Country | Visitors | Pageviews |
| --- | ---: | ---: |
| _no data in this window_ | | |

---

## Interpretation

_Fill this in by hand. The tables above are the durable machine-captured part;_
_what the numbers mean is not something the script can know. Record at minimum:_
_which segments were excluded as bots and why, which channels grew, and what_
_changed since the previous snapshot._

- **Depth:** _google.com pages per visit this window against the prior capture_
  _(Depth table under Google organic), and what moved it or did not._

## How this was captured

```bash
source ~/.zshrc   # provides VERCEL_API_KEY
scripts/traffic-snapshot.sh --since 2026-10-12 --until 2026-11-08
```

Google Search Console data (impressions, queries, CTR, position) is NOT in
this file: capture it with
`scripts/gsc-snapshot.sh --since 2026-10-12 --until 2026-11-08`, which writes
`gsc-snapshot-2026-10-12_2026-11-08.md` alongside this file. Both scripts
default their window end to today-3 (GSC data lag), so bare same-day paired
runs align; explicit dates are still preferred for reproducibility.
