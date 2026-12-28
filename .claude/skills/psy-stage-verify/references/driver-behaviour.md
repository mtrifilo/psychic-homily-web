# How the driver behaves, and what its evidence holds

Read this when a run refuses, fails on something that is not your change, or shows a place, banner or session you didn't expect, and before you change the driver.

## What it does on every run

Every run also ends with invariants, kept apart from the steps in the facts: not challenged by the Vercel firewall; the page settled as the run's role; the last full page load answered 2xx (404 when that load was a `goto` with `status: 404`); no client-side navigation the page made answered an error (link prefetches and 429s do not count); no page request carried the bypass header; the page never navigated to production; the page placed the visitor nowhere but the test location; the end screenshot was taken.

**Which session a page has.** The driver never reads signed-in state from the server's HTML or the first frame: a session may be resolved in the browser after hydration. After each run's first page load it waits (up to 15 s) for a settled signal: an enabled `User menu` button for every signed-in role, the `login / sign-up` link for a visitor (attached, so it works at 390 where the top bar hides the cluster). A missing signal fails the run's "settled" invariant with a message naming the signal. The choice of signal lives in one place, `frontend/stage-verify/sessionSignal.ts`; change it there when the product changes how it shows a session.

**Vercel firewall.** A document answered `429` with `x-vercel-mitigated: challenge` fails the run as "challenged by the Vercel firewall" and stops the command (exit 2); nothing is retried. Report it to the owner with the facts file. Never change the user agent, spoof a browser or touch the firewall rules to get past it.

The driver takes an `end` screenshot after the last step and a `failed-step-N` one when an action fails; steps may not use those names.

**Location.** Every run is at one fixed test location, Tucson, AZ (the city of the seeded test venue), never where the computer is. The driver answers the app's location read (`/api/geo`) itself, in the sign-in browser too, and fixes the browser's time zone and language to match, so the city chip, the "from your location" line, headings, the shows listed, links and saved state all follow the test place. While stage lists an upcoming Tucson show (the standing seed provides them), a page therefore opens on Tucson for a visitor, and for an account with no favourite city; with none listed, no location default applies. To look at another city, name it in the path (`/shows?cities=...`). The answer carries no coordinates, so `/atlas` opens on its default view, and the nearest-city fallback cannot be checked with this driver. After every step and around every screenshot the driver reads the page's "from your location" lines and the location answer the app holds for the session. If either is another place, the run keeps no screenshot of that page and no video, fails the invariant "the page placed the visitor nowhere but the test location" and records `strayPlace: true`. The place and the rules are in `frontend/stage-verify/testLocation.ts`.

**Cookie consent.** The driver stores a "Reject All" consent record before each page loads, so the banner stays out of the evidence and analytics stay off. The banner itself therefore cannot be checked with this driver. `consentBannerSuppressed: false` in the facts means the app discarded the record (a consent version the checkout does not know), so the banner may show in the screenshots.

## The evidence folder

The `--out` folder holds `facts.json`, the screenshots and any videos. `facts.json` has `target`, `origin`, `entry`, `needsSeed`, `pass`, `finished`, `firewallChallenged`, and one object per run (`role`, `phase`, `theme`, `viewport`) with:

- `documents`: each main-frame document loaded and its HTTP status; `finalUrl`; `title`;
- `landmarks`: each landmark's role, accessible name, visibility and text (cut at 1500 characters, after redaction);
- `consoleErrors`: console errors and uncaught exceptions (headless pages without WebGL log map errors; that is the browser, not the page);
- `blockedProductionRequests`: production hosts any request named, redirect hops included (none of them loaded);
- `rateLimited`: host and path of every request answered 429, with a count. A note, not a failure: the run fails on a 429 only when the page's own document got it;
- `consentBannerSuppressed`: see Cookie consent above;
- `strayPlace`: true when a page placed the visitor anywhere but the test location (Location, above); `testLocation`, beside `target`, names that place;
- `steps`: every step with `pass`, `fail` or `skipped` and a detail; `invariants`: the checks every run gets;
- `screenshots`, `addressesMasked` (how many address boxes the in-page mask drew), `video`, `error`.

`facts.json` is rewritten after every run (`"finished": false` until the end), so a run that was killed still leaves a record. `shoot` names the runs of each path `p1-<slug>`, `p2-<slug>` in the order given, and the driver refuses to overwrite a screenshot.

## What `post-merge` does, in order

The entries, the path rule and `stage-seed` are read from the checkout it runs in. It and `promote-gate` recognise a batch by its history, not by its branch name: the first commit on the merged branch's own line is a `Merge pull request #N` merge (`broughtInBy` in `frontend/stage-verify/repo.ts`). A pull request that has main or a stacked pull request merged into it is still one pull request.

1. Reads the pull request with `gh` (it must be merged), fetches main, refuses unless this checkout contains the merge commit, and diffs the pull request's own merge commit against its first parent, so for a pull request merged in a batch only its own paths count. With no user-facing path it says so and exits 0: no check is needed.
2. Picks the entries that cover the user-facing paths, and lists the paths none covers. When no entry covers any of them it stops with exit 1 and writes no comment: check the change by hand with `shoot` or `steps`, write the comment yourself under the heading ([SKILL.md](../SKILL.md#after-a-user-facing-merge)), and add an entry that covers it.
3. Waits until stage serves the merge or a later commit on main's first-parent line (for a pull request in a batch: the batch's merge or a later commit, since stage never deploys a merge inside a batch; the log and the comment name the batch), on each side the pull request changed (backend paths: the backend; frontend paths: the frontend), polling every `--poll-s` seconds (default 30) for up to `--wait-min` minutes (default 30). The backend's commit is the newest SUCCESS deployment of Railway service `passionate-art` in environment `stage` (`railway deployment list --json`). The frontend's is the deployment `vercel inspect stage.psychichomily.com` names, matched by its host to the GitHub deployment Vercel recorded for one of main's commits since the merge. A redeploy of an older commit, a deploy of a branch, or a failed build that left an older deployment live does not count. A CLI error during a poll counts as "not served yet"; five in a row end the command (exit 2). If stage never serves it, the command exits 2 having seeded and run nothing; read the log's last `stage:` line and the deployment's build log.
4. Takes a lock on the seed instance (a second `post-merge` on the same instance refuses until the first ends), then seeds each scenario those entries need with `stage-seed <scenario> --instance <instance> --confirm` (default `--instance a`, which re-seeds the standing instance for today), and passes each confirmed result line to the entries that need it.
5. Runs each entry, in its own process, as all its roles (light and dark, 1440 and 390, transitions, refusals) into `<out>/entries/<name>/`. An entry that has not finished after 12 minutes is stopped (SIGTERM, so it records its partial facts and closes its browser; SIGKILL only if it is still running 20 s later) and recorded as failed with the runs it finished, and the next one runs.
6. Cleans the instance afterwards when it is not `a` (unless `--keep-seed`), also when the command is interrupted with SIGINT or SIGTERM.
7. Copies the facts files and the screenshots of runs that passed into `<out>/publish/` (names `<entry, dots as dashes>--<file>`, for example `venues-alert-arrival--visitor-checks-light-1440-new-tags.png`); a failed run's screenshots stay in `<out>/entries/` only, since a failed check may have stopped on a page it exists to rule out. It writes `<out>/comment.md`, prints the comment, and prints the commands to publish and post it. It publishes nothing and posts nothing. If any facts file shows a location other than the test one (the `publish-check` rule), it stops instead: it deletes `<out>/publish/`, writes no comment and exits 1; publish nothing from that folder.

## Local stacks

`--target local` reads `<worktree>/dispatch-stack/.env` written by `bash scripts/dispatch/stack-up.sh <worktree> --mode=isolated` (heavy: use the lock; never ports 3000, 8080 or 5433 by hand). Every URL in it must be on localhost. `visitor` works on an isolated or shared stack; the signed-in roles need an isolated one and `psql` on the PATH: the driver looks up the seeded account for the role (`e2e-user`, `e2e-admin`, `e2e-user-1` for `user2`, `e2e-unverified` for `unverified`; `LOCAL_ACCOUNTS` in `signin.ts`) in the stack's database and signs a link with the stack's known test secret. Tear the stack down with `stack-down.sh` afterwards.
