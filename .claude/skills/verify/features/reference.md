# Reference comparison

## Sub-features

- `tools/extract` checks generated contracts and expected fixture values. It verifies existing signed bundles with the reference verifier.
- `tools/checkinventory` checks paths, symbols and test titles in `docs/inventory.md` against Git objects. It cannot establish that the prose is true.

## How to get to it (user POV)

Ask the maintainers for access as described in `CONTRIBUTING.md`. Set `REFERENCE` to the checkout. There is no usable default on a fresh machine. Run `verify.sh <ref> doctor` to see what is missing.

## Driving it with verify.sh

Run `verify.sh <ref> extract inventory`. Both must exit 0. The extractor writes `check: <n> files, 0 problems` to stderr in `extract.log` on success. At `8cd6de0` it checks 88 files. Inventory reports `369 rows ok` in `inventory.log`.

## Gotchas

- `tsx` opens a socket under `$TMPDIR`. macOS limits the socket path to 104 bytes. The default macOS `$TMPDIR` leaves about four bytes to spare. If `extract.log` or `inventory.log` shows `listen EINVAL`, rerun with a short path such as `TMPDIR=/tmp`.
- Extraction needs `7d80045a` checked out with dependencies installed and packages built. It rejects tracked changes in source it runs and a built protocol bundle schema that differs from source.
- Inventory reads `7d80045a` regardless of HEAD. Without `-reference` the tool exits 2. The `go run` wrapper reports `exit status 2` and exits 1.
- `tools/extract/output.ts` lists OpenPlexer-authored files skipped by extraction, including audit checkpoint files. `tools/auditvectors` generates the checkpoint fixture. `make check` tests for drift.
- At `8cd6de0` on Node v24.23.0, `spec/policy/v1/fixtures/verify-signed-bundle-key-selection.json` has one informational reason mismatch. The fixture says `signature verification failed: Unsupported key usage for a ECDSA key`. WebCrypto produces `signature verification failed: Unsupported key usage for ECDSA key`. This is runtime wording. The contract has not changed. The strict result remains `check: 88 files, 1 problem` with exit 1.
- CI lacks the reference. Run these checks for changes to `spec/`, `tools/extract` or `docs/inventory.md`.
