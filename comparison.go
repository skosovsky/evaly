package evaly

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"sort"
)

const comparisonUnit = "case"
const pairedLimitation = "independent representative cases assumed; no multiple-comparison correction"
const singleLimitation = "one independent case: interval is degenerate and not inferential"

type GateVerdict string

const (
	GatePass         GateVerdict = "pass"
	GateFail         GateVerdict = "fail"
	GateInconclusive GateVerdict = "inconclusive"
	GateInvalid      GateVerdict = "invalid_comparison"
)

// ComparisonVersion is the supported persisted comparison format.
const ComparisonVersion = 4

// GatePolicy applies QualityThreshold in the native objective direction: a lower
// bound for higher-is-better, an upper bound for lower-is-better. Equality passes.
type GatePolicy struct {
	Revision               string  `json:"revision"`
	MinimumMatchedCases    int     `json:"minimum_matched_cases"`
	MinimumMatchedCoverage float64 `json:"minimum_matched_coverage"`
	MinimumCoverage        float64 `json:"minimum_coverage"`
	QualityThreshold       float64 `json:"quality_threshold"`
	MaximumRegression      float64 `json:"maximum_regression"`
	BootstrapSamples       int     `json:"bootstrap_samples"`
	Seed                   int64   `json:"seed"`
}
type Aggregate struct {
	Eligible        int         `json:"eligible"`
	Scored          int         `json:"scored"`
	Coverage        float64     `json:"coverage"`
	MeanAvailable   bool        `json:"mean_available"`
	Mean            float64     `json:"mean"`
	SetupFailures   int         `json:"setup_failures"`
	TargetFailures  int         `json:"target_failures"`
	GraderFailures  int         `json:"grader_failures"`
	CleanupFailures int         `json:"cleanup_failures"`
	Excluded        []Exclusion `json:"excluded"`
}
type Exclusion struct {
	CaseID string `json:"case_id"`
	Reason string `json:"reason"`
}
type Interval struct {
	Method     string  `json:"method"`
	Unit       string  `json:"unit"`
	Cases      int     `json:"cases"`
	Lower      float64 `json:"Lower"`
	Upper      float64 `json:"Upper"`
	Confidence float64 `json:"confidence"`
	Limitation string  `json:"limitation,omitempty"`
}
type CaseDifference struct {
	CaseID     string  `json:"case_id"`
	Baseline   float64 `json:"Baseline"`
	Candidate  float64 `json:"Candidate"`
	Difference float64 `json:"Difference"`
}

// CleanupSummary restricts the cleanup reason to a diagnostic code in comparisons.
type CleanupSummary CleanupStatus

type TrialSummary struct {
	Started           bool           `json:"started"`
	Side              string         `json:"side"`
	Dispatched        bool           `json:"dispatched"`
	Reason            string         `json:"reason"`
	UsageError        string         `json:"usage_error"`
	GradingState      string         `json:"grading_state"`
	GradingStopReason string         `json:"grading_stop_reason"`
	Grades            GradeCounts    `json:"grades"`
	ExperimentID      string         `json:"ExperimentID"`
	TrialID           string         `json:"TrialID"`
	CaseID            string         `json:"CaseID"`
	CaseRevision      string         `json:"CaseRevision"`
	Target            string         `json:"Target"`
	Fixture           string         `json:"Fixture"`
	Reset             string         `json:"Reset"`
	EvidenceRevision  string         `json:"EvidenceRevision"`
	Repeat            int            `json:"Repeat"`
	Attempt           int            `json:"Attempt"`
	Seed              int64          `json:"Seed"`
	Status            TrialStatus    `json:"Status"`
	Cleanup           CleanupSummary `json:"Cleanup"`
}

// MeasurementDiagnostic localizes the first measurement contract failure without
// retaining callback error text or domain values. Side is baseline or candidate.
type MeasurementDiagnostic struct {
	Side     string `json:"side"`
	CaseID   string `json:"case_id"`
	Repeat   int    `json:"repeat"`
	Category string `json:"category"`
}

type measurementContractError struct{ diagnostic MeasurementDiagnostic }

func (e *measurementContractError) Error() string { return e.diagnostic.Category }

type Comparison struct {
	BaselineExecution     ExecutionSummary       `json:"baseline_execution"`
	CandidateExecution    ExecutionSummary       `json:"candidate_execution"`
	MeasurementDiagnostic *MeasurementDiagnostic `json:"measurement_diagnostic,omitempty"`
	Trials                []TrialSummary         `json:"trials"`
	Version               int                    `json:"version"`
	Revision              string                 `json:"revision"`
	Baseline              string                 `json:"baseline"`
	Candidate             string                 `json:"candidate"`
	Verdict               GateVerdict            `json:"verdict"`
	Reasons               []string               `json:"reasons"`
	Policy                GatePolicy             `json:"policy"`
	BaselineAggregate     Aggregate              `json:"baseline_aggregate"`
	CandidateAggregate    Aggregate              `json:"candidate_aggregate"`
	Pairs                 []CaseDifference       `json:"pairs"`
	Uncertainty           *Interval              `json:"uncertainty,omitempty"`
	Objective             ObjectiveIdentity      `json:"objective"`
	MatchedEligible       int                    `json:"matched_eligible"`
	MatchedCases          int                    `json:"matched_cases"`
	MatchedCoverage       float64                `json:"matched_coverage"`
	MatchedMeansAvailable bool                   `json:"matched_means_available"`
	MatchedBaselineMean   float64                `json:"matched_baseline_mean"`
	MatchedCandidateMean  float64                `json:"matched_candidate_mean"`
	Delta                 float64                `json:"delta"`
	UncertaintyReason     string                 `json:"uncertainty_reason"`
	Unit                  string                 `json:"unit"`
}

func aggregate(
	r ExperimentRecord,
	objective Objective,
	identity ObjectiveIdentity,
	eligible map[string]Eligibility,
	a Aggregate,
) (Aggregate, map[string]float64, error) {
	values := map[string]float64{}
	final := finalTrials(r)
	for _, cs := range r.Manifest.Cases {
		if choice := eligible[cs.ID]; !choice.Eligible {
			a.Excluded = append(a.Excluded, Exclusion{cs.ID, choice.Reason})
			continue
		}
		a.Eligible++
		sum, reason, e := measureCase(r, cs, final, objective, identity)
		if e != nil {
			return a, values, e
		}
		if reason != "" {
			a.Excluded = append(a.Excluded, Exclusion{cs.ID, reason})
			continue
		}
		value := sum
		values[cs.ID] = value
		a.Scored++
		a.Mean = meanStep(a.Mean, value, a.Scored)
	}
	if a.Eligible > 0 {
		a.Coverage = float64(a.Scored) / float64(a.Eligible)
	}
	if a.Scored > 0 {
		a.MeanAvailable = true
	}
	return a, values, nil
}

// CompatibleWith reports whether two already validated manifests permit
// measurement under the same plan. It does not validate experiment records.
func (a ExperimentManifest) CompatibleWith(b ExperimentManifest) bool {
	x, _ := canonical(a.Graders)
	y, _ := canonical(b.Graders)
	return string(x) == string(y) && a.compatibleExecution(b)
}

func (a ExperimentManifest) compatibleExecution(b ExperimentManifest) bool {
	if a.State != sealedState || b.State != sealedState || a.Mode != controlledMode || b.Mode != controlledMode ||
		a.Dataset != b.Dataset ||
		a.Selection != b.Selection ||
		a.Lifecycle != b.Lifecycle ||
		a.Lifecycle.Isolation != Isolated ||
		a.Projection != b.Projection ||
		a.CapturePolicy != b.CapturePolicy ||
		a.Plan != b.Plan ||
		a.OutputCodec != b.OutputCodec ||
		a.CaptureMaxEvents != b.CaptureMaxEvents ||
		a.CaptureMaxBytes != b.CaptureMaxBytes ||
		a.CriticalEvidence != b.CriticalEvidence {
		return false
	}
	reqA, _ := canonical(a.CaptureRequirements)
	reqB, _ := canonical(b.CaptureRequirements)
	if string(reqA) != string(reqB) {
		return false
	}
	x, _ := canonical(a.Cases)
	y, _ := canonical(b.Cases)
	if string(x) != string(y) {
		return false
	}
	x, _ = canonical(a.CaptureKinds)
	y, _ = canonical(b.CaptureKinds)
	if string(x) != string(y) {
		return false
	}
	if a.PairID != b.PairID {
		return false
	}
	if a.PairID != "" {
		x, _ = canonical(a.PairSchedule)
		y, _ = canonical(b.PairSchedule)
		if string(x) != string(y) {
			return false
		}
	}
	return true
}
func Compare(baseline, candidate Experiment, objective Objective, p GatePolicy) (Comparison, error) {
	c := comparisonRecord(baseline, candidate, p)
	b, cv := baseline.Record(), candidate.Record()
	if _, err := RestoreExperiment(b); err != nil {
		return c, err
	}
	if _, err := RestoreExperiment(cv); err != nil {
		return c, err
	}
	c.BaselineExecution = collectExecution(&c, b, "baseline")
	c.CandidateExecution = collectExecution(&c, cv, "candidate")
	c.BaselineAggregate = c.BaselineExecution.failures()
	c.CandidateAggregate = c.CandidateExecution.failures()
	if !c.consistentPair(b.Manifest, cv.Manifest) {
		return c, ErrConflict
	}
	if ValidatePort(objective) != nil {
		return c, ErrInvalid
	}
	id := objective.Identity()
	c.Objective = id
	if validateGatePolicy(id, p) != nil {
		return c, ErrInvalid
	}
	if err := validateNumericObjectivePlan(objective, id, b.Manifest, cv.Manifest); err != nil {
		return c, err
	}

	if !b.Manifest.CompatibleWith(cv.Manifest) {
		return invalidComparison(c, "incompatible_manifests")
	}
	return measureComparison(c, b, cv, objective, objective)
}

func measureComparison(c Comparison, b, cv ExperimentRecord, left, right Objective) (Comparison, error) {
	id, p := c.Objective, c.Policy
	eligible, reason := comparisonEligibility(&c, b.Manifest, left, id)
	if reason != "" {
		return invalidComparison(c, reason)
	}
	ba, bvalues, e := aggregate(b, left, id, eligible, c.BaselineAggregate)
	if e != nil {
		return invalidMeasurementComparison(c, "baseline", e)
	}
	ca, cvalues, e := aggregate(cv, right, id, eligible, c.CandidateAggregate)
	if e != nil {
		return invalidMeasurementComparison(c, "candidate", e)
	}
	if left.Identity() != id {
		return invalidComparison(c, "objective_identity_changed")
	}
	c.BaselineAggregate = ba
	c.CandidateAggregate = ca
	differences := matchedDifferences(&c, b.Manifest.Cases, bvalues, cvalues)
	comparisonUncertainty(&c, differences, p)
	comparisonGate(&c, p, id)
	raw, e := canonical(c)
	if e != nil {
		return c, e
	}
	c.Revision = digest(raw)
	return c, nil
}

// meanStep avoids sum overflow and preserves identical subnormal values.
// Opposite-sign finite extremes can overflow subtraction; that rare branch
// computes the convex update in wider arithmetic before rounding to float64.
func meanStep(mean, value float64, count int) float64 {
	if count == 1 {
		return value
	}
	difference := value - mean
	if !math.IsInf(difference, 0) {
		return mean + difference/float64(count)
	}
	accumulator := new(big.Float).SetPrec(meanPrecisionBits).SetFloat64(mean)
	weight := new(big.Float).SetPrec(meanPrecisionBits).SetInt64(int64(count - 1))
	accumulator.Mul(accumulator, weight)
	accumulator.Add(accumulator, new(big.Float).SetPrec(meanPrecisionBits).SetFloat64(value))
	accumulator.Quo(accumulator, new(big.Float).SetPrec(meanPrecisionBits).SetInt64(int64(count)))
	result, _ := accumulator.Float64()
	return result
}
func bootstrap(values []float64, samples int, seed int64) *Interval {
	r := &Interval{
		Method:     "paired_case_bootstrap_percentile_pcg_v2",
		Unit:       comparisonUnit,
		Cases:      len(values),
		Confidence: bootstrapConfidence,
		Limitation: pairedLimitation, Lower: 0, Upper: 0,
	}
	if len(values) == 1 {
		r.Lower = values[0]
		r.Upper = values[0]
		r.Limitation = singleLimitation
		return r
	}
	// #nosec G115 -- preserve the full signed seed as its two's-complement bit pattern.
	unsignedSeed := uint64(seed)
	// #nosec G404 -- seeded sampling estimates statistical uncertainty, not security tokens.
	rng := rand.New(rand.NewPCG(unsignedSeed, 0))
	means := make([]float64, samples)
	for i := range means {
		for j := range values {
			means[i] = meanStep(means[i], values[rng.IntN(len(values))], j+1)
		}
	}
	sort.Float64s(means)
	r.Lower = means[int(math.Floor(bootstrapLowerTail*float64(samples-1)))]
	r.Upper = means[int(math.Ceil(bootstrapUpperTail*float64(samples-1)))]
	return r
}

func ExitCode(v GateVerdict) int {
	switch v {
	case GatePass:
		return 0
	case GateFail:
		return 1
	case GateInconclusive:
		return 2
	case GateInvalid:
		return invalidExitCode
	default:
		return invalidExitCode
	}
}

func validateGatePolicy(id ObjectiveIdentity, p GatePolicy) error {
	if ValidateObjectiveIdentity(id) != nil || p.Revision == "" || !finiteNonnegative(p.MinimumCoverage) ||
		p.MinimumCoverage > 1 ||
		p.MinimumMatchedCases < 1 ||
		!finiteNonnegative(p.MinimumMatchedCoverage) ||
		p.MinimumMatchedCoverage > 1 ||
		math.IsNaN(p.QualityThreshold) ||
		math.IsInf(p.QualityThreshold, 0) ||
		p.QualityThreshold < id.Minimum ||
		p.QualityThreshold > id.Maximum ||
		!finiteNonnegative(p.MaximumRegression) ||
		p.BootstrapSamples < 100 ||
		p.BootstrapSamples > 100000 {
		return ErrInvalid
	}
	return nil
}

func finalTrials(r ExperimentRecord) map[string]TrialRecord {
	final := map[string]TrialRecord{}
	for _, t := range r.Trials {
		key := t.CaseID + "/" + identityPart(t.Repeat)
		if old, ok := final[key]; !ok || old.Attempt < t.Attempt {
			final[key] = t
		}
	}
	return final
}

func unavailableReason(t TrialRecord, found bool, graders int) string {
	switch {
	case !found:
		return "trial_missing"
	case t.Status != Completed:
		return string(t.Status)
	case t.UsageError != "":
		return "usage_error"
	case t.GradingState != gradingComplete || len(t.Grades) != graders:
		return "grading_incomplete"
	default:
		return ""
	}
}

func measureCase(
	r ExperimentRecord,
	cs CaseIdentity,
	final map[string]TrialRecord,
	objective Objective,
	identity ObjectiveIdentity,
) (float64, string, error) {
	numeric := isNumericObjective(objective)
	reason := ""
	sum := 0.0
	for repeat := range r.Manifest.Plan.Repeats {
		if reason != "" && !numeric {
			break
		}
		t, ok := final[cs.ID+"/"+identityPart(repeat)]
		if missing := unavailableReason(t, ok, len(r.Manifest.Graders)); missing != "" {
			reason = cmp.Or(reason, missing)
			continue
		}
		cloned, e := cloneJSON(t)
		if e != nil {
			return 0, "", measurementFailure(cs.ID, repeat, "trial_clone")
		}
		if objective.Identity() != identity {
			return 0, "", measurementFailure(cs.ID, repeat, "objective_identity_changed")
		}
		m, e := objective.Measure(cloned)
		if objective.Identity() != identity {
			return 0, "", measurementFailure(cs.ID, repeat, "objective_identity_changed")
		}
		if e != nil {
			return 0, "", measurementFailure(cs.ID, repeat, "measurement_callback")
		}
		if e = ValidateMeasurement(identity, m); e != nil {
			return 0, "", measurementFailure(cs.ID, repeat, "measurement_invalid")
		}
		if !m.Present {
			reason = cmp.Or(reason, m.Reason)
		} else if reason == "" {
			sum = meanStep(sum, m.Value, repeat+1)
		}
	}
	return sum, reason, nil
}

func comparisonRecord(baseline, candidate Experiment, p GatePolicy) Comparison {
	var zeroAggregate Aggregate
	var zeroExecution ExecutionSummary
	var zeroObjectiveIdentity ObjectiveIdentity
	c := Comparison{
		BaselineExecution: zeroExecution, CandidateExecution: zeroExecution,
		Version:               ComparisonVersion,
		MeasurementDiagnostic: nil,
		Baseline:              baseline.Revision(),
		Candidate:             candidate.Revision(),
		Policy:                p,
		Unit:                  comparisonUnit,
		Reasons:               []string{},
		Pairs:                 []CaseDifference{},
		Trials:                nil,
		Revision:              "",
		Verdict:               "",
		BaselineAggregate:     zeroAggregate,
		CandidateAggregate:    zeroAggregate,
		Uncertainty:           nil,
		Objective:             zeroObjectiveIdentity,
		MatchedEligible:       0,
		MatchedCases:          0,
		MatchedCoverage:       0,
		MatchedMeansAvailable: false,
		MatchedBaselineMean:   0,
		MatchedCandidateMean:  0,
		Delta:                 0,
		UncertaintyReason:     "",
	}
	return c
}

func invalidComparison(c Comparison, reason string) (Comparison, error) {
	c.MatchedEligible = 0
	c.Verdict = GateInvalid
	c.Reasons = append(c.Reasons, reason)
	c.UncertaintyReason = "comparison_invalid"
	raw, e := canonical(c)
	if e != nil {
		return c, e
	}
	c.Revision = digest(raw)
	return c, nil
}

func comparisonEligibility(
	c *Comparison,
	m ExperimentManifest,
	objective Objective,
	id ObjectiveIdentity,
) (map[string]Eligibility, string) {
	eligible := map[string]Eligibility{}
	for _, cs := range m.Cases {
		v, e := objective.Eligible(cs)
		if objective.Identity() != id {
			return nil, "objective_identity_changed"
		}
		if e != nil {
			return nil, "eligibility_contract_error"
		}
		if (!v.Eligible && v.Reason == "") || (v.Eligible && v.Reason != "") {
			return nil, "eligibility_contract_invalid"
		}
		eligible[cs.ID] = v
		if v.Eligible {
			c.MatchedEligible++
		}
	}
	return eligible, ""
}

func matchedDifferences(c *Comparison, cases []CaseIdentity, bvalues, cvalues map[string]float64) []float64 {
	differences := []float64{}
	for _, cs := range cases {
		bv, bok := bvalues[cs.ID]
		v, cok := cvalues[cs.ID]
		if bok && cok {
			d := v - bv
			c.Pairs = append(c.Pairs, CaseDifference{cs.ID, bv, v, d})
			differences = append(differences, d)
			n := len(differences)
			c.MatchedBaselineMean = meanStep(c.MatchedBaselineMean, bv, n)
			c.MatchedCandidateMean = meanStep(c.MatchedCandidateMean, v, n)
			c.Delta = meanStep(c.Delta, d, n)
		}
	}
	return differences
}

func comparisonUncertainty(c *Comparison, differences []float64, p GatePolicy) {
	c.MatchedCases = len(differences)
	if c.MatchedEligible > 0 {
		c.MatchedCoverage = float64(c.MatchedCases) / float64(c.MatchedEligible)
	}
	if c.MatchedCases > 0 {
		c.MatchedMeansAvailable = true
		c.Uncertainty = bootstrap(differences, p.BootstrapSamples, p.Seed)
	}
	switch c.MatchedCases {
	case 0:
		c.UncertaintyReason = "no_matched_cases"
	case 1:
		c.UncertaintyReason = "one_independent_case_degenerate"
	default:
		c.UncertaintyReason = "independent_representative_cases_assumed"
		if c.Uncertainty.Lower == c.Uncertainty.Upper {
			c.UncertaintyReason = "constant_sample_degenerate"
		}
	}
}

func comparisonGate(c *Comparison, p GatePolicy, id ObjectiveIdentity) {
	c.Verdict = GatePass
	switch {
	case c.BaselineAggregate.Coverage < p.MinimumCoverage || c.CandidateAggregate.Coverage < p.MinimumCoverage || c.MatchedCases < p.MinimumMatchedCases || c.MatchedCoverage < p.MinimumMatchedCoverage:
		c.Verdict = GateInconclusive
		c.Reasons = append(c.Reasons, "insufficient_matched_coverage")
	default:
		badQuality := c.MatchedCandidateMean < p.QualityThreshold
		regression := c.Delta < -p.MaximumRegression
		if id.Direction == directionLower {
			badQuality = c.MatchedCandidateMean > p.QualityThreshold
			regression = c.Delta > p.MaximumRegression
		}
		if badQuality {
			c.Verdict = GateFail
			c.Reasons = append(c.Reasons, "quality_threshold")
		}
		if regression {
			c.Verdict = GateFail
			c.Reasons = append(c.Reasons, "regression")
		}
	}
}

func measurementFailure(caseID string, repeat int, category string) error {
	return &measurementContractError{
		diagnostic: MeasurementDiagnostic{Side: "", CaseID: caseID, Repeat: repeat, Category: category},
	}
}

func invalidMeasurementComparison(c Comparison, side string, err error) (Comparison, error) {
	if failure, ok := errors.AsType[*measurementContractError](err); ok {
		diagnostic := failure.diagnostic
		diagnostic.Side = side
		c.MeasurementDiagnostic = &diagnostic
	}
	return invalidComparison(c, "measurement_contract_invalid")
}

func validateNumericObjectivePlan(
	objective Objective,
	identity ObjectiveIdentity,
	manifests ...ExperimentManifest,
) error {
	if !isNumericObjective(objective) {
		return nil
	}
	for _, manifest := range manifests {
		planned := false
		for _, grader := range manifest.Graders {
			if grader.ID == identity.SourceGrader {
				planned = true
				break
			}
		}
		if !planned {
			return fmt.Errorf("%w: numeric source grader not planned", ErrInvalid)
		}
	}
	return nil
}
