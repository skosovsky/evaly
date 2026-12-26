package reassessment_test

import (
	"cmp"
	"errors"
	"slices"
	"testing"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/replay"
)

type vote struct {
	revision string
	pass     bool
}
type reviews struct {
	shared, conflicts, missingFirst, missingSecond []string
	approved                                       []evaly.CalibrationLabel
}

func byReviewer(votes []vote) (map[string]bool, error) {
	labels := make(map[string]bool, len(votes))
	for _, v := range votes {
		if v.revision == "" {
			return nil, evaly.ErrInvalid
		}
		if _, ok := labels[v.revision]; ok {
			return nil, evaly.ErrConflict
		}
		labels[v.revision] = v.pass
	}
	return labels, nil
}

// Reviewers use the same case revisions, independently of model predictions.
func reconcile(first, second []vote) (reviews, error) {
	var out reviews
	a, err := byReviewer(first)
	if err != nil {
		return out, err
	}
	b, err := byReviewer(second)
	if err != nil {
		return out, err
	}
	for _, v := range first {
		other, ok := b[v.revision]
		if !ok {
			out.missingSecond = append(out.missingSecond, v.revision)
			continue
		}
		out.shared = append(out.shared, v.revision)
		if other != v.pass {
			out.conflicts = append(out.conflicts, v.revision)
			continue
		}
		out.approved = append(out.approved, evaly.CalibrationLabel{CaseRevision: v.revision, Pass: v.pass})
	}
	for _, v := range second {
		if _, ok := a[v.revision]; !ok {
			out.missingFirst = append(out.missingFirst, v.revision)
		}
	}
	return out, nil
}

func TestTwoExperts(t *testing.T) {
	// Arrange.
	a := []vote{{"A", true}, {"B", true}, {"C", false}}
	b := []vote{{"A", true}, {"B", false}, {"D", true}}
	// Act.
	r, err := reconcile(a, b)
	_, dupA := reconcile(append(a, a[0]), b)
	_, dupB := reconcile(a, append(b, b[0]))
	// Assert.
	must(t, err)
	if !errors.Is(dupA, evaly.ErrConflict) || !errors.Is(dupB, evaly.ErrConflict) {
		t.Fatal(dupA, dupB)
	}
	if !slices.Equal(r.shared, []string{"A", "B"}) || !slices.Equal(r.conflicts, []string{"B"}) ||
		!slices.Equal(r.missingFirst, []string{"D"}) || !slices.Equal(r.missingSecond, []string{"C"}) ||
		len(r.approved) != 1 || r.approved[0].CaseRevision != "A" || !r.approved[0].Pass {
		t.Fatal(r)
	}
	t.Logf(
		"intersection=%d conflicts=%v missing=%v/%v approved=A",
		len(r.shared),
		r.conflicts,
		r.missingFirst,
		r.missingSecond,
	)
}

func candidateGrades(t *testing.T) (evaly.GraderRevision, []evaly.CalibrationRecord) {
	t.Helper()
	e := runPair(t, false)
	calls := 0
	g := tone("replacement", .1, &calls)
	c := e.rescore(t, "calibration", g)
	r, err := e.load.Restore(t.Context(), c.Source, c.SourcePin, c.Result, c.ResultPin, e.store)
	must(t, err)
	rows := slices.Clone(r.Index.Rows)
	slices.SortFunc(rows, func(a, b replay.Row) int { return cmp.Compare(a.Binding.Case, b.Binding.Case) })
	var out []evaly.CalibrationRecord
	var units float64
	for _, row := range rows {
		a := r.Assessments[row.ID]
		if row.Skip != "" || len(a.Grades) != 1 || a.Grades[0].Revision != g.Identity || !a.Grades[0].Usage.Known {
			t.Fatal(row)
		}
		units += a.Grades[0].Usage.Units
		if row.Binding.Run == r.Candidate.ID() {
			out = append(out, evaly.CalibrationRecord{CaseRevision: row.Binding.CaseRevision, Grade: a.Grades[0]})
		}
	}
	if len(out) != 6 || calls != 12 || units != 12 || e.calls != 0 || e.requests != 0 {
		t.Fatal(len(out), calls, units, e.calls, e.requests)
	}
	t.Logf("independent=%d units=%.0f new targets=%d pairwise decisions here=0", calls, units, e.calls)
	return g.Identity, out
}

type sample struct{ repeated, approved, usable int }

func partition(records []evaly.CalibrationRecord, shared []string, labels []evaly.CalibrationLabel) sample {
	var s sample
	for _, r := range records {
		if slices.Contains(shared, r.CaseRevision) {
			s.repeated++
		}
		if slices.ContainsFunc(
			labels,
			func(v evaly.CalibrationLabel) bool { return v.CaseRevision == r.CaseRevision },
		) {
			s.approved++
			if _, ok := evaly.AssertionOutcome([]evaly.Grade{r.Grade}, "all"); ok {
				s.usable++
			}
		}
	}
	return s
}

func TestReplacementAgreement(t *testing.T) {
	// Arrange. Fix the period partition and expert decisions before inspecting scores.
	rev, rows := candidateGrades(t)
	a, b, c, d := rows[0].CaseRevision, rows[1].CaseRevision, rows[2].CaseRevision, rows[3].CaseRevision
	r, err := reconcile([]vote{{a, true}, {b, true}, {c, false}}, []vote{{a, true}, {b, false}, {d, true}})
	must(t, err)
	// Explicit host adjudication for B and independent confirmation for C and D.
	labels := append(
		slices.Clone(r.approved),
		evaly.CalibrationLabel{CaseRevision: b, Pass: false},
		evaly.CalibrationLabel{CaseRevision: c, Pass: false},
		evaly.CalibrationLabel{CaseRevision: d, Pass: true},
	)
	// Act.
	pending, firstErr := evaly.EvaluateBinaryAgreement(rev, r.approved, rows)
	report, err := evaly.EvaluateBinaryAgreement(rev, labels, rows)
	dev := partition(rows[:3], r.shared, labels)
	held := partition(rows[3:], r.shared, labels)
	original := rev
	original.Model = "original"
	_, wrong := evaly.EvaluateBinaryAgreement(original, labels, rows)
	// Assert. EvaluateBinaryAgreement also rejects any repeated case revision across the split.
	must(t, firstErr)
	must(t, err)
	must(t, evaly.ValidateCalibrationReport(report))
	if pending.Counts.Labeled != 1 || !errors.Is(wrong, evaly.ErrConflict) || report.Grader.Model != "replacement" ||
		report.Grader.Rubric != "tone-v1" ||
		report.Grader.ID != "review" {
		t.Fatal(pending, wrong, report.Grader)
	}
	if dev != (sample{2, 3, 0}) || held != (sample{0, 1, 0}) ||
		report.Counts != (evaly.CalibrationCounts{Eligible: 6, Labeled: 4, MissingLabels: 2, Abstentions: 6, Unreviewed: 6}) ||
		report.Rates.Accuracy.Value != nil ||
		report.Rates.Accuracy.Denominator != 0 {
		t.Fatal(dev, held, report)
	}
	t.Logf(
		"development=%+v held-out=%+v overlap=0 abstained=%d accuracy unavailable",
		dev,
		held,
		report.Counts.Abstentions,
	)
}

func TestBinaryControl(t *testing.T) {
	// Arrange. A separate, scripted assertion judge exercises the confusion table.
	rev := evaly.GraderRevision{ID: "review", Implementation: "binary-fixture", Rubric: "binary-v1", Model: "control"}
	labels := []evaly.CalibrationLabel{
		{CaseRevision: "A", Pass: true},
		{CaseRevision: "B", Pass: false},
		{CaseRevision: "C", Pass: false},
		{CaseRevision: "D", Pass: true},
	}
	var rows []evaly.CalibrationRecord
	for i, id := range []string{"A", "B", "C", "D", "E", "F"} {
		g := evaly.Grade{Revision: rev, Dispatched: true, Usage: evaly.Usage{Known: true}}
		switch id {
		case "E":
			g.Status = evaly.GraderError
		case "F":
			g.Status = evaly.InsufficientEvidence
		default:
			g.Status = evaly.Scored
			g.Assertions = []evaly.Assertion{{Name: "acceptable", Pass: i%2 == 0}}
		}
		rows = append(rows, evaly.CalibrationRecord{CaseRevision: id, Grade: g})
	}
	// Act.
	report, err := evaly.EvaluateBinaryAgreement(rev, labels, rows)
	missing, missingErr := evaly.EvaluateBinaryAgreement(rev, labels, rows[:1])
	// Assert.
	must(t, err)
	must(t, missingErr)
	must(t, evaly.ValidateCalibrationReport(report))
	want := evaly.CalibrationCounts{
		Eligible:      6,
		Labeled:       4,
		Reviewed:      4,
		Unreviewed:    2,
		TP:            1,
		TN:            1,
		FP:            1,
		FN:            1,
		Errors:        1,
		Abstentions:   1,
		MissingLabels: 2,
	}
	if report.Counts != want || report.Rates.Accuracy.Value == nil || *report.Rates.Accuracy.Value != .5 ||
		missing.Counts.MissingRecords != 3 ||
		missing.Rates.Specificity.Value != nil {
		t.Fatal(report, missing)
	}
	t.Logf("control=%+v missing records=%d specificity unavailable", report.Counts, missing.Counts.MissingRecords)
}
