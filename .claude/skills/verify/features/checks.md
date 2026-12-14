# Repository checks

## Sub-features

- `make check` runs `gofmt -l` over Go files outside `node_modules`, excluding dot-prefixed filenames. It runs `go vet ./...` and `go test -count=1 ./...`.
- `apps/openplexer` tests CLI behavior, hooks, installation and freshness over loopback. `apps/openplexer-hub` and `apps/openplexer-verify` test their command interfaces.
- `internal/adapter` and its `claudecode`, `codex` and `hook` packages cover adapter fixtures and agent integration.
- `internal/audit` covers canonical JSON, audit and checkpoint fixtures. `test/audit` exercises offline verification and compatibility.
- `internal/daemon` checks the gate and refresh behavior. `internal/policy` tests evaluation and signature checks.
- `internal/enrollment` covers joining. `internal/projects` checks the registry. `internal/jsonedit` checks JSON edits.
- `internal/hub` covers storage, Room, invites and committed Worker vectors. `internal/room` checks Room behavior.
- `internal/doclinks` checks links, privacy guide trust-model anchors and onboarding examples.
- `internal/layering` checks package dependencies, standard-library-only binaries and notices. `internal/spectest` checks contract layout and validation.
- `test/hubconformance` runs the shared suite against a loopback Go hub.
- `test/multiagent` tests agent flows. `test/realagent` runs harness units only. `test/internal/agentcli` and `internal/testbin` test harness utilities.
- `test/release` and `tools/release` cover release packaging and workflow safeguards.
- `tools/auditvectors` checks the checkpoint fixture for drift. `tools/checkinventory` tests inventory checking with synthetic Git data.

## How to get to it (user POV)

Run `make check` from the root. On pull requests and pushes to main, `.github/workflows/ci.yml` runs two jobs. The `check` job runs `make check` and `make build`. The `hub-cloudflare` job runs `npm ci`, `npm run typecheck`, `npm run test:unit`, `npm test`, a dry-run deploy and `scripts/conformance.sh`. The release workflow repeats `make check`.

## Driving it with verify.sh

Run `verify.sh <ref> check`. Look for `make-check exit=0` and package results in `make-check.log`. At `8cd6de0`, 28 packages report `ok`.

## Gotchas

- Tests need loopback TCP. Some builds in `test/audit` and `test/release` set `GOPROXY=off`.
- `TestPrivacyGuideTrustModelAnchors` covers one set of anchors. Check other fragments by hand.
- Keep `OPENPLEXER_REAL_SERVICE_TEST` unset. It installs a real launchd or systemd service.
- `OPENPLEXER_CODEX_CANARY` starts real Codex. `OPENPLEXER_BIN_DIR` substitutes prebuilt binaries. The runner removes all three variables.
