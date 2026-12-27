# Deeper reads: index sample, Search Console UI, accounts

## Index state: the URL Inspection sample

`scripts/gsc-inspect-sample.sh` inspects 100 sitemap URLs per family through the URL Inspection API (quota 2,000 a day, so at most three runs a day; about 70 minutes for 600 URLs; results are kept on interrupt) and writes `gsc-inspect-<date>.md` plus `gsc-inspect-<date>/sample.tsv` and `raw/`. It needs the same gcloud credential as the snapshot, so it runs in the session that holds it.

- **Baseline:** `docs/research/gsc-inspect-2026-10-26.md` (207 of 600 indexed; upcoming shows 22 of 100; 23 to 36 per family "URL is unknown to Google").
- **Comparison:** re-inspect the baseline's URLs so membership churn does not masquerade as movement:
  ```bash
  bash "$WT/scripts/gsc-inspect-sample.sh" --sample "$OUT/gsc-inspect-2026-10-26/sample.tsv" --out "$OUT"
  ```
  Read the show families of an old sample as ageing URLs: within weeks every "upcoming-shows" URL in it is a past show, and once the sitemap diet drops past shows older than 30 days many leave the sitemap entirely, so a fall in that family's indexed count is ageing, not a regression. Set a new baseline (a fresh draw, no `--sample`) when the diet flags flip and at least quarterly, and say which baseline a comparison used.
- A fresh draw on the same UTC day as a comparison would claim the same `gsc-inspect-<date>` name; give it its own `--out` directory or run it another day.
- Timing: two weeks after a promote that changes indexing or crawling, and before the next such promote.

## Search Console UI reads that have no API

Read these in the owner's logged-in Chrome (the claude-in-chrome tools; one tab, close it after). Page indexing numbers go into the snapshot doc's "Page indexing (manual read)" section with the report's own "Last update" date, not the day you read it; the rest go into the record.

| Report | URL | Record |
| --- | --- | --- |
| Page indexing | `https://search.google.com/search-console/index?resource_id=sc-domain%3Apsychichomily.com` | Indexed, Not indexed, "Discovered, currently not indexed", "Crawled, currently not indexed", and the report's Last update date |
| Crawl stats | `https://search.google.com/search-console/settings/crawl-stats?resource_id=sc-domain%3Apsychichomily.com` | total requests, per host (`psychichomily.com`, `api.psychichomily.com`), by purpose (refresh versus discovery), by file type, by Googlebot type; drill into a host or file type for examples and the time chart |
| Enhancements | overview page, Enhancements block | Events valid and invalid counts |
| Manual actions and security | left nav | must be empty |

Search appearance by API (which rich results earn impressions), with the same credential the snapshot uses:

```bash
TOKEN="$(gcloud auth application-default print-access-token)"
curl -sS -H "Authorization: Bearer $TOKEN" -H "x-goog-user-project: psychic-homily" -H "Content-Type: application/json" \
  -X POST "https://searchconsole.googleapis.com/webmasters/v3/sites/sc-domain%3Apsychichomily.com/searchAnalytics/query" \
  -d '{"startDate":"<since>","endDate":"<until>","dimensions":["searchAppearance"],"rowLimit":50}'
```

Do not write the token into a file that outlives the command.

## Accounts (production database, read-only)

Search is half of growth; accounts are the other half. Do not take account numbers from the admin analytics endpoints or the admin dashboard: they count every `users` and `user_bookmarks` row, admin accounts included, and admin accounts hold almost all saves. Do not write account SQL by hand either; `scripts/accounts-snapshot.sh` asks the same questions every time.

**Start with what is already there.** The Thursday job writes `accounts-snapshot-<YYYY-MM-DD>-totals.md`, and the growth read's scorecard shows its weekly figures. That answers most questions without another read.

- **Totals mode (`--totals-only`)** leaves out the one table with a row per account; its query is not sent, so no account id is read.
- **Standing approval (owner, 2026-12-23):** the scheduled Thursday job may read production, read-only and totals only. Only `scripts/growth-read-job.sh` passes `--production --totals-only`. The approval does not cover a session, a dispatched agent, a read without `--totals-only`, or running the job early to get the figures.
- **Every other production read happens only on the owner's word, in the session that holds it.** Ask first, every read, and say whether it is the full read or totals only:
  ```bash
  cd /Users/mtrifilo/dev/psychic-homily-web && bash "$WT/scripts/accounts-snapshot.sh" --production --out "$OUT"
  ```
  Dispatched agents never run it with `--production`; they test with `--database-url-env NAME` against a local database they started.
- `--production` reads the `DATABASE_PUBLIC_URL` of the `Postgres` service in Railway's `production` environment, so run it from a directory the Railway CLI is linked from (the main checkout is; a new worktree is not), and check the target line it prints to stderr (project, environment, host, port and sslmode) before reading the doc. It refuses a session below sslmode `require` and a Railway answer that names another environment, but it cannot tell one Railway project from another unless `--expect-project psychic-homily` is passed, as the job does. Without it, if the project named is not this site's, discard the doc. The project is also written in the doc's Target line, and the growth read refuses a totals doc whose Target line names another one.
- The script header states its guarantees (read-only session, fixed SELECTs, no personal value selected, nothing secret printed). Never add a query by hand alongside it; change the script and its self-test instead.
- It writes `accounts-snapshot-<YYYY-MM-DD>.md`, or `-totals.md` in totals mode (UTC date of the read), and never overwrites one, so a second read the same day goes to another `--out` directory or waits a day.
- Every count is of rows that exist at the read: a deleted account is purged with its marks once its recovery window ends, and an unsaved or unfollowed mark is removed. A past month can therefore shrink between reads. Compare past months as survivors and read change from the newest months; the doc says the same.
- Read, in a full read: totals (non-admin, not deleted, verified, plus-addressed), accounts created per month, the 50 newest accounts with their show saves, follows, other marks and days with a mark, marks per month by action and entity type, and accounts with any mark per month; then what is recorded and since when, weekly sign-ups and activity, active and engaged accounts, returns after sign-up, calendar links, notifications, sign-up steps and weekly visitor actions (`visitor_action_counts`, the table under `<!-- visitor-actions-weekly v1 -->`; no split by page). `not_recorded` and `too_new` are never zeros. The admin table is scale only; never quote it as growth.
