# Repository verification

Make discovers go.mod files outside hidden directories and vendor. It runs with
GOWORK=off. Bash coordinates the [release transaction](release/runbook.md).
Python prepares the candidate proxy and matches JSON results with Go's test
inventory and an independent Go parser.

| Command | Scope |
|---|---|
| `make setup` | Install pinned tools, download dependencies and compare freshly generated schemas. |
| `make check` | Check manifests, build, vet, lint and run ordinary cacheable tests for every module. |
| `make build` / `make vet` | Compile all packages / run go vet in each module. |
| `make run` | Execute the local ExampleRun and check its output. |
| `make fmt` | Apply configured Go formatters including goimports. Review the diff. |
| `make modules` | Automatic development and release inventory. |
| `make lint` | Verify config, formatting diff and strict lint in every module. |
| `make test` | Fresh ordinary tests with race; schemas, conformance, Make/release fixtures and recipe unit checks. |
| `make test-integration` | Integration tag and TestIntegration prefix; workflow/HTTP, streaming/judge/capture/export, consumer matrices and prepared module artifacts. |
| `make test-e2e` | E2E tag and TestE2E prefix; CLI, seven runnable examples, dataset/stream/grade/disk/export roundtrip. |
| `make test-live` | Live tag and TestLive prefix; no live-provider tests currently exist. |
| `make vuln` | govulncheck v1.11.0 in every module with database timestamp. |
| `make fix` | Go fix, formatting and lint fixes; modifies source. |
| `make cover` / `make bench` | Per-module coverage / allocation benchmarks. |
| `make fuzz` | Separate 30-second campaign for every discovered fuzz target. |

Tags and prefixes are both required: profile targets must not execute ordinary
unit tests. Keep ordinary arithmetic and port validation in unit tests; use the
integration profile for deterministic SDK/protocol composition, e2e for complete
executable or persisted workflows. Examples compile in unit tests and execute in
the e2e profile. Paid providers and long performance/fuzz campaigns are separate.
No credentials or live model calls are used by the mandatory profiles.

## Toolchain and dependency matrix

Run each row in a separate module with `GOWORK=off GOTOOLCHAIN=local`.
Compare `go list -m all` with `go list -deps -test ./...` and their
integration and e2e variants. A module in the selected graph can supply
no compiled packages. Keep the development replacements separate from
published archives and test the release candidate through its own proxy.

| Module | Ordinary build and race | Additional profiles |
|---|---|---|
| `.` | Library, CLI and all seven examples under examples/ | integration workflow, e2e CLI, fuzz, benchmarks |
| `contracttest` | Schema corpus, generator drift, field names, numeric boundaries, semantic checksums and invalid versions | integration artifacts and external consumers, e2e example execution |
| `integrations/recipes` | Offline recipes and examples | integration SDK contracts and e2e delivery fixtures |

Run vet, lint, coverage and govulncheck for all three. Record scanner and
database versions. The live profile has no suite at this revision.

## Prerequisites and modules

Use Go 1.27.5, golangci-lint 2.16.0, Bash, Git, Make, Python 3.9+, govulncheck v1.11.0 and a C compiler for race.
Go manifests require 1.27.5. Make puts checkout-local tools first on PATH. CI runs the same setup and check targets before the uncached race and tagged suites.
Module dependencies and the pinned source-matrix commits require network access
unless already available through normal caches. Missing required tools, SDK APIs,
resolution or network prerequisites fail; tests do not skip them. The library itself requires no Python, database or Docker runtime. Docker is only used to reproduce
Linux verification from macOS.

The inventory is core, contracttest and integrations/recipes. Core remains a
standard-library-only Go module. Contracttest owns schema, infrastructure and
artifact tests and adds x/mod for standard module ZIP construction. Recipes own
prompty/metry dependencies. Both nested modules use development replaces for the
current core. Future releases publish every discovered module; see
[release](release.md) for source/candidate semantics and historical root-only tags.

```sh
make setup
GOPROXY=off make check
make test
make test-integration
make test-e2e
```

Schema regeneration is `go run ./internal/schemagen`; tests generate to a temporary
directory and compare all schema bytes without modifying repository files.
CLI fixtures use `go run ./cmd/evaly fixture --store /tmp/evaly-fixtures --id baseline`.

## Consumer and artifact evidence

The Go integration matrix replaces the old consumer script/workflow:

| Profile | evaly | prompty | metry | OTel / otelhttp |
|---|---|---|---|---|
| Published baseline | all archives v0.4.3, ca22f411d822b734362202f9ca5759d3af7681ef | v0.15.0 | v0.9.0 | 1.47.0 / 0.72.0 |
| Alignment control | v0.4.3 | v0.17.3 | v0.10.2 | 1.47.0 / 0.72.0 |
| Local artifacts | v0.5.0-rc.1 in a private proxy | v0.18.3 | v0.11.1 | 1.48.0 / 0.73.0 |
| Source | indexed core and recipes | 4773765a67a1f259d3998615f51b481185a2a20a | 9e6f2dedd799d4e6b7594388767ac20f055451ef | 1.48.0 / 0.73.0 |
| Unsupported | indexed core and recipes | 860146dd6e74154abbaad415d9a44e112a05c16d | bd61e299a084880437fc79639c2ea14ad75b54a5 | missing prompty.Stream |

All profiles use GOWORK=off. Archive consumers permit no replacements.
Only the two source profiles substitute the indexed core and the exact
SDK checkouts. Development modules require core v0.5.0 with relative
replacements. Release preparation aligns the three versions in isolation.
Never use new fixtures to test historical API availability.

Run all 14 original tests and ExampleStreamingTarget under race with
integration and e2e enabled. Compare discovered packages and results,
including additions. Skips and setup failures fail verification.
The unsupported profile must resolve dependencies before rejecting Stream.
Record the selected graph and tagged dependencies after tidy and after testing.
OTel includes log, trace, metric, sdk and sdk/metric. Check auto/sdk v1.2.2
and metric/x v0.70.0 on 1.48.0 (v1.2.1 and v0.69.0 on 1.47.0).
A direct requirement is a floor. Raising only flowy from v0.14.3 to
a local v0.14.4-rc.1 with SDK 1.48 must expose the old metry resource
conflict even with otelhttp 0.72. A schemaless resource alone leaves the
query visible on 0.73. For the supported graph, both metry constructors
must deliver the original query to the handler and emit a server span
without url.query or the synthetic query marker.

Artifact tests export current source into a temporary candidate, prepare internal
manifests and create standard x/mod ZIPs for every discovered module. An external
consumer resolves exact versions without replacements, compiles all module
packages and runs the calculation example. Candidate artifacts install into a
fresh module cache; checksum-verified external archives may be reused from the
normal Go download cache, with the public proxy as fallback.

Release fixtures use temporary bare Git repositories and test source-to-main,
prepared-candidate-to-tags, each failed gate, atomic server refusal, cancellation,
identity/collision checks, lost push responses and inspect/resume/finish. They never
use the production origin.

The current release tooling and infrastructure tests adapt the MIT-licensed
memy scripts (see scripts/LICENSE.memy). Keep source and candidate verification
logs separate. Historical commands below apply to their dated revisions.

## Execution record — 9 October 2026

| Check | macOS arm64 | Linux amd64 |
|---|---|---|
| actionlint 1.7.12 | PASS | PASS |
| golangci-lint 2.14.0 config verify | PASS | PASS |
| Dependency download for all modules | PASS | PASS |
| make lint | PASS, zero issues in all three modules | PASS, zero issues in all three modules |
| make test | PASS with race | PASS with race |
| make test-integration | PASS with race | PASS with race |
| make test-e2e | PASS with race | PASS with race |
| bash -n scripts/release.sh | PASS | PASS |

Both platforms used Go 1.27.2. Linux ran Debian Bookworm from
`golang:1.27.2-bookworm` (digest
`sha256:5cf287a799e6b94384bad13d16b14904c531f51ba65792237e122ce42b392f61`)
under amd64 emulation on the macOS arm64 host. It used a temporary source snapshot
whose contents matched the working tree; no other library checkout was changed.
The macOS linter binary was built with Go 1.27.1; the Linux binary with Go 1.27.2.

Profile inventory contains 18 top-level integration tests and four top-level e2e
tests. Both platforms passed the published, audited-source and unsupported
consumer lanes, prepared-artifact checks and seven example executions. Ordinary
tests passed all 18 release fixtures, including every failed gate and recovery
with the original candidate. Tagged integration/e2e code also passed strict lint
on macOS. Module-path/directory correspondence and hidden/vendor discovery were
checked by Go fixtures. Git diff whitespace checks passed.

Makefile and scripts/release.sh were compared byte-for-byte with the fixed ragy
reference and match. Required prerequisites were not skipped. An initial
unsupported-consumer run timed out while tidying unrelated old SDK test
dependencies; the final negative lane checks its missing Stream API before tidy,
and both complete platform runs passed after that correction.

Live-provider calls, benchmark/fuzz campaigns and hosted GitHub CI were not run.
No production release, push or workflow dispatch was performed.
