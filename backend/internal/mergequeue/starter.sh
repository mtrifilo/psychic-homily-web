#!/bin/bash
#
# The installed half of the merge queue job: launchd runs this copy every 10
# minutes. "scripts/merge-queue.sh install" writes it into the queue's folder.
# It brings the job's own worktree to the latest origin/main, builds the queue
# there and runs it; everything else is in Go and changes by merge. It deletes
# nothing.
#
# THE FROZEN INTERFACE: an installed copy outlives every later merge, and only
# a reinstall replaces it. So these stay as they are, or keep working:
#   - the package backend/cmd/merge-queue and its command "run", which works on
#     the checkout it is started in and exits 0 unless something is broken;
#   - the name of the log, merge-queue.log.
#
# Usage: starter.sh <main checkout>
set -u
umask 077

job="$(cd "$(dirname "$0")" && pwd -P)" || exit 2
repo="$1"
# Only the last run's output is kept; what matters is in the log.
exec >"$job/last-output.log" 2>&1

# fail <reason>: one failure can be a lost connection. The first in a row is
# logged. The sixth, after an hour, is told, and then one a day.
fail() {
  local count
  count="$(cat "$job/failures" 2>/dev/null)"
  case "$count" in '' | *[!0-9]*) count=0 ;; esac
  count=$((count + 1))
  echo "$count" >"$job/failures"
  echo "$1"
  if [ "$count" -eq 1 ] || [ $((count % 144)) -eq 6 ]; then
    printf '%s run failed, %s in a row: %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$count" "$1" >>"$job/merge-queue.log"
  fi
  if [ $((count % 144)) -eq 6 ]; then
    osascript -e 'on run argv' -e 'display notification (item 1 of argv) with title "Merge queue"' -e 'end run' \
      "Nothing merges, because the job has failed $count times in a row. See $job/merge-queue.log"
  fi
  exit 1
}

# Long steps run in the background, because bash holds a trap back until a
# foreground child has ended. The queue closes a batch that is running before
# it ends.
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
stop() {
  trap '' TERM HUP INT
  if [ -n "$child" ]; then
    kill -TERM "$child" 2>/dev/null
    wait "$child" 2>/dev/null
  fi
  exit 143
}
trap stop TERM HUP INT

# Hooks and automatic maintenance stay off in a repository that others use.
quiet_git=(git -c core.hooksPath=/dev/null -c gc.auto=0 -c maintenance.auto=false)
export GIT_TERMINAL_PROMPT=0

# launchd starts no second run beside one that hangs, so a dead connection must
# end each fetch and push, also those of merge-batch.sh.
export GIT_SSH_COMMAND='ssh -o BatchMode=yes -o ConnectTimeout=20 -o ServerAliveInterval=15 -o ServerAliveCountMax=4'
export GIT_HTTP_LOW_SPEED_LIMIT=1 GIT_HTTP_LOW_SPEED_TIME=60

# The job keeps main under a ref of its own, and the empty refmap leaves
# refs/remotes/origin/main alone: git fails when two sessions move one ref.
run "${quiet_git[@]}" -C "$repo" fetch --quiet --no-tags --no-write-fetch-head --refmap= origin '+refs/heads/main:refs/merge-queue/main' \
  || fail "git fetch failed in $repo; nothing ran, so no stale code ran"
# Resolved here: the worktree can still belong to a checkout used before.
main="$("${quiet_git[@]}" -C "$repo" rev-parse --verify --quiet 'refs/merge-queue/main^{commit}')" || fail "origin/main does not resolve in $repo"

if [ -e "$job/source/.git" ]; then
  # Forced to restore files that an interrupted checkout left out.
  run "${quiet_git[@]}" -C "$job/source" checkout --quiet --force --detach "$main" \
    || fail "could not bring $job/source to origin/main; if this repeats, move that directory away and the next run makes a new one"
else
  # Forced only over a registration whose directory is gone.
  run "${quiet_git[@]}" -C "$repo" worktree add --quiet --force --detach "$job/source" "$main" || fail "could not make the worktree $job/source"
fi
cd "$job/source/backend" || fail "$job/source has no backend"
export GOTOOLCHAIN=local
# macOS has no timeout command. The alarm outlives the exec and ends go. A go
# that cannot start must fail as well, or the queue built last would run.
run /usr/bin/perl -e 'alarm shift; exec @ARGV; exit 127' 600 go build -o "$job/bin/merge-queue" ./cmd/merge-queue \
  || fail "the queue does not build at origin/main, or not within 10 minutes; $job/last-output.log has the errors"

caffeinate -i -w $$ &
run "$job/bin/merge-queue" run || fail "the queue ended with an error: $(tail -n 1 "$job/last-output.log")"
echo 0 >"$job/failures"
