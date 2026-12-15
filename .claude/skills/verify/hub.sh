#!/usr/bin/env bash
# Usage: hub.sh <repo-root>   Drive the Go hub after make build. Needs node, jq and curl.
HERE=$(dirname "$0")
source "$HERE/common.sh" "$1"
D=$T/data
minimal=$EX/bundle/minimal.json
step 1 'read hub state|open hub lock' "$HUBBIN" members -data-dir "$D"
step 0 '^$' "$HUBBIN" init -data-dir "$D"
step 0 '^$' "$HUBBIN" add-project -data-dir "$D" -id prj-shop -repo api
add_member() { "$HUBBIN" add-member -data-dir "$D" -id mem-ana > "$T/ana.token"; }
step 0 '^$' add_member
step 0 '^$' grep -Eq '^[A-Za-z0-9_-]{43}$' "$T/ana.token"
jq '.repos=["api"]' "$minimal" > "$T/b.json" || exit 1
step 1 'bundle must target project "prj-shop" and its repository "api"' "$HUBBIN" publish-policy -data-dir "$D" -project prj-shop -file "$minimal"
step 0 '^$' "$HUBBIN" publish-policy -data-dir "$D" -project prj-shop -file "$T/b.json"
step 0 '^$' "$HUBBIN" publish-policy -data-dir "$D" -project prj-shop -file "$T/b.json"
[ "$fail" = 0 ] || exit 1
start_hub
public_keys() { jq -se 'length == 1 and (.[0] | keys == ["keys"] and (.keys | type == "array" and length >= 1) and all(.keys[]; (keys - ["alg","crv","kid","kty","use","x","y"]) == [] and .alg == "ES256" and .kty == "EC" and .crv == "P-256"))' "$T/jwks.json" 2>/dev/null; }
step 0 '^true$' public_keys
# No other command reads a fetched file that failed its shape check.
[ "$fail" = 0 ] || exit 1
url=$O/api/v1/projects/prj-shop/policy.bundle
authenticated() {
  local token
  token=$(<"$T/ana.token")
  printf 'Authorization: Bearer %s\n' "$token" |
    curl --noproxy 127.0.0.1 -s --header @- "$@" "$url" 2>/dev/null
}
step 0 '^401$' curl --noproxy 127.0.0.1 -s -o /dev/null -w '%{http_code}\n' "$url"
step 0 '^$' authenticated -f -D "$T/headers" -o "$T/signed.json"
step 0 '^$' grep -Eiq '^OpenPlexer-Policy-Version: 1[[:space:]]*$' "$T/headers"
signed_shape() { jq -se 'length == 1 and (.[0] | keys == ["bundle","signature","version"] and .version == 1 and .bundle.project_id == "prj-shop" and (.signature | test("^[A-Za-z0-9_-]+[.][A-Za-z0-9_-]+[.][A-Za-z0-9_-]{86}$")))' "$T/signed.json" 2>/dev/null; }
step 0 '^true$' signed_shape
[ "$fail" = 0 ] || exit 1
step 0 '^$' "$B" --home "$T/off" configure --keys "$T/jwks.json" --member mem-ana
cp "$T/signed.json" "$T/forged.json" || exit 1
step 0 '^$' node "$FILES" flip "$T/forged.json" signature
step 1 'the signature does not verify under the key' "$B" --home "$T/off" policy load "$T/forged.json"
step 0 '^policy: verified$' "$B" --home "$T/off" policy load "$T/signed.json"
step 0 '^mem-ana  role member  policy v1  last check-in ' "$HUBBIN" members -data-dir "$D"
A=$T/audit
step 0 '^$' "$HUBBIN" export-audit -data-dir "$D" -out "$A"
for f in checkpoint.jws export.json jwks.json; do step 0 '^$' test -s "$A/$f"; done
# The checkpoint must cover every entry that the export holds.
complete() {
  "$V" --export "$A/export.json" --jwks "$A/jwks.json" --checkpoint "$A/checkpoint.jws" --json |
    jq -se --slurpfile export "$A/export.json" '($export[0].entries | length) as $n | $n >= 1 and length == 1 and (.[0] | .ok == true and .entries == $n and .checkpoint_entries == $n and .completeness == "through_checkpoint")' 2>/dev/null
}
step 0 '^true$' complete
sed 's/"flagged":false/"flagged":true/' "$A/export.json" > "$T/tampered.json" || exit 1
step 1 '^record [0-9]+ \(position [0-9]+\): rule A3: ' "$V" --export "$T/tampered.json" --jwks "$A/jwks.json" --checkpoint "$A/checkpoint.jws"
step 1 'file exists' "$HUBBIN" export-audit -data-dir "$D" -out "$A"
step 0 '^$' "$HUBBIN" remove-member -data-dir "$D" -id mem-ana
step 0 '^401$' authenticated -o /dev/null -w '%{http_code}\n'
step 143 '^$' stop_process "$hubpid"
hubpid=
step 0 '^$' test ! -s "$T/hub.log"
exit "$fail"
