---
name: verify
description: Verify OpenPlexer at a git ref. Drive the CLI policy gate, agent hooks, hub sync, daemon, Room posts, service status, invites and join. Exercise the Go hub, Worker hub, offline audit verifier, repository checks, contracts and reference tools. Use for PR and branch verification.
---

# Verify OpenPlexer

- `openplexer` handles offline policy, hub connections, the daemon, Room posts, joining, agent hooks and service management.
- `openplexer-hub` serves the self-hosted Go hub and administers both hubs.
- `openplexer-verify` checks exported audit chains and checkpoints offline.
- `apps/hub-cloudflare` contains the Worker hub and its lead dashboard at `/admin/`.
- `spec/` holds the contracts. `tools/extract` and `tools/checkinventory` compare them and the inventory with the private TypeScript reference.

No journey runs a real service manager, starts a real agent, deploys to Cloudflare or opens the dashboard in a browser. Worker tests cover the dashboard. The service status check uses temporary stand-ins.

## Launch

From the repository root, choose a SHA or a ref such as `origin/main`.

```sh
.claude/skills/verify/verify.sh origin/main doctor
.claude/skills/verify/verify.sh HEAD build binaries gate hooks audit
.claude/skills/verify/verify.sh HEAD local
.claude/skills/verify/verify.sh HEAD all worker
```

The runner fetches `origin` and checks out the ref in a detached worktree under `$TMPDIR`. Git reads your configuration for both calls. The fetch updates your repository's remote-tracking refs. Git registers the worktree in your repository's `.git` until cleanup. If fetch fails, the runner warns and uses local refs. Check `head.txt` before trusting the result. The harness comes from the checkout that holds the script.

- `local` runs `doctor build binaries gate hooks audit hub team check`. It needs neither npm nor the reference.
- `all` adds `spec-ajv extract inventory` to `local`.
- Ask for `worker` by name. It runs alone on port 8787 and can take several minutes.

The runner and each shell helper start again with a known environment. They keep only these variables from your environment and set `LC_ALL=C`.

- `PATH`, `HOME`, `TMPDIR`, `USER`, `LOGNAME`, `SHELL`, `TERM`, `XDG_CONFIG_HOME`, and `SSH_AUTH_SOCK`
- `GO_BIN`, `REFERENCE`, `AJV_MODULES`, and `EVIDENCE`
- `GOPATH`, `GOMODCACHE`, `GOPROXY`, `GOPRIVATE`, `GONOPROXY`, `GONOSUMDB`, and `GOSUMDB`
- `http_proxy`, `https_proxy`, `no_proxy`, `HTTP_PROXY`, `HTTPS_PROXY`, and `NO_PROXY`
- `SSL_CERT_FILE`, `SSL_CERT_DIR`, and `NODE_EXTRA_CA_CERTS`

They remove all other variables and exported functions. Each run has a separate worktree, temporary directories and fake `HOME`. Go compiles into the run's temporary directory. The runner uses `$GOMODCACHE` if set. Otherwise, it uses `pkg/mod` under the first `$GOPATH` entry if that entry is an absolute path. The fallback is `~/go/pkg/mod` under your original home. Go downloads missing modules into that cache. The run ignores settings saved with `go env -w`.

The reset has limits.

- Bash reads `BASH_ENV`, `SHELLOPTS`, `BASHOPTS` and exported functions before it runs the first line of a script. The reset cannot undo what they do to that first shell. Start the runner without exporting these settings or functions.
- The run trusts every kept variable as you set it. That includes `PATH` and each program on it.
- The scripts mark a reset environment with `VERIFY_SKILL_ENV=clean`. Never set that variable yourself. Exporting it with the value `clean` skips the reset.
- The reset needs an `env` that supports `-0` and `-u`. If `env -0` prints nothing, the script stops with exit 2.

The Go hub journeys choose free loopback ports. Runs can go side by side except for `worker`. Give concurrent runs separate evidence directories.

- `GO_BIN` puts the directory containing Go first on `PATH`. It defaults to `$HOME/.cache/pre-commit/repo6zv8u7zh/golangenv-default/.go/bin`. If the directory is missing, the runner uses Go on `PATH`. It sets `GOTOOLCHAIN=local`.
- `REFERENCE` points to a read-only checkout. The fallback `~/multiplexer` requires a checkout you supply. For extraction, check out `7d80045a`, install dependencies and build the packages there beforehand.
- `AJV_MODULES` points to a `node_modules` directory containing ajv 8. Set it explicitly to run `spec-ajv` without the reference. It defaults to `$REFERENCE/node_modules`.
- `EVIDENCE` selects the output directory. The default is `~/openplexer-verify-evidence/<ref>-<YYYYmmdd-HHMMSS>/`. Use a fresh directory outside the temporary worktree.

## Doctor

Run `verify.sh <ref> doctor` first and whenever a result looks wrong. Doctor looks up `make` and checks the versions of Go, Node, Git, curl and jq. A missing tool or failed version command gives `FAIL doctor` in `summary.txt` and a nonzero exit. Git is required even to create the worktree.

Read `doctor.log` for versions, reference problems by journey, the extractor pin and the state of `127.0.0.1:8787`. Reference and port issues are advisory here. An unknown port state means the probe could not confirm availability. Worker requires a free port.

Doctor checks for `node_modules/.bin/tsx` and `packages/protocol/dist/index.js`. The extractor compares the built policy bundle schema to its source. Inventory only needs the Git objects at the pin.

## Drive

Journeys run in argument order. Put `build` before any binary helper. Every journey must exit 0. Helpers check individual expected errors. See the [feature map](features/README.md) for commands and pass criteria.

| Journey | What runs | Needs |
|---|---|---|
| `doctor` | Machine and reference checks | No build |
| `build` | `make build` | Go |
| `binaries` | Usage, errors and versions | Build |
| `gate` | Offline policy and linked audit records | Build, Node |
| `hooks` | Install, simulate calls and uninstall | Build, Node, jq |
| `audit` | Verify shipped examples and damaged copies | Build, jq |
| `hub` | Serve, fetch policy, export and revoke | Build, Node, jq, curl, loopback |
| `team` | Sync, daemon, Room, service status, invite, join and outage | Build, Node, jq, curl, loopback |
| `check` | `make check` with service, canary and binary overrides removed | Go, loopback |
| `worker` | Clean install, typecheck, unit tests, Worker tests and conformance | Go, Node, npm registry on every run because the worktree has its own npm cache, curl, OpenSSL, free port 8787 |
| `spec-ajv` | Independent schema validation | Node, ajv 8 |
| `extract` | `"$REFERENCE/node_modules/.bin/tsx" tools/extract/main.ts check --reference "$REFERENCE"` | Node, prepared reference |
| `inventory` | `go run ./tools/checkinventory -reference "$REFERENCE"` | Go, reference history |

Run a PR's journeys at the PR head. When main moved after CI ran, also run them on the head merged with `origin/main`. In your own worktree run `git merge --no-ff --no-edit origin/main`, then run the same journeys at `HEAD`.

## Evidence

- `head.txt` records the checked SHA.
- `summary.txt` records `<name> exit=<n>` for each command and `FAIL` for unexpected results or blocked prerequisites. Check uses `make-check`. Worker records each stage separately. A run passed only if it exits 0, `head.txt` holds the SHA you meant, and `summary.txt` has an `exit=0` line for every journey you asked for, including each stage of a group or Worker run. An exit code alone proves nothing. With an inherited `SHELLOPTS=noexec`, Bash runs no line of the script, exits 0 and writes no evidence.
- `<name>.log` holds command output or an `ok` or `FAIL` line per helper step. After `FAIL`, helpers show up to 20 indented lines of output with paths shortened. They redact bearer values and runs of 32 or more characters from `[A-Za-z0-9+/_=-]`, including standard Base64, tokens and join codes. Helpers never print the member token, the join link, a home's `config.json`, the hub's `state.json`, or a body fetched from the hub. When a helper inspects one of them, it uses `grep -q`, `grep -c`, or a `jq -e` check whose error text is discarded. curl writes a fetched body to a file or to `/dev/null`, and no curl error text reaches the log. `gate-files.cjs` changes a copy of the fetched policy, and none of its errors quotes a file. `hub` checks the shape of the fetched key set and policy first, and stops if a check fails. When a failed step shows the product's own output, it appears as printed, subject to the limits and redaction above. Never share credentials, join links or the contents of `config.json` or `state.json`. Keep credentials in temporary files. Never trace commands with secrets.
- Read `make-check.log` and `worker-*.log` before sharing them because they hold raw output from the project's tests and a failing test can print a credential it minted for its temporary hub.
- Quote the failing line and the exit code. A failure proves a defect only when the output shows the expected disagreement.
- For changes under `spec/` or `tools/extract`, run `extract` and `spec-ajv` as well as `make check`. CI lacks the reference.
- Prove a check can fail. Change one file in a disposable copy, rerun the check, quote the failure and revert the edit.

## Cleanup

Cleanup runs on exit and on INT, TERM, HUP or QUIT. It ignores further signals. Each helper sends TERM to every background job and sends KILL to any still running after five seconds. The helpers remove their temporary directories. The runner removes its worktree and temporary directory. After any attempt to add a worktree, cleanup asks Git to remove it. If that removal fails and the add succeeded, the tree still exists on disk, or Git still lists it, the runner prints a warning. Run `git worktree prune` in your repository after that warning. If the temporary directory remains, the runner prints a message for it too. Either problem makes the run exit 2. Cleanup never deletes `$EVIDENCE`.

After a hard kill, use `git worktree list | grep openplexer-verify`. Confirm the path belongs to the interrupted run before using `git worktree remove --force <path>`.

## Helpers

Run these from the skill directory. The six binary helpers also work on any checkout after `make build`. The checkout path and `$TMPDIR` can contain only ASCII letters, digits and the characters `_ . / + @ % = -` (without the spaces).

- `./verify.sh <ref> <journey>...` runs the journeys.
- `./binaries.sh <repo-root>` checks first lines and exit codes.
- `./gate.sh <repo-root>` exercises local policy.
- `./hooks.sh <repo-root>` tests both agents with synthetic input.
- `./audit.sh <repo-root>` checks chains and checkpoints.
- `./hub.sh <repo-root>` exercises the Go hub.
- `./team.sh <repo-root>` connects two homes to one temporary hub.
- `env.sh` is internal. Both `verify.sh` and `common.sh` source it to set the environment.
- `source ./common.sh <repo-root>` is internal to those helpers. They set `HERE` to the skill directory first. It owns isolation, cleanup and `step <exit> <pattern> <command>...`.
- `node gate-files.cjs flip <file> <key>` changes the JWS signature in a temporary copy.
- `node gate-files.cjs deny <file> <regex>` prints `true` when the file is strict UTF-8 without a byte order mark and `JSON.parse` reads it as one document that denies a `PreToolUse` call with a matching reason. Otherwise it prints `false`. Like `JSON.parse`, it keeps the last of two equal keys.
- `node gate-files.cjs age <file> <hours> [key]` ages `confirmed_at` by default. Team selects `hub_confirmed_at`.
- `node gate-files.cjs log <file>` checks links and prints action names.
- A `gate-files.cjs` error names the operation and never quotes the file.
- `node spec-ajv.cjs <repo-root> <node_modules>` checks the contracts with ajv 8.
