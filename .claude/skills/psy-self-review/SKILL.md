---
name: psy-self-review
description: Check a drafted pull request text against what was really done, before the PR opens. Finds ticked test items with no run behind them, behaviour in the diff that nobody exercised or disclosed, and a few traps this codebase has. Use after /adversarial-review on any PR with ticked test items for a user-visible change, or when the user says "/psy-self-review".
argument-hint: "[path to the drafted PR text, or a PR number]"
---

# psy-self-review: is the PR text true?

`- [x]` in a PR says "I did this and saw it". This checks that, before the PR opens. It does not look for bugs in the code; `/code-review` and `/adversarial-review` do. Skip it for backend, docs or config changes. Run it again if a rebase or a late fix changed what the text claims.

## Run it

Gather the drafted text, `git diff origin/main...HEAD`, `git log origin/main..HEAD`, and **the evidence**: for each ticked item, the command and the end of its output, or the screenshot's path. Take the evidence from your session, not from memory. No evidence: leave that item's field empty.

Start three `opus-medium` sub-agents in one message (never `fork`), each with all of that and one job. They only read. Each finding: BLOCKING, WARNING or NIT, with the line it is about.

**1. Evidence.** For each ticked item:
- A test command: its output shows the same counts and no failure.
- A review: it ran, and its outcome matches.
- A manual check: at least one page opened and seen, or a `curl` with its answer. "Signed in and signed out", "full and empty" or "light and dark" need one for each side.
- Each screenshot, opened: does it show what the text says?
- `Tested commit:`: exactly one line, a commit on this branch, with no change to the PR's own files after it. Anything else is BLOCKING.

A ticked item without evidence is BLOCKING.

**2. Gaps.** For each behaviour the diff adds or changes, does the text say it was exercised, or name it under Coverage gaps? Look at both sides of a new condition, closing as well as opening, loading and error states of a new request, and the state after something was removed. Not mentioned: WARNING.

**3. Form and traps.**
- `Closes PSY-N` is there. No placeholder such as `PSY-XXX`. Coverage gaps and Adversarial review are there. Work left out is under Scope deviation. Title under 70 characters.
- A shared component that renders nothing when signed out: do its siblings (`FollowButton`, `NotifyMeButton`, `AddToCollectionButton`) do the same?
- A section shown on optional API data tests the content, not the object: `{}`, `[]` and `0` arrive often.
- A dialog that sets a URL hash when it opens clears it when it closes.
- A year passed to `StatsList` is wrapped in `String()`, or it shows as `1,980`.

## Then

- **BLOCKING:** do the check now, or untick the item and write under Coverage gaps that nobody did. Then run this again. The PR does not open before that.
- **WARNING:** exercise it, or disclose it.
- **NIT:** fix the text.

One ticked item states one thing. "All manual checks done" cannot be checked; split it.
