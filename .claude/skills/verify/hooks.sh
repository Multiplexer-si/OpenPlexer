#!/usr/bin/env bash
# Usage: hooks.sh <repo-root>   Exercise both hooks after make build. Needs node and jq.
HERE=$(dirname "$0")
source "$HERE/common.sh" "$1"
export OPENPLEXER_HOME=$T/home CLAUDE_CONFIG_DIR=$T/cc CODEX_HOME=$T/cx
P=$HOME/work/p
mkdir -p "$P/.git" "$HOME/work/bare" "$HOME/work/marked/.claude" || exit 1
count() { ls -A "$1" | wc -l | tr -d ' '; }
hook() {
  local agent=$1 event=$2 payload=$3
  printf %s "$payload" | "$B" hook "$agent" "$event" 2>"$T/hook.err"
  local rc=$?
  cat "$T/hook.err"
  return "$rc"
}
# denied <agent> <call> <regex>: the hook exits 0, writes nothing to stderr, and prints one JSON document that denies for that reason.
denied() {
  hook "$1" pre-tool "$2" > "$T/hook.out" || return
  test ! -s "$T/hook.err" || return
  node "$FILES" deny "$T/hook.out" "$3"
}
call() { printf '{"session_id":"ses-1","hook_event_name":"PreToolUse","tool_name":"%s","cwd":"%s","tool_input":%s}' "$1" "$2" "$3"; }

ALLOW=$(call Bash "$P" '{"command":"npm test"}')
DENY=$(call Write "$P" '{"file_path":"src/pages/cart.tsx","content":"x"}')
CXDENY=$(call apply_patch "$P" '{"command":"*** Begin Patch\n*** Add File: src/pages/cart.tsx\n+x\n*** End Patch"}')

step 0 '^true$' denied claude-code "$ALLOW" 'OpenPlexer has no policy loaded'
"$B" configure --keys "$EX/jwks/hub-keys.json" --member mem-ana && "$B" policy load "$EX/signed-bundle/message.json" >/dev/null || { echo "FAIL policy setup"; exit 1; }

for agent in claude-code codex; do
  f=$T/$agent.json; printf '{}' > "$f"
  step 0 "^installed the OpenPlexer hook of $agent in " "$B" install "$agent" --file "$f"
  step 0 "^$" grep -Fq "$B hook $agent pre-tool" "$f"
  cp "$f" "$f.once"
  step 0 'is already in .*, so nothing changed$' "$B" install "$agent" --file "$f"
  step 0 '^$' cmp "$f" "$f.once"
done
step 0 '"matcher": ?"Bash\|Edit\|NotebookEdit\|Write"' cat "$T/claude-code.json"
step 0 '"matcher": ?"Bash\|apply_patch"' cat "$T/codex.json"
step 0 "^2$" count "$OPENPLEXER_HOME/installs"

step 0 '^$' hook claude-code pre-tool "$ALLOW"
step 0 '^true$' denied claude-code "$DENY" '^OpenPlexer policy denied a write to src/pages/cart[.]tsx '
step 0 '^$' hook codex pre-tool "$ALLOW"
step 0 '^true$' denied codex "$CXDENY" '^OpenPlexer policy denied a write to src/pages/cart[.]tsx '
SELF=$(call Write "$P" '{"file_path":"'"$OPENPLEXER_HOME"'/policy.json","content":"x"}')
NOROOT=$(call Bash "$HOME/work/bare" '{"command":"npm test"}')
MARKED=$(call Bash "$HOME/work/marked" '{"command":"npm test"}')
step 0 '^true$' denied claude-code "$SELF" '^OpenPlexer blocked a write to '
step 0 '^true$' denied claude-code "$NOROOT" 'no project root above .*none holds [.]git, [.]claude, [.]codex, or [.]mcp[.]json'
step 0 '^$' hook claude-code pre-tool "$MARKED"
step 2 'the hook input is invalid JSON' hook claude-code pre-tool 'not json'
START="{\"session_id\":\"ses-1\",\"hook_event_name\":\"SessionStart\",\"source\":\"startup\",\"cwd\":\"$P\"}"
step 0 '^$' hook claude-code session-start "$START"
agents() { jq -r '"\(.action):\(.meta.agent // "-")"' "$OPENPLEXER_HOME/audit.jsonl" | tr '\n' ' '; }
step 0 '^policy\.unenforced:claude-code policy\.loaded:- policy\.allowed:claude-code policy\.denied:claude-code policy\.allowed:codex policy\.denied:codex policy\.allowed:claude-code $' agents
step 0 '^policy\.unenforced policy\.loaded policy\.allowed policy\.denied policy\.allowed policy\.denied policy\.allowed$' node "$FILES" log "$OPENPLEXER_HOME/audit.jsonl"

for agent in claude-code codex; do
  step 0 "^removed the OpenPlexer hook of $agent from " "$B" uninstall "$agent" --file "$T/$agent.json"
  step 0 '^true$' jq -se '. == [{}]' "$T/$agent.json"
done
step 0 "^0$" count "$OPENPLEXER_HOME/installs"
step 0 '^$' test ! -e "$CLAUDE_CONFIG_DIR"
step 0 '^$' test ! -e "$CODEX_HOME"
home_contents() { ls -A "$HOME" | tr '\n' ' '; }
step 0 '^work $' home_contents
exit "$fail"
