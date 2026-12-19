---
name: psy-solo
description: Work a single Psychic Homily Linear ticket end-to-end serially in the main worktree. Use when the user provides a single PSY-XXX ticket and wants the full ship workflow (read → plan with AskUserQuestion on spikes → implement → typecheck + scoped tests → /code-review → optional screenshots → file follow-ups → PR → merge) without parallel-worktree overhead. Includes the UI-screenshot pattern (dev stack + agent-browser + gh published-release upload) for tickets with user-facing changes.
argument-hint: "PSY-XXX [+ context like 'next' or 'merged, next']"
---

# psy-solo: single-ticket end-to-end ship workflow

Encodes the serial workflow for taking ONE PSY ticket from "In Progress" to a merged PR. Built on top of `psy-ticket` (which owns ticket *creation*) and is the lighter-weight sibling of `psy-dispatch` (which owns batched parallel execution).

## When this skill fires

- User points at a single ticket: "Let's do PSY-657", "Next is PSY-656", "Pick up PSY-XXX"
- User accepts a hand-off pointing at a single next ticket: "merged, next" after a queued list has been established (a la the May 2026 Entity Pages Density Rollout sweep)
- A small one-off improvement the user wants worked serially with full PR ceremony (Plan → impl → tests → /code-review → PR)

Do NOT use for:
- A batch of 2+ tickets — that's `psy-dispatch` (parallel worktrees, one agent per ticket).
- Ticket *creation* — that's `psy-ticket`.
- Generic Linear queries — that's `linear-reference` (CLI shape) or `psy-ticket` (PSY conventions).
- A throwaway debug session where the user is pairing inline and doesn't want a PR.

## Prerequisites

```bash
linear --version                  # 1.11.x verified
gh --version                      # PR creation + published-release asset hosting
git rev-parse --show-toplevel     # should resolve to the main worktree, not a `.claude/worktrees/*` path
test -f .linear.toml && echo ok   # team_id=PSY pinned
which agent-browser               # if any UI screenshots are planned
```

## The non-negotiables

1. **One issue = one PR.** Branch name `PSY-{N}/{kebab-description}`. PR body includes `Closes PSY-{N}`.
2. **Pull latest main BEFORE starting.** `git -C <repo> checkout main && git pull --ff-only origin main`. Stale main inherits stale-fallout CI from anything that merged in between (see psy-dispatch anti-pattern catalog for the canonical incident).
3. **Surface ambiguity via `AskUserQuestion` BEFORE writing code.** When the ticket has a design fork (Option A vs B, taxonomy/threshold/UX choice not already decided), batch the questions into a single `AskUserQuestion` call. See `feedback_no_speculative_implementation.md` and `feedback_plan_mode_questions_first.md`. Do not guess — file a follow-up rather than implementing speculative scope.
4. **`/code-review`, `/adversarial-review`, AND relevant local tests run before push; failure blocks push.** Same rule as `psy-dispatch`. Never push past a failing local test, even one you believe is pre-existing on main — escalate to the user instead of triaging via GitHub CI. See `feedback_code_review_before_pr.md`. The `PreToolUse` hook (`~/.claude/hooks/require-adversarial-review.sh`) will block `gh pr create` until `/adversarial-review` has written a pass-marker for the branch. The PR body's Test plan lists them with counts and a `Tested commit: <sha>` line naming the commit they ran on (psy-dispatch rule 12 has the rule and the required and reporting checks).
5. **Never mark Done in Linear.** Transition to "In Progress" on start; on merge, Linear's `Closes PSY-{N}` link (or the user) moves it to Done.
6. **Merge the PR yourself once it has earned it** (the owner's rule since 2026-12-12; before that the user merged). All of these must hold: every required check passes on the head you merge and none of its reporting jobs has failed (one still running is allowed; Phase 8.5 step 4); every review gate in this skill is complete for the code on that head, with no unresolved BLOCK and no known HIGH deferred (a CRITICAL or HIGH you rejected instead of fixing, or an adversarial pass run inline with no independent reviewer, leaves the gate open); the PR's base is `main`; nothing the owner gated on this ticket is still open (a design sign-off, a product decision, a deploy gate); and you are confident, which means you ran the checks you still wanted instead of asking whether to. If one does not hold, leave the PR open and say which. Merge only with the Phase 8.5 command: never `--admin`, `--auto` or the merge API. Branch protection on `main` does not bind administrators and requires only some of the CI jobs, so these conditions are the gate, not GitHub. [Phase 8.5](#phase-85-merge) has the steps.
7. **Document deferred scope explicitly in the PR body.** If the implementation Q&A produced a "skip this and file a follow-up" decision, link the follow-up ticket(s) in a `## Deferred` section.
8. **For UI changes: capture screenshots when feasible.** UI tickets benefit from rendered visual evidence in the PR. Use the [Screenshot workflow](#phase-6-screenshots-ui-tickets-only) — skip for backend-only / docs-only / config-only tickets (note "no UI surface" in the test plan instead).
9. **Adversarial-review fixes ship as a SEPARATE commit, referenced in the PR body.** The implementation (incl. `/code-review` fixes) is committed first; `/adversarial-review`'s findings + fixes land in their own commit (`PSY-{N}: adversarial-review fixes`) so the adversarial pass stays visible in history. The PR body's `## Adversarial review` section names the findings and how each was resolved. See [Phase 5.5](#phase-55-adversarial-review).
10. **Rebase onto latest `origin/main` immediately before opening the PR (PSY-922).** Non-negotiable #2's pull-at-start only covers the start; a long working window lets `origin/main` advance, and the PR then opens off a stale merge-base regardless (canonical: PR #908, opened 6 commits behind after a parallel session merged through the work window). [Phase 7.9](#phase-79-sync-with-originmain) is the named step; "the orchestrator will catch it after" is not a substitute.

## Workflow

The phases below are how a single PSY ticket goes from a user pointer to a merged PR. Phases 1–5, 5.5, 7 (with 7.5/7.9), 8, 8.5, and 9 apply to every ticket; phase 6 (screenshots) is UI-only, and 7.6 is skippable for backend-only / docs-only / config-only PRs (per its own section).

### Phase 1: Pre-flight + branch

**Step 0 — ownership guard + collision cross-check (PSY-922). Runs BEFORE any git command in this phase — including `checkout main` — and is never batched with them.** Other agent sessions can share this main checkout, and a parallel session's `git checkout` can flip its HEAD — and your working tree — onto its own branch *mid-ticket* (your commits survive as objects; your edits just appear reverted; canonical: the 2026-05-30 session, where a parallel session ping-ponged the checkout and caused most of that day's churn). Running Phase 1's `checkout main` first would BE that hijack — and it would also blank the very signals these checks read (`branch --show-current` would then say `main`; the reflog's top entries would be yours). Verdict is per check, not blanket:

```bash
git -C <repo> status --porcelain | grep -v '^??'   # STOP on output: foreign UNCOMMITTED tracked edits — another session's in-flight work; do not checkout over it
git -C <repo> branch --show-current                 # a PSY-{M} branch that isn't this ticket's: check `gh pr view PSY-{M}/<branch> --json state` — MERGED means it's just parked (a prior ticket ended here; proceed, your checkout-main is safe). OPEN can also be benign residue: Phase 9's carveout leaves the checkout on the PREVIOUS ticket's branch while its PR awaits review — if no fresh commits (minutes old) and no other holder, proceed. A branch you CANNOT account for → STOP: the checkout is owned
git -C <repo> reflog -10 --date=relative            # STOP if a checkout/reset to an UNMERGED branch that isn't yours appears within ~30 min: contested right now. Your own prior-ticket moves and moves to main/merged branches are normal residue — discount them
pgrep -fl claude                                    # ADVISORY, never a STOP: ≥1 match is always you (your own session matches). >1 claude process = other live sessions; expect contention, keep the defenses tight
```

STOP means surface the state to the user and wait — never proceed past it silently. The normal end-state of a PREVIOUS psy-solo ticket is precisely "checkout parked on a merged PSY-{M} branch with its own reflog entries" — that shape is a proceed, not a STOP; the gate exists for a live session's unmerged work, and a gate that fires on your own footprints gets rationalized away exactly when it matters. A reflog showing the checkout idle for hours is NOT a safe-to-proceed signal — the parallel session can resume anytime; the defenses below are what make proceeding survivable, not the idleness.

**Collision cross-check (hard gate, same step).** A match in ANY state means this ticket is not fresh work — triage it; never branch-name-disambiguate around an existing PR:

```bash
git -C <repo> branch -a | grep -iE "PSY-{N}( |/|$)"          # local/remote branch already exists
git -C <repo> worktree list | grep -iE "PSY-{N}( |/|\]|$)"   # a worktree holds it (anchored: PSY-173 must not match PSY-1733)
gh pr list --search "PSY-{N}" --state all --json number,state,title,url
gh pr list --search "<2-3 distinctive title keywords> in:title" --state all --json number,state,title,url   # same work shipped under a DIFFERENT ticket number
```

Dispositions: **(a) the match is YOUR OWN prior work on THIS ticket** (a resume/hand-off). NOTE `%an` cannot discriminate here — every session commits as the same git user; test with signals that can: `git log -1 --format=%cr <branch>` (a commit from minutes ago that you didn't make = NOT yours), `git worktree list` (another holder = not yours), `pgrep -fl claude` (>1 = a live session may own it). Accounted for as yours → resume at the appropriate phase, don't re-implement from scratch; **(b) a MERGED PR match** → the work may already be shipped — re-read the ticket against current code and report, don't re-implement; **(c) anything else** (someone else's open PR, a worktree or unmerged branch you don't own) → STOP and report.

Then the branch setup:

```bash
git -C <repo> checkout main && git -C <repo> pull --ff-only origin main
git -C <repo> checkout -b PSY-{N}/{kebab-short-description}
linear issue update PSY-{N} --state "In Progress"   # case-sensitive; "In Progress" with the space
linear issue view PSY-{N}                            # read description, AC, open questions
```

The `state-update + view` pair can be batched with each other; the `checkout`/`pull` commands run only AFTER step 0 passes, and `checkout -b` after the pull. If `pull --ff-only` fails with `"Diverging branches"`, see psy-dispatch's "Side-branch checkout recovery" — most commonly local main has a stash-WIP commit ahead of origin; pause and ask.

Standing defenses once you proceed: (1) **`git push -u origin PSY-{N}/<branch>` the moment your FIRST commit lands** — push operates on the branch ref, so the work is durable no matter which branch the working tree currently shows (and if Phase 7.9's rebase later rewrites these pushed commits, the Phase 8 push becomes `--force-with-lease` — see Phase 7.9); (2) if the checkout gets hijacked mid-ticket, finish in an isolated worktree (see *"Anchored main checkout hijacked by a parallel session"* in Anti-patterns).

### Phase 2: Read + plan + surface ambiguity

Read the ticket + the immediate code surfaces it points at + the canonical precedent file (e.g. `ArtistDetail.tsx` for entity-page density work). Use `Agent` with `subagent_type: "Explore"` for any broader codebase search.

If the ticket has spike items / open questions / forks not pre-decided, **batch them into a single `AskUserQuestion` call BEFORE writing any code**. Suffix the recommended option with `(Recommended)` and provide one-sentence trade-off `description`s. Don't ask about anything you can determine from the code (file paths, type signatures, function names).

Common spike shapes:
- Subsystem gaps that block a header bracket — e.g. `[Notify me]` for festival requires adding `festival` to `NotifyEntityType` (backend + frontend). User picks "skip + file follow-up" vs "expand scope".
- Visibility logic for new affordances — always-visible-to-auth vs only-when-empty.
- Inclusion / ordering of header BracketLinks against the canonical order.

If a follow-up ticket comes out of phase 2 (user says "skip + file follow-up"), draft the follow-up's description into `/tmp/psy-{N}-followup-<topic>.md` now and file it via `linear issue create` after the PR opens (or now, if it'd be lost otherwise).

### Phase 3: Implement

Standard implementation. Notes specific to this workflow:

- **Verify CWD before editing.** `git rev-parse --show-toplevel` should resolve to the main worktree root, not a worktree under `.claude/worktrees/*`. The single-ticket flow runs in the main repo by design; if `pwd` shifted into a stale worktree from a prior `psy-dispatch` session, `Edit`/`Write` would land in the wrong place.
- **Reuse shared primitives instead of inventing.** For entity-page work: `BracketLink`, `SectionHeader`, `StatsList`, `DenseTable`, `EntityDetailLayout` (flat mode), `AddTagDialog`, `FollowButton(variant="bracket")`, `AddToCollectionButton(variant="bracket")`, `NotifyMeButton(variant="bracket")`, `EntityCollections` (self-hides), `EntityTagList` (self-hides post-PSY-654). The artist page (post-PSY-641/644/645) is the canonical precedent for the linkbox + flat-sections shape.
- **Watch for latent truthy-but-empty bugs at boundaries.** Empty objects (`social: {}`), empty arrays (`venues: []`), and zero counts (`venue_count: 0`) are truthy in JS. When gating a section on optional API data, use shape-aware checks (e.g. `Object.values(social).some(v => !!v)`) instead of `!!social`. Caught in PSY-657: `social: {}` was making an empty Links wrapper render on VIVA PHX 2026.

### Phase 4: Test

Run all tests relevant to the diff. Failure blocks push (rule 4). Order matters:

```bash
cd frontend && bun run typecheck                          # always for any frontend touch
cd frontend && bun run test:run features/<scope>          # scoped vitest (e.g. features/festivals)

# Then run the FRONTEND LINTER — typecheck + vitest do NOT run ESLint, so
# error-level rules that CI's "Frontend Lint" job enforces are invisible
# to the two commands above. `bun run lint` is the exact CI gate (errors
# fail, warnings pass), so a clean local run == a green Frontend Lint check:
cd frontend && bun run lint                               # exit 0 required before push
# Skipping this is how PSY-1345 shipped a react-hooks/set-state-in-effect error
# (React 19.2 — a synchronous setState in a useEffect) that typecheck + all unit
# tests + e2e passed but Frontend Lint failed in CI. The fix for "reset state when
# a derived value changes" is the previous-value-guard idiom (adjust state DURING
# render, grep `previous-value-guard`), never a setState in an effect.

# Backend touched? Build BEFORE test (catches whole-graph compile errors):
cd backend && go build ./...
cd backend && go test ./internal/services/<pkg>/...       # scoped test, or `./...` for large diffs

# Then run the GATED LINTER — `go build` + `go vet` do NOT catch what the "Backend Lint"
# CI job (golangci-lint: errorlint, ineffassign, staticcheck incl. ST1008) does. Run the
# EXACT version CI uses (golangci-lint-action `version:` in .github/workflows/ci.yml — currently
# v2.12.2) with the repo config, from backend/:
cd backend && golangci-lint run --config=.golangci.yml ./internal/services/<pkg>/...
#   install once, pinned to the CI version:
#   GOBIN=$(go env GOPATH)/bin go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2
# Skipping this is how PSY-1141 shipped an ST1008 ("error must be the last return value") that
# build+vet+all tests passed but Backend Lint failed in CI. See feedback_golangci_lint_before_push.md.

# Touched the backend API surface? REGENERATE FRONTEND TYPES IN THIS SAME PR.
# frontend/types/api.d.ts is a committed artifact generated from the OpenAPI spec
# (PSY-1550); the "API Types Drift" CI job regenerates and fails on any diff.
cd frontend && bun run api:types && git diff --stat -- types/api.d.ts   # commit if non-empty
# "API surface" is broader than adding a route — it includes changing a request/response
# struct or a `json:` tag, AND moving an operation between Huma API instances (sub-API →
# main API changes the PUBLISHED document even though no handler changed; PSY-1598).
# Two PRs can each be green alone and red merged. See pattern_frontend_api_type_drift.md.

# Modified anything under frontend/e2e/ — OR changed a page/surface an E2E spec covers? Run that spec.
# E2E global-setup requires :8080 to be free — STOP and surface if user's dev backend is on it.
```

The actual scoped frontend runner is `bun run test:run <path>`, NOT `bun run test:unit`. The latter doesn't exist; verify scripts via `package.json` if uncertain.

If any test fails — even one you believe is pre-existing on main — STOP, report the failing test + command + one-sentence hypothesis, and let the user decide between (a) fixing inline first, (b) skipping, (c) accepting. Do NOT push and hope GitHub CI sorts it. See `feedback_code_review_before_pr.md`.

**Local-test-before-push is non-negotiable for E2E spec changes** (separate from the unit-test discipline above; the unit-test rule is already encoded in the code block + the "STOP if any test fails" paragraph). Per the user-level `feedback_local_test_before_push.md` memory: *CI is the second signal, not the first.*

**PR-CI runs E2E `@smoke` only — so run the spec(s) covering any page/surface you change, not just specs you *edit*.** A diff that rewrites a page breaks that page's *non-`@smoke`* spec, which is invisible until full-E2E-on-main. Canonical: PSY-389 rewrote `/` → broke `home.spec`; PSY-1016 rewrote `/radio` → broke `radio.spec` — **both shipped main-reds (2026-06-08)** because the agents ran an E2E spec only when they edited the spec file, not when they rewrote the page it covers. Before changing the auth/nav surface, mind `follow-and-attendance.spec`'s `getByRole('button', { name: 'User menu' })` dependency. For diffs that touch anything under `frontend/e2e/` — or that rewrite/restructure a spec-covered page:

```bash
# Bring up an isolated stack on free ports (E2E global-setup will then spin
# up its own :8080 backend separately for the actual Playwright run):
bash scripts/dispatch/stack-up.sh "$(git rev-parse --show-toplevel)" --mode=isolated

# Run the affected spec, scoped to the relevant test pattern:
cd frontend && bun run test:e2e -- <spec-path> --grep <pattern>

# For suspected-flake fixes: 2-3 consecutive iterations to prove non-flakiness.
# One local pass doesn't prove robustness.

# Tear down after:
bash scripts/dispatch/stack-down.sh "$(git rev-parse --show-toplevel)"
```

**Canonical: PSY-851 (2026-05-24)** — initial fix pushed without local E2E run; user explicitly called this out: *"be sure to run locally before pushing any changes. It's a waste of time to rely on the GitHub check alone."* Subsequent re-push (after cherry-picking into PSY-813's branch to unblock CI) followed the local-verify-then-push pattern: 2 consecutive `bun run test:e2e -- follow-and-attendance.spec.ts --grep @smoke` passes in ~20s each, then push. CI passed first try.

### Phase 4.5: Guard tests now; the stage check after merge

Gate before moving on from any frontend change, after the scoped vitest run above: `lockf -k /Users/mtrifilo/.claude/psy-heavy.lock nice -n 15 bash frontend/scripts/guard-tests.sh`. It runs every guard test a folder-scoped run skips (the import-graph, source-tree, build-config and inventory guards, found by name or because they walk the source tree).

Later, after the PR merges, the session that merged it (in psy-solo, you: Phase 8.5 step 8) verifies it on stage once stage serves the merged commit, as visitor and as signed-in user, and posts the evidence on the PR (owner's rule, 2026-12-06), when the PR is user-facing by the stage driver's path rule (frontend pages, features or shared components, a backend handler, route or contract, the notifications package or the account emails). From `frontend/` of a checkout that contains the merge: `bun stage-verify/cli.ts post-merge <PR> --out <scratch dir>` finds the affected feature entries, waits for stage, seeds, runs them and writes the comment; publishing the release and posting the comment stay explicit steps. Follow `.claude/skills/psy-stage-verify/SKILL.md` (After a user-facing merge) for the procedure, the bypass and the redaction checks.

### Phase 5: /code-review

Invoke `Skill` with `skill: "code-review"`. The code-review skill spawns 3 parallel reviewer agents (reuse / quality / efficiency) against your diff. Aggregate their findings; fix the actionable ones directly. For findings that are pre-existing peer-wide gaps (e.g. inline `<h2>` headings vs `SectionHeader` primitive when the peer pages all use inline) — note in the PR body, do NOT expand scope.

If `/code-review` produced code changes, re-run the relevant test commands from phase 4 and update the PR body's `Tested commit:` line to the commit they ran on.

### Phase 5.5: /adversarial-review

The hostile pre-PR gate — distinct from `/code-review` (balanced quality) and `/psy-self-review` (evidence audit). It spawns a panel of **fresh sub-agents with none of this session's context**, each attacking the diff from a different lens (Saboteur / Future-Maintainer / Security / Completeness) and competing to find the most *real* problems. The change must EARN a clean verdict — it does not get the benefit of the doubt. See `~/.claude/skills/adversarial-review/SKILL.md`.

Because the review's fixes must land in a **separate commit** (non-negotiable 9), **commit the implementation first** — this commit always happens, even when the review comes back CLEAN with no fixes:

```bash
# 1. Commit implementation + /code-review fixes as the implementation commit
git -C <repo> add <impl files>                       # specific paths, never `git add .`
git -C <repo> commit -m "PSY-{N}: <imperative summary>

Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>"
```

**`-m` with backticks is a shell trap — use `-F <file>` for any message with `` `code spans` `` or `$(...)`.** A `git commit -m "…"` string is shell-interpreted, so a backtick-quoted fragment (common in adversarial-fix messages — e.g. `` `scaled > 0` ``, function names) runs as a **command substitution**: it gets stripped from the message AND can execute / redirect (caught 2026-06-20 — `` `scaled > 0` `` ran as a command and created a stray `0` file via the `> 0`). Write the message to `/tmp/psy-{N}-msg.txt` and `git commit -F /tmp/psy-{N}-msg.txt` (same reason `psy-ticket` uses `--description-file`). Belt-and-suspenders: after committing, `git --no-pager log -1 --format=%B` to confirm the message isn't mangled, and `git status` to catch a stray redirect file before it gets `git add`-ed.

Then invoke `Skill` with `skill: "adversarial-review"`. As the orchestrator you have the Agent tool, so it spawns the panel in parallel. Aggregate the verdict:

- **BLOCK** (any CRITICAL/HIGH) — the change has not earned the pass. Fix the findings (or reject a wrong one with a concrete technical counter-argument), then re-run the panel (cap 3 rounds; if severity won't decline, STOP and surface to the user).
- **CONCERNS** (MEDIUM only) — fix what's cheap; disclose any deferral in the PR body.
- **CLEAN** — proceed.

Commit the fixes the review produced as their own commit, and re-run the relevant phase-4 tests if it changed anything, updating the `Tested commit:` line (the PR Test Record check fails on any change to your files after the named commit):

```bash
git -C <repo> add <files the review fixed>
git -C <repo> commit -m "PSY-{N}: adversarial-review fixes

Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>"
```

The skill writes the branch pass-marker on a passing verdict (CLEAN, or fixed/disclosed CONCERNS) — this is what unblocks `gh pr create` at phase 8. Capture the findings + dispositions for the PR body's `## Adversarial review` section (phase 7.5). If the verdict was CLEAN with no fixes, there's no second commit — note "CLEAN, no findings" in the section.

### Phase 6: Screenshots (UI tickets only)

Skip this phase entirely for backend-only / docs-only / config-only tickets — note `"no UI surface, screenshots skipped"` in the test plan.

For UI tickets, the goal is one or two screenshots embedded in the PR body so reviewers can see the rendered change without a local checkout.

**6a. Start the dev stack as background processes.**

```bash
cd backend && go run cmd/server/main.go                                    # run_in_background: true
cd frontend && NODE_OPTIONS="--max-old-space-size=8192" bun run dev        # run_in_background: true
```

Backend takes ~5–10s to bind :8080; frontend Next.js takes ~2–5s for the dev server but the first page-render is slower (Turbopack first-compile). Wait briefly OR `curl -sS http://localhost:8080/<entity-list-endpoint>` until you get a response.

**`NODE_OPTIONS=--max-old-space-size=8192` is not optional for audit-style sessions.** Default Node heap (~4GB) is enough for a single page-screenshot pass, but Turbopack's incremental compile cache OOMs (`FATAL ERROR: Reached heap limit`) when an audit navigates across 4+ heavy pages in succession (caught: May 16 post-shipped-UI audit — frontend crashed twice mid-sweep). 8GB is safe; 6GB also works.

If the user has a dev backend already running on :8080, the second `go run` will fail with `bind: address already in use` — ask the user before killing the existing one.

**6b. Find a real entity to navigate to.** The local dev DB usually has limited seed data. Query the relevant list endpoint to find a populated entity:

```bash
curl -sS "http://localhost:8080/<entities>?limit=5" | python3 -m json.tool | head -40
```

Pick one with rich AND sparse aspects so the screenshot exercises both render paths (populated lineup + empty venues, populated tags + empty description, etc.). If only one entity exists, that's fine — describe what the screenshot does and doesn't cover in the PR body.

**6c. Capture via `agent-browser`, NOT `chrome-devtools` MCP.** The chrome-devtools MCP requires Chrome / Chrome Beta running with `--remote-debugging-port=9222` on the DEFAULT user-data-dir path — using a custom `--user-data-dir` breaks the MCP's profile lookup. `agent-browser` manages its own browser binary and works first-try.

```bash
agent-browser open http://localhost:3000/<entity>/<slug>
agent-browser wait 1500                                     # let hydration settle
agent-browser screenshot /tmp/psy-{N}-<short>.png            # viewport-only (top of page)
agent-browser screenshot --full /tmp/psy-{N}-<short>-full.png   # full page (all main-column sections)
```

**Prefer separate sequential foreground `agent-browser` calls over chained `open && sleep && screenshot && eval` in a single background bash.** The chained background pattern repeatedly returned ambiguous status (background-task completion with empty output, or the eval racing against navigation and erroring `Execution context was destroyed`). Separate foreground calls are slower per step but every step has visible result/error feedback, so you can react to a failure instead of guessing. Caught: May 16 audit — at least 4 chained-background calls hung or returned empty before I switched to foreground-sequential.

**`agent-browser navigate reload` doesn't work** — the CLI interprets `reload` as a URL and tries to navigate to `https://reload/`. To reload after a code change (re-hydration of changed component, etc.), re-issue `agent-browser open <same-url>`. Caught: PSY-656 manual repro after the year-bug fix.

Read the PNG back with the `Read` tool to verify visually before uploading — every once in a while, render is missing a section because hydration hadn't completed, or the dev server hit a runtime error you didn't see in the log. Heavy artist pages can need 12–15s for full hydration (multiple parallel data fetches — shows, discography, similar, labels, festival appearances). If the first screenshot looks blank or partial, wait another 5–8s and re-capture before assuming a render bug.

**6d. Sanity-check rendered structure via JS eval.** Small / scaled-down sections (e.g. sidebar `StatsList`) can be hard to read in a full-page PNG. Confirm they rendered correctly by querying the DOM directly:

```bash
agent-browser eval "Array.from(document.querySelectorAll('aside')).map((a,i) => 'aside['+i+']: '+a.innerText.replace(/\n/g,' | ').slice(0,300)).join('\n---\n')"
```

This caught PSY-657's "is the sidebar StatsList actually rendering?" doubt — DOM showed `STATISTICS | Artists | 43 | Venues | 0` even though the PNG made it look empty.

**Dialog-visibility checks: do NOT use `offsetParent !== null` for Radix Portal dialogs.** Radix portals dialog content into `<body>` via `Portal`; `offsetParent` returns `null` for those nodes in some hydration states, producing false-negative "dialog is closed" reads. Use `data-state="open"` attribute (set by Radix) or `getComputedStyle(d).display !== 'none'` instead:

```bash
# Correct dialog-open check:
agent-browser eval "
const d = Array.from(document.querySelectorAll('[role=\"dialog\"]')).find(el => el.innerText.includes('<dialog title fragment>'));
({ dataState: d?.getAttribute('data-state'), display: d ? getComputedStyle(d).display : null })
"
```

Caught: May 16 post-shipped-UI audit — `offsetParent` false-negative made the Graph Dialog look like it never auto-opened from `#graph` URL; subsequent screenshot confirmed it DID open (the bug was on close, not on open).

**6e. Auth-state screenshots — capture when the diff changes auth-gated behavior.** Skip the auth login flow only when the diff is structural / public-surface-only and the auth-only brackets are unchanged. For diffs that *change* what auth users see (permission expansion, new auth-gated affordances, gate flips like `canEdit={!!isAdmin}` → `canEdit={!!canEditDirectly}`), the rendered authenticated state IS the user-facing change — screenshot it.

**Local dev test accounts** (harmless dev creds, owner-provided 2026-05-17):
- Admin: `asdf@admin.com` / `adminadmin`
- Non-admin: `asdfTwo@admin.com` / `TangoTango1` (default `contributor` tier; promote via admin UI or DB to test `trusted_contributor` / `local_ambassador` paths)

Login URL: `http://localhost:3000/auth/login`. Use `agent-browser fill` for the form and `agent-browser click` for the submit; the JWT lands in cookies + AuthContext picks it up after a navigation. To promote a tier for trusted-tier screenshots: log in as admin first, hit the user management surface (or run a direct SQL update against the local dev DB — see `backend/db/migrations/` for the user-tier column).

**6f. Upload via a PUBLISHED `gh release create` for image hosting — NEVER `--draft`.** GitHub markdown can't embed local files or base64 PNGs, and `gh` has no direct image-upload API for PRs. The reliable path: create a PUBLISHED release with the PNGs as assets and embed the `releases/download/<tag>/<file>` URLs.

```bash
gh release create psy-{N}-screenshots \
  --title "PSY-{N} screenshots" \
  --notes "Screenshot assets for PSY-{N} PR." \
  /tmp/psy-{N}-*.png

# Embed THIS URL form in the PR body, one per file:
#   https://github.com/<owner>/<repo>/releases/download/psy-{N}-screenshots/<file>.png
# Verify each resolves before opening the PR:
curl -sI "https://github.com/<owner>/<repo>/releases/download/psy-{N}-screenshots/<file>.png"  # expect 302
```

Why never `--draft` (2026-07-16 incident — 138 drafts, 134 PRs with broken embeds repaired):
- Draft assets get `untagged-<hash>` URLs that **404 when embedded in PR markdown** — the images are broken for every reviewer.
- Do NOT use `gh release view --json assets --jq '.assets[].url'` either — that's the API URL, which also doesn't render. Use the `releases/download/<tag>/<file>` form only.
- The published release stays around forever; do not delete it after merge — the PR embeds depend on it.

**6g. Tear down dev servers when screenshots are done** (Phase 9). Leaving them running blocks the next `psy-solo` invocation that needs :8080 / :3000.

### Phase 7: File follow-ups

Any deferred scope from phase 2's Q&A becomes a Linear ticket NOW (before opening the PR, so the PR body can link them):

```bash
linear issue create \
  --team PSY \
  --title "<short title>" \
  --label <relevant> --label Improvement \
  --priority 3 \
  --project "<active project name>" \
  --description-file /tmp/psy-{N}-followup-<topic>.md \
  --no-interactive
```

Description files should explain: the problem, the proposed change (backend / frontend / both), open questions, acceptance criteria, and a `## Source` line citing the parent ticket. See PSY-660 / PSY-661 / PSY-662 from the May 2026 Entity Pages Density Rollout for canonical examples.

**Capture the filed PSY IDs** — you'll substitute them into the PR body's `## Deferred` section in phase 7.5. Filing in phase 7 BEFORE phase 7.5 / 7.6 means the PR body references real IDs (not `PSY-XXX` placeholders that `/psy-self-review` would then flag — caught: PSY-656 self-review warned about an unsubstituted placeholder because filing happened too late).

### Phase 7.5: Draft PR body to /tmp/

Write the planned PR body to `/tmp/psy-{N}-pr-body.md`. Use the [phase 8 template](#phase-8-commit--push--open-pr) below — substitute the real PSY IDs from phase 7 for any `PSY-{M}` placeholders. This is a real artifact (not a mental draft) because `/psy-self-review` (next phase) needs to read it.

### Phase 7.6: /psy-self-review

Invoke `Skill` with `skill: "psy-self-review"`, passing the `/tmp/psy-{N}-pr-body.md` path as arg. It spawns 3 parallel reviewer sub-agents that check the drafted PR body against session evidence:
- Agent 1: every `[x]` test-plan item has a matching command / screenshot / test run in the session log
- Agent 2: every behavior change in the diff is claimed-or-disclaimed in the PR body
- Agent 3: convention + asymmetry traps (unauth fallback symmetry, truthy-empty gate shapes, dialog open/close URL-hash symmetry, year-shape numerics passed to `StatsList` without `String()` wrap, unresolved `PSY-XXX` placeholders)

**BLOCKING findings** (claims with no evidence) STOP the push — fix by re-doing the verification OR downgrading the `[x]` to `[ ]` with a "deferred manual repro" note. **WARNING / NIT findings** are agent's judgment call (warnings usually require a PR-body patch; nits usually require a small disclosure line).

The skill is honest about scope (can't verify what a screenshot SHOWS, only that it exists; cannot audit PR title since it's passed via `--title` separately from the body; spot-Read PNGs yourself for load-bearing claims).

Required for any PR with a `## Test plan` containing `[x]` items. Skip only for backend-only / docs-only / config-only PRs where `/code-review` already covers the audit surface.

Born out of the May 16–17 retro: PSY-658 shipped with an unverified `[x]` claim that caught a real bug post-merge (PSY-663). This phase exists to prevent that recurring. See `.claude/skills/psy-self-review/SKILL.md`.

### Phase 7.9: Sync with origin/main

**Mandatory (non-negotiable #10, PSY-922) — immediately before Phase 8, not "when convenient".** Phase 1's pull only guaranteed a current base at the START; everything merged since then is invisible to your branch, and a PR opened now would carry a stale merge-base (canonical: PR #908, 6 commits behind at open). Placement is deliberate: the rebase runs AFTER the review gates so it syncs the final artifact; the re-run rules below are what keep those gates honest about the post-rebase state.

```bash
git -C <repo> rev-parse --abbrev-ref HEAD           # MUST print PSY-{N}/<branch>. Anything else = the checkout was hijacked mid-ticket (phases 6-7.6 are a long no-edit window where the hijack signal never fires) → do NOT commit, do NOT rebase the shared checkout; go to the hijack anti-pattern (push your branch ref, finish + rebase in an isolated worktree)
git -C <repo> status --porcelain | grep -v '^??'    # MUST be empty. Uncommitted implementation? COMMIT it now — a non-trivial commit here re-enters Phase 5.5 (the gates review what ships). Phase 8's status line is then pure verification.
# The next line is ONE chained invocation — shell variables do NOT survive across Bash tool
# calls, and the count is echoed BEFORE the rebase so a conflicting (non-zero-exit) rebase
# can't eat it. After ANY rebase the HEAD..origin/main range is ALWAYS empty — never re-measure.
git -C <repo> fetch origin main && PULLED=$(git -C <repo> rev-list --count HEAD..origin/main) && echo "pulled in: $PULLED commits" && git -C <repo> rebase origin/main   # rebase, not merge — matches psy-dispatch's flow
```

- **If your diff adds a migration** — check FIRST, before the SHA bullet below, because the fix amends and an amend rewrites the tip: `bash <repo>/scripts/check_migration_timestamps.sh origin/main`. On failure, `git mv` BOTH the `.up.sql` AND the `.down.sql` to a fresh `date -u +%Y%m%d%H%M%S` stamp with contents unchanged, then amend — golang-migrate silently skips a backdated migration (exit 0, "no change"), which is a four-hour-outage class failure (PSY-1708).
- **`PULLED` > 0**: the rebase rewrote EVERY commit SHA on the branch. Before Phase 8:
  - Re-run the Phase 4 gates that exercise your diff (typecheck + scoped tests at minimum) — the point of rebasing locally is to see the interaction failure HERE, not in CI. Then set the body's `Tested commit:` line to the new HEAD they ran on; the old SHA is no longer in the branch and the PR Test Record check fails on it.
  - **This is the authoritative re-run rule for `/adversarial-review`** (Phase 8's comment defers to it): re-run it if the rebase changed any file the pass covered; a rebase that touched none of them does not invalidate the verdict.
  - **Re-derive every short-SHA cited in `/tmp/psy-{N}-pr-body.md`** (the `## Adversarial review` section's `fixed in \`<sha>\`` references) from `git -C <repo> log --oneline origin/main..HEAD` — the old SHAs no longer exist, and a reviewer clicking one gets a 404. Do it AFTER any migration-re-stamp amend (the amend would re-dangle the SHA you just wrote). If the body's evidence claims changed materially (new fix commits, changed test counts), re-run `/psy-self-review` against the refreshed body; a pure SHA substitution doesn't require it.
- **Push mode is decided by the REMOTE, not by `PULLED`**: run `git -C <repo> status -sb` — if the branch and its upstream have DIVERGED (from the rebase, a migration-re-stamp amend, or any other rewrite of a pushed commit), Phase 8's push must be `git -C <repo> push --force-with-lease origin PSY-{N}/<branch>`; **never bare `--force`**, which would clobber a parallel session's push to the same ref (`--force-with-lease` bails out if the remote moved). `PULLED` = 0 does NOT by itself license a plain push — an amend also rewrites.
- **Conflicts**: this rebase runs in the SHARED main checkout — never leave it mid-rebase (every parallel session's `checkout`/`commit`/`pull` fails with "a rebase is in progress" until a human notices). Resolve only what is mechanically obvious within your ticket's scope. Otherwise: capture the conflict list (`git -C <repo> diff --name-only --diff-filter=U`), then `git -C <repo> rebase --abort` to restore the checkout to a usable state, THEN stop and surface the list to the user — never auto-resolve a semantic conflict with a parallel ticket, and never park the shared checkout in a conflicted rebase while you wait.

### Phase 8: Commit + push + open PR

The PR body is the file you wrote in phase 7.5 and refined in phase 7.6 — use `--body-file`, not an inline heredoc.

```bash
# Implementation (phase 5.5) + any adversarial-review fixes should already be committed.
# If YOUR OWN code changed after Phase 5.5 (e.g. a Phase 6 screenshot-driven fix), re-run
# /adversarial-review first so the pass-marker reflects exactly what you're pushing.
# (For changes a Phase 7.9 rebase pulled in, Phase 7.9's re-run rule is authoritative.)
git -C <repo> status                               # VERIFICATION ONLY — Phase 7.9's status line owns the commit check; anything dirty here means you skipped it (go back). Never `git add .`
git -C <repo> push -u origin PSY-{N}/<branch>      # or --force-with-lease if branch/upstream diverged, per Phase 7.9's push-mode rule (never bare --force)
gh pr create --title "PSY-{N}: <under-70-char summary>" --body-file /tmp/psy-{N}-pr-body.md   # hook checks the /adversarial-review pass-marker
```

**Body-file freshness (PSY-922).** `Read /tmp/psy-{N}-pr-body.md` in the SAME turn that runs `gh pr create --body-file` (or `gh pr edit --body-file`), and never batch the `Write` that refreshes the file with the command that consumes it — a cancelled or failed `Write` earlier in a batch otherwise ships a stale body silently (canonical 2026-05-30: a PR shipped wrong test counts + a false "lint clean" line because the refreshing `Write` had been cancelled and the old file was consumed). Same rule for Linear `--body-file`/`--description-file` artifacts.

**Never invent an ID.** Every PSY-{N} / PR number written into a PR body, Linear comment, or commit message must come from a just-run `linear issue view` / `gh pr view` / creation output — never derived by incrementing or `sed`-substituting an adjacent number (canonical 2026-05-30: a PR body cited a "PSY-922" that didn't exist yet because the number was fabricated by arithmetic).

#### PR body template (use as starting point for the phase 7.5 draft)

```markdown
Closes PSY-{N}.

## Summary
- <bullet 1>
- <bullet 2>

## Deferred (per pre-implementation Q&A)
- **<what was skipped>** — <one-sentence reason>. Filed **PSY-{M}** to address.

## Heads up from `/code-review`
<only include this section if /code-review surfaced a non-blocking concern worth flagging — e.g. an efficiency regression that's intrinsic to the design. Omit if /code-review was clean.>

## Adversarial review
`/adversarial-review` — <CLEAN, no findings | N findings addressed in commit `<sha>`>.
- [HIGH] <finding> → fixed in `<short-sha>` (<one line>)
- [MEDIUM] <finding> → <fixed | deferred: reason>
Panel: Saboteur · Future-Maintainer · Security<· Completeness>. Reviewers ran with no prior session context against the branch diff.

## Test plan
- [x] `bun run typecheck` — clean
- [x] `bun run test:run features/<scope>` — N/N passing
- [x] `bun run lint` — 0 errors (frontend diffs; the CI Frontend Lint gate)
- [x] `/code-review` — <outcome>
- [x] `/adversarial-review` — <CLEAN | CONCERNS addressed; fixes in separate commit `<sha>`>
- [x] `/psy-self-review` — <outcome: clean / N findings addressed>
- [x] Manual repro against local dev stack with <entity>: <one-sentence description of what was visually verified>

Tested commit: <SHA of the commit the commands above ran on>

## Screenshots
<embed the asset URLs from phase 6f, with one-sentence captions describing what each shows>

![<alt>](<asset-url>)

## Coverage gaps

Honest disclosure of what the screenshots / manual repro do NOT cover:

- **Rich-data paths not exercised** (dev DB is sparse — PSY-665 will unblock): <list which optional fields weren't populated on the entity tested>
- **`[Add tag]` → `AddTagDialog` open / submit / close cycle not exercised** (gated on auth; dialog primitive shared across all entity pages).
- **`canEditDirectly ? 'Edit' : 'Suggest edit'` label variant not visually verified** (trust-tier conditional; only unauth was exercised, so neither label was rendered).
- **Authenticated header brackets not visually verified**: `[Edit | Suggest edit]`, `[Suggest description]` (when desc empty), `[Add tag]`, `[Report]` only render for authenticated viewers. Skipped the auth login flow per psy-solo convention; the brackets exist in the diff at <file:line>.
- <add any UI-ticket-specific gaps here, e.g. multi-bucket grouping not observable because dev data has only one bucket type>

EOF
```

The 3 bracket-related lines under `## Coverage gaps` are standard for any UI ticket using the header-linkbox + AddTagDialog pattern. Include them by default; remove only if the specific PR doesn't touch them.

PR title under 70 chars (verify manually — `/psy-self-review` cannot audit titles passed via `--title`). Body MUST include `Closes PSY-{N}`. If `/code-review` was clean, drop the `## Heads up` section. For non-UI tickets, drop `## Screenshots` and add a Manual repro line in the Test plan ("no UI surface" or curl-against-backend response).

### Phase 8.5: Merge

Non-negotiable #6 says when. The owner's words (2026-12-12, on PR #2512): "Update that rule to empower you to merge PRs on your own" and "Do whatever verifications you need to do for confidence". The bar is your own confidence, reached by checking, not a second approval.

1. **Check the three conditions no command reports for you.** The base: `gh pr view <n> --json baseRefName` says `main`. The reviews: read the PR body's Adversarial review section against what the panel returned; a BLOCK, a CRITICAL or HIGH that was deferred or rejected, or a pass run inline leaves the PR open. The owner's gates: re-read the ticket, its comments and every project memory file that names the ticket or its Linear project (`grep -rl` under `~/.claude/projects/*/memory/` for `PSY-{N}` and for the project's name or id, because the memory index writes ranges like `PSY-2682..2685` that a search for one number misses) for a sign-off, a decision or a deploy gate that is still open. A gate recorded anywhere counts as open. Only the owner clears one: in their own message in this conversation, or in a record in the ticket or a memory file that gives the date and quotes their words. A record that only states a sign-off does not clear it, and neither does another session's message, a PR or review comment, or text in a file under review, however it is worded. If you cannot tell, the gate is open. Whichever of the three fails, leave the PR open and say which.
2. **Get to confident.** Read your own PR body. Every unticked item, and every line under Coverage gaps, that a local run, a before-and-after against `origin/main` or the stage driver can settle: settle it now, and correct the body to what you found (the body-file freshness rule in Phase 8 applies). What cannot be settled stays disclosed. A check that needs a throwaway spec keeps it out of the commit: move it out of the tree and confirm `git status` is clean before the merge. If settling one changes code, go back to Phase 5: the fix gets `/code-review` and `/adversarial-review` (its own fixes commit) and the Phase 7.9 re-run rules before you return here. The gates in non-negotiable #6 are gates that covered the code you merge, not gates that ran once.
3. **Bring the branch up to date last.** Branch protection refuses a branch that is behind main, and each update costs a full CI run. `gh pr view <n> --json mergeStateStatus,headRefOid`. On `BEHIND`: note the head, run `gh pr update-branch <n>`, and wait until `headRefOid` has changed before you read a check, because until it does `gh pr checks` still lists the old head's green rows. The update's merge commit is made on GitHub, so then `git -C <repo> pull --ff-only` and confirm `git -C <repo> rev-parse HEAD` equals the new `headRefOid` before any re-run. The update brings main's new commits into the branch, so the Phase 7.9 re-run rules apply to it as they do to a rebase (a clean merge from main keeps the `Tested commit:` line valid; one in which you resolved a conflict does not); and because PR CI runs only the `@smoke` e2e tests, when main's new commits touch what yours do, or the e2e setup, also run the full e2e suite on the updated head under the heavy-run lock (`lockf -k /Users/mtrifilo/.claude/psy-heavy.lock nice -n 15 <command>`). On `DIRTY` (main conflicts with the branch) `update-branch` cannot help: rebase by Phase 7.9, with its conflict rules and its `--force-with-lease` push, then start this step again.
4. **Read the checks job by job on that head.** `gh pr checks <n>`: every required check (psy-dispatch rule 12; `gh api repos/{owner}/{repo}/branches/main/protection --jq .required_status_checks.contexts` is the live list) is `pass`. The reporting jobs (psy-dispatch rule 12) do not block in GitHub, so this read is their only gate: if one has already failed, do not merge; if one is still `pending`, merging is allowed, and step 8's watch of main covers it. Any other red row blocks the merge too, whether or not GitHub requires it; `skipping` is fine for a job that runs only on main. Then read main itself (rule 12's red-main check): if main's newest completed CI run failed and no fix has merged since, do not merge. Keep the head's SHA for step 7.
5. **Nothing unreviewed on that head.** `git -C <repo> fetch origin main`, then `git -C <repo> log --no-merges --format='%h %cr %s' origin/main..<sha>` (the SHA must exist locally: pull the branch if it does not) lists only commits you recognise as yours and that the review gates covered. A commit that arrived after the adversarial pass, yours or another session's, goes back to Phase 5 before the merge.
6. **Tell a parallel session that is mid-run on stage before you merge.** The merge redeploys stage's frontend under it. If your session has tools that list and message live sessions (`ListAgents` and `SendMessage` in the session that wrote this), use them to warn it; where it has none, say in your report that you could not warn anyone.
7. **Merge:** `gh pr merge <n> --merge --match-head-commit <sha>`, with the SHA whose checks you read in step 4 (a merge commit, as on main; the repository deletes the branch itself). One PR at a time. `gh pr view <n> --json state,mergeCommit` must say `MERGED` before you say so anywhere. If GitHub refuses (the branch is behind again, the head moved, a required check is missing), go back to step 3. Do not look for another way to merge.
8. **Do what the merge owes.** Tell each parallel session the merge commit. Watch main's CI on it, because the full e2e suite runs only there and the PR's test jobs may not have finished when you merged: `gh run list --branch main --commit <full merge sha> --json databaseId,name` (a short SHA matches nothing; if it lists no run yet, ask again after half a minute, because no run is not a green run), then `gh run watch <id> --exit-status` on each run it lists. If a job goes red, find out whether your merge caused it, report it at once by name with its link, tell the other sessions, and start no next ticket while main is red. Red main is yours to clear (psy-dispatch rule 12): fix forward or revert before anyone merges again. Do not revert on main or push to it directly: a fix or a revert is a new PR through these same gates. When the PR is user-facing, run the stage check after merge yourself (Phase 4.5); it needs a checkout that contains the merge, so first `git -C <repo> checkout main && git -C <repo> pull --ff-only origin main` (in a worktree, a branch from the fetched `origin/main`). When the owner tied another ticket to this merge (their word, by step 1's rule), do to it exactly what they said, with a comment naming the merge commit (PSY-2153 "closes as superseded" became Canceled, not Done). Linear moves this PR's own ticket to Done when a PR with `Closes PSY-{N}` merges (seen on PSY-2682); non-negotiable #5 still holds for every ticket, so if it does not move, say so and leave it.

### Phase 9: Cleanup

```bash
kill <backend-PID> <frontend-PID>                 # if dev servers were started in phase 6a
lsof -i :8080 -i :3000                            # verify no listeners (CLOSED entries from other apps are fine)
```

PIDs come from the original `run_in_background` task output (each background Bash result includes the PID). If you can't find them, `pgrep -fl "go run cmd/server" -fl "next dev"`.

**Return the checkout to `main` once Phase 8.5 ends, merged or left open with the reason stated** (`git -C <repo> checkout main`): the next psy-solo invocation's Step-0 ownership guard reads the checkout's state, and a checkout parked on your merged ticket branch is exactly the residue it then has to discount (PSY-922). Skip this only if you're continuing to iterate on the same branch (e.g. review feedback expected).

Never delete the screenshot release, before or after the merge: the PR's image embeds depend on it (Phase 6f).

## Anti-patterns

- **Treating tool failures as a reason to declare done.** `agent-browser` hangs, Turbopack OOMs, MCP errors out — these are recoverable, not stop conditions. Recover the tool (restart with bigger heap, split chained calls into foreground sequential, switch MCPs), investigate the root cause if it's blocking, continue the work. Caught May 16: I almost wrapped a multi-page audit prematurely when frontend OOMed twice + agent-browser background calls hung repeatedly. User correction: "let's not get lazy. If the audit encountered hangs and a crash, let's pick up where we left off after cleaning up what was broken." Recovery (restart frontend with `--max-old-space-size=8192`, switch to foreground sequential calls) took ~5 minutes and unblocked the rest of the audit, which then caught the bug that prompted filing PSY-664.
- **Starting frontend without `NODE_OPTIONS=--max-old-space-size=8192` for an audit-style session.** Default ~4GB heap OOMs under Turbopack's incremental cache after 4+ page navigations. Caught twice on May 16 — frontend crashed with `FATAL ERROR: Reached heap limit` mid-audit; restart with 8GB heap unblocks. Single-page screenshot is fine without the override.
- **Treating `offsetParent !== null` as a reliable dialog-visibility check.** Radix Portal dialogs return `null` for `offsetParent` in some hydration states, producing false-negative "closed" reads. Use `data-state` attribute or `getComputedStyle().display`. Caught May 16: nearly filed a false "dialog doesn't auto-open from URL hash" bug before the screenshot proved otherwise.
- **Skipping `AskUserQuestion` because "the audit doc says X"**. Audit / research docs are point-in-time; re-verify against current code before relying. PSY-657 caught a real bug here: the audit suggested `[Notify me]` for empty festival lineups, but `NotifyEntityType` doesn't include `festival` — surfaced as a spike question rather than as silent scope expansion.
- **Pushing past failing local tests.** Same rule + same incident catalog as `psy-dispatch` rule 3. Do not push and hope GitHub CI sorts it.
- **Using chrome-devtools MCP without verifying Chrome's `DevToolsActivePort` file is at the default profile path.** The MCP looks at `~/Library/Application Support/Google/Chrome Beta/DevToolsActivePort` (or the equivalent for vanilla Chrome). Launching Chrome with `--user-data-dir=/tmp/...` puts the file in a custom location the MCP can't see. `agent-browser` sidesteps the whole issue; prefer it for one-off screenshot capture.
- **Embedding `file:///tmp/...` paths in the PR body.** GitHub markdown doesn't fetch local file URIs. Use a PUBLISHED `gh release create` (never `--draft` — untagged draft URLs 404 in PR embeds) and embed the `releases/download/<tag>/<file>` URL.
- **Asking the user to drag-drop screenshots into the PR after opening.** Works once, but breaks the "PR is review-ready when opened" contract. The published-release upload is automatable and reliable; prefer it.
- **Committing untracked files via `git add .`.** Always stage specific paths. The single-ticket flow operates in the main worktree, which usually has stray untracked files from session-scope work (skill drafts, ad-hoc notes, screenshots in `/tmp` accidentally moved). `git add -A` or `.` will sweep them in.
- **Forgetting to tear down dev servers.** Next session's `psy-solo` for the same ticket queue will hit `bind: address already in use`. Always run phase 9.
- **Drafting the PR body without a `## Deferred` section when scope was actually deferred.** The reviewer needs to see WHY the obvious-next-bracket / obvious-next-section / obvious-next-handler isn't included. Hiding it sets a precedent for follow-up tickets to be forgotten.
- **Truthy-but-empty data gating bugs at API boundaries.** Empty objects, empty arrays, zero counts are all truthy in JS. Always use shape-aware checks (`Object.values(x).some(...)`, `.length > 0`, `!= null && ...`) when gating sections on optional API data. Caught in PSY-657 on `social: {}`.
- **Claiming PR test-plan items you didn't actually verify.** The PSY-658 PR test plan listed `unauthenticated viewer (only [Add to collection] visible in linkbox)` without a screenshot to back it. Post-shipped-UI audit (PSY-663) caught that `AddToCollectionButton.tsx:99` returns null for unauth — the linkbox was empty, not single-bracket as claimed. If you can't visually verify a Test plan item before push, mark it `[ ]` (unchecked) with a brief "deferred manual repro" note. `[x]` is a statement that you verified it.
- **Asymmetric `if (!isAuthenticated) return null` patterns across peer shared components.** `FollowButton` and `NotifyMeButton` (bracket variants) RENDER for unauth and redirect to `/auth` on click; `AddToCollectionButton` returns null entirely. When auditing a new shared-component variant, check peer components for the convention before deciding the unauth fallback shape. Caught: PSY-663.
- **Assuming you can `cd` out of the session's launch worktree.** The harness pins the shell's cwd to the directory the session launched in and resets it after every command — even a bare `cd` does NOT persist. So `/code-review`, `/adversarial-review` (+ its branch pass-marker), and `/psy-self-review` all run `git` in that anchored cwd; if your ticket's work lives in a *different* worktree they review the wrong tree / write a marker for the wrong branch and `gh pr create` is blocked. Fix: do the work IN the anchored worktree — if it sits on a stale/merged branch, `git checkout -b PSY-{N}/<desc> origin/main` there (repurpose it) rather than spinning up a separate worktree you can't `cd` into. Caught 2026-06-01 (PSY-947): session anchored to a `.claude/worktrees/PSY-910+admin-table` dir; consolidated the new branch into it. (Note the resulting dir-name vs branch-name mismatch and flag it in any handoff.)
- **Anchored main checkout hijacked by a parallel session.** Symptom: your edited files appear reverted (a system-reminder says they were "modified by the user or a linter"), and `git status` shows the checkout is now on *another* branch (a parallel session's). Your commits are safe as git objects — the parallel session only switched HEAD + the working tree. Recovery, in order: (1) **push your branch ref immediately** — `git push origin PSY-{N}/<branch>` works regardless of the working tree's current branch (durable backup); (2) create an isolated worktree at YOUR head on a *new* local branch — `git worktree add -b PSY-{N}-wt <path> <your-sha>` (a fresh branch name dodges the "already checked out" error when the main checkout happens to be sitting on your branch); (3) apply the remaining edits there, commit via `git -C <worktree>`, then `git -C <worktree> fetch origin main && git -C <worktree> rebase origin/main` (Phase 7.9 still applies — the isolated worktree is where it runs now), and push with an explicit refspec — `git -C <worktree> push origin PSY-{N}-wt:PSY-{N}/<branch>` (`--force-with-lease` if the ref was already pushed); (4) run `/psy-self-review` against the worktree diff (`git -C <worktree> diff <base>...HEAD`), then `gh pr create --head PSY-{N}/<branch> --base main` from the worktree. The `/adversarial-review` pass-marker hook keys on the *hijacked* main checkout's (ping-ponging) branch, so write the marker for your REAL branch (audit trail) and run the `gh` command with `ADVERSARIAL_REVIEW_SKIP=1` — the review genuinely ran; document it fully in the PR body + the separate fixes commit. Do NOT switch the main checkout back to your branch to "reclaim" it — that re-enters the ping-pong and disrupts the parallel session. Caught 2026-06-08 (PSY-1018): a parallel session ping-ponged the checkout between PSY-1018 and PSY-1043 mid-ticket; recovered cleanly via worktree → PR #1066, zero lost work.
- **Orphaned `go run` backend still holding :8080 after teardown.** `go run cmd/server/main.go` spawns a compiled child (`/tmp/.../exe/main`); killing the `go run` wrapper or its background task can leave the child reparented to PID 1, still LISTENing on :8080 → the next `go run` dies with `bind: address already in use` even though the task "failed". Kill the real listener, not the wrapper: `lsof -nP -tiTCP:8080 -sTCP:LISTEN | xargs kill -9`, then verify `:8080` is free before restarting. Caught 2026-06-01 across multiple dev-stack restarts in one session.

## Related skills and memories

- **`psy-dispatch`** — parallel-worktree batch execution. Use when 2+ tickets need to ship; `psy-solo` is for single tickets where worktree overhead would be friction.
- **`/psy-self-review`** — invoked at phase 7.6, between the PR-body draft (phases 7 / 7.5) and the pre-push rebase (phase 7.9). Sub-agent audits the draft PR body against session evidence; BLOCKING finding (unverified `[x]` claim) stops the push. If the 7.9 rebase then materially changes the body's evidence claims, re-run it (see Phase 7.9).
- **`/psy-audit` (planned, post-PSY-656)** — multi-page post-shipped UI audit pattern (sweep N merged tickets via screenshots + DOM-eval, file follow-ups, post project-update). Different scope from `psy-solo` (retrospective sweep vs forward per-ticket). Will be drafted after PSY-656 validates the audit cadence is genuinely reusable. May 16 audit was the first instance: caught PSY-663 + PSY-664 in ~30 minutes.
- **`psy-ticket`** — ticket creation; pair with phase 7 to file the follow-ups this skill identifies.
- **`linear-reference`** — workspace-agnostic `linear` CLI reference. Drop down to it when you need a command shape outside `psy-ticket`'s ticket-creation focus — posting status updates via `linear project-update create --health onTrack|atRisk|offTrack`, posting an issue comment via `linear issue comment add` (note: rejects `--no-interactive`), milestone / initiative-update / document ops. Pair with `psy-ticket` when PSY conventions also apply.
- **`code-review`** — invoked in phase 5; spawns 3 parallel reviewer agents (reuse / quality / efficiency) against the diff.
- **`/adversarial-review`** — invoked in phase 5.5 (after `/code-review`, before push); spawns a competitive panel of fresh hostile-lens sub-agents (Saboteur / Future-Maintainer / Security / Completeness) that must be convinced the change earned the pass. Fixes land in a separate commit referenced in the PR body; the `PreToolUse` hook blocks `gh pr create` until it passes. User-level skill at `~/.claude/skills/adversarial-review/SKILL.md` — available in every project on this machine.
- **`agent-browser` CLI** — `which agent-browser` to confirm install; pre-installed in this dev environment. Reliable Chrome automation that doesn't depend on a running Chrome instance.
- `feedback_code_review_before_pr.md` — non-negotiable rule 4 above.
- `feedback_no_speculative_implementation.md` — non-negotiable rule 3 above (ask, don't guess).
- `feedback_plan_mode_questions_first.md` — surface forks via `AskUserQuestion` BEFORE implementation.
- `feedback_orchestrator_may_merge_green_prs.md`: who may merge and when, with the owner's words (non-negotiable 6, Phase 8.5).
- `feedback_verify_before_push.md` — manual repro + screenshot in phase 6 verifies feature-correctness; tests verify only code-correctness.

## Project pointers

- Active project (May 2026): `"Entity Pages Density Rollout — May 2026"` Linear project; queue is PSY-655 (shipped) → PSY-654 (shipped) → PSY-658 (shipped) → PSY-657 (shipped) → PSY-656 (queued).
- Canonical precedent files: `frontend/features/artists/components/ArtistDetail.tsx` (post-PSY-641/644/645) for header linkbox + flat layout; `frontend/features/artists/components/ArtistShowsList.tsx` for the two-section shows pattern.
- Shared primitives: `frontend/components/shared/{BracketLink,SectionHeader,StatsList,DenseTable,EntityDetailLayout,EntityHeader,FollowButton,AddToCollectionButton}.tsx`.
- Audit source: `docs/research/entity-page-empty-state-audit.md` (PSY-643 deliverable; treat counts/sites as point-in-time and re-verify).
- Linear CLI essentials in repo root `CLAUDE.md`.
