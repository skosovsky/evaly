package evaly_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skosovsky/evaly"
)

type stopBarrier struct {
	*evaly.MemoryBudget

	entered, release, finished, third chan struct{}
	slowSettlement                    bool
	first                             context.Context
	calls                             [4]atomic.Int32
	grades                            atomic.Int32
	violations                        atomic.Int32
	once                              sync.Once
}

func (s *stopBarrier) block(ctx context.Context) {
	s.once.Do(func() {
		if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil || s.first.Err() == nil {
			s.violations.Add(1)
		}
		close(s.release)
		select {
		case <-s.finished:
		case <-ctx.Done():
			s.violations.Add(1)
		}
		select {
		case <-s.first.Done():
		case <-s.third:
		case <-ctx.Done():
			s.violations.Add(1)
		}
		if s.calls[2].Load()+s.calls[3].Load() != 0 {
			s.violations.Add(1)
		}
	})
}

func (s *stopBarrier) Reconcile(ctx context.Context, r evaly.Reservation, u evaly.Usage) error {
	if s.slowSettlement && strings.Contains(r.ID, "/a/") && strings.HasSuffix(r.ID, "/grader/exact") {
		s.block(ctx)
	}
	return s.MemoryBudget.Reconcile(ctx, r, u)
}

func (s *stopBarrier) target(
	ctx context.Context,
	i input,
	tc evaly.TrialContext[*int],
) (evaly.TargetResult[int], error) {
	n := i.Numbers[0]
	*tc.Environment = n + 1
	if s.calls[n].Add(1) > 1 {
		return evaly.TargetResult[int]{}, errors.New("duplicate")
	}
	switch n {
	case 2:
		close(s.third)
	case 0:
		s.first = ctx
	case 1:
		close(s.entered)
		<-s.release
		if ctx.Err() == nil {
			s.violations.Add(1)
		}
		return evaly.TargetResult[int]{}, ctx.Err()
	}
	return evaly.TargetResult[int]{Usage: evaly.Usage{Known: true, Units: 1}}, nil
}

func (s *stopBarrier) cleanup(ctx context.Context, env *int) error {
	if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
		s.violations.Add(1)
	}
	switch *env {
	case 1:
		if !s.slowSettlement {
			s.block(ctx)
		}
	case 2:
		select {
		case <-s.finished:
		default:
			close(s.finished)
		}
	}
	return nil
}

func TestAuditInfrastructureStop(t *testing.T) {
	for _, paired := range []bool{false, true} {
		for _, slow := range []bool{false, true} {
			t.Run("barrier", func(t *testing.T) { checkStopBarrier(t, paired, slow) })
		}
	}
}

func checkStopBarrier(t *testing.T, paired, slow bool) {
	t.Helper()
	// Arrange.
	memory, err := evaly.NewMemoryBudget(100)
	if err != nil {
		t.Fatal(err)
	}
	s := &stopBarrier{
		MemoryBudget:   memory,
		third:          make(chan struct{}),
		entered:        make(chan struct{}),
		release:        make(chan struct{}),
		finished:       make(chan struct{}),
		slowSettlement: slow,
	}
	c := config(t, 4)
	c.Plan.StopOnInfrastructure = true
	c.Plan.Timeout, c.Plan.CleanupTimeout = 3*time.Second, 3*time.Second
	c.Plan.DispatchUnits, c.Plan.GraderUnits = 2, 1
	c.Budget = s
	c.Target = evaly.TargetFunc[input, int, *int](s.target)
	l := c.Lifecycle.(evaly.LifecycleFuncs[*int])
	l.CleanupFunc = s.cleanup
	c.Lifecycle = l
	c.Graders[0] = evaly.GraderFunc[input, int, int]{
		Identity: c.Graders[0].Revision(),
		Evaluate: func(ctx context.Context, v evaly.View[input, int, int]) (evaly.Grade, error) {
			s.grades.Add(1)
			if v.Case.ID != "a" {
				return evaly.Grade{
					Status:     evaly.Scored,
					Assertions: []evaly.Assertion{{Name: "quality", Pass: false}},
				}, nil
			}
			select {
			case <-s.entered:
			case <-ctx.Done():
				s.violations.Add(1)
			}
			return evaly.Grade{Usage: evaly.Usage{Known: true, Units: 1}}, errors.New("judge")
		},
	}
	other := c
	other.ID = "candidate"
	// Act.
	var b, d evaly.Experiment
	if paired {
		b, d, err = evaly.RunPaired(t.Context(), c, other, "paired")
	} else {
		b, err = evaly.Run(t.Context(), c)
	}
	// Assert.
	if err != nil {
		t.Fatal(err)
	}
	if s.violations.Load() != 0 || s.calls[0].Load() != 1 || s.calls[1].Load() != 1 || s.calls[2].Load() != 0 ||
		s.calls[3].Load() != 0 || s.grades.Load() != 1 || memory.Used() != 4 {
		t.Fatalf(
			"paired=%v slow=%v violations=%d calls=%d,%d,%d,%d grades=%d used=%v",
			paired,
			slow,
			s.violations.Load(),
			s.calls[0].Load(),
			s.calls[1].Load(),
			s.calls[2].Load(),
			s.calls[3].Load(),
			s.grades.Load(),
			memory.Used(),
		)
	}
	runs := []evaly.Experiment{b}
	if paired {
		runs = append(runs, d)
	}
	checkStoppedRecords(t, runs)
}

func checkStoppedRecords(t *testing.T, runs []evaly.Experiment) {
	t.Helper()
	counts := make(map[evaly.TrialStatus]int)
	for _, exp := range runs {
		r := exp.Record()
		restored, err := evaly.RestoreExperiment(r)
		if err != nil || restored.Record().Manifest.Revision != r.Manifest.Revision || len(r.Trials) != 4 {
			t.Fatal(err, r)
		}
		for _, tr := range r.Trials {
			checkStopTrial(t, tr)
			counts[tr.Status]++
		}
	}
	if counts[evaly.Completed] != 1 || counts[evaly.Cancelled] != 1 ||
		counts[evaly.InfrastructureStop] != 4*len(runs)-2 {
		t.Fatal(counts)
	}
}

type stopLedger struct {
	*evaly.MemoryBudget

	cancel                        context.CancelFunc
	phase, suffix                 string
	reserved                      evaly.Reservation
	releases, claims, settlements int
}

func (l *stopLedger) Reserve(ctx context.Context, id string, units float64) (evaly.Reservation, error) {
	r, err := l.MemoryBudget.Reserve(ctx, id, units)
	if err == nil && strings.HasSuffix(id, l.suffix) {
		l.reserved = r
		if l.phase == "reserved" {
			l.cancel()
		}
	}
	return r, err
}

func (l *stopLedger) Claim(ctx context.Context, r evaly.Reservation) error {
	if r != l.reserved {
		return l.MemoryBudget.Claim(ctx, r)
	}
	l.claims++
	if err := l.MemoryBudget.Claim(ctx, r); err != nil {
		return err
	}
	if l.phase == "lost" {
		return errors.New("reply lost")
	}
	l.cancel()
	return nil
}

func (l *stopLedger) Release(ctx context.Context, r evaly.Reservation) error {
	l.releases++
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("unbounded release")
	}
	return l.MemoryBudget.Release(ctx, r)
}

func (l *stopLedger) Reconcile(ctx context.Context, r evaly.Reservation, u evaly.Usage) error {
	if r == l.reserved {
		l.settlements++
	}
	return l.MemoryBudget.Reconcile(ctx, r, u)
}

func TestStopClaimLiability(t *testing.T) {
	for _, suffix := range []string{"/target", "/grader/exact"} {
		for _, phase := range []string{"reserved", "claimed", "lost"} {
			t.Run(phase+suffix, func(t *testing.T) { checkStopClaim(t, suffix, phase) })
		}
	}
}

func checkStopClaim(t *testing.T, suffix, phase string) {
	t.Helper()
	// Arrange.
	c := config(t, 2)
	c.Plan.StopOnInfrastructure = true
	c.Plan.Concurrency, c.Plan.MaxAttempts = 1, 3
	c.Plan.DispatchUnits, c.Plan.GraderUnits = 3, 3
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m, err := evaly.NewMemoryBudget(10)
	if err != nil {
		t.Fatal(err)
	}
	l := &stopLedger{MemoryBudget: m, cancel: cancel, phase: phase, suffix: suffix}
	c.Budget = l
	targets, grades := 0, 0
	c.Target = evaly.TargetFunc[input, int, *int](
		func(context.Context, input, evaly.TrialContext[*int]) (evaly.TargetResult[int], error) {
			targets++
			return evaly.TargetResult[int]{Usage: evaly.Usage{Known: true, Units: 1}}, nil
		},
	)
	c.Graders[0] = evaly.GraderFunc[input, int, int]{
		Identity: c.Graders[0].Revision(),
		Evaluate: func(context.Context, evaly.View[input, int, int]) (evaly.Grade, error) {
			grades++
			return evaly.Grade{}, errors.New("unexpected")
		},
	}
	// Act.
	exp, err := evaly.Run(ctx, c)
	// Assert.
	if err != nil {
		t.Fatal(err)
	}
	trials := exp.Record().Trials
	wantTargets := 0
	if suffix != "/target" {
		wantTargets = 1
	}
	wantStop := evaly.Cancelled
	if phase == "lost" {
		wantStop = evaly.InfrastructureStop
	}
	if len(trials) != 2 || trials[1].Status != wantStop || targets != wantTargets || grades != 0 ||
		l.reserved.ID != trials[0].ID+suffix ||
		l.settlements != 0 {
		t.Fatal(trials, targets, grades, l.reserved)
	}
	checkLiability(t, l, float64(wantTargets))
}

func checkLiability(t *testing.T, l *stopLedger, paid float64) {
	t.Helper()
	if l.phase == "reserved" {
		if l.claims != 0 || l.releases != 1 || l.Used() != paid {
			t.Fatal(l.claims, l.releases, l.Used())
		}
		return
	}
	if l.claims != 1 || l.releases != 0 || l.Used() != paid+3 {
		t.Fatal(l.claims, l.releases, l.Used())
	}
	// The host resolves the outstanding ID with an authoritative receipt.
	err := l.MemoryBudget.Reconcile(t.Context(), l.reserved, evaly.Usage{Known: true, Units: 2})
	if err != nil || l.Used() != paid+2 {
		t.Fatal(err, l.Used())
	}
}

func checkStopTrial(t *testing.T, tr evaly.TrialRecord) {
	t.Helper()
	switch tr.Status {
	case evaly.InfrastructureStop:

		if tr.Reason != "infrastructure_stop" || len(tr.SkippedGraders) != 1 ||
			tr.SkippedGraders[0].Reason != tr.Reason {
			t.Fatal(tr)
		}
	case evaly.Completed:

		if tr.CaseID != "a" || len(tr.Grades) != 1 || tr.Grades[0].Status != evaly.GraderError ||
			tr.Grades[0].Usage.Units != 1 ||
			tr.TargetUsage.Units != 1 {
			t.Fatal(tr)
		}
	case evaly.Cancelled:

		if tr.CaseID != "b" || tr.TargetUsage.Known {
			t.Fatal(tr)
		}
	case evaly.TargetError, evaly.BudgetExhausted, evaly.SetupError:
		t.Fatal(tr)
	}
}

func TestStopRetryRequiresCleanFixture(t *testing.T) {
	for _, fail := range []bool{false, true} {
		// Arrange.
		c := config(t, 2)
		c.Plan.Concurrency, c.Plan.MaxAttempts, c.Plan.StopOnInfrastructure = 1, 2, true
		l := c.Lifecycle.(evaly.LifecycleFuncs[*int])
		resets, cleanups := 0, 0
		l.ResetFunc = func(context.Context, *int) error {
			resets++
			if resets == 1 {
				return errors.New("setup")
			}
			return nil
		}
		l.CleanupFunc = func(context.Context, *int) error {
			cleanups++
			if fail {
				return errors.New("cleanup")
			}
			return nil
		}
		c.Lifecycle = l
		// Act.
		exp, err := evaly.Run(t.Context(), c)
		// Assert.
		if err != nil {
			t.Fatal(err)
		}
		tr := exp.Record().Trials
		if tr[0].Status != evaly.SetupError || cleanups != resets {
			t.Fatal(tr, resets, cleanups)
		}
		if fail {
			if resets != 1 || len(tr) != 2 || tr[0].Cleanup.State != "failed" ||
				tr[1].Status != evaly.InfrastructureStop {
				t.Fatal(tr)
			}
		} else if resets != 3 || len(tr) != 3 || tr[1].Attempt != 1 || tr[1].Status != evaly.Completed || tr[2].Status != evaly.Completed {
			t.Fatal(tr)
		}
	}
}

func TestLocalFailureLeavesNeighborsRunning(t *testing.T) {
	for _, mode := range []string{"disabled", "quality", "target"} {
		t.Run(mode, func(t *testing.T) { checkLocalFailure(t, mode) })
	}
}

func checkLocalFailure(t *testing.T, mode string) {
	t.Helper()
	// Arrange.
	c := config(t, 3)
	c.Plan.StopOnInfrastructure = mode != "disabled"
	entered, cleaned := make(chan struct{}), make(chan struct{})
	l := c.Lifecycle.(evaly.LifecycleFuncs[*int])
	l.CleanupFunc = func(_ context.Context, env *int) error {
		if *env == 1 {
			close(cleaned)
		}
		return nil
	}
	c.Lifecycle = l
	c.Target = evaly.TargetFunc[input, int, *int](
		func(ctx context.Context, i input, tc evaly.TrialContext[*int]) (evaly.TargetResult[int], error) {
			*tc.Environment = i.Numbers[0] + 1
			switch i.Numbers[0] {
			case 0:
				select {
				case <-entered:
				case <-ctx.Done():
					return evaly.TargetResult[int]{}, ctx.Err()
				}
				if mode == "target" {
					return evaly.TargetResult[int]{}, errors.New("target")
				}
			case 1:
				close(entered)
				select {
				case <-cleaned:
				case <-ctx.Done():
					return evaly.TargetResult[int]{}, ctx.Err()
				}
			}
			return evaly.TargetResult[int]{}, nil
		},
	)
	c.Graders[0] = evaly.GraderFunc[input, int, int]{
		Identity: c.Graders[0].Revision(),
		Evaluate: func(_ context.Context, v evaly.View[input, int, int]) (evaly.Grade, error) {
			if v.Case.ID == "a" && mode == "disabled" {
				return evaly.Grade{}, errors.New("judge")
			}
			return evaly.Grade{Status: evaly.Scored, Assertions: []evaly.Assertion{{Name: "quality", Pass: false}}}, nil
		},
	}
	// Act.
	exp, err := evaly.Run(t.Context(), c)
	// Assert.
	if err != nil {
		t.Fatal(err)
	}
	assertLocalFailure(t, mode, exp)
}
func assertLocalFailure(t *testing.T, mode string, exp evaly.Experiment) {
	t.Helper()
	tr := exp.Record().Trials
	if len(tr) != 3 || tr[1].Status != evaly.Completed || tr[2].Status != evaly.Completed {
		t.Fatal(tr)
	}
	if mode == "disabled" && tr[0].Grades[0].Status != evaly.GraderError ||
		mode == "target" && tr[0].Status != evaly.TargetError ||
		mode == "quality" && tr[0].Grades[0].Status != evaly.Scored {
		t.Fatal(tr)
	}
}

// An external cancellation cause can implement Is without knowing any run internals.
type externalStopError struct{}

func (externalStopError) Error() string { return "upstream cancelled" }
func (externalStopError) Is(error) bool { return true }

func TestStopExternalCauseRemainsExternal(t *testing.T) {
	// Arrange.
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(externalStopError{})
	c := config(t, 2)
	c.Plan.StopOnInfrastructure = true
	// Act.
	exp, err := evaly.Run(ctx, c)
	// Assert.
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range exp.Record().Trials {
		if tr.Status != evaly.Cancelled || tr.Reason != "cancelled_before_prepare" {
			t.Fatal(tr.Status, tr.Reason)
		}
	}
}

type evidenceStopLedger struct {
	*evaly.MemoryBudget

	attempt   context.Context
	cancelled bool
}

func (l *evidenceStopLedger) Reconcile(ctx context.Context, r evaly.Reservation, u evaly.Usage) error {
	l.cancelled = l.attempt.Err() != nil
	return l.MemoryBudget.Reconcile(ctx, r, u)
}

func TestStopCriticalEvidenceBeforeSettlement(t *testing.T) {
	// Arrange.
	m, err := evaly.NewMemoryBudget(10)
	if err != nil {
		t.Fatal(err)
	}
	l := &evidenceStopLedger{MemoryBudget: m}
	c := config(t, 2)
	c.CriticalEvidence, c.Plan.StopOnInfrastructure, c.Plan.Concurrency = true, true, 1
	c.Budget = l
	c.Target = evaly.TargetFunc[input, int, *int](
		func(ctx context.Context, _ input, tc evaly.TrialContext[*int]) (evaly.TargetResult[int], error) {
			l.attempt = ctx
			tc.Evidence.MarkIncomplete()
			return evaly.TargetResult[int]{Usage: evaly.Usage{Known: true, Units: 1}}, nil
		},
	)
	// Act.
	exp, err := evaly.Run(t.Context(), c)
	// Assert.
	if err != nil {
		t.Fatal(err)
	}
	tr := exp.Record().Trials
	if !l.cancelled || l.Used() != 1 || tr[0].Reason != "critical_evidence_loss" ||
		tr[0].UsageError != "projection_unavailable" ||
		tr[1].Status != evaly.InfrastructureStop {
		t.Fatal(l.cancelled, l.Used(), tr[0].Reason, tr[0].UsageError, tr[1].Status)
	}
}

type releaseStopLedger struct {
	*evaly.MemoryBudget

	peer           context.Context
	ready, settled chan struct{}
	stopped        bool
}

func (l *releaseStopLedger) Reserve(ctx context.Context, id string, u float64) (evaly.Reservation, error) {
	r, err := l.MemoryBudget.Reserve(ctx, id, u)
	if strings.Contains(id, "/a/") && strings.HasSuffix(id, "/grader/exact") {
		<-l.ready
		<-ctx.Done()
	}
	return r, err
}

func (l *releaseStopLedger) Release(ctx context.Context, r evaly.Reservation) error {
	l.stopped = l.peer.Err() != nil
	close(l.settled)
	return l.MemoryBudget.Release(ctx, r)
}

func TestStopBeforeRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange.
		c := config(t, 3)
		c.Plan.StopOnInfrastructure = true
		m, err := evaly.NewMemoryBudget(10)
		if err != nil {
			t.Fatal(err)
		}
		l := &releaseStopLedger{MemoryBudget: m, ready: make(chan struct{}), settled: make(chan struct{})}
		c.Budget = l
		c.Target = evaly.TargetFunc[input, int, *int](
			func(ctx context.Context, i input, _ evaly.TrialContext[*int]) (evaly.TargetResult[int], error) {
				if i.Numbers[0] == 1 {
					<-time.After(c.Plan.Timeout / 2)
				}
				if i.Numbers[0] == 2 {
					l.peer = ctx
					close(l.ready)
					<-l.settled
					return evaly.TargetResult[int]{}, context.Canceled
				}
				return evaly.TargetResult[int]{}, nil
			},
		)
		// Act.
		_, err = evaly.Run(t.Context(), c)
		// Assert.
		if err != nil || !l.stopped {
			t.Fatal(err, l.stopped)
		}
	})
}

func TestStopOverrunBeforeSettlement(t *testing.T) {
	for _, grader := range []bool{false, true} {
		t.Run("overrun", func(t *testing.T) { checkOverrun(t, grader) })
	}
}

func checkOverrun(t *testing.T, grader bool) {
	t.Helper()
	// Arrange.
	m, err := evaly.NewMemoryBudget(10)
	if err != nil {
		t.Fatal(err)
	}
	l := &evidenceStopLedger{MemoryBudget: m}
	c := config(t, 2)
	c.Plan.GraderUnits, c.Plan.StopOnInfrastructure, c.Plan.Concurrency = 1, true, 1
	c.Budget = l
	charge := evaly.Usage{Known: true, Units: 2}
	target := charge
	want := "reconciliation_failure"
	if grader {
		target.Units = 1
		want = "grader_reconciliation_failure"
	}
	c.Target = evaly.TargetFunc[input, int, *int](
		func(ctx context.Context, _ input, _ evaly.TrialContext[*int]) (evaly.TargetResult[int], error) {
			l.attempt = ctx
			return evaly.TargetResult[int]{Usage: target}, nil
		},
	)
	c.Graders[0] = evaly.GraderFunc[input, int, int]{
		Identity: c.Graders[0].Revision(),
		Evaluate: func(context.Context, evaly.View[input, int, int]) (evaly.Grade, error) {
			return evaly.Grade{
				Usage:      charge,
				Status:     evaly.Scored,
				Assertions: []evaly.Assertion{{Name: "quality", Pass: true}},
			}, nil
		},
	}
	// Act.
	exp, err := evaly.Run(t.Context(), c)
	// Assert.
	if err != nil {
		t.Fatal(err)
	}
	tr := exp.Record().Trials
	if !l.cancelled || tr[0].TargetUsage != target || tr[0].UsageError != want ||
		tr[1].Status != evaly.InfrastructureStop {
		t.Fatal(l.cancelled, tr[0].TargetUsage, tr[0].UsageError, tr[1].Status)
	}
	if grader && (len(tr[0].Grades) != 1 || tr[0].Grades[0].Usage != charge || tr[0].Grades[0].Status != evaly.Scored) {
		t.Fatal(tr[0].Grades)
	}
}

func TestStopRetainsPaidPeer(t *testing.T) {
	// Arrange.
	c := config(t, 3)
	c.Plan.StopOnInfrastructure, c.Plan.GraderUnits = true, 1
	m, err := evaly.NewMemoryBudget(10)
	if err != nil {
		t.Fatal(err)
	}
	c.Budget = m
	ready := make(chan struct{})
	c.Graders[0] = evaly.GraderFunc[input, int, int]{
		Identity: c.Graders[0].Revision(),
		Evaluate: func(ctx context.Context, v evaly.View[input, int, int]) (evaly.Grade, error) {
			receipt := evaly.Usage{Known: true, Units: 1}
			if v.Case.ID == "b" {
				result := evaly.Grade{
					Usage:      receipt,
					Status:     evaly.Scored,
					Assertions: []evaly.Assertion{{Name: "paid", Pass: true}},
				}
				close(ready)
				<-ctx.Done()
				return result, nil
			}
			select {
			case <-ready:
			case <-ctx.Done():
				return evaly.Grade{}, ctx.Err()
			}
			return evaly.Grade{Usage: receipt}, errors.New("judge")
		},
	}
	// Act.
	exp, err := evaly.Run(t.Context(), c)
	// Assert.
	if err != nil {
		t.Fatal(err)
	}
	r := exp.Record()
	if _, err = evaly.RestoreExperiment(r); err != nil {
		t.Fatal(err)
	}
	a, b, d := r.Trials[0], r.Trials[1], r.Trials[2]
	if m.Used() != 4 || a.Grades[0].Status != evaly.GraderError || d.Status != evaly.InfrastructureStop ||
		len(b.Grades) != 1 {
		t.Fatal(m.Used(), a, b, d)
	}
	g := b.Grades[0]
	if g.Status != evaly.Scored || !g.Dispatched || g.Usage.Units != 1 || len(g.Assertions) != 1 ||
		!g.Assertions[0].Pass ||
		b.Status != evaly.Cancelled {
		t.Fatal(g, b.Status)
	}
}

func TestStopSingleCancelledGrading(t *testing.T) {
	for _, stop := range []bool{false, true} {
		checkSingleCancelledGrading(t, stop)
	}
}
func checkSingleCancelledGrading(t *testing.T, stop bool) {
	t.Helper()
	for _, phase := range []string{"reserved", "claimed", "active", "between"} {
		t.Run(phase, func(t *testing.T) {
			// Arrange.
			c := config(t, 1)
			c.Plan.StopOnInfrastructure, c.Plan.GraderUnits = stop, 3
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			m, err := evaly.NewMemoryBudget(10)
			if err != nil {
				t.Fatal(err)
			}
			c.Budget = m
			switch phase {
			case "active":
				c.Graders[0] = evaly.GraderFunc[input, int, int]{
					Identity: c.Graders[0].Revision(),
					Evaluate: func(ctx context.Context, _ evaly.View[input, int, int]) (evaly.Grade, error) {
						cancel()
						return evaly.Grade{Usage: evaly.Usage{Known: true, Units: 1}}, ctx.Err()
					},
				}
			case "between":
				cancelSecondProjection(&c, cancel)
			default:
				c.Budget = &stopLedger{MemoryBudget: m, cancel: cancel, phase: phase, suffix: "/grader/exact"}
			}
			// Act.
			exp, err := evaly.Run(ctx, c)
			// Assert.
			if err != nil {
				t.Fatal(err)
			}
			r := exp.Record()
			if _, err = evaly.RestoreExperiment(r); err != nil {
				t.Fatal(err)
			}
			checkInterruptedGrading(t, r, phase, m.Used())
		})
	}
}

func cancelSecondProjection(c *evaly.RunConfig[input, int, int, *int], cancel context.CancelFunc) {
	g := c.Graders[0].(evaly.GraderFunc[input, int, int])
	g.Evaluate = func(context.Context, evaly.View[input, int, int]) (evaly.Grade, error) {
		return evaly.Grade{
			Status:     evaly.Scored,
			Assertions: []evaly.Assertion{{Name: "paid", Pass: true}},
			Usage:      evaly.Usage{Known: true, Units: 1},
		}, nil
	}
	c.Graders[0] = g
	g.Identity.ID = "second"
	c.Graders = append(c.Graders, g)
	project := c.Project
	calls := 0
	c.Project = func(ctx context.Context, cs evaly.Case[input, int], out int, ev evaly.EvidenceRecord) (evaly.View[input, int, int], error) {
		v, err := project(ctx, cs, out, ev)
		calls++
		if calls == 2 {
			cancel()
		}
		return v, err
	}
}

func checkInterruptedGrading(t *testing.T, r evaly.ExperimentRecord, phase string, used float64) {
	t.Helper()
	tr := r.Trials[0]
	if tr.Status != evaly.Cancelled || tr.Reason != "grading_cancelled" || r.Manifest.State != "incomplete" {
		t.Fatal(tr.Status, tr.Reason, r.Manifest.State)
	}
	if phase == "active" && (len(tr.Grades) != 1 || tr.Grades[0].Status != evaly.GraderError || used != 2) {
		t.Fatal(tr.Grades, used)
	}
	if phase == "between" &&
		(len(tr.Grades) != 1 || tr.Grades[0].Status != evaly.Scored || used != 2 || len(tr.SkippedGraders) != 1) {
		t.Fatal(tr, used)
	}
}

type interruptedSettlement struct {
	*evaly.MemoryBudget

	cancel context.CancelFunc
	suffix string
	lost   bool
}

func (l *interruptedSettlement) Reconcile(ctx context.Context, r evaly.Reservation, usage evaly.Usage) error {
	if strings.HasSuffix(r.ID, l.suffix) {
		l.cancel()
		if l.lost {
			return errors.New("receipt unavailable")
		}
	}
	return l.MemoryBudget.Reconcile(ctx, r, usage)
}

func TestStopDuringSettlement(t *testing.T) {
	for _, suffix := range []string{"/target", "/grader/exact"} {
		for _, lost := range []bool{false, true} {
			for _, stop := range []bool{false, true} {
				t.Run(suffix, func(t *testing.T) { checkInterruptedSettlement(t, suffix, lost, stop) })
			}
		}
	}
}

func checkInterruptedSettlement(t *testing.T, suffix string, lost, stop bool) {
	t.Helper()
	// Arrange.
	c := config(t, 1)
	c.Plan.StopOnInfrastructure, c.Plan.GraderUnits, c.Plan.DispatchUnits = stop, 3, 3
	cancelSecondProjection(&c, func() {})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m, err := evaly.NewMemoryBudget(10)
	if err != nil {
		t.Fatal(err)
	}
	c.Budget = &interruptedSettlement{MemoryBudget: m, cancel: cancel, suffix: suffix, lost: lost}
	want, paid, reason := 0, 1.0, "reconciliation_failure"
	if suffix != "/target" {
		want, paid, reason = 1, 2, "grader_reconciliation_failure"
	}
	if lost {
		paid += 2
	}
	// Act.
	exp, err := evaly.Run(ctx, c)
	// Assert.
	if err != nil {
		t.Fatal(err)
	}
	r := exp.Record()
	if _, err = evaly.RestoreExperiment(r); err != nil {
		t.Fatal(err)
	}
	tr := r.Trials[0]
	if tr.Status != evaly.Cancelled || r.Manifest.State != "incomplete" || len(tr.Grades) != want ||
		len(tr.SkippedGraders) != 2-want ||
		m.Used() != paid ||
		lost && tr.UsageError != reason {
		t.Fatal(tr.Status, r.Manifest.State, tr.UsageError, len(tr.Grades), m.Used())
	}
}

type dualFailureLedger struct {
	*evaly.MemoryBudget

	cancel         context.CancelFunc
	lost, critical bool
}

func (l *dualFailureLedger) Reconcile(ctx context.Context, r evaly.Reservation, u evaly.Usage) error {
	if strings.HasSuffix(r.ID, "/target") {
		if l.critical {
			l.cancel()
		}
		return errors.New("target settlement unavailable")
	}
	l.cancel()
	if l.lost {
		return errors.New("grader settlement unavailable")
	}
	return l.MemoryBudget.Reconcile(ctx, r, u)
}

func TestStopIndependentSettlementErrors(t *testing.T) {
	for _, mode := range []string{"critical", "lost", "settled"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange.
			c := config(t, 1)
			c.Plan.StopOnInfrastructure, c.Plan.GraderUnits, c.Plan.DispatchUnits = false, 3, 3
			cancelSecondProjection(&c, func() {})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			m, err := evaly.NewMemoryBudget(10)
			if err != nil {
				t.Fatal(err)
			}
			c.Budget = &dualFailureLedger{
				MemoryBudget: m,
				cancel:       cancel,
				lost:         mode == "lost",
				critical:     mode == "critical",
			}
			want, used, reason := "grading_cancelled", 4.0, "grading_cancelled"
			if mode == "lost" {
				want, used = "grader_reconciliation_failure", 6
			}
			if mode == "critical" {
				c.CriticalEvidence = true
				c.Target = evaly.TargetFunc[input, int, *int](
					func(_ context.Context, _ input, tc evaly.TrialContext[*int]) (evaly.TargetResult[int], error) {
						tc.Evidence.MarkIncomplete()
						return evaly.TargetResult[int]{Usage: evaly.Usage{Known: true, Units: 1}}, nil
					},
				)
				want, used, reason = "projection_unavailable", 3, "critical_evidence_loss"
			}
			// Act.
			exp, err := evaly.Run(ctx, c)
			// Assert.
			if err != nil {
				t.Fatal(err)
			}
			r := exp.Record()
			if _, err = evaly.RestoreExperiment(r); err != nil {
				t.Fatal(err)
			}
			tr := r.Trials[0]
			if tr.Status != evaly.Cancelled || tr.Reason != reason || tr.UsageError != "reconciliation_failure" ||
				tr.GradingStopReason != want ||
				len(tr.SkippedGraders) == 0 ||
				tr.SkippedGraders[0].Reason != want ||
				m.Used() != used {
				t.Errorf(
					"mode=%s, status=%s reason=%s usage=%s grading=%s used=%v",
					mode,
					tr.Status,
					tr.Reason,
					tr.UsageError,
					tr.GradingStopReason,
					m.Used(),
				)
			}
		})
	}
}
