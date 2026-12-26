package replay_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/internal/fixtures"
	"github.com/skosovsky/evaly/replay"
)

func TestBeforePayment(t *testing.T) {
	h := setup(t, "A", 3)
	other := setup(t, "B", 3)
	tail := h.source.Candidate.Rows[2]
	before := h.source.Candidate.Rows[1]
	if other.source.Candidate.Rows[2].Trial != tail.Trial || other.source.Candidate.Rows[2].ViewID == tail.ViewID {
		t.Fatal("tenant fixture")
	}
	for _, name := range []string{"swap", "revision", "duplicate", "foreign", "tenant", "checksum", "wrong-id", "store", "joined", "invalid-text", "wrong-codec", "wrong-case", "untrusted", "same-plan"} {
		t.Run(name, func(t *testing.T) {
			// Arrange.
			c, plan := paid(t, 10)
			l, s := h.load, h.source
			s.Candidate.Rows = append([]replay.Binding(nil), s.Candidate.Rows...)
			trusted := h.pin
			h.store.hook = nil
			switch name {
			case "revision":
				s.Candidate.Rows[2].View = "other"
				trusted = s.Pin()
			case "wrong-case":
				s.Candidate.Rows[2].CaseRevision = "other"
				trusted = s.Pin()
			case "duplicate":
				s.Candidate.Rows[2] = before
				trusted = s.Pin()
			case "tenant":
				s = other.source
				trusted = other.pin
			case "untrusted":
				s.Candidate.Rows[2].ViewID = ""
				s.Candidate.Rows[2].View = ""
			case "invalid-text":
				g := local("new")
				g.Identity.Prompt = "bad\xff"
				g.Evaluate = c.grade
				plan = []grader{g}
			case "same-plan":
				plan = []grader{local("old")}
			case "wrong-codec":
				codec := fixtures.WorkflowInputCodec()
				codec.Version = "other"
				l.Input = codec
			default:
				h.store.hook = injected(t, h, other, name)
			}
			// Act.
			batch, err := l.Prepare(t.Context(), s, trusted, plan)
			if err == nil {
				_, _ = batch.Score(t.Context(), "unexpected", h.store)
			}
			// Assert.
			if err == nil || c.calls != 0 || c.reserves != 0 || h.target.Load() != 0 {
				t.Fatal(name, err, c)
			}
			if (name == "store" || name == "joined") && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatal(err)
			}
		})
	}
}

func TestUnavailable(t *testing.T) {
	for _, reason := range []string{"deleted", "forbidden", "unbound"} {
		t.Run(reason, func(t *testing.T) {
			// Arrange.
			h := setup(t, "A", 6)
			c, plan := paid(t, 12)
			b := h.source.Candidate.Rows[5]
			switch reason {
			case "deleted":
				must(t, os.Remove(filepath.Join(h.dir, b.ViewID+".json")))
			case "forbidden":
				h.load.Permit = func(_ context.Context, x replay.Binding) (bool, error) { return x != b, nil }
			case "unbound":
				a, err := evaly.LoadExperiment(t.Context(), h.store.ArtifactStore, "base")
				must(t, err)
				x, err := evaly.LoadExperiment(t.Context(), h.store.ArtifactStore, "candidate")
				must(t, err)
				s, err := replay.Seal(h.tenant, a, x, h.source.Baseline.Rows, h.source.Candidate.Rows[:5])
				must(t, err)
				h.source, h.pin = persist(t, h.dir, "historic.index", s)
			}
			// Act.
			batch, err := h.load.Prepare(t.Context(), h.source, h.pin, plan)
			must(t, err)
			r, err := batch.Score(t.Context(), "new", h.store)
			must(t, err)
			report, err := h.load.Restore(t.Context(), h.source, h.pin, r, r.Pin(), h.store)
			// Assert.
			must(t, err)
			if len(report.Assessments) != 11 || c.calls != 11 || r.Rows[11].Skip != reason || h.store.views != 11 {
				t.Fatal(c, r.Rows[11])
			}
		})
	}
}

func TestPaidBoundary(t *testing.T) {
	for _, name := range []string{"limit", "cancel", "unknown", "error", "local"} {
		t.Run(name, func(t *testing.T) {
			// Arrange.
			h := setup(t, "A", 3)
			c, plan := paid(t, 2)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch name {
			case "cancel":
				c.cancel = cancel
				second := local("other")
				second.Identity.ID = "other"
				plan = append(plan, second)
			case "unknown":
				c.unknown = true
			case "error":
				c.fail = true
			case "local":
				plan = []grader{local("deterministic")}
			}
			batch, err := h.load.Prepare(ctx, h.source, h.pin, plan)
			must(t, err)
			h.store.hook = func(_ string, _ evaly.Envelope) (evaly.Envelope, error) { return evaly.Envelope{}, io.ErrClosedPipe }
			// Act.
			r, err := batch.Score(ctx, "new", h.store)
			must(t, err)
			_, again := batch.Score(ctx, "retry", h.store)
			h.store.hook = nil
			report, err := h.load.Restore(t.Context(), h.source, h.pin, r, r.Pin(), h.store)
			// Assert.
			must(t, err)
			if !errors.Is(again, evaly.ErrClosed) || c.claims != c.calls || c.settles != c.calls ||
				h.target.Load() != 0 {
				t.Fatal(c, again)
			}
			assertUsage(t, name, c, r, report)
		})
	}
}

func TestRestoreLinks(t *testing.T) {
	h := setup(t, "A", 2)
	batch, err := h.load.Prepare(t.Context(), h.source, h.pin, []grader{local("new")})
	must(t, err)
	original, err := batch.Score(t.Context(), "job", h.store)
	must(t, err)
	for _, field := range []string{"Source", "Parent", "View", "Mode", "Plan", "Revision", "Skip", "Job", "Version", "Tenant", "Pin"} {
		t.Run(field, func(t *testing.T) {
			// Arrange.
			r := original
			r.Rows = append([]replay.Row(nil), original.Rows...)
			last := &r.Rows[3]
			e, readErr := h.store.ArtifactStore.Get(t.Context(), last.ID)
			must(t, readErr)
			a, readErr := evaly.DecodeWire[evaly.Assessment](e.Data)
			must(t, readErr)
			switch field {
			case "Source":
				a.Source = "foreign"
			case "Parent":
				a.Parent = "foreign"
			case "View":
				a.View = "foreign"
			case "Mode":
				a.Mode = "observation"
			case "Plan":
				a.Planned[0].Rubric = "other"
				a.Grades[0].Revision = a.Planned[0]
			case "Skip":
				last.Skip = "deleted"
			case "Job":
				r.Job = "other"
			case "Version":
				r.Version++
			case "Tenant":
				r.Source = "other"
			}
			a, readErr = evaly.SealAssessment(a)
			must(t, readErr)
			last.Revision = a.Revision
			if field == "Revision" {
				last.Revision = "other"
			}
			h.store.hook = func(id string, e evaly.Envelope) (evaly.Envelope, error) {
				if id == last.ID {
					return evaly.NewEnvelope("assessment", id, a)
				}
				return e, nil
			}
			pin := r.Pin()
			if field == "Pin" {
				pin = "other"
			}
			// Act.
			_, restoreErr := h.load.Restore(t.Context(), h.source, h.pin, r, pin, h.store)
			// Assert.
			if restoreErr == nil {
				t.Fatal(field)
			}
		})
	}
}

func injected(t *testing.T, h, other *host, name string) func(string, evaly.Envelope) (evaly.Envelope, error) {
	tail, before := h.source.Candidate.Rows[2], h.source.Candidate.Rows[1]
	return func(id string, e evaly.Envelope) (evaly.Envelope, error) {
		if name == "wrong-id" && id == "candidate" {
			return evaly.NewEnvelope(e.Kind, "wrong", e.Data)
		}
		if id != tail.ViewID {
			return e, nil
		}
		switch name {
		case "swap":
			foreign, err := h.store.ArtifactStore.Get(t.Context(), before.ViewID)
			if err != nil {
				return e, err
			}
			return evaly.NewEnvelope("view", id, foreign.Data)
		case "foreign":
			foreign, err := other.store.Get(t.Context(), other.source.Candidate.Rows[2].ViewID)
			if err != nil {
				return e, err
			}
			return evaly.NewEnvelope("view", id, foreign.Data)
		case "checksum":
			e.Checksum = "other"
		case "joined":
			return e, errors.Join(fs.ErrNotExist, io.ErrUnexpectedEOF)
		case "store":
			return e, io.ErrUnexpectedEOF
		}
		return e, nil
	}
}

func assertUsage(t *testing.T, name string, c *client, r replay.Result, report replay.Report) {
	t.Helper()
	first := report.Assessments[r.Rows[0].ID]
	switch name {
	case "cancel":
		if c.calls != 1 || len(report.Assessments) != 1 || first.State != "partial" ||
			len(first.Skipped) != 1 ||
			len(first.Grades) != 1 ||
			first.Grades[0].Usage.Units != 1 ||
			r.Rows[1].Skip != "cancelled" {
			t.Fatal(first, c)
		}
	case "local":
		if c.calls != 0 || len(report.Assessments) != 6 || first.Grades[0].Status != evaly.Scored {
			t.Fatal(c, first)
		}
	default:
		if c.calls != 2 || c.budget.Used() != 2 ||
			report.Assessments[r.Rows[2].ID].Grades[0].Status != evaly.GraderError {
			t.Fatal(c)
		}
		if name == "unknown" && first.Grades[0].Usage.Known {
			t.Fatal(first)
		}
		if name == "error" &&
			(first.Grades[0].Status != evaly.GraderError || first.Grades[0].Usage.Units != 1) {
			t.Fatal(first)
		}
	}
}

type failingStore struct{ evaly.ArtifactStore }

func (failingStore) Put(context.Context, evaly.Envelope) error { return io.ErrShortWrite }

func TestWriteFailure(t *testing.T) {
	// Arrange.
	h := setup(t, "tenant", 2)
	c, plan := paid(t, 4)
	batch, err := h.load.Prepare(t.Context(), h.source, h.pin, plan)
	must(t, err)
	// Act.
	r, err := batch.Score(t.Context(), "interrupted", failingStore{h.store})
	_, again := batch.Score(t.Context(), "retry", h.store)
	// Assert.
	if !errors.Is(err, io.ErrShortWrite) || !errors.Is(again, evaly.ErrClosed) || r.Version != 0 || c.calls != 1 ||
		c.budget.Used() != 1 {
		t.Fatal(err, again, c)
	}
}

func TestConcurrentScore(t *testing.T) {
	// Arrange.
	h := setup(t, "tenant", 2)
	c, plan := paid(t, 4)
	batch, err := h.load.Prepare(t.Context(), h.source, h.pin, plan)
	must(t, err)
	done := make(chan error, 2)
	// Act.
	for range 2 {
		copyOfBatch := batch
		go func() { _, scoreErr := copyOfBatch.Score(t.Context(), "one", h.store); done <- scoreErr }()
	}
	a, b := <-done, <-done
	// Assert.
	wonOnce := (a == nil && errors.Is(b, evaly.ErrClosed)) || (b == nil && errors.Is(a, evaly.ErrClosed))
	if !wonOnce || c.calls != 4 {
		t.Fatal(a, b, c)
	}
}

func TestMixedStops(t *testing.T) {
	// Arrange.
	h := setup(t, "A", 1)
	store, err := evaly.OpenFileStore(t.TempDir())
	must(t, err)
	h.store.ArtifactStore = store
	var left, right []replay.Binding
	base, candidate := h.config(t, "base", 1, &left), h.config(t, "candidate", 1, &right)
	base.Plan.StopOnInfrastructure = true
	candidate.Plan = base.Plan
	clean, original, err := evaly.RunPaired(t.Context(), base, candidate, "pair")
	must(t, err)
	life := candidate.Lifecycle.(evaly.LifecycleFuncs[env])
	life.CleanupFunc = func(context.Context, env) error { return evaly.ErrInvalid }
	candidate.Lifecycle = life
	skipped, dirty, err := evaly.RunPaired(t.Context(), base, candidate, "pair")
	must(t, err)
	if skipped.Record().Trials[0].Status != evaly.InfrastructureStop {
		t.Fatal("missing infrastructure stop")
	}
	must(t, evaly.SaveExperiment(t.Context(), store, clean))
	must(t, evaly.SaveExperiment(t.Context(), store, dirty))
	mixed, err := replay.Seal(h.tenant, clean, original, left, right)
	must(t, err)
	mixed.Candidate.Revision = dirty.Revision()
	client, plan := paid(t, 2)
	// Act.
	_, sealErr := replay.Seal(h.tenant, clean, dirty, left, right)
	_, prepareErr := h.load.Prepare(t.Context(), mixed, mixed.Pin(), plan)
	// Assert.
	if !errors.Is(sealErr, evaly.ErrConflict) || !errors.Is(prepareErr, evaly.ErrConflict) || client.calls != 0 ||
		h.store.views != 0 {
		t.Fatal(sealErr, prepareErr, client)
	}
}

func TestMalformedPaidResponse(t *testing.T) {
	// Arrange.
	h := setup(t, "tenant", 1)
	client, _ := paid(t, 2)
	g := local("new")
	g.Evaluate = func(ctx context.Context, v view) (evaly.Grade, error) {
		result, err := client.grade(ctx, v)
		result.Assertions = []evaly.Assertion{{Name: "tone\xff"}, {Name: "tone\xfe"}}
		return result, err
	}
	batch, err := h.load.Prepare(t.Context(), h.source, h.pin, []grader{g})
	must(t, err)
	// Act.
	r, err := batch.Score(t.Context(), "invalid-text", h.store)
	must(t, err)
	report, err := h.load.Restore(t.Context(), h.source, h.pin, r, r.Pin(), h.store)
	// Assert.
	must(t, err)
	if client.calls != 2 || client.budget.Used() != 2 || len(report.Assessments) != 2 {
		t.Fatal(client)
	}
	for _, a := range report.Assessments {
		got := a.Grades[0]
		if got.Status != evaly.GraderError || !got.Usage.Known || got.Usage.Units != 1 || len(got.Assertions) > 0 {
			t.Fatal(got)
		}
	}
}
