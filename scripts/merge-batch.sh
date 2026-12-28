#!/usr/bin/env bash
# scripts/merge-batch.sh
#
# Merge ready pull requests into main as one batch.
#
#   scripts/merge-batch.sh [--dry-run | --fixes-main] <pr> [<pr> ...]
#
#   --dry-run     report which PRs would go in, and change nothing
#   --fixes-main  merge while main is red; takes exactly one PR, the one that
#                 fixes or reverts what broke it
#
# The PRs are merged, in the order given, into commits on top of main. That
# line is pushed as a branch with one pull request of its own, so the required
# checks run once, on the combined code. When they pass, the batch is merged
# and GitHub marks every PR in it as merged, because main then holds its head.
# Each PR keeps its own merge commit, so one can be reverted alone.
#
# A PR is left out, with the reason, unless it is open, not a draft, from a
# branch of this repository, based on main, has an "## Adversarial review"
# section, has every required check passed with no other check failed, and
# merges without a conflict. One that carries commits of another open PR (a
# stacked PR) is left out unless that PR is in the batch before it: merging it
# would merge the other one too. The rest go on.
#
# The commits are made with git merge-tree and commit-tree, so no PR's files
# are checked out and none of its code or hooks runs here. PR titles and branch
# names are text anyone can influence; they are only ever passed as quoted
# arguments.
#
# One batch runs at a time on this machine, in any checkout: the lock is held
# by an open file descriptor and freed when the process ends, however it ends.
# A run that was killed leaves at most an open batch PR and its branch; the
# next run removes them.
#
# After a merge the main checkout is fast-forwarded to main, since new agent
# sessions read their skills from it. It is left alone when it is on another
# branch, has unsaved edits to tracked files, or has a file where main adds one.
#
# Exit 0: merged, or the dry run is done (a PR can still have been left out:
# read the lines). 1: nothing was merged; the reason is printed. Takes 2 to 15
# minutes plus any wait for another batch.
#
# Self-test: bash scripts/merge-batch_test.sh (macOS only, as lockf is).

set -euo pipefail

POLL_SECONDS=10
POLLS=90
LOCK="$HOME/.claude/psy-merge.lock"

die() {
  WHY_STOPPED="$1"
  printf '%s\n' "$1"
  exit 1
}

usage() {
  echo "usage: scripts/merge-batch.sh [--dry-run | --fixes-main] <pr> [<pr> ...]"
  exit 1
}

# No child holds the lock's descriptor: a git process that outlives this script
# (background maintenance) would keep the lock.
git() { command git "$@" 9>&-; }

DRY=0
FIXES_MAIN=0
case "${1:-}" in
  --dry-run) DRY=1; shift ;;
  --fixes-main) FIXES_MAIN=1; shift ;;
esac
[ $# -gt 0 ] || usage
for pr in "$@"; do
  [[ "$pr" =~ ^[1-9][0-9]*$ ]] || usage
done
if [ "$FIXES_MAIN" -eq 1 ] && [ $# -ne 1 ]; then
  die "--fixes-main takes exactly one PR: the one that fixes main"
fi

cd "$(dirname "${BASH_SOURCE[0]}")/.."

if [ "$DRY" -eq 0 ]; then
  mkdir -p "$(dirname "$LOCK")"
  exec 9>"$LOCK"
  if ! lockf -s -t 0 9; then
    echo "another batch is running; waiting for it to end"
    lockf 9
  fi
fi

REPO="$(gh repo view --json nameWithOwner --jq .nameWithOwner)"
REQUIRED="$(gh api "repos/$REPO/branches/main/protection" --jq '.required_status_checks.contexts[]')"
[ -n "$REQUIRED" ] || die "GitHub lists no required checks for main, so nothing would be checked"
EMPTY_TREE="$(git hash-object -t tree /dev/null)"

# Prints "green", or why main is not. The newest finished CI run on main decides.
# Only push events count: a fork's PR from a branch called main is listed under
# main too. A cancelled run in which no job ran a step was replaced by a newer
# push and is no verdict, so the next older run is read; with no newer run,
# main's tip is untested. A cancelled run that did start was stopped by a time
# limit or a person, and counts as red.
main_state() {
  local rows id status conclusion started newer=0
  rows="$(gh run list --branch main --event push --workflow CI --limit 30 \
    --json databaseId,status,conclusion --jq '.[]|"\(.databaseId)\t\(.status)\t\(.conclusion)"')" \
    || { echo "unknown: GitHub did not list its CI runs"; return 0; }
  while IFS=$'\t' read -r id status conclusion; do
    if [ "$status" = completed ]; then
      if [ "$conclusion" = success ]; then echo green; return 0; fi
      if [ "$conclusion" != cancelled ]; then echo "red: CI run $id ended as $conclusion"; return 0; fi
      started="$(gh run view "$id" --json jobs --jq '[.jobs[]|select((.steps|length)>0)]|length')" || started=unknown
      if [ "$started" != 0 ]; then echo "red: CI run $id was cancelled after it had started"; return 0; fi
      if [ "$newer" -eq 0 ]; then echo "untested: its newest CI run, $id, was cancelled before it started"; return 0; fi
    fi
    newer=1
  done <<<"$rows"
  echo "untested: no CI run with a verdict"
}

require_green_main() {
  local state
  [ "$FIXES_MAIN" -eq 0 ] || return 0
  state="$(main_state)"
  [ "$state" = green ] || die "main is $state. Only the PR that fixes main may merge now (--fixes-main)"
}

# Prints why a PR's checks do not allow a merge, or nothing when they do. gh
# exits non-zero for a pending or failed check, so its rows are what counts;
# when it cannot answer there are no rows, and every required check is missing.
check_problem() {
  local rows failed name missing=""
  rows="$(gh pr checks "$1" --json name,bucket --jq '.[]|"\(.bucket)\t\(.name)"' 2>/dev/null || true)"
  failed="$(awk -F'\t' '$1=="fail"||$1=="cancel"{print $2}' <<<"$rows" | paste -sd, -)"
  if [ -n "$failed" ]; then echo "failed: $failed"; return 0; fi
  while IFS= read -r name; do
    grep -qxF "pass"$'\t'"$name" <<<"$rows" || missing="$missing $name;"
  done <<<"$REQUIRED"
  [ -z "$missing" ] || echo "waiting for:$missing"
}

# Reads one PR into PR_HEAD, PR_BRANCH and PR_TITLE. PROBLEM is why it may not
# merge, or empty. A title with a skip marker would stop the batch's checks.
read_pr() {
  local info
  PROBLEM=""
  if ! info="$(gh pr view "$1" --json state,isDraft,isCrossRepository,baseRefName,headRefName,headRefOid,title,body)"; then
    PROBLEM="GitHub did not return it"; return 0
  fi
  PR_HEAD="$(jq -r .headRefOid <<<"$info")"
  PR_BRANCH="$(jq -r .headRefName <<<"$info")"
  PR_TITLE="$(jq -r .title <<<"$info" | tr -d '\000-\037\177')"
  PROBLEM="$(jq -r '
    if .state != "OPEN" then "it is \(.state | ascii_downcase)"
    elif .isDraft then "it is a draft"
    elif .isCrossRepository then "it comes from a fork"
    elif .baseRefName != "main" then "its base is \(.baseRefName), not main"
    elif (any(.body | split("\n")[]; test("^## adversarial review"; "i")) | not) then "no \"## Adversarial review\" section"
    elif (.title | test("\\[(skip ci|ci skip|no ci|skip actions|actions skip)\\]"; "i")) then "its title has a marker that skips CI"
    else "" end' <<<"$info")"
  [ -n "$PROBLEM" ] || PROBLEM="$(check_problem "$1")"
}

if [ "$FIXES_MAIN" -eq 1 ]; then
  echo "main is $(main_state); merging #$1 as the fix for it"
fi
require_green_main

BASE="$(git ls-remote origin refs/heads/main | cut -f1)"
[ -n "$BASE" ] || die "could not read main from origin"

# Open PRs of this repository, one "number<TAB>head" per line, with their heads
# fetched. FETCH_HEAD is left alone: other sessions share it.
OPEN_PRS="$(gh pr list --state open --limit 1000 --json number,headRefOid,isCrossRepository \
  --jq '.[]|select(.isCrossRepository|not)|"\(.number)\t\(.headRefOid)"')"
REFS=(refs/heads/main)
while IFS=$'\t' read -r number _; do
  [ -z "$number" ] || REFS+=("refs/pull/$number/head")
done <<<"$OPEN_PRS"
git fetch -q --no-write-fetch-head origin "${REFS[@]}"

TIP="$BASE"
IN=()
HEADS=()

in_batch() {
  local member
  for member in ${IN[@]+"${IN[@]}"}; do [ "$member" != "$1" ] || return 0; done
  return 1
}

# Prints the open PR outside the batch whose commits PR $1 (head $2) carries.
# Two PRs that share unmerged commits are stacked. The parent is the one whose
# head the other contains; if both moved on since, the one opened first.
parent_outside_batch() {
  local number head shared
  while IFS=$'\t' read -r number head; do
    if [ -z "$number" ] || [ "$number" = "$1" ] || in_batch "$number"; then continue; fi
    shared="$(git merge-base "$2" "$head" 2>/dev/null)" || continue
    if git merge-base --is-ancestor "$shared" "$TIP"; then continue; fi
    if [ "$shared" = "$head" ] || { [ "$shared" != "$2" ] && [ "$number" -lt "$1" ]; }; then
      echo "$number"; return 0
    fi
  done <<<"$OPEN_PRS"
}

merged_tree() {
  git --attr-source="$EMPTY_TREE" -c merge.renormalize=false \
    merge-tree --write-tree --no-messages --name-only "$1" "$2"
}

# Puts PR $1 on top of TIP, or sets PROBLEM.
add_to_batch() {
  local parent out status=0
  if ! git cat-file -e "$PR_HEAD^{commit}" 2>/dev/null; then
    PROBLEM="its head moved while it was read"; return 0
  fi
  if git merge-base --is-ancestor "$PR_HEAD" "$TIP"; then
    PROBLEM="main or the batch already holds its commits"; return 0
  fi
  parent="$(parent_outside_batch "$1" "$PR_HEAD")"
  if [ -n "$parent" ]; then
    PROBLEM="it is stacked on open #$parent, which is not in the batch before it"; return 0
  fi
  out="$(merged_tree "$TIP" "$PR_HEAD")" || status=$?
  if [ "$status" -eq 1 ]; then
    PROBLEM="it conflicts with PRs before it in the batch"
    merged_tree "$BASE" "$PR_HEAD" >/dev/null || PROBLEM="it conflicts with main"
    PROBLEM="$PROBLEM: $(sed 1d <<<"$out" | paste -sd, -)"
    return 0
  fi
  [ "$status" -eq 0 ] || die "git could not merge #$1"
  TIP="$(git commit-tree "$out" -p "$TIP" -p "$PR_HEAD" \
    -m "Merge pull request #$1 from ${REPO%%/*}/$PR_BRANCH" -m "$PR_TITLE")"
}

for pr in "$@"; do
  if in_batch "$pr"; then continue; fi
  read_pr "$pr"
  [ -n "$PROBLEM" ] || add_to_batch "$pr"
  if [ -n "$PROBLEM" ]; then
    printf '#%s left out: %s\n' "$pr" "$PROBLEM"
    continue
  fi
  IN+=("$pr")
  HEADS+=("$PR_HEAD")
  printf '#%s in: %s\n' "$pr" "$PR_TITLE"
done
[ ${#IN[@]} -gt 0 ] || die "nothing to merge"
if [ "$DRY" -eq 1 ]; then
  echo "dry run: ${#IN[@]} PR(s) would merge together"
  exit 0
fi

# Holding the lock, any branch with this script's own name shape belongs to a
# run that was killed. Deleting the branch closes its PR.
STALE="$(git ls-remote --heads origin 'refs/heads/batch/*' | cut -f2 \
  | grep -E '^refs/heads/batch/[0-9]{8}-[0-9]{6}$' || true)"
while IFS= read -r ref; do
  [ -n "$ref" ] || continue
  echo "removing ${ref#refs/heads/}, left by a run that was killed"
  git push -q origin --delete "$ref" || true
done <<<"$STALE"

BRANCH="batch/$(date -u +%Y%m%d-%H%M%S)"
BATCH_PR=""
MERGED=0
WHY_STOPPED="the run was stopped"

batch_state() { gh pr view "$BATCH_PR" --json state --jq .state 2>/dev/null || true; }

cleanup() {
  [ "$MERGED" -eq 0 ] || return 0
  if [ -n "$BATCH_PR" ]; then
    if [ "$(batch_state)" = MERGED ]; then
      echo "batch #$BATCH_PR did merge; the run stopped after it"
      return 0
    fi
    gh pr close "$BATCH_PR" --comment "Batch not merged: $WHY_STOPPED. Its pull requests are unchanged." >/dev/null || true
  fi
  git push -q origin --delete "refs/heads/$BRANCH" 2>/dev/null || true
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

git push -q origin "$TIP:refs/heads/$BRANCH"

batch_body() {
  cat <<EOF
## Summary

Merges ${#IN[@]} reviewed pull request(s) together, so the required checks run once on the combined code. Every change belongs to one of them.

$(printf -- '- #%s\n' "${IN[@]}")

## Test plan

- [x] Each pull request merged onto main in this order: no conflict
- [x] Required checks passed on each pull request's own head; its local tests are recorded there

Tested commit: $TIP

## Adversarial review

Done on each pull request and recorded there. The combination was not reviewed again.

🤖 Generated with [Claude Code](https://claude.com/claude-code)
EOF
}
TITLE="Batch: $(printf '#%s ' "${IN[@]}")"
BATCH_PR="$(batch_body | gh pr create --base main --head "$BRANCH" --title "${TITLE% }" --body-file - | grep -oE '[0-9]+$')"
echo "batch PR #$BATCH_PR, waiting for its checks"

PROBLEM="no answer yet"
for _ in $(seq 1 "$POLLS"); do
  sleep "$POLL_SECONDS"
  PROBLEM="$(check_problem "$BATCH_PR")"
  case "$PROBLEM" in
    "") break ;;
    failed:*) die "batch #$BATCH_PR $PROBLEM" ;;
  esac
done
[ -z "$PROBLEM" ] || die "gave up on batch #$BATCH_PR, $PROBLEM"

# What was checked is what gets merged: every PR still may merge at the same
# head, and main has neither moved nor turned red.
for i in "${!IN[@]}"; do
  read_pr "${IN[$i]}"
  [ -z "$PROBLEM" ] || die "#${IN[$i]} changed during the checks: $PROBLEM"
  [ "$PR_HEAD" = "${HEADS[$i]}" ] || die "#${IN[$i]} got new commits during the checks"
done
require_green_main
[ "$(git ls-remote origin refs/heads/main | cut -f1)" = "$BASE" ] \
  || die "main moved during the checks, run it again"

# GitHub can take a few seconds to count the last check.
for _ in 1 2 3 4 5 6; do
  gh pr merge "$BATCH_PR" --merge --match-head-commit "$TIP" >/dev/null 2>&1 || true
  sleep 5
  if [ "$(batch_state)" = MERGED ]; then MERGED=1; break; fi
done
[ "$MERGED" -eq 1 ] || die "GitHub did not merge batch #$BATCH_PR"

# From here on main has the batch, so nothing below may fail the run.
set +e
trap - HUP INT TERM
MERGE_SHA="$(gh pr view "$BATCH_PR" --json mergeCommit --jq .mergeCommit.oid)"
echo "MERGED batch #$BATCH_PR as $MERGE_SHA"

for pr in "${IN[@]}"; do
  state=""
  for _ in 1 2 3 4 5 6; do
    state="$(gh pr view "$pr" --json state --jq .state)"
    [ "$state" != MERGED ] || break
    sleep 5
  done
  if [ "$state" = MERGED ]; then
    echo "#$pr merged"
  else
    echo "#$pr is in main, but GitHub still shows it as ${state:-unknown}: check it"
  fi
done

update_main_checkout() {
  local checkout
  checkout="$(git worktree list --porcelain | sed -n '1s/^worktree //p')"
  if [ "$(git -C "$checkout" branch --show-current)" != main ]; then
    echo "main checkout not updated: it is not on main"; return
  fi
  if [ -n "$(git -C "$checkout" status --porcelain --untracked-files=no)" ]; then
    echo "main checkout not updated: it has unsaved edits"; return
  fi
  # Git refuses to overwrite an untracked file, but by default replaces an
  # ignored one without a word.
  if git -C "$checkout" fetch -q --no-write-fetch-head origin refs/heads/main:refs/remotes/origin/main \
    && git -C "$checkout" merge -q --ff-only --no-overwrite-ignore refs/remotes/origin/main; then
    echo "main checkout is at $(git -C "$checkout" rev-parse --short HEAD)"
  else
    echo "main checkout not updated: git's reason is above"
  fi
}
update_main_checkout 2>&1

echo "next: watch main's CI for $MERGE_SHA; if it goes red, clear it before anyone merges"
exit 0
