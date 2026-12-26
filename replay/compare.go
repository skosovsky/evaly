package replay

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/internal/replayproof"
)

// Catalog points to immutable source and result records with separately
// trusted tenant pins. The host authenticates the pins before comparison.
type Catalog struct {
	Source    Source
	SourcePin string
	Result    Result
	ResultPin string
}

// Reassessment is a separate, reproducible in-memory report. Its index
// contains every original binding and each assessment revision or omission.
type Reassessment struct {
	Revision, Baseline, Candidate, SourcePin, ResultPin, PairID string
	Index                                                       Result
	Policy                                                      evaly.ComparisonPolicy
	Metrics                                                     evaly.ReassessmentMetrics
}

func verified(rows []Row, assessments map[string]evaly.Assessment) replayproof.Side[evaly.Assessment] {
	side := replayproof.Side[evaly.Assessment]{
		Assessments: make(map[string]evaly.Assessment),
		Skips:       make(map[string]string),
	}
	for _, row := range rows {
		if row.Skip != "" {
			side.Skips[row.Binding.Trial] = row.Skip
			continue
		}
		side.Assessments[row.Binding.Trial] = assessments[row.ID]
	}
	return side
}

// Compare reads both indexes and every referenced assessment before computing
// any measurement. No judge, target or application data source is required.
func (l Loader[I, O, R]) Compare(
	ctx context.Context,
	c Catalog,
	out evaly.ArtifactStore,
	p evaly.ComparisonPolicy,
) (Reassessment, error) {
	if _, err := (evaly.JSONCodec[evaly.ComparisonPolicy]{ID: "policy", Version: "2"}).Encode(p); err != nil {
		return Reassessment{}, err
	}
	report, err := l.Restore(ctx, c.Source, c.SourcePin, c.Result, c.ResultPin, out)
	if errors.Is(err, fs.ErrNotExist) {
		return Reassessment{}, fmt.Errorf("%w: required artifact: %w", evaly.ErrCorrupt, err)
	}
	if err != nil {
		return Reassessment{}, err
	}
	if err = ctx.Err(); err != nil {
		return Reassessment{}, err
	}
	baseline := report.Baseline.Record()
	n := len(baseline.Trials)
	left := verified(report.Index.Rows[:n], report.Assessments)
	right := verified(report.Index.Rows[n:], report.Assessments)
	proof := replayproof.Verified(left, right, report.Index.Planned)
	metrics, err := evaly.MeasureReassessment(report.Baseline, report.Candidate, p, proof)
	if err != nil {
		return Reassessment{}, err
	}
	result := Reassessment{
		Revision:  "",
		Baseline:  report.Baseline.Revision(),
		Candidate: report.Candidate.Revision(),
		SourcePin: c.SourcePin,
		ResultPin: c.ResultPin,
		PairID:    baseline.Manifest.PairID,
		Index:     report.Index,
		Policy:    p,
		Metrics:   metrics,
	}
	result.Revision = pin(result)
	if result.Revision == "" {
		return Reassessment{}, evaly.ErrInvalid
	}
	if err = ctx.Err(); err != nil {
		return Reassessment{}, err
	}
	return result, nil
}
