package optimizer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"sort"
	"strconv"

	"github.com/skosovsky/evaly"
)

func RestoreCandidate[T any](r CandidateRecord, c evaly.Codec[T]) (Candidate[T], error) {
	if err := evaly.ValidatePort(c); err != nil {
		return Candidate[T]{}, err
	}
	if err := evaly.ValidateCodecIdentity(c.Identity()); err != nil {
		return Candidate[T]{}, err
	}
	if r.Codec != c.Identity() {
		return Candidate[T]{}, evaly.ErrUnsupported
	}
	value, e := c.Decode(append([]byte(nil), r.Description...))
	if e != nil {
		return Candidate[T]{}, e
	}
	candidate, e := Seal(r.ID, r.ParentRevision, r.Algorithm, value, c)
	if e != nil {
		return Candidate[T]{}, e
	}
	if !reflect.DeepEqual(candidate.Record(), r) {
		return Candidate[T]{}, evaly.ErrConflict
	}
	return candidate, nil
}

// ValidateResult verifies persisted protocol semantics without dispatching host callbacks.
func ValidateResult(r Result) error {
	if err := validateResultEnvelope(r); err != nil {
		return err
	}
	if err := validateResultSemantics(r); err != nil {
		return err
	}
	dispatch := map[string]bool{}
	candidate := map[string]Evaluation{}
	if err := validateResultRounds(r, dispatch); err != nil {
		return err
	}
	if !distinctRevisions(r.Provenance) || !distinctExperimentRevisions(r) || !sameCalibrationCases(r) {
		return evaly.ErrConflict
	}
	var baseline *evaly.Comparison
	for _, entry := range r.History {
		if err := validateResultEvaluation(r, entry, dispatch, candidate); err != nil {
			return err
		}
		if entry.Comparison != nil {
			if baseline != nil && !sameBaseline(baseline, entry.Comparison) {
				return evaly.ErrConflict
			}
			baseline = entry.Comparison
		}
	}
	expected, err := validateResultRanking(r, candidate)
	if err != nil {
		return err
	}
	if err = validateResultSelection(r, candidate, expected); err != nil {
		return err
	}
	if baseline != nil && r.HoldoutComparison != nil && baseline.Policy != r.HoldoutComparison.Policy {
		return evaly.ErrConflict
	}
	if err := validateResultHoldout(r); err != nil {
		return err
	}
	return validateSearchSnapshots(r, baseline)
}

func RestoreResult[T any](r Result, c evaly.Codec[T]) (Result, error) {
	if e := ValidateResult(r); e != nil {
		return Result{}, e
	}
	if e := evaly.ValidatePort(c); e != nil {
		return Result{}, e
	}
	if e := evaly.ValidateCodecIdentity(c.Identity()); e != nil {
		return Result{}, e
	}
	for _, entry := range r.History {
		if entry.Candidate.Revision != "" {
			if _, e := RestoreCandidate(entry.Candidate, c); e != nil {
				return Result{}, e
			}
		}
	}
	b, e := json.Marshal(r)
	if e != nil {
		return Result{}, e
	}
	var out Result
	if e = json.Unmarshal(b, &out); e != nil {
		return Result{}, e
	}
	return out, nil
}

// Both comparisons have already been checked against their candidate snapshots.
func sameBaseline(a, b *evaly.Comparison) bool {
	n := a.BaselineExecution.Attempts
	return a.Policy == b.Policy && a.BaselineExecution == b.BaselineExecution &&
		slices.Equal(a.Trials[:n], b.Trials[:n])
}

func validateComparison(c evaly.Comparison, r evaly.ExperimentRecord) error {
	if identityChanged(c) || c.BaselineExecution.State != sealedState ||
		evaly.ValidateObjectiveIdentity(c.Objective) != nil {
		return evaly.ErrInvalid
	}
	exp, err := evaly.RestoreExperiment(r)
	if err != nil {
		return err
	}
	if err = c.ValidateExecution(exp); err != nil {
		return err
	}
	cases := map[string]string{}
	seen := map[string]bool{}
	for _, cs := range r.Manifest.Cases {
		cases[cs.ID] = cs.Revision
	}
	for _, row := range c.Trials[:c.BaselineExecution.Attempts] {
		if cases[row.CaseID] != row.CaseRevision {
			return evaly.ErrConflict
		}
		seen[row.CaseID] = true
	}
	if len(cases) != len(seen) {
		return evaly.ErrConflict
	}
	return nil
}

func validateCandidateRecord(r CandidateRecord) error {
	if r.ID == "" || r.Algorithm == "" || evaly.ValidateCodecIdentity(r.Codec) != nil {
		return evaly.ErrInvalid
	}
	revision := r.Revision
	r.Revision = ""
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	b, e = evaly.CanonicalJSON(b)
	if e != nil {
		return e
	}
	h := sha256.Sum256(b)
	if hex.EncodeToString(h[:]) != revision {
		return evaly.ErrConflict
	}
	return nil
}

func validateResultEnvelope(r Result) error {
	if r.Version != resultWireRevision {
		return evaly.ErrUnsupported
	}

	wire, wireErr := json.Marshal(r)
	if wireErr != nil {
		return evaly.ErrInvalid
	}
	if _, err := evaly.DecodeWire[Result](wire); err != nil {
		return err
	}
	if _, err := evaly.NewEnvelope("search", r.ID, struct{}{}); err != nil {
		return err
	}
	if r.ID == "" || r.Revision == "" || r.Algorithm == "" || r.Split == "" || r.StopRevision == "" ||
		r.ProposalRevision == "" ||
		r.ConstraintsRevision == "" ||
		r.TieRevision != TieRevision ||
		r.MaximumRounds <= 0 ||
		r.MaximumRounds > 10000 ||
		r.MaximumCandidates <= 0 ||
		r.MaximumCandidates > 10000 ||
		r.TimeoutNanoseconds <= 0 ||
		evaly.ValidateObjectiveIdentity(r.Objective) != nil {
		return evaly.ErrInvalid
	}
	if r.State != completedState && r.State != stoppedState {
		return evaly.ErrInvalid
	}
	if r.State == stoppedState && r.Reason == "" || r.IndependenceValidated != (r.SplitValidationRevision != "") {
		return evaly.ErrInvalid
	}
	cloned := r
	if e := sealResult(&cloned); e != nil {
		return e
	}
	if cloned.Revision != r.Revision {
		return evaly.ErrConflict
	}
	if len(r.RoundHistory) > r.MaximumRounds || len(r.History) > r.MaximumCandidates {
		return evaly.ErrInvalid
	}
	return nil
}

func validateResultRounds(r Result, dispatch map[string]bool) error {
	for index, round := range r.RoundHistory {
		if round.Index != index || round.DispatchID != r.ID+"/proposal/"+strconv.Itoa(index) ||
			round.ProposalRevision != r.ProposalRevision ||
			(round.State != completedState && round.State != stoppedState) ||
			dispatch[round.DispatchID] {
			return evaly.ErrInvalid
		}
		dispatch[round.DispatchID] = true
		if round.State == stoppedState &&
			(r.State != stoppedState || index != len(r.RoundHistory)-1 || round.Reason == "") {
			return evaly.ErrInvalid
		}
	}
	return nil
}

func validateEvaluationArtifacts(r Result, entry Evaluation) error {
	if entry.Experiment != nil {
		if entry.Experiment.Manifest.ID != evaluationExperimentID(r.ID, "calibration", entry.Candidate.Revision) ||
			entry.Experiment.Manifest.Dataset != r.Provenance.Calibration {
			return evaly.ErrConflict
		}
		if entry.Comparison == nil {
			_, err := evaly.RestoreExperiment(*entry.Experiment)
			return err
		}
	}
	if entry.Comparison == nil {
		return nil
	}
	if entry.Experiment == nil || entry.Comparison.Candidate != entry.Experiment.Manifest.Revision ||
		entry.Comparison.Objective != r.Objective || entry.Comparison.Baseline != r.Provenance.CalibrationBaseline {
		return evaly.ErrConflict
	}
	if entry.Comparison.MatchedMeansAvailable {
		if entry.Quality == nil || *entry.Quality != entry.Comparison.MatchedCandidateMean {
			return evaly.ErrInvalid
		}
	} else if entry.Quality != nil {
		return evaly.ErrInvalid
	}

	if e := validateComparison(*entry.Comparison, *entry.Experiment); e != nil {
		return e
	}

	return nil
}

func validateEvaluationReferences(r Result, entry Evaluation) error {
	if len(entry.References) > 0 {
		if r.FeedbackRevision == "" {
			return evaly.ErrInvalid
		}
		if e := evaly.ValidateGrade(
			evaly.Grade{
				Revision: evaly.GraderRevision{
					ID:             "projection",
					Implementation: r.FeedbackRevision,
					Rubric:         "references-v1", Model: "", Prompt: "", Configuration: "",
				},
				Status:       evaly.NotApplicable,
				EvidenceRefs: entry.References,
				Dispatched:   false,
				Metrics:      nil,
				Assertions:   nil,
				Reasons:      nil,
				Usage:        evaly.Usage{Known: false, Units: 0},
			},
		); e != nil {
			return e
		}
	}
	return nil
}

func validateResultEvaluation(
	r Result,
	entry Evaluation,
	dispatch map[string]bool,
	candidate map[string]Evaluation,
) error {
	if entry.Round < 0 || entry.Round >= len(r.RoundHistory) || entry.DispatchID == "" ||
		dispatch[entry.DispatchID] {
		return evaly.ErrInvalid
	}
	dispatch[entry.DispatchID] = true
	if entry.Quality != nil && entry.Comparison == nil {
		return evaly.ErrInvalid
	}
	switch entry.State {
	case invalidState, failedState, incompleteState, evaluatedState:
	default:
		return evaly.ErrInvalid
	}
	if entry.Candidate.Revision != "" {
		if e := validateCandidateRecord(entry.Candidate); e != nil {
			return e
		}

		if entry.State != invalidState {
			if _, ok := candidate[entry.Candidate.Revision]; ok {
				return evaly.ErrConflict
			}
			candidate[entry.Candidate.Revision] = entry
		}
	}
	if err := validateEvaluationArtifacts(r, entry); err != nil {
		return err
	}
	return validateEvaluationReferences(r, entry)
}

func validateResultRanking(r Result, candidate map[string]Evaluation) ([]Evaluation, error) {
	expected := []Evaluation{}
	for _, entry := range r.History {
		if entry.Quality != nil {
			if invalidQuality(*entry.Quality) {
				return nil, evaly.ErrInvalid
			}
			expected = append(expected, entry)
		}
	}
	sort.Slice(expected, func(i, j int) bool {
		a, b := *expected[i].Quality, *expected[j].Quality
		if a == b {
			return expected[i].Candidate.Revision < expected[j].Candidate.Revision
		}
		if r.Objective.Direction == "lower" {
			return a < b
		}
		return a > b
	})
	if len(expected) != len(r.Ranking) {
		return nil, evaly.ErrInvalid
	}
	for i, entry := range expected {
		if r.Ranking[i] != entry.Candidate.Revision {
			return nil, evaly.ErrInvalid
		}
	}
	seen := map[string]bool{}
	for _, revision := range r.Ranking {
		entry, ok := candidate[revision]
		if !ok || entry.Quality == nil || seen[revision] {
			return nil, evaly.ErrInvalid
		}
		seen[revision] = true
	}
	wantBest := ""
	if len(r.Ranking) > 0 {
		wantBest = r.Ranking[0]
	}
	if r.BestMeasured != wantBest {
		return nil, evaly.ErrInvalid
	}
	return expected, nil
}

func validateResultSelection(r Result, candidate map[string]Evaluation, expected []Evaluation) error {
	if len(r.States) == selectedPathLength {
		want := ""
		for _, entry := range expected {
			if entry.State == evaluatedState && entry.Feasible && entry.Comparison != nil &&
				entry.Comparison.Verdict == evaly.GatePass {
				want = entry.Candidate.Revision
				break
			}
		}
		if want != r.Winner {
			return evaly.ErrInvalid
		}
	}
	if r.Winner != "" {
		entry, ok := candidate[r.Winner]
		if !ok || !entry.Feasible || entry.State != evaluatedState || entry.Comparison == nil ||
			entry.Comparison.Verdict != evaly.GatePass {
			return evaly.ErrInvalid
		}
	}
	return nil
}

func validateResultHoldout(r Result) error {
	if r.Holdout != nil {
		if r.Winner == "" {
			return evaly.ErrInvalid
		}
		if r.Holdout.Manifest.ID != evaluationExperimentID(r.ID, "holdout", r.Winner) ||
			r.Holdout.Manifest.Dataset != r.Provenance.Holdout {
			return evaly.ErrConflict
		}
		if r.HoldoutComparison == nil {
			_, err := evaly.RestoreExperiment(*r.Holdout)
			return err
		}
	}
	if r.HoldoutComparison != nil {
		if r.Holdout == nil {
			return evaly.ErrInvalid
		}
		if r.HoldoutComparison.Candidate != r.Holdout.Manifest.Revision ||
			r.HoldoutComparison.Objective != r.Objective || r.HoldoutComparison.Baseline != r.Provenance.HoldoutBaseline {
			return evaly.ErrConflict
		}
		if e := validateComparison(*r.HoldoutComparison, *r.Holdout); e != nil {
			return e
		}
	}
	return nil
}

func invalidQuality(value float64) bool { return math.IsNaN(value) || math.IsInf(value, 0) }

func distinctRevisions(p Provenance) bool {
	seen := map[string]bool{}
	for _, rev := range []string{p.Training, p.Calibration, p.Holdout, p.CalibrationBaseline, p.HoldoutBaseline} {
		data, err := hex.DecodeString(rev)
		if err != nil || len(data) != sha256.Size || hex.EncodeToString(data) != rev || seen[rev] {
			return false
		}
		seen[rev] = true
	}
	return true
}

func validateSearchSnapshots(r Result, baseline *evaly.Comparison) error {
	held := map[string]bool{}
	if r.Holdout != nil {
		if r.Holdout.Manifest.Revision == r.Provenance.CalibrationBaseline ||
			r.Holdout.Manifest.Revision == r.Provenance.HoldoutBaseline && r.Holdout.Manifest.State != sealedState {
			return evaly.ErrConflict
		}
		for _, cs := range r.Holdout.Manifest.Cases {
			held[cs.ID] = true
		}
	}
	if c := r.HoldoutComparison; c != nil {
		for _, t := range c.Trials {
			held[t.CaseID] = true
		}
	}
	if baseline != nil {
		for _, t := range baseline.Trials {
			if held[t.CaseID] {
				return evaly.ErrConflict
			}
		}
	}
	if !consistentCalibrationPlans(r.History) || !consistentSearchEvidence(r) {
		return evaly.ErrConflict
	}
	return validateCalibrationSnapshots(r, baseline, held)
}

func validateCalibrationSnapshots(r Result, baseline *evaly.Comparison, held map[string]bool) error {
	for _, entry := range r.History {
		if entry.Experiment == nil {
			continue
		}
		m := entry.Experiment.Manifest
		if m.Revision == r.Provenance.HoldoutBaseline ||
			m.Revision == r.Provenance.CalibrationBaseline &&
				(m.State != sealedState || m.Lifecycle.Isolation != evaly.Isolated) {
			return evaly.ErrConflict
		}
		for _, cs := range m.Cases {
			if held[cs.ID] {
				return evaly.ErrConflict
			}
		}
		if baseline != nil && m.Revision == baseline.Baseline {
			exp, err := evaly.RestoreExperiment(*entry.Experiment)
			if err != nil || !matchesLocalBaseline(r, exp) {
				return evaly.ErrConflict
			}
		}
	}
	return nil
}

func distinctExperimentRevisions(r Result) bool {
	p := r.Provenance
	seen := map[string]bool{p.Training: true, p.Calibration: true, p.Holdout: true}
	if r.Holdout != nil {
		seen[r.Holdout.Manifest.Revision] = true
	}
	for _, entry := range r.History {
		if entry.Experiment == nil {
			continue
		}
		rev := entry.Experiment.Manifest.Revision
		if seen[rev] {
			return false
		}
		seen[rev] = true
	}
	return r.Holdout == nil ||
		(r.Holdout.Manifest.Revision != p.Training && r.Holdout.Manifest.Revision != p.Calibration && r.Holdout.Manifest.Revision != p.Holdout)
}

func sameCalibrationCases(r Result) bool {
	var first *evaly.ExperimentManifest
	for _, entry := range r.History {
		if entry.Experiment == nil {
			continue
		}
		m := &entry.Experiment.Manifest
		if first != nil && (m.Selection != first.Selection || !slices.Equal(m.Cases, first.Cases)) {
			return false
		}
		first = m
	}
	return true
}

func matchesLocalBaseline(r Result, baseline evaly.Experiment) bool {
	for _, entry := range r.History {
		if entry.Comparison == nil {
			continue
		}
		candidate, err := evaly.RestoreExperiment(*entry.Experiment)
		if err != nil || entry.Comparison.ValidateExperiments(baseline, candidate) != nil {
			return false
		}
	}
	return true
}

// Compatibility is an equivalence relation on sealed, isolated manifests.
// One compatible candidate fixes the plan even without the original baseline.
func consistentCalibrationPlans(history []Evaluation) bool {
	const incompatible = "incompatible_manifests"
	var witness *evaly.ExperimentManifest
	for _, e := range history {
		if e.Comparison != nil && !slices.Contains(e.Comparison.Reasons, incompatible) {
			witness = &e.Experiment.Manifest
			break
		}
	}
	if witness == nil {
		return true
	}
	for _, e := range history {
		if e.Comparison != nil &&
			e.Comparison.ValidateBaselinePlan(*witness, e.Experiment.Manifest) != nil {
			return false
		}
	}
	return true
}

// Evidence revisions identify the same sealed capture across both phases.
// Only completed targets on sealed baselines establish an evidence outcome.
func consistentSearchEvidence(r Result) bool {
	states := map[string]bool{}
	for _, entry := range r.History {
		if !observeEvidence(states, entry.Experiment, entry.Comparison) {
			return false
		}
	}
	return observeEvidence(states, r.Holdout, r.HoldoutComparison)
}

func observeEvidence(states map[string]bool, exp *evaly.ExperimentRecord, c *evaly.Comparison) bool {
	if exp == nil {
		return c == nil
	}
	for _, t := range exp.Trials {
		if !rememberEvidence(states, t.Evidence.Revision, t.Evidence.State != sealedState) {
			return false
		}
	}
	if c == nil {
		return true
	}
	rows := c.Trials[:c.BaselineExecution.Attempts]
	const loss = "critical_evidence_loss"
	critical := exp.Manifest.CriticalEvidence && !slices.Contains(c.Reasons, "incompatible_manifests")
	for _, t := range rows {
		critical = critical || t.Reason == loss
	}
	if critical {
		for _, t := range rows {
			if t.Status == evaly.Completed && !rememberEvidence(states, t.EvidenceRevision, t.Reason == loss) {
				return false
			}
		}
	}
	return true
}

func rememberEvidence(states map[string]bool, rev string, missing bool) bool {
	old, ok := states[rev]
	states[rev] = missing
	return !ok || old == missing
}
