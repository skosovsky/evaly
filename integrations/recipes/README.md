# Optional host recipes

This is a separate consumer Go module; core does not import its SDK dependencies.
The shared release protocol includes it under `integrations/recipes/vX.Y.Z` for
future releases. Historical releases through v0.4.0 contain reference sources
in the root archive but have no separately published recipes tag.
The host owns configuration, transport and persistent delivery. The adapter API
is described in [the normative contract](../../docs/composition-contract.md).

From the root checkout:

```sh
make test
make test-integration
make test-e2e
```

Development requires evaly v0.5.0 and replaces it with the checkout.
The tested combination is prompty v0.18.3, metry v0.11.1, OTel v1.48.0
and otelhttp v0.73.0. Check the final application with `GOWORK=off go list -m all`
and `go mod graph`. Another import can raise the SDK selected by Go.

The integration matrix tests v0.4.3 with its own archived recipes and the
candidate with its own packaged tests. Both use external applications without
replacements. Source checks use exact SDK commits and an indexed copy including
subpackages and testdata. A flowy fixture reproduces the resource schema conflict
in metry v0.10.2 on SDK 1.48.0. The supported combination also checks that
HTTPHandler preserves query parameters for the application while excluding them
from spans for both New and FromSDK. Verify separate instrumentation independently.
All transports and exporters are local. No live model credentials are needed.
See [verification](../../docs/verification.md) for exact source provenance.

Run the streaming example or complete disk/export roundtrip directly:

```sh
cd integrations/recipes
GOWORK=off go test -run ExampleStreamingTarget -v
GOWORK=off go test -race -count=1 -tags=e2e -run '^TestE2ERoundtripAndRealEvaluationDelivery' -v
```

## Consumer changes

Before: return a lazy handle from Target.Run, cast token counters to Units, infer
capture completeness from sampled telemetry, or publish an experiment as one
boolean evaluation.

After: construct `StreamingTarget[I,O,E]`. Bind the supplied context in `Open`,
synchronously record permitted domain effects in `Observe`, supply `Project` for
the terminal output, and explicitly declare source completeness in `Complete`.
`CloseTransport`, when needed, releases the host transport after source unwind;
its failure is joined with source/cancellation errors without erasing receipts.
The SDK stream is always closed even when this callback fails. Do not return
remote/lazy handles as evaluated output. Refusal and unresolved tool calls require
an explicit host domain target; this reference accepts completed output only.

Use the same immutable conversion for target, judge and reservation:

```go
policy := recipes.Conversion{
    Identity: "billing-total", SourceUnit: "token", Unit: "credit",
    Mode: "total", TotalRate: 1, Bound: 10,
}
upper := prompty.Usage{TotalTokens: 6, Known: []prompty.UsageCounter{prompty.UsageTotal}}
units, err := policy.ReservationUnits("token", upper)
// Handle err before configuring RunPlan.DispatchUnits; reserve before dispatch.
// RunConfig.Provenance.Provider records adapter and policy identities.
```

Rates use their exact binary-rational float representation; results round upward
to whole budget units and then upward to a representable float receipt. Choose
rates/bounds accordingly. Total mode requires known total; component mode requires
known input and output and never fabricates them. Do not sum cache/reasoning
breakdowns or cumulative stream snapshots again. Unknown keeps the reservation;
a known zero may settle to zero. Error does not prove no billable dispatch.

`JudgeAdapter` receives trusted instructions and typed projected data as separate
callback arguments. Its callback must finish execution and return final usage
with errors. Return `InsufficientEvidence` for an unavailable measurement; a
negative assertion is `Scored` with `Pass:false`. Structured decode failure is an
error, with usage retained. This separation is not a model injection guarantee.

`CaptureBridge.Record` preserves original sequence and trial correlation. Call
`Finish` with the actual source CaptureReport; a missing/failed/incomplete report
or sampled source marks evidence incomplete. Mark omitted or truncated events
incomplete even if your local numbering is contiguous. Classify nested payloads
and references before retention, and require the relevant capture kinds in the
host gate. Grade real domain outcomes separately from generated text.

Export uses `EvaluationSink` with a required privacy projection and atomic
`DeliverOne` callback. `ProjectEvaluations` omits raw grade reasons, usage,
trajectory and payloads by design. Each assertion/metric/status has its own
stable ID. Identity and measurement fields may not be rewritten by projection;
association/provenance/artifact references may be removed, never replaced with
foreign identities. Remove the whole association tuple together. Reasoning must stay
empty. Metric unit/scale/range/direction
remain in the host EvaluationRecord sidecar because the telemetry DTO has no
fields for them. Retain the artifact/sidecar as semantic authority.

`LocalRegistry{Recorder: tracker.EvaluationRecorder()}` is the process-local dedup
reference. Production uses a host durable registry; telemetry is not an outbox.
Retry partial or ambiguous delivery with the same policy and IDs. Reusing an ID
with changed projected content is a conflict. Delivery success means SDK
acceptance, not a durable collector acknowledgment. Preserve artifact verdicts
regardless of delivery. Artifact privacy is independent of sink privacy.

## Unsupported source sets

The audited SDK source SHAs are pinned in Go integration fixtures, rather than
moving default branches. The unsupported lane checks that the legacy prompty
snapshot lacks Stream, records the missing capabilities, and does not run semantic
fixtures. Missing network/Git/Go prerequisites fail the selected profile. The
negative result proves the unsupported boundary and does not count as a successful
stream/evaluation integration. Update source pins only after rerunning the full
semantic matrix against the intended new source set.

## Moving from standalone scores to operation links

Keep `ProjectEvaluations` for standalone records. For a linked delivery, capture
`metry.NewAsyncHandle(ctx)` in the actual operation span, record its trial and
experiment, then seal the entry with the frozen experiment revision. Configure
`EvaluationSink.Correlation` with an authenticated host scope and a read-only
`Lookup` that returns the stored `OperationLink` with its original key and
explicit export grant. Never copy the requested key onto a lookup result.
Authenticate the artifact's scope before calling Deliver. Scope is external
to the artifact. Separate registries and journals per tenant, even for identical
IDs. Treat handle tokens (including trace state) as private trusted data.
Use Marshal/ParseAsyncHandle with authenticated storage. JSON alone loses the
opaque handle. Do not log it. Check that trace state is safe to export.

Nil correlation, a missing entry (nil, nil) or no grant leaves original IDs
intact. A key mismatch or lookup failure aborts the batch. The privacy filter
runs after binding and may remove the link independently. The host must allowlist
metric names, units and other retained metadata or reject delivery. Keep the
same authorized snapshot and policy on retry. Stop if permission is revoked.
Version the policy for a deliberate new projection. Adding a link under a
previously accepted ID conflicts with the stored content.

Both metry v0.11.1 and source 4029c9e9 expose a linked root. The
[profile](../../docs/composition-contract.md#metry-evaluation-profile-recipes)
checks the link separately from parentage. Sampling can hide the operation or
its score. A trial ID alone carries no tracing information.

## Usage and acknowledgements

See [Example_usageReport](../../contracttest/testdata/observation/eval_run_test.go)
for local, single-worker bookkeeping. Before each call commit a unique
`Dispatch.ID`, action and immutable tariff to the application's transaction
log. Bind each Claim to that ID. Supply its reservation as OpenClaim until
settlement, even if dispatch never occurred. Use a synchronized durable log for
parallel runs. The application verifies experiment ownership, pins revisions
and authenticates every job, saved view, assessment and claim before building
a Journal. Regrades use the experiment revision as Source and trial ID as
Parent. Reusing one job/trial pair conflicts. Report only covers supplied jobs
and claims. The host must reconcile a crashed job without an artifact separately.

`Journal.Report` counts running targets and dispatched grades even on error.
Read Totals separately by job (empty for Run), grader flag, unit and conversion
revision. Unknown is a count. Unbound contains only counts for missing prices.
Open lists unresolved claims separately and can overlap measured actions.
Do not add reserves to spend. Totals require exact whole-unit sums representable
as float64. Overflow or precision loss rejects the report. No prices can be
reconstructed from spans, summaries or a bare Usage.

The [local ingestion test](ingestion_e2e_test.go) checks score-create HTTP 207
per event. Retry the unresolved event with unchanged score ID, event ID, name,
time and value. The [Langfuse migration FAQ](https://langfuse.com/faq/all/deprecated-api-migration)
distinguishes deprecated reads from score writes. Check the deployed endpoint
and its receipts yourself. This loopback fixture exercises no remote service,
authentication or durable retention. The application owns the persistent outbox,
receipt validation and reconciliation.

## Delivery identity migration

Replace `Deduplicates: true` with `BindDelivery: registry.BindDelivery` and
`DeliverOne: registry.Deliver` on the same LocalRegistry for local use. A durable
host must atomically bind the outer delivery ID to the supplied digest after
validation, reject mismatches with evaly.ErrConflict and resume identical
batches using idempotent per-record delivery. Keep the binding after partial
failure. Without BindDelivery the sink advertises at-least-once semantics.
Use a new delivery ID when changing policy or intentionally exporting another
revision. Never use a fresh ID merely to retry an uncertain acknowledgement.

BindDelivery receives the outer ID, batch digest and a map of child observation
IDs to digests. Check existing reservations and already accepted scores, then
reserve all identities together or none. DeliverOne must respect these same
reservations, including on direct calls. Mark each child accepted only after
success. Keep pending reservations across ambiguous responses. Use valid UTF-8
for policy names, IDs and metric metadata.

## October report

For a known, authorized sheet use [directReport](sources_integration_test.go).
Check the merged month and pinned revision, require both amounts, then compute
the result locally. Choose the longer path only to exercise the conversation,
retrieval and approval boundaries. Run from the repository root.

```sh
make test-integration MODULES=integrations/recipes
```

| Path to a verified answer | Cells read | Model calls | Payroll tool runs | Host lines |
| --- | ---: | ---: | ---: | ---: |
| Direct | 2 | 0 | 0 | 17 |
| Two turns with compiled evidence | 2 | 2 | 1 | 335 |

Counts cover nonblank, non-comment Go lines between function boundaries.
Compare directReport with ValidateToolCall through verify in
[finance](finance_integration_test.go) (187) plus readCell through compileFacts
in [sources](sources_integration_test.go) (148). Exclude imports, common data
types, scripted model (75 lines for Execute and respond), scenario driver,
evaluation and tests. Publication is optional on either path and adds another
280 lines from type publication through resume in the [journal example](publication_integration_test.go).
The direct example stops at the answer. The full scenario also performs one
simulated publication after confirmation and two local evaluations.
These are fixture counts for bounded synthetic inputs, not production estimates.

The [scenario](scenario_integration_test.go) seals the expected answer with
the case, asks for the period and handles a repeated answer. It verifies both
read orders. An old sheet, missing value or lost context records a failure
code. A missing acknowledgement can leave one effect even on a failed trial.
Audit the separate receipt before resuming. The example uses a trusted directory
per trial, one writer, a fresh in-memory runner and restored toolsy snapshots.
It models restart between saved checkpoints. It provides no general crash or
concurrent-writer guarantee. A missing mapping requires host reconciliation.
The host owns access, formula, price, final decision and durable storage.

### Integration handoff

* Use prompty v0.18.3 and its integration/toolsy bridge for batch admission
  and history. Replace calls to the removed ExecuteWithTypedTools helper.
  toolsy v0.22.2 runs admitted tools. A binder timeout retains the cause and
  reports CodeTimeout. Check the final transformed output with guardy v0.16.1.
* flowy v0.16.1 and its integration/toolsy activity bind operation and call
  IDs. On cancellation keep ErrCheckpointerRequired alongside the cancellation
  if no checkpoint store was supplied. routery v0.8.1 owns stream lifetime.
* ragy v0.12.2 and its integration/contexty bridge check delivery after
  contexty v0.14.2 compilation. Keep developer instructions separate from
  source data. Drop private history before sending the second request.
  metry v0.11.1 links both scores to the host span.
* The external consumer also imports flowy/ext/otel from the flowy module.
  Both graphs use SDK 1.48.0 and otelhttp 0.73.0. flowy and metry already
  require OTel 1.48.0. toolsy raises x/tools from 0.53.0 to 0.54.0 in the
  recipes graph. Both tool bridges and toolsy require jsonschema-go 0.4.4.
  New scenario dependencies are exercised with the integration build tag.
* Kosmify maintainers should update tests/evaluation/README.md from v0.4.0
  and check judge compilation separately with e2e_llm. The archived fixture
  referenced postgres.NewStubAgentTemplateRepo. Use an explicit
  AgentTemplateRepository if maintaining that branch. At f876251a the old
  fixture was gone, judge compiled and the 31 recorded offline tests plus
  one new check passed. No live model or iiko environment was exercised.
