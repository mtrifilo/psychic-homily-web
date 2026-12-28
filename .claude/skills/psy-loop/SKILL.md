---
name: psy-loop
description: Work a Linear project's backlog down to zero with a steady number of dispatched agents, merging in batches as pull requests get ready. Use when the user says "work the backlog in groups", "keep the slots full", "loop until the project is done", or hands over a project and asks to drive it to completion. Adds slots, picking, follow-ups and the end of the loop on top of psy-dispatch.
argument-hint: "[Linear project name] [slots=3]"
---

# psy-loop: a project down to zero

Read `.claude/skills/psy-shared/ship-rules.md` and `.claude/skills/psy-dispatch/SKILL.md` first. This file adds only what a standing loop needs. For one ticket use `psy-solo`, for one round `psy-dispatch`.

## Who does what

**You:** keep the slots full, check premises, write briefs, check reports, merge what has earned it, watch main, check stage, keep the follow-ups document.
**The owner:** decisions, designs, wording, every promote to production, the number of slots, and when to stop.

**Slots:** three agents at a time (owner), or the number they give. An agent's reviewers count inside its slot. A slot is free when its agent reports, not when the PR merges. Fill it at once instead of waiting for a round to end, so keep the next briefs written.

## Start

1. Read the project's memory file and its last handoff.
2. Open or continue the follow-ups document, `docs/handoffs/<date>-<project>/follow-ups.md`. Git ignores `docs/`; keep it in the main checkout.
3. Check that main is healthy (`psy-dispatch` section 1), and which other sessions are live and what they have open.

## Each turn

1. **List what is left:** `linear issue list --project "<full name>" --team PSY --sort priority --all-assignees --all-states --limit 0 --no-pager`. This command has no `--json`; with it, it prints help and exits 0.
2. **Pick** the highest priority whose files no running agent and no open PR touches. Tickets that wait for the owner (a decision, wording, a design) stay out. UI tickets go one at a time through `psy-solo`. Join small siblings into a family PR (ship rules 3).
3. **Bring the owner's questions together** in one round while other slots run. Write their answers on the tickets, dated.
4. **Dispatch** as in `psy-dispatch` sections 3 and 4, with the review tier in the brief. Note the agent's name next to the ticket.
5. **On a report,** follow `psy-dispatch` section 6. Then run what the agent could not: read-only counts on stage or production that a migration depends on (`cd backend && railway variables --json -s Postgres -e <env> | jq -er .DATABASE_PUBLIC_URL` into a variable, never printed; with `PGOPTIONS='-c default_transaction_read_only=on'` in front of `psql`), posted on the PR before the merge. If a permission check refuses, give the owner the query; do not guess the number.
6. **Merge what is ready** as a batch (`psy-dispatch` section 8), several PRs together, in order. Waiting PRs are not updated to main. One that conflicts goes to a fresh agent with the conflict in the brief; when several conflict, the one with the largest change to the shared files goes first.
7. **Tell the owner** in one message: merged, running, waiting for them.
8. **Between rounds** remove merged worktrees (ship rules 9). They and the Go build cache fill the disk. `go clean -cache` only when nothing is building.

## Production

Only on the owner's word, each time, with `psy-deploy-prod` in full.

## The end

- When the review rounds find no real harm any more and only polish is left, say so with a reason per ticket and recommend stopping. If they say to go on, finish all of them.
- At zero: what shipped, for a reader who was not there; the follow-ups document for them to go through; open decisions; what they asked for next.
