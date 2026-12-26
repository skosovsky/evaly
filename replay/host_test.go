package replay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/internal/fixtures"
	"github.com/skosovsky/evaly/replay"
)

type (
	input  = fixtures.WorkflowInput
	output = fixtures.WorkflowOutput
	env    = *fixtures.WorkflowEnvironment
	config = evaly.RunConfig[input, output, int, env]
	view   = evaly.View[input, output, int]
	grader = evaly.Grader[input, output, int]
	judge  = evaly.GraderFunc[input, output, int]
	loader = replay.Loader[input, output, int]
)

// The host keeps trusted pins outside the artifact directory. The new file
// becomes eligible for catalog publication only after close and readback.
func persist[T interface{ Pin() string }](t testing.TB, dir, name string, value T) (T, string) {
	t.Helper()
	path := filepath.Join(dir, name)
	pin := value.Pin()
	data, err := json.Marshal(value)
	must(t, err)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(t, err)
	_, err = f.Write(data)
	must(t, err)
	must(t, f.Sync())
	must(t, f.Close())
	raw, err := os.ReadFile(path)
	must(t, err)
	var restored T
	must(t, json.Unmarshal(raw, &restored))
	canonical, err := json.Marshal(restored)
	must(t, err)
	if !bytes.Equal(canonical, raw) || restored.Pin() != pin {
		t.Fatal("catalog drift")
	}
	return restored, pin
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type counter struct {
	evaly.ArtifactStore

	runs, views int
	hook        func(string, evaly.Envelope) (evaly.Envelope, error)
}

func (c *counter) Get(ctx context.Context, id string) (evaly.Envelope, error) {
	e, err := c.ArtifactStore.Get(ctx, id)
	if err != nil {
		return e, err
	}
	switch e.Kind {
	case "experiment":
		c.runs++
	case "view":
		c.views++
	}
	if c.hook != nil {
		return c.hook(id, e)
	}
	return e, nil
}

type host struct {
	dir, tenant, pin string
	store            *counter
	source           replay.Source
	load             loader
	target           atomic.Int64
}

func (h *host) config(t testing.TB, id string, n int, rows *[]replay.Binding) config {
	t.Helper()
	c, _, err := fixtures.WorkflowConfig(id, "refund")
	must(t, err)
	c.Plan.Repeats = n
	cases, err := c.Dataset.Cases()
	must(t, err)
	cases[0].RequiredEvidence = nil
	c.Dataset, err = (evaly.DatasetDraft[input, int]{Cases: cases, Selection: "all"}).Seal(
		h.load.Input,
		h.load.Reference,
	)
	must(t, err)
	c.Plan.Timeout = 10 * time.Second
	c.Graders = []grader{local("old")}
	c.Capture = evaly.CaptureConfig{
		Policy:        evaly.FieldPolicy{ID: "permitted", Allowed: map[string][]string{"trial": {}}},
		KnownKinds:    []string{"trial"},
		RequiredKinds: []string{"trial"},
		MaxEvents:     1,
		MaxBytes:      2048,
	}
	c.Provenance.Target = id
	var attempts sync.Map
	c.Target = evaly.TargetFunc[input, output, env](
		func(ctx context.Context, _ input, trial evaly.TrialContext[env]) (evaly.TargetResult[output], error) {
			h.target.Add(1)
			correlation := replay.Correlation(h.tenant, id, trial.ID)
			attempts.Store(
				correlation,
				replay.Attempt{Run: id, Trial: trial.ID, Repeat: trial.Repeat, Attempt: trial.Attempt},
			)
			err := trial.Evidence.Record(
				ctx,
				evaly.Event{
					Version:       1,
					Kind:          "trial",
					Sequence:      1,
					CorrelationID: correlation,
					Payload:       json.RawMessage(`{}`),
				},
			)
			return evaly.TargetResult[output]{Output: output{Text: "same"}, Usage: evaly.Usage{Known: true}}, err
		},
	)
	var mu sync.Mutex
	c.Project = func(ctx context.Context, cs evaly.Case[input, int], out output, e evaly.EvidenceRecord) (view, error) {
		v := view{Case: cs, Output: out, Evidence: e}
		if len(e.Events) != 1 {
			return v, evaly.ErrIncomplete
		}
		a, ok := attempts.Load(e.Events[0].CorrelationID)
		if !ok {
			return v, evaly.ErrConflict
		}
		saved, err := evaly.SaveView(v, c.ProjectionRevision, h.load.Input, h.load.Output, h.load.Reference)
		if err != nil {
			return v, err
		}
		binding, err := replay.Retain(ctx, h.store, h.tenant, a.(replay.Attempt), saved)
		if err != nil {
			return v, err
		}
		mu.Lock()
		defer mu.Unlock()
		for _, old := range *rows {
			if old.Trial == binding.Trial {
				if old != binding {
					return v, evaly.ErrConflict
				}
				return v, nil
			}
		}
		*rows = append(*rows, binding)
		return v, nil
	}
	return c
}

func setup(t testing.TB, tenant string, n int) *host {
	t.Helper()
	h := &host{dir: t.TempDir(), tenant: tenant}
	artifacts, err := evaly.OpenFileStore(h.dir)
	must(t, err)
	h.store = &counter{ArtifactStore: artifacts}
	h.load = loader{
		Tenant:    tenant,
		Store:     h.store,
		Input:     fixtures.WorkflowInputCodec(),
		Output:    fixtures.WorkflowOutputCodec(),
		Reference: fixtures.WorkflowReferenceCodec(),
		Permit:    func(context.Context, replay.Binding) (bool, error) { return true, nil },
	}
	var left, right []replay.Binding
	a, b, err := evaly.RunPaired(
		t.Context(),
		h.config(t, "base", n, &left),
		h.config(t, "candidate", n, &right),
		"pair",
	)
	must(t, err)
	if len(left) != n || len(right) != n {
		t.Fatalf("retained %d/%d first=%+v", len(left), len(right), a.Record().Trials[0])
	}
	must(t, evaly.SaveExperiment(t.Context(), h.store, a))
	must(t, evaly.SaveExperiment(t.Context(), h.store, b))
	source, err := replay.Seal(tenant, a, b, left, right)
	must(t, err)
	h.source, h.pin = persist(t, h.dir, "source.index", source)
	h.store.ArtifactStore, err = evaly.OpenFileStore(h.dir)
	must(t, err)
	if h.target.Swap(0) != int64(n*2) {
		t.Fatal("target counter")
	}
	return h
}

func local(rubric string) judge {
	return judge{
		Identity: evaly.GraderRevision{ID: "tone", Implementation: "script", Rubric: rubric},
		Evaluate: func(_ context.Context, v view) (evaly.Grade, error) {
			return evaly.Grade{
				Status:     evaly.Scored,
				Assertions: []evaly.Assertion{{Name: "tone", Pass: v.Output.Text == "same" && rubric == "old"}},
				Usage:      evaly.Usage{Known: true},
			}, nil
		},
	}
}

type client struct {
	budget                           *evaly.MemoryBudget
	calls, reserves, claims, settles int
	cancel                           context.CancelFunc
	fail, unknown                    bool
	stopped                          error
}

func (c *client) grade(ctx context.Context, v view) (evaly.Grade, error) {
	if c.stopped != nil {
		return evaly.Grade{Usage: evaly.Usage{Known: true}}, c.stopped
	}
	c.reserves++
	reservation, err := c.budget.Reserve(ctx, fmt.Sprintf("request-%d", c.reserves), 1)
	if err != nil {
		c.stopped = err
		return evaly.Grade{Usage: evaly.Usage{Known: true}}, err
	}
	c.claims++
	if err = c.budget.Claim(ctx, reservation); err != nil {
		c.stopped = err
		return evaly.Grade{}, err
	}
	c.calls++
	g, err := local("new").Grade(ctx, v)
	if c.fail {
		err = evaly.ErrTarget
	}
	if c.cancel != nil {
		c.cancel()
	}
	g.Usage = evaly.Usage{Known: true, Units: 1}
	if c.unknown {
		g.Usage = evaly.Usage{}
	}
	c.settles++
	clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if problem := c.budget.Reconcile(clean, reservation, g.Usage); problem != nil {
		c.stopped = problem
		return g, problem
	}
	return g, err
}

func paid(t testing.TB, limit float64) (*client, []grader) {
	t.Helper()
	b, err := evaly.NewMemoryBudget(limit)
	must(t, err)
	c := &client{budget: b}
	g := local("new")
	g.Evaluate = c.grade
	return c, []grader{g}
}

func TestReopenPair(t *testing.T) {
	// Arrange.
	h := setup(t, "first", 6)
	c, plan := paid(t, 12)
	// Act.
	batch, err := h.load.Prepare(t.Context(), h.source, h.pin, plan)
	must(t, err)
	result, err := batch.Score(t.Context(), "fresh", h.store)
	must(t, err)
	// Assert.
	if h.store.runs != 2 || h.store.views != 12 || c.calls != 12 || h.target.Load() != 0 || c.budget.Used() != 12 {
		t.Fatal(h.store, c)
	}
	t.Logf("experiment=%d view=%d judge=%d target=%d", h.store.runs, h.store.views, c.calls, h.target.Load())
	result, pin := persist(t, h.dir, "fresh.index", result)
	h.store.ArtifactStore, err = evaly.OpenFileStore(h.dir)
	must(t, err)
	report, err := h.load.Restore(t.Context(), h.source, h.pin, result, pin, h.store)
	must(t, err)
	if len(report.Assessments) != 12 || report.Baseline.Revision() != h.source.Baseline.Revision ||
		report.Candidate.Revision() != h.source.Candidate.Revision {
		t.Fatal("original revisions")
	}
	for _, row := range result.Rows {
		a := report.Assessments[row.ID]
		if a.Grades[0].Assertions[0].Pass || a.Planned[0].Rubric != "new" ||
			!report.Baseline.Record().Trials[0].Grades[0].Assertions[0].Pass {
			t.Fatal(row)
		}
	}
}
