#!/usr/bin/env bash
# scripts/check_pr_test_record.sh
#
# CI gate behind the PR Test Record check: a pull request's description must
# record the local test run its author did, and that record must still
# describe the change being merged.
#
# The record is two things in the description:
#   * one line `Tested commit: <sha>`: 7 to 40 hex characters, optionally in
#     backticks, optionally as a `-`, `*` or `+` list item, exactly once;
#   * a `## Test plan` section holding at least one checked `- [x]` item. The
#     section runs to the next level-1 or level-2 heading.
# Matching ignores case. CR line endings (GitHub's web editor sends CRLF) are
# dropped first, and lines inside ``` or ~~~ code fences are skipped, so an
# example in a fence is neither a record, a checked item nor a heading.
#
# The record passes when the named commit T is the head H, or when T is in
# H's history and H's tree is exactly T's own change replayed onto H's merge
# base: the tree `git merge-tree` writes with base mb(T), ours T and theirs
# mb(H), where mb(C) is the merge base of C and the base branch. A merge from
# the base branch that leaves the pull request's own lines alone reproduces
# H's tree, so an honest record survives it. Any other change since T, a
# later commit or a merge resolution that touched the pull request's lines,
# does not, and a replay conflict counts as a difference. Whole trees are
# compared, so a moved line, a re-indent, a mode change and a submodule
# pointer all count. Attributes are read from the empty tree, so a pull
# request's .gitattributes cannot choose a merge driver for the replay. Needs
# a git with `merge-tree --merge-base` and `--attr-source`.
#
# The base side is the base branch's current tip, not the event's base SHA:
# that SHA can predate a merge from the base already in the head, and a merge
# base computed against it would count the merged commits as the pull
# request's own change.
#
# A commit outside the head's history fails, so after a rebase or a squash the
# author re-runs the tests on the new head and names it.
#
# Pull requests opened by a GitHub App account (a login ending in [bot], such
# as dependabot[bot]; a person's login cannot contain brackets) are exempt.
#
# Input comes only from the environment, so description text is never part of
# a command line:
#   PR_BODY       the description (may be empty)
#   PR_AUTHOR     the author's login
#   PR_HEAD_SHA   the head commit, full 40-character hash
#   PR_BASE_REF   the base branch's current tip, as a ref or hash (origin/main)
#
# git runs in the current directory, which must be a clone holding both sides
# and their full history. No description text is ever echoed back, so a
# description cannot inject a workflow command into the log.
#
# Exit 0 = pass, 1 = fail. scripts/check_pr_test_record_test.sh is the
# self-test.

set -euo pipefail

FAILED=0

# One plain sentence per problem: what is wrong, then what to do. On a runner
# each one is also an annotation on the check.
problem() {
  FAILED=1
  if [ "${GITHUB_ACTIONS:-}" = "true" ]; then
    printf '::error::%s\n' "$1"
  else
    printf 'ERROR: %s\n' "$1" >&2
  fi
}

# Report and stop: the checks after a failure depend on what failed.
fail_now() {
  problem "$1"
  exit 1
}

author="${PR_AUTHOR:-}"
case "$author" in
  *'[bot]')
    echo "OK: $author is a bot account, and bot pull requests are exempt from the test record."
    exit 0
    ;;
esac

head_sha="${PR_HEAD_SHA:-}"
base_ref="${PR_BASE_REF:-}"
if ! [[ "$head_sha" =~ ^[0-9a-f]{40}$ ]]; then
  fail_now "PR_HEAD_SHA is not a full commit hash, so the check cannot run; the workflow must pass the pull request's head SHA."
fi
if [ -z "$base_ref" ]; then
  fail_now "PR_BASE_REF is empty, so the check cannot run; the workflow must pass the base branch ref, such as origin/main."
fi
if ! git cat-file -e "${head_sha}^{commit}" 2>/dev/null; then
  fail_now "Head commit $head_sha is not in this clone; re-run the job, and if it fails again check that the checkout fetches full history."
fi
if ! base_tip="$(git rev-parse --verify --quiet "${base_ref}^{commit}")"; then
  fail_now "Base ref $base_ref is not in this clone; re-run the job, and if it fails again check that the checkout fetches all branches."
fi

# --- 1. the description's form ------------------------------------------------
body="${PR_BODY:-}"
body="${body//$'\r'/}"

heading_re='^[[:space:]]{0,3}#{1,2}([[:space:]]|$)'
test_plan_re='^[[:space:]]{0,3}##[[:space:]]+test[[:space:]]+plan[[:space:]]*:?[[:space:]]*$'
fence_re='^[[:space:]]{0,3}(```|~~~)'
checked_re='^[[:space:]]*[-*+][[:space:]]+\[x\]([[:space:]]|$)'
record_start_re='^[[:space:]]*([-*+][[:space:]]+)?tested[[:space:]]+commit:'
record_re='^[[:space:]]*([-*+][[:space:]]+)?tested[[:space:]]+commit:[[:space:]]*(`?)([0-9a-f]{7,40})(`?)[[:space:]]*$'

record_lines=0
malformed_lines=0
tested=""
in_fence=0
in_test_plan=0
saw_test_plan=0
checked_items=0

shopt -s nocasematch
while IFS= read -r line || [ -n "$line" ]; do
  if [[ "$line" =~ $fence_re ]]; then
    in_fence=$((1 - in_fence))
    continue
  fi
  if [ "$in_fence" -eq 1 ]; then
    continue
  fi
  if [[ "$line" =~ $heading_re ]]; then
    if [[ "$line" =~ $test_plan_re ]]; then
      in_test_plan=1
      saw_test_plan=1
    else
      in_test_plan=0
    fi
    continue
  fi
  if [ "$in_test_plan" -eq 1 ] && [[ "$line" =~ $checked_re ]]; then
    checked_items=$((checked_items + 1))
  fi
  if [[ "$line" =~ $record_start_re ]]; then
    record_lines=$((record_lines + 1))
    if [[ "$line" =~ $record_re ]] && [ "${BASH_REMATCH[2]}" = "${BASH_REMATCH[4]}" ]; then
      tested="${BASH_REMATCH[3]}"
    else
      malformed_lines=$((malformed_lines + 1))
    fi
  fi
done <<<"$body"
shopt -u nocasematch

if [ "$saw_test_plan" -eq 0 ]; then
  problem "The description has no '## Test plan' section; add one listing each command you ran locally as a checked '- [x]' item with its result."
elif [ "$checked_items" -eq 0 ]; then
  problem "The '## Test plan' section has no checked '- [x]' item; list each command you ran locally as '- [x] <command>: <result>'."
fi

if [ "$record_lines" -eq 0 ]; then
  problem "The description has no 'Tested commit: <sha>' line outside a code block; add one naming the commit your local tests ran on, such as 'Tested commit: 1a2b3c4'."
elif [ "$record_lines" -gt 1 ]; then
  problem "The description has $record_lines 'Tested commit:' lines; keep only the one naming the commit your local tests ran on."
elif [ "$malformed_lines" -gt 0 ]; then
  problem "The description's 'Tested commit:' line does not name a commit; write it as 'Tested commit: <sha>' with 7 to 40 hex characters and nothing else on the line."
fi

if [ "$FAILED" -ne 0 ]; then
  exit 1
fi

# --- 2. the named commit against the head -------------------------------------
tested="$(printf '%s' "$tested" | tr '[:upper:]' '[:lower:]')"

# The prefix test stops a tag or branch whose name happens to be hex from
# standing in for the commit the line names.
tested_full="$(git rev-parse --verify --quiet "${tested}^{commit}" 2>/dev/null || true)"
case "$tested_full" in
  "$tested"*) ;;
  *)
    fail_now "Tested commit $tested does not resolve to one commit in this repository; give its full 40-character hash, and if you rebased or force-pushed since testing, re-run your tests on the new head and name that."
    ;;
esac

head_short="$(git rev-parse --short "$head_sha")"
tested_short="$(git rev-parse --short "$tested_full")"

if [ "$tested_full" = "$head_sha" ]; then
  echo "OK: the description's Tested commit $tested_short is the head."
  exit 0
fi

if ! git merge-base --is-ancestor "$tested_full" "$head_sha"; then
  fail_now "Tested commit $tested_short is not in this pull request's history (head $head_short); name the commit your local tests ran on, and after a rebase or force-push re-run them on the new head and name that."
fi

# The comparison below would fail this too (its own change is empty); this
# branch exists for the clearer message.
if git merge-base --is-ancestor "$tested_full" "$base_tip"; then
  fail_now "Tested commit $tested_short is a commit of the base branch, not of this pull request; name the commit on this pull request's branch that your local tests ran on."
fi

# The replay the header describes. merge-tree exits 1 on a conflict, which is
# a difference; any higher code is a git failure.
if ! tested_base="$(git merge-base "$tested_full" "$base_tip")" \
  || ! head_base="$(git merge-base "$head_sha" "$base_tip")"; then
  fail_now "Tested commit $tested_short or head $head_short shares no history with $base_ref; check that the pull request targets the right base branch, then re-run the job."
fi
empty_tree="$(git hash-object -t tree /dev/null)"
replay_status=0
replayed="$(git --attr-source="$empty_tree" -c merge.renormalize=false \
  merge-tree --write-tree --no-messages --merge-base="$tested_base" \
  "$tested_full" "$head_base")" || replay_status=$?
if [ "$replay_status" -gt 1 ]; then
  fail_now "git could not replay the pull request's change at Tested commit $tested_short onto $base_ref; re-run the job, and if it fails again read the git error above this line."
fi

if [ "$replay_status" -ne 0 ] || [ "${replayed%%$'\n'*}" != "$(git rev-parse "${head_sha}^{tree}")" ]; then
  fail_now "Head $head_short is not Tested commit $tested_short plus merges from $base_ref, because the pull request's own files changed since, in a later commit or in a merge that touched them; re-run your local tests on the head and update the 'Tested commit:' line to name it."
fi

echo "OK: the description's Tested commit $tested_short is in the head's history, and the head $head_short is that commit plus merges from $base_ref."
