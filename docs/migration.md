# Current API and artifact migration

This guide covers the v0.5.0 artifact formats. See the [upgrade guide](releases/v0.5.0/NOTICE.md)
for installation, code changes and reconciliation of pending operations.
The current contracts and schemas define supported formats. Historical reports
describe the commits they checked; they are not alternate current contracts.
There are no deprecated aliases, legacy readers or automatic artifact migration.

| Artifact | Supported version |
|---|---:|
| envelope, dataset, evidence, view, observation, calibration | 1 |
| candidate, scenario, comparison-policy | 2 |
| experiment, assessment, observation-result, HTTP request/response | 3 |
| comparison | 4 |
| search | 7 |

All 16 schema files are under `schemas/`. Replaced versions are unsupported.
Do not change a stored version number and recompute its checksum to simulate
migration. Rebuild/reseal using authoritative source inputs and the current
contract, or keep the original artifact with the original reader outside evaly.
An integrity checksum does not establish producer truth or dataset independence.

## Preflight experiment v3 before upgrading from v0.4.3

The experiment schema stays at v3. The new reader checks the execution
history more strictly. A valid checksum and successful DecodeWire do not
guarantee that RestoreExperiment or LoadExperiment will accept the record.
For example, cancelling from Project in v0.4.3 can leave a sealed experiment
with a completed trial and both UsageError and GradingStopReason set to
`grading_cancelled`. The original reader accepts it. The v0.5.0 reader
returns ErrInvalid because that stop requires a cancelled trial.

Another v0.4.3 record that fails with ErrInvalid has StopOnInfrastructure
enabled, a failed target reconciliation (`reconciliation_failure`) and a
subsequent grade. The new stop rule forbids dispatching that grader.
These are examples. A successful check of one record cannot validate others.

On a verified copy, load **every** original experiment by ID with both
readers and compare revisions before rebuilding anything. Check trial
seeds, transitions, grader order, skipped reasons, billing and the stop
schedule. On any failure, stop the batch and keep the rejected IDs and
all dependent comparisons, searches and reassessments with the old reader.
Do not infer cancellation, edit a status, reseal the record, silently shrink
coverage or replay an external operation. Reconcile actual dispatches and
receipts with the host. Only the owner can authorize a separate new cohort
and inventory. Never switch the failed batch.

## Rebuild comparison archives once, offline

Keep the v0.4.3 binary and original store together and take a verified copy.
Use that binary only to inventory and verify the copy, including comparison
v3 and search v6. Check each envelope, revision and link to the original
experiments, objective and gate. Export an inventory with an independently
approved SHA-256. Include each old ID, envelope checksum and payload revision,
the old verdict, reasons, exclusions and coverage, both experiment references,
the full objective identity and the gate including seed. Stop on missing
inputs, mismatched identity, invalid checksums or unverifiable policy.
Do not infer a custom ObjectiveFuncs implementation from JSON. The host
must supply reviewed, deterministic, offline code for the exact revision.

The [offline example](../examples/rebuild/) uses one trusted operator and
a private local workspace with sibling directories `input` and `rebuilt`.
Only use immutable, verified copies. No concurrent writers, filesystem aliases
or network filesystems. The new process treats historical comparison and search
payloads as opaque. It loads the original experiments, recomputes comparisons
without running targets or judges, and publishes new IDs into a fresh directory.
It never modifies experiments, SavedView, Assessment or any historical artifact.

Review every row of the completed ledger before approving its digest out of
band. Reopen and verify the exact set against both approved digests before
switching the application. A directory or a partial set of files grants no
approval. Retry only against the same inventory and matching verified rows.
Quarantine an incomplete or inconsistent control file, unknown file or damaged
output and start in a fresh workspace. Never repair a checksum in place.
Roll back the binary, dependencies and original store together and verify the
original inventory again. An old pass alone is insufficient for admission.

Keep search v6 with its original reader. A changed decision may change all
later proposals. Never import its winner or branch history into search v7.
Run the separate synthetic optimizer example for a fresh history. Any search
that uses external services needs separate authorization and budget.

## Migration notes for earlier starting versions

The notes below also cover changes already present in v0.4.3, such as
QualityThreshold, HTTP v3 and ParentRevision. Use the [version-specific
notice](releases/v0.5.0/NOTICE.md) for the delta from v0.4.3.

## Numeric values and codecs

Budget units remain finite nonnegative float64. MemoryBudget accounts for the
exact binary rational value of each accepted input, with one upward rounding for
Used reporting. No epsilon permits overspend; small liabilities survive large
reservations, settlement and release. Admission may differ from the old rounded
sum. Unknown usage retains liability after Claim; error does not prove no dispatch.
See [budget accounting and recovery](budget.md).

JSONCodec decodes interface-valued numbers as json.Number. Typed int/struct decode
still works and overflow is rejected. Canonical identity retains decimal/exponent
spelling; it does not promise preserving arbitrary Go dynamic types. Seal must
reject a representation that cannot round-trip canonically. Valid acyclic aliases
work; true cycles fail. Custom codecs must keep identities/callbacks stable and transfer caller-owned
Encode bytes that remain stable after return, without reusing them on a later
call. Decode must produce independent mutable values.
See [codec representation and limits](codecs.md).

## Constructors and executable configuration

Replace HTTP Handler with `NewHandler(inputCodec, outputCodec, maxBytes, invoke)`
and handle its `(http.Handler, error)` during setup. HTTP is v3; redundant target
capability flags were removed. Prior response layouts are not read. MaxBytes is
a symmetric wire limit, not a total callback memory bound. Contexts provide
cooperative cancellation and pre-dispatch guards, without rollback/hard interruption.
See [HTTP protocol](http-protocol.md).

AbsenceGrader returns a validated Absence stock adapter rather than GraderFunc.
Its kind/predicate must be valid before grading; malformed configuration fails
preflight even on empty evidence. Replace `sink.MarkIncomplete(reason)` with
`sink.MarkIncomplete()`, including custom EvidenceSink implementations. The fixed
host_incomplete category preserves privacy. Complete empty channels still support
absence proofs; graded/complete is not itself a quality pass.

Executable configs and callback adapters have no wire persistence contract.
Their JSON tags were removed; encoding/json may still marshal some values, but
that output is not a supported recipe. Use explicit Record/Envelope types and
ComparisonPolicy. Configure mutable stock settings before use and keep them
stable while concurrent operations run. Host callback registries remain host-owned.
See [preflight](preflight.md) and [concurrency](concurrency.md).

## Measurement and optimizer

Rename GatePolicy.MinimumQuality to QualityThreshold (`quality_threshold` on the
wire). It is a lower bound for higher-is-better and an upper bound for
lower-is-better; equality passes. The safe failure reason also becomes
quality_threshold. Comparison is v4, policy v2 and search v7 because they contain
the changed gate/comparison representation.

NumericObjective has only Descriptor. Move GraderID/MetricName into
Descriptor.SourceGrader/SourceMetric. Built-in descriptors require
AllDeclaredEligibility and AllRepeatsRequiredMissingness; custom semantics use a
host Objective. A stock numeric source grader must be planned on both experiments;
a missing runtime metric remains missing/inconclusive. MeasurementDiagnostic
localizes the first failed measurement by side/case/repeat/fixed category without
serializing a raw callback error. Quality and infrastructure health gates remain
separate. Rename Calibrate to EvaluateBinaryAgreement: it reports binary agreement
and confusion, without fitting probabilities or learning thresholds.

Candidate/Proposal/Lineage Parent becomes ParentRevision; candidate artifacts use
v2. Search v7 validates ordered attempts, derived lists/ranking/usage/states and
legal terminal phase combinations; it binds callback experiments to concrete
datasets and derived IDs before accepting them. Provenance includes dataset and
baseline revisions. Candidate limits bound received counts, not arbitrary host
string/description bytes. A calibration winner is not holdout pass or deployment
permission. See [optimizer migration details](optimizer-remediation.md).

Observation Result.State/Reason use exported State/Reason types and constants;
string conversions in consumers must be explicit. The wire values are unchanged,
so observation-result stays v3. Flush does not close admission: stop producers
before final Flush, or Cancel to close admission and request cancellation.

## Conformance and release tooling

LifecycleWithOptions allows host namespaces and test-only timeout settings.
Cleanup is registered immediately after Prepare returns, including partial-handle
errors; it runs with a detached bounded context. Prepare that never returns a
handle cannot supply one for cleanup. Budget conformance now tests Claim/Release,
idempotency, unknown liability, conflicts and concurrent claim-once. Hosts should
rerun conformance for their adapters. Passing pre-cancellation tests does not
prove in-flight callback cooperation. See [conformance](conformance-contract.md).

The root, contracttest and integrations/recipes modules are released together.
See the [release contract](release.md) for source and candidate revisions,
atomic publication and recovery.

## Optional streaming composition

The streaming adapter requires no SDK in core. Consumers returning lazy
handles must now finish/close streams within the target callback, retain billed
usage on error and mark partial capture incomplete. Use an explicit identified
conversion for reservation, target and judge receipts; unknown remains unknown,
and total-only receipts do not invent input/output. Keep trusted judge rubric
separate from projected data. Export individual measurements/status records with
stable identities and host dedup, not one experiment-level boolean.

The [optional recipes and runnable examples](../integrations/recipes/README.md)
show construction and exact host changes. The separate module is host reference
source included in root archives through v0.4.0. The shared release protocol now
includes it under the directory-prefixed `integrations/recipes/vX.Y.Z` tag for
future releases. Development replaces the current core; prepared release
manifests use the exact new version. See [release](release.md).
Artifacts and telemetry require independent privacy policies. Metric semantic
metadata remains in the host record because the telemetry DTO cannot carry it.
