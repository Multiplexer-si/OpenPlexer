# The three programs

## Sub-features

- `openplexer` runs the developer CLI, including hooks and installation.
- `openplexer-hub` serves and administers a hub.
- `openplexer-verify` checks an audit export offline.

## How to get to it (user POV)

Run `make build` at the repository root. Run each program in `bin/` with `--version`. Use `openplexer --help`, `openplexer-hub -h` or `openplexer-verify -h` for usage.

## Driving it with verify.sh

Run `verify.sh <ref> build binaries`. Look for `build exit=0` and `binaries exit=0`. The 12 `ok` lines in `binaries.log` check the first line and exit code for each invocation.

## Gotchas

- All three exit 2 without arguments. The CLI also exits 2 for `--help`. The other two exit 0 for `-h`.
- The hub reports an unknown command. The verifier reports an undefined flag. Both exit 2.
- `make build` passes no version flags. All three report `dev`. `tools/release` stamps release versions.
- The CLI can consult the project registry even before printing usage. Keep the fake `HOME`.
