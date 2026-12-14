#!/usr/bin/env bash
# Usage: source common.sh <repo-root> from a journey helper.
source "$HERE/env.sh" "$@"
set -uo pipefail
umask 077
T= hubpid= dpid= fail=0
# Stop every background job of this shell: TERM, up to 5 s, then KILL.
stop_children() {
  local pid pids alive i
  pids=$(jobs -p)
  for pid in $pids; do kill -TERM "$pid" 2>/dev/null; done
  for ((i=0; i<25; i++)); do
    alive=
    for pid in $pids; do kill -0 "$pid" 2>/dev/null && alive=yes; done
    [ -n "$alive" ] || break
    sleep 0.2
  done
  for pid in $pids; do kill -KILL "$pid" 2>/dev/null; done
  wait 2>/dev/null
}
# Remove the run's directory, also when a test left a directory without write permission.
remove_tmp() {
  [ -n "$T" ] || return 0
  rm -rf "$T" 2>/dev/null || { chmod -R u+rwx "$T" 2>/dev/null; rm -rf "$T"; }
  [ ! -e "$T" ]
}
cleanup() {
  trap '' INT TERM HUP QUIT
  stop_children
  remove_tmp || { echo "FAIL could not remove $T" >&2; exit 2; }
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP
trap 'exit 131' QUIT
ROOT=$(cd "$1" && pwd -P) && [ "$ROOT" -ef "$1" ] || exit 1
T=$(mktemp -d "${TMPDIR:-/tmp}/openplexer-drive.XXXXXX") || exit 1
real=$(cd "$T" && pwd -P) || exit 1
T=$real
case $ROOT$T in
  *[!A-Za-z0-9_./+@%=-]*)
    echo 'FAIL the checkout and $TMPDIR may contain only ASCII letters, digits and _ . / + @ % = -' >&2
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
      sed -E 's/Bearer[[:blank:]]+[^[:space:]]+/Bearer REDACTED/g; s/[A-Za-z0-9+\/_=-]{32,}/REDACTED/g'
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
  port=$(node -e 'const s=require("net").createServer().listen(0,"127.0.0.1",()=>{console.log(String(s.address().port));s.close()})') || exit 1
  O=http://127.0.0.1:$port
  "$HUBBIN" serve -data-dir "$D" -listen "127.0.0.1:$port" >"$T/hub.log" 2>&1 & hubpid=$!
  waitfor curl --noproxy 127.0.0.1 -fsS --max-time 1 "$O/.well-known/jwks.json" -o "$T/jwks.json" &&
    kill -0 "$hubpid" 2>/dev/null || { echo "FAIL hub not ready"; exit 1; }
}

stop_process() {
  local i
  kill -TERM "$1" || return 1
  {
    for ((i=0; i<25; i++)); do kill -0 "$1" || break; sleep 0.2; done
    kill -KILL "$1"
    wait "$1"
  } 2>/dev/null
}
