#!/usr/bin/env bash
# Applies a correction that JMA made to older data (docs/operations.md,
# "Announced corrections"): download from the Hugging Face Hub what
# jwd refetch needs (the metadata, all month files and the year files from
# the year of -from, or of the oldest month file, to yesterday's year), run
# it and upload what it wrote. No crawl state is needed.
#
#   scripts/jwd-refetch.sh -stations ID,... -from YYYY-MM-DD -to YYYY-MM-DD
#     [-frequency daily,hourly] [-note TEXT] [-allow-row-loss] [-dry-run]
#
# -note is put into the commit message (e.g. the announcement). The work
# directory is a new temporary directory (under TMPDIR), removed at the
# end: everything in it is loaded and uploaded, so it must not hold files
# of an earlier run. Settings from the environment or .env in the
# repository root (the environment wins): HF_DATASET_REPO (required),
# HF_TOKEN (otherwise the token of `hf auth login`), JWD_BIN (the jwd
# binary; default ./bin/jwd, else jwd on PATH). Nothing is uploaded when jwd
# fails or with -dry-run. Exits with jwd's exit code (see docs/crawler.md),
# or 2 for wrong arguments.
#
# Do not run it while a daily or monthly run may be running (from its
# download to its upload): the last upload wins. On GitHub, prefer the
# released image; see docs/operations.md.
set -u

root=$(cd "$(dirname "$0")/.." && pwd)
if [ -f "$root/.env" ]; then
  # Variables set in the environment take precedence over .env.
  env_before=$(export -p)
  set -a
  # shellcheck disable=SC1091
  . "$root/.env"
  set +a
  eval "$env_before"
fi
repo=${HF_DATASET_REPO:?HF_DATASET_REPO is not set}
if [ -n "${JWD_BIN:-}" ]; then
  jwd=$JWD_BIN
elif [ -x "$root/bin/jwd" ]; then
  jwd=$root/bin/jwd
else
  jwd=jwd
fi
if command -v hf >/dev/null; then
  hf=(hf)
else
  hf=(uvx --exclude-newer 2026-11-12T00:00:00Z --from huggingface_hub==2.4.0 hf)
fi

usage() {
  echo "usage: $0 -stations ID,... -from YYYY-MM-DD -to YYYY-MM-DD [-frequency daily,hourly] [-note TEXT] [-allow-row-loss] [-dry-run]" >&2
  exit 2
}
fail() {
  echo "jwd-refetch: $*" >&2
  exit 2
}

# Only these flags are accepted, so that the script and jwd agree on what
# runs (e.g. whether it is a dry run) and where (-dataset is the script's).
dry=false allow=false
from='' to='' stations='' freq='daily,hourly' note=''
while [ $# -gt 0 ]; do
  [[ $1 == -* ]] || fail "unknown argument: $1"
  flag=${1#-}
  flag=${flag#-}
  case "$flag" in
    dry-run) dry=true ;;
    allow-row-loss) allow=true ;;
    stations=* | from=* | to=* | frequency=* | note=*)
      val=${flag#*=}
      flag=${flag%%=*}
      ;;
    stations | from | to | frequency | note)
      [ $# -ge 2 ] || fail "-$flag needs a value"
      val=$2
      shift
      ;;
    *) fail "unknown argument: $1" ;;
  esac
  case "$flag" in
    stations) stations=$val ;;
    from) from=$val ;;
    to) to=$val ;;
    frequency) freq=$val ;;
    note) note=$val ;;
  esac
  shift
done
[ -n "$from" ] && [ -n "$to" ] && [ -n "$stations" ] || usage
date_re='^[0-9]{4}-[0-9]{2}-[0-9]{2}$'
[[ $from =~ $date_re ]] || fail "-from must be YYYY-MM-DD: $from"
[[ $to =~ $date_re ]] || fail "-to must be YYYY-MM-DD: $to"
[[ $stations =~ ^[a-z0-9]+(,[a-z0-9]+)*$ ]] || fail "-stations must be IDs separated by commas: $stations"
[[ $freq =~ ^(daily|hourly)(,(daily|hourly))*$ ]] || fail "-frequency must be daily, hourly or both: $freq"

log() { echo "$(date -u '+%Y-%m-%dT%H:%M:%SZ') jwd-refetch: $*" >&2; }

# Adds a line to the job summary of GitHub Actions (after jwd's own).
summary() { if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then echo "$*" >>"$GITHUB_STEP_SUMMARY"; fi; }

# The years jwd refetch reads: from the year of -from, or of the oldest
# month file if earlier (the month two months before today's month, JST),
# to yesterday's year.
month=$(TZ=Asia/Tokyo date +%Y-%m-01)
oldest_year=$(date -d "$month -2 months" +%Y)
to_year=$(TZ=Asia/Tokyo date -d yesterday +%Y)
[ -n "$oldest_year" ] && [ -n "$to_year" ] || fail "date failed (GNU date is needed)"
from_year=$((10#${from:0:4}))
if [ "$oldest_year" -lt "$from_year" ]; then from_year=$oldest_year; fi
include=(--include manifest.json --include stations/stations.parquet
  --include homogeneity_breaks/homogeneity_breaks.parquet
  --include "daily/year=*/????-??.parquet" --include "hourly/year=*/????-??.parquet")
for ((y = from_year; y <= to_year; y++)); do
  include+=(--include "daily/year=$y/data.parquet" --include "hourly/year=$y/data.parquet")
done

out=$(mktemp -d "${TMPDIR:-/tmp}/jwd-refetch.XXXXXX") || exit 1
trap 'rm -rf "$out"' EXIT

log "downloading the metadata, the month files and the year files $from_year-$to_year from $repo"
"${hf[@]}" download "$repo" --repo-type dataset --local-dir "$out" "${include[@]}" >/dev/null || exit 1

args=(-dataset "$out" -stations "$stations" -from "$from" -to "$to" -frequency "$freq")
[ "$allow" = false ] || args+=(-allow-row-loss)
[ "$dry" = false ] || args+=(-dry-run)
"$jwd" -interval 6s -min-interval 5s refetch "${args[@]}"
code=$?
log "jwd refetch exit=$code"
if [ "$code" -ne 0 ] || [ "$dry" = true ]; then
  exit "$code"
fi

msg="Refetch $stations $from..$to"
[ -z "$note" ] || msg="$msg: $note"
log "uploading to $repo ($msg)"
res=$("${hf[@]}" upload "$repo" "$out" . --repo-type dataset \
  --exclude ".cache/*" \
  --delete "*/year=*/????-??.parquet" \
  --commit-message "$msg") || {
  summary "**Upload to $repo failed.**"
  exit 1
}
echo "$res"
url=$(grep -o 'https://huggingface.co/[^ ]*/commit/[0-9a-f]*' <<<"$res" | tail -n 1)
summary "Uploaded to $repo: ${url:-$res}"
log "uploaded"
