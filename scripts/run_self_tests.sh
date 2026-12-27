#!/usr/bin/env bash
# scripts/run_self_tests.sh
#
# Runs the given self-test scripts side by side, as many at once as there are
# processors, then prints each one's output whole, in the order given. A line as
# each starts and ends names the one still running if the run hangs. Exits 1
# if any of them failed, or did not report a status at all, and 2 when a path
# is not a file or no path is given, before running anything.
#
# Give the slowest first: a long one started last sets the total time. Each
# must keep to its own mktemp -d, use no fixed port, and allow seconds for a
# process to start, since the others run at the same moment.
#
# Usage:
#   scripts/run_self_tests.sh <self-test.sh>...
#
# SELF_TEST_JOBS overrides how many run at once.
# scripts/run_self_tests_test.sh is the self-test.

set -euo pipefail

if [ "$#" -eq 0 ]; then
  echo "usage: scripts/run_self_tests.sh <self-test.sh>..." >&2
  exit 2
fi
for path in "$@"; do
  if [ ! -f "$path" ]; then
    echo "ERROR: no self-test at $path" >&2
    exit 2
  fi
done

jobs="${SELF_TEST_JOBS:-$(getconf _NPROCESSORS_ONLN)}"
RESULTS="$(mktemp -d)"
trap 'rm -rf "$RESULTS"' EXIT
export RESULTS

# One line per test: its position, which names its result files, and its path.
position=0
for path in "$@"; do
  position=$((position + 1))
  printf '%s\0%s\0' "$position" "$path"
done >"$RESULTS/queue"

# The status file is what counts below, so a test that dies with its shell, or
# that xargs never started, has none and fails.
# shellcheck disable=SC2016 # expanded by the inner bash, not here
xargs -0 -n 2 -P "$jobs" bash -c '
  echo "started  $2"
  started=$SECONDS
  status=0
  bash "$2" >"$RESULTS/$1.log" 2>&1 || status=$?
  echo "$((SECONDS - started))" >"$RESULTS/$1.seconds"
  echo "$status" >"$RESULTS/$1.status"
  echo "finished $2: exit $status"
' run_one <"$RESULTS/queue" || true

failed=()
position=0
for path in "$@"; do
  position=$((position + 1))
  status="$(cat "$RESULTS/$position.status" 2>/dev/null || true)"
  seconds="$(cat "$RESULTS/$position.seconds" 2>/dev/null || true)"
  echo "=== $path: exit ${status:-unknown} after ${seconds:-?}s"
  cat "$RESULTS/$position.log" 2>/dev/null || true
  if [ "$status" != 0 ]; then
    failed+=("$path")
  fi
done

if [ "${#failed[@]}" -gt 0 ]; then
  echo ""
  echo "ERROR: ${#failed[@]} of $# self-tests failed:"
  printf '  %s\n' "${failed[@]}"
  exit 1
fi
echo ""
echo "OK: all $# self-tests passed."
