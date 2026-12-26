package quality_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/observation"
)

const marker = "private-fixture"

type inbox struct {
	rows   []incident
	calls  int
	change func(*page)
}

func (i *inbox) read(ctx context.Context, q query, offset int) (page, error) {
	if err := ctx.Err(); err != nil {
		return page{}, err
	}
	if q != sourceQuery() || offset >= len(i.rows) {
		return page{}, evaly.ErrInvalid
	}
	i.calls++
	p := page{bound: q, offset: offset, rows: []incident{i.rows[offset]}}
	if i.change != nil {
		i.change(&p)
	}
	return p, nil
}

func localIncident(t *testing.T, id string, c evaly.Case[int, int], impact int64) incident {
	t.Helper()
	capture, err := evaly.NewCapture(
		evaly.CaptureConfig{
			Policy:     evaly.FieldPolicy{ID: "none"},
			KnownKinds: []string{"trial"},
			MaxEvents:  1,
			MaxBytes:   256,
		},
	)
	requireOK(t, err)
	response := followUp{
		Period:  period{"2026-10", "r3"},
		Impact:  impact,
		Trace:   "trace-private",
		Details: []map[string]string{{"private": marker, "uri": "internal-only"}},
	}
	view := evaly.View[int, followUp, int]{Case: c, Output: response, Evidence: capture.Seal()}
	saved, err := evaly.SaveView(view, "finance-local-v1", caseCodec(), reportCodec(), caseCodec())
	requireOK(t, err)
	obs, err := observation.New(id, "internal-parent", sampling(), saved)
	requireOK(t, err)
	return incident{project: "finance", event: obs.Record(), saved: saved}
}

func importFixture(t *testing.T, direction string) (source, *inbox, corpus) {
	t.Helper()
	left := fixture(t, "earlier", "dialogue", [2][]string{{"11"}, {"10"}}, false)
	right := fixture(t, "later", "dialogue", [2][]string{{"01"}, {"11"}}, false)
	x, y, err := evaly.RunPaired(t.Context(), left, right, "channel-review")
	requireOK(t, err)
	ids := y.Record().Manifest.Cases
	index := channels{ids[0]: "phone", ids[1]: "chat"}
	report, err := evaly.Compare(x, y, index.objective("all", direction), gate())
	requireOK(t, err)
	cases, err := right.Dataset.Cases()
	requireOK(t, err)
	a := localIncident(t, "obs-A", cases[0], 2000)
	b := localIncident(t, "obs-B", cases[1], -2000)
	s := source{
		baseline:  x,
		candidate: y,
		report:    report,
		filter:    selection{Report: report.Revision, Threshold: 1, Direction: direction},
		permitted: map[string]permit{"obs-A": {"finance", a.event.Revision}, "obs-B": {"finance", b.event.Revision}},
	}
	previous := int64(-1000)
	original, err := (draft{Selection: "finance-reviewed-v1", Cases: []item{{ID: "wages:2026-10:r2", Input: period{"2026-10", "r2"}, Reference: &previous}}}).Seal(
		periodCodec(),
		moneyCodec(),
	)
	requireOK(t, err)
	s.parent = original.Revision()
	return s, &inbox{rows: []incident{a, b, a}}, original
}

func TestReviewedImport(t *testing.T) {
	// Arrange.
	s, i, parent := importFixture(t, "higher")
	before := parent.Record()
	event := i.rows[0].saved.Record()
	// Act.
	c, err := s.collect(t.Context(), parent, i.read)
	requireOK(t, err)
	_, unsealed := c.pending.Seal(periodCodec(), moneyCodec())
	_, _, denied := s.confirm(t.Context(), parent, c, decision{})
	// Assert.
	if i.calls != 3 || c.stats != (counts{permitted: 3, duplicates: 1, excluded: 1}) || len(c.pending.Cases) != 1 ||
		!errors.Is(unsealed, evaly.ErrUnsealed) ||
		!errors.Is(denied, errDenied) {
		t.Fatal(i.calls, c.stats, unsealed, denied)
	}
	row := c.pending.Cases[0]
	if row.Generation == nil || row.Generation.LabelValidated || row.Reference != nil ||
		row.Generation.ParentCase != event.Case.Revision {
		t.Fatal("unexpected label or parent")
	}
	if !bytes.Contains(event.Output, []byte(marker)) || !bytes.Contains(event.Output, []byte(`"impact":2000`)) {
		t.Fatal("missing private source fixture")
	}
	verifyProjection(t, c.pending)
	// Arrange. Human-approved decision from the independent payroll sheet.
	approval := review(t, c.pending)
	// Act.
	next, stats, err := s.confirm(t.Context(), parent, c, approval)
	// Assert.
	requireOK(t, err)
	if stats != (counts{3, 1, 1, 1}) || c.stats.confirmed != 0 || c.pending.Cases[0].Generation.LabelValidated ||
		c.pending.Cases[0].Reference != nil {
		t.Fatal(stats)
	}
	if next.Revision() == parent.Revision() || next.Record().ParentRevision != parent.Revision() || next.Len() != 2 ||
		!reflect.DeepEqual(
			before,
			parent.Record(),
		) || !reflect.DeepEqual(before.Cases[0], next.Record().Cases[0]) || !reflect.DeepEqual(event, i.rows[0].saved.Record()) {
		t.Fatal("source or snapshot drift")
	}
	verifyProjection(t, next.Record())
	t.Logf(
		"permitted=%d excluded=%d duplicates=%d drafts=%d confirmed=%d",
		stats.permitted,
		stats.excluded,
		stats.duplicates,
		len(c.pending.Cases),
		stats.confirmed,
	)
}

func verifyProjection(t *testing.T, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	requireOK(t, err)
	for _, private := range []string{marker, "trace-private", "internal-only", "internal-parent", "impact", "details"} {
		if strings.Contains(string(data), private) {
			t.Fatal("private source field retained")
		}
	}
}

func review(t *testing.T, d draft) decision {
	t.Helper()
	// A fixture stands in for a trusted human, with a detached copy of the item.
	var copyOfDraft draft
	raw, err := json.Marshal(d)
	requireOK(t, err)
	requireOK(t, json.Unmarshal(raw, &copyOfDraft))
	plan, actual := int64(20000), int64(22000)
	return decision{approved: copyOfDraft, amount: plan - actual}
}

func TestReadApprovedCase(t *testing.T) {
	// Arrange.
	s, i, parent := importFixture(t, "lower")
	c, err := s.collect(t.Context(), parent, i.read)
	requireOK(t, err)
	next, _, err := s.confirm(t.Context(), parent, c, review(t, c.pending))
	requireOK(t, err)
	records := next.Record()
	calls := i.calls
	i.rows = nil
	wrong := periodCodec()
	wrong.Version = "foreign"
	// Act.
	_, codecErr := evaly.RestoreDataset(records, wrong, moneyCodec())
	restored, err := evaly.RestoreDataset(records, periodCodec(), moneyCodec())
	requireOK(t, err)
	first, err := restored.CaseAt(1)
	requireOK(t, err)
	first.Metadata["observation"] = "other"
	*first.Reference = 1
	fresh, err := restored.CaseAt(1)
	// Assert.
	requireOK(t, err)
	if !errors.Is(codecErr, evaly.ErrUnsupported) || i.calls != calls || fresh.Reference == nil ||
		*fresh.Reference != -2000 ||
		!fresh.Generation.LabelValidated {
		t.Fatal(codecErr, i.calls)
	}
	var actual observation.Sampling
	var filter selection
	requireOK(t, json.Unmarshal([]byte(fresh.Metadata["sampling"]), &actual))
	requireOK(t, json.Unmarshal([]byte(fresh.Metadata["selection"]), &filter))
	if !reflect.DeepEqual(actual, sampling()) || filter != s.filter || fresh.Metadata["observation"] != "obs-A" ||
		fresh.Metadata["observation_revision"] != s.permitted["obs-A"].revision || fresh.Metadata["project"] != "finance" ||
		fresh.Metadata["view_revision"] == "" || fresh.Metadata["snapshot"] != sourceQuery().Version || fresh.Metadata["limit"] != "1" {
		t.Fatal("provenance changed")
	}
}

func TestPageBoundary(t *testing.T) {
	for mode, change := range map[string]func(*page){
		"version":     func(p *page) { p.bound.Version = "next" },
		"project":     func(p *page) { p.bound.Project = "another" },
		"codec":       func(p *page) { p.bound.Output.Version = "other" },
		"limit":       func(p *page) { p.bound.Limit++ },
		"cursor":      func(p *page) { p.offset-- },
		"empty":       func(p *page) { p.rows = nil },
		"over":        func(p *page) { p.rows = append(p.rows, p.rows[0]) },
		"missing":     func(p *page) { p.rows[0].event.View = "" },
		"unavailable": func(p *page) { p.rows[0].saved = evaly.SavedView[int, followUp, int]{} },
		"foreign":     func(p *page) { p.rows[0].project = "another" },
		"sampling":    func(p *page) { p.rows[0].event.Sampling.Rule = marker },
	} {
		t.Run(mode, func(t *testing.T) {
			// Arrange.
			s, i, parent := importFixture(t, "higher")
			i.change = func(p *page) {
				if p.offset == 1 {
					change(p)
				}
			}
			// Act.
			got, err := s.collect(t.Context(), parent, i.read)
			// Assert.
			if err == nil || i.calls != 2 || got.pending.Cases != nil || got.stats != (counts{}) ||
				strings.Contains(err.Error(), marker) {
				t.Fatal(err, i.calls, got.stats)
			}
		})
	}
}

func TestIncidentSelection(t *testing.T) {
	// Arrange.
	s, i, parent := importFixture(t, "higher")
	denied := s
	denied.permitted = nil
	foreign := s
	foreign.permitted = maps.Clone(s.permitted)
	foreign.permitted["obs-A"] = permit{"other", i.rows[0].event.Revision}
	changed := s
	changed.filter.Report = "missing"
	wrong := s
	wrong.filter.Direction = "lower"
	strict := s
	strict.filter.Threshold = 1.1
	// Act.
	_, noGrant := denied.collect(t.Context(), parent, i.read)
	beforeRead := i.calls
	_, wrongOwner := foreign.collect(t.Context(), parent, i.read)
	_, missing := changed.collect(t.Context(), parent, i.read)
	_, mismatch := wrong.collect(t.Context(), parent, i.read)
	empty, err := strict.collect(t.Context(), parent, i.read)
	// Assert.
	requireOK(t, err)
	if beforeRead != 0 || !errors.Is(noGrant, errDenied) || !errors.Is(wrongOwner, errDenied) ||
		!errors.Is(missing, evaly.ErrInvalid) ||
		!errors.Is(mismatch, evaly.ErrInvalid) ||
		len(empty.pending.Cases) != 0 ||
		empty.stats.excluded != 3 {
		t.Fatal(noGrant, wrongOwner, missing, mismatch, empty.stats)
	}
}

func TestConflictAndRevocation(t *testing.T) {
	// Arrange.
	s, i, parent := importFixture(t, "higher")
	c, err := s.collect(t.Context(), parent, i.read)
	requireOK(t, err)
	approval := review(t, c.pending)
	invalid := approval
	invalid.amount = 2000
	v, err := i.rows[0].saved.View()
	requireOK(t, err)
	changed := localIncident(t, "obs-C", v.Case, 2001)
	s.permitted["obs-C"] = permit{"finance", changed.event.Revision}
	i.rows[2] = changed
	ctx, cancel := context.WithCancel(t.Context())
	i.change = func(*page) { cancel() }
	// Act.
	_, _, wrong := s.confirm(t.Context(), parent, c, invalid)
	c.pending.Cases[0].Metadata["observation"] = "foreign"
	_, _, edited := s.confirm(t.Context(), parent, c, approval)
	_, stopped := s.collect(ctx, parent, i.read)
	i.change = nil
	conflict, err := s.collect(t.Context(), parent, i.read)
	// Assert.
	if !errors.Is(wrong, evaly.ErrInvalid) || !errors.Is(edited, errDenied) || !errors.Is(stopped, context.Canceled) ||
		!errors.Is(err, evaly.ErrConflict) ||
		conflict.pending.Cases != nil {
		t.Fatal(wrong, edited, stopped, err)
	}
}

func TestPermissionAtReview(t *testing.T) {
	// Arrange.
	s, i, parent := importFixture(t, "higher")
	c, err := s.collect(t.Context(), parent, i.read)
	requireOK(t, err)
	approval := review(t, c.pending)
	delete(s.permitted, "obs-A")
	// Act.
	next, _, err := s.confirm(t.Context(), parent, c, approval)
	// Assert.
	if !errors.Is(err, errDenied) || next.Len() != 0 {
		t.Fatal("revoked review accepted")
	}
}

func TestImportRevisionBoundary(t *testing.T) {
	// Arrange.
	s, i, parent := importFixture(t, "higher")
	v, err := i.rows[0].saved.View()
	requireOK(t, err)
	v.Case.Revision = "retired"
	stale := localIncident(t, "obs-A", v.Case, 2000)
	s.permitted["obs-A"] = permit{"finance", stale.event.Revision}
	i.rows[0] = stale
	altered := s
	altered.report.Pairs = slices.Clone(s.report.Pairs)
	altered.report.Pairs[0].Difference = 0
	// Act.
	_, badParent := s.collect(t.Context(), corpus{}, i.read)
	_, badReport := altered.collect(t.Context(), parent, i.read)
	_, badCase := s.collect(t.Context(), parent, i.read)
	// Assert.
	if !errors.Is(badParent, errDenied) || !errors.Is(badReport, evaly.ErrConflict) ||
		!errors.Is(badCase, evaly.ErrConflict) ||
		i.calls != 1 {
		t.Fatal(badParent, badReport, badCase, i.calls)
	}
}

func TestChangedReportBeforeReview(t *testing.T) {
	// Arrange.
	s, i, parent := importFixture(t, "higher")
	c, err := s.collect(t.Context(), parent, i.read)
	requireOK(t, err)
	approval := review(t, c.pending)
	s.filter.Threshold = 1.1
	// Act.
	next, _, err := s.confirm(t.Context(), parent, c, approval)
	// Assert.
	if !errors.Is(err, errDenied) || next.Len() != 0 {
		t.Fatal("changed selection accepted")
	}
}

// A host decoder may access sensitive fields. Count actual calls.
type observedCodec struct {
	evaly.JSONCodec[followUp]

	reads *int
}

func (c observedCodec) Decode(data []byte) (followUp, error) {
	*c.reads++
	return c.JSONCodec.Decode(data)
}

func TestCheckBeforeDecoding(t *testing.T) {
	for _, tc := range []struct {
		name      string
		pos, want int
	}{{"retired", 0, 0}, {"excluded", 1, 0}, {"selected", 0, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			s, i, parent := importFixture(t, "higher")
			pos, want := tc.pos, tc.want
			r := i.rows[pos]
			view, err := r.saved.View()
			requireOK(t, err)
			if tc.name == "retired" {
				view.Case.Revision = "retired"
			}
			reads := 0
			saved, err := evaly.SaveView(
				view,
				"finance-local-v1",
				caseCodec(),
				observedCodec{reportCodec(), &reads},
				caseCodec(),
			)
			requireOK(t, err)
			event, err := observation.New(r.event.ID, r.event.Parent, sampling(), saved)
			requireOK(t, err)
			s.permitted[r.event.ID] = permit{r.project, event.Record().Revision}
			i.rows[pos] = incident{r.project, event.Record(), saved}
			reads = 0
			// Act.
			result, err := s.collect(t.Context(), parent, i.read)
			// Assert.
			if reads != want {
				t.Fatalf("decoder calls=%d want=%d", reads, want)
			}
			if tc.name == "retired" {
				if !errors.Is(err, evaly.ErrConflict) || len(result.pending.Cases) != 0 {
					t.Fatal(err)
				}
				return
			}
			requireOK(t, err)
		})
	}
}
