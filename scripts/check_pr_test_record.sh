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
# dropped first. Lines GitHub does not show as text are skipped, so an example
# there is neither a record, a checked item nor a heading: lines inside a
# fenced code block (opened by 3 or more backticks or tildes, at most 3 spaces
# in, closed by a run of the same character at least as long), and lines
# inside an HTML comment that starts a line.
#
# The record passes when the named commit T is the head H, or when every
# commit on H's first-parent line after T is a clean merge from the base
# branch: two parents, the second already in the base branch, and a tree equal
# to the one `git merge-tree` writes for those parents. That is the shape
# GitHub's Update branch button and `git merge origin/main` leave, and it
# leaves the pull request's own change as tested. Anything else since T fails:
# an ordinary commit, a merge whose tree differs from the clean merge (a
# conflict resolution or an edit made in the merge), or a merge of a branch
# that is not in the base. Each merge is checked as it happened, not replayed
# in one step, because merging is not associative. Attributes are read from
# the empty tree, so a pull request's .gitattributes cannot choose a merge
# driver. Needs a git with `merge-tree --write-tree` and `--attr-source`.
#
# The base side is the base branch's current tip, not the event's base SHA:
# that SHA can predate a merge from the base already in the head, and that
# merge's second parent would then wrongly read as not in the base.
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
#   PR_BASE_REF   the base branch's current tip, as a full ref or hash
#                 (refs/remotes/origin/main: a short name could resolve to a
#                 tag of the same name)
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
  fail_now "PR_BASE_REF is empty, so the check cannot run; the workflow must pass the base branch ref, such as refs/remotes/origin/main."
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
fence_open_re='^[[:space:]]{0,3}(`{3,}|~{3,})(.*)$'
fence_close_re='^[[:space:]]{0,3}(`{3,}|~{3,})[[:space:]]*$'
comment_open_re='^[[:space:]]*<!--'
checked_re='^[[:space:]]*[-*+][[:space:]]+\[x\]([[:space:]]|$)'
record_start_re='^[[:space:]]*([-*+][[:space:]]+)?tested[[:space:]]+commit:'
record_re='^[[:space:]]*([-*+][[:space:]]+)?tested[[:space:]]+commit:[[:space:]]*(`?)([0-9a-f]{7,40})(`?)[[:space:]]*$'

record_lines=0
malformed_lines=0
tested=""
fence=""
in_comment=0
in_test_plan=0
saw_test_plan=0
checked_items=0

shopt -s nocasematch
while IFS= read -r line || [ -n "$line" ]; do
  # A comment ends at the first line holding -->, with no fences inside it,
  # as GitHub renders one, so the comment state is checked first. fence holds
  # the opening run while inside a fenced block: a closing run is the same
  # character, at least as long, and a backtick run followed by more backticks
  # on the line is inline code, not a fence.
  if [ "$in_comment" -eq 1 ]; then
    case "$line" in *'-->'*) in_comment=0 ;; esac
    continue
  fi
  if [ -n "$fence" ]; then
    if [[ "$line" =~ $fence_close_re ]] && [ "${BASH_REMATCH[1]:0:1}" = "${fence:0:1}" ] \
      && [ "${#BASH_REMATCH[1]}" -ge "${#fence}" ]; then
      fence=""
    fi
    continue
  fi
  if [[ "$line" =~ $comment_open_re ]]; then
    case "$line" in *'-->'*) ;; *) in_comment=1 ;; esac
    continue
  fi
  if [[ "$line" =~ $fence_open_re ]]; then
    case "${BASH_REMATCH[1]}:${BASH_REMATCH[2]}" in
      '`'*:*'`'*) ;;
      *)
        fence="${BASH_REMATCH[1]}"
        continue
        ;;
    esac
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

# The walk below would fail this too; this branch exists for the clearer
# message.
if git merge-base --is-ancestor "$tested_full" "$base_tip"; then
  fail_now "Tested commit $tested_short is a commit of the base branch, not of this pull request; name the commit on this pull request's branch that your local tests ran on."
fi

# Every commit after T on the head's first-parent line must be a clean merge
# from the base branch; see the header. rev-list lists them newest first, and
# the oldest one's first parent must be T itself. The checks above leave no
# known history that breaks only that last condition; it stays as a guard.
empty_tree="$(git hash-object -t tree /dev/null)"
if ! after_tested="$(git rev-list --first-parent "${tested_full}..${head_sha}")"; then
  fail_now "git could not list the commits after Tested commit $tested_short; re-run the job, and if it fails again read the git error above this line."
fi
first_parent=""
while IFS= read -r commit; do
  [ -n "$commit" ] || continue
  commit_short="$(git rev-parse --short "$commit")"
  read -r _ parent_one parent_two extra_parents <<<"$(git rev-list --parents -n 1 "$commit")"
  if [ -z "$parent_two" ] || [ -n "$extra_parents" ]; then
    fail_now "Commit $commit_short, after Tested commit $tested_short, is not a merge from $base_ref, so the pull request changed since the test run; re-run your local tests on the head $head_short and update the 'Tested commit:' line to name it."
  fi
  first_parent="$parent_one"
  if ! git merge-base --is-ancestor "$parent_two" "$base_tip"; then
    fail_now "Merge $commit_short, after Tested commit $tested_short, brings in commits that are not on $base_ref; re-run your local tests on the head $head_short and update the 'Tested commit:' line to name it."
  fi
  merge_status=0
  clean_tree="$(git --attr-source="$empty_tree" -c merge.renormalize=false \
    merge-tree --write-tree --no-messages "$parent_one" "$parent_two")" || merge_status=$?
  if [ "$merge_status" -gt 1 ]; then
    fail_now "git could not re-create merge $commit_short; re-run the job, and if it fails again read the git error above this line."
  fi
  if [ "$merge_status" -ne 0 ] || [ "${clean_tree%%$'\n'*}" != "$(git rev-parse "${commit}^{tree}")" ]; then
    fail_now "Merge $commit_short, after Tested commit $tested_short, is not a clean merge of $base_ref (it resolved a conflict or carries an edit); re-run your local tests on the head $head_short and update the 'Tested commit:' line to name it."
  fi
done <<<"$after_tested"
if [ "$first_parent" != "$tested_full" ]; then
  fail_now "Tested commit $tested_short is not on the head's first-parent line, so the head is not that commit plus merges from $base_ref; re-run your local tests on the head $head_short and update the 'Tested commit:' line to name it."
fi

echo "OK: the description's Tested commit $tested_short is in the head's history, and the head $head_short is that commit plus merges from $base_ref."
