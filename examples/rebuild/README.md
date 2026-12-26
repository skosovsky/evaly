# Offline comparison rebuild

From the repository root, run the synthetic example and the recovery checks.

```sh
go test -count=1 -v -run '^TestRebuild$' ./examples/rebuild
go test -count=1 -race ./examples/rebuild
```

The first command prints the ledger for two invented cases. Both originally
passed with two of three matched cases. The ordinary missing metric still
passes. For the other case a metric measured in seconds follows a missing
fraction in the same case. Its new verdict is `invalid_comparison`. When
`CoverageAvailable` is false the coverage change is undefined, including
when its numeric field is zero.

## Trust boundary

The v0.4.3 reader at `ca22f411d822b734362202f9ca5759d3af7681ef` verified
the seven synthetic envelopes under `testdata/input`. It loaded the original
experiments, recomputed both comparison v3 decisions with the historical
numeric objective, checked their envelope checksums, and restored search v6
with the original recipe codec. The [inventory](testdata/inventory.json)
is its export. The example pins that export and the separately reviewed
ledger in [rebuild_test.go](rebuild_test.go). Neither digest comes from
the directory being resumed. A checksum cannot certify how an inventory
was produced. Only the old reader verifies historical payload revisions,
links and decisions. Keep that reader and the original store for rollback.

## Using the pattern

1. Follow the [migration guide](../../docs/migration.md). Export the selected
   inputs on an immutable copy. Supply the reviewed inventory digest from
   outside the workspace. Keep this test-only example out of service startup.
2. Use a new private workspace with `inventory.json` and `input/` as siblings.
   Leave `rebuilt/` absent. [plan_test.go](plan_test.go) checks the envelope
   checksum, file SHA-256, ID and kind. It loads each experiment and compares
   its revision with the inventory. The example uses the built-in resolver.
   For custom objectives a host must pin and audit its own offline resolver
   and implementation. Equal names alone do not guarantee equal behavior.
3. [publish_test.go](publish_test.go) writes v4 comparisons by revision,
   decodes them and verifies both experiments. Repeated invocations recompute
   all decisions before allowing an exact prefix to resume. No target or
   grader runs. An incomplete marker, an unexpected file, a damaged row or a
   partial ledger requires inspection and a new workspace. No concurrent writers.
4. Review `rebuilt/ledger.json` against the approved inventory and the actual
   new results. Pick the ledger SHA-256 independently. Never use `plan.sha256`
   as approval. Require `openReviewed` with that digest before switching the
   application's read location. It rechecks the complete batch and never
   fills gaps. Keep outputs immutable after verification. This example makes
   no production switch. For rollback restore the original reader and store
   together and compare their inventory again.

Search v6 remains archived. A separate command runs a new, offline search
with its own proposals and verifies a persisted v7 round trip. This exercise
uses only local synthetic targets and graders and is outside the rebuild.

```sh
go test -count=1 -v -run '^TestFreshSearch$' ./examples/optimizer
```
