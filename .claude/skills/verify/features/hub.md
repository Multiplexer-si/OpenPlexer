# Self-hosted Go hub

## Sub-features

- `init` creates the store. Add projects and members, then publish signed policy.
- `serve` exposes public keys and authenticated project APIs over plain HTTP.
- `members` shows policy check-ins. `remove-member` revokes access. `export-audit` writes a chain, checkpoint and key set.

## How to get to it (user POV)

Use `openplexer-hub` with `-data-dir <dir>` on each command. Run `init`, `add-project -id prj-shop -repo api` and `add-member -id mem-ana`. Redirect the member token to a private file. Run `publish-policy -project prj-shop -file <bundle>`, then `serve -listen 127.0.0.1:<port>`.

## Driving it with verify.sh

Run `verify.sh <ref> build hub`. Expect `hub exit=0` and only `ok` steps in `hub.log`. Look for the pre-init error, repeated publish and HTTP 401 before authentication and after revocation. The fetched key set contains only public fields. The downloaded version 1 policy verifies offline with those keys. A copy with a changed signature fails verification. The member line shows a check-in at the current policy version. The checkpoint covers every entry in the [audit export](audit.md). The silent server exits 143 on TERM.

## Gotchas

- Defaults are `./hub-data` and `127.0.0.1:8787`. There is no built-in TLS.
- Poll `GET /.well-known/jwks.json` for readiness. There is no health route. Admin commands work while serving.
- The minimal example has empty `repos`. Set it to exactly `["api"]` for this project.
- Match `Openplexer-Policy-Version` without regard to case.
- Export refuses to overwrite files. Choose a fresh directory.
- `add-member` and `invite create` print secrets to stdout. Redirect them before running.
- `stage-key` and `activate-key` require `--hub` and target the Worker only.
