#!/bin/bash
#
# Run the growth read weekly on this Mac, without anyone asking for it.
#
# WHY THIS EXISTS
# ---------------
# Vercel serves only a trailing window of analytics, so a week not captured
# before Vercel drops it is lost, whoever forgets to ask. This installs a
# per-user LaunchAgent that runs scripts/growth-read.sh once a week, after a
# totals-only read of the production accounts for its scorecard, and leaves a
# log entry for every run beside the records, with a desktop notification when
# a run fails.
#
# WHAT GETS INSTALLED, AND WHAT A RUN DOES
# ----------------------------------------
# install writes two files and loads the job:
#   ~/Library/LaunchAgents/local.psychic-homily.growth-read.plist
#   ~/Library/Application Support/psychic-homily-growth-read/bootstrap.sh
# The bootstrap is a copy of scripts/growth-read-job-bootstrap.sh (read its
# header). On each firing it takes the run lock, fetches origin in the repo,
# and runs this file's `fire` as it is at the fetched origin/main, read from
# the object store. So a change to what the job does takes effect at its next
# run after the merge; a change to the bootstrap or to the schedule needs a
# reinstall. Nothing installed points into the repo's working tree or into any
# worktree.
#
# THE FROZEN CONTRACT: installed bootstraps, including old ones, run this file
# by its path, scripts/growth-read-job.sh at origin/main, as
#   bash job.sh fire <repo> <out> <state> <commit> <started> <log>
# and read its exit status: 0 when it logged the run and nothing more is owed,
# FAILED_AND_LOGGED (10) when it logged a failure and the notification is owed,
# anything else as a crash they log and notify themselves. Log lines start
# with <started>. Renaming this file, the `fire` verb or its arguments, or
# changing those statuses, breaks every installed job until it is reinstalled;
# the self-test runs `fire` through a frozen copy of the first bootstrap
# (scripts/testdata/growth-read-job/) to catch that.
#
# `fire` removes any worktree an earlier run of this job left behind (only
# detached worktrees named run-<UTC>-<pid> under the job's own state
# directory, which nothing else uses), adds a detached worktree there at the
# fetched commit, runs the accounts read and then
# scripts/growth-read.sh from it in the user's login shell with ~/.zshrc
# sourced (where VERCEL_API_KEY lives; the Search Console credential is the
# gcloud Application Default Credential in the home directory), removes the
# worktree with a plain `git worktree remove`, and logs the outcome.
#
# THE ACCOUNTS READ
# -----------------
# This job reads the production database unattended: the owner gave standing
# approval for it on 2026-12-23, read-only and totals only. The one other job
# that can, backend/cmd/musicbrainz-copy-job, does so only when it is installed
# with --reports. This job runs scripts/accounts-snapshot.sh --production --totals-only, the only place
# that passes both flags, with the project Railway must report (nobody is there
# to read the target line). That script writes accounts-snapshot-<UTC date>-totals.md
# into the output directory; a doc already there for the day is kept and not
# read again. The Railway CLI finds its project by the directory it runs in,
# so this step runs in the main checkout, which must stay linked
# (`railway status` there names the project), with the login in the home
# directory. Its failure (logged out, not linked, a timeout) never stops the
# growth read: the search and visit figures are written, the scorecard uses the
# newest earlier totals doc, with its date, or says the accounts figures were
# not read when there is none, and the run is logged as failed so that the
# notification is posted.
#
# THE LOG
# -------
# <out-dir>/growth-read-job.log. Every run writes exactly one entry line (only
# a SIGKILL or a power loss mid-run leaves none):
#   <UTC start> commit=<12 hex, or - before a commit is known> outcome=<outcome> ...
# and may add, with the same start time, "note: ..." lines (a stale lock taken
# over, a notification that could not be posted). A failed entry is followed by
# up to FAILURE_LINES indented "    | " lines of the read's own error output,
# and as many of the accounts read's when that failed, with ASCII control
# characters removed and the values of the variables in SECRET_NAMES, any
# postgres:// URL and the database's address replaced; no other value is
# scrubbed, and the log holds no environment dump. To list runs, grep -E for ENTRY_PATTERN below (an error
# line can contain " outcome=").
#
#   wrote           the read was written; path= names it.
#   already-exists  this window's read was already there (a session ran it, or
#                   the job fired twice); nothing was written. Not a failure.
#   skipped         a live run held the lock.
#   failed          reason= says why; the notification was posted. A path= in
#                   a failed entry means the read was written anyway.
#
# Failures: a failed fetch, after retries (nothing runs, so no stale code
# runs); a missing or expired credential or a failing snapshot script (the
# read exits non-zero); a snapshot doc of this window that the read refused (it
# writes the read and exits 4); a failed accounts read, whatever the growth
# read did; a worktree the job could not add or remove; a run interrupted by a shutdown, logout, uninstall or kill; a run that still
# holds the lock after a day; and a repo that is missing, is not a checkout or
# has no origin, or a missing output directory.
#
# KNOWN LIMITS
# ------------
# - It runs only while this Mac is on and its owner is logged in. launchd runs
#   a calendar job that came due during sleep once on wake; one that came due
#   while the Mac was shut down or logged out does not run.
# - The records still live on this one machine.
# - A missed week can be captured by hand later with --since and --until (see
#   the growth-check skill), for as long as Vercel still serves those days.
#
# Usage:
#   scripts/growth-read-job.sh install [--weekday DAY] [--time HH:MM] [--repo DIR] [--out DIR]
#   scripts/growth-read-job.sh status
#   scripts/growth-read-job.sh uninstall [--repo DIR]
#
#   --weekday DAY  mon..sun, or 0-7 as launchd counts (0 and 7 are Sunday).
#                  Default: thu.
#   --time HH:MM   Local time of day, 24-hour. Default: 10:00.
#   --repo DIR     The main checkout (not a linked worktree). Default: the main
#                  checkout of the repository this script is in.
#   --out DIR      An existing directory for the read, the snapshot docs and
#                  the log. Default: docs/research in the main checkout.
#
# Run install from a checkout at origin/main (a throwaway worktree is fine):
# it copies the bootstrap from there. install is idempotent; it refuses while
# a run is in progress. uninstall removes everything install created and the
# job's leftovers in the state directory; it keeps the log, which is a record.
# None of the three reads a credential. Requires bash and git; status and
# uninstall read the plist with plutil. `fire` is run by the bootstrap, and
# `read-step` by `fire`, inside the login shell, from the run's worktree.

set -u

LABEL="local.psychic-homily.growth-read"
LOG_NAME="growth-read-job.log"
# An entry line, never a "note:" line or an indented error line.
ENTRY_PATTERN='^[0-9TZ:-]+ commit=[0-9a-f-]+ outcome='
FAILURE_LINES=15
# Variables whose values are replaced in everything that can reach the log.
SECRET_NAMES=(VERCEL_API_KEY RAILWAY_TOKEN RAILWAY_API_TOKEN)
# The Railway project the accounts read may reach; growth-read.sh requires the
# same name in the doc's Target line.
RAILWAY_PROJECT="psychic-homily"
# The accounts read is stopped after this many seconds: a Railway CLI or a
# connection that hangs must not hold back the growth read. The self-test
# shortens it.
ACCOUNTS_LIMIT_SECONDS="${GROWTH_READ_JOB_ACCOUNTS_LIMIT:-600}"
# Part of the frozen contract above; installed bootstraps hold the same value.
FAILED_AND_LOGGED=10
# growth-read.sh's exit statuses for a read that already exists, and for a
# read written with a snapshot doc it refused; see its header.
READ_EXISTS=3
READ_REFUSED_A_DOC=4
DEFAULT_WEEKDAY="thu"
DEFAULT_TIME="10:00"
# launchd starts an agent with this PATH; the plist states it so the job does
# not depend on a default. The read gets the user's own PATH from the login
# shell.
JOB_PATH="/usr/bin:/bin:/usr/sbin:/sbin"

die() {
  printf 'growth-read-job: %s\n' "$1" >&2
  exit 1
}

usage() {
  cat <<'USAGE'
Run the growth read weekly on this Mac.

Usage:
  scripts/growth-read-job.sh install [--weekday DAY] [--time HH:MM] [--repo DIR] [--out DIR]
  scripts/growth-read-job.sh status
  scripts/growth-read-job.sh uninstall [--repo DIR]

  --weekday DAY  mon..sun, or 0-7 (0 and 7 are Sunday). Default: thu.
  --time HH:MM   Local time of day, 24-hour. Default: 10:00.
  --repo DIR     The main checkout. Default: the one this script belongs to.
  --out DIR      Directory for the read, the snapshot docs and the log.
                 Default: docs/research in the main checkout.
USAGE
}

STATE_DIR="$HOME/Library/Application Support/psychic-homily-growth-read"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
SERVICE="gui/$(id -u)/$LABEL"
SOURCE_BOOTSTRAP="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/growth-read-job-bootstrap.sh"

is_loaded() { launchctl print "$SERVICE" >/dev/null 2>&1; }

# canonical_state: the state directory with symlinks resolved, as git records
# the job's worktree paths; unchanged when it does not exist.
canonical_state() {
  if [ -d "$STATE_DIR" ]; then (cd "$STATE_DIR" && pwd -P); else printf '%s\n' "$STATE_DIR"; fi
}

quiet_git() {
  # Hooks and automatic maintenance stay off for everything this job does in
  # someone else's repository.
  local repo="$1"
  shift
  git -c core.hooksPath=/dev/null -c gc.auto=0 -c maintenance.auto=false -C "$repo" "$@"
}

# main_checkout <dir>: the main checkout of the repository <dir> is in.
main_checkout() {
  local common
  common="$(git -C "$1" rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" || return 1
  [ "$(basename "$common")" = ".git" ] || return 1
  (cd "$(dirname "$common")" && pwd -P)
}

resolve_repo() {
  local given="$1" top common gitdir
  if [ -z "$given" ]; then
    main_checkout "$(dirname "$SOURCE_BOOTSTRAP")" || die "could not find the main checkout; pass --repo"
    return
  fi
  [ -d "$given" ] || die "--repo is not a directory: $given"
  top="$(git -C "$given" rev-parse --show-toplevel 2>/dev/null)" || die "--repo is not a git checkout: $given"
  gitdir="$(git -C "$given" rev-parse --path-format=absolute --git-dir)"
  common="$(git -C "$given" rev-parse --path-format=absolute --git-common-dir)"
  [ "$gitdir" = "$common" ] || die "--repo is a linked worktree, not the main checkout: $given"
  (cd "$top" && pwd -P)
}

# inside_linked_worktree <repo> <dir>: whether <dir> is in one of <repo>'s
# linked worktrees, where nothing installed may point.
inside_linked_worktree() {
  local line path
  while IFS= read -r line; do
    case "$line" in
      "worktree "*) path="${line#worktree }" ;;
      *) continue ;;
    esac
    path="$(cd "$path" 2>/dev/null && pwd -P)" || continue
    [ "$path" = "$1" ] && continue
    case "$2/" in "$path"/*) return 0 ;; esac
  done < <(git -C "$1" worktree list --porcelain 2>/dev/null)
  return 1
}

weekday_number() {
  case "$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')" in
    sun|sunday|0|7) echo 0 ;;
    mon|monday|1) echo 1 ;;
    tue|tuesday|2) echo 2 ;;
    wed|wednesday|3) echo 3 ;;
    thu|thursday|4) echo 4 ;;
    fri|friday|5) echo 5 ;;
    sat|saturday|6) echo 6 ;;
    *) return 1 ;;
  esac
}

weekday_name() {
  case "$1" in
    0|7) echo Sunday ;; 1) echo Monday ;; 2) echo Tuesday ;; 3) echo Wednesday ;;
    4) echo Thursday ;; 5) echo Friday ;; 6) echo Saturday ;; *) echo "weekday $1" ;;
  esac
}

# A live run holds the lock: its holder is a running bootstrap, by the same
# test the bootstrap applies.
run_in_progress() {
  local holder pid command
  holder="$(readlink "$STATE_DIR/lock" 2>/dev/null)" || return 1
  pid="${holder%% *}"
  kill -0 "$pid" 2>/dev/null || return 1
  command="$(ps -o command= -p "$pid" 2>/dev/null)" || return 0
  case "$command" in *bootstrap.sh*) return 0 ;; *) return 1 ;; esac
}

# job_worktrees <repo> <state>: the worktrees this job created and has not
# removed. Provably the job's: detached, named as `fire` names them, and under
# its own state directory, which nothing else writes. One path per line.
job_worktrees() {
  local repo="$1" root="$2/worktrees" line path="" detached=0
  while IFS= read -r line; do
    case "$line" in
      "worktree "*) path="${line#worktree }"; detached=0 ;;
      detached) detached=1 ;;
      "")
        if [ "$detached" = 1 ]; then
          case "$path" in "$root"/run-[0-9]*T[0-9]*Z-[0-9]*) printf '%s\n' "$path" ;; esac
        fi
        path=""
        ;;
    esac
  done < <(quiet_git "$repo" worktree list --porcelain 2>/dev/null; echo)
}

# remove_job_worktrees <repo> <state>: plain `git worktree remove` of each,
# never --force. A registration whose directory is gone is left for git's own
# pruning. Prints each one it could not remove and returns non-zero then.
remove_job_worktrees() {
  local path stuck=0
  while IFS= read -r path; do
    [ -d "$path" ] || continue
    if ! quiet_git "$1" worktree remove "$path" >/dev/null 2>&1; then
      echo "$path"
      stuck=1
    fi
  done < <(job_worktrees "$1" "$2")
  return "$stuck"
}

# --- install ---------------------------------------------------------------

# plain_path <path>: whether the path can go into the plist as it is. Refusing
# the few characters XML escapes keeps the writer below free of escaping.
plain_path() {
  case "$1" in
    *'&'*|*'<'*|*'>'*) return 1 ;;
  esac
  [ "$(printf '%s' "$1" | LC_ALL=C tr -d '\000-\037\177')" = "$1" ]
}

# write_plist <file> <state> <repo> <out> <weekday> <hour> <minute>
write_plist() {
  cat >"$1" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>$JOB_PATH</string>
	</dict>
	<key>Label</key>
	<string>$LABEL</string>
	<key>ProcessType</key>
	<string>Background</string>
	<key>ProgramArguments</key>
	<array>
		<string>/bin/bash</string>
		<string>$2/bootstrap.sh</string>
		<string>$3</string>
		<string>$4</string>
	</array>
	<key>RunAtLoad</key>
	<false/>
	<key>StandardErrorPath</key>
	<string>$2/launchd-output.log</string>
	<key>StandardOutPath</key>
	<string>$2/launchd-output.log</string>
	<key>StartCalendarInterval</key>
	<dict>
		<key>Hour</key>
		<integer>$6</integer>
		<key>Minute</key>
		<integer>$7</integer>
		<key>Weekday</key>
		<integer>$5</integer>
	</dict>
</dict>
</plist>
PLIST
}

cmd_install() {
  local weekday="$DEFAULT_WEEKDAY" time="$DEFAULT_TIME" repo="" out=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --weekday|--time|--repo|--out)
        [ $# -ge 2 ] && [ -n "$2" ] || die "$1 requires a value"
        case "$1" in
          --weekday) weekday="$2" ;; --time) time="$2" ;; --repo) repo="$2" ;; --out) out="$2" ;;
        esac
        shift 2
        ;;
      -h|--help) usage; exit 0 ;;
      *) die "unknown argument for install: $1" ;;
    esac
  done

  local day hour minute
  day="$(weekday_number "$weekday")" || die "--weekday must be mon..sun or 0-7, got '$weekday'"
  case "$time" in
    [0-9]:[0-5][0-9]|[01][0-9]:[0-5][0-9]|2[0-3]:[0-5][0-9]) ;;
    *) die "--time must be HH:MM, 24-hour, got '$time'" ;;
  esac
  hour=$((10#${time%%:*}))
  minute=$((10#${time##*:}))

  repo="$(resolve_repo "$repo")" || exit 1
  quiet_git "$repo" remote get-url origin >/dev/null 2>&1 || die "$repo has no remote named origin"
  [ -n "$out" ] || out="$repo/docs/research"
  [ -d "$out" ] || die "the output directory does not exist: $out (create it, or pass --out)"
  out="$(cd "$out" && pwd -P)"
  if inside_linked_worktree "$repo" "$out"; then
    die "the output directory is inside a linked worktree, which will be removed: $out"
  fi

  [ -f "$SOURCE_BOOTSTRAP" ] || die "the bootstrap is missing beside this script: $SOURCE_BOOTSTRAP"
  run_in_progress && die "a run is in progress (the lock in $STATE_DIR is held); install again when it has finished"
  local state path
  state="$(canonical_state)"
  for path in "$state" "$repo" "$out"; do
    plain_path "$path" || die "this path holds a character the plist would need escaped (& < > or a control character): $path"
  done

  mkdir -p "$STATE_DIR" "$(dirname "$PLIST")" || die "could not create $STATE_DIR or $(dirname "$PLIST")"
  chmod 700 "$STATE_DIR"
  state="$(canonical_state)"
  # Staged then renamed, so a half-written copy is never what launchd runs.
  cp "$SOURCE_BOOTSTRAP" "$state/bootstrap.sh.new" && chmod 700 "$state/bootstrap.sh.new" \
    && mv -f "$state/bootstrap.sh.new" "$state/bootstrap.sh" || die "could not write $state/bootstrap.sh"
  write_plist "$PLIST.new" "$state" "$repo" "$out" "$day" "$hour" "$minute" || die "could not write the plist"
  mv -f "$PLIST.new" "$PLIST" || die "could not write $PLIST"

  # Reloading is how launchd picks up a changed plist.
  if is_loaded; then
    launchctl bootout "$SERVICE" >/dev/null 2>&1 || die "could not unload the running definition of $LABEL"
  fi
  launchctl bootstrap "gui/$(id -u)" "$PLIST" || die "launchctl bootstrap failed for $PLIST"

  cat <<DONE
growth-read-job: installed.
  wrote $PLIST
  wrote $state/bootstrap.sh (a copy of $SOURCE_BOOTSTRAP)
  loaded $SERVICE
  runs $(weekday_name "$day") at $(printf '%02d:%02d' "$hour" "$minute") local time
  repo $repo
  log  $out/$LOG_NAME
DONE
}

# --- status ----------------------------------------------------------------

# plist_get <keypath>: one value from the installed plist, such as
# ProgramArguments.2 or StartCalendarInterval.Hour.
plist_get() { plutil -extract "$1" raw -o - "$PLIST" 2>/dev/null; }

cmd_status() {
  case "${1:-}" in
    -h|--help) usage; exit 0 ;;
    ?*) die "status takes no arguments" ;;
  esac
  local state repo out day hour minute launchd
  state="$(canonical_state)"
  if [ ! -f "$PLIST" ]; then
    echo "growth-read-job: not installed (no $PLIST)."
    is_loaded && echo "  but $SERVICE is loaded; run uninstall to unload it"
    return 0
  fi
  day="$(plist_get StartCalendarInterval.Weekday)" && hour="$(plist_get StartCalendarInterval.Hour)" \
    && minute="$(plist_get StartCalendarInterval.Minute)" && repo="$(plist_get ProgramArguments.2)" \
    && out="$(plist_get ProgramArguments.3)" || die "could not read $PLIST with plutil"

  echo "growth-read-job: installed at $PLIST"
  if launchd="$(launchctl print "$SERVICE" 2>/dev/null)"; then
    echo "  loaded: yes ($SERVICE)"
    printf '%s\n' "$launchd" | grep -E '^[[:space:]]*(state|runs|last exit code) = ' | sed 's/^[[:space:]]*/  launchd: /'
  else
    echo "  loaded: NO; run install again to load it"
  fi
  echo "  schedule: $(weekday_name "$day") at $(printf '%02d:%02d' "$hour" "$minute") local time (launchd does not report the next firing)"
  echo "  repo: $repo"
  if [ ! -f "$state/bootstrap.sh" ]; then
    echo "  bootstrap: MISSING ($state/bootstrap.sh); run install again"
  elif [ -f "$SOURCE_BOOTSTRAP" ] && ! cmp -s "$SOURCE_BOOTSTRAP" "$state/bootstrap.sh"; then
    echo "  bootstrap: differs from this checkout's copy; run install from a checkout at origin/main"
  else
    echo "  bootstrap: $state/bootstrap.sh"
  fi
  if run_in_progress; then echo "  a run is in progress"; fi
  if [ -d "$repo" ]; then
    local leftover
    leftover="$(job_worktrees "$repo" "$state")"
    [ -z "$leftover" ] || printf '  worktree left by an earlier run: %s\n' "$leftover"
  fi
  echo "  log: $out/$LOG_NAME"
  if [ -f "$out/$LOG_NAME" ]; then
    # Entries first, so a long failure detail cannot push them out of view.
    local last_entry
    last_entry="$(grep -nE "$ENTRY_PATTERN" "$out/$LOG_NAME" | tail -n 1 | cut -d: -f1)"
    echo "  last entries:"
    grep -E "$ENTRY_PATTERN" "$out/$LOG_NAME" | tail -n 5 | sed 's/^/    /'
    if [ -n "$last_entry" ] && [ "$(sed -n "$((last_entry + 1))p" "$out/$LOG_NAME")" ]; then
      echo "  lines after the last entry:"
      tail -n "+$((last_entry + 1))" "$out/$LOG_NAME" | sed 's/^/    /'
    fi
  else
    echo "  no run has logged yet"
  fi
}

# --- uninstall -------------------------------------------------------------

cmd_uninstall() {
  local repo=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --repo) [ $# -ge 2 ] && [ -n "$2" ] || die "--repo requires a value"; repo="$2"; shift 2 ;;
      -h|--help) usage; exit 0 ;;
      *) die "unknown argument for uninstall: $1" ;;
    esac
  done
  # Unloading would kill a run mid-read and leave its worktree and log entry
  # unwritten; install refuses for the same reason.
  run_in_progress && die "a run is in progress (the lock in $STATE_DIR is held); uninstall again when it has finished"
  # Read before the plist goes. A plist that exists but cannot be read gives
  # no repo, and the job's worktrees are then reported, not guessed at.
  local repo_known=yes
  if [ -z "$repo" ] && [ -f "$PLIST" ]; then
    repo="$(plist_get ProgramArguments.2)" || repo_known=no
  fi

  # The job is unloaded and its plist removed whatever state the repo is in,
  # so a moved or deleted checkout cannot leave it firing.
  if is_loaded; then
    launchctl bootout "$SERVICE" >/dev/null 2>&1 || die "could not unload $SERVICE"
    echo "growth-read-job: unloaded $SERVICE"
  fi
  if [ -e "$PLIST" ]; then
    rm -f "$PLIST" || die "could not remove $PLIST"
    echo "growth-read-job: removed $PLIST"
  fi
  [ -d "$STATE_DIR" ] || { echo "growth-read-job: nothing else to remove"; return 0; }
  local state stuck=""
  state="$(canonical_state)"
  if [ "$repo_known" = yes ] && repo="$(resolve_repo "$repo" 2>/dev/null)"; then
    stuck="$(remove_job_worktrees "$repo" "$state")"
  else
    echo "growth-read-job: could not tell which repo the job used, so its worktrees (if any) were left; pass --repo" >&2
  fi
  rm -f "$state/bootstrap.sh" "$state/bootstrap.sh.new" "$state/job.sh" "$state/launchd-output.log" "$state/lock"
  rm -rf "$state/runs"
  rmdir "$state/worktrees" 2>/dev/null
  if rmdir "$state" 2>/dev/null; then
    echo "growth-read-job: removed $state"
  else
    echo "growth-read-job: kept $state, which still holds:" >&2
    ls -A "$state" | sed 's/^/  /' >&2
    [ -z "$stuck" ] || printf '  a worktree git would not remove without --force: %s\n' "$stuck" >&2
    exit 1
  fi
  echo "growth-read-job: kept the log beside the records; it is a record, not an installed file"
}

# --- fire: one run, from the bootstrap ----------------------------------------
# Its arguments and exit statuses are the frozen contract in the header: old
# installed bootstraps call it exactly this way.

cmd_fire() {
  [ $# -eq 6 ] || die "fire takes <repo> <out> <state> <commit> <started> <log>"
  local repo="$1" out="$2" state="$3" commit="$4" started="$5" log="$6"
  local short="${commit:0:12}" worktree run status

  # The same line format as the bootstrap's log_line, which logs the runs
  # that never reach this function.
  entry() { printf '%s commit=%s %s\n' "$started" "$short" "$1" >>"$log"; }
  fail_run() {
    entry "outcome=failed reason=$1"
    exit "$FAILED_AND_LOGGED"
  }
  # log_detail <file>: its last lines, as the entry's indented error lines.
  log_detail() {
    [ -s "$1" ] || return 0
    tail -n "$FAILURE_LINES" "$1" | LC_ALL=C tr -d '\000-\010\013-\037\177' \
      | cut -c 1-300 | sed 's/^/    | /' >>"$log"
  }
  [ -d "$out" ] && [ -w "$out" ] || exit 1
  [[ "$state" == /* ]] && [ -d "$state" ] || exit 1
  if [ "$(git -C "$state" rev-parse --is-inside-work-tree 2>/dev/null)" = true ]; then
    fail_run "the state directory $state is in a git work tree; run the installed bootstrap"
  fi

  local stuck
  if ! stuck="$(remove_job_worktrees "$repo" "$state")"; then
    fail_run "a worktree left by an earlier run would not come off without --force: $(printf '%s' "$stuck" | tr '\n' ' '); look inside it, then git worktree remove it"
  fi

  # Runs never overlap, so anything under runs/ is a stopped run's, and its
  # output was never redacted.
  rm -rf "$state/runs"
  mkdir -p "$state/worktrees" "$state/runs" || fail_run "could not create the job's directories in $state"
  worktree="$state/worktrees/run-$(date -u +%Y%m%dT%H%M%SZ)-$$"
  run="$state/runs/run-$$"
  mkdir "$run" || fail_run "could not create $run"
  quiet_git "$repo" worktree add --detach --quiet "$worktree" "$commit" >/dev/null 2>&1 \
    || { rm -rf "$run"; fail_run "could not add a worktree at $short"; }

  # The login shell sets up the user's PATH and, through ~/.zshrc, the
  # credentials, exactly as a session gets them. Paths go in as arguments,
  # never into the command text.
  # shellcheck disable=SC2016
  zsh -lc 'source ~/.zshrc >/dev/null 2>&1; exec bash "$1" read-step "$2" "$3" "$4" "$5"' \
    zsh "$worktree/scripts/growth-read-job.sh" "$worktree" "$out" "$run" "$repo" </dev/null >/dev/null 2>"$run/shell-stderr"
  status=$?

  local removed="yes"
  quiet_git "$repo" worktree remove "$worktree" >/dev/null 2>&1 || removed="no"

  # The read prints its path last for exits 0, 3 and 4; a path that is not a
  # read in the output directory means the status came from somewhere else.
  local path="" named="" outcome owes_notice=no detail="$run/stderr"
  [ -f "$run/stdout" ] && path="$(tail -n 1 "$run/stdout")"
  case "$path" in
    "$out"/growth-read-*.md) [ -f "$path" ] && named=yes ;;
  esac

  case "$status:$named" in
    0:yes) outcome="outcome=wrote path=$path" ;;
    "$READ_EXISTS:yes") outcome="outcome=already-exists path=$path" ;;
    "$READ_REFUSED_A_DOC:yes")
      owes_notice=yes
      outcome="outcome=failed reason=the read was written but refused a snapshot doc; its reason is below and in the read path=$path" ;;
    0:|"$READ_EXISTS:"|"$READ_REFUSED_A_DOC:")
      owes_notice=yes
      outcome="outcome=failed reason=the read exited $status without naming a read in $out" ;;
    *)
      owes_notice=yes
      if [ -f "$run/stderr" ]; then
        outcome="outcome=failed reason=the read exited $status; the end of its error output is below"
      else
        outcome="outcome=failed reason=the login shell did not start the read (exit $status); the end of its error output is below"
        detail="$run/shell-stderr"
      fi ;;
  esac
  # The accounts read is a step of its own: its failure is the run's, but the
  # growth read's own outcome, and its path, stay in the entry.
  local accounts_failure=""
  [ -f "$run/accounts-failure" ] && accounts_failure="$(cat "$run/accounts-failure")"
  if [ -n "$accounts_failure" ]; then
    accounts_failure="the accounts figures were not read ($accounts_failure; the end of its error output is below)"
    case "$outcome" in
      outcome=failed*) outcome="$outcome; and $accounts_failure" ;;
      *) outcome="outcome=failed reason=$accounts_failure; the read itself: ${outcome#outcome=}" ;;
    esac
  fi
  # A worktree left behind blocks the next run, so it is a failure whatever
  # the read did; the read's own outcome stays in the entry.
  if [ "$removed" = no ]; then
    case "$outcome" in
      outcome=failed*) outcome="$outcome; and the run's worktree would not come off without --force: $worktree" ;;
      *) outcome="outcome=failed reason=the run's worktree would not come off without --force: $worktree; look inside it, then git worktree remove it; the read itself: ${outcome#outcome=}" ;;
    esac
    owes_notice=yes
  fi
  entry "$outcome"
  [ "$owes_notice" = no ] || log_detail "$detail"
  if [ -n "$accounts_failure" ]; then
    owes_notice=yes
    log_detail "$run/accounts-stderr"
  fi
  rm -rf "$run"
  [ "$owes_notice" = no ] || exit "$FAILED_AND_LOGGED"
  exit 0
}

# --- read-step: the reads themselves, inside the login shell -------------------

# with_limit <seconds> <command...>: runs it in a process group of its own and
# stops the whole group at the limit, with exit 124. TERM comes first, so the
# command's own cleanup (its temporary files) still runs.
with_limit() {
  python3 -I -B -c '
import os, signal, subprocess, sys
child = subprocess.Popen(sys.argv[2:], start_new_session=True)
try:
    status = child.wait(timeout=float(sys.argv[1]))
except subprocess.TimeoutExpired:
    for sig in (signal.SIGTERM, signal.SIGKILL):
        try:
            os.killpg(child.pid, sig)
            child.wait(timeout=10)
        except (ProcessLookupError, PermissionError, subprocess.TimeoutExpired):
            pass
    print("growth-read-job: stopped after %s seconds" % sys.argv[1], file=sys.stderr)
    sys.exit(124)
sys.exit(status if status >= 0 else 128 - status)
' "$@"
}

# redact <file>: replaces every secret this shell knows, any postgres URL, and
# the database's address, which the accounts script and psql print to stderr
# (`host H port P`, `connection to server at "H" (IP), port P`, `host name
# "H"`). Nothing prints a secret today; this keeps a future message from
# carrying one into the log.
redact() {
  local text name
  [ -f "$1" ] || return 0
  text="$(cat "$1")"
  for name in "${SECRET_NAMES[@]}"; do
    [ -z "${!name:-}" ] || text="${text//"${!name}"/[$name]}"
  done
  printf '%s\n' "$text" | LC_ALL=C sed -E \
    -e 's#postgres(ql)?://[^[:space:]]*#[postgres URL]#g' \
    -e 's#host [^ ]+ port [0-9]+#host [address]#g' \
    -e 's#server at "[^"]*"( \([^)]*\))?, port [0-9]+#server at [address]#g' \
    -e 's#host name "[^"]*"#host name [address]#g' >"$1"
}

# read_accounts <worktree> <out> <run> <repo>: the accounts totals for the
# scorecard. Leaves <run>/accounts-failure, one line saying why, when it did
# not get them; never ends the run.
read_accounts() {
  local worktree="$1" out="$2" run="$3" repo="$4" status
  [ -e "$out/accounts-snapshot-$(date -u +%Y-%m-%d)-totals.md" ] && return 0
  (
    cd "$repo" || exit 1
    unset VERCEL_API_KEY
    with_limit "$ACCOUNTS_LIMIT_SECONDS" \
      bash "$worktree/scripts/accounts-snapshot.sh" --production --totals-only \
      --expect-project "$RAILWAY_PROJECT" --out "$out"
  ) </dev/null >/dev/null 2>"$run/accounts-stderr"
  status=$?
  redact "$run/accounts-stderr"
  case "$status" in
    0) ;;
    124) echo "it was stopped after $ACCOUNTS_LIMIT_SECONDS seconds" >"$run/accounts-failure" ;;
    *) echo "it exited $status" >"$run/accounts-failure" ;;
  esac
}

cmd_read_step() {
  [ $# -eq 4 ] || exit 1
  local worktree="$1" out="$2" run="$3" repo="$4" status
  # First, because the growth read's scorecard uses the doc it writes.
  read_accounts "$worktree" "$out" "$run" "$repo"
  bash "$worktree/scripts/growth-read.sh" --out "$out" >"$run/stdout" 2>"$run/stderr"
  status=$?
  redact "$run/stdout"
  redact "$run/stderr"
  exit "$status"
}

case "${1:-}" in
  install) shift; cmd_install "$@" ;;
  status) shift; cmd_status "$@" ;;
  uninstall) shift; cmd_uninstall "$@" ;;
  fire) shift; umask 077; cmd_fire "$@" ;;
  read-step) shift; umask 077; cmd_read_step "$@" ;;
  -h|--help) usage ;;
  *) usage >&2; exit 1 ;;
esac
