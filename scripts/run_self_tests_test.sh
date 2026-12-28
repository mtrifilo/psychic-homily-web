#!/usr/bin/env bash
# scripts/run_self_tests_test.sh
#
# Self-test for scripts/run_self_tests.sh, over invented self-tests. Asserts:
# all passing exits 0 and prints every output; one failing among passing ones
# exits 1, names only that one and still runs the rest; one that kills its
# own runner, so that no status is recorded, exits 1; a missing path and an
# empty list exit 2 with nothing run; and two run at the same moment.
#
# Runs in CI (Migration Lint) and locally:
#   bash scripts/run_self_tests_test.sh
#
# It touches nothing outside its own mktemp -d.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
UNDER_TEST="$SCRIPT_DIR/run_self_tests.sh"

FIXTURE="$(mktemp -d)" || exit 1
trap 'rm -rf "$FIXTURE"' EXIT
export FIXTURE

FAILURES=0
fail() {
  FAILURES=$((FAILURES + 1))
  echo "FAIL: $*"
}

run() { OUTPUT="$(bash "$UNDER_TEST" "$@" 2>&1)"; STATUS=$?; }
expect_status() { [ "$STATUS" = "$1" ] || fail "$2: exit $STATUS, expected $1: $OUTPUT"; }
expect_output() { case "$OUTPUT" in *"$1"*) ;; *) fail "output lacks '$1': $OUTPUT" ;; esac; }

echo 'echo "output of good"; touch "$FIXTURE/good-ran"' >"$FIXTURE/good.sh"
echo 'echo "output of other"' >"$FIXTURE/other.sh"
echo 'echo "output of bad"; exit 3' >"$FIXTURE/bad.sh"
echo 'kill -9 "$PPID"' >"$FIXTURE/killer.sh"
# Each of the pair waits for the other's file, so they pass only side by side.
for pair in "a b" "b a"; do
  # shellcheck disable=SC2086 # split into the two names
  set -- $pair
  cat >"$FIXTURE/pair-$1.sh" <<PAIR
touch "\$FIXTURE/$1-started"
for _ in \$(seq 1 100); do [ -e "\$FIXTURE/$2-started" ] && exit 0; sleep 0.1; done
exit 1
PAIR
done

run "$FIXTURE/good.sh" "$FIXTURE/other.sh"
expect_status 0 "all passing"
expect_output "output of good"
expect_output "output of other"
expect_output "OK: all 2 self-tests passed."

rm -f "$FIXTURE/good-ran"
run "$FIXTURE/bad.sh" "$FIXTURE/good.sh"
expect_status 1 "one failing"
expect_output "=== $FIXTURE/bad.sh: exit 3"
expect_output "started  $FIXTURE/bad.sh"
expect_output "finished $FIXTURE/bad.sh: exit 3"
expect_output "ERROR: 1 of 2 self-tests failed:"
[ "${OUTPUT##*failed:}" = $'\n'"  $FIXTURE/bad.sh" ] || fail "the failed list is not bad.sh alone: $OUTPUT"
[ -e "$FIXTURE/good-ran" ] || fail "a failure stopped the self-test after it"

run "$FIXTURE/good.sh" "$FIXTURE/killer.sh"
expect_status 1 "no status recorded"
expect_output "killer.sh: exit unknown"

rm -f "$FIXTURE/good-ran"
run "$FIXTURE/good.sh" "$FIXTURE/absent.sh"
expect_status 2 "a missing path"
[ ! -e "$FIXTURE/good-ran" ] || fail "a self-test ran although a path is missing"

run
expect_status 2 "an empty list"

export SELF_TEST_JOBS=2
run "$FIXTURE/pair-a.sh" "$FIXTURE/pair-b.sh"
expect_status 0 "two at the same moment"

if [ "$FAILURES" -gt 0 ]; then
  echo "$FAILURES failure(s)"
  exit 1
fi
echo "OK: run_self_tests.sh self-test passed."
