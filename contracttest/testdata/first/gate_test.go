package evaly_test

import (
	"testing"

	"github.com/skosovsky/evaly"
)

func TestMissingOperation(t *testing.T) {
	// Arrange.
	const emit = false

	// Act.
	quality, healthy, complete := runAddition(emit)
	allowed := allowAddition(quality, healthy, complete)

	// Assert.
	if !quality || !healthy || complete || allowed {
		t.Fatal(quality, healthy, complete, allowed)
	}
}

func TestIncompleteOperation(t *testing.T) {
	// Arrange.
	capture, err := evaly.NewCapture(
		evaly.CaptureConfig{
			Policy:     evaly.FieldPolicy{ID: "no-payload-v1"},
			KnownKinds: []string{"operation"},
			MaxEvents:  1,
			MaxBytes:   1024,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if err = capture.Record(t.Context(), evaly.Event{Version: 1, Sequence: 1, Kind: "operation"}); err != nil {
		t.Fatal(err)
	}
	capture.MarkIncomplete()
	evidence := capture.Seal()

	// Act.
	complete := completeOperation(evidence)
	allowed := allowAddition(true, true, complete)

	// Assert.
	if len(evidence.Events) != 1 || evaly.ValidateEvidence(evidence) != nil || complete || allowed {
		t.Fatal(evidence, complete, allowed)
	}
}
