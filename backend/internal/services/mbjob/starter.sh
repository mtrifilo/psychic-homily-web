#!/bin/bash
#
# The installed half of the MusicBrainz copy job: launchd runs this copy once a
# day. "musicbrainz-copy-job install" writes it into the job's folder, so a
# change here needs a reinstall. It brings the job's own worktree to the latest
# origin/main, builds the job there and becomes it; everything else is in Go
# and changes by merge. It deletes nothing and reads no credential. The Mac
# does not go to sleep by itself while the job runs.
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

# The line has the form that package mbjob writes, and like it this posts a
# notification only for the first failure in a row.
fail() {
  local previous
  previous="$(grep -E '^[0-9TZ:-]+ commit=[^ ]+ outcome=' "$log" 2>/dev/null | grep -v ' outcome=skipped' | tail -n 1)"
  printf '%s commit=- outcome=failed reason=%s\n' "$started" "$1" >>"$log" || printf '%s\n' "$1" >&2
  case "$previous" in
    *' outcome=failed'*) ;;
    *) osascript -e 'on run argv' -e 'display notification (item 1 of argv) with title "MusicBrainz copy"' -e 'end run' \
         "The job failed. See $log" >/dev/null 2>&1 ;;
  esac
  exit 1
}

# Hooks and automatic maintenance stay off in a repository that others use.
quiet_git() { GIT_TERMINAL_PROMPT=0 git -c core.hooksPath=/dev/null -c gc.auto=0 -c maintenance.auto=false "$@"; }

# launchd starts no second run beside one that hangs, so a dead connection must
# end the fetch.
export GIT_SSH_COMMAND='ssh -o BatchMode=yes -o ConnectTimeout=20 -o ServerAliveInterval=15 -o ServerAliveCountMax=4'
export GIT_HTTP_LOW_SPEED_LIMIT=1 GIT_HTTP_LOW_SPEED_TIME=60

# A run that came due during sleep starts on wake, often before the network.
tries=1
until quiet_git -C "$repo" fetch --quiet --no-tags --no-write-fetch-head origin '+refs/heads/main:refs/remotes/origin/main'; do
  [ "$tries" -lt 6 ] || fail "git fetch failed $tries times in $repo; nothing ran, so no stale code ran"
  tries=$((tries + 1))
  sleep "${MUSICBRAINZ_JOB_FETCH_WAIT:-30}"
done

if [ -e "$job/source/.git" ]; then
  # Forced to restore files that an interrupted checkout left out.
  quiet_git -C "$job/source" checkout --quiet --force --detach refs/remotes/origin/main \
    || fail "could not bring $job/source to origin/main; if this repeats, git -C '$repo' worktree remove --force '$job/source' makes the next run start it afresh"
else
  # Forced only over a registration whose directory is gone.
  quiet_git -C "$repo" worktree add --quiet --force --detach "$job/source" refs/remotes/origin/main || fail "could not make the worktree $job/source"
fi
cd "$job/source/backend" || fail "$job/source has no backend"
GOTOOLCHAIN=local go build -o "$job/bin/musicbrainz-copy-job" ./cmd/musicbrainz-copy-job || fail "the job does not build at origin/main"
caffeinate -i -w $$ &
exec "$job/bin/musicbrainz-copy-job" run --job "$job" --repo "$repo" --out "$out" "$@"
