#!/bin/bash
#
# The installed half of the weekly growth read job: launchd runs this copy.
#
# scripts/growth-read-job.sh install copies this file, unchanged, into the
# job's state directory and points a LaunchAgent at that copy. It is kept
# small and stable on purpose: everything the job does beyond the steps below
# lives in scripts/growth-read-job.sh at origin/main and changes by merge.
# Changing this file needs a reinstall to take effect.
#
# On each firing it:
#   1. takes the run lock (a symlink in the state directory naming the holder's
#      pid and start time), or logs a skip when a live run holds it;
#   2. fetches origin's main in the repo, so the job never runs stale code;
#   3. reads scripts/growth-read-job.sh at the fetched origin/main from the
#      object store (never from the repo's working tree) and runs its `fire`;
#   4. posts the failure notification when the job asks for it (exit 10), or
#      logs and notifies itself when the job ends any other non-zero way.
#
# Usage (from the LaunchAgent; by hand only to run the job now):
#   /bin/bash <state-dir>/bootstrap.sh <repo> <out-dir>
#
#   <repo>     The main checkout. Only its object store and remote-tracking
#              refs are written (by the fetch) and the job adds and removes
#              its own worktree; its working tree, index, branches and stash
#              are never touched.
#   <out-dir>  Where the read and the snapshot docs go, and the log
#              growth-read-job.log beside them.
#
# The interface with `fire` is frozen, because an installed copy of this file
# outlives every later change to the repo: it reads scripts/growth-read-job.sh
# at origin/main and runs
#   bash job.sh fire <repo> <out> <state> <commit> <started> <log>
# expecting exit 0 when the job logged the run and nothing more is owed, and
# exit 10 when it logged a failure and the notification is owed. Both halves
# write log lines as "<started> <text>". The job's header states the same
# contract, and its self-test runs the current job through a frozen copy of
# this file (scripts/testdata/growth-read-job/).
#
# It holds no secret and reads none: credentials are the job's business, at
# run time, in the user's own login shell.

set -u
umask 077

FAILED_AND_LOGGED=10
# A lock older than this whose holder is still alive is reported as a hung run
# rather than skipped quietly week after week.
HUNG_AFTER_SECONDS=86400
# A run that came due during sleep fires on wake, often before the network is
# back, so the fetch is retried before the run counts as failed. The self-test
# shortens the wait.
FETCH_TRIES=6
FETCH_WAIT_SECONDS="${GROWTH_READ_JOB_FETCH_WAIT:-30}"

STARTED="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
COMMIT="-"

if [ $# -ne 2 ]; then
  echo "usage: bootstrap.sh <repo> <out-dir>" >&2
  exit 2
fi
REPO="$1"
OUT_DIR="$2"
LOG="$OUT_DIR/growth-read-job.log"
STATE_DIR="$(cd "$(dirname "$0")" && pwd -P)" || exit 2
LOCK="$STATE_DIR/lock"

# A fixed sentence: it never carries text from git, the read or a third party.
NOTICE="The weekly growth read failed. See $LOG"

log_line() {
  # The same line format as the job's own entries (see its `fire`). The log is
  # the record of every run; when it cannot be written the line
  # goes to stderr, which the LaunchAgent sends to the state directory.
  printf '%s %s\n' "$STARTED" "$1" >>"$LOG" 2>/dev/null || printf '%s %s\n' "$STARTED" "$1" >&2
}

notify() {
  # The message goes in as an argument, never into the script text.
  osascript -e 'on run argv' -e 'display notification (item 1 of argv) with title "Psychic Homily growth read"' \
    -e 'end run' "$NOTICE" >/dev/null 2>&1 \
    || log_line "note: the failure notification could not be posted"
}

fail() {
  log_line "commit=$COMMIT outcome=failed reason=$1"
  notify
  exit 1
}

[[ "$REPO" == /* && "$OUT_DIR" == /* ]] || fail "the repo and output paths must be absolute"
[ -d "$OUT_DIR" ] || fail "the output directory does not exist: $OUT_DIR"
[ -d "$REPO" ] || fail "the repo is gone: $REPO; if it moved, run install again from it"

# --- The run lock -------------------------------------------------------------
# `ln -s` creates the link or fails, atomically, and the link's target carries
# the holder, so there is no moment when a lock exists without its owner.
take_lock() { ln -s "$$ $(date +%s)" "$LOCK" 2>/dev/null; }

# is_live_run <pid>: whether <pid> is a running bootstrap. After a crash and a
# reboot the pid can belong to an unrelated process; when ps cannot tell, the
# holder is taken to be live, which errs towards skipping.
is_live_run() {
  local command
  kill -0 "$1" 2>/dev/null || return 1
  command="$(ps -o command= -p "$1" 2>/dev/null)" || return 0
  case "$command" in *bootstrap.sh*) return 0 ;; *) return 1 ;; esac
}

if ! take_lock; then
  holder="$(readlink "$LOCK" 2>/dev/null)"
  holder_pid="${holder%% *}"
  holder_since="${holder##* }"
  case "$holder_pid$holder_since" in
    ''|*[!0-9]*) fail "the run lock at $LOCK is not one this job wrote; remove it by hand after checking" ;;
  esac
  if is_live_run "$holder_pid"; then
    if [ $(( $(date +%s) - holder_since )) -gt "$HUNG_AFTER_SECONDS" ]; then
      fail "the run started by pid $holder_pid more than a day ago still holds the lock; stop that process (ps -p $holder_pid) if it is stuck, and its lock goes with it"
    fi
    log_line "commit=- outcome=skipped reason=the run started by pid $holder_pid is still going"
    exit 0
  fi
  # The holder is gone (a crash, a shutdown mid-run): the lock is stale.
  rm -f "$LOCK"
  take_lock || fail "could not take the run lock at $LOCK"
  log_line "note: took over the run lock left by pid $holder_pid, which is no longer running"
fi

# A shutdown, logout or uninstall mid-run ends the job with a signal before it
# can log. Bash runs a signal trap once the job's processes have ended (launchd
# signals them all), and exiting from it runs the EXIT trap, which logs and
# notifies the interrupted run.
IN_FIRE=no
on_exit() {
  if [ "$IN_FIRE" = yes ]; then
    log_line "commit=$COMMIT outcome=failed reason=the run was interrupted (a shutdown, logout or uninstall) before it logged"
    notify
  fi
  rm -f "$LOCK"
}
trap on_exit EXIT
trap 'exit 143' TERM HUP INT

# --- Fetch, then run the job as it is at origin/main ---------------------------
# Hooks and automatic maintenance are off: an unattended fetch writes objects
# and remote-tracking refs and nothing else.
cd "$STATE_DIR" || fail "could not enter the state directory $STATE_DIR"
quiet_git() { git -c core.hooksPath=/dev/null -c gc.auto=0 -c maintenance.auto=false -C "$REPO" "$@"; }

# Only main, into its remote-tracking ref, whatever the repo's own refspecs.
fetch_main() {
  GIT_TERMINAL_PROMPT=0 quiet_git fetch --quiet origin '+refs/heads/main:refs/remotes/origin/main' >/dev/null 2>&1
}
tries=1
until fetch_main; do
  if [ "$tries" -ge "$FETCH_TRIES" ]; then
    fail "git fetch origin failed $tries times in $REPO (no network, the remote or SSH authentication refused, or another fetch held the ref); nothing ran, so no stale code ran. Run git fetch origin there by hand to see why"
  fi
  tries=$((tries + 1))
  sleep "$FETCH_WAIT_SECONDS"
done
COMMIT_FULL="$(quiet_git rev-parse --verify --quiet 'refs/remotes/origin/main^{commit}')" \
  || fail "origin/main does not resolve in $REPO after the fetch"
COMMIT="${COMMIT_FULL:0:12}"
quiet_git show "$COMMIT_FULL:scripts/growth-read-job.sh" >"$STATE_DIR/job.sh" 2>/dev/null \
  || fail "scripts/growth-read-job.sh is not in origin/main"

IN_FIRE=yes
bash "$STATE_DIR/job.sh" fire "$REPO" "$OUT_DIR" "$STATE_DIR" "$COMMIT_FULL" "$STARTED" "$LOG"
status=$?
IN_FIRE=no
rm -f "$STATE_DIR/job.sh"
case "$status" in
  0) exit 0 ;;
  "$FAILED_AND_LOGGED") notify; exit 1 ;;
  *) fail "the job at origin/main ended without logging its outcome (exit $status)" ;;
esac
