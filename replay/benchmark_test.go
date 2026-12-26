package replay_test

import (
	"fmt"
	"testing"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/replay"
)

// Historical host shape: an outer enumeration and an experiment read
// and linear scan for every view. Compare projection loading alone.
func (h *host) scan(t testing.TB) {
	t.Helper()
	for _, side := range []replay.Side{h.source.Baseline, h.source.Candidate} {
		x, err := evaly.LoadExperiment(t.Context(), h.store, side.Run)
		must(t, err)
		for i, trial := range x.Record().Trials {
			repeated, loadErr := evaly.LoadExperiment(t.Context(), h.store, side.Run)
			must(t, loadErr)
			found := false
			for _, item := range repeated.Record().Trials {
				if item.ID == trial.ID {
					found = true
					break
				}
			}
			if !found {
				t.Fatal("missing trial")
			}
			_, loadErr = evaly.LoadSavedView(
				t.Context(),
				h.store,
				side.Rows[i].ViewID,
				h.load.Input,
				h.load.Output,
				h.load.Reference,
			)
			must(t, loadErr)
		}
	}
}

func BenchmarkProjectionReads(b *testing.B) {
	for _, n := range []int{3, 6, 12} {
		h := setup(b, "first", n)
		for _, mode := range []string{"scan", "batch"} {
			b.Run(fmt.Sprintf("%s/%d", mode, n), func(b *testing.B) {
				measure(b, h, n, mode)
			})
		}
	}
}

func measure(b *testing.B, h *host, n int, mode string) {
	h.store.runs, h.store.views = 0, 0
	b.ReportAllocs()
	for b.Loop() {
		if mode == "scan" {
			h.scan(b)
		} else {
			_, err := h.load.Prepare(b.Context(), h.source, h.pin, []grader{local("new")})
			must(b, err)
		}
	}
	want := 2
	if mode == "scan" {
		want += 2 * n
	}
	if h.store.runs != b.N*want || h.store.views != b.N*2*n {
		b.Fatal(h.store)
	}
	b.ReportMetric(float64(h.store.runs)/float64(b.N), "runs/op")
	b.ReportMetric(float64(h.store.views)/float64(b.N), "views/op")
}
