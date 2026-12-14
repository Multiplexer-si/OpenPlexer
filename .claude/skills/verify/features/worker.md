# Cloudflare Worker hub

## Sub-features

- The Worker serves the hub APIs and the lead dashboard at `/admin/`.
- The admin CLI uses `--hub` and `--token-file`. Signing key staging and activation are Worker operations.
- Local tests exercise the dashboard. Conformance uses the shared Go suite and checks CLI sync against Wrangler.

## How to get to it (user POV)

Work in `apps/hub-cloudflare`. The package requires Node >=22.12.0. CI uses Node 24. You also need npm, Go, OpenSSL and curl. Run `npm ci`, `npm run typecheck`, `npm run test:unit`, `npm test` and `scripts/conformance.sh` in order. The last script starts and stops its own local Worker.

## Driving it with verify.sh

Run `verify.sh <ref> worker`. Expect exit 0 for `worker-npm-ci`, `worker-typecheck`, `worker-unit`, `worker-test` and `worker-conformance`. At `8cd6de0` the unit run passed 374 tests in 11 files and the Worker run passed 454 in 11 files. Look for `--- PASS: TestHub`, `policy: verified` and the final `ok` for `test/hubconformance`.

## Gotchas

- Neither group includes Worker. Run it alone with port 8787 free. The first failure stops the journey.
- Every run needs registry access because the npm cache is inside the run's worktree. The runner isolates Wrangler configuration and disables metrics.
- No journey deploys, regenerates tracked vectors, runs remote checks or opens a browser.
