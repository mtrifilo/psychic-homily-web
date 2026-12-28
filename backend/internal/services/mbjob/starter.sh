#!/bin/bash
#
# The installed half of the MusicBrainz copy job: launchd runs this copy once a
# day. "musicbrainz-copy-job install" writes it into the job's folder. It brings
# the job's own worktree to the latest origin/main, builds the job there and
# runs it; everything else is in Go and changes by merge. It deletes nothing and
# reads no credential. The Mac does not go to sleep by itself while it runs.
#
# THE FROZEN INTERFACE: an installed copy outlives every later merge, and only
# a reinstall replaces it. So these stay as they are, or keep working:
#   - the package backend/cmd/musicbrainz-copy-job, and
#     run --job DIR --repo DIR --out DIR --commit HEX [--reports];
#   - the name of the log and the form of its lines, which package mbjob states.
#
# Usage: starter.sh <main checkout> <directory of the log> [flags for the job]
set -u
umask 077

job="$(cd "$(dirname "$0")" && pwd -P)" || exit 2
repo="$1"
out="$2"
shift 2
log="$out/musicbrainz-copy-job.log"
started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
commit=-

entries() { grep -E '^[0-9TZ:-]+ commit=[^ ]+ outcome=' "$log" 2>/dev/null; }

notify() {
  osascript -e 'on run argv' -e 'display notification (item 1 of argv) with title "MusicBrainz copy"' -e 'end run' \
    "The job failed. See $log" >/dev/null 2>&1
}

# entry <outcome> <reason> writes a line as package mbjob does, and like it
# notifies only for the first failure in a row, or when that could not be told.
entry() {
  local previous line
  previous="$(entries | grep -Ev ' outcome=(skipped|interrupted)' | tail -n 1)"
  previous="${previous%% reason=*}"
  line="$started commit=$commit outcome=$1"
  case "$previous" in *' outcome=failed'*) line="$line previous=failed" ;; esac
  if [ "$1" = failed ]; then
    case "$previous" in
      *' notice=unposted'*) notify || line="$line notice=unposted" ;;
      *' outcome=failed'*) ;;
      *) notify || line="$line notice=unposted" ;;
    esac
  fi
  printf '%s reason=%s\n' "$line" "$2" >>"$log" || printf '%s reason=%s\n' "$line" "$2" >&2
}

fail() {
  entry failed "$1"
  exit 1
}

# Long steps run in the background, because bash holds a trap back until a
# foreground child has ended.
child=
run() {
  local status
  "$@" &
  child=$!
  wait "$child"
  status=$?
  child=
  return "$status"
}

# On a logout, a shutdown or a reinstall the job logs for itself, if it runs.
before=
stop() {
  trap '' TERM HUP INT
  if [ -n "$child" ]; then
    kill -TERM "$child" 2>/dev/null
    wait "$child" 2>/dev/null
  fi
  [ -n "$before" ] && [ "$(entries | wc -l)" -gt "$before" ] || entry interrupted "the run was stopped"
  exit 143
}
trap stop TERM HUP INT

# Hooks and automatic maintenance stay off in a repository that others use.
quiet_git=(git -c core.hooksPath=/dev/null -c gc.auto=0 -c maintenance.auto=false)
export GIT_TERMINAL_PROMPT=0

# launchd starts no second run beside one that hangs, so a dead connection must
# end the fetch.
export GIT_SSH_COMMAND='ssh -o BatchMode=yes -o ConnectTimeout=20 -o ServerAliveInterval=15 -o ServerAliveCountMax=4'
export GIT_HTTP_LOW_SPEED_LIMIT=1 GIT_HTTP_LOW_SPEED_TIME=60

# A run that came due during sleep starts on wake, often before the network.
tries=1
until run "${quiet_git[@]}" -C "$repo" fetch --quiet --no-tags --no-write-fetch-head origin '+refs/heads/main:refs/remotes/origin/main'; do
  [ "$tries" -lt 6 ] || fail "git fetch failed $tries times in $repo; nothing ran, so no stale code ran"
  tries=$((tries + 1))
  run sleep "${MUSICBRAINZ_JOB_FETCH_WAIT:-30}"
done
# Resolved here: the worktree can still belong to a checkout used before.
main="$("${quiet_git[@]}" -C "$repo" rev-parse --verify --quiet 'refs/remotes/origin/main^{commit}')" || fail "origin/main does not resolve in $repo"

if [ -e "$job/source/.git" ]; then
  # Forced to restore files that an interrupted checkout left out.
  run "${quiet_git[@]}" -C "$job/source" checkout --quiet --force --detach "$main" \
    || fail "could not bring $job/source to origin/main; if this repeats, move that directory away and the next run makes a new one"
else
  # Forced only over a registration whose directory is gone.
  run "${quiet_git[@]}" -C "$repo" worktree add --quiet --force --detach "$job/source" "$main" || fail "could not make the worktree $job/source"
fi
commit="${main:0:12}"
cd "$job/source/backend" || fail "$job/source has no backend"
export GOTOOLCHAIN=local
run go build -o "$job/bin/musicbrainz-copy-job" ./cmd/musicbrainz-copy-job \
  || fail "the job does not build at origin/main; $job/launchd-output.log has the errors"

caffeinate -i -w $$ &
before="$(entries | wc -l)"
run "$job/bin/musicbrainz-copy-job" run --job "$job" --repo "$repo" --out "$out" --commit "$commit" "$@"
status=$?
[ "$(entries | wc -l)" -gt "$before" ] || fail "the job ended without logging (exit $status); $job/launchd-output.log may say why"
exit "$status"
