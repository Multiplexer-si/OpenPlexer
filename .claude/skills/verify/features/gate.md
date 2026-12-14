# Local policy gate

## Sub-features

- Home selection checks `--home` before the command, `$OPENPLEXER_HOME`, the current directory's registration in `~/.openplexer/projects.json`, then `~/.openplexer`.
- `configure` stores member, keys and `--stale-after-days`. It stores `--max-policy-age` but ignores it offline.
- A configured and loaded home uses `config.json`, `keys.json`, `policy.json`, `policy-floor.json`, `audit.jsonl` and `lock`.
- `policy load` rejects bad signatures, another project, rollback below the version floor and conflicting content at the same version.
- `policy status` reports verified (0), stale (3), absent or rejected (4). It prints the home path.
- Offline, `policy check-session` reports the same state and exit code without adding an audit record.
- `policy check [--agent <name>] [--session <id>] [--repo <repo>] <action> <target>` reports allow (0), deny (5) or no policy (4). The agent defaults to `openplexer`.

## How to get to it (user POV)

In a disposable home, run `openplexer configure --keys spec/policy/v1/examples/jwks/hub-keys.json --member mem-ana`. Run `openplexer policy load spec/policy/v1/examples/signed-bundle/message.json`. Try `openplexer policy check --repo api write src/orders/cart.ts`.

## Driving it with verify.sh

Run `verify.sh <ref> build gate`. Expect `gate exit=0` and only `ok` steps in `gate.log`. These cover both home selectors, absent policy, load, decisions, rejected loads, stale policy, reload, damaged storage and audit links.

## Gotchas

- A home without hub settings never calls a hub. The journey checks that `config.json` lacks `hub_url`, `project_id` and `token`.
- A refused load leaves the current policy in force. A rejected store leaves no usable policy.
- Aging unsigned `confirmed_at` by 25 hours exceeds the test's one-day limit. An allowed offline write still succeeds with a warning.
- The log helper checks IDs and links. It requires 64 lowercase hex digits in both `hash` and `prev_hash`. It does not recompute hashes.
