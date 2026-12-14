# Audit export and offline verification

## Sub-features

- A consistent chain shows that the supplied records link from genesis.
- A trusted signed checkpoint proves completeness through its count.
- `--json` reports entries, checkpoint entries and the completeness result.

## How to get to it (user POV)

Export from a Go hub with `openplexer-hub export-audit -data-dir <dir> -out <new-dir>`. Run `openplexer-verify --export <export.json> --jwks <trusted-jwks.json> --checkpoint <checkpoint.jws>`. Repeat `--checkpoint` for more checkpoints.

## Driving it with verify.sh

Run `verify.sh <ref> build audit hub`. Expect `audit exit=0` and `hub exit=0`. In `audit.log` the three-record example passes without completeness proof. The tip fixture proves all three records in text and JSON. A newline fails K1 and a changed target fails A3. `hub.log` covers a fresh export and tamper detection. Both logs should contain only `ok` steps.

## Gotchas

- Exit 0 means valid, 1 means verification failed and 2 means usage or file error.
- Establish trust independently. The accompanying `jwks.json` alone cannot establish it. See `docs/audit.md`.
- The local `audit.jsonl` has a different format. The export verifier rejects it.
- Use `jq -j` for the compact checkpoint. A final newline invalidates it.
- Never run `go run ./tools/auditvectors` during verification. It rewrites a fixture.
