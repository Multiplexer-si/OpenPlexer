# Invites and joining a team

## Sub-features

- Issue a single-use invite, optionally require approval and inspect its state.
- Redeem it to create a home and register a project root.
- Discard a pending join if the attempt cannot finish.

## How to get to it (user POV)

Publish a policy first. Redirect stdout from `openplexer-hub invite create -data-dir <dir> -origin <origin> -project prj-shop -member mem-new -require-approval -expires-in 10m` to a private file. Run `openplexer join --link-stdin --project-root <dir> < <private-file>`. Have the lead run `invite approve -id <id>` on that hub. Repeat the same join, then run `openplexer policy status` inside the directory.

## Driving it with verify.sh

Run `verify.sh <ref> build team`. Expect `team exit=0` and only `ok` steps in `team.log`. The invite goes from issued to pending approval, approved and redeemed. The first join exits 1. The retry verifies policy. Status finds `mem-new` without `--home`. Reuse from another directory returns HTTP 409. The journey discards that pending attempt.

## Gotchas

- The path code is secret. Never pass the link as an argument. Positional input exits 2. Without a terminal, use `--link-stdin`.
- Create prints the link once and a description on stderr. Get the public ID from `invite list` or the `pending_approval:` line.
- Join ignores `$OPENPLEXER_HOME`. The registry, pending files and default `homes/<64 hex>` directory live under `$HOME/.openplexer`. Always isolate `HOME`.
- Membership alone grants no role in the published policy. The new member has no role in this example.
