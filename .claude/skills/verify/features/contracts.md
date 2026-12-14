# Contracts for implementers

## Sub-features

- The five contracts cover canonical JSON, policy, Room, audit and adapter behavior.
- `canonical-json` and `adapter` supply fixtures without schemas.
- Of 18 draft 2020-12 schemas, 17 use `urn:openplexer:spec:<contract>:v1:<name>` as their `$id`. The shared `spec/fixture-file.schema.json` uses `urn:openplexer:spec:fixture-file`.

## How to get to it (user POV)

Read `spec/README.md`. Load the schemas into a validator, validate each example against its named schema and run the fixture cases against your implementation.

## Driving it with verify.sh

Run `verify.sh <ref> spec-ajv check`. Expect `spec-ajv exit=0` and `make-check exit=0`. At `8cd6de0` the final line in `spec-ajv.log` is `schemas=18 examples=45 fixtures=36 invalid=0`.

## Gotchas

- Point `AJV_MODULES` at a directory containing ajv 8 to skip the reference dependency. The helper disables strict mode and format validation.
- The helper compiles every schema. Each must be an object with a `$id` and compile to a synchronous validator. The helper checks examples and fixture file structure under `spec/<contract>/v1/` relative to the repository root. `internal/spectest` checks layout and runs the embedded `validate` cases.
