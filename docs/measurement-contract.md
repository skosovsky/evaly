# Measurement and comparison contract

Comparison v4 uses an explicit Objective port. Its frozen identity declares metric ID and revision, native unit, finite minimum/maximum scale, higher/lower direction, eligibility revision, missingness revision and aggregation revision (`repeat-mean-case-mean-v1`, the supported fixed arithmetic aggregation). The host owns domain meaning and independent case selection; case IDs cannot establish independence. The reference aggregation is the arithmetic mean of all planned repeats for a case, then the mean of matched cases. Repeats never increase independent N.

## Execution, measurement and matched cases

1. Each side plans cases × repeats slots. Attempts include every trial record,
   including setup retries and placeholders for attempts stopped before preparation. Started counts attempts
   that entered preparation. Dispatched counts target calls. Grade counts describe individual dispatched results
   by status and separately count skipped graders. A completed target can
   have a grader error. Cleanup failures count attempts.
2. Each side measures eligible cases using final attempts. Scored in Aggregate
   counts cases with an available measurement. A case can have many grades.
3. Matched coverage uses the paired measurable cases over the common eligible
   population. Only matched cases contribute to gate quality and regression.

Execution summaries and failure totals are available even for incompatible
manifests. An invalid comparison makes quality, matched coverage, means and
uncertainty unavailable. Check Verdict before using numeric placeholders.
Plan AssertionPolicy controls conformance checks. AssertionObjective.Policy
controls the comparison. An application must check operational requirements
separately, even when every quality threshold passes.

Eligibility is evaluated on the declared case identity before trial availability. Both sides must agree. Missing, failed or partially assessed final attempts are excluded with explicit reasons and never receive zero. A measurement is either present with a finite in-scale value, or missing with a reason. Numeric reference measurements select one declared grader/metric and verify unit, scale revision, range and direction. Assertion reference measurements apply the explicit all/any policy through the same port.

Selection runs once per declared CaseIdentity for both sides. A rejected case uses
the selector’s reason without measurement. For each eligible case, each side retains
its first missing reason in repeat order, including the literal `not_eligible`.
Any missing repeat rules out a case mean. Only the final attempt for each
repeat can supply a measurement. Failed attempts, usage errors and incomplete
grading never reach the measurement callback.

A gap stops further calls to the host’s Measure method for that case on that
side only. Compare evaluates the other side independently. The built-in NumericObjective
(value or pointer) still checks each remaining usable repeat. A different unit,
minimum, maximum, direction or scale revision on any available measurement
invalidates the comparison even if another repeat was missing. Inspect the
side, case and zero-based repeat in MeasurementDiagnostic. Recompute prior
decisions from the original experiments with their recorded policies.

Compare(baseline, candidate, objective, policy) retains side coverage and the common declared eligible denominator. Gates require side coverage, minimum matched coverage and minimum matched case count. Incompatible manifests or measurement metadata produce invalid comparison; insufficient samples produce inconclusive. Quality, regression, delta and paired case bootstrap use exactly the same matched cases, in the objective native scale. For lower-is-better objectives, quality is an upper threshold and regression reverses the delta direction. Thresholds are product policy, not significance tests.

The report retains objective provenance, per-case exclusions and independent sample count. Empty and one-case intervals carry explicit unavailable/degenerate reasons. Bootstrap assumes representative independent cases; the host owns group, time and content splits. There is no cluster bootstrap, sequential testing or multiple-comparison correction.

Breaking changes: Compare requires an Objective; MeanPassRate is replaced by Mean; comparison wire version is 4; numeric metrics declare Unit and ScaleRevision. There is no alternate assertion-only Compare path.

Reference identities also retain assertion policy or selected grader/metric. Unknown side means and matched means/delta use explicit availability flags; the report renders them as unavailable. A constant multi-case bootstrap sample records a degenerate reason. Objective identities are checked after callbacks, and each measurement callback receives a fresh permitted trial snapshot.

Numerical limits: both endpoints and their scale span (maximum minus minimum) must be representable as finite float64. Values and reported statistics follow ordinary floating-point rounding. Online means preserve identical values, including subnormal minima, without overflowing a full sum. The paired bootstrap uses the same stable mean; opposite-sign differences whose subtraction overflows use wider standard-library arithmetic for that update. This does not promise arbitrary-precision statistics.

Compare checks the same objective identity before and after measuring each
repeat. A temporary change invalidates the comparison even if the objective
returns to its original identity before Compare finishes.

An attempt with status infrastructure_stop requires StopOnInfrastructure
and never entered preparation. An earlier attempt in the same case/repeat
slot may already have failed setup and completed cleanup. Count both records
as attempts and only the first as started in that example. A budget_exhausted
attempt reached preparation but could not authorize the target. A cancelled
attempt may have been interrupted at either stage or after dispatch.

Grading is complete only for a completed target with all graders accounted
for by dispatched results and no usage error. A cancellation during grading
keeps paid grades but marks grading partial. Each skipped grader records the
same stop reason as the attempt. A separate usage error can have a different cause.

Restore checks each stop code against the stage reached. Before target dispatch
a reservation denial remains visible in the grading stop and skipped graders
even when the attempt is cancelled. A grader budget denial requires target
dispatch. After a completed target, an infrastructure stop without an accounting
error requires a grader error, at least one skipped grader and an enabled stop
policy. A search archive can check that policy only where the plan is known.

A full snapshot also supplies the ordered graders and evidence state. Calls
form a prefix of the plan and skipped graders form the remaining suffix.
With StopOnInfrastructure enabled a grader error ends that sequence, even
if the last returned grade is the error and grading is complete. A target
accounting failure prevents grading under this policy. Without it the target
accounting failure alone cannot explain a skipped grader. When CriticalEvidence
is enabled, loss of required evidence after a successful target prevents grading.

For both participants of the same pair schedule, Compare checks their joint
execution before calling Eligible or Measure, even if one run is incomplete.
Two individually valid snapshots can contradict each other if a pair ID was
reused. A schedule conflict returns ErrConflict with execution diagnostics
and no sealed quality verdict. ValidateExperiments checks the same constraint.

Always check the error from Compare. Report can render the execution
diagnostics returned with a conflict. It marks the verdict, measurements
and any missing objective metadata unavailable until a result is sealed.

## Comparing retained assessments

Use replay.Loader.Compare with the two trusted catalog pins (source and
result), their host indexes and a ComparisonPolicy. A single result index
covers both sides in order. The loader reopens both experiments and every
referenced assessment, verifies their identities and plan, and only then
measures. A missing referenced assessment is an integrity error. To record
unavailability, create a new result index with an explicit skip. No grader,
target, original application or projection read participates in comparison.

The separate reassessment report is an in-memory result. Keep its name and
revision separate from the original verdict. It identifies both experiment
revisions, both pins, each trial and assessment revision or omission, the
common new grader configuration, objective, thresholds and bootstrap seed.
It describes original execution separately from regraded quality. It is
outside the comparison v4 wire format. Recompute it from the pinned inputs.

A paired source must pass the original compatibility and joint execution
checks. For two independent sealed controlled runs, require distinct run
IDs, empty pair IDs and absent schedules. Compare every other compatibility
field except original grader revisions, including the dataset and ordered
case identities, selection, isolation and lifecycle, plan, capture settings,
output codec and projection. Match case identity and repeat without claiming
a shared schedule. Never combine independent and paired runs. RunPaired
still rejects unequal grader plans, and ordinary Compare remains strict.

The result must supply one common new plan. Only complete assessments
covering that plan may supply a measurement. Reject a mixed rubric.
Use original execution eligibility and final attempts, with no fallback
to older grades or attempts. Target failure, accounting error, incomplete
grading and missing new results remain unavailable. Reuse the built-in
numeric and assertion policies, including late scale checks after a gap,
matched case aggregation, seeded uncertainty and thresholds. Pairwise
preference checks are separate paid decisions and do not change the gate.

### Cost and order control

Run `go test -v ./examples/reassessment` or copy report_test.go and checks_test.go
into a consumer module. The example uses six synthetic monthly reports.
A replacement model scores the saved variance explanations against a
0.9 tone threshold. Without a retained period match and report revision
the judge abstains. There is no refresh of financial data. Keep
`variance-reassessment` beside the original comparison. The explicit skip
is `forbidden` for a denied view. An abstaining numeric grader yields
`metric_grader_unavailable`. Inspect its retained reasons for the cause.

Twelve independent scores at one synthetic unit each cost 12 units.
CheckPair on the same six pairs adds twelve decisions and twelve units.
A judge always choosing A disagrees on all six after order normalization.
These decisions diagnose position bias. They supply no independent scores.
For two alternatives we reject an Elo leaderboard. Even a single balanced
round costs 2 × 6 decisions, plus a rating initialization, update factor
and ordering policy. For k alternatives one balanced round would cost
6 × k × (k − 1) decisions at this tariff. Revisit a tournament only for
a measured multi-option selection problem with order controls and an
agreed budget. Check the replacement judge against reviewed labels before
adoption. The simulated threshold reversal provides no agreement evidence.

## Host diagnostics for channels and repeated runs

Run the external examples with `go test -count=1 -v ./examples/quality`.
The two examples use independent synthetic datasets. Keep GatePolicy and
repeat-mean-case-mean-v1 unchanged. Additional diagnostics are local views.
Do not persist them as fields of Comparison or use them to override a gate.

1. A phone dialogue and a chat dialogue each have two dependent responses.
   The host requires both responses to pass and submits one case per dialogue
   before interval estimation. Phone changes from 1 to 0 and chat from 0 to 1.
   The overall means are 0.5, matched N is two and delta is zero. Use the
   complete CaseIdentity as an external index key. A stale revision is an
   error. Give each selection its own revision. Show each exclusion, matched
   N and coverage. Rank raw candidate minus baseline differences in ascending
   order for success and descending order for failure. A missing channel has
   no mean, worst pair or coverage denominator. A single pair has a degenerate
   interval and cannot support inference. Selecting the worst observed channel
   supplies no evidence of statistical significance.
2. Two cases each have two scheduled repeats. Compare 11/00 with 10/01.
   Average success is 0.5 for each. At least one succeeds in 1/2 versus 2/2,
   both succeed in 1/2 versus 0/2. Count the last attempt in each slot.
   A failed preparation followed by success adds no slot. Report the number
   of incomplete cases and the denominator separately. Show rates only for
   complete cases and never treat missing results as failures. Without a
   known population coverage is unavailable. Without any complete case all
   three rates are unavailable. Repeats cannot increase independent N.

Keep channel selection and repeat summaries in the host examples. The first
depends on the client's dialogue boundaries. The second depends on its success
rule and handling of incomplete cases. Reconsider each independently when two
external consumers repeat the same calculation with the same denominator.
For the third independent example see [expert agreement](calibration-contract.md#expert-review-before-calibration).

Repeat availability follows the comparison's measurement rules. The final
attempt must be completed with valid accounting, complete grading and a
binary assertion result. A cleanup failure after grading does not erase the
measurement. Check cleanup failures separately and withhold host approval
even if all quality thresholds pass.
