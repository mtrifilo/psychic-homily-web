---
name: psy-solo
description: Work one Psychic Homily Linear ticket end to end, from reading it to a merged pull request. Use when the user names a single PSY-XXX ticket ("let's do PSY-657", "next is PSY-656"), and for every ticket that changes what people see, since UI work goes one at a time with real screenshots. Covers the design and decision gates, tests, reviews, the PR, merging with the batch script, and the stage check afterwards.
argument-hint: "PSY-XXX [+ context like 'next' or 'merged, next']"
---

# psy-solo: one ticket, from start to merged

Read `.claude/skills/psy-shared/ship-rules.md` first, all of it. It has the rules and commands; this file has the order. "Section" below means a section there.

Use `psy-dispatch` for two or more backend tickets at once, `psy-loop` to work a whole project down, `psy-ticket` to file tickets. UI tickets come here (owner), because dispatched agents tend to stall in the browser and ship without having seen the page.

## Steps

1. **Is it free?** Look for earlier or parallel work with the search in `psy-dispatch` section 3. Your own earlier work: continue it. A merged PR that did the same: report it, build nothing. Someone else's open PR, branch or worktree: stop and say so.
2. **Set up.** `EnterWorktree`, branch from `origin/main` (section 2), ticket to "In Progress".
3. **Read.** The ticket with its comments (`linear issue view PSY-N --json | jq -r '.description, (.comments[]?.body // empty)'`), the memory files that name it or its project, the code it cites, and the nearest existing example of what you will build. Check the premise (section 3).
4. **Settle the open questions before writing code** (section 1): decisions, the approved Figma design for any UI change, new wording. Ask once, together.
5. **Build.** Reuse the shared components in `frontend/components/shared/`. Commit and push early.
6. **Test** what you changed (section 5).
7. **See it work,** with light and dark screenshots for UI (section 6). If a tool fails, repair it and go on; a crashed browser or server is not a reason to stop checking.
8. **Review:** `/simplify`, `/code-review`, `/adversarial-review`, then `/psy-self-review` for UI work (section 7). If a later fix changes code, review that too.
9. **Follow-ups.** Findings outside the ticket go in the follow-ups document (section 3). Work the owner agreed to leave out is named in the PR under Scope deviation.
10. **Open the PR** (section 8) and read its checks. A failed check: fix it and push again.
11. **Merge it once it has earned it,** without asking (section 9: the conditions, then "How a PR gets into a batch"). Another session's PR goes along only if that session agrees. A PR that is behind main is fine: do not press Update branch or rebase to catch up. If a condition does not hold, leave the PR open and say which one.
12. **Afterwards** (section 9): watch main's full run on the merge commit, clear a red main before anything else, run the stage check for a visible change with the batch PR's number, close servers and browsers, remove the worktree.
13. **Tell the owner** what shipped, what you could not check, and what waits for him.

If the owner dispatched this work through another agent that said "do not merge", stop after step 10.
