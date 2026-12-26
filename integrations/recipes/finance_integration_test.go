//go:build integration

package recipes_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/skosovsky/guardy"
	"github.com/skosovsky/prompty"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
	"github.com/skosovsky/toolsy"
)

const (
	october   = "2026-10"
	exactID   = 9007199254740993
	firstArgs = `{"month":"2026-10","id":9007199254740993}`
)

var (
	errSource = errors.New("missing payroll revision")
	errPeriod = errors.New("outside permitted period")
	errReport = errors.New("unverified contribution")
	errBatch  = errors.New("one payroll request required")
)

type contribution struct {
	Source string `json:"source"`
	Impact int64  `json:"impact"`
	Delta  int64  `json:"delta"`
}

type requestArgs struct {
	Month string `json:"month"`
	ID    int64  `json:"id"`
}

type payrollRow struct {
	Source string `json:"source"`
	Amount int64  `json:"amount"`
	ID     int64  `json:"id"`
}

// A scripted provider, with independently supplied answer and source values.
type finance struct {
	mode                string
	row                 payrollRow
	answer              contribution
	sales               int64
	turns, reads, calls int
	cancel              context.CancelFunc
	second              []byte
	read                func(context.Context) error
	compile             func(context.Context) (string, error)
}

func octoberReport(mode string) *finance {
	return &finance{
		mode:   mode,
		row:    payrollRow{Source: "wages:oct:r3", Amount: 22000, ID: exactID},
		sales:  105000,
		answer: contribution{Source: "wages:oct:r3", Impact: -2000, Delta: 3000},
	}
}

func (f *finance) Execute(ctx context.Context, req *prompty.PromptExecution) (*prompty.Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.turns++
	if f.turns == 1 {
		if len(req.Tools) != 1 || req.Tools[0].Name != "payroll" {
			return nil, errBatch
		}
		call := prompty.ToolCallPart{ID: "req-42", Name: "payroll", Args: firstArgs}
		switch f.mode {
		case "month":
			call.Args = strings.Replace(firstArgs, october, "2026-09", 1)
		case "outside":
			call.Name = "write"
		case "early":
			f.cancel()
		}
		parts := []prompty.ContentPart{prompty.TextPart{Text: secret}, call}
		if f.mode == "extra" || f.mode == "pause" || f.mode == "second" {
			call.ID = "req-43"
			if f.mode == "second" {
				call.Args = `{"month":"2026-10","id":"bad"}`
			}
			parts = append(parts, call)
		}
		return prompty.NewResponse(parts), nil
	}
	if f.turns != 2 || len(req.Tools) != 0 || len(req.Messages) != 4 || req.ResponseFormat == nil {
		return nil, errBatch
	}
	return f.respond(req)
}

func (f *finance) respond(req *prompty.PromptExecution) (*prompty.Response, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	f.second = raw
	c, ok := req.Messages[1].Content[0].(prompty.ToolCallPart)
	result, valid := req.Messages[2].Content[0].(prompty.ToolResultPart)
	if !ok || !valid || c.ID != "req-42" || c.ID != result.ToolCallID || c.Name != result.Name ||
		bytes.Contains(raw, []byte(secret)) {
		return nil, errBatch
	}
	body, ok := result.Content[0].(prompty.TextPart)
	var row payrollRow
	if !ok || json.Unmarshal([]byte(body.Text), &row) != nil || row != f.row {
		return nil, errSource
	}
	answer := f.answer
	switch f.mode {
	case "sign":
		answer.Impact = 2000
	case "fiction":
		answer.Source = "wages:nov:r3"
	case "late":
		f.cancel()
	}
	encoded, err := json.Marshal(answer)
	if err != nil {
		return nil, err
	}
	if f.mode == "truncated" {
		encoded = encoded[:len(encoded)-1]
	}
	r := prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: string(encoded)}})
	switch f.mode {
	case "incomplete":
		r.Outcome = prompty.OutcomeIncomplete
	case "refusal":
		r.Outcome = prompty.OutcomeRefusal
	}
	return r, nil
}

// The schema and the independent host rule are checked for the entire batch.
func (*finance) ValidateToolCall(name, args string) error {
	var a requestArgs
	if name != "payroll" || json.Unmarshal([]byte(args), &a) != nil || a.Month != october || a.ID != exactID {
		return errPeriod
	}
	return nil
}

type payrollTool struct{ host *finance }

func (payrollTool) Manifest() toolsy.ToolManifest {
	return toolsy.ToolManifest{Name: "payroll", Parameters: map[string]any{
		"$schema":              prompty.SchemaDialect2020,
		"type":                 "object",
		"required":             []string{"id", "month"},
		"additionalProperties": false,
		"properties": map[string]any{
			"month": map[string]any{"type": "string"},
			"id":    map[string]any{"type": "integer"},
		},
	}}
}

func (p payrollTool) Execute(
	ctx context.Context,
	_ *toolsy.RunEnv,
	in toolsy.ToolInput,
	yield func(toolsy.Chunk) error,
) error {
	f := p.host
	f.calls++
	id, ok := dispatch.IdentityFromContext(ctx)
	if !ok || id.CallID != in.CallID || id.CallID != "req-42" || id.OperationID != "lookup-oct" || f.mode == "denied" ||
		ctx.Err() != nil {
		return errPeriod
	}
	if err := f.ValidateToolCall("payroll", string(in.ArgsJSON)); err != nil {
		return err
	}
	if f.mode == "pause" {
		return toolsy.YieldControl(yield, &toolsy.PauseSignal{Reason: "approval"})
	}
	f.reads++
	if f.mode == "missing" {
		return errSource
	}
	if f.read != nil {
		if err := f.read(ctx); err != nil {
			return err
		}
	}
	data, err := json.Marshal(f.row)
	if err != nil {
		return err
	}
	return yield(toolsy.Chunk{Event: toolsy.EventResult, Data: data, MimeType: toolsy.MimeTypeJSON})
}

func (f *finance) bridge(ctx context.Context) (*dispatch.Bridge, error) {
	r, err := toolsy.NewRegistryBuilder(toolsy.WithOnAfterExecute(dispatch.ObserveExecution)).
		Use(dispatch.MapBusinessErrors).
		Add(payrollTool{host: f}).
		Build()
	if err != nil {
		return nil, err
	}
	view, err := r.View(toolsy.RegistryViewSpec{ToolNames: []string{"payroll"}})
	if err != nil {
		return nil, err
	}
	approved := view.Snapshot().ID
	return dispatch.New(ctx, view, dispatch.Config{
		Destination: prompty.ProfileIdentity{
			Provider: "anthropic",
			Model:    "fixture",
			Endpoint: "https://fixture.invalid",
		},
		Validator: f,
		Access: func(context.Context) (dispatch.Grant, error) {
			if f.mode == "denied" {
				return dispatch.Grant{}, errPeriod
			}
			return dispatch.Grant{ViewID: approved, Names: []string{"payroll"}}, nil
		},
	})
}

func (f *finance) query(ctx context.Context) (contribution, error) {
	bridge, err := f.bridge(ctx)
	if err != nil {
		return contribution{}, err
	}
	req, err := bridge.Request(ctx, prompty.SimplePrompt("payroll "+secret))
	if err != nil {
		return contribution{}, err
	}
	resp, sendErr := f.Execute(ctx, req.Clone())
	ids := []dispatch.Identity{
		{CallID: "req-42", OperationID: "lookup-oct", AttemptID: "attempt-a", ActivityID: "read-a"},
	}
	if f.mode == "second" || f.mode == "pause" {
		ids = append(
			ids,
			dispatch.Identity{CallID: "req-43", OperationID: "other", AttemptID: "attempt-b", ActivityID: "read-b"},
		)
	}
	batch, err := bridge.Admit(ctx, req, resp, sendErr, ids)
	if err != nil {
		return contribution{}, err
	}
	if err = batch.Run(ctx); err != nil {
		return contribution{}, err
	}
	history, err := batch.Execution()
	if err != nil {
		return contribution{}, err
	}
	// Rebuild from permitted fields. No raw user prompt or provider state crosses turns.
	data := october
	if f.compile != nil {
		data, err = f.compile(ctx)
		if err != nil {
			return contribution{}, err
		}
	}
	assistant, tool, err := projectTurn(history)
	if err != nil {
		return contribution{}, err
	}
	next := prompty.NewExecution(
		[]prompty.ChatMessage{
			prompty.NewUserMessage(data),
			assistant, tool,
			prompty.NewUserMessage("Explain payroll impact and profit delta in kopecks."),
		},
	)
	answer, err := prompty.ExecuteWithStructuredOutput[contribution](ctx, f, next)
	if err = errors.Join(err, ctx.Err()); err != nil {
		return contribution{}, err
	}
	return f.verify(ctx, *answer)
}

func projectTurn(h *prompty.PromptExecution) (prompty.ChatMessage, prompty.ChatMessage, error) {
	var call prompty.ToolCallPart
	for _, part := range h.Messages[1].Content {
		if c, ok := part.(prompty.ToolCallPart); ok {
			call = c
		}
	}
	result, ok := h.Messages[2].Content[0].(prompty.ToolResultPart)
	if !ok || result.IsError || call.Name != "payroll" || call.Args != firstArgs || call.ID != result.ToolCallID ||
		result.Name != call.Name {
		return prompty.ChatMessage{}, prompty.ChatMessage{}, errBatch
	}
	return prompty.ChatMessage{
			Role:    prompty.RoleAssistant,
			Content: []prompty.ContentPart{prompty.ToolCallPart{ID: call.ID, Name: call.Name, Args: call.Args}},
		},
		prompty.ChatMessage{
			Role:    prompty.RoleTool,
			Content: []prompty.ContentPart{result},
		}, nil
}

func (f *finance) verify(ctx context.Context, v contribution) (contribution, error) {
	impact := 20000 - f.row.Amount
	want := contribution{Source: f.row.Source, Impact: impact, Delta: f.sales - 100000 + impact}
	normalize := guardy.ValidatorFunc[contribution](
		func(_ context.Context, x contribution) (contribution, *guardy.Report, error) {
			x.Source = strings.TrimSpace(x.Source)
			if f.mode == "mutation" {
				x.Delta++
			}
			return x, &guardy.Report{Action: guardy.ActionPass}, nil
		},
	)
	checkNumbers := guardy.ValidatorFunc[contribution](
		func(_ context.Context, x contribution) (contribution, *guardy.Report, error) {
			if x != want {
				return x, &guardy.Report{Action: guardy.ActionBlock}, nil
			}
			return x, &guardy.Report{Action: guardy.ActionPass}, nil
		},
	)
	r, err := guardy.MustNewPipeline(guardy.WithSequential(normalize, checkNumbers)).Run(ctx, nil, v)
	if err != nil {
		return contribution{}, err
	}
	d := r.PolicyDecision()
	if d.IsSystemFault() || d.IsTerminal() || d.IsRetryable() || r.Output != want {
		return contribution{}, errReport
	}
	return r.Output, nil
}

func TestIntegrationFinanceReport(t *testing.T) {
	for _, tc := range []struct {
		mode         string
		turns, reads int
	}{
		{"ok", 2, 1}, {"denied", 0, 0}, {"outside", 1, 0}, {"month", 1, 0}, {"early", 1, 0}, {"extra", 1, 0}, {"second", 1, 0}, {"pause", 1, 0}, {"missing", 1, 1},
		{"incomplete", 2, 1}, {"refusal", 2, 1}, {"sign", 2, 1}, {"fiction", 2, 1}, {"truncated", 2, 1}, {"late", 2, 1}, {"mutation", 2, 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			// Arrange.
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := octoberReport(tc.mode)
			f.cancel = cancel
			// Act.
			result, err := f.query(ctx)
			// Assert.
			if f.turns != tc.turns || f.reads != tc.reads {
				t.Fatalf("turns=%d reads=%d: %v", f.turns, f.reads, err)
			}
			f.assertAnswer(t, result, err)
		})
	}
}

func (f *finance) assertAnswer(t *testing.T, result contribution, err error) {
	t.Helper()
	mode := f.mode
	if mode == "ok" {
		if err != nil || result != f.answer || len(f.second) == 0 || bytes.Contains(f.second, []byte(secret)) {
			t.Fatal(result, err)
		}
	} else if err == nil || result != (contribution{}) {
		t.Fatal(result, err)
	}
	if mode == "pause" && (!errors.Is(err, toolsy.ErrPause) || f.calls != 1) {
		t.Fatal(f.calls, err)
	}
	if (mode == "early" || mode == "late") && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if mode == "second" && f.calls != 0 {
		t.Fatal("partial batch")
	}
}
