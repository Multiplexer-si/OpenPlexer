#!/usr/bin/env bash
# Usage: binaries.sh <repo-root>   Check the three programs after make build.
HERE=$(dirname "$0")
source "$HERE/common.sh" "$1"
export OPENPLEXER_HOME=$T/home

first() {
  local rc
  "$@" >"$T/output" 2>&1
  rc=$?
  sed -n '1p' "$T/output"
  return "$rc"
}
hub='^Usage: openplexer-hub <command> \[flags\]$'
verify='^Usage: openplexer-verify --export export\.json --jwks jwks\.json \[--checkpoint file\]\.\.\. \[--json\]$'
step 2 '^usage:$' first "$B"
step 2 '^usage:$' first "$B" bogus
step 2 '^usage:$' first "$B" --help
step 0 '^dev$' first "$B" --version
step 2 "$hub" first "$HUBBIN"
step 0 "$hub" first "$HUBBIN" -h
step 2 '^Unknown command "bogus"$' first "$HUBBIN" bogus
step 0 '^dev$' first "$HUBBIN" --version
step 2 "$verify" first "$V"
step 0 "$verify" first "$V" -h
step 2 '^flag provided but not defined: -bogus$' first "$V" --bogus
step 0 '^dev$' first "$V" --version
exit "$fail"
