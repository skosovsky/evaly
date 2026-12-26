# Structural wire contract

Service envelopes use `DecodeWire[T]` before semantic Restore/Validate checks. The supported roots are the sixteen published schema kinds; arbitrary host types are rejected. Domain codecs and opaque `json.RawMessage` values remain host-owned. Reflection describes explicit service envelope fields only.

JSON tags define presence: fields without `omitempty` are required even at zero. Scalar values and structs forbid null; pointers, slices and maps permit null except declared non-null collections (`CalibrationReport.Groups` and `PairSchedule.Slots`). RawMessage accepts any JSON unless an explicit field rule narrows it. Unknown struct properties, duplicate keys, trailing JSON, invalid scalar types, integer overflow, unsupported versions, declared enums and collection limits are rejected. Signed/unsigned integers have their Go storage range; integral decimal/exponent numbers are accepted and normalized for decoding. Zero is valid unless a field rule specifies a positive minimum or constant. Maps permit arbitrary keys with values constrained by their element type; extension and domain JSON stay opaque.

`internal/wirecontract` produces both runtime structural validation and generated schemas from these same definitions. JSON Schema validates shape, not checksums, identity relationships, evidence trust, assessment plans, or state transitions. Typed Restore/Validate functions perform these additional semantic checks. A typed struct passed directly to Restore has no original JSON presence information; callers reading bytes must first use DecodeWire. Size limits remain explicit at transport/store boundaries rather than a hidden global decoder limit.

HTTP request and response major versions are 3. Complete evidence delivery requires an empty reason; incomplete delivery requires a reason. These relationships, codec compatibility and target-error/output relationships are protocol semantics checked after structural decoding. Earlier HTTP versions are unsupported. No runtime validator dependency is introduced.

Current revision breaks are explicit: comparison is version 4; experiment, assessment and observation-result are version 3; search is version 7. Calibration is a version-1 kind. Previous schemas for replaced formats are removed and their major versions are unsupported. Other wire kinds retain their current versions, including scenario version 2; HTTP request/response are version 3.

Numeric grade metrics require `unit` and `scale_revision` alongside finite bounds and direction. Comparison records an objective identity, common eligible denominator, matched case count/coverage, exclusions and availability flags for observed means. Gate quality/regression thresholds use the declared native scale; only coverage remains in [0, 1]. Paired experiment records contain the complete case/repeat schedule rather than experiment-wide order. Calibration stores nonnegative confusion counts and rates with nullable values; a rate's zero-denominator relationship, schedule integrity and compatible measurement metadata are semantic validations after structural decoding.

Search v7 records bounded rounds, received proposal lineage, measurements,
feasibility and the distinct best measured candidate and selected winner. Runtime
restore additionally validates candidate/experiment/comparison links, deterministic
ranking, bounds, stopped-state ordering and nonnegative budget/usage fields. Rejected
duplicate proposals remain audit entries; they cannot become ranking entries.

Comparison policy is a version-2 kind. It carries an explicit assertion or numeric
objective descriptor and gate; builtin descriptor semantics are validated by
`ComparisonPolicy.Resolve` after structural decoding. Arbitrary callbacks and custom
eligibility/missingness behavior are unsupported in JSON policies; they remain
library ports. See [CLI comparison contract](cli-contract.md).

Optimizer candidate records use schema v2 (`ParentRevision`). See [optimizer migration](optimizer-remediation.md).

Comparison v4 requires baseline_execution and candidate_execution. These
summarize experiment state, planned slots, recorded attempts, attempts that
started preparation, target dispatch and outcomes,
partial grading, usage and cleanup failures, grade counts and the plan rule.
Each trial summary identifies its side, preparation, target dispatch, grading state, grade
counts and bounded reason codes. Unknown source reasons become unspecified.
TrialSummary.Cleanup uses CleanupSummary. Its reason must be a known code,
including when decoding comparison or search JSON. Experiment v3 keeps
CleanupStatus. Each transition in a state array occupies one element.
Grade messages, callback errors and response bodies are absent. Side and trial
ID together identify the row even for a self-comparison. Execution counts
cover all attempts. Metric coverage counts measurable eligible cases. Matched
coverage counts comparable pairs over eligible cases.

Search v7 embeds v4 throughout history and holdout. On restore, verify both
sets of counts against summary rows and compare the candidate rows against
the saved experiment. The baseline is referenced by revision only. Checking
that reference against raw baseline data requires the host's original record.

## Host ledger for paired rescoring

The example host owns two immutable version-1 index records outside Envelope.
Its private store uses create-only files and an independently trusted catalog
of tenant, source pin and job pins. An index pin is SHA-256 of the exact Go
JSON encoding of the record. Reject unknown versions, alternate encodings,
duplicate fields and mismatched pins. Treat catalog publication as the commit
point. Unpublished rows are orphans. Production storage must provide its own
access control, durability, job allocation and atomic catalog publication.
A digest calculated from the supplied record alone cannot authenticate it.

Source includes tenant, baseline and candidate IDs and sealed revisions, with
one ordered binding per trial (run, trial, case ID and revision, repeat,
attempt, evidence revision, projection policy, view ID and revision).
A missing binding has no view ID or revision. A retained view carries the
permitted trial correlation in its evidence. Validate coordinates and the
entire inventory against both sealed runs on read. Results bind the source
pin, fresh job, ordered grader plan and one row per binding. Each row has
either a skip code or a separate assessment ID and revision. Validate the
assessment envelope and revision, Source (experiment revision), Parent
(trial ID), View (retained revision), Mode (rescore) and exact plan against
the trusted source and job. The source can be audited after projection
deletion. View v1 and assessment v3 are unchanged. No new wire kind is used.
