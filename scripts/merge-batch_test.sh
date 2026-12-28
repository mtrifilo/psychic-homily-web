#!/usr/bin/env bash
# scripts/merge-batch_test.sh
#
# Self-test for scripts/merge-batch.sh. Each case gets a throwaway clone with a
# bare "origin" in a temp dir, a copy of the script inside that clone, a stub
# `gh` whose pull requests are JSON files, and a stub `sleep` that returns at
# once. Pushes land in the bare "origin", never on a network. A case can change
# the world at the first poll, which is how a PR "moves during the checks", and
# just before or after GitHub merges.
#
# Run by hand after changing the script; no CI job runs it:
#   bash scripts/merge-batch_test.sh
#
# macOS only (the script locks with lockf). Needs jq; no network, no gh login.
# It touches nothing outside its own mktemp -d.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
UNDER_TEST="$SCRIPT_DIR/merge-batch.sh"
command -v lockf >/dev/null || { echo "needs lockf (macOS)"; exit 1; }

FIXTURE="$(mktemp -d)" || exit 1
[ -d "$FIXTURE" ] || exit 1
trap 'rm -rf "$FIXTURE"' EXIT

export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null

FAILURES=0
CASE=""
N=0

STUB_BIN="$FIXTURE/bin"
mkdir -p "$STUB_BIN"

# The first sleep runs the case's event, if it set one.
cat >"$STUB_BIN/sleep" <<'STUB'
#!/usr/bin/env bash
if [ -e "$GH_STATE/event" ]; then
  mv "$GH_STATE/event" "$GH_STATE/event.ran"
  bash "$GH_STATE/event.ran"
fi
exit 0
STUB

cat >"$STUB_BIN/gh" <<'STUB'
#!/usr/bin/env bash
set -uo pipefail
S="$GH_STATE"
printf '%s\n' "$*" >>"$S/calls"
[ ! -e "$S/down" ] || exit 1
filter=. ; args=("$@")
for i in "${!args[@]}"; do
  [ "${args[$i]}" != --jq ] || filter="${args[$((i + 1))]}"
done
value() { # value <flag>
  local i
  for i in "${!args[@]}"; do [ "${args[$i]}" != "$1" ] || printf '%s' "${args[$((i + 1))]}"; done
}
set_pr() { jq "$2" "$S/pr-$1.json" >"$S/new.json" && mv "$S/new.json" "$S/pr-$1.json"; }
case "$1 $2" in
  "repo view") echo '{"nameWithOwner":"example/fixture"}' | jq -r "$filter" ;;
  "api "*) jq -r "$filter" "$S/protection.json" ;;
  "run list")
    case "$*" in *"--event push"*) ;; *) echo "stub gh: run list without --event push" >&2; exit 9 ;; esac
    jq -r "$filter" "$S/runs.json" ;;
  "run view") jq --argjson id "$3" '.[]|select(.databaseId==$id)|{jobs:[{steps:(.steps // [])}]}' "$S/runs.json" | jq -r "$filter" ;;
  "pr list") jq -s '[.[]|select(.state=="OPEN")]' "$S"/pr-*.json | jq -r "$filter" ;;
  "pr view") [ -e "$S/pr-$3.json" ] || exit 1; jq -r "$filter" "$S/pr-$3.json" ;;
  "pr checks")
    jq -r "$filter" "$S/checks-$3.json"
    if jq -e 'any(.[]; .bucket!="pass")' "$S/checks-$3.json" >/dev/null; then exit 8; fi ;;
  "pr create")
    cat >"$S/batch-body"
    head="$(git -C "$REMOTE" rev-parse "refs/heads/$(value --head)")" || exit 1
    jq -n --arg h "$head" --arg b "$(value --head)" --arg t "$(value --title)" \
      '{number:900,state:"OPEN",isDraft:false,isCrossRepository:false,baseRefName:"main",headRefName:$b,headRefOid:$h,title:$t,body:"",mergeCommit:null}' >"$S/pr-900.json"
    cp "$S/batch-checks.json" "$S/checks-900.json"
    echo "https://github.com/example/fixture/pull/900" ;;
  "pr close") set_pr "$3" '.state="CLOSED"' ;;
  "pr merge")
    [ ! -e "$S/before-merge" ] || bash "$S/before-merge"
    if [ -e "$S/refuse-merge" ]; then echo "not mergeable" >&2; exit 1; fi
    head="$(jq -r .headRefOid "$S/pr-$3.json")"
    [ "$(value --match-head-commit)" = "$head" ] || exit 1
    main="$(git -C "$REMOTE" rev-parse refs/heads/main)"
    sha="$(git -C "$REMOTE" commit-tree "$head^{tree}" -p "$main" -p "$head" -m "Merge pull request #$3 from batch")"
    git -C "$REMOTE" update-ref refs/heads/main "$sha"
    git -C "$REMOTE" update-ref -d "refs/heads/$(jq -r .headRefName "$S/pr-$3.json")"
    for f in "$S"/pr-*.json; do
      n="$(jq -r .number "$f")"
      if git -C "$REMOTE" merge-base --is-ancestor "$(jq -r .headRefOid "$f")" "$sha" 2>/dev/null; then
        set_pr "$n" ".state=\"MERGED\"|.mergeCommit={oid:\"$sha\"}"
      fi
    done
    [ ! -e "$S/after-merge" ] || bash "$S/after-merge" ;;
  *) echo "stub gh: unexpected call: $*" >&2; exit 9 ;;
esac
STUB
chmod +x "$STUB_BIN/gh" "$STUB_BIN/sleep"
export PATH="$STUB_BIN:$PATH"

g() { git -C "$WORK" "$@" >/dev/null 2>&1; }

begin() {
  # begin <case name>: a fresh world with main green and no PRs
  CASE="$1"
  N=$((N + 1))
  ROOT="$FIXTURE/$N"
  export REMOTE="$ROOT/origin.git" GH_STATE="$ROOT/gh" HOME="$ROOT/home"
  WORK="$ROOT/work"
  mkdir -p "$GH_STATE" "$HOME"
  git init -q --bare -b main "$REMOTE"
  git init -q -b main "$WORK"
  mkdir "$WORK/scripts"
  cp "$UNDER_TEST" "$WORK/scripts/merge-batch.sh"
  printf 'one\ntwo\nthree\n' >"$WORK/shared.txt"
  g add -A
  g commit -m base
  g remote add origin "$REMOTE"
  g push origin main
  START="$(git -C "$WORK" rev-parse main)"
  echo '{"required_status_checks":{"contexts":["Lint","Build"]}}' >"$GH_STATE/protection.json"
  main_runs completed/success
  green >"$GH_STATE/batch-checks.json"
}

green() { echo '[{"name":"Lint","bucket":"pass"},{"name":"Build","bucket":"pass"},{"name":"Long suite","bucket":"skipping"}]'; }

main_runs() {
  # main_runs <status>/<conclusion>[/started|/again] ...: main's CI runs, newest first
  local run id=100 status conclusion started
  for run in "$@"; do
    IFS=/ read -r status conclusion started <<<"$run"
    jq -n --argjson id "$id" --arg s "$status" --arg c "$conclusion" --arg started "$started" \
      '{databaseId:$id,status:$s,conclusion:$c,attempt:(if $started=="again" then 2 else 1 end),steps:(if $started=="" then [] else [1] end)}'
    id=$((id - 1))
  done | jq -s . >"$GH_STATE/runs.json"
}

record_pr() {
  # record_pr <number> <branch>: publish the branch and its PR
  local head
  head="$(git -C "$WORK" rev-parse "$2")"
  g push -f origin "$2:refs/heads/$2" "$2:refs/pull/$1/head"
  jq -n --argjson n "$1" --arg h "$head" --arg b "$2" \
    '{number:$n,state:"OPEN",isDraft:false,isCrossRepository:false,baseRefName:"main",headRefName:$b,headRefOid:$h,title:"PSY-\($n): change",body:"## Summary\r\n## Adversarial review\r\nCLEAN",mergeCommit:null}' >"$GH_STATE/pr-$1.json"
  green >"$GH_STATE/checks-$1.json"
}

make_pr() {
  # make_pr <number> [<file> [<content> [<start>]]]: a one-commit PR
  local file="${2:-f$1.txt}"
  g checkout -q -B "b$1" "${4:-$START}"
  printf '%s\n' "${3:-$1}" >"$WORK/$file"
  g add -- "$file"
  g commit -m "change $1"
  g checkout -q main
  record_pr "$1" "b$1"
}

edit_pr() {
  jq "$2" "$GH_STATE/pr-$1.json" >"$GH_STATE/edit.json" && mv "$GH_STATE/edit.json" "$GH_STATE/pr-$1.json"
}

run() {
  OUTPUT="$(cd "$ROOT" && bash "$WORK/scripts/merge-batch.sh" "$@" 2>&1)"
  STATUS=$?
}

fail() {
  FAILURES=$((FAILURES + 1))
  echo "FAIL [$CASE]: $*"
  printf '%s\n' "$OUTPUT" | sed 's/^/    /'
}

expect_status() { [ "$STATUS" -eq "$1" ] || fail "expected exit $1, got $STATUS"; }
expect_output() { case "$OUTPUT" in *"$1"*) ;; *) fail "expected output to mention '$1'" ;; esac; }
expect_no_output() { case "$OUTPUT" in *"$1"*) fail "output should not mention '$1'" ;; esac; }
remote_main() { git -C "$REMOTE" rev-parse refs/heads/main; }
expect_nothing_merged() {
  [ "$(remote_main)" = "$START" ] || fail "main moved"
  [ -z "$(git -C "$REMOTE" for-each-ref refs/heads/batch)" ] || fail "a batch branch was left on origin"
  if [ -e "$GH_STATE/pr-900.json" ] && [ "$(jq -r .state "$GH_STATE/pr-900.json")" != CLOSED ]; then
    fail "the batch PR was left open"
  fi
}
expect_in_main() { git -C "$REMOTE" merge-base --is-ancestor "$(jq -r .headRefOid "$GH_STATE/pr-$1.json")" refs/heads/main || fail "#$1 is not in main"; }
expect_not_in_main() { ! git -C "$REMOTE" merge-base --is-ancestor "$(jq -r .headRefOid "$GH_STATE/pr-$1.json")" refs/heads/main || fail "#$1 is in main"; }

begin "two PRs merge together, each with its own merge commit"
make_pr 11
make_pr 12
run 11 12
expect_status 0
expect_output "#11 merged"
expect_output "#12 merged"
expect_in_main 11
expect_in_main 12
[ "$(git -C "$REMOTE" log --merges --format=%s main | grep -c '^Merge pull request #1[12] from example/b1[12]$')" -eq 2 ] || fail "each PR should keep its own merge commit"
grep -q "^Tested commit: $(jq -r .headRefOid "$GH_STATE/pr-900.json")$" "$GH_STATE/batch-body" || fail "the batch PR does not record the commit it was checked at"
[ "$(git -C "$WORK" rev-parse main)" = "$(remote_main)" ] || fail "the main checkout was not brought up to date"

begin "a dry run changes nothing"
make_pr 11
run --dry-run 11
expect_status 0
expect_output "dry run: 1 PR(s)"
expect_nothing_merged
[ ! -e "$GH_STATE/pr-900.json" ] || fail "a dry run opened a PR"

begin "PRs that may not merge are left out, each with its reason"
for n in 11 12 13 14 15 16 17 18 19 20; do make_pr "$n"; done
edit_pr 11 '.isDraft=true'
edit_pr 12 '.isCrossRepository=true'
edit_pr 13 '.baseRefName="b11"'
edit_pr 14 '.body="see ## Adversarial review"'
edit_pr 15 '.title="tidy [skip ci]"'
echo '[{"name":"Lint","bucket":"pass"},{"name":"Build","bucket":"pending"}]' >"$GH_STATE/checks-16.json"
echo '[{"name":"Lint","bucket":"pass"},{"name":"Build","bucket":"pass"},{"name":"Extra","bucket":"fail"}]' >"$GH_STATE/checks-17.json"
echo '[{"name":"Lint","bucket":"pass"},{"name":"Build","bucket":"pass"},{"name":"Extra","bucket":"cancel"}]' >"$GH_STATE/checks-20.json"
echo '[{"name":"Lint","bucket":"pass"},{"name":"Build","bucket":"pass"},{"name":"Preview","bucket":"pending"}]' >"$GH_STATE/checks-19.json"
run 11 12 13 14 15 16 17 18 19 20 99
expect_status 0
expect_output "#11 left out: it is a draft"
expect_output "#12 left out: it comes from a fork"
expect_output "#13 left out: its base is b11, not main"
expect_output '#14 left out: no "## Adversarial review" section'
expect_output "#15 left out: its title has a marker that skips CI"
expect_output "#16 left out: waiting for: Build;"
expect_output "#19 left out: waiting for: Preview;"
expect_output "#17 left out: failed: Extra"
expect_output "#20 left out: failed: Extra"
expect_output "#99 left out: GitHub did not return it"
expect_in_main 18
expect_not_in_main 11
expect_not_in_main 17

begin "a stacked PR goes in after its parent"
make_pr 11
make_pr 12 f12.txt x b11
run 11 12
expect_status 0
expect_in_main 11
expect_in_main 12

begin "a stacked PR does not carry in a parent that was left out"
make_pr 11
make_pr 12 f12.txt x b11
make_pr 13
edit_pr 11 '.isDraft=true'
run 11 12 13
expect_status 0
expect_output "#12 left out: it is stacked on open #11"
expect_not_in_main 11
expect_not_in_main 12
expect_in_main 13

begin "a stacked PR whose parent moved on is still recognised, and the parent is not held by it"
make_pr 11
make_pr 12 f12.txt x b11
g checkout -q b11
printf 'more\n' >"$WORK/f11.txt"
g commit -am "review fix"
g checkout -q main
record_pr 11 b11
run --dry-run 12
expect_output "#12 left out: it is stacked on open #11"
run --dry-run 11 12
expect_output "#11 in at"
expect_no_output "#12 left out: it is stacked"

for draft in 11 12; do
  begin "a child is recognised after both it and its parent merged main (parent #$draft)"
  child=$((23 - draft))
  make_pr "$draft"
  make_pr "$child" "f$child.txt" x "b$draft"
  make_pr 13
  for step in "b$draft" main "b$child"; do
    g checkout -q "$step"
    if [ "$step" = "b$draft" ]; then echo more >"$WORK/more.txt"; g add more.txt; g commit -m "review fix"; fi
    if [ "$step" = main ]; then g merge -q --no-ff -m "main moves" b13; g push origin main; fi
  done
  g checkout -q "b$draft"; g merge -q --no-ff -m "Merge main" main
  g checkout -q "b$child"; g merge -q --no-ff -m "Merge main" main
  g checkout -q main
  record_pr "$draft" "b$draft"
  record_pr "$child" "b$child"
  run --dry-run "$child"
  if [ "$draft" -eq 11 ]; then
    expect_output "#12 left out: it is stacked on open #11"
  else
    expect_output "note: #11 and the later #12 share commits"
  fi
done

begin "a PR from a fork is pointed out but cannot hold up a batch"
make_pr 11
make_pr 12 f12.txt x b11
edit_pr 11 '.isCrossRepository=true'
run --dry-run 12
expect_status 0
expect_output "note: #12 shares commits with #11, which comes from a fork"
edit_pr 11 '.headRefOid="0123456789012345678901234567890123456789"'
run 12
expect_status 0
expect_in_main 12

begin "an open PR whose head cannot be read stops the run"
make_pr 11
make_pr 12 f12.txt x b11
edit_pr 11 '.headRefOid="0123456789012345678901234567890123456789"'
run 12
expect_status 1
expect_output "#11 got new commits while it was read"
expect_nothing_merged

begin "a PR that moved on since its review is left out"
make_pr 11
make_pr 12
run 11@0123456 "12@$(git -C "$WORK" rev-parse --short=9 b12)"
expect_status 0
expect_output "not the reviewed 0123456"
expect_not_in_main 11
expect_in_main 12

begin "a conflict leaves out the later PR and names the file"
make_pr 11 shared.txt a
make_pr 12 shared.txt b
make_pr 13
run 11 12 13
expect_status 0
expect_output "#12 left out: it conflicts with PRs before it in the batch: shared.txt"
expect_in_main 11
expect_not_in_main 12
expect_in_main 13

begin "a red main stops everything but the PR named as its fix"
make_pr 11
main_runs in_progress/ completed/cancelled completed/failure completed/success
run 11
expect_status 1
expect_output "main is red: CI run 98 ended as failure"
expect_nothing_merged
run --fixes-main 11 12
expect_status 1
expect_output "takes exactly one PR"
run --fixes-main 11
expect_status 0
expect_output "main is red: CI run 98 ended as failure; merging #11 as the fix"
expect_in_main 11

begin "a run on main that a newer push replaced does not hide a green one"
make_pr 11
main_runs in_progress/ completed/cancelled completed/success
run 11
expect_status 0

begin "a red run on main that is being run again is not skipped"
make_pr 11
main_runs in_progress//again completed/success
run 11
expect_status 1
expect_output "main is untested: CI run 100 is being run again"

begin "a run on main cancelled after it started is red"
make_pr 11
main_runs in_progress/ completed/cancelled/started completed/success
run 11
expect_status 1
expect_output "main is red: CI run 99 was cancelled after it had started"

begin "a cancelled run with none after it leaves main untested"
make_pr 11
main_runs completed/cancelled completed/success
run 11
expect_status 1
expect_output "main is untested"

begin "no finished run on main is no verdict, so nothing merges"
make_pr 11
main_runs in_progress/
run 11
expect_status 1
expect_output "main is untested: no CI run with a verdict"

begin "an unreadable run list is no green main"
make_pr 11
mv "$GH_STATE/runs.json" "$GH_STATE/runs.gone"
run 11
expect_status 1
expect_output "main is unknown"
expect_nothing_merged

begin "a repository without required checks merges nothing"
make_pr 11
echo '{"required_status_checks":{"contexts":[]}}' >"$GH_STATE/protection.json"
run 11
expect_status 1
expect_output "no required checks"
expect_nothing_merged

begin "main turning red during the checks stops the batch"
make_pr 11
main_runs completed/failure completed/success
mv "$GH_STATE/runs.json" "$GH_STATE/runs-later.json"
main_runs completed/success
echo "mv \"$GH_STATE/runs-later.json\" \"$GH_STATE/runs.json\"" >"$GH_STATE/event"
run 11
expect_status 1
expect_output "main is red"
expect_nothing_merged

begin "a failed check on the combined code closes the batch"
make_pr 11
echo '[{"name":"Lint","bucket":"fail"},{"name":"Build","bucket":"pending"}]' >"$GH_STATE/batch-checks.json"
run 11
expect_status 1
expect_output "batch #900 failed: Lint"
expect_nothing_merged
grep -q "pr close 900 --comment Batch not merged: batch #900 failed: Lint" "$GH_STATE/calls" || fail "the close comment does not say why"

begin "checks that never finish end the run"
make_pr 11
echo '[]' >"$GH_STATE/batch-checks.json"
run 11
expect_status 1
expect_output "gave up on batch #900"
expect_nothing_merged

begin "a PR that gets a commit during the checks stops the batch"
make_pr 11
cat >"$GH_STATE/event" <<EOF
jq '.headRefOid="$START"' "$GH_STATE/pr-11.json" >"$GH_STATE/e.json" && mv "$GH_STATE/e.json" "$GH_STATE/pr-11.json"
EOF
run 11
expect_status 1
expect_output "#11 got new commits during the checks"
expect_nothing_merged

begin "a PR closed during the checks stops the batch"
make_pr 11
cat >"$GH_STATE/event" <<EOF
jq '.state="CLOSED"' "$GH_STATE/pr-11.json" >"$GH_STATE/e.json" && mv "$GH_STATE/e.json" "$GH_STATE/pr-11.json"
EOF
run 11
expect_status 1
expect_output "#11 changed during the checks: it is closed"
expect_nothing_merged

begin "main moving during the checks stops the batch"
make_pr 11
make_pr 12
cat >"$GH_STATE/event" <<EOF
git -C "$REMOTE" update-ref refs/heads/main refs/heads/b12
EOF
run 11
expect_status 1
expect_output "main moved during the checks"
expect_not_in_main 11
[ "$(jq -r .state "$GH_STATE/pr-900.json")" = CLOSED ] || fail "the batch PR was left open"

begin "GitHub refusing the merge closes the batch"
make_pr 11
: >"$GH_STATE/refuse-merge"
run 11
expect_status 1
expect_output "GitHub did not merge batch #900: not mergeable"
expect_nothing_merged

begin "main moving between two tries to merge stops the batch"
make_pr 11
make_pr 12
: >"$GH_STATE/refuse-merge"
cat >"$GH_STATE/before-merge" <<EOF
git -C "$REMOTE" update-ref refs/heads/main refs/heads/b12
EOF
run 11
expect_status 1
expect_output "main moved during the checks"
expect_not_in_main 11
[ "$(grep -c '^pr merge' "$GH_STATE/calls")" -eq 1 ] || fail "it tried to merge onto a main that had moved"

begin "main moving in the moment of the merge is reported"
make_pr 11
make_pr 12
cat >"$GH_STATE/before-merge" <<EOF
git -C "$REMOTE" update-ref refs/heads/main refs/heads/b12
EOF
run 11
expect_status 0
expect_output "WARNING: main moved in the moment of the merge"

begin "GitHub failing after the merge does not make it look failed"
make_pr 11
echo ": >\"$GH_STATE/down\"" >"$GH_STATE/after-merge"
run 11
expect_status 0
expect_output "MERGED batch #900 as $(remote_main)"
expect_no_output WARNING
expect_output "#11 is in main, but GitHub still shows it as unknown"
[ "$(git -C "$WORK" rev-parse main)" = "$(remote_main)" ] || fail "the main checkout was not brought up to date"

begin "a stop signal after the merge does not cut the run short"
make_pr 11
# The outermost process running the script, found from here: a subshell of it
# would not do, and pkill skips its own ancestors.
cat >"$GH_STATE/after-merge" <<EOF
pid=\$\$ target=""
while [ "\$pid" -gt 1 ]; do
  case "\$(ps -o command= -p "\$pid")" in "bash $WORK/scripts/merge-batch.sh"*) target=\$pid ;; esac
  pid="\$(ps -o ppid= -p "\$pid" | tr -d ' ')"
done
kill -TERM "\$target" && : >"$GH_STATE/signalled"
EOF
run 11
[ -e "$GH_STATE/signalled" ] || fail "the signal was never sent"
expect_status 0
expect_output "#11 merged"
[ "$(git -C "$WORK" rev-parse main)" = "$(remote_main)" ] || fail "the main checkout was not brought up to date"

begin "a reader that goes away does not cut the run short after the merge"
make_pr 11
OUTPUT="$(cd "$ROOT" && set +o pipefail && bash "$WORK/scripts/merge-batch.sh" 11 2>/dev/null | head -2; echo "exit ${PIPESTATUS[0]}")"
expect_output "exit 0"
expect_in_main 11
[ "$(grep -c '^pr view 11 --json state --jq' "$GH_STATE/calls")" -eq 1 ] || fail "unsent text spoiled what was read after it"
[ "$(git -C "$WORK" rev-parse main)" = "$(remote_main)" ] || fail "the main checkout was not brought up to date"

begin "origin going away during the merge is neither a success nor a failure"
make_pr 11
echo "mv \"$REMOTE\" \"$REMOTE.gone\"" >"$GH_STATE/after-merge"
run 11
expect_status 2
expect_output "batch #900 may or may not have merged"
if grep -q '^pr close' "$GH_STATE/calls"; then fail "it closed a batch that may have merged"; fi

begin "a stopped run cleans up after itself"
make_pr 11
# shellcheck disable=SC2016  # expanded by the event, not here
echo 'kill -TERM "$(ps -o ppid= -p "$PPID" | tr -d " ")"' >"$GH_STATE/event"
run 11
expect_status 1
expect_nothing_merged

begin "the next run removes what a killed run left, and nothing else"
make_pr 11
g push origin "$START:refs/heads/batch/20260101-000000" "$START:refs/heads/batch/keep-me"
run 11
expect_status 0
expect_output "removing batch/20260101-000000"
[ "$(git -C "$REMOTE" for-each-ref --format='%(refname)' refs/heads/batch)" = refs/heads/batch/keep-me ] || fail "wrong batch branches removed"

begin "titles and branch names are never run"
make_pr 11
# shellcheck disable=SC2016  # the point is that nothing expands it
g branch 'x/$(touch${IFS}pwned)' b11
# shellcheck disable=SC2016
record_pr 11 'x/$(touch${IFS}pwned)'
# shellcheck disable=SC2016
edit_pr 11 '.title="`touch pwned` $(touch pwned) \u001b[31m; touch pwned"'
run 11
expect_status 0
[ -z "$(find "$ROOT" -name pwned)" ] || fail "text from a PR was run"
# shellcheck disable=SC2016
expect_output ': `touch pwned` $(touch pwned) [31m; touch pwned'

begin "a second batch waits for the lock"
make_pr 11
mkdir -p "$HOME/.claude"
mkfifo "$ROOT/release"
lockf -k "$HOME/.claude/psy-merge.lock" cat "$ROOT/release" >/dev/null &
HOLDER=$!
while lockf -k -s -t 0 "$HOME/.claude/psy-merge.lock" true; do /bin/sleep 0.1; done
(cd "$ROOT" && bash "$WORK/scripts/merge-batch.sh" 11 >"$ROOT/out" 2>&1) &
WAITER=$!
while ! grep -q "another batch is running" "$ROOT/out" 2>/dev/null; do /bin/sleep 0.1; done
[ "$(remote_main)" = "$START" ] || fail "merged without the lock"
: >"$ROOT/release"
wait "$HOLDER" "$WAITER"
STATUS=$?
OUTPUT="$(cat "$ROOT/out")"
expect_status 0
expect_in_main 11

begin "run from a linked worktree, it updates the main checkout"
make_pr 11
g worktree add -q --detach "$ROOT/linked" main
OUTPUT="$(cd "$ROOT" && bash "$ROOT/linked/scripts/merge-batch.sh" 11 2>&1)"
STATUS=$?
expect_status 0
[ "$(git -C "$WORK" rev-parse main)" = "$(remote_main)" ] || fail "the main checkout was not brought up to date"
[ "$(git -C "$ROOT/linked" rev-parse HEAD)" = "$START" ] || fail "the linked worktree moved"

begin "another session holding origin/main's ref does not matter, at the start or at the end"
make_pr 11
: >"$WORK/.git/refs/remotes/origin/main.lock"
run 11
expect_status 0
expect_output "#11 merged"
[ "$(git -C "$WORK" rev-parse main)" = "$(remote_main)" ] || fail "the main checkout was not brought up to date"
[ "$(git -C "$WORK" rev-parse origin/main)" = "$START" ] || fail "the lock was not in the way, so this case tests nothing"

begin "a fetch that fails is tried again"
make_pr 11
# Reading origin: the first call lists main, the second is the first fetch.
cat >"$ROOT/upload-pack" <<EOF
#!/usr/bin/env bash
echo x >>"$ROOT/reads"
[ "\$(wc -l <"$ROOT/reads")" -ne 2 ] || exit 1
exec git upload-pack "\$@"
EOF
chmod +x "$ROOT/upload-pack"
git -C "$WORK" config remote.origin.uploadpack "$ROOT/upload-pack"
run 11
expect_status 0
expect_output "#11 merged"
[ "$(wc -l <"$ROOT/reads")" -gt 2 ] || fail "no fetch failed, so this case tests nothing"

begin "a main checkout that cannot be updated does not make the merge look failed"
make_pr 11
: >"$WORK/.git/index.lock"
run 11
expect_status 0
expect_output "#11 merged"
expect_output "main checkout not updated"

begin "unsaved edits keep the main checkout where it is"
make_pr 11
echo edited >"$WORK/shared.txt"
run 11
expect_status 0
expect_output "main checkout not updated: it has unsaved edits"
[ "$(cat "$WORK/shared.txt")" = edited ] || fail "an unsaved edit was lost"

begin "another branch keeps the main checkout where it is"
make_pr 11
g checkout -q -b other
run 11
expect_status 0
expect_output "main checkout not updated: it is not on main"

for kind in untracked ignored; do
  begin "an $kind file where main adds one keeps the main checkout where it is"
  make_pr 11
  [ "$kind" = untracked ] || echo f11.txt >"$WORK/.git/info/exclude"
  echo mine >"$WORK/f11.txt"
  run 11
  expect_status 0
  expect_output "#11 merged"
  expect_output "main checkout not updated"
  [ "$(cat "$WORK/f11.txt")" = mine ] || fail "the $kind file was overwritten"
  [ "$(git -C "$WORK" rev-parse main)" = "$START" ] || fail "the main checkout moved"
done

begin "bad arguments are refused"
for bad in "" "abc" "11;ls" "11@" "11@xyz" "--fixes-main"; do
  # shellcheck disable=SC2086  # an empty case means no argument
  run $bad
  expect_status 1
  expect_output "usage:"
done
run 11 12 11@0123456
expect_status 1
expect_output "given twice: 11"

if [ "$FAILURES" -gt 0 ]; then
  echo "$FAILURES failure(s)"
  exit 1
fi
echo "All $N merge-batch cases passed."
