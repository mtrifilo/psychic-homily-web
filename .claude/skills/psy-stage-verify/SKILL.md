---
name: psy-stage-verify
description: Check a page or a feature on STAGE (stage.psychichomily.com) as a visitor or as one of the test accounts (user, user2, an unverified user, admin), light and dark, desktop and phone, and keep the proof (screenshots, optional video, a facts file). Use when a user-facing change has to be checked on stage, after a user-facing merge (post-merge), for the promote gate, to look at a signed-in or admin page (notifications, library, settings, the calendar panel, admin), to run or write a feature-map entry, to seed test data on stage, to read stage's emails to the test accounts, to create a test account or end its sessions, or to attach stage evidence to a PR. Use its driver instead of writing a throwaway browser script. Stage or a local dispatch stack only; never production.
---

# psy-stage-verify: look at stage like a visitor, a user and an admin

One driver, `frontend/stage-verify/`, run by Bun with the repo's Playwright. Stage or a local dispatch stack only. **Never point anything here at production.** The driver refuses it, blocks production hosts in its browser and fails a run that tries to go there.

| Read | For |
| --- | --- |
| [references/entries.md](references/entries.md) | Writing steps or a feature entry; which paths count as user-facing |
| [references/seeding.md](references/seeding.md) | Test data on stage |
| [references/accounts.md](references/accounts.md) | The test accounts, `create` and `revoke`, sign-in links, stage email, the bypass |
| [references/driver-behaviour.md](references/driver-behaviour.md) | Why a run failed or refused, what `facts.json` holds, `post-merge` step by step, local stacks |
| [feature-map.md](feature-map.md) | Every entry in readable form (generated) |

## When

- **After every user-facing merge** (owner, 2026-12-06), once stage serves it: as visitor, as signed-in user and as any other role that sees it, with screenshots and findings on the pull request.
- Before you say that a signed-in or admin page works on stage. Unit tests and a local stack don't prove it.
- When a feature has navigation state (a fragment, a list that opens, scroll): run arrive, leave, Back, arrive again.

One run at a time: the test accounts are shared. A stage run is light. A run against a local stack is heavy: `lockf -k "$HOME/.claude/psy-heavy.lock" nice -n 15 <command>`.

## Before the first run

From `frontend/` of your worktree:

```bash
test -d node_modules || lockf -k "$HOME/.claude/psy-heavy.lock" nice -n 15 bun install --frozen-lockfile
```

It can wait minutes for the lock, so run it in the background, once.

The Vercel bypass lives in the owner's `~/.zshrc`. Read it in the SAME command that runs the driver, since your environment doesn't carry over between calls. Never print it; check only its length:

```bash
VERCEL_PROTECTION_BYPASS="$(zsh -c 'source ~/.zshrc >/dev/null 2>&1; printf %s "$VERCEL_PROTECTION_BYPASS"')" \
  bun stage-verify/cli.ts shoot --target stage --role visitor --path /venues --out /abs/scratchpad/ev-1
zsh -c 'source ~/.zshrc >/dev/null 2>&1; printf %s "$VERCEL_PROTECTION_BYPASS"' | wc -c   # 32
```

`shoot`, `steps`, `entry` and `post-merge` need that prefix on stage; the other commands don't. Signed-in roles also need the Railway CLI (it finds the project from any worktree under the repo root) and a `backend/` whose code matches the commit stage runs; `--backend-dir` names another checkout's.

## Commands

```bash
bun stage-verify/cli.ts --help          # every command and option
bun stage-verify/cli.ts shoot --target stage --role user --role visitor --path /library --path /settings --out /abs/ev-2
bun stage-verify/cli.ts steps --target stage --role user --file /abs/flow.json --video --out /abs/ev-3
bun stage-verify/cli.ts entry admin.console --target stage --role user --out /abs/ev-4      # --role narrows the entry's roles
bun stage-verify/cli.ts entry venues.alert-arrival --target stage --seed-result "$RESULT_LINE" --out /abs/ev-5
bun stage-verify/cli.ts list            # entries, roles, seeds
bun stage-verify/cli.ts validate        # every entry against the format
bun stage-verify/cli.ts map [--check]   # write or check the feature map page
bun stage-verify/cli.ts affected frontend/app/x/page.tsx     # or --range A..B: entries to run, paths none covers
bun stage-verify/cli.ts post-merge 2497 --out /abs/pm-2497
bun stage-verify/cli.ts promote-gate origin/production..origin/main
bun stage-verify/cli.ts publish-check /abs/ev-4              # before publishing by hand
```

- `shoot` takes the first screen of each path. For anything further down use `steps` with `scroll` ([entries.md](references/entries.md)).
- `affected` with `entries to run (0)` and an uncovered path means that nobody has written down how to check it: look at it by hand, and add an entry.
- `--role`: `visitor`, `user`, `user2`, `unverified`, `admin`.
- `--out`: absolute, new or empty, outside every git checkout.
- `--themes light,dark` and `--viewports 1440,390` narrow the default, which is both of each.
- `--headed`: `/atlas` and anything else drawn with WebGL needs it. A run without it checks the fallback.
- `--deadline-s` (540) ends the whole command. For a large matrix raise it and run in the background; what didn't run is recorded as skipped.
- `--pace-ms` (1500) is the gap between page loads. Don't lower it: stage answers bursts with 429.

The driver ignores `DEBUG`, `DEBUG_FILE` and `PWDEBUG`, because Playwright's logs would print the sign-in link and cookies. Don't work around it.

**Exit** of the commands that open pages: `0` all passed. `1` a check failed, or the deadline passed. `2` nothing could be checked: a refusal, a failed sign-in, or a Vercel firewall challenge. `3` the driver crashed. The last line of output names the evidence folder.

**A firewall challenge** (`429` with `x-vercel-mitigated: challenge`): report it to the owner with the facts file. Don't retry, change the user agent, imitate a browser or touch the firewall.

**Read every screenshot before you rely on it,** and confirm that it shows what its name says. What `facts.json` holds is in [driver-behaviour.md](references/driver-behaviour.md#the-evidence-folder).

What this driver can't check: the cookie banner (it stores "Reject All" first), and anything that depends on where the visitor is (every run is in Tucson, AZ; name another city in the path).

## After a user-facing merge

Give `post-merge` the pull request's own number, also when it reached main in a batch. Run it from `frontend/` of a checkout that contains the merge, with dependencies installed: your worktree at `origin/main`, or the main checkout. It seeds stage, waits up to 30 minutes for stage to serve the merge and then runs several entries, so put it in the background with a log:

```bash
VERCEL_PROTECTION_BYPASS="$(zsh -c 'source ~/.zshrc >/dev/null 2>&1; printf %s "$VERCEL_PROTECTION_BYPASS"')" \
  bun stage-verify/cli.ts post-merge 2497 --out /abs/scratchpad/pm-2497 > /abs/scratchpad/pm-2497.log 2>&1
```

It picks the entries that cover the changed paths, runs them, and writes `<out>/publish/` and `<out>/comment.md`. It publishes and posts nothing. If the pull request changed nothing people can see, it says so and exits 0: no check is needed.

Exit: `0` every entry passed and every changed user-facing path is covered; `1` an entry failed or did not run, the evidence shows a location other than the test one, a changed user-facing path has no entry (PARTIAL), or no entry covers the change; `2` nothing could be checked (refused, a CLI failing, or stage never served the merge).

- **No entry covers any of the change** (exit 1 and no `comment.md`): it stopped before it waited for stage, so first confirm that stage serves the merge, or the batch's merge, on each side that changed ([how](references/driver-behaviour.md#what-post-merge-does-in-order), step 3). Then check by hand with `shoot` or `steps` as each role that sees it, write the comment yourself in the form below, and add an entry that covers it, in the same or a follow-up PR.
- **Stage never served the merge:** nothing was seeded or run. Read the log's last `stage:` line and the deployment's build log.
- **The evidence shows another location than Tucson** (it says STOPPED and there is no `publish/`): publish nothing from that folder.
- **Evidence from your own checks:** copy the screenshots of runs that passed, and each folder's `facts.json`, into `<out>/publish/` under one prefix per folder (`<prefix>--<file>`), run `publish-check` on `<out>/publish/`, and do step 1 again for what you added: `publish-check` reads the facts, not the pictures. A failed run's pictures stay out; say in the comment what failed. It all goes on the one release named in step 3, also when there was no `comment.md`.

Then, by hand, in this order:
1. Read every PNG in `<out>/publish/` and run the checks under [Redaction](#redaction-what-must-never-be-published) on that folder. Write down what you saw that the checks do not say (a layout fault, a wrong word). Read a failed run's screenshots in `<out>/entries/` too, and say in the comment what failed.
2. Check every path the comment lists as not covered, by hand (`shoot` or `steps`, as each role that sees it), add what you saw to `<out>/comment.md` under the result line, and change `Result: **PARTIAL**` to `**PASS**` or `**FAIL**` to match what you found.
3. Publish the evidence: `gh release create pr-<N>-stage-check --latest=false --title "PR #<N> stage check" --notes "Stage check after merge for #<N> (redacted)." <out>/publish/*` (a PUBLISHED release, never `--draft`).
4. Post it: `gh pr comment <N> --body-file <out>/comment.md`.

The comment's first line is exactly `## Stage check after merge`, and it has a line that starts `Result: **PASS**`, `Result: **PARTIAL**` (every entry passed; some changed user-facing paths are not checked yet) or `Result: **FAIL**`; the promote gate reads that line. A comment written by hand uses the same heading (a date after it in parentheses is fine), says what was checked, as which role, against which commit, with the screenshots, and has the same result line. One without it shows at the gate as "by hand (no result line)".

## The promote gate

`bun stage-verify/cli.ts promote-gate origin/production..<sha>` (after `git fetch origin main production`) lists every pull request merged on the range's first-parent line, whether it is user-facing, and what its newest stage check comment says (PASS, PARTIAL, FAIL, by hand, or NONE), counting only comments from the repository's owner, members or collaborators. A batch is listed as the pull requests inside it, each marked `[batch #N]`; one with no stage check of its own takes the one on the batch's pull request, shown as `PASS on batch #N`, and a FAIL or PARTIAL on the batch is reported even when every pull request in it has its own check. Then it lists the user-facing pull requests lacking a stage check, those whose check reported FAIL or PARTIAL, any first-parent commit that names no pull request, and any commit in a batch that belongs to none (a conflict fix). It exits 0 either way: it informs the promote, it does not block it. Run it in the promote's preflight (`psy-deploy-prod`) and verify the listed pull requests, or tell the owner which are unverified or failed.

## Attaching evidence to a PR

Publish the files on a PUBLISHED GitHub release named `psy-<ticket>-stage-evidence` (never `--draft`: draft asset URLs 404 in PR markdown). `--latest=false` keeps it from being shown as the repository's latest release.

```bash
(cd frontend && bun stage-verify/cli.ts publish-check /abs/scratchpad/ev-4) && \
gh release create psy-{N}-stage-evidence --latest=false \
  --title "PSY-{N} stage evidence" --notes "Stage evidence for the PSY-{N} PR (redacted)." \
  /abs/scratchpad/ev-4/*.png /abs/scratchpad/ev-4/facts.json
curl -sI "https://github.com/<owner>/<repo>/releases/download/psy-{N}-stage-evidence/<file>.png" | head -1   # expect 302
```

Embed `https://github.com/<owner>/<repo>/releases/download/<tag>/<file>` URLs only (not the API URL from `gh release view`). Say in the PR which commit stage was serving; the driver doesn't record it, except in `post-merge`'s comment ([how to read it](references/driver-behaviour.md#what-post-merge-does-in-order), step 3). Keep the release after merge; the PR depends on it.

## Redaction: what must never be published

- The bypass value, a sign-in link or its token, a session cookie, a database URL, a signing key. The driver never prints them: the bypass goes into one request to `https://stage.psychichomily.com/robots.txt` ([the bypass](references/accounts.md#the-vercel-bypass)); the link is read from a private scratch file that is deleted at once, used in a context that records nothing, and registered with the redactor; every string in the facts file and on stdout is redacted (registered secrets, addresses in plain, `%40` or HTML-entity form, credential-like query values, anything shaped like a JWT).
- Any email address. The test accounts are the owner's mailbox; refer to them by role or tag. Every page the driver records carries a mask that covers addresses in text and form fields with grey boxes, redrawn every frame while anything animates; each screenshot also finishes animations first and adds Playwright's own mask over every element whose text holds an address.
- A private calendar address (`/feeds/<key>/saved-shows.ics`, `webcal://` with it, or a Google or Outlook subscribe link carrying it percent-encoded; the key is `phcal_` and 64 hex characters): anyone holding it reads the account's saved shows and follows. The redactor replaces the key in text with `<key>` in every one of those forms; a screenshot of a card or panel showing an address cannot be redacted, so never publish one (the stage test user had no calendar link on 2026-12-12, and no entry makes one).
- Where the computer is. The driver fixes the location, so there is nothing to mask, but run `bun stage-verify/cli.ts publish-check <folder>` on the exact folder you publish; `post-merge` runs it by itself. It reads the facts, not the pictures: it refuses a folder with no facts file, an unreadable one or one with no run, any other file or folder that no run in the facts recorded (a merged folder keeps each run's names under one `<prefix>--`, as `post-merge` writes them), facts not made at the test location (an older checkout's, which may show the real place in chips, headings and links: take that evidence again), a run flagged `strayPlace`, and any "from your location" line that names another place. A Vercel request id (`abc1::...`, on Vercel's own error pages) names the nearest edge region; the redactor replaces it in text, so do not publish a picture of such a page.
- Before publishing, check: `grep -rlE "@[A-Za-z0-9-]+\.[A-Za-z]{2,}|%40|eyJ[A-Za-z0-9_-]{20,}|protection-bypass=|/feeds/[A-Za-z0-9_-]{8,}|phcal_[0-9a-f]{8,}" <out>` prints nothing; you have read every PNG; for a video, look at EVERY frame on pages that show an account (`ffmpeg -i x.webm -vf "crop=W:H:X:Y,tile=3x10" -frames:v 1 /abs/sheet.png` on the region that holds the address; sampling at a lower rate can miss a frame). If anything leaks, do not publish; if a link leaked anywhere, stop and report it to the owner, and run `revoke` for that account ([how](references/accounts.md#end-every-session-an-account-holds-revoke)).

## The test accounts

Four plus-addresses of the owner's mailbox: `user`, `user2` (a second ordinary person), `unverified` and `admin`. **Agents write on stage only through these accounts.** Clicking a control that sends mail is a write: do it only as one of them, and only when the check is about that mail. Refer to them by role or tag, never by address: not in a PR, ticket, comment, commit, file or screenshot. A sign-in link is a credential for 15 minutes: never print, paste or keep one.

Read [references/accounts.md](references/accounts.md) before you create or verify an account, end sessions, mint a link by hand or read stage's email. Each has limits set by the owner.

**After a leak** of a sign-in link or session cookie: stop, tell the owner, run `revoke` for that account at once, and again after the link's 15 minutes are over ([why](references/accounts.md#end-every-session-an-account-holds-revoke)).

## What stays with the owner

Real phones and tablets, a real Google sign-in, signed-in checks on production, reading the owner's mailbox beyond the test accounts' plus-addresses, and any judgement of taste. The driver emulates a 390 px phone in Chromium; it is not a device.
