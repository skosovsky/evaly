// Package replay verifies retained projections before rescoring a pair.
// The host owns the authenticated catalog and the storage format of its indexes.
package replay

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/skosovsky/evaly"
)

// Attempt is captured from the host's run and TrialContext at execution.
type Attempt struct {
	Run, Trial      string
	Repeat, Attempt int
}

// Binding is returned at retention time. A sealed source also includes
// explicit entries with empty ViewID and View for unretained trials.
type Binding struct {
	Attempt

	Case, CaseRevision, Evidence, Projection, ViewID, View string
}

// Side follows the sealed experiment's trial order.
type Side struct {
	Run, Revision string
	Rows          []Binding
}

// Source is the host's complete inventory for a sealed pair.
type Source struct {
	Version             int
	Tenant              string
	Baseline, Candidate Side
}

func pin(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// Pin must be registered independently at seal time, never inferred on load.
func (s Source) Pin() string { return pin(s) }

func viewID(tenant string, a Attempt) string { return "view-" + pin([]any{tenant, a}) }

func valid(s string) bool { return s != "" && utf8.ValidString(s) }

// Correlation returns a scoped event identifier for a permitted trial event.
// Only accept it from the executing host, never from model output.
func Correlation(tenant, run, trial string) string { return pin([]string{tenant, run, trial}) }

func correlated(e evaly.EvidenceRecord, id string) bool {
	found := false
	for _, event := range e.Events {
		if event.Kind != "trial" {
			continue
		}
		if found || event.CorrelationID != id {
			return false
		}
		found = true
	}
	return found && e.ReplayAvailable
}

// Retain stores a permitted view carrying exactly one trial correlation.
// The caller authenticates the tenant and resolves the actual attempt.
func Retain[I, O, R any](
	ctx context.Context,
	store evaly.ArtifactStore,
	tenant string,
	a Attempt,
	v evaly.SavedView[I, O, R],
) (Binding, error) {
	r := v.Record()
	if !valid(tenant) || !valid(a.Run) || !valid(a.Trial) || a.Repeat < 0 || a.Attempt < 0 ||
		!correlated(r.Evidence, Correlation(tenant, a.Run, a.Trial)) {
		return Binding{}, evaly.ErrInvalid
	}
	id := viewID(tenant, a)
	if err := evaly.SaveSavedView(ctx, store, id, v); err != nil {
		return Binding{}, err
	}
	return Binding{a, r.Case.ID, r.Case.Revision, r.Evidence.Revision, r.Projection, id, r.Revision}, nil
}

func coordinate(run string, t evaly.TrialRecord) Attempt {
	return Attempt{run, t.ID, t.Repeat, t.Attempt}
}

func inventory(tenant string, r evaly.ExperimentRecord, bindings []Binding) (Side, error) {
	m := r.Manifest
	byID := make(map[string]evaly.TrialRecord, len(r.Trials))
	for _, t := range r.Trials {
		if _, ok := byID[t.ID]; ok {
			return Side{}, evaly.ErrConflict
		}
		byID[t.ID] = t
	}
	retained := make(map[string]Binding, len(bindings))
	for _, b := range bindings {
		t, exists := byID[b.Trial]
		_, duplicate := retained[b.Trial]
		if !exists || duplicate || b.Attempt != coordinate(m.ID, t) || b.Case != t.CaseID ||
			b.CaseRevision != t.CaseRevision ||
			b.Evidence != t.Evidence.Revision ||
			b.Projection != m.Projection ||
			b.ViewID != viewID(tenant, b.Attempt) ||
			!valid(b.View) ||
			!correlated(t.Evidence, Correlation(tenant, m.ID, t.ID)) {
			return Side{}, evaly.ErrConflict
		}
		retained[b.Trial] = b
	}
	side := Side{m.ID, m.Revision, make([]Binding, 0, len(r.Trials))}
	for _, t := range r.Trials {
		b, ok := retained[t.ID]
		if !ok {
			b = Binding{coordinate(m.ID, t), t.CaseID, t.CaseRevision, t.Evidence.Revision, m.Projection, "", ""}
		}
		side.Rows = append(side.Rows, b)
	}
	return side, nil
}

// Seal links the original retention receipts to both immutable experiments.
func Seal(tenant string, baseline, candidate evaly.Experiment, left, right []Binding) (Source, error) {
	a, b := baseline.Record(), candidate.Record()
	if !valid(tenant) || evaly.ValidateReplayPair(baseline, candidate) != nil {
		return Source{}, evaly.ErrConflict
	}
	x, err := inventory(tenant, a, left)
	if err != nil {
		return Source{}, err
	}
	y, err := inventory(tenant, b, right)
	if err != nil {
		return Source{}, err
	}
	return Source{1, tenant, x, y}, nil
}

func verifySide(tenant string, s Side, r evaly.ExperimentRecord) error {
	var retained []Binding
	for _, b := range s.Rows {
		if b.ViewID != "" {
			retained = append(retained, b)
		}
	}
	want, err := inventory(tenant, r, retained)
	if err != nil || s.Run != want.Run || s.Revision != want.Revision || !slices.Equal(s.Rows, want.Rows) {
		return evaly.ErrConflict
	}
	return nil
}
