#!/usr/bin/env bash
# scripts/check_pr_test_record_test.sh
#
# Self-test for scripts/check_pr_test_record.sh. Builds throwaway git
# repositories in a temp dir, one per case, with a `main` branch and a
# `feature` branch standing in for the pull request, and asserts the gate's
# exit code and the actionable part of its message.
#
# Cases: the record names the head; it names an ancestor and only main was
# merged in since (other files, and the same file away from the hunk); it
# names an ancestor and the pull request's own lines changed since (an edit, a
# moved line, a re-indent, a mode change, a change moved to an identical block,
# a submodule pointer, a merge resolution on its lines, a merge carrying an
# edit, a merge of a branch not on main, a merge with main as first parent);
# main edits between its hunks; two merges of main in a row; it names a commit
# outside the pull
# request (another branch, a merged main commit, the commit before a rebase,
# an unknown hash, a hex-named tag); a bot author; and the description's form
# (missing, malformed, doubled line; missing or unchecked test plan; code
# fences of both kinds and lengths; inline code; HTML comments; CRLF); and empty or unresolvable inputs, which fail closed.
#
# Runs in CI (Migration Lint) and locally, on bash 3.2 and later:
#   bash scripts/check_pr_test_record_test.sh
#
# It touches nothing outside its own mktemp -d. The PR Test Record workflow runs
# the base branch's copy of the gate, so this is what tests a branch's own copy.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
UNDER_TEST="$SCRIPT_DIR/check_pr_test_record.sh"

FIXTURE_ROOT="$(mktemp -d)"
trap 'rm -rf "$FIXTURE_ROOT"' EXIT
FIXTURE="$FIXTURE_ROOT/repo"

FAILURES=0
CASE=""
BODY=""
AUTHOR=""
HEAD_SHA=""
BASE_REF=""

# Fixture git. Commit signing and a global core.hooksPath are neutralised so
# the self-test behaves the same on a CI runner and on a laptop that has
# either turned on globally.
g() {
  git -C "$FIXTURE" -c commit.gpgsign=false -c core.hooksPath=/dev/null "$@" >/dev/null 2>&1
}

rev() {
  git -C "$FIXTURE" rev-parse "$@"
}

# replace_line <file> <n> <text>
replace_line() {
  awk -v n="$2" -v t="$3" 'NR == n { print t; next } { print }' "$FIXTURE/$1" >"$FIXTURE/$1.tmp"
  mv "$FIXTURE/$1.tmp" "$FIXTURE/$1"
}

# insert_after <file> <n> <text>; n = 0 inserts at the top.
insert_after() {
  awk -v n="$2" -v t="$3" 'n == 0 && NR == 1 { print t } { print } NR == n && n > 0 { print t }' \
    "$FIXTURE/$1" >"$FIXTURE/$1.tmp"
  mv "$FIXTURE/$1.tmp" "$FIXTURE/$1"
}

# delete_line <file> <n>
delete_line() {
  awk -v n="$2" 'NR != n { print }' "$FIXTURE/$1" >"$FIXTURE/$1.tmp"
  mv "$FIXTURE/$1.tmp" "$FIXTURE/$1"
}

commit_all() {
  g add -A && g commit -m "$1"
}

# A description in the shape the agent rules ask for, naming <sha>.
body_for() {
  printf '## Summary\n- change line 10\n\n## Test plan\n- [x] `go test ./...`: 12 passed\n\nTested commit: %s\n' "$1"
}

# Reset to: main holding app.txt (30 lines), other.txt and run.sh, and
# feature (checked out) one commit ahead, changing app.txt line 10. TESTED is
# that commit.
fresh() {
  CASE="$1"
  rm -rf "$FIXTURE"
  mkdir -p "$FIXTURE"
  g init -b main
  g config user.email test@example.com
  g config user.name "PR Test Record Test"
  seq 1 30 | sed 's/^/line /' >"$FIXTURE/app.txt"
  printf 'other\n' >"$FIXTURE/other.txt"
  printf 'echo run\n' >"$FIXTURE/run.sh"
  commit_all baseline
  g checkout -b feature
  replace_line app.txt 10 "line 10 changed by the pull request"
  commit_all "pull request change"
  TESTED="$(rev HEAD)"
  AUTHOR="someone"
  BASE_REF="main"
}

# Land a commit on main, then return to feature.
on_main() {
  g checkout main
  "$@"
  g checkout feature
}

main_edits_other() {
  printf 'other changed on main\n' >"$FIXTURE/other.txt"
  commit_all "main: other.txt"
}

# expect <exit code> <needle>: run the gate on the fixture with BODY, AUTHOR,
# BASE_REF and HEAD_SHA (default: feature's tip), stderr folded into stdout.
expect() {
  local want_code="$1" needle="$2" out code head
  head="${HEAD_SHA:-$(rev feature)}"
  out="$(cd "$FIXTURE" && GITHUB_ACTIONS='' PR_BODY="$BODY" PR_AUTHOR="$AUTHOR" \
    PR_HEAD_SHA="$head" PR_BASE_REF="$BASE_REF" bash "$UNDER_TEST" 2>&1)"
  code=$?
  HEAD_SHA=""
  if [ "$code" -ne "$want_code" ]; then
    echo "FAIL [$CASE]: exit $code, wanted $want_code"
    printf '%s\n' "$out" | sed 's/^/    /'
    FAILURES=$((FAILURES + 1))
    return
  fi
  if ! printf '%s' "$out" | grep -qF -- "$needle"; then
    echo "FAIL [$CASE]: output missing expected text: $needle"
    printf '%s\n' "$out" | sed 's/^/    /'
    FAILURES=$((FAILURES + 1))
    return
  fi
  echo "ok   [$CASE]"
}

# --- the named commit against the head ----------------------------------------

fresh "record naming the head by a 7-character hash passes"
BODY="$(body_for "$(rev --short=7 HEAD)")"
expect 0 "is the head"

fresh "full hash in backticks, upper case, as a list item passes"
BODY="$(printf '## Test plan\n- [X] `bun run lint`: 0 errors\n- Tested commit: `%s`\n' \
  "$(rev HEAD | tr '[:lower:]' '[:upper:]')")"
expect 0 "is the head"

fresh "merge from main touching other files keeps the record"
on_main main_edits_other
g merge main -m "merge main into feature"
BODY="$(body_for "$TESTED")"
expect 0 "plus merges from main"

fresh "merge from main editing the same file away from the hunk keeps the record"
main_edits_app() {
  insert_after app.txt 0 "header added on main"
  insert_after app.txt 0 "second header added on main"
  replace_line app.txt 28 "line 26 changed on main"
  commit_all "main: app.txt top and bottom"
}
on_main main_edits_app
g merge main -m "merge main into feature"
BODY="$(body_for "$TESTED")"
expect 0 "plus merges from main"

fresh "a later commit to the pull request's lines fails"
replace_line app.txt 20 "line 20 changed later"
commit_all "more work"
BODY="$(body_for "$TESTED")"
expect 1 "is not a merge from main"

fresh "a later commit after a merge from main fails"
on_main main_edits_other
g merge main -m "merge main into feature"
replace_line app.txt 20 "line 20 changed later"
commit_all "more work after the merge"
BODY="$(body_for "$TESTED")"
expect 1 "re-run your local tests on the head"

fresh "moving a line keeps its text but fails"
insert_after app.txt 15 "moved line"
commit_all "add a line"
TESTED="$(rev HEAD)"
delete_line app.txt 16
insert_after app.txt 25 "moved line"
commit_all "move it"
BODY="$(body_for "$TESTED")"
expect 1 "is not a merge from main"

fresh "re-indenting a line fails"
replace_line app.txt 10 "    line 10 changed by the pull request"
commit_all "indent"
BODY="$(body_for "$TESTED")"
expect 1 "is not a merge from main"

fresh "a mode change fails"
g update-index --chmod=+x run.sh
g commit -m "make run.sh executable"
BODY="$(body_for "$TESTED")"
expect 1 "is not a merge from main"

fresh "moving the change into a block with the same context fails"
block() { printf 'step:\n  uses: checkout\n  with:\n    version: 1\n  run: install\n\n'; }
{ block; block; block; } >"$FIXTURE/ci.txt"
commit_all "three identical blocks"
replace_line ci.txt 10 "    version: 2"
commit_all "change the second block"
TESTED="$(rev HEAD)"
replace_line ci.txt 10 "    version: 1"
replace_line ci.txt 4 "    version: 2"
commit_all "move the change to the first block"
BODY="$(body_for "$TESTED")"
expect 1 "is not a merge from main"

fresh "a submodule pointer change fails even when .gitmodules ignores it"
printf '[submodule "lib"]\n\tpath = lib\n\turl = https://example.invalid/lib.git\n\tignore = all\n' >"$FIXTURE/.gitmodules"
g add .gitmodules
g update-index --add --cacheinfo "160000,1111111111111111111111111111111111111111,lib"
g commit -m "add a submodule"
TESTED="$(rev HEAD)"
g update-index --cacheinfo "160000,2222222222222222222222222222222222222222,lib"
g commit -m "move the submodule"
BODY="$(body_for "$TESTED")"
expect 1 "is not a merge from main"

fresh "a merge from main that edits between the pull request's hunks keeps the record"
replace_line app.txt 22 "line 22 changed by the pull request"
commit_all "second hunk"
TESTED="$(rev HEAD)"
main_deletes_middle() {
  for n in 18 17 16 15 14; do delete_line app.txt "$n"; done
  commit_all "main: drop lines 14 to 18"
}
on_main main_deletes_middle
g merge main -m "merge main into feature"
BODY="$(body_for "$TESTED")"
expect 0 "plus merges from main"

fresh "a merge from main that conflicts on the pull request's lines fails"
main_edits_line_10() {
  replace_line app.txt 10 "line 10 changed on main"
  commit_all "main: line 10"
}
on_main main_edits_line_10
g merge main -m "merge main into feature"
replace_line app.txt 10 "line 10 resolved by hand"
commit_all "resolve the conflict"
BODY="$(body_for "$TESTED")"
expect 1 "is not a clean merge of main"

fresh "two merges from main in a row keep the record"
on_main main_edits_other
g merge main -m "first merge of main"
main_edits_app_bottom() {
  replace_line app.txt 29 "line 29 changed on main"
  commit_all "main: app.txt bottom"
}
on_main main_edits_app_bottom
g merge main -m "second merge of main"
BODY="$(body_for "$TESTED")"
expect 0 "plus merges from main"

fresh "a merge from main that carries an extra edit fails"
on_main main_edits_other
g merge --no-commit main
replace_line app.txt 20 "line 20 slipped into the merge"
g add -A
g commit -m "merge main, with an edit"
BODY="$(body_for "$TESTED")"
expect 1 "is not a clean merge of main"

fresh "a merge of a branch that is not on main fails"
g checkout -b side main
printf 'side\n' >"$FIXTURE/side.txt"
commit_all "side work"
g checkout feature
g merge side -m "merge side into feature"
BODY="$(body_for "$TESTED")"
expect 1 "brings in commits that are not on main"

fresh "a merge with main as its first parent fails"
on_main main_edits_other
g checkout -b reversed main
g merge feature -m "merge feature into a copy of main"
REVERSED="$(rev HEAD)"
g checkout feature
g merge --ff-only reversed
BODY="$(body_for "$TESTED")"
HEAD_SHA="$REVERSED"
expect 1 "brings in commits that are not on main"

fresh "a commit on another branch fails"
g checkout -b elsewhere main
printf 'elsewhere\n' >"$FIXTURE/elsewhere.txt"
commit_all "unrelated work"
ELSEWHERE="$(rev HEAD)"
g checkout feature
BODY="$(body_for "$ELSEWHERE")"
expect 1 "is not in this pull request's history"

fresh "a main commit merged into the pull request fails"
on_main main_edits_other
MAIN_COMMIT="$(rev main)"
g merge main -m "merge main into feature"
BODY="$(body_for "$MAIN_COMMIT")"
expect 1 "is a commit of the base branch"

fresh "the commit before a rebase fails"
on_main main_edits_other
g rebase main
BODY="$(body_for "$TESTED")"
expect 1 "after a rebase or force-push re-run them on the new head"

fresh "a hash that is in no commit fails"
BODY="$(body_for "0000000000000000000000000000000000000000")"
expect 1 "does not resolve to one commit"

fresh "a hex-named tag cannot stand in for a commit"
g tag abcdef0 HEAD
BODY="$(body_for "abcdef0")"
expect 1 "does not resolve to one commit"

# --- exemption and fail-closed inputs -----------------------------------------

fresh "a bot author is exempt, even with an empty description"
AUTHOR="dependabot[bot]"
BODY=""
expect 0 "exempt"

fresh "a missing head SHA fails closed"
BODY="$(body_for "$TESTED")"
HEAD_SHA="not-a-sha"
expect 1 "PR_HEAD_SHA is not a full commit hash"

fresh "an unresolvable base ref fails closed"
BODY="$(body_for "$TESTED")"
BASE_REF="refs/remotes/origin/main"
expect 1 "Base ref refs/remotes/origin/main is not in this clone"

fresh "an empty base ref fails closed"
BODY="$(body_for "$TESTED")"
BASE_REF=""
expect 1 "PR_BASE_REF is empty"

fresh "a head that is not in the clone fails closed"
BODY="$(body_for "$TESTED")"
HEAD_SHA="1111111111111111111111111111111111111111"
expect 1 "Head commit 1111111111111111111111111111111111111111 is not in this clone"

# --- the description's form ----------------------------------------------------

fresh "an empty description fails on both parts"
BODY=""
expect 1 "has no 'Tested commit: <sha>' line"

fresh "an empty description names the missing test plan too"
BODY=""
expect 1 "has no '## Test plan' section"

fresh "a placeholder instead of a hash fails"
BODY="$(body_for "<sha>")"
expect 1 "does not name a commit"

fresh "an unbalanced backtick fails"
BODY="$(body_for "\`$(rev HEAD)")"
expect 1 "does not name a commit"

fresh "41 hex characters fail"
BODY="$(body_for "$(rev HEAD)a")"
expect 1 "does not name a commit"

fresh "two Tested commit lines fail"
BODY="$(printf '%s\nTested commit: %s\n' "$(body_for "$TESTED")" "$TESTED")"
expect 1 "has 2 'Tested commit:' lines"

fresh "a line that mentions the record mid-sentence is not a record"
BODY="$(printf 'Agents add a Tested commit: line.\n\n%s\n' "$(body_for "$TESTED")")"
expect 0 "is the head"

fresh "unchecked test plan items fail"
BODY="$(printf '## Test plan\n- [ ] `go test ./...`\n\nTested commit: %s\n' "$TESTED")"
expect 1 "has no checked '- [x]' item"

fresh "a checked item outside the test plan does not count"
BODY="$(printf '## Test plan\nran things\n\n## Notes\n- [x] something\n\nTested commit: %s\n' "$TESTED")"
expect 1 "has no checked '- [x]' item"

fresh "a level-3 heading inside the test plan keeps the section open"
BODY="$(printf '## Test plan\n### Backend\n- [x] `go test ./...`: 12 passed\n\nTested commit: %s\n' "$TESTED")"
expect 0 "is the head"

fresh "a shell comment in a fenced block does not end the test plan"
BODY="$(printf '## Test plan\n```bash\n# backend\ncd backend\n```\n- [x] `go test ./...`: 12 passed\n\nTested commit: %s\n' "$TESTED")"
expect 0 "is the head"

fresh "a fenced example of the record line is not a second record"
BODY="$(printf '```\nTested commit: <sha>\n```\n\n%s\n' "$(body_for "$TESTED")")"
expect 0 "is the head"

fresh "a checked item inside a fence does not count"
BODY="$(printf '## Test plan\n```\n- [x] fake\n```\n\nTested commit: %s\n' "$TESTED")"
expect 1 "has no checked '- [x]' item"

fresh "a longer fence keeps a shorter fence line inside it"
BODY="$(printf '````\n```\nTested commit: %s\n```\n````\n\n%s\n' "$TESTED" "$(body_for "$TESTED")")"
expect 0 "is the head"

fresh "a tilde fence is not closed by backticks"
BODY="$(printf '## Test plan\n~~~\n```\n- [x] fake\n~~~\n\nTested commit: %s\n' "$TESTED")"
expect 1 "has no checked '- [x]' item"

fresh "inline code at the start of a line does not open a fence"
BODY="$(printf '## Test plan\n```go test ./...``` was the command\n- [x] `go test ./...`: 12 passed\n\nTested commit: %s\n' "$TESTED")"
expect 0 "is the head"

fresh "an HTML comment hides a record and checked items"
BODY="$(printf '## Test plan\n<!--\n- [x] template example\nTested commit: %s\n-->\n- [ ] not run\n' "$TESTED")"
expect 1 "has no checked '- [x]' item"

fresh "a fence line inside an HTML comment does not open a fence"
BODY="$(printf '## Test plan\n<!--\n```\n-->\n```\n-->\n- [x] fake: ok\nTested commit: %s\n```\n' "$TESTED")"
expect 1 "has no checked '- [x]' item"

fresh "CRLF line endings from the web editor pass"
BODY="$(body_for "$TESTED" | awk '{ printf "%s\r\n", $0 }')"
case "$BODY" in
  *$'\r'*) expect 0 "is the head" ;;
  *)
    echo "FAIL [$CASE]: the fixture body has no CR, so this case tests nothing"
    FAILURES=$((FAILURES + 1))
    ;;
esac

if [ "$FAILURES" -ne 0 ]; then
  echo ""
  echo "$FAILURES PR test record gate self-test(s) failed."
  exit 1
fi

echo ""
echo "OK: PR test record gate self-tests passed."
