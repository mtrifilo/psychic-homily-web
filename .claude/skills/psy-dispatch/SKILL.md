---
name: psy-dispatch
description: Dispatch a batch of Psychic Homily Linear tickets in parallel git worktrees. Use when the user provides a list of PSY-XXX tickets and asks to "tackle in parallel", "dispatch in worktrees", "batch these tickets", or otherwise work multiple tickets concurrently without blocking each other. One agent per ticket, each in its own isolated worktree, each runs `/code-review` before opening its PR. Resolves ambiguity via AskUserQuestion BEFORE dispatch.
argument-hint: "[PSY-XXX, PSY-YYY, ... or screenshot of Linear list]"
---

# psy-dispatch: parallel-worktree ticket dispatch

Encodes the workflow for taking a batch of PSY tickets and dispatching one parallel-worktree agent per ticket. Built on top of `psy-ticket` (which owns ticket *creation*); this skill owns ticket *execution*.

## When this skill fires

The user provides a list of PSY-XXX tickets along with intent to work them in parallel worktrees. Typical phrasings:
- "Let's tackle PSY-551, PSY-552, PSY-553 in parallel worktrees"
- "Dispatch these tickets" (with a list or screenshot)
- "Work this batch in worktrees so we don't block other agents"
- A pasted screenshot of a Linear project view + "let's do these"

Also fires for the **tail-of-batch single ticket** — when a multi-ticket project sweep has wound down to one remaining ticket and the user invokes `/psy-dispatch` to continue the sweep. Common shape: a prior dispatcher's handoff message lists what shipped and what's "ready to dispatch", and the next session works the remaining ticket. Worktree isolation, background execution, and the same PR flow as the rest of the sweep are still wins; downgrading to inline work just because the count hit one creates an inconsistent tail. Do NOT, however, blindly skip the single-ticket pre-flight: still resolve ambiguity, still move to In Progress, still verify isolation, still run `/code-review`.

Do NOT use for:
- A genuine one-off ticket — no multi-ticket sweep context, no prior dispatcher handoff, the user just wants help with PSY-XXX. Do the work directly; the dispatch overhead isn't worth it when the user is actively pairing.
- A ticket whose only edits land in gitignored paths (e.g. `docs/` in this repo). Worktree edits to ignored files don't commit, don't push, don't surface in a PR, and vanish on worktree cleanup. See the anti-pattern entry below for the recovery path when this is discovered mid-flight.
- Ticket *creation* → that's `psy-ticket`.
- Generic Linear queries → that's `linear-reference` (CLI shape) or `psy-ticket` (PSY conventions).

## Prerequisites

```bash
linear --version                  # 1.11.x verified; older may lack `issue update --state`
gh --version                      # for PR creation
git worktree list                 # confirm worktrees are usable on this checkout
test -f .linear.toml && echo ok   # team_id=PSY pinned in repo root
```

## The ironclad rules

These are the non-negotiables. They are encoded in the per-agent prompt template below; the orchestrator enforces them at dispatch time.

1. **Resolve ambiguity BEFORE dispatch.** If any ticket has an explicit design fork ("Option A or B", "pick one and document", taxonomy/threshold/UX choice not already decided), the orchestrator MUST surface those forks via `AskUserQuestion` in a single batched call before spawning any agents. See `feedback_no_speculative_implementation.md` and `feedback_plan_mode_questions_first.md`.
2. **Move tickets to In Progress on dispatch.** Before spawning agents, transition every dispatched ticket to the team's "In Progress" state. The state transition is the canonical signal to other humans/agents that work has started.
3. **`/code-review`, `/adversarial-review`, AND relevant local tests run before every PR opens; failure blocks push.** No exceptions. The code-review pass lands as a SEPARATE commit if it produced edits; the adversarial-review fixes land as their OWN separate commit (`PSY-{N}: adversarial-review fixes`), referenced in the PR body's `## Adversarial review` section. A BLOCK verdict (surviving CRITICAL/HIGH finding) the agent can't clear is a STOP-and-escalate, exactly like a failing test. Local tests must be the relevant suite for what the PR touches (backend test packages, frontend unit + typecheck, plus the E2E spec(s) for any form/flow/route the diff alters — signup, login, a key journey — even when no `frontend/e2e/` file changed; touching `e2e/` is a floor, not a ceiling). If ANY test fails — even one the agent believes is pre-existing on main — the agent must STOP, leave the branch unpushed, and report the failure for orchestrator-level escalation. The judgment "this is pre-existing, safe to push" is NOT the agent's call to make unilaterally; pushing first and triaging via GitHub CI wastes cycles, masks the diff's true signal, and fails the engineering bar. See `feedback_code_review_before_pr.md`.
4. **One ticket = one PR.** Never bundle multiple PSY tickets into a single PR.
5. **Agents never mark Done.** Linear ticket transitions to Done happen on PR merge (which is a human call). Agents leave the ticket In Progress.
6. **Agents never merge their own PRs.** PR creation is the agent's last step; merging is the user's.
7. **Use `isolation: "worktree"` and `run_in_background: true`** on every dispatched Agent call. Running in the main worktree blocks other agents and defeats the purpose of the batch.
8. **Verify worktree isolation.** `isolation: "worktree"` is necessary but not sufficient — in the May 2026 dogfood batch, 2 of 6 agents had Edit/Write tool calls land in the main worktree's CWD instead of their isolated worktree. Each agent must verify CWD via `pwd` and `git rev-parse --show-toplevel` before editing, and must run a recovery procedure if leakage is detected (see per-agent template). The orchestrator must verify each PR's diff matches the ticket's stated scope before declaring the batch done.
9. **Verify base currency before AND after dispatch — and every agent rebases itself immediately before its PR opens (PSY-922).** Worktrees branch off local main; a stale base produces stale-fallout CI failures from unrelated work that landed during dispatch. Three layers: each agent branches off `origin/main` (not the worktree's inherited HEAD) at its own step 1, so the base is current at START; each agent runs per-agent template step 8.9 (fetch + rebase onto `origin/main` right before push) so its PR opens on a current merge-base regardless of how long its window ran; at step 7 (Stale-base recovery) the orchestrator re-checks and rebases anything that still drifted. The orchestrator layer is RECOVERY, not the mechanism — canonical: PR #908 (2026-05-30) opened 6 commits stale because only the before/after layers existed. See the stale-base anti-pattern below for the May 2026 dogfix-sweep example.
10. **Manual repro before opening the PR.** Each agent must exercise the change end-to-end before pushing — local dev + screenshot for frontend, `curl` or a focused integration test for backend — and attach the artifact to the PR body's *Manual repro* section. Tests verify the contract the agent wrote (code-correct); manual repro verifies the user-facing behaviour matches the ticket (feature-correct). Per CLAUDE.md: *"Type checking and test suites verify code correctness, not feature correctness."* An empty Manual repro = the orchestrator treats the PR as unverified and escalates as a process violation.
11. **Sub-agents a dispatched agent spawns are `subagent_type: "general-purpose"` with `model: "opus"`, never `fork`, at ANY spawn site** (review panels, research, anything). A fork inherits the agent's full orchestration prompt and can run the whole ship workflow on its own and return a fabricated completion report (PSY-1088 / PR #1246, `pattern_dispatch_fork_subagent_rogue.md`). Dispatched agents do have the Agent tool; the guard is on the spawn shape, not on spawning.
12. **Which checks block a merge, the test record, and red main** (the owner's decision of 2026-12-19, PSY-2731). psy-solo and psy-loop point here.
    - **Required** (branch protection blocks the merge until each passes): Frontend Lint, Frontend Typecheck, Backend Lint, API Types Drift, Mocks Generator Drift, Migration Lint, Migration Reversibility, CLI Tests, Backend Image Build, PR Test Record.
    - **Reporting** (they run on every PR and report, but do not block): Backend Tests, Frontend Unit Tests and its Frontend Unit Shard jobs, E2E Smoke (PR). The live required list is `gh api repos/{owner}/{repo}/branches/main/protection --jq .required_status_checks.contexts`; GitHub enforces that one, and this rule says which jobs a merger must read either way.
    - **The test record.** Before opening a PR, run the tests for what you changed locally (rule 3, unchanged) and list them under `## Test plan` as checked `- [x]` items with their counts, plus one line `Tested commit: <sha>` naming the commit they ran on. If you change your own files after that, re-run them and update the line. The PR Test Record check fails without the line, or when it names a commit whose change is not the one being merged. A clean merge from main (GitHub's Update branch, or `git merge origin/main` with no conflict to resolve) keeps the line valid; a rebase, a squash or a merge in which you resolved a conflict does not, so name the new head after re-running.
    - **Before merging**, whoever merges reads the PR's reporting jobs: if one has already failed, do not merge; if they are still running, merging is allowed.
    - **Red main.** Whoever merged watches main's CI run for that merge commit. If it goes red, they fix forward or revert, as a new PR through the usual gates, before anyone merges again, and they tell the other sessions. Every merger checks first: `gh run list --branch main --workflow CI --limit 3 --json conclusion,status,headSha`; if main's newest completed run failed and no fix has merged since, do not merge.

## Workflow

### Pre-flight: sync local main + verify main CI is green

Before reading tickets, do all THREE steps. They cover three independent failure modes that compound at batch scale.

**Skill-currency check (preliminary, before Step A).** If a `psy-dispatch` SKILL.md update has been merged in this session — check via `git -C <main-repo> log --oneline -10 -- .claude/skills/psy-dispatch/SKILL.md` and look for commits whose timestamps post-date the start of your session — re-read the file via `Read .claude/skills/psy-dispatch/SKILL.md` BEFORE drafting agent prompts. Your in-memory snapshot was loaded when the skill was first invoked; if the user has merged a rule-10-style addition mid-session, prompts authored from the stale snapshot will not reflect it (e.g. agents won't run manual repro, won't `go build` before `go test`, won't use the new PR template). **Caught: May 2026 dogfix-2 (PSY-601/613/616)** — wave-2 agents shipped sound PRs but missed the just-merged manual-repro convention because the orchestrator drafted from a pre-merge snapshot.

**Step A — Confirm main repo HEAD is on `main`, then sync with origin.** Worktrees branch off the main repo's CURRENT HEAD — NOT the named `main` ref — so two failure modes compound here: (1) a non-`main` HEAD inherits unrelated side-branch commits into every dispatched PR; (2) a stale main inherits stale-fallout from work that merged in the meantime.

```bash
git -C <main-repo> branch --show-current        # must equal "main"; if not, see "Side-branch checkout" below
git -C <main-repo> fetch origin main
git -C <main-repo> log --oneline main..origin/main   # commits ahead of local?
# If main is behind:
git -C <main-repo> pull --ff-only origin main
```

**Side-branch checkout recovery.** If `branch --show-current` returns anything other than `main`, the user has a side branch checked out (commonly: a feature branch they're iterating on, a skill-update branch, an in-flight PR they're locally reviewing). Worktrees would branch off that side branch and inherit its unmerged commits into every PR. Don't dispatch yet:

1. `git -C <main-repo> status` — confirm no uncommitted changes.
2. `git -C <main-repo> log --oneline @{u}..HEAD` — confirm the side branch is in sync with its remote (no unpushed commits).
3. **If clean + synced:** surface the side-branch name to the user with a one-sentence "switching main repo to `main` for this dispatch — can switch back after if you want." Then `git switch main` and continue with the sync. Switching is non-destructive when the working tree is clean and the branch is pushed; the user can `git switch <side-branch>` back at any time.
4. **If dirty (uncommitted changes) OR has unpushed commits:** two paths, ranked by safety:
   - **Default: STOP and surface to user.** Never auto-switch — risk of losing the user's in-flight context. Wait for explicit instruction before continuing.
   - **Alternative: branch-off-`origin/main` workaround.** When the user has explicitly said *"don't disturb my side branch"* OR previously approved this pattern in the current session, instruct each dispatched agent in their CRITICAL FIRST STEP prompt block to `git fetch origin && git checkout -b PSY-{N}/desc origin/main` — this overrides the harness-default HEAD-based branch and sidesteps the side-branch HEAD entirely. The user's working tree stays untouched; agents work cleanly off latest main. **Canonical: Wave 1 + Wave 2 of the 2026-05-24 session** — user had uncommitted PSY-823 then PSY-852 side-branch work across two dispatch waves; ALL 7 agents across both waves used this CRITICAL-FIRST-STEP pattern; zero PRs inherited the side branch's commits; zero conflicts with the user's parallel work. The prompt block looks like: *"Your worktree was created off the main repo's HEAD which is STALE (the user has a side branch checked out). Before any work, branch off the actual latest main: `git fetch origin && git checkout -b PSY-{N}/desc origin/main && git log -1 --oneline` (confirm you are now on the latest main)."*

Common false-flag for this check: a `pull --ff-only origin main` that fails with `"Diverging branches"` even though local main is strictly behind origin/main. The failure is misleading — it means the *currently-checked-out* branch (which isn't `main`) can't be fast-forwarded to `origin/main`, not that local main itself is divergent. Always run `branch --show-current` BEFORE diagnosing pull failures as divergence.

If `--ff-only` rejects after the side-branch check passed, the most likely cause is local main has commits not in origin/main (e.g. a stash-WIP commit). Pause and ask the user before resolving — do not blindly merge or reset.

Capture the pre-flight `origin/main` SHA so step 7 can detect movement during dispatch.

**Step B — Verify origin/main CI is currently green.** A red main propagates failure shape to every PR opened off it; agents waste cycles diagnosing failures they didn't introduce, and the orchestrator wastes cycles distinguishing batch-fault from base-fault. **The May 2026 Entity & Collections Dogfood batch (PSY-577/578/588/589)** hit exactly this: main had been red for 5+ merges on a backend tier-cap test (PSY-358 fallout) + an E2E selector mismatch (PSY-359 fallout); all 4 dispatched PRs inherited identical red CI; the dependent rebase round was wasted work that a five-second pre-flight would have prevented.

```bash
gh run list --branch main --limit 4 --json conclusion,status,headSha,displayTitle
```

Read the most recent run with `status: "completed"` (skip in-progress runs from a recent merge — they're not yet decisive). Decision tree:

- `conclusion: "success"` → main is green; proceed to step 1.
- `conclusion: "failure"` (or `"cancelled"` / `"timed_out"`) → main is red. **STOP and surface to the user** with the failing run URL + diagnosed cause if quickly identifiable (look for repeated failures across recent runs — that's the steady-state failure shape, not a single flake). Choose one of:
  - **Fix main first via an inline CI-restoration ticket.** Recommended. Canonical example: **PSY-611 (May 2026)** — single PR off red main, two test fixes (backend `CreateTestUser` → `CreateAdminUser` for tier-cap, E2E selector update for popover rebuild), ~30 min from filing → merged. The dispatched batch then rebases onto green main and ships clean. Trades a small upfront delay for zero rebase rounds and clean per-PR CI signal.
  - **Accept red base.** Dispatch anyway with explicit per-agent context: *"origin/main CI is currently failing on `<failure name>`; ignore that specific failure, focus on whether YOUR diff introduces NEW failures."* High judgment cost on the agent; not recommended unless the base-fix is genuinely out of scope and the user explicitly opts in.
  - **Hold the dispatch entirely.** Wait for someone else to fix main; surface back when CI is green.
- All recent completed runs are in-progress or pending → wait briefly (`gh run watch <id>` on the latest), or surface to user with the in-flight context.

Do NOT silently dispatch on red main and hope CI gets fixed before merge — wasted CI cycles + muddled per-PR signal are real costs that compound across batch size.

**Step C — Audit other in-flight work in the repo.** The orchestrator's job isn't just file-level conflict avoidance for THIS batch but also conceptual-scope avoidance: another agent (a separate Claude session, or a human) may be migrating a primitive your tickets consume, or a recently-merged PR may have invalidated a ticket's premise.

```bash
git -C <main-repo> worktree list                                                    # other agents' active worktrees → their in-flight branches
gh pr list --state open --limit 10 --json number,title,headRefName,updatedAt        # open PRs (in-flight or queued for merge)
linear issue list --team PSY --state "In Progress" --all-assignees                  # tickets currently being worked
```

Cross-reference the tickets you're about to dispatch against active worktrees + open PRs to identify:
- **File overlap**: another agent is editing files your ticket would touch → defer or coordinate.
- **Conceptual overlap**: another agent's ticket modifies a primitive (resolver, drawer component, route group) your ticket consumes → wait for theirs to merge first so your ticket consumes the new shape.
- **Recent invalidation**: a recently-merged PR (last few hours) may have already addressed your ticket's root cause → re-read the ticket against current code before dispatching, or close it as auto-resolved.

**Caught: May 2026 dogfix-1 (PSY-604/615)** — surfacing another agent's PSY-608/609/610/612 scope made it possible to pick non-overlapping tickets from the start. Without this check, the two batches would have produced colliding PRs in the comment + collection + user-resolver areas.

**Per-ticket branch + worktree + PR cross-check** (in addition to the broad audit above). For each ticket in this batch, also cross-check whether a branch already exists locally or remotely. The broad worktree/PR list above catches active scope overlap; this narrower per-ticket check catches the orphaned-worktree / parallel-session-mid-flight case:

```bash
git -C <main-repo> branch -a | grep -iE "PSY-{N}( |/|$)"
git -C <main-repo> worktree list | grep -iE "PSY-{N}( |/|\]|$)"
gh pr list --search "PSY-{N}" --state all --json number,state,title,url
gh pr list --search "<2-3 distinctive title keywords> in:title" --state all --json number,state,title,url   # catches the same work shipped under a DIFFERENT ticket number (PSY-922; canonical: dup PR #909 opened after PSY-918/#907 had already merged the identical skill-wiring)
```

**Any match is a HARD STOP on *unexamined* dispatch (PSY-922)** — a branch exists, a worktree holds it, or any PR in ANY state (open / merged / closed) matches the ticket number OR the title keywords, including under a *different* ticket number. Never branch-name-disambiguate around an existing PR, and never dispatch before triaging the match. Route by match type: a MERGED PR match means the work may already be shipped — see disposition 4 in **"Take-over flow when prior partial work exists"**; other matches route through dispositions 1–3 (disposition 2 is the only route back to a fresh dispatch, and only with explicit user consent to discard the prior work). Do NOT dispatch a fresh agent on a ticket whose branch is already held by another worktree — `git checkout -b` will fail at the agent's first step, and force-deleting the branch would silently destroy the parallel session's work.

**Stale-backlog check** (catches the *"ticket is already done by adjacent work that broadened scope"* false-positive — tickets that sat in Backlog while related work merged). For each ticket whose Linear `updated_at` is >1 day before dispatch, run a quick git-log check against the file paths the ticket touches BEFORE moving to In Progress:

```bash
git -C <main-repo> log --oneline -20 -- <relevant-paths-from-ticket>
```

If recent merges (last few days) include subject lines / PSY-IDs that look like they may have addressed this ticket's scope, re-read the ticket against current code BEFORE dispatching. **Canonical: PSY-782 (2026-05-24)** — filed before PSY-797 broadened scope to wrap `getShow` in `React.cache()`; would have been closed as "already done by PSY-797" pre-dispatch if the orchestrator had run `git log --oneline -- frontend/app/shows/` and seen the prior-art commit. Agent correctly caught it on the verify-first step (per `feedback_verify_ticket_hypothesis_first.md`) but the dispatch round-trip — agent spin-up + worktree create + read + report — was avoidable. Net cost of the check: ~5 seconds per stale ticket; net cost of the round-trip: ~2 minutes per stale ticket plus orchestrator cycles to close it cleanly.

### 1. Read every ticket in parallel

```bash
linear issue view PSY-551 --json
linear issue view PSY-552 --json
# ... one bash call per ticket, all in a single assistant message so they run concurrently
```

Scan each description for:
- Explicit "decision required" / "Option A vs B" / "pick one" language
- Acceptance criteria
- Pointers to related work (PSY-XXX references, file paths, prior-art examples)
- Scope blast radius (cross-cutting? local? backend+frontend?)

### Take-over flow when prior partial work exists

When the per-ticket branch + worktree + PR cross-check (Step C) turns up a match for a ticket in this batch, you have a parallel-session race, a paused-mid-flight ticket, or already-shipped work. Four dispositions, ranked by value:

1. **Take over from the orchestrator (preferred when work is non-trivial).** Inspect the worktree state — `git -C <worktree-path> log main..HEAD --oneline` for committed work, `git -C <worktree-path> status` for uncommitted edits, `gh pr list --search "PSY-{N}"` for any opened PR. If the work is substantive (matches the ticket's AC partially or completely), the orchestrator handles the rest directly — verify the existing commits against AC, then run the FULL tail of the per-agent template, not a shortcut: steps 4–5 (tests + manual repro), `/code-review` (step 8) if not already done, the adversarial gate (below), the step-8.9 fetch + rebase onto `origin/main` (a taken-over worktree is stale-based BY CONSTRUCTION — its base predates the pause), push (`--force-with-lease` if the rebase rewrote pushed commits), and open the PR per step 10. For a PR that is already open (`gh pr edit --body` against an outdated convention), rebase before amending. **The adversarial gate in a take-over is NOT step 8.5's inline fallback** — that fallback is for an agent that genuinely lacks the Agent tool; in a take-over you spawn the real fresh-context panel (never substitute an inline read — that's the PSY-1206 anti-pattern) against the worktree's diff, extracted explicitly: `git -C <worktree> diff "$(git -C <worktree> merge-base HEAD origin/main)"...HEAD`. And know the marker mechanics: the `/adversarial-review` skill and its `gh pr create` hook both key on the ANCHORED cwd's repo+branch (no `-C`), not the worktree's — so from the main checkout the skill would review the wrong tree and write a marker for the wrong key, and a stale marker there can even satisfy the hook silently. After the panel passes against the worktree diff, follow psy-solo's hijack-recovery prescription: record the verdict for the REAL branch, run `gh pr create --head <branch>` with `ADVERSARIAL_REVIEW_SKIP=1`, and disclose the take-over + panel provenance in the PR body. DO NOT dispatch a fresh agent on top — they'd race with whoever was working in that worktree, the branch checkout would fail, and force-deleting would destroy the parallel session's work.

2. **Discard and dispatch fresh (when prior work is sparse or wrong-direction).** If the worktree contains only a few uncommitted edits in the wrong direction OR untracked files that miss the ticket scope, **ask the user before destroying the work**. Use `git restore` for tracked files, surface untracked files with their paths so the user can decide. Then `git worktree remove <path> --force` to free the branch, `git branch -D <branch-name>`, and dispatch a fresh agent.

3. **Skip this ticket in the wave.** If you can't tell whether the parallel session is still actively working — recent commits within the last few minutes, an active claude process holding the worktree — leave the ticket in its current state and surface to user. Don't race.

4. **Already shipped — possibly under another ticket (PSY-922).** A MERGED PR match (by ticket number OR by title keywords under a different number) means the work may already be on main. Read the merged PR's diff against this ticket's AC: if it satisfies the AC, do NOT dispatch — report it in the wave summary and close the ticket as superseded, citing the merged PR. If it partially satisfies, re-scope the ticket to the remainder before dispatching. Canonical: dup PR #909 (2026-05-30) was opened after PSY-918/#907 had already merged the identical skill-wiring work — the MERGED match was seen and not treated as a stop.

**Race-condition mitigation:** if a parallel session may still be active, defer the take-over to a separate orchestrator turn. Pushing or editing the worktree mid-flight to another session would corrupt their state.

**Canonical example: PSY-613 (May 2026).** A parallel claude session had partial work in `agent-ab5cb884f857468a0`. When the orchestrator's pre-flight tried to delete what looked like an empty branch, the delete failed because the worktree held it. Inspecting the worktree showed: 2 commits (initial implementation + code-review pass), clean working tree, no PR yet. The orchestrator took over (verified, pushed, PR'd, edited the PR body to follow the new convention). Result: clean PR #563 without a competing agent, no wasted CI cycle, and the parallel session's work was preserved.

### 2. Surface ambiguity (mandatory)

For every ticket that has a design fork, build a question for `AskUserQuestion`. Batch all questions into a single call (max 4 per round; if >4 the batch is too big and should be split into two dispatches).

For each question:
- Put the recommended option first, suffixed with "(Recommended)" if the ticket itself recommends one.
- Provide a `description` for each option that summarizes the trade-off in one sentence.
- Don't ask about things the agent can determine from code (file paths, function names, type signatures).

If no ambiguity exists across the batch, skip this step and proceed.

### 3. Move tickets to In Progress

Issue one `linear issue update PSY-XXX --state "In Progress"` per ticket, in parallel:

```bash
linear issue update PSY-551 --state "In Progress"
linear issue update PSY-552 --state "In Progress"
# ... etc, all in a single assistant message
```

The PSY team's In-Progress state is literally named `"In Progress"` (case-sensitive, with the space). Verified against the live workspace; do not substitute `"Started"` or `"In progress"`.

### 4. Dispatch agents in parallel (single message, multiple Agent calls)

Spawn one Agent per ticket with this exact configuration:

```
Agent({
  description: "PSY-XXX <short>",
  subagent_type: "general-purpose",
  isolation: "worktree",
  run_in_background: true,
  prompt: <the per-agent prompt template, filled in>
})
```

Send all Agent calls in a SINGLE assistant message so the harness runs them concurrently. The `isolation: "worktree"` flag creates an isolated worktree per agent and auto-cleans worktrees that produce no changes. `run_in_background: true` means you'll be notified on completion — do NOT poll.

### 5. Wait for notifications

The harness notifies you as each agent completes. Do not poll, sleep, or check on progress. Use the time for unrelated work or end the turn.

### 6. Surface results

When all agents have returned (or as each returns):
- Present each ticket's branch, PR URL, and one-line summary.
- Flag any agent that reported a STOP / blocker / open question — that takes precedence over reporting the others.
- Do NOT include diffs in the summary. PRs carry the diff.
- **Verify isolation post-hoc.** Run `git status` from the main repo and `gh pr view <PR> --json files` for each PR. Each PR's file list should match the ticket's stated scope; the main repo should have no uncommitted changes from any agent (only the pre-existing untracked files from session start). If you find leakage, the agent's recovery procedure should have handled it — but verify rather than trust.
- **Verify PR body convention compliance.** For each PR opened, confirm the body contains the current convention's required sections:
   ```bash
   gh pr view <PR> --json body --jq .body | grep -cE "^## (Manual repro|Code review)"
   # Expected: 2 — one ## Manual repro header + one ## Code review header.
   ```
   If sections are missing — typically because a parallel session opened the PR off a stale skill snapshot, OR an orchestrator-takeover inherited a PR opened before a convention update merged — edit the body via `gh pr edit <PR> --body "<new content>"` to bring it up to spec. Reuse the agent's return-message details (Manual repro and Code review outcomes) verbatim where possible; the convention exists so reviewers can audit verification from the PR alone, not from the agent's chat trace. **Caught: May 2026 dogfix-2 (PR #563)** — parallel session opened PSY-613's PR before PR #559 (the convention-adding skill update) merged; orchestrator took over and edited the body to add the missing `## Manual repro` + `## Code review` sections. Without this check, drift accumulates: each merged off-spec PR sets a precedent that the next reviewer accepts.
- **Verify no orphaned dispatch stacks.** Run `bash scripts/dispatch/stack-cleanup.sh --dry-run`. Expected output: zero `[dry-run] would run: ...` lines. If the script finds orphans (stale compose projects, stale PID files, stale `dispatch-stack/` dirs), one of the agents skipped its `stack-down.sh` — re-run `stack-cleanup.sh` (no flag) to reap, and surface to user as a process violation so the next dispatch has clean state. See "Per-worktree dev stack" section for the full cleanup model.
- **Verify PR CI by reading check rows — never trust a bare `gh pr checks --watch` exit code.** `--watch` can exit 0 while a required check is still failing (observed 2026-06-08 on PR #1056: E2E Smoke red, `$?` was 0). After any watch, always re-run a fresh `gh pr checks <PR>` and read every row's conclusion before declaring green or surfacing "CI passed" to the user. Same discipline applies to `gh run watch` (see anti-pattern below for the `| tail` masking variant).

### 6.5. Cross-agent finding aggregation

Before moving to stale-base recovery, scan every returning agent's *Scope-adjacent observations* block (in their report) for findings that surface across multiple agents. Per `feedback_audit_recurring_bugs.md`: **at 2 instances of the same pattern across the wave, file a parallel audit ticket that sweeps the codebase**. Single-instance observations get noted in the wave summary; two-instance observations trigger an audit-ticket draft via `psy-ticket`.

Common cross-agent finding shapes:
- Same anti-pattern in different files / packages (e.g. "lowercase-leading user-visible error strings" surfaced by both PSY-587 + PSY-594 in different Go service files — May 10 wave)
- Same primitive-extraction opportunity in different feature areas (e.g. multiple agents notice an inline-banner shape worth extracting)
- Same convention drift (e.g. multiple agents notice their target file uses a deprecated helper)

What to file:
- **Audit ticket** for the discovery sweep (`confidence:75` if a clear remediation plan exists; `confidence:25` if the sweep needs a spike first to decide remediation). Title: `"Audit: <pattern> across <scope>"`. Description quotes the 2+ agent reports verbatim with PSY-NN attribution.
- Do NOT widen any in-flight PR's scope to address the finding. The PRs ship their stated scope; the audit ticket captures the systemic concern.

This step is cheap (one read per agent report) and prevents the same finding from being re-discovered by the next 3 agents. **May 10 wave** is the canonical example: PSY-587 + PSY-594 both flagged lowercase-leading error strings in their respective Go service files; orchestrator surfaced for follow-up at wave summary time.

### 7. Stale-base recovery + apply orchestrator-pending memory entries

After step 6, re-fetch origin/main. If it moved during dispatch, the PR bases are now stale and CI may fail with stale-fallout from work that merged mid-dispatch.

```bash
git -C <main-repo> fetch origin main
git -C <main-repo> log --oneline <pre-flight-origin-main-SHA>..origin/main   # moved?
gh pr checks <PR>   # if origin/main moved, check CI on each PR — read the rows; never gate on a prior `gh pr checks --watch` exit code alone (see step 6)
```

**Symptom of stale-base:** identical CI failure shape across multiple PRs that touch different files (e.g. the same Backend test name failing on every PR in the batch, while each PR's frontend unit tests pass). The diffs themselves are clean. If the failing tests reference work that merged into origin/main during dispatch (look at the test file's git blame), it is almost certainly stale-base, not the diff.

**Recovery** — rebase each affected worktree onto origin/main and force-push. Parallelisable across worktrees (each operates on its own branch). A rebase drops the PR body's `Tested commit:` from the branch, so before the push re-run the scoped tests in that worktree on the rebased head and set the line to it (rule 12); where the PR has no conflict, `gh pr update-branch <PR>` (a merge from main) keeps the record valid and needs neither:

```bash
git -C <worktree> rebase origin/main && \
git -C <worktree> push --force-with-lease origin <branch>
```

Always `--force-with-lease`, never `--force` — bails out if the remote moved (someone pushed during the rebase) instead of overwriting their work. If a rebase produces conflicts, stop and surface the conflict to the user; don't auto-resolve.

**Apply orchestrator-pending memory entries.** For each agent that returned a *Proposed memory entries* block in its report (because no in-repo `CLAUDE.md` existed), work through this checklist after PRs are pushed and CI is clean:

1. **Re-read user-level `MEMORY.md` BEFORE editing.** The user may be doing parallel housekeeping during the batch — moving long entries into topic files (e.g. `pattern_*.md` pointers in the index), updating in-place caveats as related work merges, or normalising entry structure. The cached file content from your earlier read may be stale by the time you go to apply entries; `Edit` will fail with `"String to replace not found in file"` and you'll waste a turn on diagnosis. **Caught: May 2026 dogfix-2** — user updated the PSY-353 entry in-place (added PSY-612 reference, dropped the in-flight caveat) while orchestrator was working from a stale read; the agent's proposed text targeted the OLD entry shape and the Edit failed. Re-read first, then resolve any drift between the agent's proposal and the current entry shape, then edit.
2. Read the proposed entry text from the agent's return report.
3. Locate the target section header in user-level `MEMORY.md` (the agent should have named it; if not, find by topical fit).
4. Append, OR replace if the new entry resolves an existing caveat (e.g. PSY-612 dropped the "canonical chain is NOT project-wide" caveat from the PSY-353 entry). **Treat the agent's proposed text as a draft, not a verbatim insert** — trim and restructure to match the existing entries' style (one-line **bold key** at start, parenthetical PSY-XXX references, **CAVEAT** marker for known gaps, in-line code spans for file paths and identifiers). The agent doesn't see the surrounding entries; the orchestrator does, and consistent style makes the index scannable. Keep any one-line index pointer in `MEMORY.md`'s top-level index under ~150 chars per the existing memory rules.
5. After all entries are applied, verify total `MEMORY.md` size is still under the index-loading limit (`MEMORY.md` shows a warning at the top when overrun). If close, move the longest entries into per-topic files and leave only the index pointer in `MEMORY.md`.

The orchestrator owns the user-level memory file; agents do not edit it from inside their worktrees. Skipping this checklist means the next dispatch operates on stale memory.

### 8. Post-merge worktree removal (disk hygiene)

Worktrees do NOT clean themselves up after their PR merges, and each carries ~1.3 GB (`node_modules` + `.next` + Go test binaries). Left alone they accumulate to disk-full: **2026-07-31 the machine hit ENOSPC mid-session with 321 GB of dispatch worktrees + a 65 GB `go-build` cache** (full post-mortem: `pattern_worktree_disk_accumulation.md` in user-level memory).

When the user reports the batch's PRs merged (or at the start of the next dispatch's pre-flight), sweep the batch's worktrees:

```bash
git fetch origin main
# For each worktree in the batch:
#   merged?  git merge-base --is-ancestor <worktree-HEAD-sha> origin/main
#   clean?   git -C <worktree> status --porcelain   # empty output required
# Both true → remove (plain, NEVER --force):
git worktree remove <path>
git worktree prune
```

Rules:
- **Never `--force`.** Ignored files (`node_modules`, `.next`) don't block a plain remove; anything that does block is by definition worth a human look. Skip and report it.
- **Check lock pids before unlocking.** A worktree lock names its owning pid — `ps -p <pid>` first; it may be a LIVE claude session, not a stale lock.
- **Squash-merge caveat:** the ancestor check only works because this repo merges with merge commits. If the merge strategy ever changes, merged branches will look unmerged — re-verify before trusting the check.
- Removing a worktree never deletes the branch or its commits — only the checkout. Recovery is `git worktree add`.
- **Chunk long sweeps and verify the count reaches the target (PSY-922).** A sweep of tens/hundreds of `git worktree remove` calls run as one long foreground loop gets silently backgrounded by the harness mid-operation, fragmenting it across turns (canonical 2026-05-30: a ~198-worktree sweep). Record the baseline BEFORE starting — `git worktree list | wc -l` (note it includes the main checkout, so expected survivors = baseline − removals, main included in both). Run removals in chunks of ~10–15 per command, and end the sweep by re-running the count and comparing against that expectation — never infer completion from the loop having been started.
- If the batch was large, follow with `go clean -cache` — the Go build cache grows with every worktree compiled.

## Per-worktree dev stack

Manual repro (rule 10) requires the agent to actually exercise the change end-to-end. For tickets that touch backend code or migrations, "exercise end-to-end" requires an isolated stack — multiple agents cannot share one backend if any of them is changing backend behaviour, and migration races corrupt shared DBs. The skill ships three helper scripts to manage this:

- `scripts/dispatch/stack-up.sh <worktree-path> --mode={none,shared,isolated}` — bring up a stack
- `scripts/dispatch/stack-down.sh <worktree-path>` — tear it down at end-of-task
- `scripts/dispatch/stack-cleanup.sh [--dry-run]` — orphan reaper, runnable anytime

### Mode decision tree

The agent runs `git diff main --name-only` after step 4 (tests pass) and matches against this table:

| Diff shape | Mode | Why |
| --- | --- | --- |
| Backend-only, no migration | `none` | Integration tests are the manual repro (PSY-592 pattern). No stack needed. |
| Frontend-only, no migration | `shared` | Backend code is unchanged across all frontend-only agents — they can safely share the user's dev backend at :8080. Free-port frontend points at it. |
| Backend WITH migration | `isolated` | Migration races corrupt a shared DB; each agent needs its own postgres. |
| Fullstack (backend + frontend) | `isolated` | Each agent's backend code is different — they cannot share a backend instance. |
| Frontend + migration | `isolated` | Migration race forces own DB. |
| Docs-only | `none` | No code path. Manual repro section says "docs-only, no manual repro applicable". |

**Mode decision happens at step 5 of the per-agent prompt template, NOT at orchestrator dispatch-time.** Orchestrator-level guess from ticket scope is wrong too often (a "frontend ticket" can reveal a backend tweak); the agent picks based on what they actually touched.

### What each mode does

- **`--mode=none`** — writes a marker `.env` and exits 0. The agent's manual repro is the integration test from step 4.
- **`--mode=shared`** — probes :8080. If a dev backend responds, allocates a free frontend port and starts `bun run dev --port $PORT` in the worktree, pointing at :8080. PID written to `<worktree>/dispatch-stack/frontend.pid`. If :8080 is free, the script auto-escalates to `isolated` and warns.
- **`--mode=isolated`** — full per-worktree stack:
  - Allocates 3 free ports (postgres, backend, frontend) via `python3 -c "socket.bind(('',0))"`
  - `docker compose -p dispatch-${WORKTREE_ID} -f backend/docker-compose.dispatch.yml up -d --wait`
  - Runs the full E2E seed (`frontend/e2e/setup-db.sh` reused with `DATABASE_URL` / `COMPOSE_PROJECT` / `COMPOSE_FILE` env overrides — single source of seed truth across E2E and dispatch)
  - Starts native backend (`go run ./cmd/server`) with the same `DISABLE_*` env flags as E2E global-setup, plus per-worktree `API_PORT` and `DATABASE_URL`
  - Starts native frontend (`bun run dev --port $FRONTEND_PORT`) with `NEXT_PUBLIC_API_URL=$STACK_FRONTEND_URL/api` and `BACKEND_URL=$STACK_BACKEND_URL` so SSR + browser both go same-origin through the `/api` proxy → per-worktree backend (PSY-629)
  - Also sets `NEXT_PUBLIC_OAUTH_BACKEND_URL=$STACK_BACKEND_URL` (PSY-1649). OAuth is a full-page redirect to the backend's `/auth/login/google` and does NOT survive the `/api` proxy, so it needs the backend's own origin. That is the one requirement `NEXT_PUBLIC_API_URL` cannot also serve. Unset, it falls back to `NEXT_PUBLIC_API_URL`, so deployed environments are unaffected.
  - All URLs written to `<worktree>/dispatch-stack/.env` for the agent to source

**Costs:**
- `none`: $0
- `shared`: ~5s startup, ~300MB RAM (frontend dev server only)
- `isolated`: ~30-60s startup, ~600MB-1GB RAM per stack

### Cleanup

After PR is opened, the agent runs `scripts/dispatch/stack-down.sh <worktree-path>` to release resources. The orchestrator runs `scripts/dispatch/stack-cleanup.sh --dry-run` at step 6 (Surface results) to verify no orphaned stacks survive — clean output reports zero orphans. The user can run `stack-cleanup.sh` (no flag) anytime to reap orphans from crashed dispatches or deleted worktrees.

**Orphan failure modes the cleanup script handles:**
- Agent crashed mid-flight → backend / frontend processes survive; `stack-cleanup.sh` finds them via PID files + worktree-aliveness check.
- Worktree was force-deleted before stack-down → docker compose project + processes survive; `stack-cleanup.sh` finds them via `docker compose ls` + worktree-aliveness check.
- User Ctrl-C'd a stack-up mid-startup → partial state in `dispatch-stack/`; `stack-cleanup.sh` removes the directory.

## Guard tests in every brief, and the stage check after merge

Gate for every frontend agent: put this line in each brief's gates, next to the folder-scoped vitest run (the template below has no line for it): `lockf -k /Users/mtrifilo/.claude/psy-heavy.lock nice -n 15 bash frontend/scripts/guard-tests.sh`. It runs every guard test a folder-scoped run skips (the import-graph, source-tree, build-config and inventory guards, found by name or because they walk the source tree), which is how PR #2495's first CI run failed after green local runs.

After each merge of a user-facing PR, the orchestrator (not the agent) verifies the affected features on stage as visitor and as signed-in user once stage serves the merged commit, and posts the evidence on the PR (owner's rule, 2026-12-06). A PR is user-facing when it changes a path the stage driver's rule counts (frontend pages, features or shared components, a backend handler, route or contract, the notifications package or the account emails). From `frontend/` of a checkout that contains the merge: `bun stage-verify/cli.ts post-merge <PR> --out <scratch dir>` finds the affected feature entries, waits for stage, seeds and runs them, and writes the comment; publishing the release and posting the comment stay explicit steps. The procedure, the bypass handling and the redaction checks are in `.claude/skills/psy-stage-verify/SKILL.md` (After a user-facing merge); follow it there, not from memory.

## Per-agent prompt template

Each agent's prompt must be SELF-CONTAINED (the agent has none of this conversation's context). Fill in the placeholders for each ticket. Keep the conventions block identical across agents.

```markdown
Fix PSY-{N}: {ticket title}.

# Decision (already made — do NOT pick differently)
{If a design decision was resolved in step 2, paste it here verbatim. Otherwise omit this section.}

# Repo context
- Repo root: psychic-homily-web. Dual codebase: `backend/` (Go, Huma + GORM) and `frontend/` (Next.js).
- Branch from `main`. Branch name: `PSY-{N}/{kebab-short-description}`.
- Sub-agents you spawn, for ANY purpose, are `subagent_type: "general-purpose"` with `model: "opus"`; NEVER `subagent_type: "fork"` (a fork inherits this whole prompt and can commit, push, and open the PR on its own).
- Commit format: imperative, subject `PSY-{N}: <summary>`, HEREDOC body, `Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>`.
- PR title: `PSY-{N}: <summary>` (under 70 chars). PR body must include `Closes PSY-{N}`.
- **Memory edits**: if acceptance criteria call for a "CLAUDE.md note" or "project memory update", target the in-repo `CLAUDE.md` (so the edit lands in the PR alongside the code change). DO NOT edit the user-level `MEMORY.md` at `~/.claude/projects/.../memory/MEMORY.md` from inside your worktree — that file is outside the repo and outside the PR; edits to it bypass review. If no in-repo `CLAUDE.md` exists, skip the file edit and return the proposed entry verbatim in your report under "Proposed memory entries"; the orchestrator applies it post-batch with full visibility.

# Problem
{paste from ticket description}

# Acceptance criteria
{paste from ticket}

# Pointers
{2–6 bullets on where to look — prior-art files, related shipped tickets, framework primitives. Helps the agent skip the discovery phase. If you don't know the file paths, say so and let the agent grep.}

**If a research/audit doc is cited in this Pointers section** (`docs/research/*.md`, audit deliverables): treat its counts/sites/claims as point-in-time, NOT authoritative. Re-verify against current code in step 2 before relying on them. Audit docs drift fast; **PSY-610 (May 2026)** found an audit claimed 10/10 silent surfaces when only 5/11 were actually silent post-prior-work; **PSY-612 (May 2026)** found a 6th call site the user-attribution audit missed. Trust current code over the doc — per `feedback_no_speculative_implementation.md` and CLAUDE.md "distinguish 'the doc says X' from 'X is currently true'".

# Work plan
1. **Verify isolation FIRST, then re-base on actual latest main.** Run `git rev-parse --show-toplevel` — it must resolve under `.claude/worktrees/`, not the main repo root. Then, because the worktree was cut from the main repo's *current HEAD* — which a parallel session may have left on a side branch or be actively ping-ponging (the shared checkout is contested in this repo) — do NOT trust that HEAD: `git fetch origin main && git checkout -B PSY-{N}/{kebab-desc} origin/main && git log -1 --oneline` (confirm you're on latest main). This is the CRITICAL FIRST STEP; skipping it inherits stray commits from whatever branch the main checkout happened to be on into your PR.
2. **Verify the premise BEFORE implementing.** Explore: {what to read first}. If the ticket's *"Open questions / spike needs"* section says to "verify first" OR the ticket sat in Backlog >1 day before dispatch, run `git log --oneline -20 -- <relevant-paths>` looking for recent commits whose subject suggests scope overlap with this ticket. If you find the work already done, STOP and report back with the prior-art commit + PR citation — DO NOT open a no-op PR. **Canonical: PSY-782 (2026-05-24)** — agent correctly STOPPED after finding `React.cache()` already wrapped `getShow` (shipped by PSY-797 / PR #796); no PR opened; orchestrator closed the ticket as superseded with a comment citing the prior-art commit. Per `feedback_verify_ticket_hypothesis_first.md`: bug-fix tickets name a hypothesis that may be wrong; verify before spending dispatch cycles on a wrong-premise implementation.
3. Implement the fix.
4. **Run all relevant local tests. Failure blocks push.** This is non-negotiable. Run, in order of how directly they exercise your diff:
   - **Backend changes (build first, then test):** `cd backend && go build ./...` BEFORE `go test`. Build catches whole-graph compile errors (missed call sites after a refactor, broken imports across packages); tests catch behaviour. **PSY-612 (May 2026)** caught a sixth user-resolver call site (`services/admin/entity_report.go`, sharing the package-private `displayName` helper with `pending_edit.go`) at `go build` time that the audit doc had missed — without the build pre-step, this would have been runtime-discovered post-merge. Then `go test ./<package(s) you touched>/...` — target the package(s) you edited plus any package whose tests directly exercise the changed surface. If the diff is large, run `go test ./...`.
   - **`go test ./...` + `go generate ./...` are MANDATORY (not just "if large") when the diff adds or changes a migration, table, or interface — a scoped `go test ./<pkg>` MISSES cross-package CI gates.** Two CI checks live OUTSIDE the package you edit: **Mocks Generator Drift** (`internal/api/handlers/shared/testhelpers/mocks_gen.go`, regenerated by `go generate ./...` — a new/changed interface method silently drifts it) and the **user-FK fixtures-allowlist** contract (`internal/api/handlers/admin` — a new table carrying a `users` FK must be classified there). A scoped `go test` passes green locally while both fail CI. **2026-06-22/24:** PSY-1199 (#1244) + PSY-855 (#1245) BOTH merged red on exactly these → main red → CI-restoration PR #1250. So any diff adding a migration/table/interface MUST run `go generate ./...` (and commit any regenerated `mocks_gen.go`) AND `go test ./...` before push, regardless of diff size.
   - **Backend lint (a CI gate — `go vet` / `go test` do NOT catch it):** `cd backend && go run honnef.co/go/tools/cmd/staticcheck@2025.1.1 ./<package(s) you touched>/...` and fix every finding in your files. CI's required **Backend Lint** runs golangci-lint/staticcheck. **PSY-1119 (2026-06-16)** passed `go build` + `go test` + `go vet` locally but failed CI Backend Lint on a `QF1012` (`fmt.Fprintf(&b, …)` over `b.WriteString(fmt.Sprintf(…))`), forcing an orchestrator lint-fix commit. Run it whenever your diff touches `backend/`, and list it in the PR Test-plan.
   - **Frontend type safety:** `cd frontend && bun run typecheck`.
   - **API types drift (a CI gate — fires on BACKEND changes, so it is easy to miss on a backend-only PR):** if the diff touches the API surface, run `cd frontend && bun run api:types` and COMMIT the regenerated `frontend/types/api.d.ts` in the SAME PR. `frontend/types/api.d.ts` is a committed artifact generated from the OpenAPI spec (PSY-1550); CI's **API Types Drift** job regenerates and fails on any diff. "API surface" is broader than adding a route: it includes changing a request/response struct or a `json:` tag, and **moving an operation between Huma API instances** (sub-API → main API changes the PUBLISHED document even though no handler changed). Two PRs can each be green alone and red merged, so this must be done per-PR, not swept up later. Caught twice on day one — PSY-1577's scene-week endpoints turned main red, and the PSY-1598 spike hit it moving a report route. See `pattern_frontend_api_type_drift.md`.
   - **Frontend lint (a CI gate — easy to forget):** `cd frontend && bun run lint`. CI's required **Frontend Lint** check runs eslint, and typecheck + unit tests do NOT catch lint errors (e.g. `react/display-name` on an anonymous test mock). **PSY-992 (PR #1004, 2026-06-06)** passed typecheck + tests locally but failed CI Frontend Lint on exactly that. Run `bun run lint` whenever your diff touches `frontend/`, and list it in the PR Test-plan.
   - **Frontend unit tests:** `cd frontend && bun run test:run <relevant scope>` (e.g. `bun run test:run features/comments`). The actual scoped runner is `test:run`; `test:unit` does not exist as a script, and `--`-prefixed argument-passing is not how the runner accepts a path filter — confirm via `package.json` `scripts` if uncertain.
   - **E2E:** run the spec(s) covering any page/surface your diff changes — **not just specs you *edit***. **If your change alters a form, flow, or route an E2E spec exercises** (signup, login, password recovery, a key journey), run that spec **even when the diff touches no `frontend/e2e/` files** — the "only run E2E when `e2e/` changed" rule is a **floor, not a ceiling**. **Canonical: PSY-1023 (2026-06-08)** — a required age-confirmation checkbox on signup never triggered `e2e/auth/register.spec.ts` (the new field gates `canSubmit`); the spec failed post-merge and broke main's E2E. PR-CI runs E2E `@smoke` only, so a diff that rewrites a page can break that page's *non-`@smoke`* spec invisibly until full-E2E-on-main (PSY-389 rewrote `/` → `home.spec`; PSY-1016 rewrote `/radio` → `radio.spec`; both shipped main-reds, 2026-06-08). Changing the auth/nav surface? mind `follow-and-attendance.spec`'s `getByRole('button', { name: 'User menu' })`. Run: `cd frontend && bun run test:e2e -- <path-to-spec>` whenever you touched `frontend/e2e/`, rewrote a spec-covered page, OR altered a form/flow/route a spec drives. The E2E global-setup hard-requires port 8080 to be free; if the user's dev backend occupies 8080, STOP and report back so the orchestrator can ask the user to free it. Do NOT skip the E2E run silently.
   - **Docs-only PRs (no code changes):** if your diff touches ONLY non-functional docs — markdown files, `.claude/skills/*/SKILL.md`, README updates, comment-only changes — there is no code path to exercise and no functional tests to run. Note `"docs-only, no tests applicable"` in your "Local tests run" line and proceed. **Exception:** if the same diff also touches a config/build file (`package.json`, `go.mod`, `tsconfig.json`, `playwright.config.ts`, `Makefile`, CI workflow YAML), run the corresponding typecheck or build to confirm nothing broke at that boundary.
   - **STOP if any test fails.** Do not try to debug whether the failure is "pre-existing" or whether your diff caused it — that's the orchestrator's call, and the orchestrator will escalate to the user. Report back with: failing test name, error excerpt, the exact command you ran, and your one-sentence hypothesis. Do NOT proceed to commit/push. The judgment "this is pre-existing on main, safe to push" is NOT yours to make. Pushing untested or known-failing code is the single worst pattern this skill exists to prevent.
5. **Manual repro the change end-to-end.** Tests verify code-correct; manual repro verifies feature-correct (per CLAUDE.md: *"Type checking and test suites verify code correctness, not feature correctness."*). Use the `scripts/dispatch/stack-up.sh` helper for stack management (see the "Per-worktree dev stack" section above for the full mode model).
   - **Pick a stack mode** based on `git diff main --name-only`. Short version: backend-only no migration → `--mode=none`; frontend-only no migration → `--mode=shared`; fullstack OR migration → `--mode=isolated`. (Full table in the "Per-worktree dev stack" section.)
   - **Bring up the stack:**
     ```bash
     bash scripts/dispatch/stack-up.sh "$(git rev-parse --show-toplevel)" --mode=<chosen>
     ```
     The script writes `<worktree>/dispatch-stack/.env` with `STACK_FRONTEND_URL`, `STACK_BACKEND_URL`, etc. Source that file before navigating.
   - **Exercise the change:**
     - `mode=none`: integration test name + relevant assertion outcome IS the manual repro. **PSY-592 (May 2026)** is the canonical example — three tests (`_EmptyPermission`, `_InvalidEnum`, `_AcceptsAllValidEnumValues`), each asserting the exact response body. The test name + assertion outcome is what goes in the PR body's *Manual repro* section. Use `curl` against a backend you started on a free port ONLY when the test harness genuinely can't reach the path (rare — most paths have a test entrypoint). No browser navigation needed.
     - `mode=shared` / `mode=isolated`: navigate `$STACK_FRONTEND_URL`, exercise the canonical failing path the ticket described, and capture a screenshot of the new behaviour into `dogfood-output/PSY-{N}/screenshots/<short-name>.png`. STOP if the canonical failure mode does NOT now surface in the UI — the fix is incomplete; iterate from step 3 before proceeding. **Browser choice — parallel-wave frontend agents MUST use `agent-browser` (its own isolated Chrome), NOT the shared `chrome-devtools` MCP.** When multiple frontend agents run concurrently, the shared `chrome-devtools` MCP browser's page-selection gets hijacked across sessions — the `[selected]` page jumps to a sibling agent's dev port mid-navigation, producing contaminated/corrupted screenshots and forcing retries (see the browser-layer collision anti-pattern below). `agent-browser` gives each agent its own isolated context, so concurrent navigation + screenshot capture stay clean. A single non-parallel dispatch may use either.
   - **Upload screenshots for the PR — gitignored paths never reach reviewers, and DRAFT releases 404.** `dogfood-output/` is gitignored, so a path reference in the PR body is unreviewable text, and the files vanish when the worktree is cleaned up. Host the PNGs on a **PUBLISHED** GitHub release (NOT `--draft`) and embed the **`releases/download/<tag>/<file>`** asset URLs in the PR body's `## Screenshots` section:
     ```bash
     # Create PUBLISHED (no --draft). A draft is parked under an `untagged-<hash>` ref
     # whose releases/download/untagged-…/ URLs 404 in the PR (broken images).
     gh release create psy-{N}-screenshots --title "PSY-{N} screenshots" \
       --notes "Screenshot assets for PSY-{N} PR." \
       dogfood-output/PSY-{N}/screenshots/*.png
     # Embed THIS URL form, one per file (do NOT use `.assets[].url` — that's the API
     # URL and also won't render):
     #   https://github.com/<owner>/<repo>/releases/download/psy-{N}-screenshots/<file>.png
     ```
     After capturing, verify each PNG shows what its filename claims (Read it back) AND confirm the embedded URL resolves (`curl -sI <url>` → `HTTP … 302`). Do NOT delete the release after the PR opens — the embeds depend on it persisting. **Caught 2026-06-06 (Production Ready Audit batch):** 3 PRs (PSY-980/983/992) embedded `untagged-<hash>` draft-release URLs that 404'd; the orchestrator had to publish each release + rewrite each PR body to `releases/download/<tag>/<file>`. (Earlier 2026-05-31 wave: PRs referenced gitignored paths only, requiring re-capture.)
   - **Tear down the stack** after capturing the artifact:
     ```bash
     bash scripts/dispatch/stack-down.sh "$(git rev-parse --show-toplevel)"
     ```
     Skipping this leaves processes + a docker compose project running; orchestrator's `stack-cleanup.sh --dry-run` at step 6 will flag the leak.
   - **Render-only refactor carveout.** Pure refactors that don't change behaviour (extracting a primitive across N existing call sites, renaming a prop, consolidating duplicate render logic) verify the user-facing surface via unit-test DOM assertions. If the local dev environment can't run end-to-end (backend unavailable, port conflict, DB seed missing), the agent MAY proceed with an honest-disclosure Manual repro section: *"Unit tests at `<file>` (N lines, M cases) cover the rendered output for all affected surfaces. Local navigation-level smoke skipped because <reason>. Recommended pre-merge: spot-check on Vercel preview or local-with-backend."* This is **NOT a free pass** — specifically for refactors where unit-test DOM assertions cover what manual repro would verify, AND the local environment genuinely can't run. Surface the limitation explicitly per CLAUDE.md "if you can't test the UI, say so explicitly rather than claiming success." Most often invoked during an orchestrator-takeover (Step 1's take-over flow) of a render-only refactor where the dev backend isn't running. **Canonical example: PSY-613 (May 2026)** — orchestrator-takeover of `<UserAttribution />` primitive extraction (10 inline implementations replaced); 3080 unit tests + 137-line `UserAttribution.test.tsx` covered the rendered output; backend not running locally; PR body explicitly disclosed the gap and recommended a pre-merge spot-check.
   - **Stall-takeover carveout (PSY-627 watchdog pattern at chrome-devtools MCP).** When a dispatched agent stalls at step 5's manual repro — most commonly during browser navigation, login, or screenshot capture via chrome-devtools MCP — and has ALREADY committed implementation + tests + `/code-review` before the stall, the orchestrator's takeover MAY apply the render-only carveout to ship the PR without re-running browser verification. Gates: (1) unit tests at the changed surface must comprehensively cover the rendered output / form-submit shape / new behaviour (NOT just exist — review them); (2) the PR body's Manual repro section MUST explicitly disclose the stall, list the test coverage that substitutes for browser-MCP, and recommend a pre-merge Vercel-preview spot-check; (3) the diff must be render-or-data-refactor-shaped — new user-facing behaviour with no test coverage does NOT qualify (re-dispatch with the takeover-context prompt instead). **Canonical examples: May 10 wave** — PSY-585 (Create modal field) + PSY-599 (URL pre-validate) + PSY-630 (banner sweep) + PSY-574 (primitive migration) + PSY-575 (banner primitive) ALL hit the screenshot-capture stall and shipped via this carveout with disclosure. **Orchestrator recovery procedure when this happens**: (i) `git -C <worktree> log main..HEAD --oneline` to confirm commits present; (ii) `git -C <worktree> reset --hard origin/<branch>` ONLY if local diverged from a prior failed-rebase run (origin is the authoritative pushed state); (iii) `git -C <worktree> rebase origin/main` — resolve any conflicts with merged tickets that overlap scope (e.g. PSY-599 + PSY-563's drawer migration on `EntityEditDrawer.tsx`); (iv) `git diff origin/main --stat` to verify diff scope post-rebase matches the ticket's intended files (stale-base noise looks like the diff reverting recently-merged work — that's a rebase you forgot to do, not real intent); (v) run typecheck + relevant test scopes directly; (vi) `git push --force-with-lease`; (vii) `gh pr create` with the carveout disclosure in the PR body. Never silently merge a takeover PR without the disclosure — the reviewer needs to know the unit tests + Vercel preview are the only pre-merge signal.
   - **Post-`/code-review` push-step stalls also qualify under this carveout.** **PSY-842 (2026-05-24)** shipped via this pattern: agent committed implementation, ran `/code-review` cleanly (0 findings), then never reached `git push` / `gh pr create` — the task-completion notification returned only the truncated `/code-review` JSON output, no standard structured report. Orchestrator re-verified tests locally per `feedback_local_test_before_push.md` (`bun run test:run lib/api` + `bun run typecheck`, both clean against the agent's committed branch), pushed, and opened the PR with disclosure: *"Agent stalled after committing + running /code-review; orchestrator took over the push + PR step per psy-dispatch's stall-takeover carveout. Tests re-verified locally before push."* Same gates as the chrome-devtools-MCP version apply: commits must be present, tests must be green when re-run by orchestrator, code-review must have run, PR body MUST disclose the takeover so reviewers know the agent's final-state report was orchestrator-augmented. Signal that this kind of stall happened: the task-completion notification text is suspiciously short (just the tail of the last operation) and the worktree has commits but no `git push` evidence (`gh pr list --search "PSY-{N}"` returns empty).
   - **Before ANY stall-takeover, CONFIRM THE AGENT IS DEAD — a missing completion notification is NOT proof of a stall, and the takeover carveouts above presuppose a genuinely-dead agent.** A live agent with committed work + a clean worktree + no notification yet looks IDENTICAL to a stalled one — critically, it is ALSO exactly what an agent mid-`/adversarial-review` looks like (that gate runs long and silent before the agent re-pushes its fix commit + rewrites the PR body). Taking over here races a still-working agent and can clobber its in-flight fixes. **2026-06-22 (PSY-1206):** the orchestrator judged a LIVE agent "stalled" on that weak evidence, ran a SHALLOW inline adversarial pass, called it CLEAN (it wasn't), and used `ADVERSARIAL_REVIEW_SKIP` to open a PR on a false gate result; the agent then self-corrected — re-pushing its real adversarial-review fixes and rewriting the body. Gate the takeover: (1) positively confirm death — the process is actually gone AND no work has landed recently (`git -C <worktree> log -1 --format=%cr` shows the last commit's age; a commit from seconds/a-minute ago = still working, do NOT take over), not merely "no notification arrived"; (2) NEVER substitute a quick inline adversarial read for the real `/adversarial-review` gate — if you cannot run the real gate, do NOT `ADVERSARIAL_REVIEW_SKIP` a "looks clean to me" verdict. When uncertain, wait or re-dispatch with takeover context rather than race the agent.
   - **Docs-only PRs (no code path):** no manual repro applicable. Note `"docs-only, no manual repro applicable"` in your report and PR body. Skip stack-up entirely.
6. **Pre-commit isolation check.** Run `git status` from your worktree. Then run `git -C <main-repo-path> status` (the main repo absolute path). If the main repo shows YOUR file changes uncommitted, the harness CWD didn't propagate — recovery procedure:
   - Copy your edits from the main repo into your worktree (`cp` with absolute paths).
   - In the main repo, `git restore <leaked-paths>` to revert (use `git restore`, not `git checkout .` or `git clean` — both can wipe unrelated untracked files).
   - Verify `git status` in main shows only the pre-existing untracked files from session start.
   - Continue from your worktree.
7. Commit the implementation.
8. Run `/simplify` (Skill tool, skill: "simplify"; `/code-review` is user-invocable only and errors for an agent, see `pattern_code_review_not_agent_invocable.md`; say in the PR body that `/simplify` ran in its place). If it edited files, commit them as a SEPARATE commit `PSY-{N}: code-review pass`. **Re-run the relevant local tests from step 4** if code-review changed anything, and update the `Tested commit:` line (rule 12): the PR Test Record check fails on any change to your files after the named commit. Re-run the manual repro from step 5 only if code-review edited a file you exercised in step 5.
8.5. Run `/adversarial-review` (Skill tool, skill: "adversarial-review") — the hostile pre-PR gate; the change must EARN a clean verdict, not get the benefit of the doubt. **Check your own tool list first: a dispatched worktree agent usually DOES have the Agent tool** (verified 2026-09-06, PSY-2026: the agent spawned parallel fresh-context panels across three rounds), so spawn the panel as fresh `subagent_type: "general-purpose"` sub-agents with `model: "opus"`, all in one message; NEVER `subagent_type: "fork"` — a fork inherits your full orchestration prompt and can run the whole ship workflow on its own (PSY-1088 / PR #1246, `pattern_dispatch_fork_subagent_rogue.md`). Only if you genuinely lack the Agent tool, or the spawn fails and one retry fails too, tell the orchestrator you are falling back (an inline pass runs long and silent and trips the stall watchdog) and then run the four lenses INLINE (Saboteur / Future-Maintainer / Security / Completeness) against your branch diff, applying the skill's finding bar, and say in the PR body that no independent context reviewed the diff (the same fallback shape `/code-review` uses from a worktree; `pattern_subagent_inline_code_review.md` predates the 2026-09-06 observation and its "no Agent tool" premise is superseded; `pattern_dispatch_fork_subagent_rogue.md`'s "forbid all sub-agents" rule is narrowed to forks by rule 11 above). Inline is expected in that case, not an error. The Panel line names ONLY the lenses that actually reported; a lens that stalled or returned nothing is not listed and is never corroboration. Verdict handling:
   - **BLOCK** (any surviving CRITICAL/HIGH): fix the findings (or reject a wrong one with a concrete technical counter-argument), then re-run the lenses; cap 3 rounds. If you cannot clear the BLOCK, STOP and report — do NOT push (rule 3).
   - **CONCERNS** (MEDIUM only): fix what's cheap; disclose any deferral in the PR body.
   - **CLEAN**: proceed.
   Commit the review's fixes as a SEPARATE commit `PSY-{N}: adversarial-review fixes`, and re-run the relevant step-4 tests if it changed anything, updating the `Tested commit:` line (rule 12). The skill writes the branch pass-marker on a passing verdict. If you cannot reach a passing verdict, STOP and report to the orchestrator — do NOT bypass the gate (any bypass is a human-only escape hatch documented in the skill itself, never something a dispatched agent invokes to self-clear a BLOCK). Record findings + dispositions for the PR body's `## Adversarial review` section.
8.9. **Rebase onto latest `origin/main` — mandatory, immediately before push (PSY-922, non-negotiable #9).** One chained invocation, measured AND echoed before the rebase (afterwards the range is always empty, and a conflicting rebase exits non-zero — the echo must come first or a conflict eats the count): `git fetch origin main && PULLED=$(git rev-list --count HEAD..origin/main) && echo "pulled in: $PULLED" && git rebase origin/main`. Your worktree branched off main at DISPATCH time; siblings and parallel sessions have merged since. If `PULLED` > 0, re-run the step-4 gates that exercise your diff (typecheck + scoped tests at minimum) BEFORE pushing — see the interaction failure locally, not in CI — and set your PR body's `Tested commit:` line to the new HEAD you ran them on (rule 12); if the rebase changed files your step-8.5 adversarial pass covered, re-run the lenses. A rewriting rebase also means any commit SHAs already written into your PR-body draft are dangling — re-derive them from `git log --oneline origin/main..HEAD`. Conflicts: resolve only what is mechanically obvious within your ticket's scope; otherwise STOP and report (never auto-resolve a semantic conflict with a sibling's merged work).
9. **Push branch with `-u origin <branch>` — or `--force-with-lease` if step 8.9's rebase rewrote commits you had already pushed (never bare `--force`, which clobbers a parallel push; `--force-with-lease` bails if the remote moved). If your diff adds a migration, re-stamp its filename at PUSH TIME.** A migration filename's timestamp has to beat every migration already merged on `origin/main` when your PR *lands*, not when you *authored* it. golang-migrate silently skips any migration at or below the current `schema_migrations` pointer (it reports "no change" and exits 0), so a backdated file never applies and its columns simply never exist. Immediately before pushing, and again after any rebase that pulls in a sibling's merged migration, run `git fetch origin main && bash scripts/check_migration_timestamps.sh origin/main`. If it fails, `git mv` BOTH the `.up.sql` and the `.down.sql` to a fresh `date -u +%Y%m%d%H%M%S` stamp with contents unchanged, then amend or add a commit. **Canonical: stage outage 2026-08-02** (PSY-1708): two parallel worktrees authored `20260801120000` and `20260801143000` in author-time order, merged in the reverse order, and the lower-stamped migration was skipped in silence; every stage deploy failed for four hours until the DDL was replayed by hand. The Migration Lint CI job now fails this, but catching it locally saves a red-CI round trip.
10. Open PR with `gh pr create`. **Body-file freshness + real IDs (PSY-922):** `Read` the body file in the same turn that consumes it via `--body-file`, and never batch the refreshing `Write` with the consuming command (a cancelled `Write` otherwise ships a stale body silently — canonical 2026-05-30). Every PSY/PR number in the body must come from a just-run `linear issue view` / `gh pr view` / creation output, never from incrementing an adjacent number. Body template:
    ```
    ## Summary
    - <bullet 1>
    - <bullet 2>

    ## Test plan
    - [x] <command you ran locally>: <counts, e.g. 42 passed, 0 failed>
    - [x] <command you ran locally>: <counts>
    - [x] `/adversarial-review` — CLEAN (or CONCERNS addressed; fixes in separate commit)

    Tested commit: <full or 7+ character SHA of the commit the commands above ran on>

    ## Manual repro
    <Frontend: what you exercised — the canonical failing path from the ticket — and what you saw; the visual evidence goes in ## Screenshots below. Backend: exact `curl` command + response body verbatim, OR test name + relevant assertion output. "docs-only, no manual repro applicable" is the only valid placeholder.>

    ## Screenshots
    <Frontend tickets only — omit the section for backend-only/docs-only. Embed the draft-release asset URLs from step 5, one per screenshot, each with a one-sentence caption of what it shows. NEVER reference a local `dogfood-output/` path here — it's gitignored and unreviewable.>

    ![<what it shows>](<draft-release-asset-url>)

    ## Code review
    <one-line outcome: "no changes" OR "edited N files, -M net lines, <one-phrase summary>". Post-code-review retest commands belong in the Test plan above with [x].>

    ## Adversarial review
    `/adversarial-review` — <CLEAN, no findings | N findings addressed in separate commit `<sha>`>.
    - [HIGH] <finding> → fixed in `<short-sha>` (<one line>)
    - [MEDIUM] <finding> → <fixed | deferred: reason>
    Panel: <lens names that reported> — <fresh sub-agents, no prior session context | run INLINE: no independent context reviewed this diff>.

    Closes PSY-{N}
    ```
    The Test plan section must list the actual commands you ran in step 4, with `[x]` checkboxes (not unchecked) and their counts — they're statements of "I verified this", not aspirations. The `Tested commit:` line is required by the PR Test Record check (rule 12). The Manual repro section is the artifact from step 5; without it the PR is unverified and the orchestrator escalates as a process violation. The Code review section makes the code-review outcome auditable from the PR alone, not just the agent's return-message.

# Reporting back
Short report (under 300 words):
- Branch + worktree path; PR URL (or "not pushed — see Local tests run below" if you stopped on test failure)
- Files changed (count + brief category breakdown)
- Behaviour change (one or two sentences)
- **Local tests run (REQUIRED):** list every command you ran from step 4 and its outcome ("ok", "FAIL: <test name> — <one-line excerpt>"). If you skipped a class because it wasn't relevant to the diff, say so explicitly with one-sentence justification. An empty/missing field = orchestrator treats the PR as untested and escalates as a process violation.
- **Manual repro (REQUIRED):** what you exercised in step 5 and what you saw — mirrors the PR body's *Manual repro* section. Frontend: screenshot path + observed behaviour. Backend: command + observed output, or integration-test name + assertion outcome. Empty/missing = orchestrator treats the PR as unverified and escalates as a process violation.
- `/code-review` diff (or "no changes"). If code-review changed code, list the post-code-review re-run of the test commands from step 4. Manual repro re-run only if code-review edited a file you exercised in step 5.
- Isolation check: clean, or tripped + recovered
- **Proposed memory entries** (only if relevant): if your acceptance criteria called for a memory/CLAUDE.md note and no in-repo `CLAUDE.md` exists to land it in-PR, paste the proposed entry verbatim and identify the target section header in user-level `MEMORY.md` (e.g. "Key Non-Obvious Patterns"). Orchestrator applies post-batch.
- Scope-adjacent observations: out-of-scope patterns / refactors / warnings noticed. Do NOT expand PR scope to address them.
- Blockers / open questions

No full diff. Don't mark Done in Linear (happens on merge). Don't push to main. If you discover an unsurfaced design ambiguity during exploration OR any local test fails, STOP and report back instead of guessing or pushing.
```

## Anti-patterns

These supplement the ironclad rules with tactical guidance from observed batch failures. Rule restatements have been omitted — see "The ironclad rules" above.

- **Skipping `/code-review` for "small" tickets.** The discipline is the point. Most small tickets produce no code-review diff anyway; running it costs nothing.
- **Pushing past failing local tests by labeling them "pre-existing on main".** **PSY-588 (May 2026)** ran `go test ./...`, observed `TestCollectionHandlerIntegration/TestGetUserCollectionsContaining_OnlyMatchingCollections` failing in the `community` handlers package, judged it "unrelated to PSY-588 — reproduced on stashed main", and pushed PR #547 anyway. CI failed on the same test the agent had already seen locally — wasted CI cycle, PR looked broken to a casual reviewer despite the diff being clean, and the engineering-bar signal it sent ("agents push without testing their changes") triggered the user-feedback that produced rule 3 above. The judgment "this is pre-existing, safe to push" is NOT the agent's call to make unilaterally — STOP, escalate to the orchestrator, and let the user decide between (a) fixing the flake first (canonical recovery: a CI-restoration ticket like PSY-611 ran inline before the dependent batch lands), (b) skipping the test, (c) accepting the noise. Even when the agent's diagnosis is correct, the wasted cycle and the bar-setting cost is real. Encoded in rule 3 + step 4 of the work plan; this entry exists to keep the incident named so the cost stays visible.
- **Skipping the E2E run because the user's dev backend occupies port 8080.** E2E global-setup hard-checks port 8080 and refuses to start the test backend if anything is listening. The right move when the agent (or orchestrator) hits this is to STOP and ask the user to free port 8080 — not to skip E2E and push a frontend `e2e/` change unverified. Caught on PSY-611 (May 2026) where the user had a dev backend running locally; freeing it took ~10 seconds and unblocked the verification.
- **Opening a side-PR off stale main while a base-fix PR is still in flight.** If you open a separate-purpose PR (a docs-only skill update, an unrelated tooling tweak, etc.) while a CI-restoration / base-fix PR is still open and unmerged, your side-PR's branch is created from main BEFORE the fix lands and inherits the broken base. **PR #551 (May 2026)** hit this: the skill update was opened off main while #550 (PSY-611 CI restoration) was still in review; #551 inherited #550's red CI shape until #550 merged and #551 was rebased + force-pushed. Wasted one extra CI cycle. Either wait for the base-fix to merge before opening the side-PR, or commit upfront to rebasing it afterward and budget for the extra cycle.
- **Trusting `isolation: "worktree"` blindly.** In the May 2026 dogfood batch (PSY-551 through PSY-556), 2 of 6 agents had Edit/Write tool calls land in the main worktree's CWD despite the isolation flag. The agents that detected and recovered (copy-edits-to-worktree → `git restore` leaked paths in main → resume) shipped clean PRs; without the recovery they would have committed the wrong files to the wrong branch. Always verify isolation up front and pre-commit, and run the orchestrator-level diff check at step 6.
- **Using `git checkout .` or `git clean -fd` to "reset" main during recovery.** Both can wipe unrelated untracked files in the main worktree (e.g. another in-flight WIP, or session-scope draft files like a new skill). Use `git restore <specific paths>` only — target the leaked paths explicitly.
- **Dispatching a ticket whose targets are all gitignored.** A worktree creates an isolated branch, but edits to gitignored paths live only in the worktree's filesystem — they don't commit, don't push, don't reach a PR, and disappear when the worktree is cleaned up. **PSY-427 (May 2026)** hit this: the target was `docs/runbooks/agent-workflow.md` + `docs/INDEX.md`, and `docs/` is in `.gitignore`. Pre-flight check before step 4: run `git check-ignore -v` against each target file the ticket calls out (or run it against the entire `docs/` tree if the ticket is a docs-only update). If everything is ignored, abort the dispatch and do the work inline on main — the user reviews the diff in-conversation, accepts, and the ticket transitions Done directly. There is no merge event to gate on.
- **Dispatching from a stale local main (whole-batch CI failure).** Worktrees branch off local main; if it's behind origin/main at dispatch time, every PR inherits the same stale base. **The May 2026 dogfix sweep (PSY-558/559/560/561/562)** hit this: local main was 8 commits behind origin/main; two of those commits (PSY-357 + PSY-359) added test files exercising new collection paths; ALL 5 PRs failed the same Backend + E2E suites despite each PR's diff being clean and unrelated to collections. Frontend unit tests passed on every PR — the only suite actually exercising the diff. The signature is **identical CI failure shape across PRs that touch different files**. Three catches, in order: per-agent step 1 (branch off `origin/main` after an explicit fetch) makes the base current at start; per-agent step 8.9 (fetch + rebase immediately before push, PSY-922) catches the moved-during-the-agent's-window case at the source; step 7 is the orchestrator's recovery for anything that still drifted. Recovery is a parallel `git rebase origin/main && git push --force-with-lease origin <branch>` per worktree (per step 7).
- **Agents writing project-pattern docs to user-level MEMORY.md from inside their worktree.** When the per-agent prompt says "add a CLAUDE.md note" but no project-level `CLAUDE.md` exists in the repo, agents fall through to the user-level memory file at `~/.claude/projects/<project>/memory/MEMORY.md` — which sits OUTSIDE the worktree, OUTSIDE the repo, and OUTSIDE the PR. Same shape as the gitignored-target anti-pattern: edits that don't reach review. **PSY-558 + PSY-559 (May 2026)** both did this; content was correct and ended up in the right file, but it bypassed PR review and bypassed orchestrator visibility. Fix: the per-agent template's *Repo context* + *Reporting back* sections instruct agents to edit in-repo `CLAUDE.md` if present (lands in the PR), otherwise return the proposed entry in their report under *Proposed memory entries* — the orchestrator applies user-level `MEMORY.md` updates in step 7 with full visibility.
- **Dispatching while the main repo HEAD is on a side branch.** The harness's `isolation: "worktree"` flag creates each worktree off the main repo's CURRENT HEAD, not the named `main` ref. If the user has a feature/skill-update branch checked out at dispatch time, every dispatched PR would inherit that branch's unmerged commits — including the commit that branch was iterating on. **May 2026 dogfix-2 dispatch (PSY-601/613/616)** caught this: orchestrator's `pull --ff-only origin main` failed with `"Diverging branches"` even though local main was strictly behind origin/main; root cause was that the user had `dispatch-skill-level-a-and-fixes` checked out (their in-flight skill iteration). Without the Step-A `branch --show-current` guard, the dispatch would have produced 3 PRs each carrying a stray skill-update commit. Fix encoded in Step-A: check HEAD before sync, switch to `main` (with announcement) if the side branch is clean and synced, STOP and ask if it has uncommitted or unpushed work.
- **Calling `gh pr view --json merged` instead of `--json mergedAt`.** The field is `mergedAt` (ISO timestamp string when merged, `null` when not). `merged` doesn't exist; the call returns `Unknown JSON field: "merged"` and lists valid fields. Use `--json state,mergedAt` to read both at once. Also useful for the same check: `--json state,statusCheckRollup` for the merged-and-CI-was-green compound check. Caught: May 2026 dogfix-2.
- **Calling `gh pr create` from the main repo's CWD while on `main`, without `--head <branch>`.** `gh` defaults `--head` to the current HEAD branch; if that's `main` (because you committed to a feature branch then switched back to `main` before pushing/PR-creating, per the side-branch checkout-recovery flow in Step A), the call errors with `"head branch 'main' is the same as base branch 'main', cannot create a pull request"`. **Always pass `--head <branch-name>` explicitly** when opening a PR for a branch you've already pushed but switched away from. Caught: May 2026 dogfix-2 — orchestrator opened the skill-update PR after switching back to main, hit the error, retried with `--head` (one wasted turn). Mechanical; one extra flag.
- **Running `git pull` / `git status` from the orchestrator without `-C <main-repo>` after agents return.** The harness's CWD propagation can leave the orchestrator's shell inside a worktree that just completed; subsequent unscoped `git` calls then run inside the worktree, not the main repo. Symptom: `git pull --ff-only origin main` failing in unexpected ways, or `git status` reporting on the wrong branch. Distinct from the side-branch HEAD anti-pattern: that one is the user's choice, this one is harness CWD propagation. **Always use `git -C /Users/mtrifilo/dev/psychic-homily-web` (or `git -C <main-repo>`) explicitly** for main-repo operations after dispatch returns. If unsure, `pwd` first to verify CWD before running unscoped `git`. Caught: May 2026 dogfix-2 — orchestrator's `pull --ff-only` from the main repo path was actually executing inside a returned-agent worktree because Bash CWD had shifted there.
- **Drafting agent prompts from a stale skill snapshot when a SKILL.md update has merged mid-session.** Encoded in the new skill-currency check at the top of pre-flight; this entry exists to keep the cost named so the next orchestrator doesn't repeat it. **Caught: May 2026 dogfix-2** — wave-1 orchestrator's snapshot of psy-dispatch SKILL.md was loaded BEFORE the user merged a rule-10 update adding the manual-repro requirement. Wave-2 prompts (PSY-601/613/616) were authored from that pre-merge snapshot; agents shipped sound PRs but skipped the new manual-repro / `go build`-first / new-PR-template conventions. Re-reading the file before dispatch would have caught it.
- **Stalls cluster at chrome-devtools MCP screenshot / login / navigation calls (PSY-627 watchdog).** May 10 wave hit this **5 of 8 agents** (PSY-585/599/630/574/575) — all at step 5 manual repro after completing implementation + tests + `/code-review`. PSY-627's general "agents stall on laptop sleep / WiFi" hypothesis is real, but the empirical concentration is on browser-MCP calls (network-bound, long-running, no intermediate stream output → the 600s watchdog kills them before recovery). The work itself is fine — the wasted cost is the orchestrator-takeover for what should have been the last 2 steps of the per-agent template. Mitigation is the stall-takeover carveout in step 5 of the per-agent template above: rebase, verify diff scope, run tests directly, push, open PR with disclosure. Do NOT silently merge takeover PRs without the carveout disclosure — the manual repro wasn't done, the reviewer needs to know. Pattern observation worth surfacing to the user at wave summary time so PSY-627's investigation can prioritise the MCP-browser path specifically; aggregate stall stats (how many agents, what tool, what step) when you see them.
- **Shared `chrome-devtools` MCP browser gets hijacked across parallel sessions (browser-layer collision).** This is the dispatch parallel-session collision (see "The ironclad rules" cross-cutting Step C + the `gh pr list --search` per-ticket cross-check) manifesting at the BROWSER layer rather than the branch / PR layer. **Caught 2026-06-06/07 (tag-facet wave, 5 concurrent frontend agents):** 4 of 5 agents independently reported the shared `chrome-devtools` MCP browser's `[selected]` page kept getting hijacked by sibling agents — page-selection jumped to another agent's dev port mid-flight, yielding contaminated / corrupted screenshots and forcing retries. Each agent worked around it by falling back to `agent-browser`'s isolated Chrome. Fix encoded in step 5 of the per-agent template: parallel-wave frontend agents use `agent-browser` (own isolated context) for navigation + screenshot capture; the shared MCP browser is reserved for single, non-parallel dispatches. Distinct from the chrome-devtools-MCP **stall** entry above (that's the 600s watchdog killing a long-running browser call); this one is cross-session page-selection contention that produces wrong-but-not-hung output.
- **Scope deviation must be documented in the PR body, not hidden.** If an agent (or orchestrator-takeover) ships less than the ticket's full stated scope — N of M sites migrated, partial cluster addressed, intentional skip — the PR body MUST have an explicit `## Scope deviation` section explaining WHAT was skipped, WHY, and what follow-up is recommended. **Canonical example: PSY-574 (May 10)** — VenueCard intentionally skipped from the 7-card migration because its nested-Link structure was incompatible with the new primitive AND VenueCard has a second `<Link>` for show-details that conflicts with the outer-Link invariant. The PR body documented "6/7 with rationale" so reviewers see the deviation without reading the agent's chat trace. Hiding scope deviations defeats the one-ticket-one-PR contract: a future reader assumes the PR shipped everything the ticket asked for. Encoded in the per-agent template's step 10 PR body convention — when scope deviates, add the section.
- **Cherry-pick-to-unblock pattern (carveout, NOT an anti-pattern).** When a separate PR's fix is blocking another PR's CI — and waiting for the separate PR to merge + then rebasing the blocked PR would burn another full CI cycle + risk a stale-base round — cherry-picking the fix commit directly into the blocked PR's branch is the pragmatic unblock. Gates:
   1. The fix must be small + obviously correct (no behaviour change beyond what the source ticket described).
   2. The blocked PR's body MUST disclose the cherry-pick + cite the source PR (e.g. `"## Why two commits in one PR — PSY-851 cherry-picked to unblock CI"`).
   3. The source PR is closed as `"superseded by cherry-pick in PR #X"` with a comment so the source ticket's history is preserved.
   4. Both `Closes PSY-{N}` references appear in the body (one for the original ticket, one for the cherry-picked ticket).

   NOT for: refactors, behaviour changes, large diffs. ONLY for narrowly-scoped fixes whose correctness is verifiable in isolation. **Canonical: PSY-851 → PSY-813 (2026-05-24)**. PSY-851's PR #820 was open but unmerged; PSY-813's PR #811 E2E Smoke was failing on the exact flake PSY-851 fixed; orchestrator cherry-picked PSY-851's commit into PSY-813's branch (force-push after rebase onto latest main), re-verified the spec locally per `feedback_local_test_before_push.md` (2 consecutive `bun run test:e2e --grep @smoke` passes), updated PR #811's body to disclose, closed PR #820 with the superseded comment. Net: saved one full CI cycle + one rebase round.

- **Trusting CI watch exit codes without re-reading check rows.** Two distinct failure modes: (1) **`gh pr checks <#> --watch` can exit 0 while checks are still failing** — **Caught 2026-06-08 (PSY-1042 / PR #1056):** watch returned exit 0 while E2E Smoke was red. Always re-run a fresh `gh pr checks <#>` and read every row before declaring green. (2) **Piping `gh run watch --exit-status` through `tail`/`grep` swallows the failure exit code** — a pipeline's exit code is the LAST command's (tail/grep = 0), so a failed CI run reports as success. **Caught 2026-05-31 (PSY-945):** orchestrator's background watch `gh run watch <id> --exit-status | tail -3` exited 0 on a run that had FAILED; the wrong signal survived until a direct `gh pr view --json statusCheckRollup` contradicted it, costing one diagnosis round. Correct shape for run-watch: redirect instead of pipe, then echo the code on its own line — `gh run watch <id> --exit-status > /tmp/watch.log 2>&1; echo "WATCH_EXIT_CODE=$?"` — and read the code from the output, never from the task's pipeline exit. For pr-checks: skip `--watch` for gating entirely; poll with fresh `gh pr checks <#>`. Related zsh gotcha from PSY-945: `status` is a READ-ONLY zsh special variable; `status=$?` errors out and kills the surrounding script — name it anything else.
- **Re-pushing a rebase without local re-verification while a parallel session is actively merging.** When branch protection requires up-to-date branches AND another session is merging every few minutes, every rebase + CI cycle (~8 min) races the next merge — and each newly-merged commit can introduce failures YOUR fix must absorb before it can land. **Caught 2026-05-31 (PSY-945, 3 rebase rounds):** round 1's CI failed because the rebase pulled in PSY-946, whose new tests leaked un-stubbed `/api/geo` fetches that the PR's own MSW `'error'` policy then flagged — the in-flight PR had to grow a handler for code merged AFTER it was authored. Mitigations, in order: (i) **run the relevant local suite in the worktree BEFORE pushing the rebase** — a CI cycle burned on a surprise failure loses the race AND the diagnosis time; (ii) when CI goes green, **ping the user to merge immediately** (proactive message) (never `gh pr merge --auto`: it merges once the required checks pass, without the read of the reporting test jobs rule 12 requires); (iii) if the race is lost again, repeat (i) — never push-and-pray. The agent-level mitigation (rebase-immediately-before-push, added to the per-agent template by PSY-922) shrinks but does not eliminate this window; the orchestrator owns the post-PR-open rounds.

## Related skills and memories

- **`psy-ticket`** — ticket *creation* (this skill is for ticket *execution*).
- **`linear-reference`** — workspace-agnostic `linear` CLI reference. Drop down to it when you need a command shape outside `psy-ticket`'s ticket-creation focus — `linear issue update --state` flags, posting comments on dispatched tickets (`linear issue comment add` rejects `--no-interactive`), project-update posts, milestone / document ops.
- **`code-review`** — invoked by every dispatched agent before opening its PR.
- **`/adversarial-review`** — invoked per-agent in step 8.5 (after `/code-review`, before push); the hostile "earn the pass" gate. Runs a real fresh panel when the agent has the Agent tool (it usually does; inline only as the fallback); fixes ship in a separate commit referenced in the PR body; the `PreToolUse` hook blocks `gh pr create` until it passes. User-level skill at `~/.claude/skills/adversarial-review/SKILL.md`.
- `feedback_code_review_before_pr.md` — `/code-review` AND relevant local tests run before every PR (single-ticket or batched); failure blocks push, escalate to orchestrator instead of pushing past it.
- `feedback_no_speculative_implementation.md` — when a ticket is ambiguous about WHAT to build, STOP and ask.
- `feedback_plan_mode_questions_first.md` — surface forks via `AskUserQuestion` before exiting plan mode / dispatching.
- `feedback_code_complete.md` — manage complexity, plan before coding, decompose big changes.
- `feedback_verify_before_push.md` — verify the fix actually fixes the thing before pushing.
- **`scripts/dispatch/stack-up.sh` / `stack-down.sh` / `stack-cleanup.sh`** — per-worktree dev stack helpers; full model documented in the "Per-worktree dev stack" section above. `stack-cleanup.sh [--dry-run]` is the authoritative orphan reaper, runnable anytime by the user or the orchestrator.
