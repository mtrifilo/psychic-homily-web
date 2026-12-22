#!/bin/bash
#
# The installed half of the scheduled source refresh job: launchd runs this
# copy.
#
# scripts/source-refresh-job.sh install copies this file, unchanged, into the
# job's state directory and points a LaunchAgent at that copy. It is kept
# small and stable on purpose: everything the job does beyond the steps below
# lives in scripts/source-refresh-job.sh at origin/main and changes by merge.
# Changing this file needs a reinstall to take effect.
#
# On each firing it:
#   1. takes the run lock (a symlink in the state directory naming the holder's
#      pid and start time), or logs a skip when a live run holds it;
#   2. fetches origin's main in the repo, so the job never runs stale code;
#   3. reads scripts/source-refresh-job.sh at the fetched origin/main from the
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
#   <out-dir>  Where each run's report goes, and the log
#              source-refresh-job.log beside them.
#
# The interface with `fire` is frozen, because an installed copy of this file
# outlives every later change to the repo: it reads
# scripts/source-refresh-job.sh at origin/main and runs
#   bash job.sh fire <repo> <out> <state> <commit> <started> <log>
# expecting exit 0 when the job logged the run and nothing more is owed, and
# exit 10 when it logged a failure and the notification is owed. Both halves
# write log lines as "<started> <text>", and every entry line begins
#   <started> commit=<first 12 hex of <commit>> outcome=<outcome><space>
# and carries the count fields, "-" where no count is known. This file finds
# the job's entry by that exact prefix (logged_entry), so it is frozen too.
# The job's header states the same contract, and its self-test runs the
# current job through a frozen copy of this file
# (scripts/testdata/source-refresh-job/).
#
# It holds no secret and reads none: the CLI reads its own token at run time.

set -u
umask 077

FAILED_AND_LOGGED=10
# A lock older than this whose holder is still alive is reported as a hung run
# rather than skipped quietly. launchd starts no second copy of a label that
# is still running, so only a bootstrap started by hand meets this; the time
# limits on the fetch here and on the job's steps keep a scheduled run from
# hanging that long.
HUNG_AFTER_SECONDS=86400
# A run that came due during sleep fires on wake, often before the network is
# back, so the fetch is retried before the run counts as failed. The self-test
# shortens the wait.
FETCH_TRIES=6
FETCH_WAIT_SECONDS="${SOURCE_REFRESH_JOB_FETCH_WAIT:-30}"
# One fetch try that has not finished by then (a connection left half-open
# across a sleep) is stopped and counts as a failed try. git gets TERM, which
# it handles by removing its lock files; a child it leaves (ssh, upload-pack)
# is still in the job's process group, which launchd kills when the job ends
# (its documented default, AbandonProcessGroup false; not tested here). Only
# the self-test shortens it.
FETCH_TRY_SECONDS="${SOURCE_REFRESH_JOB_FETCH_TRY:-300}"
# The count fields of an entry that has no counts; the job's entries carry the
# same fields.
NO_COUNTS="checked=- unchanged=- changed=- failed=- errors=- share=-"

STARTED="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
COMMIT="-"

if [ $# -ne 2 ]; then
  echo "usage: bootstrap.sh <repo> <out-dir>" >&2
  exit 2
fi
REPO="$1"
OUT_DIR="$2"
LOG="$OUT_DIR/source-refresh-job.log"
STATE_DIR="$(cd "$(dirname "$0")" && pwd -P)" || exit 2
LOCK="$STATE_DIR/lock"
TAKEOVER="$STATE_DIR/lock.takeover"
TAKEOVER_STALE_MINUTES=10

# A fixed sentence: it never carries text from git, the CLI or a third party.
NOTICE="The scheduled source refresh failed. See $LOG"

log_line() {
  # The same line format as the job's own entries (see its `fire`). The log is
  # the record of every run; when it cannot be written the line
  # goes to stderr, which the LaunchAgent sends to the state directory.
  printf '%s %s\n' "$STARTED" "$1" >>"$LOG" 2>/dev/null || printf '%s %s\n' "$STARTED" "$1" >&2
}

notify() {
  # The message goes in as an argument, never into the script text.
  osascript -e 'on run argv' -e 'display notification (item 1 of argv) with title "Psychic Homily source refresh"' \
    -e 'end run' "$NOTICE" >/dev/null 2>&1 \
    || log_line "note: the failure notification could not be posted"
}

# Every run that gets past the lock owes the log exactly one entry: `fail`
# writes it here, `fire` writes it in the job, and the EXIT trap writes it for
# a run that ended any other way.
OWES_ENTRY=no
fail() {
  OWES_ENTRY=no
  log_line "commit=$COMMIT outcome=failed $NO_COUNTS reason=$1"
  notify
  exit 1
}

[[ "$REPO" == /* && "$OUT_DIR" == /* ]] || fail "the repo and output paths must be absolute"
[ -d "$OUT_DIR" ] || fail "the output directory does not exist: $OUT_DIR"
[ -d "$REPO" ] || fail "the repo is gone: $REPO; if it moved, run install again from it"
# The state directory is this copy's own directory. Run from a checkout, the
# lock, the worktrees and the run output would land in that working tree.
if [ "$(git -C "$STATE_DIR" rev-parse --is-inside-work-tree 2>/dev/null)" = true ]; then
  fail "this bootstrap is in a git work tree ($STATE_DIR), not in the state directory install writes; run the installed copy"
fi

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

# A run that ends between the failed `ln -s` and the readlink leaves no lock
# to read; one more try then takes it, and an empty holder means this run
# holds the lock.
holder=""
if ! take_lock; then
  holder="$(readlink "$LOCK" 2>/dev/null)" || take_lock \
    || holder="$(readlink "$LOCK" 2>/dev/null)" || holder="unreadable"
fi
if [ -n "$holder" ]; then
  holder_pid="${holder%% *}"
  holder_since="${holder##* }"
  case "$holder_pid$holder_since" in
    ''|*[!0-9]*) fail "the run lock at $LOCK is not one this job wrote; remove it by hand after checking" ;;
  esac
  if is_live_run "$holder_pid"; then
    if [ $(( $(date +%s) - holder_since )) -gt "$HUNG_AFTER_SECONDS" ]; then
      fail "the run started by pid $holder_pid more than a day ago still holds the lock; if it is stuck, stop it with kill $holder_pid, which logs it as interrupted and frees the lock"
    fi
    log_line "commit=- outcome=skipped $NO_COUNTS reason=the run started by pid $holder_pid is still going"
    exit 0
  fi
  # The holder is gone (a crash, a shutdown mid-run): the lock is stale. Two
  # runs can find it stale at once, so taking it over is itself guarded:
  # `mkdir` lets one run in, and that run removes the lock only while it still
  # names the holder read above, so it never removes a lock another run took
  # meanwhile. A guard older than TAKEOVER_STALE_MINUTES was left by a run
  # that died inside these few lines, and is cleared.
  if [ -n "$(find "$TAKEOVER" -maxdepth 0 -mmin "+$TAKEOVER_STALE_MINUTES" 2>/dev/null)" ]; then
    rmdir "$TAKEOVER" 2>/dev/null
  fi
  if ! mkdir "$TAKEOVER" 2>/dev/null; then
    log_line "commit=- outcome=skipped $NO_COUNTS reason=another run is taking over the stale run lock left by pid $holder_pid"
    exit 0
  fi
  [ "$(readlink "$LOCK" 2>/dev/null)" = "$holder" ] && rm -f "$LOCK"
  take_lock
  took=$?
  rmdir "$TAKEOVER" 2>/dev/null
  if [ "$took" -ne 0 ]; then
    log_line "commit=- outcome=skipped $NO_COUNTS reason=another run took the run lock left by pid $holder_pid first"
    exit 0
  fi
  log_line "note: took over the run lock left by pid $holder_pid, which is no longer running"
fi

# A shutdown, logout, uninstall or `kill` mid-run ends the run with a signal.
# Each long step runs as a background child that the script waits on, because
# bash runs a trap only between commands: `wait` returns at once on a signal,
# where a foreground child (a hung fetch or CLI) would hold the trap back
# until it ended. The EXIT trap then stops the child's whole process tree and,
# when the run has not logged its entry yet, logs it as interrupted and
# notifies.
OWES_ENTRY=yes
CHILD=

# run_child <command...>: runs it in the background and waits for it.
run_child() {
  local status
  "$@" &
  CHILD=$!
  wait "$CHILD"
  status=$?
  CHILD=
  return "$status"
}

# kill_tree <pid>: TERM to <pid> and every process below it. Each process is
# stopped while its children are listed, so it cannot fork one that the list
# misses, and gets its TERM before they do, so it cannot act on their deaths
# (log a half-run as a failed CLI).
kill_tree() {
  local kids kid
  kill -STOP "$1" 2>/dev/null
  kids="$(pgrep -P "$1" 2>/dev/null)"
  kill -TERM "$1" 2>/dev/null
  kill -CONT "$1" 2>/dev/null
  for kid in $kids; do kill_tree "$kid"; done
}

# logged_entry: whether `fire` wrote this run's entry, looking only at what was
# appended after it started (an earlier run can share the start second and the
# commit). Before `fire` starts there is none to find.
LOG_BYTES_BEFORE_FIRE=
logged_entry() {
  [ -n "$LOG_BYTES_BEFORE_FIRE" ] \
    && tail -c "+$((LOG_BYTES_BEFORE_FIRE + 1))" "$LOG" 2>/dev/null | grep -q "^$STARTED commit=$COMMIT outcome=${1:-}"
}

on_exit() {
  trap '' TERM HUP INT
  if [ -n "$CHILD" ]; then
    kill_tree "$CHILD"
    wait "$CHILD" 2>/dev/null
    # A stopped job's run output is half-written.
    rm -rf "$STATE_DIR/runs"
  fi
  # A failure `fire` logged just before the signal still owes its notice.
  if [ "$OWES_ENTRY" = yes ]; then
    if ! logged_entry; then
      log_line "commit=$COMMIT outcome=failed $NO_COUNTS reason=the run was interrupted (a shutdown, logout, uninstall or kill) before it logged"
      notify
    elif logged_entry failed; then
      notify
    fi
  fi
  rm -f "$LOCK"
}
trap on_exit EXIT
trap 'exit 143' TERM HUP INT

# --- Fetch, then run the job as it is at origin/main ---------------------------
# Hooks, automatic maintenance, tags and FETCH_HEAD are off: an unattended
# fetch writes objects and the one remote-tracking ref and nothing else.
cd "$STATE_DIR" || fail "could not enter the state directory $STATE_DIR"
quiet_git() { git -c core.hooksPath=/dev/null -c gc.auto=0 -c maintenance.auto=false -C "$REPO" "$@"; }

quiet_git rev-parse --git-dir >/dev/null 2>&1 || fail "$REPO is not a git checkout; run install again from the main checkout"
quiet_git remote get-url origin >/dev/null 2>&1 || fail "$REPO has no remote named origin"

# Only main, into its remote-tracking ref, whatever the repo's own refspecs.
# within_seconds <seconds> <command...>: runs the command, in this process
# group, and sends it TERM if it is still running after <seconds>; exits as
# the command did (128 + the signal when one ended it).
within_seconds() {
  perl -e '$limit = shift; $pid = fork; exit 127 unless defined $pid;
    if (!$pid) { exec @ARGV; exit 127 }
    $SIG{ALRM} = sub { kill "TERM", $pid }; alarm $limit; waitpid $pid, 0;
    exit($? & 127 ? 128 + ($? & 127) : $? >> 8)' "$@"
}
fetch_main() {
  GIT_TERMINAL_PROMPT=0 within_seconds "$FETCH_TRY_SECONDS" \
    git -c core.hooksPath=/dev/null -c gc.auto=0 -c maintenance.auto=false -C "$REPO" \
    fetch --quiet --no-tags --no-write-fetch-head origin '+refs/heads/main:refs/remotes/origin/main' >/dev/null 2>&1
}
tries=1
until run_child fetch_main; do
  if [ "$tries" -ge "$FETCH_TRIES" ]; then
    fail "git fetch origin failed $tries times in $REPO (no network, the remote or SSH authentication refused, or another fetch held the ref); nothing ran, so no stale code ran. Run git fetch origin there by hand to see why"
  fi
  tries=$((tries + 1))
  run_child sleep "$FETCH_WAIT_SECONDS"
done
COMMIT_FULL="$(quiet_git rev-parse --verify --quiet 'refs/remotes/origin/main^{commit}')" \
  || fail "origin/main does not resolve in $REPO after the fetch"
COMMIT="${COMMIT_FULL:0:12}"
quiet_git show "$COMMIT_FULL:scripts/source-refresh-job.sh" >"$STATE_DIR/job.sh" 2>/dev/null \
  || fail "scripts/source-refresh-job.sh is not in origin/main"

LOG_BYTES_BEFORE_FIRE=0
if [ -f "$LOG" ]; then LOG_BYTES_BEFORE_FIRE="$(wc -c <"$LOG" | tr -d ' ')"; fi
run_child bash "$STATE_DIR/job.sh" fire "$REPO" "$OUT_DIR" "$STATE_DIR" "$COMMIT_FULL" "$STARTED" "$LOG"
status=$?
rm -f "$STATE_DIR/job.sh"
case "$status" in
  0) OWES_ENTRY=no; exit 0 ;;
  "$FAILED_AND_LOGGED") OWES_ENTRY=no; notify; exit 1 ;;
  *)
    # A job that logged and then died owes no second entry.
    if logged_entry; then
      OWES_ENTRY=no
      if logged_entry failed; then notify; fi
      exit 1
    fi
    fail "the job at origin/main ended without logging its outcome (exit $status)" ;;
esac
