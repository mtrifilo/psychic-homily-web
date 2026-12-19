#!/bin/bash
#
# Run the growth read weekly on this Mac, without anyone asking for it.
#
# WHY THIS EXISTS
# ---------------
# Vercel serves only a trailing window of analytics, so a week nobody captured
# in time is gone, and each read used to wait for someone to remember it. This
# installs a per-user LaunchAgent that runs scripts/growth-read.sh once a week
# and leaves a log entry for every run beside the records, with a desktop
# notification when a run fails.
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
# run after the merge; only a change to the bootstrap or to the schedule needs
# a reinstall. Nothing installed points into the repo's working tree or into
# any worktree.
#
# `fire` removes any worktree an earlier run of this job left behind (only
# detached worktrees under the job's own state directory, which nothing else
# uses), adds a detached worktree there at the fetched commit, runs
# scripts/growth-read.sh from it in the user's login shell with ~/.zshrc
# sourced (where VERCEL_API_KEY lives; the Search Console credential is the
# gcloud Application Default Credential in the home directory), removes the
# worktree with a plain `git worktree remove`, and logs the outcome.
#
# THE LOG
# -------
# <out-dir>/growth-read-job.log, one line per run:
#   <UTC start> commit=<12 hex> outcome=<wrote|already-exists|skipped|failed> ...
# A failure is followed by up to FAILURE_LINES lines of the read's own error
# output, indented, with control characters removed and VERCEL_API_KEY's value
# replaced. The log holds no environment and no credential.
#
#   wrote           the read was written; path= names it.
#   already-exists  this window's read was already there (a session ran it, or
#                   the job fired twice); nothing was written. Not a failure.
#   skipped         a live run held the lock.
#   failed          reason= says why; the notification was posted.
#
# Failures: a failed fetch (nothing runs, so no stale code runs), a missing or
# expired credential or a failing snapshot script (the read exits non-zero), a
# snapshot doc the read refused (it writes the read and exits 4), a worktree
# the job could not add or remove, and a run that still holds the lock after a
# day.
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
#   scripts/growth-read-job.sh status [--repo DIR]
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
# uninstall read the plist with plutil, or python3 where plutil is absent.
# `fire` and `read-step` are run by the bootstrap, not by hand.

set -u

LABEL="local.psychic-homily.growth-read"
LOG_NAME="growth-read-job.log"
FAILURE_LINES=15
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
  scripts/growth-read-job.sh status [--repo DIR]
  scripts/growth-read-job.sh uninstall [--repo DIR]

  --weekday DAY  mon..sun, or 0-7 (0 and 7 are Sunday). Default: thu.
  --time HH:MM   Local time of day, 24-hour. Default: 10:00.
  --repo DIR     The main checkout. Default: the one this script belongs to.
  --out DIR      Directory for the read, the snapshot docs and the log.
                 Default: docs/research in the main checkout.
USAGE
}

state_dir() { printf '%s\n' "$HOME/Library/Application Support/psychic-homily-growth-read"; }
plist_path() { printf '%s\n' "$HOME/Library/LaunchAgents/$LABEL.plist"; }
service_target() { printf 'gui/%s/%s\n' "$(id -u)" "$LABEL"; }
is_loaded() { launchctl print "$(service_target)" >/dev/null 2>&1; }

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
    main_checkout "$(dirname "${BASH_SOURCE[0]}")" || die "could not find the main checkout; pass --repo"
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

# A live run holds the lock; see the bootstrap.
run_in_progress() {
  local holder
  holder="$(readlink "$(state_dir)/lock" 2>/dev/null)" || return 1
  kill -0 "${holder%% *}" 2>/dev/null
}

# job_worktrees <repo> <state>: the worktrees this job created and has not
# removed. Provably the job's: detached, and under its own state directory,
# which nothing else writes. Prints "<path> <exists|missing>" per worktree.
job_worktrees() {
  local repo="$1" root="$2/worktrees" line path="" detached=0
  local -a found=()
  while IFS= read -r line; do
    case "$line" in
      "worktree "*) path="${line#worktree }"; detached=0 ;;
      detached) detached=1 ;;
      "")
        if [ "$detached" = 1 ]; then
          case "$path" in "$root"/*) found+=("$path") ;; esac
        fi
        path=""
        ;;
    esac
  done < <(quiet_git "$repo" worktree list --porcelain 2>/dev/null; echo)
  for path in ${found[@]+"${found[@]}"}; do
    if [ -d "$path" ]; then echo "$path exists"; else echo "$path missing"; fi
  done
}

# remove_job_worktrees <repo> <state>: plain `git worktree remove` of each,
# never --force. A registration whose directory is gone is left for git's own
# pruning. Prints each one it could not remove and returns non-zero then.
remove_job_worktrees() {
  local line path state stuck=0
  while IFS= read -r line; do
    path="${line% *}"
    state="${line##* }"
    [ "$state" = exists ] || continue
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

  local source_bootstrap state plist
  source_bootstrap="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/growth-read-job-bootstrap.sh"
  [ -f "$source_bootstrap" ] || die "the bootstrap is missing beside this script: $source_bootstrap"
  state="$(state_dir)"
  plist="$(plist_path)"
  run_in_progress && die "a run is in progress (the lock in $state is held); install again when it has finished"

  mkdir -p "$state" "$(dirname "$plist")" || die "could not create $state or $(dirname "$plist")"
  chmod 700 "$state"
  state="$(cd "$state" && pwd -P)"
  # Staged then renamed, so a half-written copy is never what launchd runs.
  cp "$source_bootstrap" "$state/bootstrap.sh.new" && chmod 700 "$state/bootstrap.sh.new" \
    && mv -f "$state/bootstrap.sh.new" "$state/bootstrap.sh" || die "could not write $state/bootstrap.sh"

  local path
  for path in "$state" "$repo" "$out"; do
    plain_path "$path" || die "this path holds a character the plist would need escaped (& < > or a control character): $path"
  done
  write_plist "$plist.new" "$state" "$repo" "$out" "$day" "$hour" "$minute" || die "could not write the plist"
  mv -f "$plist.new" "$plist" || die "could not write $plist"

  # Reloading is how launchd picks up a changed plist.
  if is_loaded; then
    launchctl bootout "$(service_target)" >/dev/null 2>&1 || die "could not unload the running definition of $LABEL"
  fi
  launchctl bootstrap "gui/$(id -u)" "$plist" || die "launchctl bootstrap failed for $plist"

  cat <<DONE
growth-read-job: installed.
  wrote $plist
  wrote $state/bootstrap.sh (a copy of $source_bootstrap)
  loaded $(service_target)
  runs $(weekday_name "$day") at $(printf '%02d:%02d' "$hour" "$minute") local time
  repo $repo
  log  $out/$LOG_NAME
DONE
}

# --- status ----------------------------------------------------------------

# plist_get <keypath>: one value from the installed plist, such as
# ProgramArguments.2 or StartCalendarInterval.Hour. plutil where it exists
# (macOS), python3's plistlib elsewhere.
plist_get() {
  if command -v plutil >/dev/null 2>&1; then
    plutil -extract "$1" raw -o - "$(plist_path)" 2>/dev/null
  else
    python3 - "$(plist_path)" "$1" <<'READ' 2>/dev/null
import plistlib, sys
with open(sys.argv[1], "rb") as handle:
    value = plistlib.load(handle)
for part in sys.argv[2].split("."):
    value = value[int(part)] if isinstance(value, list) else value[part]
print(value)
READ
  fi
}

cmd_status() {
  local repo_arg=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --repo) [ $# -ge 2 ] && [ -n "$2" ] || die "--repo requires a value"; repo_arg="$2"; shift 2 ;;
      -h|--help) usage; exit 0 ;;
      *) die "unknown argument for status: $1" ;;
    esac
  done
  local plist state repo out day hour minute
  plist="$(plist_path)"
  state="$(state_dir)"
  [ ! -d "$state" ] || state="$(cd "$state" && pwd -P)"
  if [ ! -f "$plist" ]; then
    echo "growth-read-job: not installed (no $plist)."
    is_loaded && echo "  but $(service_target) is loaded; run uninstall to unload it"
    return 0
  fi
  day="$(plist_get StartCalendarInterval.Weekday)" && hour="$(plist_get StartCalendarInterval.Hour)" \
    && minute="$(plist_get StartCalendarInterval.Minute)" && repo="$(plist_get ProgramArguments.2)" \
    && out="$(plist_get ProgramArguments.3)" || die "could not read $plist (it needs plutil or python3)"
  [ -z "$repo_arg" ] || repo="$repo_arg"

  echo "growth-read-job: installed at $plist"
  if is_loaded; then
    echo "  loaded: yes ($(service_target))"
    launchctl print "$(service_target)" 2>/dev/null \
      | grep -E '^[[:space:]]*(state|runs|last exit code) = ' | sed 's/^[[:space:]]*/  launchd: /'
  else
    echo "  loaded: NO; run install again to load it"
  fi
  echo "  schedule: $(weekday_name "$day") at $(printf '%02d:%02d' "$hour" "$minute") local time (launchd does not report the next firing)"
  echo "  repo: $repo"
  local source_bootstrap
  source_bootstrap="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/growth-read-job-bootstrap.sh"
  if [ ! -f "$state/bootstrap.sh" ]; then
    echo "  bootstrap: MISSING ($state/bootstrap.sh); run install again"
  elif [ -f "$source_bootstrap" ] && ! cmp -s "$source_bootstrap" "$state/bootstrap.sh"; then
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
    echo "  last entries:"
    tail -n 10 "$out/$LOG_NAME" | sed 's/^/    /'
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
  local plist state
  plist="$(plist_path)"
  state="$(state_dir)"
  if [ -z "$repo" ] && [ -f "$plist" ]; then
    repo="$(plist_get ProgramArguments.2)"
  fi
  repo="$(resolve_repo "$repo")" || exit 1

  if is_loaded; then
    launchctl bootout "$(service_target)" >/dev/null 2>&1 || die "could not unload $(service_target)"
    echo "growth-read-job: unloaded $(service_target)"
  fi
  if [ -e "$plist" ]; then
    rm -f "$plist" || die "could not remove $plist"
    echo "growth-read-job: removed $plist"
  fi
  [ -d "$state" ] || { echo "growth-read-job: nothing else to remove"; return 0; }
  state="$(cd "$state" && pwd -P)"

  local stuck
  stuck="$(remove_job_worktrees "$repo" "$state")"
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

cmd_fire() {
  [ $# -eq 6 ] || die "fire takes <repo> <out> <state> <commit> <started> <log>"
  local repo="$1" out="$2" state="$3" commit="$4" started="$5" log="$6"
  local short="${commit:0:12}" worktree run status

  entry() { printf '%s commit=%s %s\n' "$started" "$short" "$1" >>"$log"; }
  failed() {
    entry "outcome=failed reason=$1"
    exit "$FAILED_AND_LOGGED"
  }
  [ -d "$out" ] && [ -w "$out" ] || exit 1

  local stuck
  if ! stuck="$(remove_job_worktrees "$repo" "$state")"; then
    failed "a worktree left by an earlier run would not come off without --force: $(printf '%s' "$stuck" | tr '\n' ' '); look inside it, then git worktree remove it"
  fi

  mkdir -p "$state/worktrees" "$state/runs" || failed "could not create the job's directories in $state"
  worktree="$state/worktrees/run-$(date -u +%Y%m%dT%H%M%SZ)-$$"
  run="$state/runs/run-$$"
  rm -rf "$run"
  mkdir "$run" || failed "could not create $run"
  quiet_git "$repo" worktree add --detach --quiet "$worktree" "$commit" >/dev/null 2>&1 \
    || { rm -rf "$run"; failed "could not add a worktree at $short"; }

  # The login shell sets up the user's PATH and, through ~/.zshrc, the
  # credentials, exactly as a session gets them. Paths go in as arguments,
  # never into the command text.
  # shellcheck disable=SC2016
  zsh -lc 'source ~/.zshrc >/dev/null 2>&1; exec bash "$1" read-step "$2" "$3" "$4"' \
    zsh "$worktree/scripts/growth-read-job.sh" "$worktree" "$out" "$run" </dev/null >/dev/null 2>&1
  status=$?

  local removed="yes"
  quiet_git "$repo" worktree remove "$worktree" >/dev/null 2>&1 || removed="no"

  local path="" outcome
  [ -f "$run/stdout" ] && path="$(tail -n 1 "$run/stdout")"
  case "$path" in
    "$out"/growth-read-*.md) [ -f "$path" ] || path="" ;;
    *) path="" ;;
  esac

  if [ "$status" -eq 0 ] && [ -n "$path" ]; then
    outcome="outcome=wrote path=$path"
  elif [ "$status" -eq "$READ_EXISTS" ] && [ -n "$path" ]; then
    outcome="outcome=already-exists path=$path"
  elif [ "$status" -eq "$READ_REFUSED_A_DOC" ] && [ -n "$path" ]; then
    outcome="outcome=failed reason=the read was written but refused a snapshot doc; its reason is below and in the read path=$path"
  elif [ "$status" -eq 0 ] || [ "$status" -eq "$READ_EXISTS" ] || [ "$status" -eq "$READ_REFUSED_A_DOC" ]; then
    outcome="outcome=failed reason=the read exited $status without naming a read in $out"
  elif [ ! -f "$run/stderr" ]; then
    outcome="outcome=failed reason=the login shell did not start the read (exit $status)"
  else
    outcome="outcome=failed reason=the read exited $status; the end of its error output is below"
  fi
  if [ "$removed" = no ]; then
    outcome="$outcome; and the run's worktree would not come off without --force: $worktree"
  fi
  entry "$outcome"

  case "$outcome" in
    outcome=failed*)
      if [ -s "$run/stderr" ]; then
        tail -n "$FAILURE_LINES" "$run/stderr" | LC_ALL=C tr -d '\000-\010\013-\037\177' \
          | cut -c 1-300 | sed 's/^/    | /' >>"$log"
      fi
      rm -rf "$run"
      exit "$FAILED_AND_LOGGED"
      ;;
  esac
  rm -rf "$run"
  [ "$removed" = yes ] || exit "$FAILED_AND_LOGGED"
  exit 0
}

# --- read-step: the read itself, inside the login shell -----------------------

cmd_read_step() {
  [ $# -eq 3 ] || exit 1
  local worktree="$1" out="$2" run="$3" status file text
  bash "$worktree/scripts/growth-read.sh" --out "$out" >"$run/stdout" 2>"$run/stderr"
  status=$?
  # Nothing prints the key today; this keeps a future message from carrying it
  # into the log.
  if [ -n "${VERCEL_API_KEY:-}" ]; then
    for file in "$run/stdout" "$run/stderr"; do
      text="$(cat "$file")"
      printf '%s\n' "${text//"$VERCEL_API_KEY"/[VERCEL_API_KEY]}" >"$file"
    done
  fi
  exit "$status"
}

case "${1:-}" in
  install) shift; cmd_install "$@" ;;
  status) shift; cmd_status "$@" ;;
  uninstall) shift; cmd_uninstall "$@" ;;
  fire) shift; umask 077; cmd_fire "$@" ;;
  read-step) shift; umask 077; cmd_read_step "$@" ;;
  -h|--help) usage ;;
  "") usage >&2; exit 1 ;;
  *) usage >&2; exit 1 ;;
esac
