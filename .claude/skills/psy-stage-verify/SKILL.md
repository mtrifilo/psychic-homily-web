---
name: psy-stage-verify
description: Check a page or a feature on STAGE (stage.psychichomily.com) as a visitor or one of the stage test accounts (user, user2, an unverified user, admin), light and dark, desktop and phone, and keep the proof (screenshots, optional video, a facts file), with one committed driver instead of a throwaway script. Use when an agent must verify a user-facing change on stage, run the stage check after a user-facing merge (post-merge) or the promote gate, seed test data on stage, look at a signed-in or admin page (notifications, library, settings, the calendar panel, admin), check what a person with an unverified address sees, run or write a feature-map entry, read stage's emails to the test accounts, create a test account or end its sessions, or attach stage evidence to a PR. Covers the driver's commands, the step vocabulary, the feature entry format and the generated feature map, which entries a change calls for, seeding, the post-merge procedure, reading the evidence, publishing it on a release, redaction, stage email, the test accounts and their create and revoke commands, the 15-minute link rule and the Vercel bypass. Stage or a local dispatch stack only; never production.
---

# psy-stage-verify: look at stage like a visitor, a user and an admin

Stage only (or a local dispatch stack). Nothing here may be pointed at production: the driver refuses any other target, refuses any path that leaves the target, makes production hosts (`psychichomily.com`, `www.`, `api.` and any other subdomain except `stage.` and `stage.api.`) unresolvable inside its browser, aborts any routed request to them, and fails the run if the page tries to navigate there.

## When to run a stage check

- After a user-facing PR merges and stage serves it: look at what the diff touched, as every role that sees it, and post the evidence on the PR (the batch PR, when it merged in a batch). One command does the looking (`post-merge`, see After a user-facing merge below).
- Before claiming a signed-in or admin surface works on stage (unit tests and a local stack do not prove it).
- When a feature has navigation state (a fragment, a list that opens, scroll): run its transitions (arrive, leave, Back, arrive again). Both late defects of the venue-alert work were on those transitions.

A stage run starts no local server, so it is light, but run one at a time. A run against a LOCAL stack is heavy: wrap it as `lockf -k /Users/mtrifilo/.claude/psy-heavy.lock nice -n 15 <command>`.

## Before the first run

From `frontend/` of your worktree:

```bash
test -d node_modules || lockf -k /Users/mtrifilo/.claude/psy-heavy.lock nice -n 15 bun install --frozen-lockfile
```

The bypass lives in the owner's `~/.zshrc`. An agent's environment does not carry over from one tool call to the next, so read it in the SAME command that runs the driver, and check it by length only, never print it:

```bash
VERCEL_PROTECTION_BYPASS="$(zsh -c 'source ~/.zshrc >/dev/null 2>&1; printf %s "$VERCEL_PROTECTION_BYPASS"')" \
  bun stage-verify/cli.ts shoot --target stage --role visitor --path /venues --out /abs/scratchpad/ev-1
zsh -c 'source ~/.zshrc >/dev/null 2>&1; printf %s "$VERCEL_PROTECTION_BYPASS"' | wc -c   # 32; prints only the length
```

The examples below leave that prefix out for brevity; every stage command needs it. The driver removes `DEBUG`, `DEBUG_FILE` and `PWDEBUG` from its environment before Playwright loads (and says so): Playwright's debug logs bypass the driver's redaction and would print the sign-in link and cookies.

For every signed-in role the driver mints a sign-in link with `backend/cmd/stage-sign-in-link` (below). That needs the Railway CLI, which resolves the stage link from any worktree under the repo root (no `railway link` needed), and a `backend/` whose code matches the commit stage runs; pass another checkout's backend with `--backend-dir` if yours does not.

## The driver

One tool, `frontend/stage-verify/`, TypeScript run by Bun with the repo's Playwright. Each invocation launches its own browser and gives every run its own browser context, so parallel agents share nothing; give each run its own `--out` folder.

```bash
cd frontend
bun stage-verify/cli.ts shoot    --target stage --role visitor --path /venues/valley-bar-phoenix-az --out /abs/scratchpad/ev-1
bun stage-verify/cli.ts shoot    --target stage --role user --role visitor --path /library --path /settings --out /abs/scratchpad/ev-2
bun stage-verify/cli.ts steps    --target stage --role user --file /abs/scratchpad/flow.json --video --out /abs/scratchpad/ev-3
bun stage-verify/cli.ts entry    settings.account --target stage --out /abs/scratchpad/ev-4
bun stage-verify/cli.ts entry    admin.console --target stage --role user --out /abs/scratchpad/ev-5   # only the user refusal
bun stage-verify/cli.ts entry    venues.alert-arrival --target stage --seed-result "$RESULT_LINE" --out /abs/scratchpad/ev-6
bun stage-verify/cli.ts validate        # every feature entry against the format
bun stage-verify/cli.ts list            # entries, roles, seed
bun stage-verify/cli.ts map [--check]   # write (or check) the generated feature map page
bun stage-verify/cli.ts affected frontend/app/x/page.tsx ...   # or --range A..B: entries to run, uncovered paths
bun stage-verify/cli.ts post-merge 2497 --out /abs/scratchpad/pm-2497   # the stage check after a merge
bun stage-verify/cli.ts promote-gate origin/production..origin/main     # merged user-facing PRs without one
bun stage-verify/cli.ts publish-check /abs/scratchpad/ev-4              # before publishing by hand: exits 1 if the facts show another location
```

| Option | Meaning |
| --- | --- |
| `--target stage\|local` | Required. `local` reads `<worktree>/dispatch-stack/.env` (see Local stacks). |
| `--role` | `visitor`, `user`, `admin`, `user2`, `unverified` (see The test accounts); repeat for several. For `entry` it narrows the entry's roles. |
| `--out DIR` | Required for runs. Absolute, new or empty, outside every git checkout (use your scratchpad). |
| `--themes light,dark` / `--viewports 1440,390` | Narrow the matrix (default: both of each). |
| `--video` | A `.webm` per run. Review it before publishing (Redaction). |
| `--headed` | Visible browser with WebGL flags (`--use-gl=angle`, `--enable-webgl`, `--ignore-gpu-blocklist`); a headless run launches without them. `/atlas` and any WebGL page need it. Another session reported on 2026-12-12 that a headless run had no WebGL2 at all (every canvas fell back to Canvas 2D) and that `--headed` worked on its first run on this machine; a headless run is still a check of the fallback. |
| `--timeout-ms N` / `--deadline-s N` | Per step (default 10000) and whole command (default 540, under a 10-minute foreground limit). When the deadline passes, every wait stops and the remaining steps and runs are recorded as skipped. For a large matrix, run the command in the background. |
| `--pace-ms N` | Minimum gap between page loads across the command (default 1500). Stage rate-limits bursts: its Sentry tunnel `/monitoring` answered 429 after about eight loads in a minute. |
| `--backend-dir DIR` | The `backend/` that mints stage links (default: this checkout's). |
| `--worktree DIR` | Whose dispatch stack is the local target (default: this checkout). |

Exit status: `0` every check passed; `1` a check, step or invariant failed, or the deadline passed; `2` nothing could be checked (refused: bad argument, forbidden target, missing bypass, sign-in failed, wrong admin flag; or challenged by the Vercel firewall); `3` the driver itself crashed. The last stdout line names the evidence folder; failing steps and invariants are listed above it. `facts.json` is rewritten after every run (`"finished": false` until the end), so a run that was killed still leaves a record.

`shoot` names each path's runs `p1-<slug>`, `p2-<slug>` in the order given, so two paths never share a file name; the driver also refuses to overwrite any screenshot.

## Steps: the vocabulary

Steps are a JSON array. Each object has an `action`; unknown or misspelt keys are errors, never ignored. Every step except `saveScroll` and `wait` takes an optional `timeoutMs` (100 to 60000).

| Action | Fields | Does |
| --- | --- | --- |
| `goto` | `path`, optional `status: 404` | Load a site path (`/x?y#z`) on the target. No `//`, no backslash, no other origin. `status: 404` is for a page whose right answer is 404: the step fails on any other status. |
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
| `noPageErrors` | | the page threw no uncaught exception since the run began (console errors do not count) |
| `text` | `target` + one of `equals`, `contains`, `matches` | the single match's text fits |
| `attribute` | `target`, `name` + one of `equals`, `matches`, `missing: true` | the single match's attribute fits |
| `focused` | `target` | the focused element is one of the matches |
| `url` | any of `path`/`pathMatches`, `hash`/`hashMatches` | the current URL fits (`hash` includes `#`) |
| `count` | `target` + `equals`, or `min`/`max` | the number of matches fits |
| `scroll` | `equalsSaved` or `y`, optional `tolerance` (px, default 2) | `scrollY` is within tolerance |

A `target` has exactly one base selector: `role` (with optional `name`, `nameMatches`, `exact`), `text`, `textMatches`, `label`, `testId` or `css`. Add `within` (another target to look inside), `has` (keep matches that contain another target) or `nth` (0 is the first). Prefer role and name; `css` is the escape hatch. Patterns are JavaScript regular expressions and may not match the empty string; text needs at least one visible character.

A `text` check reads the element's rendered text (Playwright's `innerText()`), so CSS counts: a label upper-cased by `text-transform` reads in capitals, and hidden descendants do not count. The facts file's landmark text is read the same way.

A `screenshot` is the viewport as it stands, so one taken right after a `click` shows wherever the click left the page. To show one element, bring it into view first (`{ "action": "scroll", "target": ... }`), then take the screenshot.

Checks come in three kinds. **Positive** checks prove an element you meant is there: `visible`, `text`, `attribute`, `focused`, a `count` that needs a match. **Negative** checks prove something is absent (`absent`, `noPageErrors`, a `count` that allows 0), which a blank page also satisfies. **Neutral** checks (`url`, `scroll`) hold the moment a navigation starts, before anything renders, so they prove no content.

Rules that keep a check from passing on nothing:
- a negative check needs a positive check before it on the same page, that is since the last `goto`, `back`, `forward`, `click`, `press` or `type`;
- a negative check passes only after the absence has held for 1 s (capped at half its timeout): "gone" during a transition is not gone;
- a `scroll` check against a saved value needs the `saveScroll` first, and fails if the page had not scrolled when it was saved (a saved 0 matches any page at the top);
- a positive check on a target that matches nothing fails.

Every run also ends with invariants, kept apart from the steps in the facts: not challenged by the Vercel firewall; the page settled as the run's role; the last full page load answered 2xx (404 when that load was a `goto` with `status: 404`); no client-side navigation the page made answered an error (link prefetches and 429s do not count); no page request carried the bypass header; the page never navigated to production; the page placed the visitor nowhere but the test location; the end screenshot was taken.

**Which session a page has.** The driver never reads signed-in state from the server's HTML or the first frame: a session may be resolved in the browser after hydration. After each run's first page load it waits (up to 15 s) for a settled signal: an enabled `User menu` button for every signed-in role, the `login / sign-up` link for a visitor (attached, so it works at 390 where the top bar hides the cluster). A missing signal fails the run's "settled" invariant with a message naming the signal. The choice of signal lives in one place, `frontend/stage-verify/sessionSignal.ts`; change it there when the product changes how it shows a session.

**Vercel firewall.** A document answered `429` with `x-vercel-mitigated: challenge` fails the run as "challenged by the Vercel firewall" and stops the command (exit 2); nothing is retried. Report it to the owner with the facts file. Never change the user agent, spoof a browser or touch the firewall rules to get past it.

The driver takes an `end` screenshot after the last step and a `failed-step-N` one when an action fails; steps may not use those names.

**Location.** Every run is at one fixed test location, Tucson, AZ (the city of the seeded test venue), never where the computer is. The driver answers the app's location read (`/api/geo`) itself, in the sign-in browser too, and fixes the browser's time zone and language to match, so the city chip, the "from your location" line, headings, the shows listed, links and saved state all follow the test place. While stage lists an upcoming Tucson show (the standing seed provides them), a page therefore opens on Tucson for a visitor, and for an account with no favourite city; with none listed, no location default applies. To look at another city, name it in the path (`/shows?cities=...`). The answer carries no coordinates, so `/atlas` opens on its default view, and the nearest-city fallback cannot be checked with this driver. After every step and around every screenshot the driver reads the page's "from your location" lines and the location answer the app holds for the session. If either is another place, the run keeps no screenshot of that page and no video, fails the invariant "the page placed the visitor nowhere but the test location" and records `strayPlace: true`. The place and the rules are in `frontend/stage-verify/testLocation.ts`.

**Cookie consent.** The driver stores a "Reject All" consent record before each page loads, so the banner stays out of the evidence and analytics stay off. The banner itself therefore cannot be checked with this driver. `consentBannerSuppressed: false` in the facts means the app discarded the record (a consent version the checkout does not know), so the banner may show in the screenshots.

Bring an element into view before asserting on it when it only behaves on screen: animation loops (a canvas, the graph, the globe) stop when offscreen and read as "not moving". Use `{ "action": "scroll", "target": ... }` first.

## Feature entries

The feature map is data the driver runs: one file per feature in `frontend/stage-verify/features/<name>.json`. `validate` checks every file; the unit tests run it too.

| Field | Meaning |
| --- | --- |
| `name` | Stable id, `<area>.<feature>`, lower case (`notifications.venue-alert`). The file is `<name>.json`. |
| `title` | What a person would call the feature. |
| `roles` | Who sees it. Reach + checks run as each, in every theme and width. |
| `seed` | The seed scenario it needs on the target (`"venue-alert"`, `"saved-shows"`), or `null`. `entry` does not seed; it prints `needs seed scenario ...` and records `needsSeed` in the facts (`post-merge` seeds, see below). Scenarios are written by `backend/cmd/stage-seed` (see Seed data on stage). Any string of the steps may name a value of the scenario's result line as `{seed.<key>}` (`venue-alert`: `instance`, `venue_id`, `venue_slug`, `day`, `listed`; `saved-shows`: `instance`, `venue_id`, `venue_slug`, `saved`, `other_saves`), so the entry follows whichever instance and day were seeded; such an entry runs only with `--seed-result "<the confirmed result line>"` and refuses without it. |
| `covers` | Repository paths whose change this entry checks, as globs (`frontend/features/venues/**`; `**` spans folders, `*` stays in one, `{a,b}` is a choice), each under `frontend/` or `backend/`. `affected` and `post-merge` run the entry when a user-facing path it covers changes. A unit test fails when a glob matches no file. |
| `viewports` | Optional: the widths the feature exists at, when not both (`[1440]` for the bell, which a phone does not show). |
| `reach` | How a user gets there, as steps; starts with a `goto`. Click through the product where you can instead of jumping to a URL. |
| `checks` | What must be true once there; at least one positive `expect`. |
| `transitions` | Optional `[{ "name", "viewport"?, "steps" }]`: navigation to exercise (arrive, leave, Back, arrive again). Each runs after `reach` in a fresh page, once, in the first theme, at its `viewport` (1440 or 390) if it names one, else the first width. Name the width when the steps use chrome shown only there (the desktop Primary navigation, the phone tab bar). |
| `refusedFor` | Optional `[{ "roles", "viewport"?, "steps" }]`: roles that must not get the feature and the steps that prove it (a visitor is sent to `/auth`; a user is told no). Each group starts with a `goto`. |
| `notes` | Free text for the next person. |

Reach + checks, each transition and each refusal group must end with a positive check after their last `goto`, `back`, `forward`, `click`, `press` or `type`, so the page they end on is proven, not just its URL.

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
        { "action": "expect", "check": "visible", "target": { "role": "main" } },
        { "action": "expect", "check": "absent", "target": { "role": "heading", "name": "Admin Console", "exact": true } }
      ]
    }
  ]
}
```

`notifications.venue-alert.json` shows transitions (one at 1440, one at 390), `focused`, `attribute`, `saveScroll`, a scroll check and `{seed.instance}` on the home-line-to-inbox flow; it runs with the `venue-alert` result line.

To write an entry: open the page with `shoot` first and read `landmarks` and the screenshot to choose targets; write the file with its `covers`; `validate`; run it with `entry`; read every screenshot; run `map` and commit the page with the entry. An entry must fail when its feature breaks: name the breakage it catches in the PR. An entry never clicks a control that writes (a save, mark read, a link inside an inbox row, which marks it read, or anything that makes a calendar link); reach the state through the seed instead.

## The feature map page

`.claude/skills/psy-stage-verify/feature-map.md` is generated from the entries by `bun stage-verify/cli.ts map`: every feature by area, how a user reaches it, the roles, the seed, what is checked, the transitions, what it covers, and the user-facing path rule. Never edit it by hand; a unit test (and `map --check`) fails while it differs from the entries.

## Which entries a change calls for

`affected` takes repository-relative changed paths, or `--range A..B` (every path any commit in the range touched; a rename counts as its old and its new path, a deletion counts), and prints the entries to run with the paths each covers, then every user-facing changed path no entry covers, then how many paths are not user-facing. Only user-facing paths select entries, so a change to tests alone runs nothing; a path two entries cover runs both.

A path is user-facing when it matches `frontend/app/**`, `frontend/features/**`, `frontend/components/**`, `frontend/lib/**` (shared hooks, utilities and API clients), `backend/internal/api/handlers/**`, `backend/internal/api/routes/**`, `backend/internal/services/contracts/**`, `backend/internal/services/notification/**` (every alert and digest email, and the inbox rows the API returns) or `backend/internal/services/auth/email_outbox.go`, and is not a test, test helper or fixture, test data, generated mock or story. The rule is `USER_FACING` in `frontend/stage-verify/coverage.ts`; the feature map page prints it with what is deliberately left out. An entry covers a `frontend/lib` module only when one of its checks asserts something that module produces (a fragment arrival, the sign-in gate opening or refusing, a date or line of copy the check counts or reads), not merely because a page the entry visits imports it. App-wide plumbing such as the API client, the query client and the auth context is therefore covered by no entry, and most of `frontend/lib` reports as uncovered (PARTIAL after merge) until someone checks it by hand or an entry is written for it.

An uncovered user-facing path means nobody has written down how a user reaches what it changed: check it by hand with `shoot` or `steps`, and add an entry (or a `covers` glob) in the same or a follow-up PR.

## Seed data on stage

`backend/cmd/stage-seed` writes named, repeatable scenarios to stage for the test accounts. Run it from `backend/` in a checkout that contains it (main), with the Railway CLI available. Without `--confirm`, every run is a dry run: it prints the plan and writes nothing.

```bash
# Put a venue alert on stage for the test user (11 upcoming shows; add flags as needed)
go run ./cmd/stage-seed venue-alert                                   # dry run: prints the plan
go run ./cmd/stage-seed venue-alert --confirm
go run ./cmd/stage-seed venue-alert --cancelled --moved --past --confirm
go run ./cmd/stage-seed venue-alert --over-cap --confirm             # 101 shows, one over the row's list cap
go run ./cmd/stage-seed venue-alert --day 2026-12-10 --shows 4 --confirm   # day: today or up to 13 days back

# Saved shows for the library and the calendar panel
go run ./cmd/stage-seed saved-shows --confirm                         # 5 shows, one a week from today+3
go run ./cmd/stage-seed saved-shows --count 8 --from 2026-12-20 --confirm  # from: today to 60 days ahead

# Your own independent set (leaves instance a alone), then remove it
go run ./cmd/stage-seed venue-alert --instance b --confirm
go run ./cmd/stage-seed clean --instance b --confirm
```

- **Naming a scenario.** An entry names a scenario by its command name, `"seed": "venue-alert"` or `"seed": "saved-shows"`. The default instance is `a`, the standing one. The driver knows the scenarios and their result keys from `SEED_KEYS` in `frontend/stage-verify/seedValues.ts`; a new stage-seed scenario, or a renamed result key, must be added there too, and `validate` rejects any other seed name (`post-merge` passes it to stage-seed with `--confirm`).
- **The result line.** Each run ends with one line to read instead of prose; pass the confirmed one to `entry --seed-result`:
  ```
  result scenario=venue-alert instance=a dry_run=false venue_id=168 venue_slug=psy-stage-test-venue-a-tucson-az day=2026-12-12 listed=1519,1506,...
  result scenario=saved-shows instance=a dry_run=false venue_id=168 venue_slug=... saved=1520,... other_saves=0
  ```
- **Re-running.** Re-running a scenario puts it back exactly: drifted rows are restored, and the alert is unread again. Running it with different flags (or on another day, since `--day` defaults to today) converges to the new state.
- **Where to look.** Sign in as the test user. The alert is in the bell and on `/notifications`. The venue page is `/venues/<venue_slug>`, and with the alert-day fragment `/venues/<venue_slug>#added-<day>`. The test venue and artists are unverified and named `PSY Stage Test ...`. The `venue-alert` scenario's upcoming shows have no title, as real listings do not, so each reads as the test artist on its bill; find a seeded show by `data_source = 'stage_seed'`, never by its title. The rows appear in stage's show lists for Tucson, and never in the venue directory or on scene pages. Every instance's rows belong to the same test user, so the inbox and the library show all seeded instances at once; entries pick their own by `{seed.instance}`.
- **When clean refuses.** `clean` refuses and deletes nothing if anything it did not create points at its rows, for example a follow added by hand as another account; the message names the table, so remove that row first. A clean can also roll back if a row naming a test row was written while it ran; run it again. `venue-alert` owns all alert state of its instance's main venue, so another scenario must not write the batch or alerts there.
- **Before a stage-to-production database restore**, every seeded row must be gone (a restore would copy them to production, where `stage-seed` cannot reach): `go run ./cmd/stage-seed clean --all` (dry run) must print `clean: no tool rows in scope`. The full gate belongs to `psy-deploy-prod`'s restore section.

## After a user-facing merge: the post-merge stage check

The owner's rule (2026-12-06): after EACH user-facing merge, once stage serves the merged code, the orchestrator verifies the affected features on stage as visitor and as signed-in user and posts screenshots and findings on the pull request. A promote lists any merged pull request that lacks this evidence. "User-facing" is the path rule above.

**A pull request that merged in a batch:** for now, use the batch pull request's number below, not its own; `post-merge` and the promote gate do not know the ones inside.

From `frontend/` of a checkout that contains the merge (your own worktree at `origin/main`, or the main checkout, which the batch script brings up to date; deps installed), with the bypass read in the same command (Before the first run). The entries, the path rule and `stage-seed` are read from this checkout, so the command refuses one that does not contain the merge. It writes to stage (it seeds), so run it in the background with output to a log; it waits up to `--wait-min` minutes and then runs several entries:

```bash
VERCEL_PROTECTION_BYPASS="$(zsh -c 'source ~/.zshrc >/dev/null 2>&1; printf %s "$VERCEL_PROTECTION_BYPASS"')" \
  bun stage-verify/cli.ts post-merge 2497 --out /abs/scratchpad/pm-2497 > /abs/scratchpad/pm-2497.log 2>&1
```

What it does, in order:
1. Reads the pull request with `gh` (it must be merged), fetches main, refuses unless this checkout contains the merge commit, and diffs the pull request's own merge commit against its first parent, so for a pull request merged in a batch only its own paths count. With no user-facing path it says so and exits 0: no check is needed.
2. Picks the entries that cover the user-facing paths, and lists the paths none covers. When no entry covers any of them it stops with exit 1 and writes no comment: check the change by hand with `shoot` or `steps`, write the comment yourself under the heading (below), and add an entry that covers it.
3. Waits until stage serves the merge or a later commit on main's first-parent line (for a pull request in a batch: the batch's merge or a later commit, since stage never deploys a merge inside a batch; the log and the comment name the batch), on each side the pull request changed (backend paths: the backend; frontend paths: the frontend), polling every `--poll-s` seconds (default 30) for up to `--wait-min` minutes (default 30). The backend's commit is the newest SUCCESS deployment of Railway service `passionate-art` in environment `stage` (`railway deployment list --json`). The frontend's is the deployment `vercel inspect stage.psychichomily.com` names, matched by its host to the GitHub deployment Vercel recorded for one of main's commits since the merge. A redeploy of an older commit, a deploy of a branch, or a failed build that left an older deployment live does not count. A CLI error during a poll counts as "not served yet"; five in a row end the command (exit 2). If stage never serves it, the command exits 2 having seeded and run nothing; read the log's last `stage:` line and the deployment's build log.
4. Takes a lock on the seed instance (a second `post-merge` on the same instance refuses until the first ends), then seeds each scenario those entries need with `stage-seed <scenario> --instance <instance> --confirm` (default `--instance a`, which re-seeds the standing instance for today), and passes each confirmed result line to the entries that need it.
5. Runs each entry, in its own process, as all its roles (light and dark, 1440 and 390, transitions, refusals) into `<out>/entries/<name>/`. An entry that has not finished after 12 minutes is stopped (SIGTERM, so it records its partial facts and closes its browser; SIGKILL only if it is still running 20 s later) and recorded as failed with the runs it finished, and the next one runs.
6. Cleans the instance afterwards when it is not `a` (unless `--keep-seed`), also when the command is interrupted with SIGINT or SIGTERM.
7. Copies the facts files and the screenshots of runs that passed into `<out>/publish/` (names `<entry, dots as dashes>--<file>`, for example `venues-alert-arrival--visitor-checks-light-1440-new-tags.png`); a failed run's screenshots stay in `<out>/entries/` only, since a failed check may have stopped on a page it exists to rule out. It writes `<out>/comment.md`, prints the comment, and prints the two commands below. It publishes nothing and posts nothing. If any facts file shows a location other than the test one (the `publish-check` rule, see Redaction), it stops instead: it deletes `<out>/publish/`, writes no comment and exits 1; publish nothing from that folder.

Exit: `0` every entry passed and every changed user-facing path is covered; `1` an entry failed or did not run, the evidence shows a location other than the test one, a changed user-facing path has no entry (PARTIAL), or no entry covers the change; `2` nothing could be checked (refused, a CLI failing, or stage never served the merge).

Then, by hand, in this order:
1. Read every PNG in `<out>/publish/` and run the Redaction checks below on that folder. Write down what you saw that the checks do not say (a layout fault, a wrong word). Read a failed run's screenshots in `<out>/entries/` too, and say in the comment what failed.
2. Check every path the comment lists as not covered, by hand (`shoot` or `steps`, as each role that sees it), add what you saw to `<out>/comment.md` under the result line, and change `Result: **PARTIAL**` to `**PASS**` or `**FAIL**` to match what you found.
3. Publish the evidence: `gh release create pr-<N>-stage-check --latest=false --title "PR #<N> stage check" --notes "Stage check after merge for #<N> (redacted)." <out>/publish/*` (a PUBLISHED release, never `--draft`).
4. Post it: `gh pr comment <N> --body-file <out>/comment.md`.

The comment's first line is exactly `## Stage check after merge`, and it has a line that starts `Result: **PASS**`, `Result: **PARTIAL**` (every entry passed; some changed user-facing paths are not checked yet) or `Result: **FAIL**`; the promote gate reads that line. A comment written by hand uses the same heading (a date after it in parentheses is fine), says what was checked, as which role, against which commit, with the screenshots, and has the same result line. One without it shows at the gate as "by hand (no result line)".

**Batches.** Several pull requests can reach main as one merge. Give `post-merge` the number of the pull request, not of the batch, and post its comment there; a comment on the batch's pull request counts for every pull request in it that has none of its own. Both commands recognise a batch by its history, not by its branch name: the first commit on the merged branch's own line is a `Merge pull request #N` merge. A pull request's branch starts with its own work, so one with main or a stacked pull request merged into it is still one pull request. The rule is `broughtInBy` in `frontend/stage-verify/repo.ts`.

**The promote gate.** `bun stage-verify/cli.ts promote-gate origin/production..<sha>` (after `git fetch origin main production`) lists every pull request merged on the range's first-parent line, whether it is user-facing, and what its newest stage check comment says (PASS, PARTIAL, FAIL, by hand, or NONE), counting only comments from the repository's owner, members or collaborators. A batch is listed as the pull requests inside it, each marked `[batch #N]`; one with no stage check of its own takes the one on the batch's pull request, shown as `PASS on batch #N`, and a FAIL or PARTIAL on the batch is reported even when every pull request in it has its own check. Then it lists the user-facing pull requests lacking a stage check, those whose check reported FAIL or PARTIAL, any first-parent commit that names no pull request, and any commit in a batch that belongs to none (a conflict fix). It exits 0 either way: it informs the promote, it does not block it. Run it in the promote's preflight (`psy-deploy-prod`) and verify the listed pull requests, or tell the owner which are unverified or failed.

## Reading the evidence

The `--out` folder holds `facts.json`, the screenshots and any videos. `facts.json` has `target`, `origin`, `entry`, `needsSeed`, `pass`, `finished`, `firewallChallenged`, and one object per run (`role`, `phase`, `theme`, `viewport`) with:

- `documents`: each main-frame document loaded and its HTTP status; `finalUrl`; `title`;
- `landmarks`: each landmark's role, accessible name, visibility and text (cut at 1500 characters, after redaction);
- `consoleErrors`: console errors and uncaught exceptions (headless pages without WebGL log map errors; that is the browser, not the page);
- `blockedProductionRequests`: production hosts any request named, redirect hops included (none of them loaded);
- `rateLimited`: host and path of every request answered 429, with a count. A note, not a failure: the run fails on a 429 only when the page's own document got it;
- `consentBannerSuppressed`: see Cookie consent above;
- `strayPlace`: true when a page placed the visitor anywhere but the test location (see Location above); `testLocation`, beside `target`, names that place;
- `steps`: every step with `pass`, `fail` or `skipped` and a detail; `invariants`: the checks every run gets;
- `screenshots`, `addressesMasked` (how many address boxes the in-page mask drew), `video`, `error`.

Read every screenshot before relying on it: confirm it shows what its name says.

## Attaching evidence to a PR

Publish the files on a PUBLISHED GitHub release named `psy-<ticket>-stage-evidence` (never `--draft`: draft asset URLs 404 in PR markdown). `--latest=false` keeps it from being shown as the repository's latest release.

```bash
(cd frontend && bun stage-verify/cli.ts publish-check /abs/scratchpad/ev-4) && \
gh release create psy-{N}-stage-evidence --latest=false \
  --title "PSY-{N} stage evidence" --notes "Stage evidence for the PSY-{N} PR (redacted)." \
  /abs/scratchpad/ev-4/*.png /abs/scratchpad/ev-4/facts.json
curl -sI "https://github.com/<owner>/<repo>/releases/download/psy-{N}-stage-evidence/<file>.png" | head -1   # expect 302
```

Embed `https://github.com/<owner>/<repo>/releases/download/<tag>/<file>` URLs only (not the API URL from `gh release view`). Say in the PR which commit stage was serving. Keep the release after merge; the PR depends on it.

## Redaction: what must never be published

- The bypass value, a sign-in link or its token, a session cookie, a database URL, a signing key. The driver never prints them: the bypass goes into one request to `https://stage.psychichomily.com/robots.txt` (see The Vercel bypass); the link is read from a private scratch file that is deleted at once, used in a context that records nothing, and registered with the redactor; every string in the facts file and on stdout is redacted (registered secrets, addresses in plain, `%40` or HTML-entity form, credential-like query values, anything shaped like a JWT).
- Any email address. The test accounts are the owner's mailbox; refer to them by role or tag. Every page the driver records carries a mask that covers addresses in text and form fields with grey boxes, redrawn every frame while anything animates; each screenshot also finishes animations first and adds Playwright's own mask over every element whose text holds an address.
- A private calendar address (`/feeds/<key>/saved-shows.ics`, `webcal://` with it, or a Google or Outlook subscribe link carrying it percent-encoded; the key is `phcal_` and 64 hex characters): anyone holding it reads the account's saved shows and follows. The redactor replaces the key in text with `<key>` in every one of those forms; a screenshot of a card or panel showing an address cannot be redacted, so never publish one (the stage test user had no calendar link on 2026-12-12, and no entry makes one).
- Where the computer is. The driver fixes the location (see Location), so there is nothing to mask, but run `bun stage-verify/cli.ts publish-check <folder>` on the exact folder you publish; `post-merge` runs it by itself. It reads the facts, not the pictures: it refuses a folder with no facts file, an unreadable one or one with no run, any other file or folder that no run in the facts recorded (a merged folder keeps each run's names under one `<prefix>--`, as `post-merge` writes them), facts not made at the test location (an older checkout's, which may show the real place in chips, headings and links: take that evidence again), a run flagged `strayPlace`, and any "from your location" line that names another place. A Vercel request id (`abc1::...`, on Vercel's own error pages) names the nearest edge region; the redactor replaces it in text, so do not publish a picture of such a page.
- Before publishing, check: `grep -rlE "@[A-Za-z0-9-]+\.[A-Za-z]{2,}|%40|eyJ[A-Za-z0-9_-]{20,}|protection-bypass=|/feeds/[A-Za-z0-9_-]{8,}|phcal_[0-9a-f]{8,}" <out>` prints nothing; you have read every PNG; for a video, look at EVERY frame on pages that show an account (`ffmpeg -i x.webm -vf "crop=W:H:X:Y,tile=3x10" -frames:v 1 /abs/sheet.png` on the region that holds the address; sampling at a lower rate can miss a frame). If anything leaks, do not publish; if a link leaked anywhere, stop and report it to the owner, and run `revoke` for that account as The test accounts describes.

## What stays with the owner

Real phones and tablets, a real Google sign-in, signed-in checks on production, reading the owner's mailbox beyond the test accounts' plus-addresses, and any judgement of taste. The driver emulates a 390 px phone in Chromium; it is not a device.

## The test accounts

| Role | Recognised by | Admin | Address must be | Made by |
| --- | --- | --- | --- | --- |
| `admin` | the one admin-flagged account whose address ends with the `+psy-stage-admin@` tag (the anchor) | yes | verified | hand |
| `user` | the anchor's mailbox with the `+psy-stage-user@` tag | no | verified | hand |
| `user2` | the anchor's mailbox with the `+psy-stage-user2@` tag | no | verified | `create` |
| `unverified` | the anchor's mailbox with the `+psy-stage-unverified@` tag | no | **unverified** | `create` |

All four are plus-addresses of the owner's mailbox, so stage's emails to them reach the owner. Never write the full address anywhere (PR, ticket, comment, commit, screenshot); refer to an account by its role or tag. Agents may write test data on stage only through these accounts. The rules live in one table, `testAccounts` in `backend/internal/stageguard/accounts.go`; the driver's copy of the admin, verified and creatable columns is `ROLE_ACCOUNTS` in `frontend/stage-verify/signin.ts`, and a driver test fails when the two differ.

What each is for: `user2` is a second ordinary person, for a flow where one person's action reaches another (a reply, a follow, a notification someone else caused). `unverified` shows what a signed-in person whose address is not verified sees (the Settings badge, the submission gate); `settings.account-unverified` is its entry. A sign-in link does not verify an address (the magic-link handler never writes `email_verified`; only the verification confirm does), so signing in as `unverified` keeps it unverified.

Tier: stage's test accounts are `new_user` (the accounts `create` registers get the default tier, and `user` and `admin` were `new_user` on 2026-12-13), so a comment or reply posted by `user`, `user2` or `unverified` waits in moderation and notifies no one; `admin`'s posts are visible and notify at once, because the admin flag skips moderation. A local stack's seeded `user` and `user2` (`e2e-user`, `e2e-user-1`) are `contributor`, so the same flow behaves differently there. Check a flow that one account's post drives against that before reporting a defect. Rows `user2` or `unverified` leave on `stage-seed` rows (a follow, a save, a reply on a seeded show or venue) make `stage-seed clean` refuse, because it owns only `user` and `admin` rows; undo them through the product first.

The accounts live in stage's `users` table, so a stage-to-production data restore would copy them; whoever runs one decides what happens to them.

After signing in, the driver reads the profile and refuses to run if the account's admin flag or verified state does not match the role.

### Create an account: `create`

From `backend/`, like the sign-in command. A dry run unless `--confirm`; it never touches `user` or `admin` and never sets the admin flag.

```bash
go run ./cmd/stage-sign-in-link create --role user2                 # dry run: says what it would do
go run ./cmd/stage-sign-in-link create --role user2 --confirm
go run ./cmd/stage-sign-in-link create --role unverified --confirm
```

- No account yet: it signs one up through stage's own `POST https://stage.api.psychichomily.com/auth/register` (a random password that is never kept, the adult date-of-birth fixture, this checkout's terms and privacy versions), so the account is unverified and stage emails it a verification link. The account signs in only by link.
- `unverified` with a verified address (someone followed its email, or a test verified it): `--confirm` sets `email_verified` back to false in one guarded single-row update. The driver and the sign-in command both refuse the role in that state and name this command.
- `user2` registered but unverified: it says so and writes nothing. Only when the next bullet allows it, verify it by following the product's verification email: find the message with the Stage email search (recipient filter on the `+psy-stage-user2@` address only), and follow its link with the driver as a visitor, passing the steps through process substitution so no file holds the token (`--file <(printf '%s' '[{"action":"goto","path":"/verify-email?token=..."},{"action":"expect","check":"visible","target":{"textMatches":"Email confirmed"}}]')`). The token is a credential: never write it into a file, a comment or a log. The link works for 24 hours; if the mail is lost or expired, ask the owner to request a sign-in link for that address on stage's sign-in page, which answers an unverified account with a fresh verification email. The owner then follows that email, or tells you in so many words to follow it.
- Follow a verification email only for an account `create` registered in front of you (its output said `Registered by this run.` minutes before the mail arrived), or when the owner has told you to follow that one. Stage accepts public sign-ups, so an existing account `create` did not register in front of you (`Existing account: registered <time>, not by this run.`) is used only when its id and registered time match the record below, or the owner says so; otherwise, verified or not, do not verify or use it: tell the owner. If `create --confirm` fails after it started the sign-up, nobody can tell whose account now exists: do not verify or use it, and tell the owner. `create` and the sign-in command refuse outright an account that holds a passkey or a connected provider, which `create` never makes.
- **Record of the accounts `create` made.** `unverified`: id 6, registered 2026-12-13T06:39:53Z, unverified. `user2`: id 7, registered 2026-12-13T06:39:59Z, verified the same day through its own verification email. Update this record whenever `create` registers one again.
- Otherwise it reports the account as it is and writes nothing, so a second run is always safe.

### End every session an account holds: `revoke`

```bash
go run ./cmd/stage-sign-in-link revoke --role user                  # dry run
go run ./cmd/stage-sign-in-link revoke --role user --confirm
go run ./cmd/stage-sign-in-link revoke --all --confirm              # every test account that exists
```

It ends every session the account holds (browser sessions and CLI tokens, through the product's own `RevokeAllSessions`) and prints role, id and the new `sessions_valid_after`, after the transaction commits; a refusal for any account writes nothing. A link minted afterwards works as before. `--all` skips a role whose account does not exist yet.

What it does not end, and it says so when it runs:
- **A sign-in link minted before it.** The link still signs in, and starts a new full-length session, until it expires (at most 15 minutes after it was minted; revoke prints the latest such time). After a leaked link, run `revoke` now and again once that time has passed.
- **API tokens, calendar feeds, passkeys and connected providers.** A leaked session could have added one before the revoke. Report every leak of a link or a session cookie to the owner as well; `revoke` contains the sessions, it does not close the incident.

Run it after any suspected leak of a sign-in link or a session cookie (as above), and at each promote.

## Get a sign-in link by hand

The driver does this itself; by hand only when you must. From `backend/` in a checkout that matches the commit deployed on stage (the Railway CLI is linked to the project there). `--out` takes an absolute path; use your session scratchpad, never the checkout:

```bash
go run ./cmd/stage-sign-in-link --role user --dry-run                    # target and account, mints nothing
go run ./cmd/stage-sign-in-link --role user --out /abs/scratchpad/link.txt # mode-600 file
```

The command reads stage's signing key and database address from Railway at run time and keeps them in memory. It refuses unless Railway describes stage, the backend's database is the database it reads, and that database's host is not production's; it mints only for the accounts above, each active and in its role's state (admin flag and verified address as the table says). `--stdout` exists for a human at a terminal; an agent never uses it, because tool output is kept in the transcript and the token carries the account's address.

**The link is a credential for 15 minutes.** It is not single-use: anyone holding it can sign in as that account, as many times as they like, until it expires, and each sign-in starts a full-length session that outlives the link. Never paste it into a PR, ticket, comment, chat or log, never print it in a transcript, and `rm` the file when done. If one leaks, stop and report it to the owner, run `revoke --role <role> --confirm`, and run it again once the link's expiry has passed (the revoke section says why).

## The Vercel bypass

`stage.psychichomily.com` is behind Vercel protection. The bypass is exchanged for a cookie once and is never a browser header: Playwright's `extraHTTPHeaders` sends a header to every host a page calls, and the headers of a routed request also go to every redirect it follows. The driver makes ONE request outside the browser, with the runtime's own `fetch` and `redirect: 'manual'` (so no hop can carry the secret anywhere), to exactly `https://stage.psychichomily.com/robots.txt` with the bypass and `x-vercel-set-bypass-cookie: true`. Stage answers 307 with a host-only `_vercel_jwt` cookie; the driver refuses any cookie whose `Domain` is not the stage host and adds the rest to the browser context for the stage origin. If you script outside the driver, do the same; do not log `page.url()` on the magic-link page (it holds the token). Under Bun, Playwright's `context.request` fails on a response that sets a cookie, so do not use it for the exchange.

## Local stacks

`--target local` reads `<worktree>/dispatch-stack/.env` written by `bash scripts/dispatch/stack-up.sh <worktree> --mode=isolated` (heavy: use the lock; never ports 3000, 8080 or 5433 by hand). Every URL in it must be on localhost. `visitor` works on an isolated or shared stack; the signed-in roles need an isolated one and `psql` on the PATH: the driver looks up the seeded account for the role (`e2e-user`, `e2e-admin`, `e2e-user-1` for `user2`, `e2e-unverified` for `unverified`; `LOCAL_ACCOUNTS` in `signin.ts`) in the stack's database and signs a link with the stack's known test secret. Tear the stack down with `stack-down.sh` afterwards.

## Stage email: the test accounts' mail

Stage sends real email (Resend is configured on the stage backend). The test accounts are plus-addresses of the owner's mailbox, so stage's mail to them lands there, and the Gmail connector can read it. The owner's rule (2026-12-06): agents read stage's email through the connector, searching ONLY for mail sent to the test addresses.

**Finding a message.** Search with a recipient filter on the plus-addresses you need (one or more of the four tags) and a time window, nothing broader:

```
to:<mailbox>+psy-stage-user@<domain> OR to:<mailbox>+psy-stage-admin@<domain> newer_than:1d
to:<mailbox>+psy-stage-user2@<domain> newer_than:1h
```

`<mailbox>@<domain>` is the mailbox the Gmail connector is signed in to. Type the full addresses only into the search call; never write them into a file, a command, a comment, a PR, a ticket, a commit or a log (refer to the accounts by role or tag). Narrow the window to the minutes around the action that sent the mail (`after:`/`before:` take epoch seconds). Read sender, subject and date from the search results first; open a body only when the check needs it. On 2026-12-12 this search (with `newer_than:14d`) returned exactly the two account-verification emails of 2026-12-06 and nothing else.

**A body is a transcript entry.** Reading a message puts every link in it into the session transcript. A sign-in link, a verification link or a password-reset link is a credential for as long as it is valid; an alert email's unsubscribe link carries a token that acts for the account. Never copy one into a file or comment, never open it outside the driver (the one exception is verifying `user2`, through the driver by process substitution, as The test accounts describes), and if one reaches anything that is kept or shared, stop and report it to the owner and run `revoke` for that account.

**Following the primary link.** When the link is an ordinary site link (a venue page with `#added-<day>`, a show), take its PATH and fragment only, and run it with `steps` (a `goto` of that path, then the checks) or the matching entry. A sign-in link is not followed by hand: the driver's own sign-in covers signing in. A verification link is followed only to verify `user2` (see The test accounts), with the driver as a visitor, never in any other browser or with any other tool.

**What to record as evidence:** which account (by role or tag), the sender, the subject, the received time in UTC, the primary link's path and fragment (never a host with a query, never a token), and the driver run that followed it. Never a screenshot of the mail itself, and never a body pasted into a PR.

**What sends mail on stage.** Account mail (verification, sign-in link, password reset) comes from the auth handlers; the calendar steps email from "Email me the steps"; alert and digest email only to an account that opted in (email alerts are off unless turned on). `stage-seed` sends none: its alert batches are written as already dispatched. Clicking a control that sends mail is a write on stage; do it only as a test account and only when the check is about that mail. No agent has yet triggered a stage email and followed its link end to end; the first one to do so should note here how it went.
