package replay_test

import (
	"context"
	"testing"

	"github.com/skosovsky/evaly"
)

type swapped struct{ evaly.ArtifactStore }

func (s swapped) Get(ctx context.Context, id string) (evaly.Envelope, error) {
	e, err := s.ArtifactStore.Get(ctx, id)
	e.ID = "other"
	return e, err
}

func TestProjectionEnvelope(t *testing.T) {
	// Arrange.
	store, err := evaly.OpenFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	codec := evaly.JSONCodec[int]{ID: "number", Version: "1"}
	capture, err := evaly.NewCapture(
		evaly.CaptureConfig{
			Policy:     evaly.FieldPolicy{ID: "safe", Allowed: map[string][]string{"event": {}}},
			KnownKinds: []string{"event"},
			MaxEvents:  3,
			MaxBytes:   2048,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	v, err := evaly.SaveView(
		evaly.View[int, int, int]{
			Case:     evaly.Case[int, int]{ID: "case", Revision: "case-revision"},
			Evidence: capture.Seal(),
		},
		"safe",
		codec,
		codec,
		codec,
	)
	if err != nil {
		t.Fatal(err)
	}
	if err = evaly.SaveSavedView(t.Context(), store, "expected", v); err != nil {
		t.Fatal(err)
	}
	// Act.
	_, err = evaly.LoadSavedView(t.Context(), swapped{store}, "expected", codec, codec, codec)
	// Assert.
	if err == nil {
		t.Fatal("accepted a view envelope for another attempt")
	}
}
