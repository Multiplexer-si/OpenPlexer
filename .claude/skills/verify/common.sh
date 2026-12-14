#!/usr/bin/env bash
# Usage: source common.sh <repo-root> from a journey helper.
set -uo pipefail
umask 077
ROOT=$(cd "$1" && pwd -P) || exit 1
T=$(mktemp -d "${TMPDIR:-/tmp}/openplexer-drive.XXXXXX") || exit 1
hubpid= dpid= fail=0
cleanup() {
  local pid
  for pid in "$dpid" "$hubpid"; do
    [ -n "$pid" ] || continue
    kill -TERM "$pid" 2>/dev/null
    wait "$pid" 2>/dev/null
  done
  rm -rf "$T"
}
trap cleanup EXIT
T=$(cd "$T" && pwd -P) || exit 1
trap 'exit 130' INT
trap 'exit 143' TERM
case $ROOT$T in
  *[[:space:]]*|*"'"*|*'"'*|*'\'*)
    echo 'FAIL the checkout and $TMPDIR must not contain whitespace, single quotes, double quotes or backslashes' >&2
    exit 1;;
esac
unset OPENPLEXER_HOME CLAUDE_CONFIG_DIR CODEX_HOME
export HOME=$T/user XDG_CONFIG_HOME=$T/user/.config
mkdir "$HOME" || exit 1
B=$ROOT/bin/openplexer
HUBBIN=$ROOT/bin/openplexer-hub
V=$ROOT/bin/openplexer-verify
EX=$ROOT/spec/policy/v1/examples
FILES=$HERE/gate-files.cjs

# step <exit> <pattern> <command>... Show up to 20 redacted lines on failure.
step() {
  local want=$1 pattern=$2 rc label line
  shift 2
  label=$*
  label=${label//"$T"/\$T}
  label=${label//"$ROOT"\//}
  label=${label//"$HERE"\//}
  "$@" >"$T/result" 2>&1
  rc=$?
  if [ "$rc" = "$want" ] && {
    if [ "$pattern" = '^$' ]; then
      [ ! -s "$T/result" ]
    else
      grep -Eq -- "$pattern" "$T/result"
    fi
  }; then
    printf 'ok   exit=%s  %.180s\n' "$rc" "$label"
  else
    printf 'FAIL exit=%s want=%s pattern=/%s/  %.180s\n' "$rc" "$want" "$pattern" "$label"
    head -n 20 "$T/result" |
      while IFS= read -r line || [ -n "$line" ]; do
        line=${line//"$T"/\$T}
        line=${line//"$ROOT"\//}
        printf '    %s\n' "${line//"$HERE"\//}"
      done |
      sed -E 's/Bearer[[:blank:]]+[^[:space:]]+/Bearer REDACTED/g; s/[A-Za-z0-9_-]{32,}/REDACTED/g'
    fail=1
  fi
}

waitfor() {
  local i
  for ((i=0; i<50; i++)); do
    "$@" >/dev/null 2>&1 && return 0
    sleep 0.2
  done
  return 1
}

start_hub() {
  local port
  port=$(node -e 'const s=require("net").createServer().listen(0,"127.0.0.1",()=>{console.log(s.address().port);s.close()})') || exit 1
  O=http://127.0.0.1:$port
  "$HUBBIN" serve -data-dir "$D" -listen "127.0.0.1:$port" >"$T/hub.log" 2>&1 & hubpid=$!
  waitfor curl --noproxy 127.0.0.1 -fsS --max-time 1 "$O/.well-known/jwks.json" -o "$T/jwks.json" &&
    kill -0 "$hubpid" 2>/dev/null || { echo "FAIL hub not ready"; exit 1; }
}

stop_process() {
  kill -TERM "$1" || return 1
  wait "$1" 2>/dev/null
}
