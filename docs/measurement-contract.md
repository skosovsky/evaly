# Measurement and comparison contract

Comparison v4 uses an explicit Objective port. Its frozen identity declares metric ID and revision, native unit, finite minimum/maximum scale, higher/lower direction, eligibility revision, missingness revision and aggregation revision (`repeat-mean-case-mean-v1`, the supported fixed arithmetic aggregation). The host owns domain meaning and independent case selection; case IDs cannot establish independence. The reference aggregation is the arithmetic mean of all planned repeats for a case, then the mean of matched cases. Repeats never increase independent N.

## Execution, measurement and matched cases

1. Each side plans cases × repeats slots. Attempts include every trial record,
   including setup retries and placeholders for unstarted slots. Started counts attempts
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

An infrastructure_stop slot requires StopOnInfrastructure and never entered preparation. A budget_exhausted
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
