---
name: psy-stage-verify
description: Check a page or a feature on STAGE (stage.psychichomily.com) as a visitor, the stage test user or the stage test admin, light and dark, desktop and phone, and keep the proof (screenshots, optional video, a facts file), with one committed driver instead of a throwaway script. Use when an agent must verify a user-facing change on stage, look at a signed-in or admin page (notifications, library, settings, the calendar panel, admin), run or write a feature-map entry, or attach stage evidence to a PR. Covers the driver's commands, the step vocabulary, the feature entry format, reading the evidence, publishing it on a release, redaction, the two test accounts, the 15-minute link rule and the Vercel bypass. Stage or a local dispatch stack only; never production.
---

# psy-stage-verify: look at stage like a visitor, a user and an admin

Stage only (or a local dispatch stack). Nothing here may be pointed at production: the driver refuses any other target, refuses any path that leaves the target, and aborts every request the page makes to a production host (`psychichomily.com`, `www.`, `api.` or any other subdomain except `stage.` and `stage.api.`).

## When to run a stage check

- After a user-facing PR merges and stage serves it: look at what the diff touched, as every role that sees it, and post the evidence on the PR.
- Before claiming a signed-in or admin surface works on stage (unit tests and a local stack do not prove it).
- When a feature has navigation state (a fragment, a list that opens, scroll): run its transitions (arrive, leave, Back, arrive again). Both late defects of the venue-alert work were on those transitions.

A stage run starts no local server, so it is light, but run one at a time. A run against a LOCAL stack is heavy: wrap it as `lockf -k /Users/mtrifilo/.claude/psy-heavy.lock nice -n 15 <command>`.

## Before the first run

From `frontend/` of your worktree:

```bash
test -d node_modules || lockf -k /Users/mtrifilo/.claude/psy-heavy.lock nice -n 15 bun install --frozen-lockfile
# The bypass lives in the owner's ~/.zshrc; agent shells must read it. Check its LENGTH only:
export VERCEL_PROTECTION_BYPASS="$(zsh -c 'source ~/.zshrc >/dev/null 2>&1; printf %s "$VERCEL_PROTECTION_BYPASS"')"
python3 -c "import os; print(len(os.environ.get('VERCEL_PROTECTION_BYPASS') or ''))"   # 32, never print the value
```

For `user` and `admin` the driver mints a sign-in link with `backend/cmd/stage-sign-in-link` (below). That needs the Railway CLI, which resolves the stage link from any worktree under the repo root (no `railway link` needed), and a `backend/` whose code matches the commit stage runs; pass another checkout's backend with `--backend-dir` if yours does not.

## The driver

One tool, `frontend/stage-verify/`, TypeScript run by Bun with the repo's Playwright. Each invocation launches its own browser and gives every run its own browser context, so parallel agents share nothing; give each run its own `--out` folder.

```bash
cd frontend
bun stage-verify/cli.ts shoot    --target stage --role visitor --path /venues/valley-bar-phoenix-az --out /abs/scratchpad/ev-1
bun stage-verify/cli.ts shoot    --target stage --role user --role visitor --path /library --path /settings --out /abs/scratchpad/ev-2
bun stage-verify/cli.ts steps    --target stage --role user --file /abs/scratchpad/flow.json --video --out /abs/scratchpad/ev-3
bun stage-verify/cli.ts entry    settings.account --target stage --out /abs/scratchpad/ev-4
bun stage-verify/cli.ts entry    admin.console --target stage --role user --out /abs/scratchpad/ev-5   # only the user refusal
bun stage-verify/cli.ts validate        # every feature entry against the format
bun stage-verify/cli.ts list            # entries, roles, seed
```

| Option | Meaning |
| --- | --- |
| `--target stage\|local` | Required. `local` reads `<worktree>/dispatch-stack/.env` (see Local stacks). |
| `--role` | `visitor`, `user`, `admin`; repeat for several. For `entry` it narrows the entry's roles. |
| `--out DIR` | Required for runs. Absolute, new or empty, outside every git checkout (use your scratchpad). |
| `--themes light,dark` / `--viewports 1440,390` | Narrow the matrix (default: both of each). |
| `--video` | A `.webm` per run. Review it before publishing (Redaction). |
| `--headed` | Visible browser with WebGL flags; `/atlas` needs it. |
| `--timeout-ms N` / `--deadline-s N` | Per step (default 10000) and whole command (default 900). |
| `--pace-ms N` | Minimum gap between page loads across the command (default 1500). Stage rate-limits bursts: its Sentry tunnel `/monitoring` answered 429 after about eight loads in a minute. |
| `--backend-dir DIR` | The `backend/` that mints stage links (default: this checkout's). |
| `--worktree DIR` | Whose dispatch stack is the local target (default: this checkout). |

Exit status: `0` every check passed, `1` a check or step failed, `2` refused (bad argument, forbidden target, missing bypass, sign-in failed or the account had the wrong admin flag). The last stdout line names the evidence folder; failing steps are listed above it.

## Steps: the vocabulary

Steps are a JSON array. Each object has an `action`; unknown or misspelt keys are errors, never ignored. Every step except `saveScroll` and `wait` takes an optional `timeoutMs` (100 to 60000).

| Action | Fields | Does |
| --- | --- | --- |
| `goto` | `path` | Load a site path (`/x?y#z`) on the target. No `//`, no backslash, no other origin. |
| `click` | `target` | Click one element (more than one match is an error; narrow it or add `nth`). |
| `type` | `target`, `text` | Fill a field. |
| `press` | `key`, optional `target` | A key such as `Escape`, `Enter`, `ArrowDown`, `Shift+Tab`. |
| `waitForText` | `text` | Wait until the text is visible. |
| `back` / `forward` | | Browser history; fails if the URL does not change. |
| `scroll` | one of `to: top\|bottom`, `y`, `target` | Scroll the window or bring an element into view. |
| `saveScroll` | `as` | Remember `scrollY` under a name. |
| `wait` | `ms` (50 to 10000) | A pause; prefer `expect`, which already waits. |
| `screenshot` | `name` | A viewport screenshot named `<role>-<phase>-<theme>-<width>-<name>.png`. |
| `expect` | `check` + fields below | An assertion, retried until it passes or times out. |

| `check` | Fields | Passes when |
| --- | --- | --- |
| `visible` | `target` | at least one match is visible |
| `absent` | `target` | no match is visible |
| `text` | `target` + one of `equals`, `contains`, `matches` | the single match's text fits |
| `attribute` | `target`, `name` + one of `equals`, `matches`, `missing: true` | the single match's attribute fits |
| `focused` | `target` | the focused element is one of the matches |
| `url` | any of `path`/`pathMatches`, `hash`/`hashMatches` | the current URL fits (`hash` includes `#`) |
| `count` | `target` + `equals`, or `min`/`max` | the number of matches fits |
| `scroll` | `equalsSaved` or `y`, optional `tolerance` (px, default 2) | `scrollY` is within tolerance |

A `target` has exactly one base selector: `role` (with optional `name`, `nameMatches`, `exact`), `text`, `textMatches`, `label`, `testId` or `css`. Add `within` (another target to look inside), `has` (keep matches that contain another target) or `nth` (0 is the first). Prefer role and name; `css` is the escape hatch. Patterns are JavaScript regular expressions and may not match the empty string.

Rules that keep a check from passing on nothing: a negative check (`absent`, or a `count` that allows 0) needs a positive check before it on the same page (after the last `goto`, `back` or `forward`); a `scroll` check against a saved value needs the `saveScroll` first; a positive check on a target that matches nothing fails. Every run also ends with invariants, kept apart from the steps in the facts: not challenged by the Vercel firewall, the page settled as the run's role, the last document answered 2xx, no page request carried the bypass header, the page never navigated to production, and the end screenshot was taken.

**Which session a page has.** The driver never reads signed-in state from the server's HTML or the first frame: a session may be resolved in the browser after hydration. After each run's first page load it waits (up to 15 s) for a settled signal: an enabled `User menu` button for `user` and `admin`, the `login / sign-up` link for a visitor (attached, so it works at 390 where the top bar hides the cluster). A missing signal fails the run's "settled" invariant with a message naming the signal. The choice of signal lives in one place, `frontend/stage-verify/sessionSignal.ts`; change it there when the product changes how it shows a session.

**Vercel firewall.** A document answered `429` with `x-vercel-mitigated: challenge` fails the run as "challenged by the Vercel firewall" and stops the command; nothing is retried. Report it to the owner with the facts file. Never change the user agent, spoof a browser or touch the firewall rules to get past it. The driver takes an `end` screenshot after the last step and a `failed-step-N` one when an action fails; steps may not use those names.

Bring an element into view before asserting on it when it only behaves on screen: animation loops (a canvas, the graph, the globe) stop when offscreen and read as "not moving". Use `{ "action": "scroll", "target": ... }` first.

## Feature entries

The feature map is data the driver runs: one file per feature in `frontend/stage-verify/features/<name>.json`. `validate` checks every file; the unit tests run it too.

| Field | Meaning |
| --- | --- |
| `name` | Stable id, `<area>.<feature>`, lower case (`notifications.venue-alert`). The file is `<name>.json`. |
| `title` | What a person would call the feature. |
| `roles` | Who sees it. Reach + checks run as each, in every theme and width. |
| `seed` | The seed scenario it needs on the target (`"venue-alert"`), or `null`. The driver does not seed; it prints `needs seed scenario ...` and records `needsSeed` in the facts. |
| `reach` | How a user gets there, as steps; starts with a `goto`. Click through the product where you can instead of jumping to a URL. |
| `checks` | What must be true once there; at least one positive `expect`. |
| `transitions` | Optional `[{ "name", "steps" }]`: navigation to exercise (arrive, leave, Back, arrive again). Each runs after `reach` in a fresh page, once, in the first theme and width. |
| `refusedFor` | Optional `[{ "roles", "steps" }]`: roles that must not get the feature and the steps that prove it (a visitor is sent to `/auth`; a user is told no). Each group starts with a `goto`. |
| `notes` | Free text for the next person. |

Example (`admin.console.json`, abridged):

```json
{
  "name": "admin.console",
  "title": "Admin console",
  "roles": ["admin"],
  "seed": null,
  "reach": [{ "action": "goto", "path": "/admin" }],
  "checks": [
    { "action": "expect", "check": "visible", "target": { "role": "heading", "name": "Admin Console", "exact": true } },
    { "action": "screenshot", "name": "console" }
  ],
  "refusedFor": [
    {
      "roles": ["user"],
      "steps": [
        { "action": "goto", "path": "/admin" },
        { "action": "expect", "check": "url", "path": "/", "timeoutMs": 15000 },
        { "action": "expect", "check": "absent", "target": { "role": "heading", "name": "Admin Console", "exact": true } }
      ]
    }
  ]
}
```

`notifications.venue-alert.json` shows transitions, `focused`, `attribute`, `saveScroll` and a scroll check on the home-line-to-inbox flow; it needs the `venue-alert` seed, so it fails on stage until that exists.

To write an entry: open the page with `shoot` first and read `landmarks` and the screenshot to choose targets; write the file; `validate`; run it with `entry`; read every screenshot.

## Reading the evidence

The `--out` folder holds `facts.json`, the screenshots and any videos. `facts.json` has `target`, `origin`, `entry`, `needsSeed`, `pass`, and one object per run (`role`, `phase`, `theme`, `viewport`) with:

- `documents`: each main-frame document loaded and its HTTP status; `finalUrl`; `title`;
- `landmarks`: each landmark's role, accessible name, visibility and text (cut at 1500 characters);
- `consoleErrors`: console errors and uncaught exceptions (headless pages without WebGL log map errors; that is the browser, not the page);
- `blockedProductionRequests`: production hosts the page tried to reach (aborted);
- `rateLimited`: host and path of every request answered 429, with a count. A note, not a failure: the run fails on a 429 only when the page's own document got it (the first invariant);
- `steps`: every step with `pass`, `fail` or `skipped` and a detail; `invariants`: the checks every run gets;
- `screenshots`, `addressesMasked` (how many address boxes were drawn), `video`, `error`.

Read every screenshot before relying on it: confirm it shows what its name says.

## Attaching evidence to a PR

Publish the files on a PUBLISHED GitHub release named `psy-<ticket>-stage-evidence` (never `--draft`: draft asset URLs 404 in PR markdown). `--latest=false` keeps it from being shown as the repository's latest release.

```bash
gh release create psy-{N}-stage-evidence --latest=false \
  --title "PSY-{N} stage evidence" --notes "Stage evidence for the PSY-{N} PR (redacted)." \
  /abs/scratchpad/ev-4/*.png /abs/scratchpad/ev-4/facts.json
curl -sI "https://github.com/<owner>/<repo>/releases/download/psy-{N}-stage-evidence/<file>.png" | head -1   # expect 302
```

Embed `https://github.com/<owner>/<repo>/releases/download/<tag>/<file>` URLs only (not the API URL from `gh release view`). Say in the PR which commit stage was serving. Keep the release after merge; the PR depends on it.

## Redaction: what must never be published

- The bypass value, a sign-in link or its token, a session cookie, a database URL, a signing key. The driver never prints them: the bypass goes into one request to `https://stage.psychichomily.com/robots.txt`; the link is read from a private scratch file that is deleted at once, used in a context that records nothing, and registered with the redactor; every string in the facts file and on stdout is redacted (registered secrets, credential-like query values, anything shaped like a JWT or an address).
- Any email address. The two accounts are the owner's mailbox; refer to them by role or tag. Every page the driver records carries a mask that covers addresses in text and form fields with grey boxes in screenshots and video; `addressesMasked` counts them.
- Before publishing, check: `grep -rlE "@[A-Za-z0-9-]+\.[A-Za-z]{2,}|eyJ[A-Za-z0-9_-]{20,}|protection-bypass=" <out>` prints nothing; you have read every PNG; for a video, extract frames (`ffmpeg -i x.webm -vf fps=2 /abs/frames/%03d.png`) and look at the ones on pages that show an account. If anything leaks, do not publish; if a link leaked anywhere, stop and report it so the owner can sign that account out everywhere.

## What stays with the owner

Real phones and tablets, a real Google sign-in, signed-in checks on production, reading the owner's mailbox beyond the test accounts' plus-addresses, and any judgement of taste. The driver emulates a 390 px phone in Chromium; it is not a device.

## The two accounts

| Role | Recognised by | Admin |
| --- | --- | --- |
| `admin` | the one admin-flagged account whose address ends with the `+psy-stage-admin@` tag | yes |
| `user` | the same mailbox as the admin account, with the `+psy-stage-user@` tag | no |

Both are plus-addresses of the owner's mailbox, so stage's emails to them reach the owner. Never write the full address anywhere (PR, ticket, comment, commit, screenshot); refer to an account by its role or tag. Agents may write test data on stage only through these two accounts.

The accounts live in stage's `users` table, so a stage-to-production data restore would copy them; whoever runs one decides what happens to them.

After signing in, the driver reads the profile and refuses to run if the account's admin flag does not match the role.

## Get a sign-in link by hand

The driver does this itself; by hand only when you must. From `backend/` in a checkout that matches the commit deployed on stage (the Railway CLI is linked to the project there). `--out` takes an absolute path; use your session scratchpad, never the checkout:

```bash
go run ./cmd/stage-sign-in-link --role user --dry-run                    # target and account, mints nothing
go run ./cmd/stage-sign-in-link --role user --out /abs/scratchpad/link.txt # mode-600 file
```

The command reads stage's signing key and database address from Railway at run time and keeps them in memory. It refuses unless Railway describes stage, the backend's database is the database it reads, and that database's host is not production's; it mints only for the two accounts above (verified, active, with the admin flag matching the role). `--stdout` exists for a human at a terminal; an agent never uses it, because tool output is kept in the transcript and the token carries the account's address.

**The link is a credential for 15 minutes.** It is not single-use: anyone holding it can sign in as that account, as many times as they like, until it expires, and each sign-in starts a full-length session that outlives the link. Never paste it into a PR, ticket, comment, chat or log, never print it in a transcript, and `rm` the file when done. If one leaks, stop and report it so the owner can sign that account out everywhere.

## The Vercel bypass

`stage.psychichomily.com` is behind Vercel protection. The bypass is exchanged for a cookie once, on the stage host only, and never attached as a header to every request (Playwright `extraHTTPHeaders` sends it to other hosts too). The driver loads exactly `https://stage.psychichomily.com/robots.txt` with the bypass and `x-vercel-set-bypass-cookie: true` added by a route that matches that URL alone, then refuses unless the only cookie set is host-only on the stage host. If you script outside the driver, do the same; do not log `page.url()` on the magic-link page (it holds the token). Under Bun, Playwright's `context.request` fails on a response that sets a cookie, which is why the driver does everything through the page.

## Local stacks

`--target local` reads `<worktree>/dispatch-stack/.env` written by `bash scripts/dispatch/stack-up.sh <worktree> --mode=isolated` (heavy: use the lock; never ports 3000, 8080 or 5433 by hand). Every URL in it must be on localhost. `visitor` works on an isolated or shared stack; `user` and `admin` need an isolated one: the driver looks up the seeded `e2e-user` and `e2e-admin` accounts in the stack's database and signs a link with the stack's known test secret. Tear the stack down with `stack-down.sh` afterwards.

## Not here yet

Seeding stage scenarios (the driver only reports `needs seed`), reading stage's emails, filling the feature map beyond the examples, a readable page generated from it, and the post-merge step in the dispatch skills are separate work in the Agent Stage Verification project; check Linear for their state.
