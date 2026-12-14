#!/usr/bin/env bash
# Usage: verify.sh <ref> <journey>...   See SKILL.md for groups and prerequisites.
set -uo pipefail
umask 077
REF=${1:?ref}; shift
[ "$#" -gt 0 ] || { echo 'expected at least one journey' >&2; exit 2; }
HERE=$(dirname "$0")
HERE=$(cd "$HERE" && pwd -P) || exit 2
GO_BIN=${GO_BIN:-$HOME/.cache/pre-commit/repo6zv8u7zh/golangenv-default/.go/bin}
if [ -d "$GO_BIN" ]; then export PATH="$GO_BIN:$PATH"; fi
export GOTOOLCHAIN=local
REFERENCE=${REFERENCE:-$HOME/multiplexer}
if [ -n "${AJV_MODULES:-}" ]; then
  independent=yes
else
  independent=no
  AJV_MODULES=$REFERENCE/node_modules
fi
case $REFERENCE in /*) ;; *) REFERENCE=$PWD/$REFERENCE;; esac
case $AJV_MODULES in /*) ;; *) AJV_MODULES=$PWD/$AJV_MODULES;; esac
T=$(mktemp -d "${TMPDIR:-/tmp}/openplexer-verify.XXXXXX") || exit 2
WT=$T/tree
added=no
cleanup() {
  if [ "$added" = yes ]; then
    git -C "$HERE" worktree remove --force "$WT" || exit 2
  fi
  rm -rf "$T"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
EVIDENCE=${EVIDENCE:-$HOME/openplexer-verify-evidence/${REF//\//-}-$(date +%Y%m%d-%H%M%S)}
mkdir -p "$EVIDENCE" "$T/home" || exit 2
EVIDENCE=$(cd "$EVIDENCE" && pwd -P) || exit 2
echo "evidence: $EVIDENCE"
summary=$EVIDENCE/summary.txt
: > "$summary" || exit 2
unset OPENPLEXER_HOME CLAUDE_CONFIG_DIR CODEX_HOME
unset OPENPLEXER_BIN_DIR OPENPLEXER_REAL_SERVICE_TEST OPENPLEXER_CODEX_CANARY
fail=0
report() { echo "$*" | tee -a "$summary"; }
failure() { report "FAIL $1: $2"; fail=1; }
run() {
  local name=$1 rc
  shift
  "$@" > "$EVIDENCE/$name.log" 2>&1
  rc=$?
  report "$name exit=$rc"
  if [ "$rc" != 0 ]; then
    failure "$name" "${reason:-expected exit 0}"
    return 1
  fi
}

if ! command -v git >/dev/null; then
  echo 'git missing' > "$EVIDENCE/doctor.log"
  report 'doctor exit=1'
  failure doctor 'git missing'
  exit 1
fi
git -C "$HERE" fetch -q origin 2>/dev/null || report 'fetch failed, using local refs' >&2
git -C "$HERE" worktree add -q --detach "$WT" "$REF" || exit 2
added=yes
if command -v go >/dev/null; then
  GOMODCACHE=$(go env GOMODCACHE) || exit 2
  GOCACHE=$(go env GOCACHE) || exit 2
  export GOMODCACHE GOCACHE
fi
export HOME=$T/home XDG_CONFIG_HOME=$T/home/.config
cd "$WT" || exit 2
git rev-parse HEAD > "$EVIDENCE/head.txt" || exit 2

pin=7d80045a
reference_problem() {
  local head
  if [ ! -e "$REFERENCE/.git" ] && ! { [ "$1" = inventory ] && [ -f "$REFERENCE/HEAD" ] && [ -d "$REFERENCE/objects" ]; }; then
    echo 'no checkout at $REFERENCE'
  elif [ "$1" = inventory ]; then
    git -C "$REFERENCE" cat-file -e "$pin^{commit}" 2>/dev/null || echo "missing commit $pin"
  elif ! head=$(git -C "$REFERENCE" rev-parse HEAD 2>/dev/null) || [[ $head != "$pin"* ]]; then
    echo "wrong commit (need $pin)"
  elif [ ! -x "$REFERENCE/node_modules/.bin/tsx" ]; then
    echo 'node_modules/.bin/tsx missing'
  elif [ ! -f "$REFERENCE/packages/protocol/dist/index.js" ]; then
    echo 'packages/protocol/dist/index.js missing'
  elif ! git -C "$REFERENCE" diff --quiet HEAD -- packages/protocol/src apps/hub/src apps/daemon/src; then
    echo 'uncommitted changes in reference source'
  fi
}
problem() {
  if [ "$1" != spec-ajv ] || [ "$independent" = no ]; then
    local why
    why=$(reference_problem "$1")
    if [ -n "$why" ]; then echo "$why"; return; fi
  fi
  if [ "$1" = spec-ajv ] && [ ! -f "$AJV_MODULES/ajv/dist/2020.js" ]; then
    echo 'ajv 8 missing in AJV_MODULES'
  fi
}

# Probe the fixed Worker port without sending an HTTP request.
port_status() {
  node -e '
    const s = require("net").connect(8787, "127.0.0.1")
    s.on("connect", () => { s.destroy(); console.log("busy") })
    s.on("error", e => console.log(e.code === "ECONNREFUSED" ? "free" : "unknown"))
    s.setTimeout(2000, () => { s.destroy(); console.log("unknown") })'
}
doctor() {
  local tool missing= j why issues= port
  for tool in go node git curl jq; do
    if ! command -v "$tool" >/dev/null; then
      missing="$missing $tool"
    elif [ "$tool" = go ]; then
      go version
    else
      "$tool" --version
    fi
  done
  for j in extract inventory spec-ajv; do
    why=$(problem "$j")
    if [ -n "$why" ]; then issues="$issues $j will fail ($why)."; fi
  done
  echo "reference:${issues:- usable}"
  if grep -q 'REFERENCE_COMMIT = "7d80045a"' tools/extract/reference.ts; then
    echo 'extractor pin matches 7d80045a'
  else
    echo 'extractor pin differs from 7d80045a'
  fi
  port=$(port_status 2>/dev/null)
  echo "worker 127.0.0.1:8787 ${port:-unknown}"
  if [ -n "$missing" ]; then
    reason="missing:$missing"
    echo "$reason"
    return 1
  fi
  return 0
}
worker() {
  local port
  port=$(port_status)
  if [ "$port" != free ]; then
    failure worker "127.0.0.1:8787 ${port:-unknown} (must be free)"
    return
  fi
  cd "$WT/apps/hub-cloudflare" || { failure worker 'missing apps/hub-cloudflare'; return; }
  export WRANGLER_SEND_METRICS=false XDG_CONFIG_HOME=$PWD/.wrangler-home npm_config_cache=$PWD/.npm-cache
  export NO_PROXY=127.0.0.1 no_proxy=127.0.0.1
  run worker-npm-ci npm ci &&
    run worker-typecheck npm run typecheck &&
    run worker-unit npm run test:unit &&
    run worker-test npm test &&
    run worker-conformance scripts/conformance.sh
  cd "$WT" || exit 2
}
drive() {
  local j=$1 why reason=
  case $j in
    local) for j in doctor build binaries gate hooks audit hub team check; do drive "$j"; done;;
    all) drive local; drive spec-ajv; drive extract; drive inventory;;
    doctor) run doctor doctor;;
    build) run build make build;;
    binaries|gate|hooks|audit|hub|team) run "$j" "$HERE/$j.sh" "$WT";;
    check) run make-check env -u OPENPLEXER_BIN_DIR -u OPENPLEXER_REAL_SERVICE_TEST -u OPENPLEXER_CODEX_CANARY make check;;
    worker) worker;;
    spec-ajv|extract|inventory)
      why=$(problem "$j")
      if [ -n "$why" ]; then failure "$j" "$why"; return; fi
      case $j in
        spec-ajv) run spec-ajv node "$HERE/spec-ajv.cjs" "$WT" "$AJV_MODULES";;
        extract) run extract "$REFERENCE/node_modules/.bin/tsx" tools/extract/main.ts check --reference "$REFERENCE";;
        inventory) run inventory go run ./tools/checkinventory -reference "$REFERENCE";;
      esac;;
    *) report "unknown journey $j"; fail=1;;
  esac
}
for journey in "$@"; do drive "$journey"; done
exit "$fail"
