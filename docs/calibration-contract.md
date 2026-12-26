# Binary calibration contract

EvaluateBinaryAgreement compares one declared grader revision with host supplied binary human labels. It does not measure human disagreement: each case has at most one label. Labels and records must have unique, nonempty case revisions, and every grade is validated, including records without labels. Different grader revisions are a conflict. Binary prediction means the existing `all` assertion rule; a scored numeric-only grade has no binary prediction and is an abstention.

The report is a new service wire format, `calibration` version 1. `Counts.Eligible` is the union of labeled and recorded cases, `Labeled` counts human labels, and `Reviewed` counts cases with both a label and a binary prediction. TP/TN/FP/FN use human pass as positive. `Unreviewed = Eligible - Reviewed`. Missing labels and missing records are counted explicitly. Errors count grader-error records; abstentions count non-applicable, insufficient-evidence, and numeric-only records. These diagnostic counts may overlap missing labels; they do not create predictions or zero scores.

Every rate stores its numerator, denominator, and nullable value. Coverage is Reviewed/Eligible; label coverage is Labeled/Eligible; accuracy is (TP+TN)/Reviewed; precision is TP/(TP+FP); recall is TP/(TP+FN); specificity is TN/(TN+FP); false-positive rate is FP/(FP+TN); false-negative rate is FN/(FN+TP). Zero denominator gives a null value, never a fabricated zero or one. Empty input is a valid unavailable report. Report validation checks all count identities and recomputes every rate. The report revision hashes its canonical representation with the revision field blank; tampering with aggregate data, rates, groups or grader provenance invalidates it.

Optional group labels belong to the host and attach to human labels. They are opaque names, unique per case. Each group reports the same counts and rates on its labeled cases, including missing records. Groups can overlap and must not be summed as disjoint populations. Reports retain no raw inputs, references, grade explanations, or sample content. Results are sorted by group name for deterministic persistence. Evaly does not infer representativeness, independence, causal effects, or acceptable error thresholds from these labels.

Breaking change: the former floating coverage and disagreement-only report are removed. Consumers use the explicit confusion counts and nullable rates. Numeric grades carry declared unit and scale revision, owned by the host; calibration never converts numeric scores to binary predictions.

## Expert review before calibration

Run `go test -count=1 -v ./examples/reassessment` with all example files.
Use only the candidate side of the six saved monthly reports, one grade per
case revision from review / tone-v1 / replacement. Keep original assessments
separate. The twelve independent decisions cost twelve fixture units for both
sides. A separate two-order CheckPair experiment costs twelve more. Neither
the original decision nor the order check supplies a label.

A–F denote six distinct case revisions in period order. Two synthetic experts
review ABC and ABD respectively. They agree on A and disagree on B. Expect
two shared cases, one conflict and one missing review per expert within the
union. Reject duplicate IDs per expert. Only matching reviews become approved
automatically. Leave B pending until adjudication. Do not infer labels for
single reviews. Compare the approved labels to restored numeric grades without
adding assertions. Six abstentions leave accuracy undefined.

Exercise binary reporting separately on synthetic assertion grades with a
distinct grader revision. Use four independently confirmed binary labels
(one TP, TN, FP and FN), a grader error and an abstention. Count unlabeled
records, missing grades and rates with zero denominators explicitly.
Errors and abstentions supply no binary prediction.

Count repeated labels and usable predictions separately in disjoint development
(A, B, C) and held-out (D, E, F) partitions before considering model changes.
Partition by case, never by run side or repeat. These fixtures cannot establish
independence or representativeness in production. Decline alpha until repeated
judgments with adequate variation exist in both samples. Decline tuning the
judge or threshold without independent validation, approved labels and a
prespecified loss for false positives and false negatives. Keep adjudication
in the host until two external clients share a denominator and approval rule.
Calibration v1 is unchanged. No new optimizer is needed.

In this fixture development has two double-rated cases, three approved after
adjudication and zero usable binary predictions. Held-out has zero double-rated
cases, one approved and zero usable predictions. The intersection of case
revisions between these partitions is empty. The separate binary control
returns TP = TN = FP = FN = 1, accuracy 2/4 and coverage 4/6. Its last two
records have no human label. Removing all predictions but A leaves three
missing records and undefined specificity. These counts test the reporting
contract and do not estimate the accuracy of the replacement model.
