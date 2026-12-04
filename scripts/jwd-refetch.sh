#!/usr/bin/env bash
# Applies a correction that JMA made to older data (docs/operations.md,
# "Announced corrections"): download from the Hugging Face Hub what
# jwd refetch needs (the metadata, all month files and the year files from
# the year of -from to yesterday's year), run it and upload what it wrote.
# No crawl state is needed.
#
#   scripts/jwd-refetch.sh -stations ID,... -from YYYY-MM-DD -to YYYY-MM-DD [-note TEXT] [jwd refetch flags]
#
# -note is put into the commit message (e.g. the announcement). Settings
# as in scripts/jwd-monthly.sh: HF_DATASET_REPO (required), HF_TOKEN,
# JWD_EXPORT_DIR (work directory, default ./dataset; must not contain Parquet
# files: everything in it is loaded and uploaded).
# Nothing is uploaded when jwd fails or with -dry-run. Exits with jwd's exit
# code (see README).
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
out=${JWD_EXPORT_DIR:-dataset}
if [ -x "$root/bin/jwd" ]; then jwd=$root/bin/jwd; else jwd=jwd; fi
if command -v hf >/dev/null; then
  hf=(hf)
else
  hf=(uvx --exclude-newer 2026-11-12T00:00:00Z --from huggingface_hub==2.4.0 hf)
fi

dry=false
from='' to='' stations='' note=''
args=()
while [ $# -gt 0 ]; do
  case "$1" in
    -note | --note)
      note=${2:-}
      shift 2
      continue
      ;;
    -dry-run | --dry-run | -dry-run=true | --dry-run=true) dry=true ;;
    -from | --from) from=${2:-} ;;
    -from=* | --from=*) from=${1#*=} ;;
    -to | --to) to=${2:-} ;;
    -to=* | --to=*) to=${1#*=} ;;
    -stations | --stations) stations=${2:-} ;;
    -stations=* | --stations=*) stations=${1#*=} ;;
  esac
  args+=("$1")
  shift
done
if [ -z "$from" ] || [ -z "$to" ] || [ -z "$stations" ]; then
  echo "usage: $0 -stations ID,... -from YYYY-MM-DD -to YYYY-MM-DD [-note TEXT] [jwd refetch flags]" >&2
  exit 2
fi

log() { echo "$(date -u '+%Y-%m-%dT%H:%M:%SZ') jwd-refetch: $*" >&2; }

# Adds a line to the job summary of GitHub Actions (after jwd's own).
summary() { if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then echo "$*" >>"$GITHUB_STEP_SUMMARY"; fi; }

# The years jwd refetch reads: from the year of -from to yesterday's year.
from_year=${from:0:4}
to_year=$(TZ=Asia/Tokyo date -d yesterday +%Y)
include=(--include manifest.json --include stations/stations.parquet
  --include homogeneity_breaks/homogeneity_breaks.parquet
  --include "daily/year=*/????-??.parquet" --include "hourly/year=*/????-??.parquet")
for ((y = from_year; y <= to_year; y++)); do
  include+=(--include "daily/year=$y/data.parquet" --include "hourly/year=$y/data.parquet")
done

# Files left in the work directory would be loaded too (e.g. a month file
# that has gone into its year file on the Hub) and duplicate rows.
if [ -n "$(find "$out" -name '*.parquet' -not -path '*/.cache/*' -print -quit 2>/dev/null)" ]; then
  echo "jwd-refetch: $out already has Parquet files; use an empty work directory (JWD_EXPORT_DIR)" >&2
  exit 2
fi

log "downloading the metadata, the month files and the year files $from_year-$to_year from $repo"
mkdir -p "$out"
"${hf[@]}" download "$repo" --repo-type dataset --local-dir "$out" "${include[@]}" >/dev/null || exit 1

"$jwd" -interval 6s -min-interval 5s refetch -dataset "$out" "${args[@]}"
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
