// This one-shot example is compiled only by go test. The old reader exports
// trusted metadata. No comparison v3 or search v6 payload is decoded here.
package rebuild_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/skosovsky/evaly"
)

type reference struct {
	ID       string `json:"ID"`
	Revision string `json:"Revision"`
	Checksum string `json:"Checksum"`
	SHA256   string `json:"SHA256"`
}
type decision struct {
	Verdict    evaly.GateVerdict            `json:"Verdict"`
	Reasons    []string                     `json:"Reasons"`
	Diagnostic *evaly.MeasurementDiagnostic `json:"Diagnostic,omitempty"`
	Baseline   evaly.Aggregate              `json:"Baseline"`
	Candidate  evaly.Aggregate              `json:"Candidate"`
	Matched    int                          `json:"Matched"`
	Eligible   int                          `json:"Eligible"`
	Coverage   float64                      `json:"Coverage"`
}
type input struct {
	Old       reference              `json:"Old"`
	Baseline  reference              `json:"Baseline"`
	Candidate reference              `json:"Candidate"`
	Policy    evaly.ComparisonPolicy `json:"Policy"`
	Before    decision               `json:"Before"`
}
type inventory struct {
	Search reference `json:"Search"`
	Jobs   []input   `json:"Jobs"`
}
type change struct {
	input

	New               reference `json:"New"`
	After             decision  `json:"After"`
	CoverageAvailable bool      `json:"CoverageAvailable"`
	CoverageChange    float64   `json:"CoverageChange"`
}
type ledger struct {
	Inventory      string    `json:"Inventory"`
	ArchivedSearch reference `json:"ArchivedSearch"`
	Rows           []change  `json:"Rows"`
}
type item struct {
	envelope            evaly.Envelope
	baseline, candidate evaly.Experiment
}
type batch struct {
	ledger

	items []item
	data  []byte
}
type migration struct {
	root, approved string
	resolve        func(evaly.ComparisonPolicy) (evaly.Objective, error)
	fault          func(string) error
	afterRow       func(int)
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func regular(name string) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, evaly.ErrCorrupt
	}
	return os.ReadFile(name)
}

func directory(path string) (*evaly.FileStore, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, evaly.ErrConflict
	}
	return evaly.OpenFileStore(path)
}

func verifyFile(ctx context.Context, s *evaly.FileStore, dir, kind string, ref reference) (evaly.Envelope, error) {
	env, err := s.Get(ctx, ref.ID)
	if err != nil {
		return env, err
	}
	if evaly.ValidateEnvelope(env) != nil || env.Kind != kind || env.ID != ref.ID || env.Checksum != ref.Checksum ||
		ref.Revision == "" {
		return env, evaly.ErrConflict
	}
	raw, err := regular(filepath.Join(dir, ref.ID+".json"))
	if err != nil || digest(raw) != ref.SHA256 {
		return env, evaly.ErrCorrupt
	}
	return env, nil
}

func load(ctx context.Context, s *evaly.FileStore, dir string, ref reference) (evaly.Experiment, error) {
	if _, err := verifyFile(ctx, s, dir, "experiment", ref); err != nil {
		return evaly.Experiment{}, err
	}
	x, err := evaly.LoadExperiment(ctx, s, ref.ID)
	if err != nil {
		return x, err
	}
	if x.ID() != ref.ID || x.Revision() != ref.Revision {
		return x, evaly.ErrConflict
	}
	return x, nil
}

func (m migration) plan(ctx context.Context) (*batch, error) {
	raw, err := regular(filepath.Join(m.root, "inventory.json"))
	if err != nil || digest(raw) != m.approved {
		return nil, evaly.ErrCorrupt
	}
	var inputs inventory
	if !decodeInventory(raw, &inputs) || len(inputs.Jobs) == 0 || m.resolve == nil {
		return nil, evaly.ErrInvalid
	}
	dir := filepath.Join(m.root, "input")
	source, err := directory(dir)
	if err != nil {
		return nil, err
	}
	if _, err = verifyFile(ctx, source, dir, "search", inputs.Search); err != nil {
		return nil, err
	}
	b := &batch{}
	b.Inventory, b.ArchivedSearch = m.approved, inputs.Search
	used := map[string]bool{inputs.Search.ID: true}
	for _, job := range inputs.Jobs {
		used[job.Baseline.ID], used[job.Candidate.ID] = true, true
	}
	for _, job := range inputs.Jobs {
		if used[job.Old.ID] {
			return nil, evaly.ErrConflict
		}
		used[job.Old.ID] = true
		if _, err = verifyFile(ctx, source, dir, "comparison", job.Old); err != nil {
			return nil, err
		}
		row, out, compareErr := m.compare(ctx, source, dir, job)
		if compareErr != nil {
			return nil, compareErr
		}
		if used[row.New.ID] {
			return nil, evaly.ErrConflict
		}
		used[row.New.ID] = true
		b.Rows = append(b.Rows, row)
		b.items = append(b.items, out)
	}
	b.data, err = json.MarshalIndent(b.ledger, "", "  ")
	return b, err
}

func (m migration) compare(ctx context.Context, s *evaly.FileStore, dir string, job input) (change, item, error) {
	var row change
	var out item
	a, err := load(ctx, s, dir, job.Baseline)
	if err != nil {
		return row, out, err
	}
	b, err := load(ctx, s, dir, job.Candidate)
	if err != nil {
		return row, out, err
	}
	obj, err := m.resolve(job.Policy)
	if err != nil || evaly.ValidatePort(obj) != nil || obj.Identity() != job.Policy.Objective {
		return row, out, evaly.ErrInvalid
	}
	if err = ctx.Err(); err != nil {
		return row, out, err
	}
	c, err := evaly.Compare(a, b, obj, job.Policy.Gate)
	if err != nil {
		return row, out, err
	}
	if c.Objective != job.Policy.Objective || obj.Identity() != c.Objective || c.Policy != job.Policy.Gate ||
		c.ValidateExperiments(a, b) != nil {
		return row, out, evaly.ErrConflict
	}
	env, err := evaly.NewEnvelope("comparison", c.Revision, c)
	if err != nil {
		return row, out, err
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return row, out, err
	}
	data, err := evaly.CanonicalJSON(raw)
	if err != nil {
		return row, out, err
	}
	row.input = job
	row.New = reference{ID: env.ID, Revision: c.Revision, Checksum: env.Checksum, SHA256: digest(data)}
	row.After = decision{
		Verdict:    c.Verdict,
		Reasons:    c.Reasons,
		Diagnostic: c.MeasurementDiagnostic,
		Baseline:   c.BaselineAggregate,
		Candidate:  c.CandidateAggregate,
		Matched:    c.MatchedCases,
		Eligible:   c.MatchedEligible,
		Coverage:   c.MatchedCoverage,
	}
	row.CoverageAvailable = c.MatchedEligible > 0 && job.Before.Eligible > 0
	if row.CoverageAvailable {
		row.CoverageChange = c.MatchedCoverage - job.Before.Coverage
	}
	return row, item{envelope: env, baseline: a, candidate: b}, nil
}

// Require the complete export shape. In particular an omitted seed must
// never silently turn into an explicitly approved zero seed.
func decodeInventory(raw []byte, inputs *inventory) bool {
	original, err := evaly.CanonicalJSON(raw)
	if err != nil || json.Unmarshal(raw, inputs) != nil {
		return false
	}
	encoded, err := json.Marshal(inputs)
	if err != nil {
		return false
	}
	normalized, err := evaly.CanonicalJSON(encoded)
	return err == nil && bytes.Equal(original, normalized)
}
