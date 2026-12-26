//go:build e2e

package recipes_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/integrations/recipes"
)

type scoreBody struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	TraceID string  `json:"traceId"`
	Value   float64 `json:"value"`
}

type scoreEvent struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	Timestamp string    `json:"timestamp"`
	Body      scoreBody `json:"body"`
}

type batch struct {
	Events []scoreEvent `json:"batch"`
}
type receiptItem struct {
	ID     string `json:"id"`
	Status int    `json:"status"`
}
type multiStatus struct {
	Successes []receiptItem `json:"successes"`
	Errors    []receiptItem `json:"errors"`
}

func ingest(t *testing.T, server *httptest.Server, events []scoreEvent) []scoreEvent {
	t.Helper()
	raw, err := json.Marshal(batch{Events: events})
	check(t, err)
	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		server.URL+"/api/public/ingestion",
		bytes.NewReader(raw),
	)
	check(t, err)
	req.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(req)
	check(t, err)
	defer response.Body.Close()
	if response.StatusCode != http.StatusMultiStatus {
		t.Fatal(response.StatusCode)
	}
	var ack multiStatus
	check(t, json.NewDecoder(response.Body).Decode(&ack))
	// Only a unique, explicit success without conflicting errors retires an event.
	var pending []scoreEvent
	for _, e := range events {
		count := 0
		for _, a := range ack.Successes {
			if a.ID == e.ID && a.Status >= 200 && a.Status < 300 {
				count++
			}
		}
		if count != 1 || slices.ContainsFunc(ack.Errors, func(a receiptItem) bool { return a.ID == e.ID }) {
			pending = append(pending, e)
		}
	}
	return pending
}

func TestE2EMixedScoreReceipts(t *testing.T) {
	// Arrange. A local host policy maps assertion outcomes to binary scores.
	calls, released := 0, false
	x, err := evaly.Run(t.Context(), config(t, "success", &calls, &released))
	check(t, err)
	rows, err := recipes.ProjectEvaluations(x, "binary")
	check(t, err)
	var events []scoreEvent
	for _, row := range rows {
		v := row.Evaluation
		var value float64
		switch {
		case v.Score != nil:
			value = *v.Score
		case v.Outcome == "pass":
			value = 1
		case v.Outcome == "fail":
			value = 0
		default:
			t.Fatal("unmeasured")
		}
		events = append(
			events,
			scoreEvent{
				ID:        "event-" + v.ObservationID,
				Type:      "score-create",
				Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
				Body:      scoreBody{ID: v.ObservationID, Name: string(v.Metric), TraceID: "local-trace", Value: value},
			},
		)
	}
	if len(events) != 2 || events[0].ID == events[1].ID {
		t.Fatal("score identities")
	}
	received := make(chan []scoreEvent, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b batch
		if r.URL.Path != "/api/public/ingestion" || r.Method != http.MethodPost ||
			json.NewDecoder(r.Body).Decode(&b) != nil ||
			len(b.Events) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received <- b.Events
		ack := multiStatus{Successes: []receiptItem{{ID: b.Events[0].ID, Status: 201}}}
		if len(b.Events) == 2 {
			ack.Errors = []receiptItem{{ID: b.Events[1].ID, Status: 503}}
		}
		w.WriteHeader(http.StatusMultiStatus)
		if e := json.NewEncoder(w).Encode(ack); e != nil {
			t.Error(e)
		}
	}))
	defer server.Close()
	// Act.
	pending := ingest(t, server, events)
	if !slices.Equal(pending, events[1:]) {
		t.Fatal("wrong retry set")
	}
	remaining := ingest(t, server, pending)
	// Assert. Compare the complete wire events including both IDs, name and time.
	if len(remaining) != 0 || !slices.Equal(<-received, events) || !slices.Equal(<-received, events[1:]) {
		t.Fatal("retry changed")
	}
}
