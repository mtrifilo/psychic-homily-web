---
name: psy-dispatch
description: Work several Psychic Homily Linear tickets at the same time, one background agent per ticket, each in its own git worktree, then merge the finished pull requests as a batch. Use when the user lists PSY-XXX tickets and says "tackle in parallel", "dispatch these", "batch these tickets", or continues such a sweep with its last ticket. Also use it to merge a set of ready PRs. Tickets that change what people see go to psy-solo instead.
argument-hint: "[PSY-XXX, PSY-YYY, ... or screenshot of a Linear list]"
---

# psy-dispatch: several tickets at once

Read `.claude/skills/psy-shared/ship-rules.md` first, all of it. It has the rules every agent follows; this file is the part of the orchestrator. "Ship rules N" means a section there.

**Not here:** a ticket that changes what people see (`psy-solo`, one at a time, owner), a single stand-alone ticket (`psy-solo`; one more ticket for a sweep that is running does belong here), a whole backlog (`psy-loop`). A ticket whose files git ignores (`docs/`, `CLAUDE.md`; check with `git check-ignore -v <path>`) has nothing to put in a PR: do it yourself, in the main checkout.

## 1. Main is healthy

`gh run list --branch main --event push --workflow CI --limit 15 --json databaseId,status,conclusion,headSha,displayTitle`. Read the newest finished run (ship rules 9 for a cancelled one). Red: do not dispatch, because every agent would inherit it. Get it fixed first; dispatching anyway needs the owner's word.

## 2. Read every ticket

With comments, all in one message. Note open decisions, acceptance criteria, files, migrations, and which tickets touch the same files.

## 3. Nobody else has it

```bash
git fetch origin
git branch -a | grep -iE "PSY-N([^0-9]|$)"
git worktree list | grep -iE "PSY-N([^0-9]|$)"
gh pr list --search "PSY-N" --state all --json number,state,title,url
gh pr list --search "<two or three title words> in:title" --state all --json number,state,title,url
gh pr list --state open --limit 50 --json number,title,headRefName
linear issue list --team PSY --state started --sort priority --all-assignees --no-pager
```

A command that prints an error or its help has found nothing out: fix it and run it again. A hit for the ticket means it is not fresh work. All sessions commit under one name, so judge whose it is by the age of the last commit, who holds the worktree, and the live sessions.

- **Merged PR,** also under another ticket number: compare it with the acceptance criteria. Done: say so on the ticket, dispatch nothing. Partly done: cut the ticket down to the rest.
- **Unfinished branch or worktree of an agent that has stopped:** continue it (section 7).
- **It may be alive:** leave the ticket out and tell the owner.
- Never delete someone's work, or work around it with a second branch, without the owner's yes.

Tickets that share files, or build on something an open PR changes, wait or go in sequence. Ask live sessions what they have open (`ListAgents`, `SendMessage`).

## 4. Decide, then dispatch

1. Settle every open decision with the owner in one round before any agent starts (ship rules 1). An agent cannot ask them.
2. Check each premise against `origin/main` (ship rules 3).
3. Move the tickets to "In Progress".
4. Start all agents in one message: `Agent` with `subagent_type: "opus-medium"`, `isolation: "worktree"`, `run_in_background: true`. For database, sign-in or security work use `general-purpose`, `model: "opus"`, `effort: "high"`. Never `fork`.

Agents run their tests one after another behind the shared lock, so more than three at a time gains little.

### The brief

The agent knows nothing of this conversation.

```markdown
Build PSY-N: <title>, from a fresh branch to an open, reviewed pull request. Do not merge it.

First read `.claude/skills/psy-shared/ship-rules.md` in your worktree, sections 1 to 8. They bind you. Then CLAUDE.md in the main checkout (<absolute path>), these memory files: <absolute paths that bear on this work>, and the ticket with its comments.

- Branch `PSY-N/<short-name>` from `origin/main`. <To continue earlier work instead: "Continue branch X at <sha>: check it out, do not start over. Done so far: ... Left: ..."> If `git rev-parse --show-toplevel` is not under `.claude/worktrees/`, stop.
- Review tier: <P2 full panel | P3 one round | P4 one fresh lens>.
- Decided already, do not choose differently: <the owner's answers, or "nothing was open">.
- Scope: <what to build, with paths checked on main; what to leave alone, and who has it>.
- Tests: <the ones you know of>. How to see it work: <what to try, stack mode>.
- Private: no email address, token or real visitor data in the commit, PR or ticket.

You cannot ask the owner. If something is undecided, the premise is wrong, or a test fails (section 5 has the one exception), commit and push what you have and stop with a report.

A silent wait of 10 minutes kills you. So a command that takes minutes or waits for the heavy lock runs in the background with its output in a file, and you look at the file every two minutes or so (`sleep 120; tail -3 <file>`) until it is done; the rest runs in the foreground. Commit as you go. Close every browser, server and stack you started.

Report, short: PR and head sha; what changed; every test command with its result; what you did to see it work and what you saw; reviews, each finding and what became of it; differences from the ticket; findings outside its scope (do not file tickets); proposed memory entries (do not edit memory files); anything you could not check.
```

## 5. While they run

You are told when each one ends; do not poll. Write the next briefs, or answer the owner.

## 6. When one reports

1. A blocker or question comes first. A stopped agent that is resumed can come back in the wrong directory, so for more work start a fresh one that continues the branch, with the answer in its brief (section 7 says how to hand the branch over). Resume with `SendMessage` only an agent that broke off in the middle.
2. Compare the report with the PR. `gh pr view <n> --json files,body,headRefOid`: the files fit the ticket; the body has a Test plan, one Tested commit line, Coverage gaps and Adversarial review; every claimed test and lens is there. A claim the PR does not show is not a result. Read the check rows (ship rules 8).
3. `git status` in the main checkout shows no edits from an agent. `bash scripts/dispatch/stack-cleanup.sh --dry-run` lists stacks, also ones in use. Never run it without `--dry-run`: it removes all of them. Take down one, when nobody uses it, with `stack-down.sh <its worktree>`.
4. The same finding from two agents is one audit ticket. Other findings outside scope: ship rules 3. You file the ticket or write the follow-up, since agents may not. Never widen a running PR.
5. Put proposed memory entries in yourself, after reading the current file. Upload screenshots an agent was not allowed to.
6. Comment on the ticket: what shipped, corrections to its premise, what is left.

## 7. A stopped agent

No report is not proof that it stopped: a review panel is silent for a long time. It is dead when you were told it ended or failed, or when neither its commits (`git -C <worktree> log -1 --format=%cI`) nor its transcript file (`ls -l` on it, in the session's `tasks/` folder; do not read it) has moved for an hour. Until then leave it alone.

Then look at `git -C <worktree> log --oneline origin/main..HEAD` and `status`. Work worth keeping: a fresh agent finishes it in a worktree of its own, going through every step that is not proven done, the real review panel included, and the PR says it was taken over. **To hand the branch over:** commit and push everything in the old worktree, move its notes (`git status --porcelain --ignored`, `docs/` above all) to the main checkout, take its stack down (`stack-down.sh <worktree>`), then unlock and remove the worktree (ship rules 9, last step), since it holds the branch. The pass marker belongs to the directory and branch, so the new agent earns its own. You enter an old worktree with `EnterWorktree` only while no agent is running, because that locks running agents out of theirs. Work that is thin or wrong: ask the owner before discarding it. Asking an agent about a running job, write "check your suite's result", never "your suite has finished": it will believe you.

## 8. Merge the batch

You merge PRs that have earned it, without asking the owner. Ship rules 9 has the conditions, "How a PR gets into a batch", and what a merge owes afterwards.

- Order them: a stacked one after its parent, one with a migration before any with a newer migration timestamp.
- Leave waiting PRs as they are; do not press Update branch or rebase them. Only a conflict the script names sends a PR back to an agent (as in section 6, step 1): "#M caused it; read its diff for these files, keep both intents, rerun your tests, have the review look at anything beyond a mechanical merge, update the Tested commit line".
- Afterwards watch main's full run, clear a red one before anyone merges again, run the stage check for visible changes, remove the merged worktrees.

Then tell the owner, in one message: what merged, what was left out and why, what needs them.
