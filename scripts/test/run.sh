#!/usr/bin/env bash
# Tests of scripts/jwd-refetch.sh and scripts/jwd-monthly.sh with stub hf
# and jwd commands: no request to JMA or the Hugging Face Hub. The scripts
# are copied into a temporary root, so the repository's .env is not read.
#
#   bash scripts/test/run.sh
set -u

src=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
root=$tmp/root
mkdir -p "$root/scripts" "$tmp/bin" "$tmp/work"
cp "$src/jwd-refetch.sh" "$src/jwd-monthly.sh" "$root/scripts/"
log=$tmp/calls.log

# hf: records its arguments; download writes a manifest, upload prints a
# commit URL.
cat >"$tmp/bin/hf" <<'EOF'
#!/usr/bin/env bash
echo "hf $*" >>"$CALLS"
if [ "$1" = download ]; then
  while [ $# -gt 0 ]; do
    if [ "$1" = --local-dir ]; then mkdir -p "$2" && echo '{}' >"$2/manifest.json"; fi
    shift
  done
fi
if [ "$1" = upload ]; then echo "url=https://huggingface.co/datasets/x/y/commit/0123abc"; fi
EOF
# jwd: records its arguments and the files of -dataset; exits with JWD_EXIT.
cat >"$tmp/bin/jwd" <<'EOF'
#!/usr/bin/env bash
echo "jwd $*" >>"$CALLS"
while [ $# -gt 0 ]; do
  if [ "$1" = -dataset ]; then echo "dataset $2" >>"$CALLS"; fi
  shift
done
exit "${JWD_EXIT:-0}"
EOF
chmod +x "$tmp/bin/hf" "$tmp/bin/jwd"

fails=0
# run <name> <want exit> <command...>: runs the command with the stubs and
# a 20 s limit, and checks its exit code.
run() {
  local name=$1 want=$2 code
  shift 2
  : >"$log"
  (cd "$tmp/work" && CALLS=$log PATH="$tmp/bin:$PATH" JWD_BIN="$tmp/bin/jwd" TMPDIR="$tmp" \
    HF_DATASET_REPO=${REPO:-test/repo} timeout 20 "$@" >"$tmp/out" 2>&1)
  code=$?
  if [ "$code" != "$want" ]; then
    echo "FAIL $name: exit $code, want $want"
    sed 's/^/  /' "$tmp/out"
    fails=$((fails + 1))
    return 1
  fi
  return 0
}
# expect <name> <pattern>: the calls must match the extended regex.
expect() {
  if ! grep -Eq -- "$2" "$log"; then
    echo "FAIL $1: no call matches $2"
    sed 's/^/  /' "$log"
    fails=$((fails + 1))
  fi
}
# refuse <name> <pattern>: no call may match.
refuse() {
  if grep -Eq -- "$2" "$log"; then
    echo "FAIL $1: a call matches $2"
    sed 's/^/  /' "$log"
    fails=$((fails + 1))
  fi
}

R=$root/scripts/jwd-refetch.sh
M=$root/scripts/jwd-monthly.sh
ok=(-stations "s47626,s47590" -from 2026-09-01 -to 2026-09-02)

# Wrong arguments stop before any download.
run "trailing -note" 2 "$R" "${ok[@]}" -note && refuse "trailing -note" '^hf'
run "unknown flag" 2 "$R" "${ok[@]}" -dataset /x && refuse "unknown flag" '^hf'
run "dry-run with a value" 2 "$R" "${ok[@]}" -dry-run=1 && refuse "dry-run with a value" '^hf'
run "positional" 2 "$R" "${ok[@]}" s1 && refuse "positional" '^hf'
run "flag name without a dash" 2 "$R" "${ok[@]}" dry-run && refuse "flag name without a dash" '^hf'
run "bad date" 2 "$R" -stations s1 -from 08-25-2026 -to 2026-09-02 && refuse "bad date" '^hf'
run "bad stations" 2 "$R" -stations "s1, s2" -from 2026-09-01 -to 2026-09-02 && refuse "bad stations" '^hf'
run "bad frequency" 2 "$R" "${ok[@]}" -frequency daily,minutely && refuse "bad frequency" '^hf'
run "missing -to" 2 "$R" -stations s1 -from 2026-09-01 && refuse "missing -to" '^hf'

# A dry run passes -dry-run to jwd and uploads nothing.
# removed <name>: the work directory jwd was given no longer exists.
removed() {
  local dir
  dir=$(sed -n 's/^dataset //p' "$log")
  if [ -z "$dir" ] || [ -e "$dir" ]; then
    echo "FAIL $1: the work directory '$dir' was not removed"
    fails=$((fails + 1))
  fi
}

if run "dry run" 0 "$R" "${ok[@]}" --dry-run; then
  expect "dry run" '^jwd .* refetch .*-dry-run'
  refuse "dry run" '^hf upload'
  removed "dry run"
fi

# A run downloads into a new temporary directory, runs jwd there with the
# given flags, uploads it with the note and removes it.
if run "run" 0 "$R" -stations=s47626 -from 2025-12-30 -to=2026-01-02 -frequency daily -note="JMA: wind" -allow-row-loss; then
  expect "run" '^hf download test/repo .*--local-dir '"$tmp"'/jwd-refetch\.'
  expect "run" 'daily/year=2025/data\.parquet'
  expect "run" '^jwd -interval 6s -min-interval 5s refetch -dataset '"$tmp"'/jwd-refetch\.[^ ]+ -stations s47626 -from 2025-12-30 -to 2026-01-02 -frequency daily -allow-row-loss$'
  expect "run" '^hf upload test/repo '"$tmp"'/jwd-refetch\.[^ ]+ \. --repo-type dataset --exclude \.cache/\* --delete \*/year=\*/\?\?\?\?-\?\?\.parquet --commit-message Refetch s47626 2025-12-30\.\.2026-01-02: JMA: wind$'
  removed "run"
fi

# jwd failing (e.g. exit code 8, row loss) uploads nothing.
JWD_EXIT=8 run "jwd fails" 8 "$R" "${ok[@]}" && refuse "jwd fails" '^hf upload' && removed "jwd fails"

# The environment wins over .env.
printf 'HF_DATASET_REPO=from/env-file\n' >"$root/.env"
REPO=from/environment run "env over .env" 0 "$R" "${ok[@]}" && expect "env over .env" '^hf upload from/environment '
rm "$root/.env"

# jwd-monthly.sh refuses a work directory with files of an earlier run;
# an empty one, or one with only the hf cache, is used.
mkdir -p "$tmp/m1/daily/year=2026" "$tmp/m2/.cache"
touch "$tmp/m1/daily/year=2026/2026-10.parquet" "$tmp/m2/.cache/x"
JWD_EXPORT_DIR=$tmp/m1 run "monthly, stale dir" 2 "$M" && refuse "monthly, stale dir" '^hf'
ln -s "$tmp/m1" "$tmp/m1link"
JWD_EXPORT_DIR=$tmp/m1link run "monthly, link to a stale dir" 2 "$M" && refuse "monthly, link to a stale dir" '^hf'
mkdir -p "$tmp/m5" && touch "$tmp/m5/.env"
JWD_EXPORT_DIR=$tmp/m5 run "monthly, dotfile" 2 "$M" && refuse "monthly, dotfile" '^hf'
touch "$tmp/m3"
JWD_EXPORT_DIR=$tmp/m3 run "monthly, file as dir" 2 "$M" && refuse "monthly, file as dir" '^hf'
JWD_EXPORT_DIR=$tmp/m2 run "monthly, cache only" 0 "$M" -dry-run && expect "monthly, cache only" '^jwd .*monthly -dataset '"$tmp"'/m2 -dry-run'
JWD_EXPORT_DIR=$tmp/m4 run "monthly, new dir" 0 "$M" -dry-run && expect "monthly, new dir" '^hf download'

if [ "$fails" -gt 0 ]; then
  echo "$fails failed"
  exit 1
fi
echo "ok"
