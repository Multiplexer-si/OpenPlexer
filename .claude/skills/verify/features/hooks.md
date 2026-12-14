# Claude Code and Codex hooks

## Sub-features

- `install` registers a command and records it under `<home>/installs/`. A second install leaves the file byte-identical.
- Claude Code matches Bash, Edit, NotebookEdit and Write. Codex matches Bash and apply_patch.
- `pre-tool` checks the call. `session-start` can report policy problems. `post-tool` and `session-end` handle implicit claims.

## How to get to it (user POV)

Start with the [local gate](gate.md) and an empty JSON object in a temporary file. Run `openplexer install <agent> --file <file>` for `claude-code` or `codex`. Pipe a PreToolUse JSON call into `openplexer hook <agent> pre-tool`. Finish with `openplexer uninstall <agent> --file <file>`.

## Driving it with verify.sh

Run `verify.sh <ref> build hooks`. Expect `hooks exit=0` and only `ok` steps in `hooks.log`. Both agents allow `npm test` and deny a write to `src/pages/cart.tsx`. The journey checks missing policy, protected paths, missing roots, malformed input, offline session start and linked audit actions. Uninstall restores `{}` and clears the records.

## Gotchas

- Inspect stdout. An allow is silent. A denial prints exactly one JSON document on stdout with `"permissionDecision":"deny"` and a reason. Both exit 0. In the journey's offline home, stderr is empty on exit 0. The journey checks this. If a connected home cannot queue the denial for the Room, the hook can deny with exit 0 and write `openplexer: cannot queue Room denial` to stderr. A refusal exits 2.
- Close stdin. The pre-tool watchdog exits 2 after four seconds.
- The hook reads no repo flag or Git remote. A write must pass in every repo. With the example bundle even `src/orders/cart.ts` falls in the frontend area in `web`. Use an exec for the allowed case.
- A working directory needs a discoverable checkout or a root recorded by `openplexer install <agent> --project <dir>` for either agent. Without either, exactly one directory on the path up to but excluding `$HOME` must hold `.claude`, `.codex` or `.mcp.json`.
- `--file` bypasses the default agent directories. The journey checks that neither agent directory appears and the fake `HOME` contains only `work`.
- Portable installation and session end can write under `$HOME/.openplexer`. Keep `HOME` isolated.
- `go run ./test/realagent run` needs signed-in agents and spends tokens. It is outside this skill. `make check` runs harness units only.
