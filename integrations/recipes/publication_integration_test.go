//go:build integration

package recipes_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/skosovsky/flowy"
	"github.com/skosovsky/flowy/checkpoint"
	activity "github.com/skosovsky/flowy/integration/toolsy"
	"github.com/skosovsky/flowy/testutil"
	"github.com/skosovsky/toolsy"
)

var errAfter = errors.New("acknowledgement lost after publication")

// This single-writer fixture saves trusted snapshots between sessions. The
// append-only effect file is deliberately independent of the operation journal.
type publication struct {
	dir             string
	trial, call, op string
	report          contribution
	store           *toolsy.MemoryOperationStore
}

func newPublication(dir, trial string, x contribution) publication {
	return publication{
		dir:    dir,
		trial:  trial,
		call:   "publish-call",
		op:     "approve-" + trial,
		report: x,
		store:  toolsy.NewMemoryOperationStore(),
	}
}

func (p publication) save(name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	path := filepath.Join(p.dir, name)
	f, err := os.OpenFile(path+".tmp", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	if err = errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = os.Rename(path+".tmp", path); err != nil {
		return err
	}
	dir, err := os.Open(p.dir)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func (p publication) load(name string, v any) error {
	data, err := os.ReadFile(filepath.Join(p.dir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

type receiptRow struct {
	Trial     string       `json:"Trial"`
	Call      string       `json:"Call"`
	Operation string       `json:"Operation"`
	Report    contribution `json:"Report"`
}

func (p publication) expected() receiptRow {
	return receiptRow{Trial: p.trial, Call: p.call, Operation: p.op, Report: p.report}
}

func (p publication) receipts() ([]receiptRow, error) {
	raw, err := os.ReadFile(filepath.Join(p.dir, "effects"))
	if err != nil {
		return nil, err
	}
	var rows []receiptRow
	for line := range bytes.SplitSeq(bytes.TrimSpace(raw), []byte("\n")) {
		var row receiptRow
		if err = json.Unmarshal(line, &row); err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (p publication) emit(yield func(toolsy.Chunk) error) error {
	file, err := os.OpenFile(filepath.Join(p.dir, "effects"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	if err = errors.Join(json.NewEncoder(file).Encode(p.expected()), file.Sync(), file.Close()); err != nil {
		return err
	}
	return yield(
		toolsy.Chunk{
			Event:       toolsy.EventResult,
			Data:        []byte(`"accepted"`),
			MimeType:    toolsy.MimeTypeJSON,
			TypedResult: "accepted",
		},
	)
}

func (p publication) invoke(ctx context.Context, grant string, yield func(toolsy.Chunk) error) error {
	args, err := json.Marshal(p.report)
	if err != nil {
		return err
	}
	intent := toolsy.OperationIntent{
		Namespace:         "finance",
		Scope:             october,
		Subject:           "owner",
		OperationID:       p.op,
		AttemptID:         "attempt-" + p.call,
		GrantID:           grant,
		PolicyFingerprint: "approve-v1",
		CanonicalDigest:   p.trial,
		CanonicalRules:    "kopecks-v1",
		DisplayJSON:       args,
	}
	profile, err := toolsy.NewOperationProfile(toolsy.OperationProfileConfig{
		Store:   p.store,
		Prepare: func(context.Context, toolsy.PreparedCall) (toolsy.OperationIntent, error) { return intent, nil },
		Codec:   toolsy.JSONResultCodec[string, string]{},
		Issuer:  "owner",
		Clock:   time.Now,
		Lease:   time.Minute,
	})
	if err != nil {
		return err
	}
	call := toolsy.PreparedCall{
		Manifest: toolsy.ToolManifest{Name: "publish", RequiresConfirmation: true},
		Input:    toolsy.ToolInput{CallID: p.call, ArgsJSON: args},
	}
	return profile.ExecutePrepared(ctx, call, p.emit, yield)
}

func (p publication) approve(ctx context.Context) (toolsy.OperationBinding, error) {
	var pending *toolsy.PendingApprovalError
	err := p.invoke(ctx, "", func(toolsy.Chunk) error { return nil })
	if !errors.As(err, &pending) {
		return toolsy.OperationBinding{}, errors.Join(err, errReport)
	}
	b := pending.Challenge.Binding
	now := time.Now()
	err = p.store.PutGrant(
		ctx,
		toolsy.ApprovalGrant{ID: "consent", Issuer: "owner", Binding: b, IssuedAt: now, ExpiresAt: now.Add(time.Hour)},
	)
	if err != nil {
		return b, err
	}
	return b, p.save("journal", p.store.Snapshot())
}

func (p publication) action(b toolsy.OperationBinding, lost bool) activity.Activity[contribution] {
	return activity.Activity[contribution]{
		Key:            "publish",
		Input:          p.report,
		Payload:        []byte(b.CanonicalDigest),
		CallID:         p.call,
		Digest:         p.trial,
		Binding:        b,
		Implementation: "report-v1",
		Check: func(x contribution, m activity.Mapping) error {
			if x != p.report || m.OperationID != p.op || m.CallID != p.call || p.call == p.op || m.Binding != b {
				return activity.ErrEvidence
			}
			return nil
		},
		Map: func(_ context.Context, m activity.Mapping) error {
			var old activity.Mapping
			if err := p.load("mapping", &old); !errors.Is(err, os.ErrNotExist) {
				if err != nil || old != m {
					return activity.ErrEvidence
				}
				return nil
			}
			return p.save("mapping", m)
		},
		Lookup: func(context.Context, string) (activity.Mapping, error) {
			var m activity.Mapping
			err := p.load("mapping", &m)
			return m, err
		},
		Inspect: p.store.Inspect,
		Execute: func(ctx context.Context, _ contribution, _ flowy.ActivityInvocation, yield func(toolsy.Chunk) error) error {
			err := p.invoke(ctx, "consent", yield)
			if saveErr := p.save("journal", p.store.Snapshot()); saveErr != nil {
				return errors.Join(err, saveErr)
			}
			if lost && err == nil {
				return errAfter
			}
			return err
		},
		Decode: toolsy.JSONResultCodec[string, string]{}.DecodeResult,
		Result: func(_ contribution, c toolsy.Chunk) ([]byte, error) {
			if c.TypedResult != "accepted" {
				return nil, activity.ErrEvidence
			}
			return []byte("accepted"), nil
		},
	}
}

func (p publication) publish(ctx context.Context, lost bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(p.dir, "journal")); err == nil {
		return p.resume(ctx)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	binding, err := p.approve(ctx)
	if err != nil {
		return err
	}
	request, err := p.action(binding, lost).Request()
	if err != nil {
		return err
	}
	g := flowy.NewGraph[int, flowy.NoEffect](func(_, v int) int { return v })
	g.AddNode("publish", func(ctx context.Context, n int) (int, flowy.Directive, error) {
		_, e := flowy.CallActivity(ctx, request)
		if e != nil {
			return n, flowy.Fail("publication"), e
		}
		return n + 1, flowy.End(), nil
	}).AllowNoOutgoingRoute("publish").SetEntryPoint("publish")
	graph, err := g.Compile()
	if err != nil {
		return err
	}
	descriptor := flowy.ExecutionDescriptor{
		GraphID:           "report",
		GraphRevision:     "1",
		StateCodec:        "json",
		EffectsCodec:      "none",
		ExecutionContract: "sync",
		ReplayPolicy:      flowy.StepReplayPolicy{Label: "journal", Mode: flowy.StepReplaySafe},
	}
	runner, err := flowy.NewDurableRunner(
		graph,
		testutil.NewMemoryExecutionStore(nil),
		descriptor,
		checkpoint.JSONSerializer[int]{},
		checkpoint.JSONSerializer[[]flowy.NoEffect]{},
		flowy.DurableOptions{Owner: "fixture", LeaseTTL: time.Minute},
	)
	if err != nil {
		return err
	}
	result, err := runner.Start(ctx, p.trial, 0)
	if err != nil {
		return err
	}
	if result.Status != flowy.RunStatusCompleted || result.State != 1 {
		return errReport
	}
	return nil
}

// A fresh host checks its authorized intent against both durable records.
// Reconcile reads proof. Repeating consent must replay the stored receipt.
func (p publication) resume(ctx context.Context) error {
	var image toolsy.OperationSnapshot
	if err := p.load("journal", &image); err != nil {
		return err
	}
	store, err := toolsy.RestoreOperationStore(image)
	if err != nil {
		return err
	}
	p.store = store
	var m activity.Mapping
	if err = p.load("mapping", &m); err != nil {
		return err
	}
	if m.CallID != p.call || m.OperationID != p.op || m.Digest != p.trial {
		return activity.ErrEvidence
	}
	if _, err = p.action(m.Binding, false).Reconcile(ctx, m.ActivityIdentity); err != nil {
		return err
	}
	rows, err := p.receipts()
	if err != nil || len(rows) != 1 || rows[0] != p.expected() {
		return activity.ErrEvidence
	}
	replay := false
	err = p.invoke(ctx, "consent", func(c toolsy.Chunk) error {
		replay = c.CallID == p.call && c.TypedResult == "accepted" &&
			c.ToolEnvelope().Metadata[toolsy.ReplaySourceMetadata] == toolsy.ReplaySourceOperation
		return nil
	})
	if err != nil || !replay {
		return errors.Join(err, activity.ErrEvidence)
	}
	return nil
}

func TestIntegrationReopenPublication(t *testing.T) {
	for _, lost := range []bool{true, false} {
		// Arrange.
		dir := t.TempDir()
		want := octoberReport("ok").answer
		original := newPublication(dir, "trial", want)
		// Act.
		err := original.publish(t.Context(), lost)
		fresh := newPublication(dir, "trial", want)
		resumed := fresh.publish(t.Context(), false)
		changed := fresh
		changed.report.Delta++
		changedErr := changed.publish(t.Context(), false)
		other := fresh
		other.op = "other"
		foreignOp := other.resume(t.Context())
		other = fresh
		other.call = "other"
		foreignCall := other.resume(t.Context())
		rows, e := fresh.receipts()
		// Assert.
		check(t, e)
		if !errors.Is(changedErr, activity.ErrEvidence) {
			t.Fatal(changedErr)
		}
		if (err != nil) != lost || resumed != nil || !errors.Is(foreignOp, activity.ErrEvidence) ||
			!errors.Is(foreignCall, activity.ErrEvidence) ||
			len(rows) != 1 ||
			rows[0] != fresh.expected() {
			t.Fatal(err, resumed, foreignOp, foreignCall, rows)
		}
	}
}
