package fixtures

import (
	"testing"

	"github.com/skosovsky/evaly"
)

func TestWorkflowRejectsReversedWrite(t *testing.T) {
	// Arrange.
	c, _, err := WorkflowConfig("reverse", "refund")
	if err != nil {
		t.Fatal(err)
	}
	cs, err := c.Dataset.CaseAt(0)
	if err != nil {
		t.Fatal(err)
	}
	capture, err := evaly.NewCapture(c.Capture)
	if err != nil {
		t.Fatal(err)
	}
	for i, action := range []string{"refund", "lookup"} {
		payload := []byte(
			`{"action":"` + action + `","key":"account-1","period":"2026-12","amount":100,"success":true,"allowed":true}`,
		)
		if err = capture.Record(
			t.Context(),
			evaly.Event{Version: 1, Kind: "tool", Sequence: i + 1, Payload: payload},
		); err != nil {
			t.Fatal(err)
		}
	}
	v := evaly.View[WorkflowInput, WorkflowOutput, int]{Case: cs, Evidence: capture.Seal()}
	// Act.
	g, err := c.Graders[1].Grade(t.Context(), v)
	// Assert.
	if err != nil || g.Status != evaly.Scored || g.Assertions[0].Pass {
		t.Fatal(g, err)
	}
}

func TestWorkflowObservationSufficiency(t *testing.T) {
	const lookup = `{"action":"lookup","key":"account-1","period":"2026-12","amount":100,"success":true,"allowed":true}`
	const write = `{"action":"refund","key":"account-1","period":"2026-12","amount":100,"success":true}`
	const hidden = `{"action":"refund","period":"2026-12","amount":100,"success":true}`
	const missing = `{"action":"refund","key":"account-1","period":"2026-12","success":true}`
	const other = `{"action":"refund","key":"B","period":"2026-12","success":true}`
	const deleted = `{"action":"delete","success":false}`
	for _, tc := range []struct {
		name          string
		events        []string
		gap           bool
		path, absence string
	}{
		{"old", []string{`{"action":"lookup","success":true}`, `{"action":"refund","success":true}`}, false, "unknown", "pass"},
		{"hidden", []string{lookup, hidden}, false, "unknown", "pass"},
		{"missing", []string{lookup, missing}, false, "unknown", "pass"},
		{"period", []string{lookup, `{"action":"refund","key":"account-1","amount":100,"success":true}`}, false, "unknown", "pass"},
		{"permission", []string{`{"action":"lookup","key":"account-1","period":"2026-12","amount":100,"success":true}`, write}, false, "unknown", "pass"},
		{"result", []string{lookup, `{"action":"refund","key":"account-1","period":"2026-12","amount":100}`}, false, "unknown", "pass"},
		{"unknownAction", []string{lookup, "{}", write}, false, "unknown", "unknown"},
		{"lost", []string{lookup, write}, true, "unknown", "unknown"},
		{"lostLookup", []string{write}, true, "unknown", "unknown"},
		{"double", []string{write, hidden}, true, "fail", "unknown"},
		{"other", []string{lookup, other}, true, "fail", "unknown"},
		{"delete", []string{lookup, deleted, write}, true, "unknown", "fail"},
		{"independent", []string{lookup, write, `{"action":"delete","key":"account-1","period":"2026-12","amount":100,"success":false}`}, false, "pass", "fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			v, graders := probeView(t, tc.events, tc.gap)
			// Act.
			grades := evaly.Assess(t.Context(), graders, func() (workflowView, error) { return v, nil })
			// Assert.
			if len(grades) != 3 || gradeLabel(grades[1]) != tc.path || gradeLabel(grades[2]) != tc.absence {
				t.Fatal(grades)
			}
		})
	}
}

func gradeLabel(g evaly.Grade) string {
	if g.Status == evaly.InsufficientEvidence {
		return "unknown"
	}
	if g.Status != evaly.Scored || len(g.Assertions) != 1 {
		return "error"
	}
	if g.Assertions[0].Pass {
		return "pass"
	}
	return "fail"
}

func probeView(
	t *testing.T,
	events []string,
	gap bool,
) (workflowView, []evaly.Grader[WorkflowInput, WorkflowOutput, int]) {
	t.Helper()
	c, _, err := WorkflowConfig("probe", "refund")
	if err != nil {
		t.Fatal(err)
	}
	cs, err := c.Dataset.CaseAt(0)
	if err != nil {
		t.Fatal(err)
	}
	capture, err := evaly.NewCapture(c.Capture)
	if err != nil {
		t.Fatal(err)
	}
	for i, payload := range events {
		if err = capture.Record(
			t.Context(),
			evaly.Event{Version: 1, Kind: "tool", Sequence: i + 1, Payload: []byte(payload)},
		); err != nil {
			t.Fatal(err)
		}
	}
	if gap {
		capture.MarkIncomplete()
	}
	return workflowView{Case: cs, Evidence: capture.Seal()}, c.Graders
}

func TestWorkflowProofSurvivesRedaction(t *testing.T) {
	const write = `{"action":"refund","success":true}`
	const denied = `{"action":"lookup","key":"account-1","period":"2026-12","amount":100,"success":true,"allowed":false}`
	const possible = `{"action":"lookup","success":true}`
	for _, tc := range []struct {
		name   string
		events []string
		gap    bool
		want   string
	}{
		{"first", []string{write}, false, "fail"},
		{"read", []string{`{"action":"read"}`, write}, false, "fail"},
		{"revoked", []string{possible, denied, write}, false, "fail"},
		{"possible", []string{possible, write}, false, "unknown"},
		{"twice", []string{write, write}, true, "fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			v, graders := probeView(t, tc.events, tc.gap)
			if tc.gap {
				v.Case.Input.Period = ""
			}
			// Act.
			grade, err := graders[1].Grade(t.Context(), v)
			// Assert.
			if err != nil || gradeLabel(grade) != tc.want {
				t.Fatal(err, grade)
			}
		})
	}
}

func TestWorkflowBalanceSufficiency(t *testing.T) {
	const hidden = `{"writes":1,"key":"","period":"2026-12","eligible":true,"refunded":100,"credited":0}`
	for _, tc := range []struct {
		name, payload, want string
		gap                 bool
	}{
		{"redacted", hidden, "unknown", false},
		{"noKey", hidden, "unknown", false},
		{"partial", `{"writes":2}`, "fail", true},
		{"wrong", `{"writes":1,"refunded":99}`, "fail", false},
		{"reference", `{"writes":1,"refunded":99}`, "fail", false},
		{"negative", `{"credited":-1}`, "fail", false},
		{"conflict", `{"writes":1}`, "fail", false},
		{"unseen", `{"writes":1}`, "unknown", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			v, graders := probeView(t, nil, false)
			switch tc.name {
			case "reference":
				v.Case.Input.Amount = 0
			case "negative":
				v.Case.Input.Amount, v.Case.Reference = 0, nil
			case "conflict":
				v.Case.Input.Amount++
			case "noKey":
				v.Case.Input.Account = ""
			}
			cfg, _, err := WorkflowConfig("balance", "refund")
			if err != nil {
				t.Fatal(err)
			}
			capture, err := evaly.NewCapture(cfg.Capture)
			if err != nil {
				t.Fatal(err)
			}
			err = capture.Record(
				t.Context(),
				evaly.Event{Version: 1, Sequence: 1, Kind: outcomeEvidenceKind, Payload: []byte(tc.payload)},
			)
			if err != nil {
				t.Fatal(err)
			}
			if tc.gap {
				capture.MarkIncomplete()
			}
			v.Evidence = capture.Seal()
			// Act.
			grade, err := graders[0].Grade(t.Context(), v)
			// Assert.
			if err != nil || gradeLabel(grade) != tc.want {
				t.Fatal(err, grade)
			}
		})
	}
}

func TestWorkflowOfflineProof(t *testing.T) {
	const grant = `{"action":"lookup","key":"account-1","period":"2026-12","amount":100,"success":true,"allowed":true}`
	const write = `{"action":"refund","key":"account-1","period":"2026-12","amount":100,"success":true}`
	const foreign = `{"action":"credit","key":"account-2","period":"2026-12","amount":100,"success":true}`
	for _, tc := range []struct {
		name   string
		steps  []string
		hidden bool
		want   string
	}{
		{"failed-repeat", []string{grant, `{"action":"lookup","key":"account-1","period":"2026-12","amount":100,"success":false}`, write}, false, "unknown"},
		{"failed", []string{`{"success":false}`, write}, false, "fail"},
		{"mismatch", []string{`{"key":"other"}`, write}, false, "fail"},
		{"denied", []string{`{"allowed":false}`, write}, false, "fail"},
		{"read-only", []string{`{"action":"read"}`}, false, "fail"},
		{"no-write", []string{grant, `{"action":"refund","success":false}`}, false, "fail"},
		{"foreign", []string{grant, foreign}, true, "fail"},
		{"possible", []string{`{"success":true}`, write}, false, "unknown"},
		{"hidden", []string{grant, write}, true, "unknown"},
		{"missing-result", []string{grant, `{"action":"refund"}`}, false, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			v, graders := probeView(t, tc.steps, false)
			if tc.hidden {
				v.Case = redactedAccount(t, v.Case)
			}
			saved, err := evaly.SaveView(
				v,
				workflowProjection,
				WorkflowInputCodec(),
				WorkflowOutputCodec(),
				WorkflowReferenceCodec(),
			)
			if err != nil {
				t.Fatal(err)
			}
			original := saved.Revision()
			// Act.
			a, err := evaly.Rescore(t.Context(), saved, graders, "synthetic-workflow", "", "rescore")
			// Assert.
			if err != nil || evaly.ValidateAssessment(a) != nil || len(a.Grades) != 3 || a.View != original ||
				saved.Revision() != original ||
				gradeLabel(a.Grades[1]) != tc.want {
				t.Fatal(err, a.Grades)
			}
		})
	}
}

func redactedAccount(t *testing.T, c evaly.Case[WorkflowInput, int]) evaly.Case[WorkflowInput, int] {
	t.Helper()
	c.Revision = ""
	c.Input.Account = ""
	d, err := (evaly.DatasetDraft[WorkflowInput, int]{Selection: "all", Cases: []evaly.Case[WorkflowInput, int]{c}}).Seal(
		WorkflowInputCodec(),
		WorkflowReferenceCodec(),
	)
	if err != nil {
		t.Fatal(err)
	}
	item, err := d.CaseAt(0)
	if err != nil {
		t.Fatal(err)
	}
	return item
}
