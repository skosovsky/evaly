//go:build integration

package recipes_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/skosovsky/contexty"
	"github.com/skosovsky/ragy/access"
	ragycontext "github.com/skosovsky/ragy/integration/contexty"
	"github.com/skosovsky/ragy/retrieval"
	origin "github.com/skosovsky/ragy/source"

	"github.com/skosovsky/evaly"
)

// One merged month header covers two columns. Nil is an absent cell.
type sheet struct {
	Month, Revision string
	Sales, Wages    *int64
}

type readFact struct {
	Key        string `json:"Key"`
	Dependency string `json:"Dependency"`
	Period     string `json:"Period"`
	Snapshot   string `json:"Snapshot"`
	Formula    string `json:"Formula"`
}

var (
	errCell    = errors.New("amount absent")
	errVersion = errors.New("wrong source revision")
	errContext = errors.New("required row missing from context")
)

func (s *scenario) readCell(ctx context.Context, key string) error {
	if s.table.Month != october || s.table.Revision != s.revision {
		return errVersion
	}
	cell := s.table.Sales
	if key == "wages" {
		cell = s.table.Wages
	}
	if cell == nil {
		return errCell
	}
	fact := readFact{
		Key:        key + ":oct:" + s.revision,
		Dependency: "profit",
		Period:     october,
		Snapshot:   s.revision,
		Formula:    "sales-minus-payroll-v1",
	}
	raw, err := json.Marshal(fact)
	if err != nil {
		return err
	}
	s.order = append(s.order, key)
	if err = s.trial.Evidence.Record(
		ctx,
		evaly.Event{Version: 1, Sequence: len(s.order), Kind: "action", CorrelationID: s.trial.ID, Payload: raw},
	); err != nil {
		return err
	}
	if key == "sales" {
		s.model.sales = *cell
	} else {
		s.model.row = payrollRow{Source: fact.Key, Amount: *cell, ID: exactID}
	}
	return nil
}

func (s *scenario) rows() []retrieval.Document[string] {
	f := s.model
	return []retrieval.Document[string]{
		{ID: "sales:oct:" + s.revision, Content: fmt.Sprintf("sales:oct:%s=%d", s.revision, f.sales), Meta: s.revision},
		{ID: f.row.Source, Content: fmt.Sprintf("%s=%d", f.row.Source, f.row.Amount), Meta: s.revision},
	}
}

// This unrestricted binding covers public fixture data only.
func (s *scenario) deliver(ctx context.Context) (string, error) {
	if s.reverse {
		if err := s.readCell(ctx, "sales"); err != nil {
			return "", err
		}
	}
	docs := s.rows()
	if s.model.mode == "drop" {
		docs = docs[:1]
	}
	if s.model.mode == "stale" {
		docs[1].Content = "wages:oct:r2=21000"
		docs[1].Meta = "r2"
	}
	read := retrieval.UnrestrictedRead()
	artifact, err := (retrieval.DefaultArtifactRenderer[string]{}).Render(
		ctx,
		read,
		retrieval.NewResultSet(docs, nil),
		retrieval.ArtifactRenderOptions[string]{
			Resource:  retrieval.RuneResource(256),
			CloneMeta: func(m string) (string, error) { return m, nil },
			FormatSnippet: func(sn retrieval.ContextSnippet[string]) (retrieval.FormattedSnippet, error) {
				return retrieval.FormattedSnippet{
					Text:        sn.Content,
					ContentSpan: origin.ByteSpan{End: len(sn.Content)},
				}, nil
			},
		},
	)
	if err != nil {
		return "", err
	}
	want := s.rows()
	if len(artifact.Snippets) != len(want) {
		return "", errContext
	}
	for i, item := range artifact.Snippets {
		if item.Meta != s.revision || item.DocumentID != want[i].ID || item.Content != want[i].Content ||
			item.DeliveryUncertain {
			return "", errVersion
		}
	}
	message, err := ragycontext.Build(
		ctx,
		read,
		artifact,
		ragycontext.Options{MessageID: "facts", Role: contexty.RoleUser, Limits: ragycontext.Limits{
			Bytes:         1024,
			Runes:         1024,
			JSONBytes:     2048,
			Tokens:        1024,
			Tokenizer:     "runes",
			MeasureTokens: func(ctx context.Context, v string) (int64, error) { return int64(utf8.RuneCountInString(v)), ctx.Err() },
		}},
	)
	if err != nil {
		return "", err
	}
	return s.compileFacts(ctx, read, message, want)
}

func (s *scenario) compileFacts(
	ctx context.Context,
	read access.Binding,
	message ragycontext.Projection,
	want []retrieval.Document[string],
) (string, error) {
	limit := 100
	if s.model.mode == "evict" {
		limit = 6
	}
	engine := contexty.NewEngine(
		contexty.WithBudgetPipeline(
			contexty.NewBudgetPipeline(
				contexty.BudgetConfig{Budget: contexty.EffectiveInputBudget(limit)},
				&contexty.FixedEstimator{TokensPerMessage: 5},
			),
		),
	)
	extra := contexty.TextMessage(contexty.RoleUser, "next")
	extra.ID = "next"
	result, err := engine.Compile(ctx, contexty.CompileRequest{History: []contexty.Message{message.Message, extra}})
	if err != nil {
		return "", err
	}
	var wire []byte
	for _, m := range result.Payload.History {
		if m.ID == "facts" {
			wire, err = ragycontext.PublicJSON(m.Role, m.TextContent())
			if err != nil {
				return "", err
			}
		}
	}
	state, err := ragycontext.CheckCompiled(ctx, read, "facts", message.Public, result.Payload, string(wire))
	if err != nil || state != retrieval.DeliveryConfirmed {
		return "", errors.Join(errContext, err)
	}
	for _, row := range want {
		if !strings.Contains(string(wire), row.Content) {
			return "", errContext
		}
	}
	return string(wire), read.Check(ctx)
}

// directReport serves a known authorized pair of cells. No model is required.
func directReport(ctx context.Context, scope, month, revision string, tab sheet) (contribution, int, error) {
	if err := ctx.Err(); err != nil {
		return contribution{}, 0, err
	}
	if scope != "finance" || month != october || tab.Month != month {
		return contribution{}, 0, errPeriod
	}
	if (revision != "r2" && revision != "r3") || tab.Revision != revision {
		return contribution{}, 0, errVersion
	}
	if tab.Sales == nil || tab.Wages == nil {
		return contribution{}, 0, errCell
	}
	sales, wages := *tab.Sales, *tab.Wages
	impact := 20000 - wages
	return contribution{Source: "wages:oct:" + revision, Impact: impact, Delta: sales - 100000 + impact}, 2, nil
}

func TestIntegrationDirectReport(t *testing.T) {
	for _, rev := range []string{"r2", "r3"} {
		// Arrange.
		s := newScenario(t, rev, "ok", false)
		missing := s.table
		missing.Sales = nil
		// Act.
		result, reads, err := directReport(t.Context(), "finance", october, rev, s.table)
		_, foreign, denied := directReport(t.Context(), "other", october, rev, s.table)
		_, wrongPeriod, period := directReport(t.Context(), "finance", "2026-09", rev, s.table)
		_, absent, cell := directReport(t.Context(), "finance", october, rev, missing)
		_, stale, version := directReport(t.Context(), "finance", october, "r1", s.table)
		// Assert.
		if err != nil || result != s.expected || reads != 2 || s.model.turns != 0 || s.model.calls != 0 {
			t.Fatal(result, reads, err)
		}
		if foreign+absent+stale+wrongPeriod != 0 || !errors.Is(period, errPeriod) || !errors.Is(denied, errPeriod) ||
			!errors.Is(cell, errCell) ||
			!errors.Is(version, errVersion) {
			t.Fatal(denied, cell, version)
		}
	}
}
