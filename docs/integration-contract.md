# Integration contract

Task 05 authority: `.cursor/task/05-integration-and-acceptance.md`. This contract
composes existing typed ports; it adds no agent runtime or production scheduler.

The concrete host fixture is specified in [workflow contract](workflow-contract.md).

## Host reference fixture

The host owns typed workflow input, output, state and an external outcome store.
Each lifecycle handle has an isolated namespace; reset establishes a clean state
and cleanup removes it. A common host invocation performs lookup and a refund or
credit action, records tool events and snapshots the actual external outcome. A
confident answer without the action fails outcome grading. A permitted credit path
may pass without matching a single exact tool sequence. A controlled lookup error
is distinct from a failure after a committed refund.

The in-process target and local HTTP handler execute this same host invocation.
Tests compare statuses, usage, retained action/outcome evidence and grades rather
than timestamps, transport metadata or hashes from distinct executions. Target
failure retains paid usage and delivered effects. Undelivered evidence is marked
incomplete; absence assertions cannot pass from a disconnected stream. Lifecycle
isolation, budget exhaustion and cancellation are checked with observable dispatch
counts and state, not inferred from response text.

## Artifact and assessment lineage

Publish experiments and permitted saved views, close/reopen the filesystem store,
then restore with declared host codecs. Offline re-score receives saved views and
grader ports only: no target, tools or lifecycle capability is supplied. The single-view chain in examples/integration
uses the previous assessment revision as Parent. For a paired batch, Source
is the experiment revision, Parent is the trial ID, and View identifies the
saved projection revision. The original experiment and verdict stay immutable. Online partial assessment records
completed work, usage, planned/skipped graders and reasons. Baseline/candidate
comparison receives an explicit objective and gate.

## Failure conformance and CLI

Failure conformance is parameterized by host factories that produce partial work
and an error. Suites must inspect delivered usage/evidence/results and cancellation
without requiring this fixture's domain types. Target, grader/pair judge, evidence,
export and proposal each have executable reference cases.

The [CLI contract](cli-contract.md) specifies the policy JSON and flags.
CLI policy is explicit, versioned and limited to supported assertion or numeric
reference objectives. Arbitrary Go callbacks cannot be serialized into executable
JSON policy. Unsupported objectives and versions fail before comparison. Reports
retain trial/case/revision/seed and host metadata, and must not invent calculation
fixture replay commands for artifacts produced by another target. Exit codes are
0 pass, 1 quality fail, 2 inconclusive and 3 invalid/infrastructure/usage.

## Limits

All examples run without credentials using scripted local ports. They establish
behavior of the infrastructure contract, not real model quality, injection immunity,
exactly-once external effects or production durability. Live testing is separately
opt-in and documented in [live integration](live-integration.md).

## Optional streaming recipes

[Composition contract](composition-contract.md) defines completed streaming targets,
separate trusted judge instructions, explicit accounting conversion, conservative
capture and per-result export. The executable consumer lives in
`integrations/recipes`; core does not import its dependencies.

## Effect audit

`AuditEffects(ctx, experiment, check)` visits every entry of
`experiment.Record().Trials` in order. Each row identifies the experiment
revision, trial ID, case ID, repeat and attempt. A trial without `running`
in States is `not_run`, including preparation retries. The callback receives
the context and key only for dispatched trials, even after a target error.
It reads a host snapshot, never a grading projection. No rescore, target
or grader is needed. Use a fresh audit context after execution cancellation.

The other outcomes are `compliant`, `violation` and `unknown`. A positive
finding needs a nonzero reference to an approved journal entry. Partial
observations can prove a breach but cannot prove absence. A read error,
missing reference, invalid response or cancelled audit leaves an unknown row.
Preserve the remaining coordinates. Use fixed reason codes and opaque local
observation numbers. Keep error messages and payloads out of rows. The host
must authorize identifiers and references before sharing them.

The example requires two distinct quality checks with full coverage, healthy
execution, complete required observations and compliance on every dispatched
trial of both experiments. Unknown outcomes block admission. A setup failure
is a health failure even if a retry succeeds. Neither the experiment wire
format nor comparison semantics change.

Use the optional [effects package](../effects/audit.go) with a host-owned
`effects.Check` returning an `effects.Finding` and an error. Check the error
from the audit before considering admission. An invalid experiment or nil
check returns `ErrInvalid` without rows. An interrupted audit returns its rows
and the context error. Read failures return an unknown row and allow later
observations to be read. A host must key the journal at capture time within
a unique run namespace, bind it when that execution seals and retain it for
as long as the references are needed. The example uses only in-memory data
from the same invocation. Never bind an unrelated journal by trial ID alone.

For a portable test, copy [admission.go](../examples/integration/admission.go),
[hosts.go](../examples/integration/hosts.go), [journals.go](../examples/integration/journals.go)
and [effects_test.go](../examples/integration/effects_test.go) into an empty
directory. With v0.5.0 available in your module proxy, run the following.
The test matrix uses a local candidate ZIP before publication.

```sh
export GOWORK=off
go mod init example.invalid/audit
go get github.com/skosovsky/evaly@v0.5.0
go test -race -count=1 -v .
```

Both observers used the same 25-line traversal, with 24 identical lines
after the signature. Counting nonblank Go lines excluding comments, the
bot's policy and private traversal took 37 lines, the balance observer's
34. Their policies still take 12 and 9 lines. Sharing the traversal brings
the combined total from 71 to 46, including the 25 shared lines once.
The count excludes journal storage, fixtures and tests. This is why only
the traversal and its result contract live in the optional package.

`executePair` gives each journal a separate one-second audit window detached
from run cancellation. It retains both snapshots and both row sets even when
execution was cancelled, then returns the cancellation or audit error. The
host must inspect that partial report and deny admission. Before accepting
any row, `side.ready` resolves its key and reference against its own snapshot
and checks the observed value again.

## Regrading a retained pair

1. At capture time the host permits one trial event carrying replay.Correlation(tenant, run, trialID).
   Keep its coordinates from TrialContext in a private run-local map. In Project,
   resolve that event against the map, call SaveView and replay.Retain, and
   remember the returned binding. Project may run once per original grader.
   Require identical bindings on retries. Never reconstruct provenance from
   equal answers. This example permits the original case and projected evidence
   unchanged. Withhold the view when this is inappropriate.
2. After RunPaired or two compatible independent Run calls, seal the two ordered lists with replay.Seal and commit
   the resulting source to the tenant ledger. SaveExperiment stores each
   original. Keep the source pin independently under the authenticated tenant.
   Switch from a per-trial LoadExperiment loop to one Loader.Prepare for both
   sides. Supply the trusted pin, typed codecs, a stable read policy, scoped
   artifacts and one new grader plan distinct from both original plans. Each experiment is loaded once and
   indexed by trial ID. Missing bindings (including historic unlinked views),
   denied access and deleted views have distinct skips. Any other read error,
   duplicate or identity conflict aborts before scoring. The loader verifies
   every available projection, including a case reseal and correlation.
3. Run Batch.Score once with a fresh job ID and immutable output store. Only
   checked snapshots reach Rescore. Keep codecs and grader identities stable.
   The host allocates each job once before execution, including concurrent
   callers. There is no automatic retry after ambiguous persistence. A local
   grader needs no judge. For paid grading the client owns one budget across
   both sides and reserves, claims and reconciles each physical request.
   Include retries in this rule. Retain unknown liabilities and stop on
   accounting failure. A dispatched grader can fail before any paid call.
   Cancellation stops further work. Use bounded detached writes for obtained
   results. Publish the result index last, only after all writes succeed.
4. Reopen through Loader.Restore with the original source pin and a separately
   trusted result pin. Compare only in a subsequent operation. Keep omissions,
   partial results and usage visible. Regrading conveys no quality verdict.
   The loader has no target, lifecycle, tool or application database port.
   Host callbacks remain trusted. Tests in replay exercise the migration.

The example uses one private directory per tenant and a host-generated
event with kind `trial`. Its correlation includes tenant, run and trial.
The host records it independently of model output. A missing or ambiguous
correlation cannot authorize retention. Repeated Project calls must
resolve to the same receipt. Keep source and job pins in a separate
authenticated catalog, including the order of sides. For this FileStore
adapter only a Get with a single error chain ending in fs.ErrNotExist
denotes deletion. A joined error aborts preparation. Other stores
must translate absence explicitly and keep authorization and outages
distinct. Keep the original codec identities and semantics. Budget denial
is a dispatched client error with known zero usage. The example stops
sending physical requests after denial. Unknown consumption holds the
full reservation. A failed output write invalidates publication of the
whole job. Investigate the write and accounting before any new job.

## Synthetic finance report in the optional recipes module

The application owns a fixture for one authorized October 2026 report. The
request supplies a scope, month, revision, operation ID and approval. Amounts
are integer kopecks. The plan is sales 100000 and payroll 20000. Two immutable
actual snapshots exercise revision selection.

| Snapshot | Sales | Payroll | Source | Payroll impact | Profit delta |
| --- | ---: | ---: | --- | ---: | ---: |
| r2 | 105000 | 21000 | wages:oct:r2 | -1000 | 4000 |
| r3 | 105000 | 22000 | wages:oct:r3 | -2000 | 3000 |

Compute plan payroll minus actual payroll and add the sales change. A merged
heading binds both columns to one month. Missing amounts stay absent. A known
source takes the direct path. The tool path allows one payroll call and two
scripted invocations. The scenario reads sales and payroll in either order
after clarification. A repeated clarification or confirmation cannot add
another publication. Keep operation ID separate from call ID. Retain only
permitted keys, dependencies, period, snapshot and formula revision in evidence.
A successful evaly trial requires cleanup, two measured grades (answer and
effects), complete evidence and exactly one authorized simulated publication.
Reopen the journal after interruption and audit every attempted effect even
when the target fails. Observation links are optional and never determine cost
or approval.

Deny scope, period, batch or early cancellation before reading. A paused batch
must not execute its second tool. Read failure prevents the second turn.
Refusal, unresolved calls, pause, incomplete stream, observation or close error,
malformed answer, wrong sign/source, missing revision or row and cancellation
block release. Keep known receipts on error. Surface cancellation and checkpoint
failure independently. Count reads, invocations, publications, evaluations and
unavailable measurements separately. Every failed gate yields zero releases.
The fixture exercises local orchestration and storage only. No live iiko,
real prices, authorization service, model or publication is involved.

| Scenario outcome | Trial | Grading | Scored | Skipped | Released answers | Recorded publications |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| Confirmed, with or without a span | completed | complete | 2 | 0 | 1 | 1 |
| Admission, source, guard or approval failure | target_error | partial | 0 | 2 | 0 | 0 |
| Caller cancels before reading or before release | cancelled | partial | 0 | 2 | 0 | 0 |
| Acknowledgement lost after publication | target_error | partial | 0 | 2 | 0 | 1 |

The two skipped graders never ran. An unavailable measurement from a grader
that actually ran would have its own grade record. The loss of an optional
trace link cannot change these outcomes. Reject tool calls in completed
stream content even when the provider labels the response as complete.
