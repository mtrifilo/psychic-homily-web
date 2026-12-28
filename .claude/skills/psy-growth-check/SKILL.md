---
name: psy-growth-check
description: Read how Psychic Homily's growth, search traffic and real usage are doing, and whether the analytics can be trusted. Use when the user asks "how is growth trending", "how is usage looking", "check analytics", "are the numbers reliable", "why did search drop", "did the SEO work move anything" or "run the monthly read", and before and after a promote that touches indexing, sitemaps, limiters, the firewall or server rendering. Runs the Search Console and Vercel snapshots over one window, checks that our own bot protection is not blocking Google, separates people from bots, diagnoses a drop, then answers in plain numbers and writes a dated record.
argument-hint: "[--since YYYY-MM-DD --until YYYY-MM-DD]"
---

# psy-growth-check

Answer three questions, in this order, and lead the reply with them:

1. **Are real people coming, and is that rising or falling?**
2. **Are they doing anything** (coming back, saving, signing up)?
3. **Can the numbers be trusted this time?**

The audience is small: tens of real visits a week. Quote counts, not percentages, and call a change a trend only when two or more complete weeks agree.

## 0. Before anything

- **Read this file from origin/main.** The main checkout is often hundreds of commits behind and a session loads its stale copy: `git fetch -q origin main && git show origin/main:.claude/skills/psy-growth-check/SKILL.md`. Do the same for `references/`.
- **Read the last paragraph** of `project_growth_and_return.md` (auto-memory) and the newest `docs/research/growth-trends-*.md`. They hold the last figures and the checks owed.
- **Read the job log**, `docs/research/growth-read-job.log`. A scheduled job reads the accounts totals and captures the snapshots every Thursday, so this window may already exist. Failures and installation: `references/weekly-job.md`.

## 1. Run

```bash
REPO=/Users/mtrifilo/dev/psychic-homily-web; OUT=$REPO/docs/research
WT=$REPO/.claude/worktrees/growth-check-$(date +%Y%m%d)
git -C "$REPO" fetch -q origin && git -C "$REPO" worktree add --detach -q "$WT" origin/main
VC=<scratchpad>/vercel-cli; mkdir -p "$VC" && (cd "$VC" && npm init -y >/dev/null && npm i --silent vercel@latest)
export VERCEL_BIN=$VC/node_modules/.bin/vercel     # the CLI on PATH may be too old for `metrics` and `firewall`

# Two separate background commands: the snapshots take minutes, and each exit status matters.
zsh -lc "source ~/.zshrc >/dev/null 2>&1; bash '$WT/scripts/growth-read.sh' --out '$OUT'"
zsh -lc "source ~/.zshrc >/dev/null 2>&1; python3 -B '$WT/.claude/skills/psy-growth-check/health.py'"

git -C "$REPO" worktree remove "$WT"     # after the read
```

- `growth-read.sh` picks the window (four complete Monday weeks ending at least three days ago) and writes three docs. The read opens with the **weekly scorecard**: accounts, Google clicks, mobile impressions and iOS visitor-days, one row per complete week, then **What visitors did** (ticket links, music players, shares, calendar adds, Bandcamp or Spotify links) for the same weeks (`references/reading-the-docs.md`). By hand it never reads production: its accounts columns and visitor actions come from the newest `accounts-snapshot-<date>-totals.md` already in `--out`, or say "not read". Exit 3 means the read exists: use it. Exit 4 means the read was written but a snapshot doc, the accounts totals doc or its visitor actions table was refused; the read says which and why. Never pass `--force`; the docs carry hand-written analysis and exist only on this machine.
- **When a scheduled run is still owed for this window** (PSY-2692 needs unattended runs as proof), copy the previous window's docs and the newest accounts totals doc to a scratch directory and use that as `--out`, so the job finds nothing already written. Put analysis only in the dated record (step 5), never in the scratch docs: the job writes fresh ones. Once the log shows two unattended `outcome=wrote` runs, drop this workaround.
- `health.py` prints the checks of steps 2 to 4 and writes nothing. It reaches past the docs' window, up to today. It needs the gcloud credential, `VERCEL_API_KEY`, and a logged-in Vercel CLI (69 or newer). A section that prints NOT READ was not checked: say so in the reply.

## 2. Which numbers to believe

| Source | Believe it for | Never use it for |
| --- | --- | --- |
| Search Console clicks | Real people from Google. The best single measure. | The last 3 days |
| Search Console impressions, **mobile** | Reach among people | Desktop impressions alone: they can jump on a few pages with no clicks (Dec 11 to 14, 2026: desktop doubled, clicks flat) |
| Vercel, google.com with left-out segments removed | Cross-check: 0.9 to 1.5 times the clicks | Anything, when that ratio breaks |
| Vercel, **iOS** | The best trend for all real visits, search or not. Includes the owner's phone. | Absolute audience size |
| Vercel totals, desktop, Android | Bot weather | Growth, ever. Still mostly bots after Bot Protection: 2026-12-21 to 23 had 1,125 "visitors", 17 of them on iOS |
| PostHog (project 308106, the owner's Chrome) | What a visitor does, session by session | Traffic or audience size: only people who accept cookies appear. Look at the daily chart first: **bots can accept the cookie banner**: 82,500 "visitors" on Dec 8 to 10, 2026. "Filter test accounts" removed nothing on 2026-12-23, so the owner and test runs are in there; from the release that carries PSY-3002, browsers marked `?internal=1` and automated ones are not |
| Sentry | Health and errors | Audience. The backend's volume includes crawlers and uptime checks |
| Accounts snapshot | Sign-ups, active, engaged and returning accounts: the real activation answer. Also weekly totals of visitor actions, signed in or not (`visitor_action_counts`): actions, not people. The Thursday job's totals doc is there to use | A production read by hand without the owner's word, every time: the standing approval covers only the scheduled job (`references/deep-reads.md`) |

Dates that break comparisons: Search Console impressions were misreported from 2025-05-13 to 2026-04-27. Firewall challenge rules went live on 2026-12-12 and Bot Protection moved to Challenge on 2026-12-20 19:56 UTC, so Vercel totals and desktop figures do not compare across either.

## 3. Check that we did not do it to ourselves

Do this on every read, before explaining any change.

- **Googlebot:** `health.py` prints its requests per day by firewall action and by status. Any `challenge` or `deny`, or a WARNING line, is an emergency: tell the owner at once and give the way back (Bot Protection to Log). A lower request count alone is normal; its crawl comes in bursts.
- **People:** from the main checkout's `frontend/` (the linked project), `"$VERCEL_BIN" firewall traffic list --since 3d --action challenge`. Phone browsers near the top mean we are stopping visitors, which the owner has ruled out ("that is the whole point of this app").
- **Search Console, in the owner's Chrome:** manual actions, page indexing, crawl stats (`references/deep-reads.md`).

## 4. When something moved, find where

Work down this list and stop when one explains it. `health.py` prints the inputs for the first five.

1. **When exactly?** Use the daily series, not weekly sums. Compare that day with the release log, firewall changes and Google's updates.
2. **Mobile or desktop?** Mobile impressions falling is people. Desktop alone is often not.
3. **Fewer pages, or lower rank?** Pages shown falling while position holds means Google shows fewer of our pages. Position falling means it ranks them lower.
4. **Still indexed?** `health.py` inspects pages that stopped appearing. "Submitted and indexed" with a successful fetch rules out a technical block for the pages it inspected (32, spread over families), not for the rest.
5. **A Google update?** Take release dates from the update texts, not the entry's start.
6. **Which family?** The breadth tables. Upcoming shows shrink at year end, so compare with how many upcoming shows we list.

Say which causes are **ruled out**, which is **most likely**, and what would settle it. Do not credit or blame a promote until two weekly reads after it.

An absent field is not a mismatch: URL Inspection often omits `userCanonical`, so compare canonicals only where both are present.

## 5. Report and record

**The reply:** the three answers first, then one small table taken from the scorecard (sign-ups, active and returned accounts, clicks, mobile impressions, iOS visits; keep its words for figures that were not read), then what was ruled out, then at most three recommendations. No raw totals without the word "bots" beside them.

**The record:** `docs/research/growth-trends-<YYYY-MM-DD>.md` with the weekly table, what moved and why, promotes inside the window, and checks owed. Then append one dated paragraph to `project_growth_and_return.md` with only the figures that change a decision, and point `MEMORY.md`'s growth line at the new record. Offer the owner a Linear project update; post it only on their word: `linear project-update create bdfaf914-4acd-4e28-b5b6-55a8b62aacc2 --body-file <path> --health onTrack|atRisk|offTrack`.

## References, when needed

- `references/reading-the-docs.md`: every table in the three docs, its marks and its traps.
- `references/deep-reads.md`: the 600-URL index sample, Search Console screens, the accounts snapshot and who may run it.
- `references/weekly-job.md`: the Thursday job, its log, and what to do when it fails.

## Findings that have held

- Count pages shown per family before reading snippets: in October 2026 the fall was breadth, not click rate.
- A dated show page that ranks for a city search is a landing page that will die. That search belongs on the scene pages (PSY-2529).
- One page per visit from Google is normal here. The landing page does not carry the second click: a layout and linking question.
