# Bounded search contract (search v7)

The host supplies typed candidate codecs, revisioned proposer, objective and constraints. Every search uses one proposal protocol, including static enumeration. Proposals see sealed training/calibration datasets and cloned service feedback only. Feedback includes lineage, objective aggregate measurements, missingness/failure reasons; raw trials, outputs and references are absent unless an explicit revisioned host projection returns permitted references. Holdout data is never a proposal input. Holdout baseline structural validation does not call the objective before selection.

Rounds are zero based, bounded by MaximumRounds, MaximumCandidates and Timeout. Proposal and evaluation dispatches have deterministic unique search/round/phase identities and budget Reserve/Claim authorization. Claimed identities cannot dispatch twice. EvaluationUnits bounds orchestration dispatch liability separately from target/grader reservations inside Evaluate. Unknown usage retains liability; paid proposal usage and available experiment records survive errors. Cancellation, budget, deadline and structural protocol failures stop all subsequent dispatches. An empty proposal or explicit Exhausted flag means normal exhaustion; reaching configured round/candidate limits stops further search and forbids holdout.

Ranking uses the declared objective direction, with lexical candidate revision ties (candidate-revision-lexical-v1). BestMeasured records the best comparable native measurement, including infeasible candidates. Winner requires a sealed complete experiment, sufficient comparison, and revisioned host feasibility. Gate failure remains a measured candidate; winner additionally requires GatePass. No eligible winner is explicit. Selection is fixed before holdout, whose failure never starts another round. Holdout reuse is recorded through the host ledger. ID disjointness is mandatory; independence is claimed only after successful revisioned host split validation.

Search v7 records ordered rounds and evaluations, policy identities, stop state, constraints, comparison measurements and optional host projected references. Candidate records remain codec-owned generic descriptions with canonical content revisions. Restore verifies revisions and typed candidate descriptions, supported wire versions and structural invariants; it never invokes target or proposer. Old one-shot Config.Candidates and Validate are removed.

`Constraints[T]` receives a fresh decoded candidate and copied service measurement summary, including gate verdict. Candidate validity is codec-owned; constraint feasibility cannot override an incomplete experiment or failing gate. Ties compare full candidate revisions. Experiment IDs hash the full search ID, phase and candidate revision, fitting the artifact limit without truncating identity inputs; the separate claim identity includes round and position. All proposal attempts, including invalid encodings and duplicate identities, consume candidate capacity. Static proposers receive sealed candidates and decode a fresh value for each request.

`EvaluationUnits` reserves dispatch overhead independently of Evaluate's target/grader budget. A zero-unit claim still authorizes exactly one dispatch; a positive bound remains unknown liability because Evaluate returns an experiment rather than a separate overhead usage receipt. Proposal usage is reconciled even on callback failure; invalid nonfinite usage becomes unknown liability and stops search. Round `Received` preserves safe identity metadata of proposals returned together with errors, without dispatching or encoding those failed proposals. Unsealed invalid proposal history carries identity metadata but no revision or description; restore permits that shape only for invalid entries.

`ValidateResult` checks service structure, revisions, comparison identity, deterministic ranking and selection. `RestoreResult[T]` additionally restores every sealed candidate with the caller codec and returns an independent copy. Neither operation invokes objective, constraints, proposer or evaluation callbacks.

Detailed semantics, D39–D45/D47–D50 and migration: [optimizer remediation](optimizer-remediation.md).

History comparisons and HoldoutComparison require comparison v4. DecodeWire
rejects old nested versions or missing execution summaries. ValidateResult
and RestoreResult check the comparison revision, both sets of execution and
failure totals and every candidate row against its saved experiment. Only the
baseline revision is retained, so baseline rows are checked against their own
totals and against every other use of the same calibration revision. For
compatible plans, the candidate manifest also fixes the number of graders,
case identities, repeat and attempt limits and required sealed state. Restore
checks eligible, measured and matched counts against exclusions and pairs.
It does not rerun application measurements. Reopen the original baseline to verify its contents independently.
Keep older history with its original reader. Start a new search for v7.

A measured case requires a completed final attempt with complete grading and
no usage error for every repeat. Earlier setup failures still count as attempts.
The interval sample size must equal the number of pairs. The plan fixes the
seed of repeat i at plan seed + i. Inconsistent dispatch states and overflowing
grade counts invalidate the saved result.

Calibration and holdout use separate sealed baselines and one gate policy.
Restore checks dispatch before grading, preparation before cleanup and the
shared eligibility denominator. It verifies paired means, sample size and
the verdict against the recorded gate without invoking the evaluator.

A late change of objective identity invalidates all quality fields, including
selection counts, so that an invalid comparison cannot contribute to ranking.
Restore validates revision references even without a holdout comparison and
rejects overlapping case IDs across calibration and holdout snapshots.
Use Comparison.ValidateExperiments with both restored originals to check
execution rows and manifest compatibility independently of the search result.

Search checks the objective against its preflight identity before comparing
each experiment. An identity conflict stops the search. A grader reservation
or claim failure during calibration stops further evaluation with
`evaluation_budget`. Custom grade reasons do not control the budget.
Each phase uses a single dataset, including the baseline. Even with
incompatible execution plans, case IDs and revisions must agree within it.

A transient identity conflict recorded by Compare also stops calibration or
holdout, including when observed inside Measure. The failed phase retains
the experiment without a comparison. A calibration budget refusal recorded
in a trial requires a terminal evaluation_budget stop on the final attempt
of the final round. Restore checks this before accepting a ranking.

A target reservation or claim refusal still stops calibration if cancellation
arrives during that operation. A comparison failure ends the round. A change
of objective during a constraint or feedback callback discards that attempt's
comparison and quality before ranking. Earlier valid measurements remain
available for inspection.

For validated manifests, ExperimentManifest.CompatibleWith implements the
same comparison rule used in Compare. A compatible calibration candidate
fixes the shared plan even if the original baseline is unavailable. Restore
checks every other compared candidate against that plan, including claims
of incompatible manifests.

Compatible sides share CriticalEvidence. Restore checks baseline evidence
revisions against known evidence states and requires one stop policy across
all baseline trials. With StopOnInfrastructure enabled, a worker cannot
start another slot after triggering a stop. Restore uses the planned case and
repeat order, the effective worker count and the order within each pair.

The search also checks evidence revisions across calibration and holdout,
including snapshots without comparisons. A single worker cannot resume
dispatch after a slot was skipped because the run stopped. In a paired run
the other side can supply the cause of an infrastructure stop.

In a serial pair, an unseen peer can account for an infrastructure stop
only if its scheduled turn could precede the skipped attempt. After a setup
error and successful cleanup, an unused retry before the attempt limit
requires shared cancellation. Already active workers may finish.

An earlier slot skipped because of shared cancellation still occupies a
worker at the last actual start. One early skip can coexist with a later
start on a second worker. Two early skips preclude a third start with only
two workers.

Even when only the baseline revision is retained, a compatible calibration
entry establishes its plan. Once the shared revision and baseline rows have
been verified, Comparison.ValidateBaselinePlan checks compatibility and
the joint schedule for the other entries, including incomplete participants.
Use ValidateExperiments when both original experiments are available.
