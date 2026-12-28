#!/usr/bin/env bash
# scripts/source-refresh-job_test.sh
#
# Self-test for scripts/source-refresh-job.sh and its bootstrap,
# scripts/source-refresh-job-bootstrap.sh. Everything happens under one
# mktemp -d standing in for the home directory and the repository: a bare
# "origin", a seed clone that pushes to it, and a "main checkout" cloned from
# it whose working tree is stale and dirty, with a local branch and a stash
# entry. Stub launchctl, osascript, zsh and bun come first on PATH (the zsh
# stub runs its -c command under bash, so ~/.zshrc is sourced the same way;
# the bun stub runs `bun run <file>` as a bash script), and origin's
# cli/src/entry.ts is a stub ph whose behaviour a control file picks, printing
# the invented reports in scripts/testdata/source-refresh-job/. Runs start the
# installed bootstrap from a bare environment, as launchd does. Nothing here
# uses the network, production, stage or a real credential: the home
# directory's ph config is an invented one, and the test checks that its
# token reaches nothing.
#
# Cases: install writes a valid plist for Monday and Thursday at the chosen
# time, the bootstrap copy and nothing secret, creates the default output
# directory, and loads it; install twice equals once; bad options, a
# linked-worktree repo or output directory, a missing output directory and a
# repo without docs/research are refused, as is install during a run; a run
# with changed and failed sources is a quiet success that runs origin/main's
# ph from a throwaway worktree (bun install first, then the exact command,
# with ~/.zshrc sourced), writes the raw JSON and a summary naming the changed
# and failed sources with their reasons and the share, with control
# characters removed, and logs one entry with the counts; an all-unchanged
# run, an empty one (share "-"), one that uses every one of its N (a note) and
# one a source short of it (no note) are quiet successes, as is a changed
# source compared by content hash; feed text loses the C1, bidi and
# zero-width characters the CLI escapes; a finished
# report with an odd exit status fails but keeps its report; a report that
# cannot be written and a step that runs past its time limit (the CLI stopped
# with it) each fail; an errored source, a refused run, a CLI crash, output
# that is not exactly one JSON report, a finished report with an exit status
# other than 0 or 1, a failed bun install, bun missing, a login shell that
# does not start the step, a failed fetch, a job at origin/main that crashes
# or is missing, a hung run and a foreign lock each log and notify exactly
# once, with the fixed sentence, as do a repo that is not a checkout or has no
# origin, a bootstrap run from inside a work tree, a job that logs and then
# dies (no second entry), and a run stopped by a signal during the fetch
# retries or the CLI (it stops at once, the CLI with it, and logs one entry);
# a second concurrent run does not start; a stale lock is taken over, also
# when its pid now belongs to another process, but not while another run
# holds the takeover guard, and an old guard left by a dead run is cleared; a leftover worktree of the
# job's is removed, one that will not come off is reported and left, and
# worktrees that are not the job's (another name, or on a branch) are never
# touched; a run whose worktree will not come off fails and keeps its counts;
# the current job runs through a frozen copy of the first bootstrap, which
# also finds the real fire's entry by its prefix when the job then dies (no
# second entry, a notice only for a failed one)
# (scripts/testdata/source-refresh-job/, checksummed, since old installs run
# it) that still names this job; the main checkout's working tree, index,
# branches, stash and tags are unchanged by every run, and no FETCH_HEAD is
# written; every entry carries the share field; status reports the loaded
# state, the schedule, the last entries and a bootstrap that differs or is
# missing; uninstall refuses during a run, unloads even when the repo is
# gone, leaves the home directory as it was before install, and twice equals
# once.
#
# Runs in CI (Migration Lint) and locally:
#   bash scripts/source-refresh-job_test.sh
#
# Needs bash, git, jq and python3. No macOS tool is required: where plutil is
# absent (Linux) a stand-in built on python3's plistlib takes its place. It
# touches nothing outside its own mktemp -d and needs no network and no
# credential.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
JOB_SCRIPT="$SCRIPT_DIR/source-refresh-job.sh"
BOOTSTRAP_SOURCE="$SCRIPT_DIR/source-refresh-job-bootstrap.sh"
FIXTURES="$SCRIPT_DIR/testdata/source-refresh-job"

command -v jq >/dev/null 2>&1 || { echo "source-refresh-job_test: jq is required"; exit 1; }

TMP="$(cd "$(mktemp -d)" && pwd -P)" || exit 1
[ -d "$TMP" ] || exit 1
BACKGROUND=()
cleanup() {
  local pid
  for pid in ${BACKGROUND[@]+"${BACKGROUND[@]}"}; do kill "$pid" 2>/dev/null; done
  rm -rf "$TMP"
}
trap cleanup EXIT

FAILURES=0
CASE=""

fail() {
  FAILURES=$((FAILURES + 1))
  echo "FAIL [$CASE]: $*"
}

export GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_NOSYSTEM=1
export HOME="$TMP/home"
export TMPDIR="$TMP/tmpdir"
mkdir -p "$HOME/Library/LaunchAgents" "$HOME/Library/Application Support" "$TMPDIR"

TOKEN="stub-token-Zq7x-not-real"
ENV_MARKER="stub-env-marker-Qx9"
JOB_PATH="/usr/bin:/bin:/usr/sbin:/sbin"
LABEL="local.psychic-homily.source-refresh"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
STATE="$HOME/Library/Application Support/psychic-homily-source-refresh"
CONTROL="$TMP/control"
LAUNCHCTL_LOG="$TMP/launchctl.log"
NOTIFY_LOG="$TMP/notify.log"
LOADED_MARK="$TMP/loaded"
NOC="checked=- unchanged=- changed=- failed=- errors=- share=-"
# The job's STALE_SOURCES, stated here rather than read from the job so that a
# change to it fails the exact-command check.
STALE_N=500
mkdir -p "$CONTROL"
: >"$LAUNCHCTL_LOG"
: >"$NOTIFY_LOG"

# An invented ph config, so the test can show its token reaches nothing.
mkdir -p "$HOME/.psychic-homily"
printf '{"environments":{"production":{"url":"https://invalid.example","token":"%s"}}}\n' "$TOKEN" \
  >"$HOME/.psychic-homily/config.json"
# ~/.zshrc exports a marker, so a run shows the CLI got the sourced shell and
# the log shows no environment reached it.
printf "export STUB_ENV_MARKER='%s'\n" "$ENV_MARKER" >"$HOME/.zshrc"

# --- Stubs ---------------------------------------------------------------------
# Paths are written into the stubs, because a run starts from an empty
# environment.

BIN="$TMP/bin"
mkdir -p "$BIN"
cat >"$BIN/launchctl" <<STUB
#!/usr/bin/env bash
echo "launchctl \$*" >>"$LAUNCHCTL_LOG"
case "\$1" in
  print)
    [ -e "$LOADED_MARK" ] || exit 113
    printf '%s = {\n\tstate = not running\n\truns = 2\n\tlast exit code = 0\n}\n' "\$2" ;;
  bootstrap) touch "$LOADED_MARK" ;;
  bootout) [ -e "$LOADED_MARK" ] || exit 3; rm -f "$LOADED_MARK" ;;
  *) exit 64 ;;
esac
STUB
cat >"$BIN/osascript" <<STUB
#!/usr/bin/env bash
# One line per call: the arguments, separated by " ¦ ".
out=""
for arg in "\$@"; do out="\$out\$arg ¦ "; done
printf '%s\n' "\$out" >>"$NOTIFY_LOG"
STUB
cat >"$BIN/zsh" <<STUB
#!/usr/bin/env bash
# Stands in for \`zsh -lc COMMAND NAME ARGS...\`; $CONTROL/zsh-broken makes the
# login shell fail before it runs anything.
if [ -e "$CONTROL/zsh-broken" ]; then echo "stub zsh: a broken login profile" >&2; exit 1; fi
# $CONTROL/zsh-hangs makes the login profile wait forever, as on a prompt.
if [ -e "$CONTROL/zsh-hangs" ]; then
  echo "stub zsh: the profile is waiting on a prompt" >&2
  echo \$\$ >"$CONTROL/zsh-pid"
  while :; do sleep 0.1; done
fi
[ "\$1" = "-lc" ] || { echo "stub zsh: unexpected arguments: \$*" >&2; exit 9; }
command="\$2"
shift 2
exec bash -c "\$command" "\$@"
STUB
cat >"$BIN/bun" <<STUB
#!/usr/bin/env bash
# Stands in for bun: \`install --frozen-lockfile --production --ignore-scripts\` leaves an ignored
# node_modules, as the real one does, and \`run <file> ARGS...\` runs the file
# (the stub ph) under bash.
control="$CONTROL"
if [ -e "\$control/bun-missing" ]; then echo "bash: bun: command not found" >&2; exit 127; fi
case "\$1" in
  install)
    echo "install \$2 \$3 \$4 cwd=\$PWD" >>"\$control/bun-calls"
    [ "\$*" = "install --frozen-lockfile --production --ignore-scripts" ] || exit 64
    if [ -e "\$control/install-fails" ]; then echo "error: lockfile had changes, but lockfile is frozen" >&2; exit 1; fi
    if [ -e "\$control/install-hangs" ]; then
      echo "stub bun: resolving packages" >&2
      echo \$\$ >"\$control/install-pid"
      while :; do sleep 0.1; done
    fi
    mkdir -p node_modules/.stub-package && touch node_modules/.stub-package/index.js
    ;;
  run)
    echo "run \$2 cwd=\$PWD" >>"\$control/bun-calls"
    file="\$2"
    shift 2
    exec bash "\$file" "\$@" ;;
  *) exit 64 ;;
esac
STUB
# plutil is macOS-only; elsewhere a plistlib stand-in answers the three forms
# the job and this test use.
if ! command -v plutil >/dev/null 2>&1; then
  cat >"$BIN/plutil" <<'STUB'
#!/usr/bin/env python3
import json, plistlib, sys
args = sys.argv[1:]
if args[:1] == ["-extract"] and args[2:5] == ["raw", "-o", "-"] and len(args) == 6:
    try:
        value = plistlib.load(open(args[5], "rb"))
        for part in args[1].split("."):
            value = value[int(part)] if isinstance(value, list) else value[part]
    except Exception:
        sys.exit(1)
    print(value)
elif args[:4] == ["-convert", "json", "-o", "-"] and len(args) == 5:
    print(json.dumps(plistlib.load(open(args[4], "rb"))))
elif args[:1] == ["-lint"] and len(args) == 2:
    plistlib.load(open(args[1], "rb"))
else:
    sys.exit("stub plutil: unexpected arguments: " + " ".join(args))
STUB
  chmod +x "$BIN/plutil"
fi
cat >"$BIN/mv" <<STUB
#!/usr/bin/env bash
# $CONTROL/mv-fails makes a move onto a markdown report fail.
if [ -e "$CONTROL/mv-fails" ]; then
  for arg in "\$@"; do case "\$arg" in *.md) echo "stub mv: refused" >&2; exit 1 ;; esac; done
fi
exec /bin/mv "\$@"
STUB
chmod +x "$BIN/launchctl" "$BIN/osascript" "$BIN/zsh" "$BIN/bun" "$BIN/mv"
export PATH="$BIN:$PATH"
[ "$(command -v launchctl)" = "$BIN/launchctl" ] || { echo "the launchctl stub is not first on PATH"; exit 1; }
[ "$(command -v osascript)" = "$BIN/osascript" ] || { echo "the osascript stub is not first on PATH"; exit 1; }

# Reports the stub ph prints that are built here rather than kept as files.
jq '.sources |= map(select(.entity_id == 901)) | .no_adapter = [] | .summary = {sources: 1, unchanged: 1, changed: 0, failed: 0, errors: 0, no_adapter: 0}' \
  "$FIXTURES/report-mixed.json" >"$CONTROL/report-unchanged.json"
jq '.sources = [] | .summary = {sources: 0, unchanged: 0, changed: 0, failed: 0, errors: 0, no_adapter: 3}' \
  "$FIXTURES/report-mixed.json" >"$CONTROL/report-empty.json"
# full checks every one of the run's N sources; short-of-full checks one fewer.
full_report() {
  jq --argjson n "$1" '.sources[0] as $one | .sources = [range($n) as $i | $one | .entity_id = 1000 + $i] | .no_adapter = []
      | .summary = {sources: $n, unchanged: $n, changed: 0, failed: 0, errors: 0, no_adapter: 0}' \
    "$FIXTURES/report-mixed.json"
}
full_report "$STALE_N" >"$CONTROL/report-full.json"
full_report "$((STALE_N - 1))" >"$CONTROL/report-short-of-full.json"
jq '.sources[2].compared_with = "content hash" | .sources[2].event_changes = null' \
  "$FIXTURES/report-mixed.json" >"$CONTROL/report-hash.json"
# C1 CSI, a right-to-left override and a zero-width space, built from code
# points so this file holds none of them.
jq '.sources[3].venue_name = "Spoof" + ([155] | implode) + "Bar" + ([8238] | implode)
    | .sources[3].reason = "a reason" + ([8203] | implode) + " with a `tick`"' \
  "$FIXTURES/report-mixed.json" >"$CONTROL/report-spoof.json"

# --- Repositories ----------------------------------------------------------------

ORIGIN="$TMP/origin.git"
SEED="$TMP/seed"
MAIN="$TMP/main"
OUT="$MAIN/docs/research/source-refresh"
LOG="$OUT/source-refresh-job.log"

sg() { git -C "$SEED" -c user.name=t -c user.email=t@example.invalid "$@" >/dev/null 2>&1; }
mg() { git -C "$MAIN" -c user.name=t -c user.email=t@example.invalid "$@" >/dev/null 2>&1; }

# The stub ph: reports how it was run, then behaves as $CONTROL/mode says.
write_stub_ph() {
  cat >"$1" <<STUB
#!/usr/bin/env bash
control="$CONTROL"
fixtures="$FIXTURES"
echo run >>"\$control/ph-calls"
{
  echo "head=\$(git -C "\$(dirname "\$0")" rev-parse HEAD)"
  echo "cwd=\$PWD"
  echo "args=\$*"
  echo "marker=\${STUB_ENV_MARKER:-unset}"
} >"\$control/last-ph"
case "\$(cat "\$control/mode")" in
  mixed) cat "\$fixtures/report-mixed.json"; echo "ph: a warning on stderr" >&2; exit 1 ;;
  unchanged) cat "\$control/report-unchanged.json" ;;
  empty) cat "\$control/report-empty.json" ;;
  full) cat "\$control/report-full.json" ;;
  short-of-full) cat "\$control/report-short-of-full.json" ;;
  hash) cat "\$control/report-hash.json"; exit 1 ;;
  spoof) cat "\$control/report-spoof.json"; exit 1 ;;
  hang)
    echo \$\$ >"\$control/ph-pid"
    touch "\$control/slow-started"
    while [ ! -e "\$control/release" ]; do sleep 0.1; done
    touch "\$control/slow-finished" ;;
  errors) cat "\$fixtures/report-errors.json"; exit 1 ;;
  refused) cat "\$fixtures/report-refused.json"; exit 1 ;;
  crash) printf 'TypeError: invented crash \033]0;retitled\007\n    at stub (entry.ts:1)\n' >&2; exit 1 ;;
  garbage) echo "not json" ;;
  two-docs) cat "\$fixtures/report-mixed.json" "\$fixtures/report-mixed.json"; exit 1 ;;
  exit2) cat "\$fixtures/report-mixed.json"; echo "ph: exiting 2" >&2; exit 2 ;;
  slow)
    echo \$\$ >"\$control/ph-pid"
    touch "\$control/slow-started"
    while [ ! -e "\$control/release" ]; do sleep 0.1; done
    touch "\$control/slow-finished"
    cat "\$control/report-unchanged.json" ;;
  litter) cat "\$control/report-unchanged.json"; touch "\$(dirname "\$0")/../../litter" ;;
  *) exit 65 ;;
esac
STUB
}

git init -q --bare -b main "$ORIGIN"
git init -q -b main "$SEED"
mkdir -p "$SEED/scripts" "$SEED/cli/src"
printf 'docs/\n' >"$SEED/.gitignore"
printf 'node_modules/\n' >"$SEED/cli/.gitignore"
printf 'tracked\n' >"$SEED/README"
printf '{"name":"ph","private":true}\n' >"$SEED/cli/package.json"
printf '{"lockfileVersion":1}\n' >"$SEED/cli/bun.lock"
cp "$JOB_SCRIPT" "$SEED/scripts/source-refresh-job.sh"
write_stub_ph "$SEED/cli/src/entry.ts"
sg add -A
sg commit -q -m one
sg remote add origin "$ORIGIN"
sg push -q origin main

git clone -q "$ORIGIN" "$MAIN" || { echo "could not clone the main checkout"; exit 1; }
mkdir -p "$MAIN/docs/research"
mg branch owner-branch
printf 'stashed\n' >>"$MAIN/README"
mg stash push -m owner-stash
printf 'dirty\n' >>"$MAIN/README"
printf 'untracked\n' >"$MAIN/owner-notes.txt"
printf 'staged\n' >"$MAIN/staged.txt"
mg add staged.txt

# origin/main moves past the main checkout, so a run that used the working
# tree would run the old commit.
printf 'two\n' >"$SEED/two"
sg add two
sg commit -q -m two
sg push -q origin main
COMMIT_TWO="$(git -C "$SEED" rev-parse HEAD)"
# A tag on origin's main: the job's fetch must not bring it in.
sg tag prod-2026-12-01.1
sg push -q origin prod-2026-12-01.1

# A worktree that is not the job's: other sessions keep many.
FOREIGN="$TMP/foreign-worktree"
mg worktree add --detach "$FOREIGN"

main_state() {
  git -C "$MAIN" status --porcelain=v1 --untracked-files=all
  git -C "$MAIN" rev-parse HEAD
  git -C "$MAIN" for-each-ref --format='%(refname) %(objectname)' refs/heads refs/stash
  git -C "$MAIN" stash list
  git -C "$MAIN" tag -l
  [ -e "$MAIN/.git/FETCH_HEAD" ] && echo "FETCH_HEAD written"
  git -C "$MAIN" ls-files -s | cksum
  cksum <"$MAIN/README"
}
MAIN_BEFORE="$(main_state)"

# --- Helpers -------------------------------------------------------------------

run_job() {
  # The installed bootstrap, from a bare environment, as launchd starts it.
  # SOURCE_REFRESH_JOB_FETCH_WAIT=0 keeps the fetch retries from sleeping.
  env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
    GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 SOURCE_REFRESH_JOB_FETCH_WAIT=0 \
    /bin/bash "$STATE/bootstrap.sh" "$MAIN" "$OUT" >"$TMP/bootstrap.out" 2>&1
}

begin() {
  # begin <case> <mode>: mark the log and the notifications, set the mode,
  # and clear the reports so a run's own can be told apart.
  CASE="$1"
  echo "$2" >"$CONTROL/mode"
  LOG_MARK=0
  [ -f "$LOG" ] && LOG_MARK="$(wc -l <"$LOG" | tr -d ' ')"
  NOTIFY_MARK="$(wc -l <"$NOTIFY_LOG" | tr -d ' ')"
  rm -f "$CONTROL/last-ph" "$CONTROL/ph-calls" "$CONTROL/bun-calls"
  rm -f "$OUT"/source-refresh-*.md "$OUT"/source-refresh-*.json
}

collect() {
  NEW_LOG="$(tail -n +"$((LOG_MARK + 1))" "$LOG" 2>/dev/null)"
  NEW_NOTIFY="$(tail -n +"$((NOTIFY_MARK + 1))" "$NOTIFY_LOG")"
}

finish() {
  run_job
  STATUS=$?
  # The bootstrap's own output goes to the LaunchAgent's file, which nobody
  # reads; everything a run has to say belongs in the log.
  [ -s "$TMP/bootstrap.out" ] && fail "the bootstrap printed: $(cat "$TMP/bootstrap.out")"
  collect
}

expect_status() {
  [ "$STATUS" -eq "$1" ] || fail "expected exit $1, got $STATUS; bootstrap output: $(cat "$TMP/bootstrap.out")"
}

expect_entry() {
  # expect_entry <regex>: the run's one entry line matches
  local first
  first="$(printf '%s\n' "$NEW_LOG" | grep -v '^    | ' | grep -v ' note: ' | head -n 1)"
  printf '%s\n' "$first" | grep -Eq -- "^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z $1\$" \
    || fail "expected the log entry to match: $1
got:
$NEW_LOG"
  [ "$(printf '%s\n' "$NEW_LOG" | grep -v '^    | ' | grep -vc ' note: ')" -eq 1 ] \
    || fail "expected exactly one entry for the run, got:
$NEW_LOG"
  printf '%s\n' "$first" | grep -Eq ' share=([0-9]\.[0-9]{2}|-)( |$)' || fail "the entry has no share field: $first"
}

expect_log_text() {
  printf '%s\n' "$NEW_LOG" | grep -Fq -- "$1" || fail "expected the log to contain: $1; got: $NEW_LOG"
}

expect_no_log_text() {
  printf '%s\n' "$NEW_LOG" | grep -Fq -- "$1" && fail "expected the log not to contain: $1; got: $NEW_LOG"
}

expect_quiet() {
  [ -z "$NEW_NOTIFY" ] || fail "expected no notification, got: $NEW_NOTIFY"
}

expect_one_notification() {
  local lines
  lines="$(printf '%s' "$NEW_NOTIFY" | grep -c .)"
  [ "$lines" -eq 1 ] || fail "expected one notification, got $lines: $NEW_NOTIFY"
  printf '%s\n' "$NEW_NOTIFY" | grep -Fq "display notification (item 1 of argv) with title \"Psychic Homily source refresh\" ¦ -e ¦ end run ¦ The scheduled source refresh failed. See $LOG ¦ " \
    || fail "expected the fixed sentence naming the log, got: $NEW_NOTIFY"
}

expect_no_ph() {
  [ ! -e "$CONTROL/ph-calls" ] || fail "expected ph not to run"
}

expect_no_report() {
  local left
  left="$(ls "$OUT"/source-refresh-*.md "$OUT"/source-refresh-*.json 2>/dev/null)"
  [ -z "$left" ] || fail "expected no report, found: $left"
}

# report_of_entry: the report= path of the run's entry.
report_of_entry() {
  printf '%s\n' "$NEW_LOG" | grep -v '^    | ' | grep -v ' note: ' | head -n 1 | sed -n 's/.* report=\([^ ]*\.md\).*/\1/p'
}

expect_report_text() {
  grep -Fq -- "$1" "$REPORT" 2>/dev/null || fail "expected the report to contain: $1
got:
$(cat "$REPORT" 2>/dev/null)"
}

expect_gone() {
  # expect_gone <pid> <what>: the process has exited (not merely stopped).
  [ -n "$1" ] || { fail "no pid was recorded for $2"; return; }
  ps -p "$1" >/dev/null 2>&1 || return 0
  fail "$2 (pid $1) is still there, state $(ps -o stat= -p "$1")"
  kill -KILL "$1" 2>/dev/null
}

expect_clean_after_run() {
  local listed
  listed="$(git -C "$MAIN" worktree list --porcelain | grep '^worktree ')"
  printf '%s\n' "$listed" | grep -Fq "worktree $STATE/" && fail "a job worktree is still registered: $listed"
  printf '%s\n' "$listed" | grep -Fxq "worktree $FOREIGN" || fail "the foreign worktree is gone"
  [ -e "$STATE/lock" ] || [ -L "$STATE/lock" ] && fail "the run lock was left behind"
  [ -e "$STATE/job.sh" ] && fail "the extracted job script was left behind"
  [ -z "$(ls -A "$STATE/runs" 2>/dev/null)" ] || fail "a run directory was left behind"
  [ -z "$(ls -A "$STATE/worktrees" 2>/dev/null)" ] || fail "a worktree directory was left behind: $(ls -A "$STATE/worktrees")"
  [ "$(main_state)" = "$MAIN_BEFORE" ] || fail "the main checkout changed:$(diff <(printf '%s\n' "$MAIN_BEFORE") <(main_state))"
}

expect_no_secret_anywhere() {
  if grep -rFq -- "$TOKEN" "$OUT" "$STATE" "$NOTIFY_LOG" "$PLIST" 2>/dev/null; then
    fail "the ph token reached the log, a report, the state directory, a notification or the plist"
  fi
  if grep -rFq -- "$ENV_MARKER" "$OUT" "$STATE" "$NOTIFY_LOG" "$PLIST" 2>/dev/null; then
    fail "the login shell's environment reached the log, a report, the state directory or the plist"
  fi
}

plist_check() {
  # plist_check <hour> <minute>
  plutil -convert json -o - "$PLIST" >"$TMP/plist.json" || { echo "the plist does not parse"; return; }
  python3 - "$TMP/plist.json" "$STATE" "$MAIN" "$OUT" "$JOB_PATH" "$LABEL" "$@" <<'PY'
import json, sys
path, state, repo, out, job_path, label, hour, minute = sys.argv[1:9]
with open(path) as handle:
    job = json.load(handle)
problems = []
def want(key, value):
    if job.get(key) != value:
        problems.append(f"{key} is {job.get(key)!r}, expected {value!r}")
want("Label", label)
want("ProgramArguments", ["/bin/bash", state + "/bootstrap.sh", repo, out])
want("StartCalendarInterval", [{"Weekday": day, "Hour": int(hour), "Minute": int(minute)} for day in (1, 4)])
want("EnvironmentVariables", {"PATH": job_path})
want("RunAtLoad", False)
extra = set(job) - {"Label", "ProgramArguments", "StartCalendarInterval", "EnvironmentVariables",
                    "StandardOutPath", "StandardErrorPath", "ProcessType", "RunAtLoad"}
if extra:
    problems.append(f"unexpected keys {sorted(extra)}")
for key in ("StandardOutPath", "StandardErrorPath"):
    if not job.get(key, "").startswith(state + "/"):
        problems.append(f"{key} is outside the state directory")
print("\n".join(problems))
PY
}

home_listing() { (cd "$HOME" && find . | LC_ALL=C sort); }

# ---------------------------------------------------------------- install

HOME_BEFORE_INSTALL="$(home_listing)"

CASE="install with the defaults"
out_text="$(bash "$JOB_SCRIPT" install --repo "$MAIN" 2>&1)"
status=$?
[ "$status" -eq 0 ] || fail "install failed ($status): $out_text"
[ -d "$OUT" ] || fail "install did not create the default output directory $OUT"
problems="$(plist_check 8 0)"
[ -z "$problems" ] || fail "plist: $problems"
plutil -lint "$PLIST" >/dev/null || fail "plutil -lint rejects the plist"
cmp -s "$BOOTSTRAP_SOURCE" "$STATE/bootstrap.sh" || fail "the installed bootstrap is not a copy of the repo's"
grep -Fq "psychic-homily/config" "$PLIST" && fail "the plist mentions the ph config"
expect_no_secret_anywhere
printf '%s\n' "$out_text" | grep -Fxq "  wrote $PLIST" || fail "install did not say it wrote the plist: $out_text"
printf '%s\n' "$out_text" | grep -Fq "  wrote $STATE/bootstrap.sh" || fail "install did not say it wrote the bootstrap: $out_text"
printf '%s\n' "$out_text" | grep -Fq "runs Monday and Thursday at 08:00 local time" || fail "install did not state the schedule: $out_text"
grep -Fxq "launchctl bootstrap gui/$(id -u) $PLIST" "$LAUNCHCTL_LOG" || fail "install did not bootstrap the plist: $(cat "$LAUNCHCTL_LOG")"

CASE="install twice is the same as once"
listing_once="$(home_listing)"
plist_once="$(cksum <"$PLIST")"
: >"$LAUNCHCTL_LOG"
bash "$JOB_SCRIPT" install --repo "$MAIN" >/dev/null 2>&1 || fail "the second install failed"
[ "$(home_listing)" = "$listing_once" ] || fail "the second install changed the files"
[ "$(cksum <"$PLIST")" = "$plist_once" ] || fail "the second install changed the plist"
[ "$(cat "$LAUNCHCTL_LOG")" = "launchctl print gui/$(id -u)/$LABEL
launchctl bootout gui/$(id -u)/$LABEL
launchctl bootstrap gui/$(id -u) $PLIST" ] || fail "expected a reload, got: $(cat "$LAUNCHCTL_LOG")"

CASE="install with another time"
bash "$JOB_SCRIPT" install --repo "$MAIN" --time 07:05 >/dev/null 2>&1 || fail "install failed"
problems="$(plist_check 7 5)"
[ -z "$problems" ] || fail "plist: $problems"
bash "$JOB_SCRIPT" install --repo "$MAIN" --time 23:59 --out "$OUT" >/dev/null 2>&1 || fail "install failed"
problems="$(plist_check 23 59)"
[ -z "$problems" ] || fail "plist: $problems"

for bad in "--time 24:00" "--time 7:5" "--time 10" "--time" "--weekday mon"; do
  CASE="install refuses $bad"
  plist_sum="$(cksum <"$PLIST")"
  # shellcheck disable=SC2086 # each case is an option and its value
  bash "$JOB_SCRIPT" install --repo "$MAIN" $bad >/dev/null 2>&1 && fail "expected a refusal"
  [ "$(cksum <"$PLIST")" = "$plist_sum" ] || fail "a refused install changed the plist"
done

CASE="install refuses a linked worktree as the repo"
bash "$JOB_SCRIPT" install --repo "$FOREIGN" >"$TMP/out" 2>&1 && fail "expected a refusal"
grep -Fq "linked worktree" "$TMP/out" || fail "expected the reason, got: $(cat "$TMP/out")"

CASE="install refuses an output directory inside a linked worktree"
mkdir -p "$FOREIGN/docs/research"
bash "$JOB_SCRIPT" install --repo "$MAIN" --out "$FOREIGN/docs/research" >"$TMP/out" 2>&1 && fail "expected a refusal"
grep -Fq "inside a linked worktree" "$TMP/out" || fail "expected the reason, got: $(cat "$TMP/out")"
rm -rf "$FOREIGN/docs"

CASE="install refuses a missing output directory"
bash "$JOB_SCRIPT" install --repo "$MAIN" --out "$TMP/nowhere" >/dev/null 2>&1 && fail "expected a refusal"
[ -e "$TMP/nowhere" ] && fail "a refused install created the directory"

CASE="install refuses a repo without docs/research for the default output directory"
BARE_CLONE="$TMP/bare-clone"
git clone -q "$ORIGIN" "$BARE_CLONE"
bash "$JOB_SCRIPT" install --repo "$BARE_CLONE" >"$TMP/out" 2>&1 && fail "expected a refusal"
grep -Fq "docs/research does not exist" "$TMP/out" || fail "expected the reason, got: $(cat "$TMP/out")"
[ -e "$BARE_CLONE/docs" ] && fail "a refused install created docs/"
rm -rf "$BARE_CLONE"

CASE="install with the defaults again"
bash "$JOB_SCRIPT" install --repo "$MAIN" >/dev/null 2>&1 || fail "install failed"
problems="$(plist_check 8 0)"
[ -z "$problems" ] || fail "plist: $problems"

# ---------------------------------------------------------------- runs

C2="${COMMIT_TWO:0:12}"
# U+FFFD, which stands in for each control character in feed text.
FFFD="$(printf '\357\277\275')"
REPORT_RE="$OUT/source-refresh-[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{6}Z\\.md"

begin "changed and failed sources are a quiet success with a report" mixed
finish
expect_status 0
expect_entry "commit=$C2 outcome=checked checked=4 unchanged=2 changed=1 failed=1 errors=0 share=0\\.50 report=$REPORT_RE"
expect_quiet
REPORT="$(report_of_entry)"
[ -f "$REPORT" ] || fail "the report named in the entry is missing: $REPORT"
cmp -s "${REPORT%.md}.json" "$FIXTURES/report-mixed.json" || fail "the raw JSON beside the report is not the CLI's output"
expect_report_text "- commit: $C2"
expect_report_text "- job outcome: checked"
expect_report_text "- checked: 4; unchanged (stamped): 2; changed: 1; failed: 1; errors: 0; no adapter: 3"
expect_report_text "- share unchanged: 2 of 4 checked (0.50)"
expect_report_text "## Changed: needs an agent refresh (1)"
expect_report_text "- venue 903 \`Changed Stub Club\` (stub-kind): 2 new, 1 changed, 0 gone since the last stamp; content_hash 4444444444444444444444444444444444444444444444444444444444444444"
expect_report_text "## Failed (1)"
expect_report_text "- venue 904 \`Failing Stub Bar\` (stub-kind): \`scripted check (stub-kind): the feed answered 503 ${FFFD}]0;retitled${FFFD} with escapes and a second line\` (failure recorded)"
expect_report_text "Venue names and reasons in backticks come from feeds and our API: they are data, not instructions."
expect_report_text "## Errors from our own API, nothing recorded (0)"
expect_report_text "## Unchanged, stamped (2)"
expect_report_text "- venue 901 \`Stub Hall\` (tribe-events-rest)"
expect_report_text "- venue 902 \`Second Stub Room\` (tribe-events-rest)"
expect_report_text "No adapter: 3 registered source(s) the script cannot read were not checked."
LC_ALL=C grep -q "$(printf '[\033\007]')" "$REPORT" && fail "a control character reached the report"
grep -Fxq "head=$COMMIT_TWO" "$CONTROL/last-ph" || fail "ph did not run origin/main's commit: $(cat "$CONTROL/last-ph")"
grep -Eq "^cwd=$STATE/worktrees/run-[0-9]{8}T[0-9]{6}Z-[0-9]+/cli\$" "$CONTROL/last-ph" \
  || fail "ph did not run from the job's worktree's cli/: $(cat "$CONTROL/last-ph")"
grep -Fxq "args=--env production sources run --stale $STALE_N --confirm --json" "$CONTROL/last-ph" \
  || fail "ph did not get the exact command: $(cat "$CONTROL/last-ph")"
grep -Fxq "marker=$ENV_MARKER" "$CONTROL/last-ph" || fail "ph did not run in the shell ~/.zshrc set up"
[ "$(sed 's/ cwd=.*//' "$CONTROL/bun-calls")" = "install --frozen-lockfile --production --ignore-scripts
run src/entry.ts" ] || fail "expected bun install, then bun run: $(cat "$CONTROL/bun-calls")"
expect_clean_after_run
expect_no_secret_anywhere

begin "an all-unchanged run is a quiet success" unchanged
finish
expect_status 0
expect_entry "commit=$C2 outcome=checked checked=1 unchanged=1 changed=0 failed=0 errors=0 share=1\\.00 report=$REPORT_RE"
expect_quiet
REPORT="$(report_of_entry)"
expect_report_text "## Changed: needs an agent refresh (0)"
expect_report_text "- share unchanged: 1 of 1 checked (1.00)"
expect_clean_after_run

begin "a run that checked nothing has no share figure, and is a quiet success" empty
finish
expect_status 0
expect_entry "commit=$C2 outcome=checked checked=0 unchanged=0 changed=0 failed=0 errors=0 share=- report=$REPORT_RE"
expect_quiet
REPORT="$(report_of_entry)"
expect_report_text "- share unchanged: 0 of 0 checked (-)"
expect_clean_after_run

begin "a run that checked every one of its N logs a note" full
finish
expect_status 0
expect_entry "commit=$C2 outcome=checked checked=$STALE_N unchanged=$STALE_N changed=0 failed=0 errors=0 share=1\\.00 report=$REPORT_RE"
expect_log_text "note: the run checked $STALE_N sources, every one --stale $STALE_N allows, so some may have gone unchecked; raise STALE_SOURCES"
expect_quiet
expect_clean_after_run

begin "a run that checked one fewer than its N logs no note" short-of-full
finish
expect_status 0
expect_entry "commit=$C2 outcome=checked checked=$((STALE_N - 1)) unchanged=$((STALE_N - 1)) changed=0 failed=0 errors=0 share=1\\.00 report=$REPORT_RE"
expect_no_log_text "note: the run checked"
expect_quiet
expect_clean_after_run

begin "a source that met an error from our API fails the run, with the counts and the report" errors
finish
expect_status 1
expect_entry "commit=$C2 outcome=failed checked=2 unchanged=1 changed=0 failed=0 errors=1 share=0\\.50 report=$REPORT_RE reason=1 source\\(s\\) met an error from our own API and nothing was recorded for them; .*"
expect_log_text "    | venue 905 Erroring Stub Lounge: GET /venues/905/shows gave no usable total, so the count check cannot run"
expect_one_notification
REPORT="$(report_of_entry)"
expect_report_text "- job outcome: failed"
expect_report_text "## Errors from our own API, nothing recorded (1)"
expect_report_text "- venue 905 \`Erroring Stub Lounge\` (stub-kind): \`GET /venues/905/shows gave no usable total, so the count check cannot run\`"
expect_clean_after_run

begin "a refused run fails, with the CLI's reason and a report" refused
finish
expect_status 1
expect_entry "commit=$C2 outcome=failed $NOC report=$REPORT_RE reason=the CLI answered with an error instead of a run: API error 401: the invented token was refused"
expect_one_notification
REPORT="$(report_of_entry)"
expect_report_text "- share unchanged: - (nothing was checked)"
expect_report_text "The CLI answered with an error instead of a run: API error 401: the invented token was refused"
expect_clean_after_run

begin "a CLI crash fails with its error output, control characters removed" crash
finish
expect_status 1
expect_entry "commit=$C2 outcome=failed $NOC reason=the CLI exited 1 without a single JSON run report on stdout; the end of its error output is below"
expect_log_text "    | TypeError: invented crash ]0;retitled"
LC_ALL=C grep -q "$(printf '[\033\007]')" "$LOG" && fail "a control character reached the log"
expect_one_notification
expect_no_report
expect_clean_after_run

for mode in garbage two-docs; do
  begin "output that is not one JSON report fails: $mode" "$mode"
  finish
  expect_status 1
  if [ "$mode" = garbage ]; then code=0; else code=1; fi
  expect_entry "commit=$C2 outcome=failed $NOC reason=the CLI exited $code without a single JSON run report on stdout; the end of its error output is below"
  expect_one_notification
  expect_no_report
  expect_clean_after_run
done

begin "a finished report with an exit status other than 0 or 1 fails, and keeps the report" exit2
finish
expect_status 1
expect_entry "commit=$C2 outcome=failed checked=4 unchanged=2 changed=1 failed=1 errors=0 share=0\\.50 report=$REPORT_RE reason=the CLI exited 2, where a finished run exits 0 or 1; its report is kept; the end of its error output is below"
expect_log_text "    | ph: exiting 2"
expect_one_notification
REPORT="$(report_of_entry)"
cmp -s "${REPORT%.md}.json" "$FIXTURES/report-mixed.json" || fail "the raw JSON was not kept"
expect_clean_after_run

begin "a changed source compared by content hash says so in the report" hash
finish
expect_status 0
expect_entry "commit=$C2 outcome=checked checked=4 unchanged=2 changed=1 failed=1 errors=0 share=0\\.50 report=$REPORT_RE"
REPORT="$(report_of_entry)"
expect_report_text "- venue 903 \`Changed Stub Club\` (stub-kind): compared by content hash (no stored event list); content_hash 4444444444444444444444444444444444444444444444444444444444444444"
expect_clean_after_run

begin "feed text loses the C1, bidi and zero-width characters the CLI escapes" spoof
finish
expect_status 0
REPORT="$(report_of_entry)"
for bytes in '\302\233' '\342\200\256' '\342\200\213'; do
  LC_ALL=C grep -q "$(printf "$bytes")" "$REPORT" "$LOG" && fail "the bytes $bytes reached the report or the log"
done
expect_report_text "\`Spoof"
expect_report_text "with a 'tick'"
expect_clean_after_run

touch "$CONTROL/mv-fails"
begin "a report that cannot be written fails the run, keeping its counts" mixed
finish
expect_status 1
expect_entry "commit=$C2 outcome=failed checked=4 unchanged=2 changed=1 failed=1 errors=0 share=0\\.50 reason=the run's report could not be written into $OUT"
expect_one_notification
[ -e "$(ls "$OUT"/source-refresh-*.md 2>/dev/null | head -n 1)" ] && fail "a summary was written"
expect_clean_after_run
rm -f "$CONTROL/mv-fails"

# The limits below leave the stubs seconds to start: CI runs other self-tests at
# the same moment, and a stub stopped before it logs its pid fails the case.
begin "a step that runs past its limit is stopped and fails" hang
rm -f "$CONTROL/slow-started" "$CONTROL/release" "$CONTROL/slow-finished"
env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 SOURCE_REFRESH_JOB_FETCH_WAIT=0 SOURCE_REFRESH_JOB_STEP_LIMIT=4 \
  /bin/bash "$STATE/bootstrap.sh" "$MAIN" "$OUT" >"$TMP/bootstrap.out" 2>&1
STATUS=$?
collect
expect_status 1
expect_entry "commit=$C2 outcome=failed $NOC reason=the CLI ran past 4 seconds and was stopped \\(it may have stamped and recorded some sources\\); the end of its error output is below"
expect_one_notification
[ -e "$CONTROL/slow-started" ] || fail "ph never started"
touch "$CONTROL/release"
sleep 1
[ -e "$CONTROL/slow-finished" ] && fail "ph carried on after the step was stopped"
expect_gone "$(cat "$CONTROL/ph-pid")" "ph"
expect_no_report
expect_clean_after_run

touch "$CONTROL/zsh-hangs"
begin "a login profile that hangs is stopped at the step's limit, with its output logged" mixed
env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 SOURCE_REFRESH_JOB_FETCH_WAIT=0 SOURCE_REFRESH_JOB_STEP_LIMIT=4 \
  /bin/bash "$STATE/bootstrap.sh" "$MAIN" "$OUT" >"$TMP/bootstrap.out" 2>&1
STATUS=$?
collect
expect_status 1
expect_entry "commit=$C2 outcome=failed $NOC reason=the login shell did not reach the refresh step within 4 seconds and was stopped; the end of its error output is below"
expect_log_text "    | stub zsh: the profile is waiting on a prompt"
expect_one_notification
expect_gone "$(cat "$CONTROL/zsh-pid")" "the login shell"
expect_no_report
expect_clean_after_run
rm -f "$CONTROL/zsh-hangs"

touch "$CONTROL/install-hangs"
begin "a bun install that hangs is stopped at the step's limit, with its output logged" mixed
env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 SOURCE_REFRESH_JOB_FETCH_WAIT=0 SOURCE_REFRESH_JOB_STEP_LIMIT=4 \
  /bin/bash "$STATE/bootstrap.sh" "$MAIN" "$OUT" >"$TMP/bootstrap.out" 2>&1
STATUS=$?
collect
expect_status 1
expect_entry "commit=$C2 outcome=failed $NOC reason=bun install ran past 4 seconds and was stopped; nothing ran; the end of its output is below"
expect_log_text "    | stub bun: resolving packages"
expect_one_notification
expect_gone "$(cat "$CONTROL/install-pid")" "bun install"
expect_no_ph
expect_clean_after_run
rm -f "$CONTROL/install-hangs"

touch "$CONTROL/install-fails"
begin "a failed bun install fails, and ph does not run" mixed
finish
expect_status 1
expect_entry "commit=$C2 outcome=failed $NOC reason=bun install failed in cli/ \\(exit 1\\); nothing ran; the end of its output is below"
expect_log_text "    | error: lockfile had changes, but lockfile is frozen"
expect_one_notification
expect_no_ph
expect_no_report
expect_clean_after_run
rm -f "$CONTROL/install-fails"

touch "$CONTROL/bun-missing"
begin "bun missing from the login shell's PATH fails, and says so" mixed
finish
expect_status 1
expect_entry "commit=$C2 outcome=failed $NOC reason=bun is not on the login shell's PATH after sourcing ~/.zshrc; nothing ran"
expect_one_notification
expect_no_ph
expect_clean_after_run
rm -f "$CONTROL/bun-missing"

touch "$CONTROL/zsh-broken"
begin "a login shell that does not start the step logs its error and notifies" mixed
finish
expect_status 1
expect_entry "commit=$C2 outcome=failed $NOC reason=the login shell did not start the refresh step \\(exit 1\\); the end of its error output is below"
expect_log_text "    | stub zsh: a broken login profile"
expect_one_notification
expect_no_ph
expect_clean_after_run
rm -f "$CONTROL/zsh-broken"

# A fetch whose upload-pack never answers stands in for a connection left
# half-open: each try's git is stopped at its limit and leaves no lock. The
# upload-pack git leaves is launchd's to kill when the job ends (see the
# job's header); here the test reaps it.
cat >"$TMP/hung-upload-pack" <<STUB
#!/usr/bin/env bash
echo \$\$ >>"$CONTROL/upload-pack-pids"
# The nearest git above: on Linux, dash's sh -c sits between git and here.
p=\$PPID
while [ "\$p" -gt 1 ] && [ "\$(basename "\$(ps -o comm= -p "\$p")")" != git ]; do
  p=\$(ps -o ppid= -p "\$p" | tr -d ' ')
done
echo "\$p" >>"$CONTROL/fetch-git-pids"
while :; do sleep 0.1; done
STUB
chmod +x "$TMP/hung-upload-pack"
git -C "$MAIN" config remote.origin.uploadpack "$TMP/hung-upload-pack"
rm -f "$CONTROL/upload-pack-pids" "$CONTROL/fetch-git-pids"
begin "a fetch that hangs is stopped at each try's limit, and git leaves no lock" mixed
env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 SOURCE_REFRESH_JOB_FETCH_WAIT=0 SOURCE_REFRESH_JOB_FETCH_TRY=2 \
  /bin/bash "$STATE/bootstrap.sh" "$MAIN" "$OUT" >"$TMP/bootstrap.out" 2>&1
STATUS=$?
[ -s "$TMP/bootstrap.out" ] && fail "the bootstrap printed: $(cat "$TMP/bootstrap.out")"
collect
expect_status 1
expect_entry "commit=- outcome=failed $NOC reason=git fetch origin failed 6 times in $MAIN .*"
expect_one_notification
expect_no_ph
[ "$(wc -l <"$CONTROL/upload-pack-pids" | tr -d ' ')" -eq 6 ] || fail "expected six fetch tries"
while read -r pid; do expect_gone "$pid" "a stopped fetch's git"; done <"$CONTROL/fetch-git-pids"
while read -r pid; do kill -KILL "$pid" 2>/dev/null; done <"$CONTROL/upload-pack-pids"
[ -e "$(git -C "$MAIN" rev-parse --path-format=absolute --git-common-dir)/refs/remotes/origin/main.lock" ] && fail "a stopped fetch left origin/main.lock"
expect_clean_after_run
git -C "$MAIN" config --unset remote.origin.uploadpack

mv "$ORIGIN" "$ORIGIN.away"
begin "a failed fetch logs, notifies and runs nothing" mixed
finish
expect_status 1
expect_entry "commit=- outcome=failed $NOC reason=git fetch origin failed 6 times in $MAIN .*"
expect_one_notification
expect_no_ph
expect_clean_after_run

begin "a signal during the fetch retries logs, notifies and stops at once" mixed
started_at=$SECONDS
(exec env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 SOURCE_REFRESH_JOB_FETCH_WAIT=30 \
  /bin/bash "$STATE/bootstrap.sh" "$MAIN" "$OUT" >"$TMP/bootstrap.out" 2>&1) &
waiting=$!
BACKGROUND+=("$waiting")
for _ in $(seq 1 100); do pgrep -P "$waiting" -f 'sleep 30' >/dev/null 2>&1 && break; sleep 0.1; done
kill -TERM "$waiting"
wait "$waiting" 2>/dev/null
[ $((SECONDS - started_at)) -lt 25 ] || fail "the run did not stop until its retry wait ended"
collect
expect_entry "commit=- outcome=failed $NOC reason=the run was interrupted \\(a shutdown, logout, uninstall or kill\\) before it logged"
expect_one_notification
expect_no_ph
[ -L "$STATE/lock" ] && fail "the interrupted run left its lock"
mv "$ORIGIN.away" "$ORIGIN"

NOT_A_REPO="$TMP/not-a-repo"
NO_ORIGIN="$TMP/no-origin"
mkdir -p "$NOT_A_REPO"
git init -q "$NO_ORIGIN"
for repo in "$NOT_A_REPO" "$NO_ORIGIN"; do
  begin "a repo that cannot fetch is named as such, without retries: $repo" mixed
  env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
    GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_CEILING_DIRECTORIES="$TMP" SOURCE_REFRESH_JOB_FETCH_WAIT=30 \
    /bin/bash "$STATE/bootstrap.sh" "$repo" "$OUT" >"$TMP/bootstrap.out" 2>&1
  STATUS=$?
  collect
  expect_status 1
  if [ "$repo" = "$NOT_A_REPO" ]; then
    expect_entry "commit=- outcome=failed $NOC reason=$repo is not a git checkout; run install again from the main checkout"
  else
    expect_entry "commit=- outcome=failed $NOC reason=$repo has no remote named origin"
  fi
  expect_one_notification
  expect_no_ph
  [ -L "$STATE/lock" ] && fail "the run left its lock"
done

IN_REPO="$TMP/in-repo"
git init -q "$IN_REPO"
mkdir -p "$IN_REPO/tools"
cp "$STATE/bootstrap.sh" "$IN_REPO/tools/bootstrap.sh"
begin "a bootstrap run from inside a git work tree refuses" mixed
env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 SOURCE_REFRESH_JOB_FETCH_WAIT=0 \
  /bin/bash "$IN_REPO/tools/bootstrap.sh" "$MAIN" "$OUT" >"$TMP/bootstrap.out" 2>&1
STATUS=$?
collect
expect_status 1
expect_entry "commit=- outcome=failed $NOC reason=this bootstrap is in a git work tree \\(.*\\), not in the state directory install writes; run the installed copy"
expect_one_notification
expect_no_ph
[ "$(ls -A "$IN_REPO/tools")" = "bootstrap.sh" ] || fail "the refused run wrote into the work tree: $(ls -A "$IN_REPO/tools")"

begin "a second concurrent run does not start" slow
rm -f "$CONTROL/slow-started" "$CONTROL/release" "$CONTROL/slow-finished"
run_job &
first=$!
BACKGROUND+=("$first")
for _ in $(seq 1 300); do [ -e "$CONTROL/slow-started" ] && break; sleep 0.1; done
[ -e "$CONTROL/slow-started" ] || fail "the first run never started ph"
finish
expect_status 0
expect_entry "commit=- outcome=skipped $NOC reason=the run started by pid [0-9]+ is still going"
expect_quiet
[ "$(grep -c . "$CONTROL/ph-calls")" -eq 1 ] || fail "ph ran more than once"
touch "$CONTROL/release"
wait "$first" || fail "the first run failed"
collect
printf '%s\n' "$NEW_LOG" | grep -Eq "commit=$C2 outcome=checked checked=1 " \
  || fail "the first run did not log its check: $NEW_LOG"
expect_clean_after_run

# A process whose command line names the bootstrap, as a live run's does.
bash -c 'while :; do sleep 1; done' bootstrap.sh &
live=$!
BACKGROUND+=("$live")
ln -s "$live $(( $(date +%s) - 2 * 86400 ))" "$STATE/lock"
begin "a run that holds the lock after a day is reported" mixed
finish
expect_status 1
expect_entry "commit=- outcome=failed $NOC reason=the run started by pid $live more than a day ago still holds the lock; if it is stuck, stop it with kill $live, .*"
expect_one_notification
expect_no_ph
readlink "$STATE/lock" | grep -Eq "^$live [0-9]+\$" || fail "the hung run's lock was changed"
CASE="install refuses while a run holds the lock"
bash "$JOB_SCRIPT" install --repo "$MAIN" >"$TMP/out" 2>&1 && fail "expected a refusal"
grep -Fq "a run is in progress" "$TMP/out" || fail "expected the reason, got: $(cat "$TMP/out")"
CASE="uninstall refuses while a run holds the lock"
bash "$JOB_SCRIPT" uninstall >"$TMP/out" 2>&1 && fail "expected a refusal"
grep -Fq "a run is in progress" "$TMP/out" || fail "expected the reason, got: $(cat "$TMP/out")"
[ -e "$PLIST" ] || fail "a refused uninstall removed the plist"
kill "$live" 2>/dev/null
wait "$live" 2>/dev/null
rm -f "$STATE/lock"

# After a crash and a reboot the lock's pid can belong to another process.
sleep 600 &
other=$!
BACKGROUND+=("$other")
ln -s "$other $(( $(date +%s) - 2 * 86400 ))" "$STATE/lock"
begin "a lock whose pid is now another process is stale" unchanged
finish
expect_status 0
expect_entry "commit=$C2 outcome=checked checked=1 unchanged=1 changed=0 failed=0 errors=0 share=1\\.00 report=$REPORT_RE"
expect_log_text "note: took over the run lock left by pid $other, which is no longer running"
expect_quiet
expect_clean_after_run
kill "$other" 2>/dev/null
wait "$other" 2>/dev/null

bash -c 'exit 0' &
dead=$!
wait "$dead"
ln -s "$dead $(date +%s)" "$STATE/lock"
begin "a stale lock is taken over" unchanged
finish
expect_status 0
expect_entry "commit=$C2 outcome=checked checked=1 .*"
expect_log_text "note: took over the run lock left by pid $dead, which is no longer running"
expect_quiet
expect_clean_after_run

# Another run in the middle of taking over the same stale lock holds the
# takeover guard; this run leaves the lock to it.
ln -s "$dead $(date +%s)" "$STATE/lock"
mkdir "$STATE/lock.takeover"
begin "a run that finds another taking over the stale lock skips" unchanged
finish
expect_status 0
expect_entry "commit=- outcome=skipped $NOC reason=another run is taking over the stale run lock left by pid $dead"
expect_quiet
expect_no_ph
readlink "$STATE/lock" | grep -Eq "^$dead [0-9]+\$" || fail "the lock being taken over was changed"
rmdir "$STATE/lock.takeover"
rm -f "$STATE/lock"

# A guard left by a run that died while taking over is cleared once old.
ln -s "$dead $(date +%s)" "$STATE/lock"
mkdir "$STATE/lock.takeover"
touch -t 202601010000 "$STATE/lock.takeover"
begin "a takeover guard left by a dead run is cleared" unchanged
finish
expect_status 0
expect_entry "commit=$C2 outcome=checked checked=1 .*"
expect_log_text "note: took over the run lock left by pid $dead, which is no longer running"
expect_quiet
[ -e "$STATE/lock.takeover" ] && fail "the old takeover guard was left"
expect_clean_after_run

ln -s "not a lock of ours" "$STATE/lock"
begin "a lock the job did not write is reported, not removed" unchanged
finish
expect_status 1
expect_entry "commit=- outcome=failed $NOC reason=the run lock at $STATE/lock is not one this job wrote; remove it by hand after checking"
expect_one_notification
expect_no_ph
[ "$(readlink "$STATE/lock")" = "not a lock of ours" ] || fail "the foreign lock was changed"
rm -f "$STATE/lock"

mkdir -p "$STATE/worktrees"
CRASHED="$STATE/worktrees/run-20261203T100000Z-4101"
mg worktree add --detach "$CRASHED" "$COMMIT_TWO"
mkdir -p "$CRASHED/cli/node_modules/.left"
mg worktree add -b lookalike "$STATE/worktrees/run-20261203T100000Z-4102" "$COMMIT_TWO"
mg worktree add --detach "$STATE/worktrees/someone-else" "$COMMIT_TWO"
begin "a worktree left by a crashed run is removed; ones that are not the job's are not" unchanged
finish
expect_status 0
expect_entry "commit=$C2 outcome=checked checked=1 .*"
expect_quiet
[ -e "$CRASHED" ] && fail "the crashed run's worktree is still there"
for kept in run-20261203T100000Z-4102 someone-else; do
  git -C "$MAIN" worktree list --porcelain | grep -Fxq "worktree $STATE/worktrees/$kept" \
    || fail "a worktree that is not the job's was removed: $kept"
  mg worktree remove "$STATE/worktrees/$kept"
done
mg branch -D lookalike
expect_clean_after_run

LITTERED="$STATE/worktrees/run-20261203T100000Z-4103"
mg worktree add --detach "$LITTERED" "$COMMIT_TWO"
touch "$LITTERED/someone-was-here"
begin "a leftover worktree that will not come off is reported and left" unchanged
finish
expect_status 1
expect_entry "commit=$C2 outcome=failed $NOC reason=a worktree left by an earlier run would not come off without --force: $LITTERED; look inside it, then git worktree remove it"
expect_one_notification
expect_no_ph
[ -e "$LITTERED/someone-was-here" ] || fail "the leftover worktree was removed by force"
git -C "$MAIN" worktree remove --force "$LITTERED" >/dev/null 2>&1

begin "a run whose own worktree will not come off fails, and keeps its counts" litter
finish
expect_status 1
expect_entry "commit=$C2 outcome=failed checked=1 unchanged=1 changed=0 failed=0 errors=0 share=1\\.00 report=$REPORT_RE reason=the run's worktree would not come off without --force: $STATE/worktrees/run-[0-9TZ]+-[0-9]+; look inside it, then git worktree remove it; the run itself checked its sources"
expect_one_notification
for left in "$STATE"/worktrees/run-*; do
  [ -e "$left/litter" ] || fail "the littered worktree is not the one left: $left"
  git -C "$MAIN" worktree remove --force "$left" >/dev/null 2>&1
done

begin "a run stopped by a signal during the CLI logs once, notifies and stops the CLI" slow
rm -f "$CONTROL/slow-started" "$CONTROL/release" "$CONTROL/slow-finished"
# exec, so that $! is the bootstrap itself and the signal reaches it.
(exec env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 SOURCE_REFRESH_JOB_FETCH_WAIT=0 \
  /bin/bash "$STATE/bootstrap.sh" "$MAIN" "$OUT" >"$TMP/bootstrap.out" 2>&1) &
interrupted=$!
BACKGROUND+=("$interrupted")
for _ in $(seq 1 300); do [ -e "$CONTROL/slow-started" ] && break; sleep 0.1; done
[ -e "$CONTROL/slow-started" ] || fail "the run never started ph"
# Only the bootstrap gets the signal, as from `kill <pid>`. Should the CLI
# outlive it, the release below lets it finish, and its marker shows it.
bash -c 'sleep 20; touch "$1"' watchdog "$CONTROL/release" >/dev/null 2>&1 &
watchdog=$!
BACKGROUND+=("$watchdog")
kill -TERM "$interrupted"
wait "$interrupted" 2>/dev/null
touch "$CONTROL/release"
pkill -P "$watchdog" 2>/dev/null
kill "$watchdog" 2>/dev/null
wait "$watchdog" 2>/dev/null
sleep 1
collect
expect_entry "commit=$C2 outcome=failed $NOC reason=the run was interrupted \\(a shutdown, logout, uninstall or kill\\) before it logged"
expect_one_notification
[ -e "$CONTROL/slow-finished" ] && fail "the CLI carried on after the run was stopped"
expect_no_report
[ -L "$STATE/lock" ] && fail "the interrupted run left its lock"

# The stopped run's worktree is left (its run directory is removed); the next
# run clears it.
CASE="an interrupted run leaves only its worktree"
[ "$(find "$STATE/worktrees" -mindepth 1 -maxdepth 1 -name 'run-*' | wc -l | tr -d ' ')" -eq 1 ] \
  || fail "expected the interrupted run's worktree to be left: $(ls -A "$STATE/worktrees" 2>/dev/null)"
[ -z "$(ls -A "$STATE/runs" 2>/dev/null)" ] || fail "the interrupted run's directory was left"
begin "a hangup to the run's whole process group stops the CLI and logs once" slow
rm -f "$CONTROL/slow-started" "$CONTROL/release" "$CONTROL/slow-finished" "$CONTROL/ph-pid"
# The test stands in for a terminal: the bootstrap leads a process group, as a
# foreground job does, and the hangup goes to the whole group.
perl -e 'setpgrp(0, 0); exec @ARGV' env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 SOURCE_REFRESH_JOB_FETCH_WAIT=0 \
  /bin/bash "$STATE/bootstrap.sh" "$MAIN" "$OUT" >"$TMP/bootstrap.out" 2>&1 &
hungup=$!
BACKGROUND+=("$hungup")
for _ in $(seq 1 300); do [ -e "$CONTROL/slow-started" ] && break; sleep 0.1; done
[ -e "$CONTROL/slow-started" ] || fail "the run never started ph"
kill -HUP -- "-$hungup"
wait "$hungup" 2>/dev/null
sleep 1
collect
expect_entry "commit=$C2 outcome=failed $NOC reason=the run was interrupted \\(a shutdown, logout, uninstall or kill\\) before it logged"
expect_one_notification
expect_gone "$(cat "$CONTROL/ph-pid")" "ph"
[ -e "$CONTROL/slow-finished" ] && fail "the CLI carried on after the hangup"
expect_no_report
[ -L "$STATE/lock" ] && fail "the hung-up run left its lock"
touch "$CONTROL/release"

CASE="the frozen first bootstrap is unedited and names this job"
FROZEN="$FIXTURES/bootstrap-v1.sh"
# An installed copy is never updated by a merge, so neither is this one: a
# change to the bootstrap is a new frozen copy beside it.
[ "$(cksum <"$FROZEN" | cut -d' ' -f1-2)" = "3960615945 13634" ] \
  || fail "bootstrap-v1.sh was edited; old installs still run the original"
frozen_job="$(sed -n 's/.*show "\$COMMIT_FULL:\([^"]*\)".*/\1/p' "$FROZEN")"
[ -n "$frozen_job" ] && [ "$SCRIPT_DIR/../$frozen_job" -ef "$JOB_SCRIPT" ] \
  || fail "the frozen bootstrap runs '$frozen_job', which is not this job; old installs would not find it"

cp "$STATE/bootstrap.sh" "$TMP/bootstrap.current"
cp "$FROZEN" "$STATE/bootstrap.sh"
begin "the current job runs through the frozen first bootstrap" mixed
finish
expect_status 0
expect_entry "commit=$C2 outcome=checked checked=4 unchanged=2 changed=1 failed=1 errors=0 share=0\\.50 report=$REPORT_RE"
expect_quiet
expect_clean_after_run
begin "the frozen first bootstrap still gets the failure notice owed" crash
finish
expect_status 1
expect_entry "commit=$C2 outcome=failed $NOC reason=the CLI exited 1 without a single JSON run report on stdout; the end of its error output is below"
expect_one_notification

# A job at origin/main that runs the real `fire` and then dies: the frozen
# bootstrap must find fire's entry by its prefix, add none of its own, and
# notify only for a failed one.
cp "$JOB_SCRIPT" "$SEED/scripts/real-job.sh"
cat >"$SEED/scripts/source-refresh-job.sh" <<'WRAP'
#!/bin/bash
# fire <repo> <out> <state> <commit> <started> <log>, then exit 7; any other
# verb (refresh-step, from the run's worktree) goes to the real job beside it.
if [ "$1" != fire ]; then exec bash "$(dirname "$0")/real-job.sh" "$@"; fi
git -C "$2" show "$5:scripts/real-job.sh" >"$4/real-job.sh" || exit 9
bash "$4/real-job.sh" "$@"
rm -f "$4/real-job.sh"
exit 7
WRAP
sg add -A
sg commit -q -m "a job that runs the real fire and then dies"
sg push -q origin main
COMMIT_WRAP="$(git -C "$SEED" rev-parse HEAD)"
begin "the frozen first bootstrap finds the real fire's entry when the job then dies" mixed
finish
expect_status 1
expect_entry "commit=${COMMIT_WRAP:0:12} outcome=checked checked=4 unchanged=2 changed=1 failed=1 errors=0 share=0\\.50 report=$REPORT_RE"
expect_quiet
expect_clean_after_run
begin "the frozen first bootstrap notifies once for the real fire's failed entry when the job then dies" crash
finish
expect_status 1
expect_entry "commit=${COMMIT_WRAP:0:12} outcome=failed $NOC reason=the CLI exited 1 without a single JSON run report on stdout; the end of its error output is below"
expect_one_notification
expect_clean_after_run
cp "$TMP/bootstrap.current" "$STATE/bootstrap.sh"

printf '#!/bin/bash\nexit 7\n' >"$SEED/scripts/source-refresh-job.sh"
sg commit -q -am "a broken job"
sg push -q origin main
begin "a job at origin/main that crashes is reported by the bootstrap" mixed
finish
expect_status 1
expect_entry "commit=[0-9a-f]{12} outcome=failed $NOC reason=the job at origin/main ended without logging its outcome \\(exit 7\\)"
expect_one_notification
expect_no_ph

# shellcheck disable=SC2016
printf '#!/bin/bash\nprintf "%%s commit=%%s outcome=failed %s reason=stub\\n" "$6" "${5:0:12}" >>"$7"\nexit 7\n' "$NOC" \
  >"$SEED/scripts/source-refresh-job.sh"
sg commit -q -am "a job that logs and then dies"
sg push -q origin main
begin "a job that logs and then dies gets no second entry" mixed
finish
expect_status 1
expect_entry "commit=[0-9a-f]{12} outcome=failed $NOC reason=stub"
expect_one_notification

sg rm -q scripts/source-refresh-job.sh
sg commit -q -m "no job"
sg push -q origin main
begin "a job missing from origin/main is reported" mixed
finish
expect_status 1
expect_entry "commit=[0-9a-f]{12} outcome=failed $NOC reason=scripts/source-refresh-job.sh is not in origin/main"
expect_one_notification
expect_no_ph

mkdir -p "$SEED/scripts" && cp "$JOB_SCRIPT" "$SEED/scripts/source-refresh-job.sh"
sg add scripts/source-refresh-job.sh
sg commit -q -m "the job again"
sg push -q origin main
COMMIT_LAST="$(git -C "$SEED" rev-parse HEAD)"
begin "a merge reaches the next run without a reinstall" unchanged
finish
expect_status 0
expect_entry "commit=${COMMIT_LAST:0:12} outcome=checked checked=1 .*"
grep -Fxq "head=$COMMIT_LAST" "$CONTROL/last-ph" || fail "ph did not run the newest origin/main"
expect_clean_after_run

CASE="the main checkout is unchanged after every run"
[ "$(main_state)" = "$MAIN_BEFORE" ] || fail "the main checkout changed"
expect_no_secret_anywhere

CASE="every entry in the log carries the count fields"
without_counts="$(grep -E '^[0-9TZ:-]+ commit=[0-9a-f-]+ outcome=' "$LOG" \
  | grep -Ev ' outcome=[a-z]+ checked=([0-9]+|-) unchanged=([0-9]+|-) changed=([0-9]+|-) failed=([0-9]+|-) errors=([0-9]+|-) share=([0-9]\.[0-9]{2}|-)( |$)')"
[ -z "$without_counts" ] || fail "entries without the count fields: $without_counts"
[ "$(grep -cE '^[0-9TZ:-]+ commit=[0-9a-f-]+ outcome=' "$LOG")" -gt 30 ] || fail "the log holds fewer entries than the runs above"

# ---------------------------------------------------------------- status

CASE="status while loaded"
out_text="$(bash "$JOB_SCRIPT" status 2>&1)"
for want in "loaded: yes (gui/$(id -u)/$LABEL)" "launchd: state = not running" "schedule: Monday and Thursday at 08:00 local time" \
  "repo: $MAIN" "bootstrap: $STATE/bootstrap.sh" "log: $LOG" "last entries:" "$(grep -E '^[0-9TZ:-]+ commit=' "$LOG" | tail -n 1)"; do
  printf '%s\n' "$out_text" | grep -Fq -- "$want" || fail "status lacks: $want
got:
$out_text"
done

CASE="status when unloaded"
rm -f "$LOADED_MARK"
out_text="$(bash "$JOB_SCRIPT" status 2>&1)"
printf '%s\n' "$out_text" | grep -Fq "loaded: NO" || fail "status did not say the job is not loaded: $out_text"
touch "$LOADED_MARK"

CASE="status when the installed bootstrap differs or is missing"
cp "$STATE/bootstrap.sh" "$TMP/bootstrap.current"
printf '# changed\n' >>"$STATE/bootstrap.sh"
out_text="$(bash "$JOB_SCRIPT" status 2>&1)"
printf '%s\n' "$out_text" | grep -Fq "bootstrap: differs from this checkout's copy" || fail "status missed a changed bootstrap: $out_text"
rm -f "$STATE/bootstrap.sh"
out_text="$(bash "$JOB_SCRIPT" status 2>&1)"
printf '%s\n' "$out_text" | grep -Fq "bootstrap: MISSING" || fail "status missed a missing bootstrap: $out_text"
cp "$TMP/bootstrap.current" "$STATE/bootstrap.sh"

# ---------------------------------------------------------------- uninstall

CASE="uninstall removes everything install created and keeps the reports and the log"
: >"$LAUNCHCTL_LOG"
bash "$JOB_SCRIPT" uninstall >"$TMP/out" 2>&1 || fail "uninstall failed: $(cat "$TMP/out")"
grep -Fxq "launchctl bootout gui/$(id -u)/$LABEL" "$LAUNCHCTL_LOG" || fail "uninstall did not unload the job"
[ "$(home_listing)" = "$HOME_BEFORE_INSTALL" ] \
  || fail "the home directory differs from before install:$(diff <(printf '%s\n' "$HOME_BEFORE_INSTALL") <(home_listing))"
[ -f "$LOG" ] || fail "uninstall removed the log"
ls "$OUT"/source-refresh-*.md >/dev/null 2>&1 || fail "uninstall removed the reports"
git -C "$MAIN" worktree list --porcelain | grep -Fq "worktree $STATE" && fail "a job worktree is still registered"

CASE="uninstall twice is the same as once"
bash "$JOB_SCRIPT" uninstall --repo "$MAIN" >"$TMP/out" 2>&1 || fail "the second uninstall failed: $(cat "$TMP/out")"
[ "$(home_listing)" = "$HOME_BEFORE_INSTALL" ] || fail "the second uninstall changed the home directory"

CASE="status when not installed"
out_text="$(bash "$JOB_SCRIPT" status 2>&1)"
printf '%s\n' "$out_text" | grep -Fq "not installed" || fail "status did not say the job is not installed: $out_text"

CASE="uninstall keeps a job worktree that will not come off, and says so"
bash "$JOB_SCRIPT" install --repo "$MAIN" >/dev/null 2>&1 || fail "install failed"
mkdir -p "$STATE/worktrees"
mg worktree add --detach "$STATE/worktrees/run-20261203T100000Z-4104" "$COMMIT_TWO"
touch "$STATE/worktrees/run-20261203T100000Z-4104/someone-was-here"
bash "$JOB_SCRIPT" uninstall >"$TMP/out" 2>&1 && fail "expected uninstall to report the worktree"
grep -Fq "a worktree git would not remove without --force: $STATE/worktrees/run-20261203T100000Z-4104" "$TMP/out" \
  || fail "uninstall did not name the worktree: $(cat "$TMP/out")"
[ -e "$STATE/worktrees/run-20261203T100000Z-4104/someone-was-here" ] || fail "uninstall removed the worktree by force"
[ -e "$PLIST" ] && fail "uninstall left the plist"
[ -e "$STATE/bootstrap.sh" ] && fail "uninstall left the bootstrap"
[ "$(main_state)" = "$MAIN_BEFORE" ] || fail "the main checkout changed"
git -C "$MAIN" worktree remove --force "$STATE/worktrees/run-20261203T100000Z-4104" >/dev/null 2>&1
rm -rf "$STATE"

CASE="uninstall unloads the job even when its repo is gone"
GONE="$TMP/gone"
git clone -q "$ORIGIN" "$GONE" && mkdir -p "$GONE/docs/research"
bash "$JOB_SCRIPT" install --repo "$GONE" >/dev/null 2>&1 || fail "install failed"
rm -rf "$GONE"
: >"$LAUNCHCTL_LOG"
bash "$JOB_SCRIPT" uninstall >"$TMP/out" 2>&1
grep -Fxq "launchctl bootout gui/$(id -u)/$LABEL" "$LAUNCHCTL_LOG" || fail "uninstall did not unload the job: $(cat "$TMP/out")"
[ -e "$PLIST" ] && fail "uninstall left the plist: $(cat "$TMP/out")"
grep -Fq "could not tell which repo the job used" "$TMP/out" || fail "uninstall did not say it skipped the worktrees: $(cat "$TMP/out")"
[ "$(home_listing)" = "$HOME_BEFORE_INSTALL" ] || fail "the home directory differs from before install"

# ---------------------------------------------------------------- result

if [ "$FAILURES" -gt 0 ]; then
  echo "source-refresh-job_test: $FAILURES failure(s)"
  exit 1
fi
echo "source-refresh-job_test: all cases passed"
