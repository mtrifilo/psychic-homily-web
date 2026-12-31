#!/usr/bin/env bash
# scripts/compare-settings.sh
#
# Compares the SHAPE of the backend's settings on stage and on production, and
# reports each difference that is not listed below with a reason. A setting with
# the same name can still behave differently: production's FRONTEND_URL had www
# and stage's did not, so a bug passed on stage and broke on production
# (PSY-3054).
#
# It prints setting names and shapes, never a value, with one exception: the
# on/off value of a switch (0, 1, true, false). A shape is: not set, empty, a
# switch, a number, text, or web addresses with their count and form (scheme,
# www, port, local computer, trailing slash).
#
# It can't see two texts or two addresses that differ only in content, such as a
# production setting that names stage's address. It doesn't read Vercel.
#
# Usage, from a folder linked to the Railway project (backend/ of the main
# checkout):
#   scripts/compare-settings.sh
#
# Exit codes:
#   0  every difference is listed below
#   1  a difference that is not listed
#   3  could not read the settings; nothing was compared
#
# scripts/compare-settings_test.sh is the self-test.

set -euo pipefail

# name | stage's shape | production's shape | reason
# A listed setting whose shape changes is reported again.
KNOWN='
CORS_ALLOWED_ORIGINS|list: text, 5 entries|5 web addresses: http local port, https, https www|each site names its own addresses
DISABLE_RADIO_FETCH|switch 1|not set|only production polls the radio stations
RATE_LIMIT_TRUSTED_PROXY_HOPS|not set|number|stage uses the default in the code
SENTRY_READ_TOKEN|not set|text|only production reads Sentry to send notices
WEBAUTHN_RP_ORIGINS|1 web address: https|2 web addresses: https, https www|only production has a www address
'

fail() { echo "ERROR: $1" >&2; exit 3; }

for bin in railway jq; do
  command -v "$bin" >/dev/null 2>&1 || fail "$bin not found on PATH"
done

read_settings() {
  local json
  json="$(railway variables --json -s "$1" -e "$2" 2>/dev/null)" ||
    fail "could not read $2's settings: is railway signed in, and this folder linked?"
  # Railway adds these itself, and they differ by nature.
  json="$(jq -ce 'objects | with_entries(select(.key | startswith("RAILWAY_") | not)) | select(length > 0)' \
    2>/dev/null <<<"$json")" || fail "railway returned no settings for $2"
  printf '%s\n' "$json"
}

stage="$(read_settings passionate-art stage)"
production="$(read_settings psychic-homily-web production)"

# Values reach jq on stdin: an argument would show in the process list.
rows="$(jq -rs '
  def trim: gsub("^\\s+|\\s+$"; "");
  def is_address: test("^https?://[^\\s,]+$");
  def form:
    [ (if startswith("https") then "https" else "http" end),
      (if test("^https?://(localhost|127\\.)") then "local" else empty end),
      (if test("^https?://www\\.") then "www" else empty end),
      (if test("^https?://[^/]*:[0-9]+(/|$)") then "port" else empty end),
      (if endswith("/") then "trailing slash" else empty end)
    ] | join(" ");
  def shape:
    if . == null then "not set"
    else tostring | trim
      | if . == "" then "empty"
        elif test("^(0|1|true|false)$"; "i") then "switch " + .
        elif test("^[0-9]+$") then "number"
        else (split(",") | map(trim)) as $parts
          | if ($parts | all(is_address)) then
              "\($parts | length) web address\(if ($parts | length) > 1 then "es" else "" end): "
              + ($parts | map(form) | unique | join(", "))
            elif ($parts | any(is_address)) then "list: text, \($parts | length) entries"
            else "text" end
        end
    end;
  .[0] as $stage | .[1] as $production
  | ($stage + $production | keys[]) as $name
  | ($stage[$name] | shape) as $s | ($production[$name] | shape) as $p
  | select($s != $p) | "\($name)|\($s)|\($p)"
' <<<"$stage
$production")" || fail "could not compare the settings"

known=0
new=0
while IFS= read -r row; do
  [ -n "$row" ] || continue
  case "$KNOWN" in
    *"
$row|"*) known=$((known + 1)) ;;
    *)
      new=$((new + 1))
      IFS='|' read -r name on_stage on_production <<<"$row"
      printf '%s\n  stage:      %s\n  production: %s\n' "$name" "$on_stage" "$on_production"
      ;;
  esac
done <<<"$rows"

if [ "$new" -gt 0 ]; then
  echo
  echo "$new unexplained difference(s), $known known. For each: make the two alike, or list it"
  echo "in scripts/compare-settings.sh with the reason."
  exit 1
fi
echo "No unexplained difference; $known known."
