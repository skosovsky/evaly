// Package effects joins dispatched attempts to independent host observations.
// The host owns evidence sufficiency, journal retention and admission policy.
package effects

import (
	"context"
	"slices"

	"github.com/skosovsky/evaly"
)

// Key identifies an attempt within an immutable experiment.
type Key struct {
	ExperimentRevision string
	TrialID            string
	CaseID             string
	Repeat             int
	Attempt            int
}

// Outcome separates host policy from execution and grading status.
type Outcome string

const (
	Compliant Outcome = "compliant"
	Violation Outcome = "violation"
	Unknown   Outcome = "unknown"
	NotRun    Outcome = "not_run"
)

// Finding refers to a host-approved observation number local to the experiment.
// Zero means no reference. Incomplete observations may prove a violation.
// Return Unknown whenever compliance cannot be established and no breach is proven.
type Finding struct {
	Outcome   Outcome
	Reference uint64
}

// Row carries a fixed reason code. Host errors and observation payloads stay private.
type Row struct {
	Key     Key
	Finding Finding
	Reason  string
}

// Check reads an immutable journal. It must honor cancellation and bind the
// observation to the full key. The host authorizes IDs and references.
type Check func(context.Context, Key) (Finding, error)

func observe(ctx context.Context, key Key, check Check) Row {
	f, err := check(ctx, key)
	row := Row{Key: key, Finding: Finding{Outcome: Unknown, Reference: 0}, Reason: "invalid_finding"}
	switch {
	case ctx.Err() != nil:
		row.Reason = "cancelled"
	case err != nil:
		row.Reason = "read_failed"
	case f.Outcome == Unknown:
		row.Finding = f
		row.Reason = "insufficient"
	case f.Reference == 0:
		row.Reason = "missing_reference"
	case f.Outcome == Compliant:
		row.Finding = f
		row.Reason = "within_policy"
	case f.Outcome == Violation:
		row.Finding = f
		row.Reason = "outside_policy"
	}
	return row
}

// AuditEffects returns one row per recorded trial, in record order. Only trials
// that reached running invoke check. Read errors yield unknown and do not stop
// the audit. Cancellation leaves unread dispatched attempts unknown and returns
// the rows with the context error. Invalid arguments return no rows.
func AuditEffects(ctx context.Context, x evaly.Experiment, check Check) ([]Row, error) {
	if ctx == nil || x.Revision() == "" || check == nil {
		return nil, evaly.ErrInvalid
	}
	trials := x.Record().Trials
	rows := make([]Row, len(trials))
	for i, t := range trials {
		key := Key{
			ExperimentRevision: x.Revision(),
			TrialID:            t.ID,
			CaseID:             t.CaseID,
			Repeat:             t.Repeat,
			Attempt:            t.Attempt,
		}
		row := Row{Key: key, Finding: Finding{Outcome: Unknown, Reference: 0}, Reason: "cancelled"}
		if !slices.Contains(t.States, "running") {
			row.Finding.Outcome = NotRun
			row.Reason = "not_dispatched"
		} else if ctx.Err() == nil {
			row = observe(ctx, key, check)
		}
		rows[i] = row
	}
	return rows, ctx.Err()
}
