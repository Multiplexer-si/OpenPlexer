#!/usr/bin/env bash
# Usage: team.sh <repo-root>   Connect, post and join after make build. Needs node, jq and curl.
HERE=$(dirname "$0")
source "$HERE/common.sh" "$1"
D=$T/hub
OP=$B
mkdir "$T/r1" "$T/r2" "$T/managers" || exit 1

# hub with a policy that gives mem-ana the role backend over api:src/**
{ "$HUBBIN" init -data-dir "$D" && "$HUBBIN" add-project -data-dir "$D" -id prj-shop -repo api && "$HUBBIN" add-member -data-dir "$D" -id mem-ana > "$T/ana.token"; } > "$T/bootstrap.out" 2> "$T/bootstrap.err" || { echo "FAIL hub bootstrap"; exit 1; }
jq -n '{areas:[{name:"backend",patterns:["api:src/**"]}],members:{"mem-ana":"backend"},project_id:"prj-shop",repos:["api"],roles:{backend:{exec:["npm test"],push:["api"],read:[],write:["backend"]}},version:1}' > "$T/bundle.json"
step 0 '^$' "$HUBBIN" publish-policy -data-dir "$D" -project prj-shop -file "$T/bundle.json"
start_hub
# connect a home
H=$T/home
step 1 'must use HTTPS except on loopback' "$OP" --home "$T/bad" configure --hub http://hub.example.com --project prj-shop --member mem-ana --keys "$T/jwks.json" --token-file "$T/ana.token"
step 0 '^$' "$OP" --home "$H" configure --hub "$O" --project prj-shop --member mem-ana --keys "$T/jwks.json" --token-file "$T/ana.token"
step 0 '^$' "$OP" --home "$H" configure --max-policy-age 1m
step 0 '^policy: verified$' "$OP" --home "$H" policy sync
step 0 '^maximum policy age: 1m0s$' "$OP" --home "$H" policy status
step 0 '^member: mem-ana, with the role backend$' "$OP" --home "$H" policy status
step 0 '^daemon heartbeat: unavailable$' "$OP" --home "$H" policy status
step 0 '"action":"policy.loaded"' tail -n 1 "$H/audit.jsonl"
step 0 '^allow: ' "$OP" --home "$H" policy check --repo api write src/app.ts
step 5 '^deny: ' "$OP" --home "$H" policy check --repo api write README.md

# daemon and a Room post
"$OP" --home "$H" daemon --quiet >"$T/daemon.err" 2>&1 & dpid=$!
waitfor test -s "$H/daemon.pid" || { echo "FAIL daemon.pid never appeared"; exit 1; }
step 0 '^daemon heartbeat: 20' "$OP" --home "$H" policy status
step 1 'cannot lock the Room cursor' "$OP" --home "$H" daemon --quiet
step 0 '^$' "$OP" --home "$H" room post < "$ROOT/spec/room/v1/examples/room-event/status.json"
waitfor grep -q 'Adding the discount field to the cart total' "$D/state.json"
step 0 '^[1-9]' grep -c 'Adding the discount field to the cart total' "$D/state.json"
cursor() { jq -se --arg origin "$O" 'length == 1 and (.[0] | (.last_seq | type) == "number" and .last_seq >= 1 and .hub_origin == $origin and .room == "prj-shop" and .member == "mem-ana")' "$H/room-cursor.json" 2>/dev/null; }
waitfor cursor
step 0 '^true$' cursor
step 0 '^$' stop_process "$dpid"
dpid=
step 0 '^$' test ! -e "$H/daemon.pid"
step 0 '^$' test ! -s "$T/daemon.err"
step 0 '^true$' cursor
# The daemon is the judge of its own cursor: it must start again from the stored file.
"$OP" --home "$H" daemon --quiet >"$T/daemon.err" 2>&1 & dpid=$!
step 0 '^$' waitfor test -s "$H/daemon.pid"
step 0 '^$' stop_process "$dpid"
dpid=
step 0 '^$' test ! -s "$T/daemon.err"
step 0 '^true$' cursor

# Model an absent service as in TestServiceHomeResolution. Never call a real manager.
printf '%s\n' '#!/bin/sh' 'echo "Could not find service"' 'exit 1' > "$T/managers/launchctl"
printf '%s\n' '#!/bin/sh' 'echo "LoadState=not-found"' 'exit 1' > "$T/managers/systemctl"
chmod +x "$T/managers/"* || exit 1
step 0 '^service: missing$' env PATH="$T/managers" "$OP" service status --home "$H"

create_invite() {
  "$HUBBIN" invite create -data-dir "$D" -origin "$O" -project prj-shop -member mem-new \
    -require-approval -expires-in 10m > "$T/link" 2> "$T/invite.err"
}
step 0 '^$' create_invite
step 0 '^$' grep -Eq '^http://127\.0\.0\.1:[0-9]+/join/[A-Za-z0-9_-]{43}#fp=[0-9a-f]{64}$' "$T/link"
step 0 '^Project prj-shop, member mem-new, hub role member$' cat "$T/invite.err"
step 0 '"member_id":"mem-new".*"state":"issued"' "$HUBBIN" invite list -data-dir "$D"
positional() { "$OP" join "$O/join/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA#fp=0000000000000000000000000000000000000000000000000000000000000000"; }
step 2 '^usage:$' positional
step 1 '^pending_approval: [0-9a-f]{32}$' "$OP" join --link-stdin --project-root "$T/r1" < "$T/link"
[ "$fail" = 0 ] || exit 1
ID=$(sed -n 's/^pending_approval: \([0-9a-f]\{32\}\)$/\1/p' "$T/result")
step 0 '"state":"pending_approval"' "$HUBBIN" invite list -data-dir "$D"
step 0 '"state":"approved"' "$HUBBIN" invite approve -data-dir "$D" -id "$ID"
step 0 '^policy: verified$' "$OP" join --link-stdin --project-root "$T/r1" < "$T/link"
cp "$T/result" "$T/joined" || exit 1
step 0 '^member: mem-new$' cat "$T/joined"
step 0 '^home: .*/\.openplexer/homes/[0-9a-f]{64}$' cat "$T/joined"
step 0 '^mem-new  role member  policy v1  last check-in ' "$HUBBIN" members -data-dir "$D" -project prj-shop
step 0 '"state":"redeemed"' "$HUBBIN" invite list -data-dir "$D"
joined_status() ( cd "$T/r1" && "$OP" policy status )
step 0 '^member: mem-new, who has no role in the policy$' joined_status
step 1 'already used \(HTTP 409\)' "$OP" join --link-stdin --project-root "$T/r2" < "$T/link"
step 0 '^discarded the pending join$' "$OP" join --discard-pending --project-root "$T/r2"

step 143 '^$' stop_process "$hubpid"
hubpid=
step 1 'the policy source is not available, and the policy in force stays' "$OP" --home "$H" policy sync
step 0 '^policy: verified$' "$OP" --home "$H" policy status
step 0 "^$" node "$FILES" age "$H/policy.json" 0.05 hub_confirmed_at
step 3 '^policy: stale$' "$OP" --home "$H" policy status
step 5 '^deny: the hub policy is stale' "$OP" --home "$H" policy check --repo api write src/app.ts
step 3 '^policy: stale$' "$OP" --home "$H" policy check-session
exit "$fail"
