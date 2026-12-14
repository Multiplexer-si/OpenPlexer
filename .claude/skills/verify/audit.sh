#!/usr/bin/env bash
# Usage: audit.sh <repo-root>   Verify shipped audit data after make build. Needs jq.
HERE=$(dirname "$0")
source "$HERE/common.sh" "$1"
A=$ROOT/spec/audit/v1
chain='^Chain is consistent from genesis \(3 records\)\. Completeness is '
step 0 "$chain"'not proven\.$' "$V" --export "$A/examples/export/three-records.json" --jwks /dev/null

F=$A/fixtures/checkpoint.json
S='.cases[]|select(.name=="checkpoint at the tip")'
jq -e '.shared.jwks' "$F" > "$T/jwks.json" &&
  jq -e "$S.input.export" "$F" > "$T/export.json" &&
  jq -ej "$S.input.checkpoints[0]" "$F" > "$T/cp.jws" || exit 1
verify() { "$V" --export "$1" --jwks "$T/jwks.json" --checkpoint "$2" "${@:3}"; }
step 0 "$chain"'proven through checkpoint count 3\.$' verify "$T/export.json" "$T/cp.jws"
step 0 '^\{"ok":true,"entries":3,"checkpoint_entries":3,"completeness":"through_checkpoint"\}$' verify "$T/export.json" "$T/cp.jws" --json
jq -r "$S.input.checkpoints[0]" "$F" > "$T/newline.jws" || exit 1
step 1 'rule K1' verify "$T/export.json" "$T/newline.jws"
jq '.entries[0].target="tampered"' "$T/export.json" > "$T/tampered.json" || exit 1
reject_tamper() { verify "$@" > /dev/null; }
step 1 '^record .* \(position [0-9]+\): rule A3: ' reject_tamper "$T/tampered.json" "$T/cp.jws"
exit "$fail"
