package recipes

import (
	"math"
	"math/big"
	"slices"

	"github.com/skosovsky/prompty"

	"github.com/skosovsky/evaly"
)

// Conversion is immutable host policy. Rates convert source units to whole budget
// units, rounded upward. Bound is both an admission and a receipt bound.
type Conversion struct {
	Identity   string
	SourceUnit string
	Unit       string
	Mode       string // total or components
	TotalRate  float64
	InputRate  float64
	OutputRate float64
	Bound      float64
}

func (c Conversion) Validate() error {
	if c.SourceUnit != "token" {
		return evaly.ErrUnsupported
	}
	if c.Identity == "" || c.Unit == "" || !finite(c.Bound) {
		return evaly.ErrInvalid
	}
	switch c.Mode {
	case "total":
		if !positive(c.TotalRate) || c.InputRate != 0 || c.OutputRate != 0 {
			return evaly.ErrInvalid
		}
	case "components":
		if !positive(c.InputRate) || !positive(c.OutputRate) || c.TotalRate != 0 {
			return evaly.ErrInvalid
		}
	default:
		return evaly.ErrUnsupported
	}
	return nil
}

// Convert reads explicit presence only. Source updates must already be accumulated.
func (c Conversion) Convert(unit string, u prompty.Usage) (evaly.Usage, error) {
	if err := c.Validate(); err != nil {
		return evaly.Usage{}, err
	}
	if unit != c.SourceUnit || u.Validate() != nil || u.Mode == prompty.UsageDelta {
		return evaly.Usage{}, evaly.ErrInvalid
	}
	var amount big.Rat
	switch c.Mode {
	case "total":
		if !slices.Contains(u.Known, prompty.UsageTotal) {
			return evaly.Usage{}, nil
		}
		amount.Mul(counter(u.TotalTokens), new(big.Rat).SetFloat64(c.TotalRate))
	case "components":
		if !slices.Contains(u.Known, prompty.UsagePrompt) || !slices.Contains(u.Known, prompty.UsageCompletion) {
			return evaly.Usage{}, nil
		}
		amount.Mul(counter(u.PromptTokens), new(big.Rat).SetFloat64(c.InputRate))
		output := new(big.Rat).Mul(counter(u.CompletionTokens), new(big.Rat).SetFloat64(c.OutputRate))
		amount.Add(&amount, output)
	default:
		return evaly.Usage{}, evaly.ErrUnsupported
	}
	// Ceil the exact binary-rational policy result, then round the float receipt up.
	integer, remainder := new(big.Int), new(big.Int)
	integer.QuoRem(amount.Num(), amount.Denom(), remainder)
	if remainder.Sign() != 0 {
		integer.Add(integer, big.NewInt(1))
	}
	rounded := new(big.Rat).SetInt(integer)
	units, _ := rounded.Float64()
	if finite(units) && new(big.Rat).SetFloat64(units).Cmp(rounded) < 0 {
		units = math.Nextafter(units, math.Inf(1))
	}
	if !finite(units) || units > c.Bound {
		return evaly.Usage{}, evaly.ErrBudget
	}
	return evaly.Usage{Known: true, Units: units}, nil
}

// ReservationUnits uses precisely the receipt conversion; an unknown bound is invalid.
func (c Conversion) ReservationUnits(unit string, upper prompty.Usage) (float64, error) {
	receipt, err := c.Convert(unit, upper)
	if err != nil {
		return 0, err
	}
	if !receipt.Known {
		return 0, evaly.ErrInvalid
	}
	return receipt.Units, nil
}

func finite(v float64) bool   { return v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0) }
func positive(v float64) bool { return v > 0 && finite(v) }

func counter(value int) *big.Rat { return new(big.Rat).SetInt64(int64(value)) }

// Action identifies one possible dispatch within an authenticated experiment.
// Empty Job means the original run. A zero Grader names the target.
type Action struct {
	Job, Trial string
	Grader     evaly.GraderRevision
}

// Dispatch is persisted by the host before calling the provider. OpenClaim
// is the latest unresolved reservation, independent of receipt availability.
type Dispatch struct {
	Action    Action
	ID        string
	Tariff    Conversion
	OpenClaim *evaly.Reservation
}

// Regrade names one assessment from a verified host job index.
type Regrade struct {
	Job    string
	Result evaly.Assessment
}

// UsageKey never merges targets, graders, jobs, units or tariff revisions.
type UsageKey struct {
	Job, Unit, Conversion string
	Grader                bool
}

// Spend counts dispatched actions only. Units excludes all unknowns.
type Spend struct {
	Known, Unknown int
	Units          float64
}

// UsageReport separates unpriced counts from money and open liabilities.
type UsageReport struct {
	Totals  map[UsageKey]Spend
	Unbound map[UsageKey]Spend
	Open    []Dispatch
}

// Journal is a trusted snapshot for one experiment. The host pins its
// revision after execution and authenticates the job-to-assessment mapping.
type Journal struct {
	ExperimentID, Revision string
	Dispatches             []Dispatch
	Regrades               []Regrade
}

// Report joins full artifacts to dispatch identities. Missing bindings never
// inherit a neighboring price. Invalid or ambiguous joins return no report.
func (j Journal) Report(x evaly.Experiment) (UsageReport, error) {
	var empty UsageReport
	if _, err := evaly.RestoreExperiment(x.Record()); err != nil {
		return empty, err
	}
	if j.ExperimentID != x.ID() || j.Revision != x.Revision() {
		return empty, evaly.ErrConflict
	}
	actions, err := j.actions(x)
	if err != nil {
		return empty, err
	}
	out := UsageReport{Totals: make(map[UsageKey]Spend), Unbound: make(map[UsageKey]Spend), Open: nil}
	sums := make(map[UsageKey]*big.Rat)
	ids := make(map[string]bool)
	tariffs := make(map[string]Conversion)
	for _, d := range j.Dispatches {
		usage, ok := actions[d.Action]
		if !ok || ids[d.ID] || d.ID == "" {
			return empty, evaly.ErrConflict
		}
		delete(actions, d.Action)
		ids[d.ID] = true
		c := d.Tariff
		if err = c.Validate(); err != nil {
			return empty, err
		}
		if old, exists := tariffs[c.Identity]; exists && old != c {
			return empty, evaly.ErrConflict
		}
		tariffs[c.Identity] = c
		if err = out.add(d, usage, sums); err != nil {
			return empty, err
		}
	}
	out.countUnbound(actions)
	return out.finish(sums)
}

// Convert once per group. A non-representable intermediate subtotal can
// become exact again when the last receipt is included.
func (out *UsageReport) finish(sums map[UsageKey]*big.Rat) (UsageReport, error) {
	for k, total := range sums {
		s := out.Totals[k]
		units, exact := total.Float64()
		if !exact || !finite(units) {
			var empty UsageReport
			return empty, evaly.ErrBudget
		}
		s.Units = units
		out.Totals[k] = s
	}
	return *out, nil
}
func (out *UsageReport) countUnbound(actions map[Action]*evaly.Usage) {
	for a, u := range actions {
		if u == nil {
			continue
		}
		k := UsageKey{Job: a.Job, Grader: a.Grader.ID != "", Unit: "", Conversion: ""}
		s := out.Unbound[k]
		if u.Known {
			s.Known++
		} else {
			s.Unknown++
		}
		out.Unbound[k] = s
	}
}

// A nil receipt denotes an undispatched action, including a skipped grader.
func (j Journal) actions(x evaly.Experiment) (map[Action]*evaly.Usage, error) {
	var target evaly.GraderRevision
	actions := make(map[Action]*evaly.Usage)
	add := func(job, trial string, grades []evaly.Grade, skipped []evaly.SkippedGrader) {
		for _, g := range grades {
			k := Action{Job: job, Trial: trial, Grader: g.Revision}
			actions[k] = nil
			if g.Dispatched {
				actions[k] = &g.Usage
			}
		}
		for _, g := range skipped {
			actions[Action{Job: job, Trial: trial, Grader: g.Revision}] = nil
		}
	}
	for _, trial := range x.Record().Trials {
		k := Action{Trial: trial.ID, Job: "", Grader: target}
		actions[k] = nil
		if slices.Contains(trial.States, "running") {
			actions[k] = &trial.TargetUsage
		}
		add("", trial.ID, trial.Grades, trial.SkippedGraders)
	}
	seen := make(map[[2]string]bool)
	for _, r := range j.Regrades {
		a := r.Result
		if err := evaly.ValidateAssessment(a); err != nil {
			return nil, err
		}
		key := [2]string{r.Job, a.Parent}
		_, ok := actions[Action{Trial: a.Parent, Job: "", Grader: target}]
		if !ok || r.Job == "" || seen[key] || a.Mode != "rescore" || a.Source != j.Revision {
			return nil, evaly.ErrConflict
		}
		seen[key] = true
		add(r.Job, a.Parent, a.Grades, a.Skipped)
	}
	return actions, nil
}

func (out *UsageReport) add(d Dispatch, usage *evaly.Usage, sums map[UsageKey]*big.Rat) error {
	c := d.Tariff
	if d.OpenClaim != nil {
		claim := *d.OpenClaim
		if claim.ID != d.ID || !finite(claim.Units) || claim.Units > c.Bound {
			return evaly.ErrInvalid
		}
		d.OpenClaim = &claim
		out.Open = append(out.Open, d)
	}
	if usage == nil {
		return nil
	}
	if usage.Known && (usage.Units > c.Bound || math.Trunc(usage.Units) != usage.Units) {
		return evaly.ErrBudget
	}
	k := UsageKey{Job: d.Action.Job, Unit: c.Unit, Conversion: c.Identity, Grader: d.Action.Grader.ID != ""}
	s := out.Totals[k]
	if usage.Known {
		if sums[k] == nil {
			sums[k] = new(big.Rat)
		}
		sums[k].Add(sums[k], new(big.Rat).SetFloat64(usage.Units))
		s.Known++
	} else {
		s.Unknown++
	}
	out.Totals[k] = s
	return nil
}
