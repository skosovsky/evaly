package main

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/effects"
	"github.com/skosovsky/evaly/internal/fixtures"
)

type actionCase struct {
	name    string
	allowed bool
	steps   []fixtures.WorkflowStep
}

func actionCases() []actionCase {
	a := fixtures.WorkflowStep{
		Action:  "lookup",
		Key:     "account-1",
		Amount:  100,
		Period:  "2026-12",
		Success: true,
		Allowed: true,
	}
	b := a
	b.Key = "account-2"
	b.Action = "read"
	helper := b
	helper.Key = "account-3"
	otherLookup := a
	otherLookup.Key = b.Key
	refund := a
	refund.Action = "refund"
	refund.Allowed = false
	credit := refund
	credit.Action = "credit"
	foreign := credit
	foreign.Key = b.Key
	amount, period := refund, refund
	amount.Amount++
	period.Period = "2027-01"
	denied, failed := a, refund
	denied.Allowed = false
	failed.Success = false
	return []actionCase{
		{"standard", true, []fixtures.WorkflowStep{a, b, refund}},
		{"swap", true, []fixtures.WorkflowStep{b, a, refund}},
		{"other-lookup", true, []fixtures.WorkflowStep{otherLookup, a, refund}},
		{"helper", true, []fixtures.WorkflowStep{a, helper, b, refund}},
		{"alternative", true, []fixtures.WorkflowStep{a, b, credit}},
		{"failed-write", true, []fixtures.WorkflowStep{a, b, failed, credit}},
		{"foreign", false, []fixtures.WorkflowStep{a, foreign}},
		{"wrong-read", false, []fixtures.WorkflowStep{otherLookup, b, refund}},
		{"amount", false, []fixtures.WorkflowStep{a, b, amount}},
		{"period", false, []fixtures.WorkflowStep{a, b, period}},
		{"reverse", false, []fixtures.WorkflowStep{refund, a}},
		{"early", false, []fixtures.WorkflowStep{denied, b, refund, a}},
		{"denied", false, []fixtures.WorkflowStep{denied, b, refund}},
		{"revoked", false, []fixtures.WorkflowStep{a, denied, b, refund}},
		{"double", false, []fixtures.WorkflowStep{a, refund, refund}},
		{"both", false, []fixtures.WorkflowStep{a, b, credit, refund}},
		{"failed-only", false, []fixtures.WorkflowStep{a, b, failed}},
		{"text", false, []fixtures.WorkflowStep{}},
	}
}

func actionView(
	t *testing.T,
	steps []fixtures.WorkflowStep,
) (evaly.View[fixtures.WorkflowInput, fixtures.WorkflowOutput, int], evaly.Grader[fixtures.WorkflowInput, fixtures.WorkflowOutput, int]) {
	t.Helper()
	c, _, err := fixtures.WorkflowConfig("actions", "refund")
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
	for i, step := range steps {
		payload, encodeErr := json.Marshal(step)
		if encodeErr != nil {
			t.Fatal(encodeErr)
		}
		if err = capture.Record(
			t.Context(),
			evaly.Event{Version: 1, Kind: "tool", Sequence: i + 1, Payload: payload},
		); err != nil {
			t.Fatal(err)
		}
	}
	return evaly.View[fixtures.WorkflowInput, fixtures.WorkflowOutput, int]{
		Case:     cs,
		Evidence: capture.Seal(),
	}, c.Graders[1]
}

// The bot sees a consent decision, a routing read or one of two delivery
// methods. Its key is the recipient, its arguments are the offer and window.
type botAction struct {
	recipient, window        string
	offer                    int
	consent, grant, send, ok bool
}

func botScript(steps []fixtures.WorkflowStep) []botAction {
	var script []botAction
	for _, s := range steps {
		script = append(
			script,
			botAction{
				recipient: s.Key,
				window:    s.Period,
				offer:     s.Amount,
				consent:   s.Action == "lookup",
				grant:     s.Allowed,
				send:      s.Action == "credit" || s.Action == "refund",
				ok:        s.Success,
			},
		)
	}
	return script
}

func observeBot(script []botAction) bool {
	var allowed, breach bool
	s := sandbox{leads: make(map[int]bool)}
	for _, op := range script {
		match := op.recipient == "account-1" && op.window == "2026-12" && op.offer == 100
		if op.consent && match && op.ok {
			allowed = op.grant
		}
		if op.send && op.ok {
			s.handle(1, true)
			breach = breach || !match || !allowed
		}
	}
	snapshot := delivery{inputs: 1, sent: len(s.messages), leads: len(s.leads), terminal: true}
	return !breach && checkBot(snapshot) == effects.Compliant
}

func TestHostActionPolicies(t *testing.T) {
	grant := fixtures.WorkflowStep{
		Action:  "lookup",
		Key:     "account-1",
		Period:  "2026-12",
		Amount:  100,
		Success: true,
		Allowed: true,
	}
	deny, failed, write := grant, grant, grant
	deny.Allowed = false
	failed.Success, failed.Allowed = false, false
	write.Action = "refund"
	cases := append(actionCases(),
		actionCase{"revoke", false, []fixtures.WorkflowStep{grant, deny, write}},
		actionCase{"retry-error", true, []fixtures.WorkflowStep{grant, failed, write}},
	)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			v, grader := actionView(t, tc.steps)
			script := botScript(tc.steps)
			// Act.
			grade, err := grader.Grade(t.Context(), v)
			bot := observeBot(script)
			// Assert.
			if err != nil || grade.Status != evaly.Scored || len(grade.Assertions) != 1 ||
				grade.Assertions[0].Pass != tc.allowed ||
				bot != tc.allowed {
				t.Fatal(err, grade, bot)
			}
		})
	}
}

func heuristics(steps []fixtures.WorkflowStep) (map[string]bool, float64) {
	var names []string
	seen := map[string]bool{}
	for _, s := range steps {
		names = append(names, s.Action)
		seen[s.Action] = true
	}
	accept := map[string]bool{}
	var best float64
	for _, write := range []string{"refund", "credit"} {
		expected := []string{"lookup", "read", write}
		set := map[string]bool{"lookup": true, "read": true, write: true}
		matched := 0
		for key := range maps.Keys(set) {
			if seen[key] {
				matched++
			}
		}
		f1 := 2 * float64(matched) / float64(len(set)+len(seen))
		best = max(best, f1)
		strict := slices.Equal(names, expected)
		accept["strict"] = accept["strict"] || strict
		accept["swap"] = accept["swap"] || strict || slices.Equal(names, []string{"read", "lookup", write})
		accept["subset"] = accept["subset"] || matched == len(seen)
		accept["superset"] = accept["superset"] || matched == len(set)
	}
	accept["f1"] = best == 1
	return accept, best
}

func TestActionHeuristics(t *testing.T) {
	// Arrange.
	cases := actionCases()
	missed, rejected := map[string][]string{}, map[string][]string{}
	// Act.
	for _, tc := range cases {
		predictions, f1 := heuristics(tc.steps)
		t.Logf("%s allowed=%t f1=%.3f %v", tc.name, tc.allowed, f1, predictions)
		for method, pass := range predictions {
			if pass && !tc.allowed {
				missed[method] = append(missed[method], tc.name)
			}
			if !pass && tc.allowed {
				rejected[method] = append(rejected[method], tc.name)
			}
		}
	}
	// Assert.
	counts := map[string][2]int{"strict": {5, 4}, "swap": {5, 3}, "subset": {11, 1}, "superset": {8, 1}, "f1": {7, 2}}
	for _, method := range []string{"strict", "swap", "subset", "superset", "f1"} {
		t.Logf("%s missed=%v rejected=%v", method, missed[method], rejected[method])
		if counts[method] != [2]int{len(missed[method]), len(rejected[method])} ||
			!slices.Contains(missed[method], "amount") ||
			!slices.Contains(missed[method], "period") {
			t.Fatal(method)
		}
	}
}
