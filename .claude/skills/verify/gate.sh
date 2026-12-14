#!/usr/bin/env bash
# Usage: gate.sh <repo-root>   Drive the offline gate after make build. Needs node.
HERE=$(dirname "$0")
source "$HERE/common.sh" "$1"
export OPENPLEXER_HOME=$T/home

step 4 '^policy: absent$' "$B" policy status
step 4 '^no policy: ' "$B" policy check --repo api write src/orders/cart.ts
step 4 '^policy: absent$' "$B" policy check-session

step 0 '^$' "$B" configure --keys "$EX/jwks/hub-keys.json" --member mem-ana --stale-after-days 1
step 1 '^0$' grep -cE '"(hub_url|project_id|token)"' "$OPENPLEXER_HOME/config.json"
step 0 '^policy: verified$' "$B" policy load "$EX/signed-bundle/message.json"
step 0 '^member: mem-ana, with the role backend$' "$B" policy status
step 0 '^policy: verified$' env -u OPENPLEXER_HOME "$B" --home "$OPENPLEXER_HOME" policy status
step 0 '^home: ' "$B" policy status
step 0 '^allow: ' "$B" policy check --repo api write src/orders/cart.ts
step 5 '^deny: ' "$B" policy check --repo web write src/pages/cart.tsx
step 5 '^deny: ' "$B" policy check write src/orders/cart.ts
step 0 '^allow: ' "$B" policy check exec 'npm test -- --watch'

cp "$EX/signed-bundle/message.json" "$T/tampered.json"
node "$FILES" flip "$T/tampered.json" signature || exit 1
step 1 'the bundle is rejected, and the policy in force stays: the signature does not verify under the key' "$B" policy load "$T/tampered.json"
step 1 'not available' "$B" policy load "$T/no-such-bundle.json"
step 0 '^policy: verified$' "$B" policy status

node "$FILES" age "$OPENPLEXER_HOME/policy.json" 25 || exit 1
step 3 '^policy: stale$' "$B" policy status
step 3 '^policy: stale$' "$B" policy check-session
step 0 'the policy is stale' "$B" policy check --repo api write src/orders/cart.ts
step 0 '^policy: verified$' "$B" policy load "$EX/signed-bundle/message.json"
step 0 '^policy: verified$' "$B" policy status

node "$FILES" flip "$OPENPLEXER_HOME/policy.json" token || exit 1
step 4 '^policy: rejected$' "$B" policy status
step 4 '^no policy: ' "$B" policy check --repo api write src/orders/cart.ts

step 0 '^policy\.unenforced policy\.loaded policy\.allowed policy\.denied policy\.denied policy\.allowed policy\.rejected policy\.allowed policy\.confirmed policy\.unenforced$' node "$FILES" log "$OPENPLEXER_HOME/audit.jsonl"

exit $fail
