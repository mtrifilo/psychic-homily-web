#!/usr/bin/env bash
# scripts/growth-read-job_test.sh
#
# Self-test for scripts/growth-read-job.sh and its bootstrap,
# scripts/growth-read-job-bootstrap.sh. Everything happens under one mktemp -d
# standing in for the home directory and the repository: a bare "origin", a
# seed clone that pushes to it, and a "main checkout" cloned from it whose
# working tree is stale and dirty, with a local branch and a stash entry.
# Stub launchctl, osascript and zsh come first on PATH (the zsh stub runs its
# -c command under bash, so ~/.zshrc is sourced the same way), and origin's
# scripts/growth-read.sh is a stub whose behaviour a control file picks. Runs
# start the installed bootstrap from a bare environment, as launchd does.
#
# Cases: install writes a valid plist with the chosen weekday and time, the
# bootstrap copy and nothing secret, and loads it; install twice equals once;
# bad options and a linked-worktree repo or output directory are refused, as
# is install during a run; a successful run runs origin/main's code from a
# throwaway worktree with the credential sourced, logs and does not notify; an
# existing read is a quiet success, and exit 3 without a read is not; a
# refused snapshot doc, a failing read (its secret redacted and its control
# characters removed from the log), a missing credential, a failed fetch, a
# job at origin/main that crashes or is missing, a hung run and a foreign lock
# each log and notify exactly once, with the fixed sentence, as do exit 0 or 4
# without a read, a login shell that does not start the read, a repo that is
# not a checkout or has no origin, a bootstrap run from inside a work tree, a
# job that logs and then dies (no second entry), and a run stopped by a
# signal during the
# fetch retries or the read (it stops at once, the read with it, and logs one
# entry); a second concurrent run does not start; a stale
# lock is taken over, also when its pid now belongs to another process; a
# leftover worktree of the job's is removed, one that will not come off is
# reported and left, and worktrees that are not the job's (another name, or on
# a branch) are never touched; a run whose worktree will not come off fails;
# the accounts read runs before the read, once a day, with --production and
# --totals-only from the main checkout and without the Vercel key; when it
# fails (its secrets redacted), hangs past its limit (stopped with its
# children), or fails beside a failing or an already existing read, the read
# still runs, the entry names both outcomes and the notification is posted;
# the current job runs through a frozen copy of the first bootstrap
# (scripts/testdata/growth-read-job/, checksummed, since old installs run it)
# that still names this job; the
# main checkout's working tree, index, branches, stash and tags are unchanged
# by every run, and no FETCH_HEAD is written; status reports the loaded state, the schedule, the last entries
# and a bootstrap that differs or is missing; uninstall refuses during a run,
# unloads even when the repo is gone, leaves the home directory as it was
# before install, and twice equals once.
#
# Runs in CI (Migration Lint) and locally:
#   bash scripts/growth-read-job_test.sh
#
# Needs bash, git and python3. No macOS tool is required: where plutil is
# absent (Linux) a stand-in built on python3's plistlib takes its place. It touches nothing outside its own mktemp -d and
# needs no network and no credential.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
JOB_SCRIPT="$SCRIPT_DIR/growth-read-job.sh"
BOOTSTRAP_SOURCE="$SCRIPT_DIR/growth-read-job-bootstrap.sh"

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

SECRET="stub-key-Zq7x-not-real"
RAILWAY_SECRET="stub-token-Wv3k-not-real"
DB_PASSWORD="stub-pass-Hn8r-not-real"
DB_HOST="db.stub.invalid"
JOB_PATH="/usr/bin:/bin:/usr/sbin:/sbin"
LABEL="local.psychic-homily.growth-read"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
STATE="$HOME/Library/Application Support/psychic-homily-growth-read"
CONTROL="$TMP/control"
LAUNCHCTL_LOG="$TMP/launchctl.log"
NOTIFY_LOG="$TMP/notify.log"
LOADED_MARK="$TMP/loaded"
mkdir -p "$CONTROL"
: >"$LAUNCHCTL_LOG"
: >"$NOTIFY_LOG"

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
[ "\$1" = "-lc" ] || { echo "stub zsh: unexpected arguments: \$*" >&2; exit 9; }
command="\$2"
shift 2
exec bash -c "\$command" "\$@"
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
chmod +x "$BIN/launchctl" "$BIN/osascript" "$BIN/zsh"
export PATH="$BIN:$PATH"
[ "$(command -v launchctl)" = "$BIN/launchctl" ] || { echo "the launchctl stub is not first on PATH"; exit 1; }
[ "$(command -v osascript)" = "$BIN/osascript" ] || { echo "the osascript stub is not first on PATH"; exit 1; }

write_zshrc() {
  if [ "$1" = with-key ]; then
    printf "export VERCEL_API_KEY='%s'\nexport RAILWAY_TOKEN='%s'\n" "$SECRET" "$RAILWAY_SECRET" >"$HOME/.zshrc"
  else
    printf '# no key here\n' >"$HOME/.zshrc"
  fi
}
write_zshrc with-key

# --- Repositories ----------------------------------------------------------------

ORIGIN="$TMP/origin.git"
SEED="$TMP/seed"
MAIN="$TMP/main"
OUT="$MAIN/docs/research"
LOG="$OUT/growth-read-job.log"
DOC_NAME="growth-read-2026-11-23_2026-12-20.md"

sg() { git -C "$SEED" -c user.name=t -c user.email=t@example.invalid "$@" >/dev/null 2>&1; }
mg() { git -C "$MAIN" -c user.name=t -c user.email=t@example.invalid "$@" >/dev/null 2>&1; }

# The stub read: reports how it was run, then behaves as $CONTROL/mode says.
write_stub_read() {
  cat >"$1" <<STUB
#!/usr/bin/env bash
control="$CONTROL"
[ "\$1" = "--out" ] || exit 64
out="\$2"
doc="\$out/$DOC_NAME"
echo run >>"\$control/read-calls"
{
  echo "head=\$(git -C "\$(dirname "\$0")" rev-parse HEAD)"
  echo "script=\$0"
  echo "key=\${VERCEL_API_KEY:-unset}"
  echo "accounts-doc=\$(cd "\$out" && ls accounts-snapshot-*-totals.md 2>/dev/null)"
} >"\$control/last-read"
write_doc() {
  [ -n "\${VERCEL_API_KEY:-}" ] || { echo "traffic-snapshot: VERCEL_API_KEY is not set (try: source ~/.zshrc)" >&2; exit 1; }
  echo "# read" >"\$doc"
  echo "growth-read: wrote \$doc" >&2
  echo "\$doc"
}
case "\$(cat "\$control/mode")" in
  write) write_doc ;;
  exists) echo "growth-read: \$doc already exists" >&2; echo "\$doc"; exit 3 ;;
  exit3-no-read) echo "growth-read: something else" >&2; exit 3 ;;
  exit0-no-read) exit 0 ;;
  exit4-no-read) exit 4 ;;
  refused) echo "growth-read: WARNING: gsc-snapshot-x.md was not read: invented reason" >&2; write_doc; exit 4 ;;
  fail)
    printf 'gsc-snapshot: an API answered with %s in it\n' "\$VERCEL_API_KEY" >&2
    printf 'feed text \033]0;retitled\007 with escapes\n' >&2
    echo "growth-read: gsc-snapshot.sh failed; its message is above" >&2
    exit 1 ;;
  slow) touch "\$control/slow-started"; while [ ! -e "\$control/release" ]; do sleep 0.1; done; write_doc ;;
  litter) write_doc; touch "\$(dirname "\$0")/../litter" ;;
  *) exit 65 ;;
esac
STUB
}

# The stub accounts read: reports how it was run, then behaves as
# $CONTROL/accounts-mode says. It never reaches a network or a database.
write_stub_accounts() {
  cat >"$1" <<STUB
#!/usr/bin/env bash
control="$CONTROL"
{
  echo "args=\$*"
  echo "script=\$0"
  echo "cwd=\$(pwd -P)"
  echo "key=\${VERCEL_API_KEY:-unset}"
} >>"\$control/accounts-calls"
while [ \$# -gt 0 ]; do [ "\$1" = --out ] && out="\$2"; shift; done
case "\$(cat "\$control/accounts-mode")" in
  write) echo "# accounts" >"\$out/accounts-snapshot-\$(date -u +%Y-%m-%d)-totals.md" ;;
  fail)
    echo "accounts-snapshot: railway variables failed for service Postgres in production; check 'railway whoami'" >&2
    echo "target: production, host $DB_HOST port 6543, sslmode require" >&2
    echo "psql: error: connection to server at \"$DB_HOST\" (192.0.2.7), port 6543 failed: timeout" >&2
    echo "psql: error: could not translate host name \"$DB_HOST\" to address" >&2
    echo "with \$RAILWAY_TOKEN and postgres://u:$DB_PASSWORD@db.invalid/x in it" >&2
    exit 1 ;;
  hang) echo "accounts-snapshot: reading" >&2; sleep 300 & echo \$! >"\$control/accounts-child"; wait ;;
  *) exit 65 ;;
esac
STUB
}
echo write >"$CONTROL/accounts-mode"
accounts_today() { printf '%s/accounts-snapshot-%s-totals.md' "$OUT" "$(date -u +%Y-%m-%d)"; }

git init -q --bare -b main "$ORIGIN"
git init -q -b main "$SEED"
mkdir -p "$SEED/scripts"
printf 'docs/\n' >"$SEED/.gitignore"
printf 'tracked\n' >"$SEED/README"
cp "$JOB_SCRIPT" "$SEED/scripts/growth-read-job.sh"
write_stub_read "$SEED/scripts/growth-read.sh"
write_stub_accounts "$SEED/scripts/accounts-snapshot.sh"
sg add -A
sg commit -q -m one
sg remote add origin "$ORIGIN"
sg push -q origin main

git clone -q "$ORIGIN" "$MAIN" || { echo "could not clone the main checkout"; exit 1; }
mkdir -p "$OUT"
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
  # GROWTH_READ_JOB_FETCH_WAIT=0 keeps the fetch retries from sleeping.
  env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
    GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GROWTH_READ_JOB_FETCH_WAIT=0 \
    ${ACCOUNTS_LIMIT:+GROWTH_READ_JOB_ACCOUNTS_LIMIT="$ACCOUNTS_LIMIT"} \
    /bin/bash "$STATE/bootstrap.sh" "$MAIN" "$OUT" >"$TMP/bootstrap.out" 2>&1
}

begin() {
  # begin <case> <mode>: mark the log and the notifications, set the mode
  CASE="$1"
  echo "$2" >"$CONTROL/mode"
  LOG_MARK=0
  [ -f "$LOG" ] && LOG_MARK="$(wc -l <"$LOG" | tr -d ' ')"
  NOTIFY_MARK="$(wc -l <"$NOTIFY_LOG" | tr -d ' ')"
  rm -f "$CONTROL/last-read" "$CONTROL/read-calls" "$CONTROL/accounts-calls"
}

finish() {
  run_job
  STATUS=$?
  # The bootstrap's own output goes to the LaunchAgent's file, which nobody
  # reads; everything a run has to say belongs in the log.
  [ -s "$TMP/bootstrap.out" ] && fail "the bootstrap printed: $(cat "$TMP/bootstrap.out")"
  NEW_LOG="$(tail -n +"$((LOG_MARK + 1))" "$LOG" 2>/dev/null)"
  NEW_NOTIFY="$(tail -n +"$((NOTIFY_MARK + 1))" "$NOTIFY_LOG")"
}

expect_status() {
  [ "$STATUS" -eq "$1" ] || fail "expected exit $1, got $STATUS; bootstrap output: $(cat "$TMP/bootstrap.out")"
}

expect_entry() {
  # expect_entry <regex>: the run's first log line matches
  local first
  first="$(printf '%s\n' "$NEW_LOG" | grep -v '^    | ' | grep -v ' note: ' | head -n 1)"
  printf '%s\n' "$first" | grep -Eq -- "^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z $1\$" \
    || fail "expected the log entry to match: $1
got:
$NEW_LOG"
  [ "$(printf '%s\n' "$NEW_LOG" | grep -v '^    | ' | grep -vc ' note: ')" -eq 1 ] \
    || fail "expected exactly one entry for the run, got:
$NEW_LOG"
}

expect_log_text() {
  printf '%s\n' "$NEW_LOG" | grep -Fq -- "$1" || fail "expected the log to contain: $1; got: $NEW_LOG"
}

expect_quiet() {
  [ -z "$NEW_NOTIFY" ] || fail "expected no notification, got: $NEW_NOTIFY"
}

expect_one_notification() {
  local lines
  lines="$(printf '%s' "$NEW_NOTIFY" | grep -c .)"
  [ "$lines" -eq 1 ] || fail "expected one notification, got $lines: $NEW_NOTIFY"
  printf '%s\n' "$NEW_NOTIFY" | grep -Fq "display notification (item 1 of argv) with title \"Psychic Homily growth read\" ¦ -e ¦ end run ¦ The weekly growth read failed. See $LOG ¦ " \
    || fail "expected the fixed sentence naming the log, got: $NEW_NOTIFY"
}

expect_no_read() {
  [ ! -e "$CONTROL/read-calls" ] || fail "expected the read not to run"
}

expect_clean_after_run() {
  local listed
  listed="$(git -C "$MAIN" worktree list --porcelain | grep '^worktree ')"
  printf '%s\n' "$listed" | grep -Fq "worktree $STATE/" && fail "a job worktree is still registered: $listed"
  printf '%s\n' "$listed" | grep -Fxq "worktree $FOREIGN" || fail "the foreign worktree is gone"
  [ -e "$STATE/lock" ] || [ -L "$STATE/lock" ] && fail "the run lock was left behind"
  [ -e "$STATE/job.sh" ] && fail "the extracted job script was left behind"
  [ -z "$(ls -A "$STATE/runs" 2>/dev/null)" ] || fail "a run directory was left behind"
  [ "$(main_state)" = "$MAIN_BEFORE" ] || fail "the main checkout changed:$(diff <(printf '%s\n' "$MAIN_BEFORE") <(main_state))"
}

expect_no_secret_anywhere() {
  if grep -rFq -e "$SECRET" -e "$RAILWAY_SECRET" -e "$DB_PASSWORD" -e "$DB_HOST" -e "192.0.2.7" -- "$OUT" "$STATE" "$NOTIFY_LOG" "$PLIST" 2>/dev/null; then
    fail "the credential reached the log, the state directory, a notification or the plist"
  fi
}

plist_check() {
  # plist_check <weekday> <hour> <minute>
  plutil -convert json -o - "$PLIST" >"$TMP/plist.json" || { echo "the plist does not parse"; return; }
  python3 - "$TMP/plist.json" "$STATE" "$MAIN" "$OUT" "$JOB_PATH" "$LABEL" "$@" <<'PY'
import json, sys
path, state, repo, out, job_path, label, day, hour, minute = sys.argv[1:10]
with open(path) as handle:
    job = json.load(handle)
problems = []
def want(key, value):
    if job.get(key) != value:
        problems.append(f"{key} is {job.get(key)!r}, expected {value!r}")
want("Label", label)
want("ProgramArguments", ["/bin/bash", state + "/bootstrap.sh", repo, out])
want("StartCalendarInterval", {"Weekday": int(day), "Hour": int(hour), "Minute": int(minute)})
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
out_text="$(VERCEL_API_KEY="$SECRET" bash "$JOB_SCRIPT" install --repo "$MAIN" 2>&1)"
status=$?
[ "$status" -eq 0 ] || fail "install failed ($status): $out_text"
problems="$(plist_check 4 10 0)"
[ -z "$problems" ] || fail "plist: $problems"
plutil -lint "$PLIST" >/dev/null || fail "plutil -lint rejects the plist"
cmp -s "$BOOTSTRAP_SOURCE" "$STATE/bootstrap.sh" || fail "the installed bootstrap is not a copy of the repo's"
grep -Fq "VERCEL" "$PLIST" && fail "the plist mentions VERCEL"
expect_no_secret_anywhere
printf '%s\n' "$out_text" | grep -Fxq "  wrote $PLIST" || fail "install did not say it wrote the plist: $out_text"
printf '%s\n' "$out_text" | grep -Fq "  wrote $STATE/bootstrap.sh" || fail "install did not say it wrote the bootstrap: $out_text"
printf '%s\n' "$out_text" | grep -Fq "runs Thursday at 10:00 local time" || fail "install did not state the schedule: $out_text"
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

CASE="install with another weekday and time"
bash "$JOB_SCRIPT" install --repo "$MAIN" --weekday Mon --time 07:05 >/dev/null 2>&1 || fail "install failed"
problems="$(plist_check 1 7 5)"
[ -z "$problems" ] || fail "plist: $problems"
bash "$JOB_SCRIPT" install --repo "$MAIN" --weekday 7 --time 23:59 >/dev/null 2>&1 || fail "install failed"
problems="$(plist_check 0 23 59)"
[ -z "$problems" ] || fail "plist: $problems"

for bad in "--weekday funday" "--time 24:00" "--time 7:5" "--time 10" "--weekday"; do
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

CASE="install with the defaults again"
bash "$JOB_SCRIPT" install --repo "$MAIN" >/dev/null 2>&1 || fail "install failed"
problems="$(plist_check 4 10 0)"
[ -z "$problems" ] || fail "plist: $problems"

# ---------------------------------------------------------------- runs

begin "a successful run logs and does not notify" write
finish
expect_status 0
expect_entry "commit=${COMMIT_TWO:0:12} outcome=wrote path=$OUT/$DOC_NAME"
expect_quiet
[ -f "$OUT/$DOC_NAME" ] || fail "the read was not written"
grep -Fxq "head=$COMMIT_TWO" "$CONTROL/last-read" || fail "the read did not run origin/main's commit: $(cat "$CONTROL/last-read")"
grep -Fq "script=$STATE/worktrees/" "$CONTROL/last-read" || fail "the read did not run from the job's worktree: $(cat "$CONTROL/last-read")"
grep -Fxq "key=$SECRET" "$CONTROL/last-read" || fail "the read did not get the credential from ~/.zshrc"
expect_clean_after_run
expect_no_secret_anywhere
# The accounts read: the script of the same worktree, run in the main checkout,
# which is the directory the Railway CLI is linked from.
grep -Fxq "args=--production --totals-only --expect-project psychic-homily --out $OUT" "$CONTROL/accounts-calls" || fail "the accounts read got other arguments: $(cat "$CONTROL/accounts-calls")"
grep -Fxq "cwd=$MAIN" "$CONTROL/accounts-calls" || fail "the accounts read did not run in the main checkout: $(cat "$CONTROL/accounts-calls")"
grep -Fq "script=$STATE/worktrees/" "$CONTROL/accounts-calls" || fail "the accounts read did not run origin/main's script: $(cat "$CONTROL/accounts-calls")"
grep -Fxq "key=unset" "$CONTROL/accounts-calls" || fail "the accounts read got the Vercel key"
grep -Fxq "accounts-doc=$(basename "$(accounts_today)")" "$CONTROL/last-read" || fail "the accounts doc was not there for the read: $(cat "$CONTROL/last-read")"

begin "a totals doc already written today is not read again" write
rm -f "$OUT/$DOC_NAME"
echo fail >"$CONTROL/accounts-mode"
finish
expect_status 0
expect_entry "commit=${COMMIT_TWO:0:12} outcome=wrote path=$OUT/$DOC_NAME"
expect_quiet
[ ! -e "$CONTROL/accounts-calls" ] || fail "the accounts read ran a second time today"

accounts_lost="the accounts figures were not read \\(it exited 1; the end of its error output is below\\)"
begin "a failed accounts read keeps the read, logs, notifies and prints no secret" write
rm -f "$OUT/$DOC_NAME" "$(accounts_today)"
finish
expect_status 1
expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=$accounts_lost; the read itself: wrote path=$OUT/$DOC_NAME"
expect_log_text "    | accounts-snapshot: railway variables failed for service Postgres in production; check 'railway whoami'"
expect_log_text "    | with [RAILWAY_TOKEN] and [postgres URL] in it"
expect_log_text "    | target: production, host [address], sslmode require"
expect_log_text "    | psql: error: connection to server at [address] failed: timeout"
expect_log_text "    | psql: error: could not translate host name [address] to address"
expect_one_notification
[ -f "$OUT/$DOC_NAME" ] || fail "the read was lost with the accounts figures"
expect_clean_after_run
expect_no_secret_anywhere

begin "a failed accounts read beside an existing read still notifies" exists
finish
expect_status 1
expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=$accounts_lost; the read itself: already-exists path=$OUT/$DOC_NAME"
expect_one_notification
rm -f "$OUT/$DOC_NAME"

begin "both reads failing are one entry, with both errors" fail
finish
expect_status 1
expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=the read exited 1; the end of its error output is below; and $accounts_lost"
expect_log_text "    | growth-read: gsc-snapshot.sh failed; its message is above"
expect_log_text "    | with [RAILWAY_TOKEN] and [postgres URL] in it"
expect_one_notification
expect_no_secret_anywhere

echo hang >"$CONTROL/accounts-mode"
begin "an accounts read that hangs is stopped at its limit, children included" write
ACCOUNTS_LIMIT=2 finish
expect_status 1
expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=the accounts figures were not read \\(it was stopped after 2 seconds; the end of its error output is below\\); the read itself: wrote path=$OUT/$DOC_NAME"
expect_log_text "    | growth-read-job: stopped after 2 seconds"
expect_one_notification
[ -f "$OUT/$DOC_NAME" ] || fail "the read was lost with the accounts figures"
kill -0 "$(cat "$CONTROL/accounts-child")" 2>/dev/null && fail "the hung read's child is still running"
expect_clean_after_run
echo write >"$CONTROL/accounts-mode"

begin "this window's read already existing is a quiet success" exists
finish
expect_status 0
expect_entry "commit=${COMMIT_TWO:0:12} outcome=already-exists path=$OUT/$DOC_NAME"
expect_quiet
expect_clean_after_run

begin "exit 3 without naming an existing read is a failure" exit3-no-read
finish
expect_status 1
expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=the read exited 3 without naming a read in $OUT"
expect_one_notification
expect_clean_after_run

for mode in exit0-no-read exit4-no-read; do
  begin "$mode is a failure" "$mode"
  finish
  expect_status 1
  expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=the read exited ${mode:4:1} without naming a read in $OUT"
  expect_one_notification
  expect_clean_after_run
done

touch "$CONTROL/zsh-broken"
begin "a login shell that does not start the read logs its error and notifies" write
finish
expect_status 1
expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=the login shell did not start the read \\(exit 1\\); the end of its error output is below"
expect_log_text "    | stub zsh: a broken login profile"
expect_one_notification
expect_no_read
expect_clean_after_run
rm -f "$CONTROL/zsh-broken"

rm -f "$OUT/$DOC_NAME"
begin "a refused snapshot doc logs and notifies" refused
finish
expect_status 1
expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=the read was written but refused a snapshot doc; its reason is below and in the read path=$OUT/$DOC_NAME"
expect_log_text "    | growth-read: WARNING: gsc-snapshot-x.md was not read: invented reason"
expect_one_notification
expect_clean_after_run
rm -f "$OUT/$DOC_NAME"

begin "a failing read logs its error output, redacted, and notifies" fail
finish
expect_status 1
expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=the read exited 1; the end of its error output is below"
expect_log_text "    | gsc-snapshot: an API answered with [VERCEL_API_KEY] in it"
expect_log_text "    | growth-read: gsc-snapshot.sh failed; its message is above"
LC_ALL=C grep -q "$(printf '[\033\007]')" "$LOG" && fail "a control character reached the log"
printf '%s\n' "$NEW_NOTIFY" | grep -Fq "gsc-snapshot" && fail "error text reached the notification"
expect_one_notification
expect_clean_after_run
expect_no_secret_anywhere

write_zshrc without-key
begin "a missing credential logs and notifies" write
finish
expect_status 1
expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=the read exited 1; the end of its error output is below"
expect_log_text "    | traffic-snapshot: VERCEL_API_KEY is not set (try: source ~/.zshrc)"
expect_one_notification
expect_clean_after_run
write_zshrc with-key

mv "$ORIGIN" "$ORIGIN.away"
begin "a failed fetch logs, notifies and runs nothing" write
finish
expect_status 1
expect_entry "commit=- outcome=failed reason=git fetch origin failed 6 times in $MAIN .*"
expect_one_notification
expect_no_read
expect_clean_after_run

begin "a signal during the fetch retries logs, notifies and stops at once" write
started_at=$SECONDS
(exec env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GROWTH_READ_JOB_FETCH_WAIT=30 \
  /bin/bash "$STATE/bootstrap.sh" "$MAIN" "$OUT" >"$TMP/bootstrap.out" 2>&1) &
waiting=$!
BACKGROUND+=("$waiting")
for _ in $(seq 1 100); do pgrep -P "$waiting" -f 'sleep 30' >/dev/null 2>&1 && break; sleep 0.1; done
kill -TERM "$waiting"
wait "$waiting" 2>/dev/null
[ $((SECONDS - started_at)) -lt 25 ] || fail "the run did not stop until its retry wait ended"
NEW_LOG="$(tail -n +"$((LOG_MARK + 1))" "$LOG" 2>/dev/null)"
NEW_NOTIFY="$(tail -n +"$((NOTIFY_MARK + 1))" "$NOTIFY_LOG")"
expect_entry "commit=- outcome=failed reason=the run was interrupted \\(a shutdown, logout, uninstall or kill\\) before it logged"
expect_one_notification
expect_no_read
[ -L "$STATE/lock" ] && fail "the interrupted run left its lock"
mv "$ORIGIN.away" "$ORIGIN"

NOT_A_REPO="$TMP/not-a-repo"
NO_ORIGIN="$TMP/no-origin"
mkdir -p "$NOT_A_REPO"
git init -q "$NO_ORIGIN"
for repo in "$NOT_A_REPO" "$NO_ORIGIN"; do
  begin "a repo that cannot fetch is named as such, without retries: $repo" write
  env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
    GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_CEILING_DIRECTORIES="$TMP" GROWTH_READ_JOB_FETCH_WAIT=30 \
    /bin/bash "$STATE/bootstrap.sh" "$repo" "$OUT" >"$TMP/bootstrap.out" 2>&1
  STATUS=$?
  NEW_LOG="$(tail -n +"$((LOG_MARK + 1))" "$LOG" 2>/dev/null)"
  NEW_NOTIFY="$(tail -n +"$((NOTIFY_MARK + 1))" "$NOTIFY_LOG")"
  expect_status 1
  if [ "$repo" = "$NOT_A_REPO" ]; then
    expect_entry "commit=- outcome=failed reason=$repo is not a git checkout; run install again from the main checkout"
  else
    expect_entry "commit=- outcome=failed reason=$repo has no remote named origin"
  fi
  expect_one_notification
  expect_no_read
  [ -L "$STATE/lock" ] && fail "the run left its lock"
done

IN_REPO="$TMP/in-repo"
git init -q "$IN_REPO"
mkdir -p "$IN_REPO/tools"
cp "$STATE/bootstrap.sh" "$IN_REPO/tools/bootstrap.sh"
begin "a bootstrap run from inside a git work tree refuses" write
env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GROWTH_READ_JOB_FETCH_WAIT=0 \
  /bin/bash "$IN_REPO/tools/bootstrap.sh" "$MAIN" "$OUT" >"$TMP/bootstrap.out" 2>&1
STATUS=$?
NEW_LOG="$(tail -n +"$((LOG_MARK + 1))" "$LOG" 2>/dev/null)"
NEW_NOTIFY="$(tail -n +"$((NOTIFY_MARK + 1))" "$NOTIFY_LOG")"
expect_status 1
expect_entry "commit=- outcome=failed reason=this bootstrap is in a git work tree \\(.*\\), not in the state directory install writes; run the installed copy"
expect_one_notification
expect_no_read
[ "$(ls -A "$IN_REPO/tools")" = "bootstrap.sh" ] || fail "the refused run wrote into the work tree: $(ls -A "$IN_REPO/tools")"

begin "a second concurrent run does not start" slow
rm -f "$CONTROL/slow-started" "$CONTROL/release"
run_job &
first=$!
BACKGROUND+=("$first")
for _ in $(seq 1 300); do [ -e "$CONTROL/slow-started" ] && break; sleep 0.1; done
[ -e "$CONTROL/slow-started" ] || fail "the first run never started its read"
finish
expect_status 0
expect_entry "commit=- outcome=skipped reason=the run started by pid [0-9]+ is still going"
expect_quiet
[ "$(grep -c . "$CONTROL/read-calls")" -eq 1 ] || fail "the read ran more than once"
touch "$CONTROL/release"
wait "$first" || fail "the first run failed"
NEW_LOG="$(tail -n +"$((LOG_MARK + 1))" "$LOG")"
printf '%s\n' "$NEW_LOG" | grep -Eq "commit=${COMMIT_TWO:0:12} outcome=wrote path=" \
  || fail "the first run did not log its read: $NEW_LOG"
expect_clean_after_run
rm -f "$OUT/$DOC_NAME"

# A process whose command line names the bootstrap, as a live run's does.
bash -c 'while :; do sleep 1; done' bootstrap.sh &
live=$!
BACKGROUND+=("$live")
ln -s "$live $(( $(date +%s) - 2 * 86400 ))" "$STATE/lock"
begin "a run that holds the lock after a day is reported" write
finish
expect_status 1
expect_entry "commit=- outcome=failed reason=the run started by pid $live more than a day ago still holds the lock; if it is stuck, stop it with kill $live, .*"
expect_one_notification
expect_no_read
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
begin "a lock whose pid is now another process is stale" write
finish
expect_status 0
expect_entry "commit=${COMMIT_TWO:0:12} outcome=wrote path=$OUT/$DOC_NAME"
expect_log_text "note: took over the run lock left by pid $other, which is no longer running"
expect_quiet
expect_clean_after_run
kill "$other" 2>/dev/null
wait "$other" 2>/dev/null
rm -f "$OUT/$DOC_NAME"

bash -c 'exit 0' &
dead=$!
wait "$dead"
ln -s "$dead $(date +%s)" "$STATE/lock"
begin "a stale lock is taken over" write
finish
expect_status 0
expect_entry "commit=${COMMIT_TWO:0:12} outcome=wrote path=$OUT/$DOC_NAME"
expect_log_text "note: took over the run lock left by pid $dead, which is no longer running"
expect_quiet
expect_clean_after_run
rm -f "$OUT/$DOC_NAME"

ln -s "not a lock of ours" "$STATE/lock"
begin "a lock the job did not write is reported, not removed" write
finish
expect_status 1
expect_entry "commit=- outcome=failed reason=the run lock at $STATE/lock is not one this job wrote; remove it by hand after checking"
expect_one_notification
expect_no_read
[ "$(readlink "$STATE/lock")" = "not a lock of ours" ] || fail "the foreign lock was changed"
rm -f "$STATE/lock"

mkdir -p "$STATE/worktrees"
CRASHED="$STATE/worktrees/run-20261203T100000Z-4101"
mg worktree add --detach "$CRASHED" "$COMMIT_TWO"
mg worktree add -b lookalike "$STATE/worktrees/run-20261203T100000Z-4102" "$COMMIT_TWO"
mg worktree add --detach "$STATE/worktrees/someone-else" "$COMMIT_TWO"
begin "a worktree left by a crashed run is removed; ones that are not the job's are not" write
finish
expect_status 0
expect_entry "commit=${COMMIT_TWO:0:12} outcome=wrote path=$OUT/$DOC_NAME"
expect_quiet
[ -e "$CRASHED" ] && fail "the crashed run's worktree is still there"
for kept in run-20261203T100000Z-4102 someone-else; do
  git -C "$MAIN" worktree list --porcelain | grep -Fxq "worktree $STATE/worktrees/$kept" \
    || fail "a worktree that is not the job's was removed: $kept"
  mg worktree remove "$STATE/worktrees/$kept"
done
mg branch -D lookalike
expect_clean_after_run
rm -f "$OUT/$DOC_NAME"

LITTERED="$STATE/worktrees/run-20261203T100000Z-4103"
mg worktree add --detach "$LITTERED" "$COMMIT_TWO"
touch "$LITTERED/someone-was-here"
begin "a leftover worktree that will not come off is reported and left" write
finish
expect_status 1
expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=a worktree left by an earlier run would not come off without --force: $LITTERED; look inside it, then git worktree remove it"
expect_one_notification
expect_no_read
[ -e "$LITTERED/someone-was-here" ] || fail "the leftover worktree was removed by force"
git -C "$MAIN" worktree remove --force "$LITTERED" >/dev/null 2>&1

begin "a run whose own worktree will not come off fails, and says what the read did" litter
finish
expect_status 1
expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=the run's worktree would not come off without --force: $STATE/worktrees/run-[0-9TZ]+-[0-9]+; look inside it, then git worktree remove it; the read itself: wrote path=$OUT/$DOC_NAME"
expect_one_notification
for left in "$STATE"/worktrees/run-*; do
  [ -e "$left/litter" ] || fail "the littered worktree is not the one left: $left"
  git -C "$MAIN" worktree remove --force "$left" >/dev/null 2>&1
done
rm -f "$OUT/$DOC_NAME"

begin "a run stopped by a signal during the read logs once, notifies and stops the read" slow
rm -f "$CONTROL/slow-started" "$CONTROL/release"
# exec, so that $! is the bootstrap itself and the signal reaches it.
(exec env -i HOME="$HOME" PATH="$BIN:$JOB_PATH" TMPDIR="$TMPDIR" \
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GROWTH_READ_JOB_FETCH_WAIT=0 \
  /bin/bash "$STATE/bootstrap.sh" "$MAIN" "$OUT" >"$TMP/bootstrap.out" 2>&1) &
interrupted=$!
BACKGROUND+=("$interrupted")
for _ in $(seq 1 300); do [ -e "$CONTROL/slow-started" ] && break; sleep 0.1; done
[ -e "$CONTROL/slow-started" ] || fail "the run never started its read"
# Only the bootstrap gets the signal, as from `kill <pid>`. Should the read
# outlive it, the release below lets it finish, and the doc it writes shows it.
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
NEW_LOG="$(tail -n +"$((LOG_MARK + 1))" "$LOG")"
NEW_NOTIFY="$(tail -n +"$((NOTIFY_MARK + 1))" "$NOTIFY_LOG")"
expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=the run was interrupted \\(a shutdown, logout, uninstall or kill\\) before it logged"
expect_one_notification
[ -e "$OUT/$DOC_NAME" ] && fail "the read carried on after the run was stopped"
[ -L "$STATE/lock" ] && fail "the interrupted run left its lock"
rm -f "$OUT/$DOC_NAME"

# The stopped run's worktree and run directory are left; the next run clears
# them.
CASE="the frozen first bootstrap is unedited and names this job"
FROZEN="$SCRIPT_DIR/testdata/growth-read-job/bootstrap-v1.sh"
# An installed copy is never updated by a merge, so neither is this one: a
# change to the bootstrap is a new frozen copy beside it.
[ "$(cksum <"$FROZEN" | cut -d' ' -f1-2)" = "1238535314 10678" ] \
  || fail "bootstrap-v1.sh was edited; old installs still run the original"
frozen_job="$(sed -n 's/.*show "\$COMMIT_FULL:\([^"]*\)".*/\1/p' "$FROZEN")"
[ -n "$frozen_job" ] && [ "$SCRIPT_DIR/../$frozen_job" -ef "$JOB_SCRIPT" ] \
  || fail "the frozen bootstrap runs '$frozen_job', which is not this job; old installs would not find it"

CASE="the current job runs through the frozen first bootstrap"
cp "$STATE/bootstrap.sh" "$TMP/bootstrap.current"
cp "$FROZEN" "$STATE/bootstrap.sh"
begin "the current job runs through the frozen first bootstrap" write
finish
expect_status 0
expect_entry "commit=${COMMIT_TWO:0:12} outcome=wrote path=$OUT/$DOC_NAME"
expect_quiet
expect_clean_after_run
begin "the frozen first bootstrap still gets the failure notice owed" fail
finish
expect_status 1
expect_entry "commit=${COMMIT_TWO:0:12} outcome=failed reason=the read exited 1; the end of its error output is below"
expect_one_notification
cp "$TMP/bootstrap.current" "$STATE/bootstrap.sh"
rm -f "$OUT/$DOC_NAME"

printf '#!/bin/bash\nexit 7\n' >"$SEED/scripts/growth-read-job.sh"
sg commit -q -am "a broken job"
sg push -q origin main
begin "a job at origin/main that crashes is reported by the bootstrap" write
finish
expect_status 1
expect_entry "commit=[0-9a-f]{12} outcome=failed reason=the job at origin/main ended without logging its outcome \\(exit 7\\)"
expect_one_notification
expect_no_read

# shellcheck disable=SC2016
printf '#!/bin/bash\nprintf "%%s commit=%%s outcome=failed reason=stub\\n" "$6" "${5:0:12}" >>"$7"\nexit 7\n' \
  >"$SEED/scripts/growth-read-job.sh"
sg commit -q -am "a job that logs and then dies"
sg push -q origin main
begin "a job that logs and then dies gets no second entry" write
finish
expect_status 1
expect_entry "commit=[0-9a-f]{12} outcome=failed reason=stub"
expect_one_notification

sg rm -q scripts/growth-read-job.sh
sg commit -q -m "no job"
sg push -q origin main
begin "a job missing from origin/main is reported" write
finish
expect_status 1
expect_entry "commit=[0-9a-f]{12} outcome=failed reason=scripts/growth-read-job.sh is not in origin/main"
expect_one_notification
expect_no_read

cp "$JOB_SCRIPT" "$SEED/scripts/growth-read-job.sh"
sg add scripts/growth-read-job.sh
sg commit -q -m "the job again"
sg push -q origin main
COMMIT_LAST="$(git -C "$SEED" rev-parse HEAD)"
begin "a merge reaches the next run without a reinstall" write
finish
expect_status 0
expect_entry "commit=${COMMIT_LAST:0:12} outcome=wrote path=$OUT/$DOC_NAME"
grep -Fxq "head=$COMMIT_LAST" "$CONTROL/last-read" || fail "the read did not run the newest origin/main"
expect_clean_after_run

CASE="the main checkout is unchanged after every run"
[ "$(main_state)" = "$MAIN_BEFORE" ] || fail "the main checkout changed"
expect_no_secret_anywhere

# ---------------------------------------------------------------- status

CASE="status while loaded"
out_text="$(bash "$JOB_SCRIPT" status 2>&1)"
for want in "loaded: yes (gui/$(id -u)/$LABEL)" "launchd: state = not running" "schedule: Thursday at 10:00 local time" \
  "repo: $MAIN" "bootstrap: $STATE/bootstrap.sh" "log: $LOG" "last entries:" "$(tail -n 1 "$LOG")"; do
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

CASE="uninstall removes everything install created and keeps the log"
: >"$LAUNCHCTL_LOG"
bash "$JOB_SCRIPT" uninstall >"$TMP/out" 2>&1 || fail "uninstall failed: $(cat "$TMP/out")"
grep -Fxq "launchctl bootout gui/$(id -u)/$LABEL" "$LAUNCHCTL_LOG" || fail "uninstall did not unload the job"
[ "$(home_listing)" = "$HOME_BEFORE_INSTALL" ] \
  || fail "the home directory differs from before install:$(diff <(printf '%s\n' "$HOME_BEFORE_INSTALL") <(home_listing))"
[ -f "$LOG" ] || fail "uninstall removed the log"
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
  echo "growth-read-job_test: $FAILURES failure(s)"
  exit 1
fi
echo "growth-read-job_test: all cases passed"
