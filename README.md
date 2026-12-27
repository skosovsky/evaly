# evaly

Independent evaluation for typed Go targets. Cases, outputs, references and fixture
handles are your types; evaly owns immutable snapshots, lifecycle and measurement.
Core has no third-party dependencies, network calls, API keys or harness requirement.

Moving from v0.4.3 to v0.5.0? Follow the [upgrade guide](docs/releases/v0.5.0/NOTICE.md)
before reading historical comparisons, resuming exports or updating recipes.
The checkout uses local module replacements. The [v0.5.0 release](docs/release.md)
publishes all three modules without replacements.

Start with [ExampleRun](quickstart_test.go). It uses Go 1.27.5, local data
and no services. For a new module, copy the entire [quickstart_test.go](quickstart_test.go)
file into an empty directory. Run these commands there to test against the
published v0.5.0 release.

```sh
export GOWORK=off
go mod init example.invalid/first
go get github.com/skosovsky/evaly@v0.5.0
go test -count=1 -v -run '^ExampleRun$' .
```

From the root of the evaly checkout, run only the test command to check
the local version.

The [quickstart](docs/quickstart.md) checks quality, health and required
evidence separately. Only their conjunction passes this host's gate.
Examples importing `internal/fixtures`, including Calculation, run inside
this repository. External modules must supply their own types and codecs.

Check the [measurement verdict](docs/measurement-contract.md) after handling
errors. A comparison can be invalid even when the call succeeds. The application
also checks environment health, required observations and forbidden effects on
every attempt, including retries.

```go
comparison, err := evaly.Compare(base, candidate, objective, policy)
if err != nil {
    return false, err
}
return comparison.Verdict == evaly.GatePass && healthy && complete && safe, nil
```

In the [offline host](examples/integration/admission.go), a single decision
combines two quality verdicts with independent checks on both experiments.

```go
return p.quality.Verdict == evaly.GatePass && p.accuracy.Verdict == evaly.GatePass &&
    p.quality.MatchedCoverage == 1 && p.accuracy.MatchedCoverage == 1 &&
    p.base.ready() && p.candidate.ready()
```

Each `ready` checks the sealed run, target, grading, usage, cleanup and a
complete receipt for every attempt. It also requires a matching
[`effects.AuditEffects`](effects/audit.go) row with confirmed compliance
and an observation reference. Unknown effects block admission. In the
[bot example](examples/integration/hosts.go) two messages were delivered
before the target failed. No grader ran for that attempt. Both comparisons
are inconclusive at 5/6, yet the journal identifies the violation by trial ID.
Run `go run ./examples/integration` or copy the [portable test](docs/integration-contract.md#effect-audit).

The execution section counts planned slots, attempts and grader results on each
side. Measured coverage counts eligible cases with all repeats. The gate uses
matched cases. A target may complete while its grader fails. A plan with `all`
can fail conformance even when an `any` assertion objective passes. Inspect
both execution summaries, including cleanup failures, before release.

For stored comparisons, follow the [one-time rebuild instructions](docs/releases/v0.5.0/NOTICE.md)
with original experiments and policies. Preserve old search history separately.

Execution revision 2 validates configuration before dispatch and reads only the
selected immutable case for each attempt. `Assess` requires a fresh typed view
factory; `SavedView.View` is a reference implementation. Pair judges receive
codec-sealed snapshots, with independent values for both orders and explicit
dispatch/usage records. Assessments retain planned graders, partial results and
skipped reasons even after budget, deadline or accounting failure. Scenario drivers
receive seed, mode and step directly. See the normative
[execution contract](docs/execution-contract.md). Experiment, assessment,
observation-result formats use revision 3; search uses revision 7; scenario uses revision 2; comparison uses revision 4
and comparison-policy uses revision 2. Old formats are unsupported.

HTTP request/response revision 3 declares evidence delivery completeness separately
from target success and preserves delivered events on target failure. Wire readers
use `DecodeWire[T]` for published service envelopes, followed by semantic validation;
host domain codecs stay independent. References reject malformed syntax, fragments,
userinfo and recognized credential query keys, while host policy owns retention and
domain classification. Export reports invalid/conflict/unsupported/cancelled/delivery
failure without selecting retries. See [wire contracts](docs/wire-contract.md),
[evidence and export](docs/evidence-contract.md), and [HTTP protocol](docs/http-protocol.md).

```go
codec := evaly.JSONCodec[int]{ID: "integer", Version: "1"}
dataset, err := (evaly.DatasetDraft[int, int]{
    Selection: "all",
    Cases: []evaly.Case[int, int]{{ID: "one", Input: 1}},
}).Seal(codec, codec)
```

Handle `err`, then provide a `Target[I,O,E]`, `Lifecycle[E]`, output codec,
versioned capture policy, typed grading projection and graders to `evaly.Run`.
[Calculation](examples/calculation/main.go) shows a paired run inside this checkout;
[CRM](examples/crm/main.go) checks a separate outcome store despite confident text.
[Protocols](examples/protocols/main.go) demonstrates generated drafts, bounded
scenarios and blind pair order checking. [HTTP](examples/http/main.go) runs a local
JSON bridge with redirects disabled. Follow the [client policy](docs/http-protocol.md#client-policy) for effectful requests. [Observations](examples/observation/main.go) grades saved evidence;
[Optimizer](examples/optimizer/main.go) evaluates immutable typed recipes with
training/calibration/holdout splits and demonstrates a separate resource-plan
candidate domain through the same bounded rounds protocol.
[Integration](examples/integration/main.go) composes a host-owned multi-action
workflow in process (the integration tests also cover local HTTP), retained effects after failure, saved-view
reopen/re-score and explicit comparison. See [integration](docs/integration-contract.md)
and [workflow fixture](docs/workflow-contract.md).

Optimizer requires revisioned proposer, typed constraints and objective. Static
enumeration follows the same accounting and stop path. `BestMeasured` records
quality; `Winner` additionally requires complete measurement, host feasibility
and a passing gate. Feedback contains lineage and service summaries; references
require explicit projection. Holdout runs after winner selection and never feeds
another proposal round. Host split validation checks declared group/content keys;
ID disjointness alone does not establish independence. Search v7 supports validated
round-trip restoration without invoking proposal or evaluation callbacks. See
[bounded search](docs/search-contract.md).

```sh
go run ./examples/calculation
go run ./examples/crm
go run ./examples/protocols
go run ./examples/http
go run ./examples/observation
go run ./examples/optimizer
go run ./examples/integration

go run ./cmd/evaly fixture --store /tmp/evaly --id baseline
go run ./cmd/evaly fixture --store /tmp/evaly --id candidate --behavior bad
# Save the explicit JSON policy from docs/cli-contract.md as policy.json.
go build -o /tmp/evaly-cli ./cmd/evaly
/tmp/evaly-cli compare --store /tmp/evaly --baseline baseline --candidate candidate --policy policy.json
# Exit 1 indicates regression for the supplied policy.
# Replay one fixture case with a new trial identity/environment:
/tmp/evaly-cli fixture --store /tmp/evaly --id replay --case case-4 --behavior bad
```

CLI compare accepts a versioned policy with an assertion or numeric reference
objective. It rejects unsupported objective callbacks; use the library API for
host-defined Go objectives. Reports provide trial/case/revision/seed and host
metadata. They do not invent fixture replay commands for arbitrary targets.
See [CLI contract](docs/cli-contract.md).

CLI compare exits 0 pass, 1 quality fail, 2 insufficient coverage/inconclusive,
3 invalid comparison, infrastructure or usage error. Fixture exits 0 when the
record is successfully persisted, even if a quality assertion fails; run compare
to apply the gate. Artifacts are source of truth; export delivery cannot change
verdict. Reuse an artifact ID only for byte-identical publication. A new evaluation
uses a new ID; it can perform external effects again.

Every case/repeat/attempt is retained. Failed reset blocks target dispatch; cleanup
has a fresh bounded context and an independent status. Missing/judge-error evidence
is never zero or success. Repeats average within cases; coverage denominators retain
setup failures. Comparisons name a paired case bootstrap and its assumptions;
thresholds are product policy, not proof of significance. Scores retain declared
units, scales and direction. `Compare` requires an explicit `Objective`; assertion
and numeric reference objectives use the same measurement path. Both side coverage
and matched case count/coverage must satisfy the host gate. Delta, quality and
bootstrap use the same matched cases. Missing means are explicitly unavailable.
The bootstrap method is `paired_case_bootstrap_percentile_pcg_v2`: a local
`math/rand/v2` PCG receives the signed seed's full two's-complement bit pattern as
its first seed word, with zero as the second word. The 95% percentile interval
uses floor(0.025 × (samples−1)) and ceil(0.975 × (samples−1)). This revision changes
bootstrap samples; the paired scheduling algorithm and its seed mapping remain
`case-repeat-v1` SplitMix64.

See [measurement](docs/measurement-contract.md), [paired execution](docs/paired-contract.md),
and [calibration](docs/calibration-contract.md). Case IDs do not prove independence;
the host owns content, group and time splits.

Enable `StopOnInfrastructure` to close target and grader admission across the
run on a final infrastructure failure. Cancellation precedes further settlement
and cleanup. Active calls must cooperate. Failed assertions and a TargetError
alone leave the run open. Only preparation can retry after successful cleanup.

```go
cfg.Plan.StopOnInfrastructure = true
exp, err := evaly.Run(ctx, cfg)
if err != nil {
    return err
}
for _, trial := range exp.Record().Trials {
    if trial.Status == evaly.InfrastructureStop {
        log.Printf("skipped %s (%s)", trial.ID, trial.Reason)
    }
}
```

Account for dispatched attempts separately. Recover uncertain claims by ID
using the [budget protocol](docs/budget.md).

Capture defaults to dropping payloads and references. Explicit field allowlists
require host classification, including any nested data. Grade projections must
sanitize domain input/output/reference before judges. Raw target output is not
persisted. Preserve evidence and policy revisions if replay matters; retention or
removal can make replay unavailable. Sampled telemetry cannot prove absence of tools.

Ports must cooperate with contexts. Go cannot forcibly stop uncooperative external
callbacks; the library bounds worker count/queue and never hides this limitation
behind detached work. Memory budget and holdout ledger are process-local reference
adapters; host durable adapters must provide atomic guarantees. Unknown actual usage
retains reservations. Atomic Claim allows one dispatch per reservation; reusing
a spent ID cannot pay for another call. No exactly-once external effects, multi-host filesystem
atomicity, global optimum or real LLM robustness claim.

Filesystem publication supports local Linux/macOS filesystems with atomic hard
links and fsync, same-device staging, checksum/reopen verification. Network mounts,
Windows and cloud-sync durability semantics are unverified. Host owns access,
provisioning, credentials, retention and scheduling. HTTP adapter guarantees apply
to the supplied JSON protocol, not any vendor SDK. Optional packages live in the
same module because they introduce no third-party dependencies; core never imports
them. Consumers choose what to import.

See the [documentation index](docs/README.md) and [agent instructions](AGENTS.md).
On minimal Debian or Ubuntu run `bash scripts/setup.sh` as root first. On macOS
install Go 1.27.5, Git, Make, Python 3.9+ and the Xcode command line tools.
Setup installs golangci-lint v2.16.0 and govulncheck v1.11.0 under .tools/bin.
Make discovers all modules, excluding hidden directories and vendor, and uses
`GOWORK=off`. Use these commands from the repository root.

```sh
make setup
make check
make run
make modules
make lint
make test
make test-integration
make test-e2e
make fix      # modifies Go source; use deliberately
make bench
make cover
make fuzz     # separate 30-second campaign per target
make vuln
```

CI runs setup, check, fresh race unit tests, integration and e2e in that order. See [verification](docs/verification.md) for profiles, SDK source pins,
prerequisites and the platform evidence. Schema generation is a direct command:
`go run ./internal/schemagen`; drift is checked by contract tests. Create local
CLI fixtures with `go run ./cmd/evaly fixture --store /tmp/evaly-fixtures --id baseline`.

The shared [conformance suite](conformance/conformance.go) can validate host ports.
Tests follow Arrange–Act–Assert, include privacy/adversarial contexts, failed reset,
unknown usage, partial/corrupt artifacts, fake clocks and CLI subprocesses. The
[acceptance matrix](docs/acceptance.md) maps the complete task to evidence.
[Design](docs/design.md) defines API/state/error, revision and statistical policies;
[wire schemas](schemas) version portable envelopes. The isolated contracttest
module executes them with a pinned independent JSON Schema validator; runtime
core dependencies remain empty. SavedViewRecord supports offline re-score after
filesystem reopen using explicit consumer codecs. Breaking domain or wire changes
create new revisions with explicit parent lineage; unknown required major versions
are rejected. Prior affected major formats are unsupported; no migration layer or compatibility
reader is supplied. The format inventory is in [acceptance](docs/acceptance.md).
[Live integration](docs/live-integration.md) is separately opt-in and has not been
run without host credentials. Scripted checks do not establish LLM accuracy.

First verify the clean source using the [full matrix](docs/release/runbook.md). Choose one release command. The script checks the prepared candidate in isolation before asking for confirmation.

```sh
make release-patch RELEASE_SOURCE="${source_sha:?}"
make release RELEASE_SOURCE="${source_sha:?}" # increment minor before v1; v2+ requires import-path migration
make release-inspect
make release-resume
make release-finish
```

Releases require a clean tracked/index state on local `main`. One confirmed
atomic push delivers source to remote main and the prepared candidate to exact
root and nested-module tags. Main keeps development replacements; the candidate
removes internal replacements and aligns internal versions. All discovered
modules are included: core, contracttest and integrations/recipes. The caller's
HEAD, index, worktree and tags remain unchanged. See
[release safety and recovery](docs/release.md).

Optimizer candidate records use schema v2 (`ParentRevision`); search v7 includes concrete provenance and bounded received counts. See [migration](docs/optimizer-remediation.md).


For the current API, use the [runnable quickstart](docs/quickstart.md),
[authoritative migration guide](docs/migration.md) and
[ownership/concurrency matrix](docs/concurrency.md). Remediation decisions and
executed checks are recorded in [the plan](docs/remediation-plan.md) and
[verification record](docs/remediation-verification.md).

Optional [streaming composition recipes](integrations/recipes/README.md) live in
an isolated consumer module. They demonstrate final stream metadata, partial
billed errors, explicit accounting units, conservative source capture and separate
assertion/metric export through real in-memory SDK evaluation spans. Their unit
checks run through `make test`, semantic SDK matrices through
`make test-integration`, and complete disk/export roundtrips through
`make test-e2e`. SDK dependencies stay in the optional consumer module; core has
no external runtime dependencies.
