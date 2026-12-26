# Streaming composition contract

This contract is normative for the optional `integrations/recipes` consumer module.
Core owns immutable evaluation records, lifecycle, grading and budget ports. The
host owns domain types, external SDKs, instructions, privacy, pricing, accounting
units and delivery recovery. Core imports no integration dependency.

## Adapter contracts (declared before implementation)

`StreamingTarget[I,O,E]` has an identity, conversion, opener, frame observer and
output projection. `Open` binds the trial context and returns a single-use stream;
`Observe` synchronously writes domain events through the trial evidence sink.
`Project` returns a permitted typed output only after complete consumption.
No deferred handle is supported. Callbacks must cooperate with context and must
not spawn work that survives their return. Configuration is immutable during use.

| Source state | Target result | Accounting / evidence |
| --- | --- | --- |
| completed, completed provider outcome | project output | terminal receipt, declared coverage |
| completed, refusal/tool calls/incomplete/paused | unsupported/error | retain receipt, mark incomplete |
| source error or premature EOF | target error | partial receipt/events, incomplete |
| cancellation or interrupted consumption | cancelled/error | partial receipt/events, incomplete |
| observation/projection/close error | target error | retain known receipt, incomplete |

Consume synchronously, always close, then read final status. Preserve all causal
errors with `errors.Join`, including cancellation and close errors; no error text
is persisted. Provider outcome never establishes business success. The host grades
actual effects independently from answer text. A source error is not retried.

`Conversion` binds identity, source/target units (source counters are tokens only), total or input/output mode,
positive rates (exact binary rationals), upward whole-unit rounding and a finite upper bound. The same
policy converts reservation receipts and final target/judge receipts. Presence is
explicit. Total-only receipts work in total mode, never fabricate a breakdown,
and are unknown in component mode. Unknown retains liability. Invalid metadata,
incompatible units, arithmetic overflow and receipts exceeding the bound return
an error with unknown usage. Cache/reasoning counters are overlapping components,
not additive expenses. Stream updates are accumulated by the source SDK; convert
only its final cumulative snapshot, never sum cumulative frames.

`CaptureBridge` serializes ordered events into an existing EvidenceSink. Original
positive source sequence and correlation are retained. Source omission, sampling,
truncation, failure or incomplete terminal report calls MarkIncomplete; contiguous
local numbering cannot prove source coverage. Payload retention is performed by
CapturePolicy before storage. The host must classify nested fields/references.

`JudgeAdapter[I,O,R]` passes the trusted rubric and projected data as separate
arguments to a host invocation callback returning a canonical response plus error.
Its decoder returns a Grade; usage is converted even on error. Unavailable is
InsufficientEvidence, not a zero score; invalid decoding is GraderError through
existing grading infrastructure. These boundaries do not establish live model
injection immunity. Response privacy and capture remain explicit host duties.

`ProjectEvaluations` projects a validated experiment into individual assertion,
metric and unmeasured-status records. IDs hash artifact revision, experiment/trial,
full grader identity, result kind/name and export policy identity. Error/missing
results have no score/outcome. Metric unit/scale/range/direction remain in the host
record: the external evaluation DTO has no corresponding fields and is not a
lossless artifact. Never infer metric semantics from telemetry alone.

`EvaluationSink` applies a required host projection before recording. It permits removal (not replacement) of association/provenance/artifact references
for privacy; association is retained or removed as a complete tuple. It rejects
identity/measurement metadata rewrites, validates every projected record before
side effects, and uses a host-provided atomic delivery callback per record. The
callback owns durable dedup and changed-content conflict. A local dedup reference
holds a mutex across record acceptance and supports repeat after ambiguous ack;
it is process-local only. Failure after some records means partial delivery; retry
keeps IDs and the host registry avoids duplicate observations. Export never alters
the artifact verdict. No exactly-once or durable outbox claim is made.

## Reproducibility

Store adapter identities and conversion policy identity in Provenance.Provider;
CapturePolicy and grading projection have their existing manifest identities.
Privacy for artifacts and exported records is independent of telemetry sampling.
Source and published dependency matrices run the same semantic tests. No network
credentials are required. SDK test transports prove contract composition, not
production service availability or model accuracy.

## Consumer profiles

| Profile | evaly | prompty | metry | OTel / otelhttp |
|---|---|---|---|---|
| Published baseline | all archives v0.4.3, ca22f411d822b734362202f9ca5759d3af7681ef | v0.15.0 | v0.9.0 | 1.47.0 / 0.72.0 |
| Alignment control | v0.4.3 | v0.17.3 | v0.10.2 | 1.47.0 / 0.72.0 |
| Local artifacts | v0.5.0-rc.1 in a private proxy | v0.18.3 | v0.11.1 | 1.48.0 / 0.73.0 |
| Source | indexed core and recipes | 4773765a67a1f259d3998615f51b481185a2a20a | 9e6f2dedd799d4e6b7594388767ac20f055451ef | 1.48.0 / 0.73.0 |
| Unsupported | indexed core and recipes | 860146dd6e74154abbaad415d9a44e112a05c16d | bd61e299a084880437fc79639c2ea14ad75b54a5 | missing prompty.Stream |

All profiles use GOWORK=off. Archive consumers permit no replacements.
Only the two source profiles substitute the indexed core and the exact
SDK checkouts. Development modules require core v0.4.3 with relative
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

## metry evaluation profile (recipes)

GenAI [0.1.0 evaluation events](https://github.com/open-telemetry/semantic-conventions-genai/blob/v0.1.0/docs/gen-ai/gen-ai-events.md)
are checked on exported data. For each measured result expect
`gen_ai.evaluation.result`, `gen_ai.evaluation.name` and one of
`gen_ai.evaluation.score.value` (metric, including known zero) or
`gen_ai.evaluation.score.label` (assertion). Unmeasured grades use a metry
status with neither score field. metry may bucket names and fingerprint labels.
These status and privacy conventions are local. No explanation or raw data.

The host captures a trusted AsyncHandle at the operation and authorizes export
by application scope, experiment ID, frozen revision and trial ID. Bind before
privacy projection. Mismatched keys abort the entire delivery. No grant or no
binding keeps the original observation and association IDs without a link.
Projection can remove the link or an entire association but cannot supply or
replace identities, measurement or text. metry creates a new root with a span
link. This is local operation correlation, not event placement on the original
span or a gen_ai.response.id mapping. No claim of full semantic equivalence.
Sampling may discard either span. Use original trial evidence and the host
dispatch journal for effects and spend. Core depends on neither SDK.

For deduplicated delivery combine an atomic BindDelivery with an idempotent
DeliverOne. Bind the nonempty outer observation ID to a digest of the envelope
checksum, policy and ordered projected records (including handles) after all
validation and before any delivery. Reject changed content even if the new
experiment revision changed every child ID. Retrying the same binding resumes
child delivery. Without a binder the advertised guarantee is at least once.

BindDelivery must also check and reserve every child ID and digest atomically
with the batch, including prior individual records and pending reservations.
Binding does not imply acceptance. A recorder failure can still leave a prefix
delivered. Delivery and policy IDs must be nonempty valid UTF-8 before JSON
encoding. Core Export checks the outer ID before cloning.
