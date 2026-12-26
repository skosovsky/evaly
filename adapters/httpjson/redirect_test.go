package httpjson_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/skosovsky/evaly"
	"github.com/skosovsky/evaly/internal/fixtures"
)

// Observe the final response handed to the adapter, after net/http redirect handling.
type observedClient struct {
	client *http.Client
	closed bool
}

type observedBody struct {
	io.ReadCloser

	closed *bool
}

func (b observedBody) Close() error {
	*b.closed = true
	return b.ReadCloser.Close()
}

func (c *observedClient) Do(req *http.Request) (*http.Response, error) {
	resp, err := c.client.Do(req)
	if err == nil {
		resp.Body = observedBody{resp.Body, &c.closed}
	}
	return resp, err
}

func TestUpstreamRedirect(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		follow bool
	}{
		{"default", http.StatusTemporaryRedirect, true},
		{"temporary", http.StatusTemporaryRedirect, false},
		{"permanent", http.StatusPermanentRedirect, false},
		{"direct", http.StatusOK, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			server, requests := redirectServer(t, tc.status)
			defer server.Close()
			client := &http.Client{Transport: server.Client().Transport}
			if !tc.follow {
				client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
			}
			observer := &observedClient{client: client}
			remote := target(server)
			remote.Client = observer
			capture := newCapture(t)
			// Act.
			result, err := remote.Run(t.Context(), fixtures.Calculation{Left: 1, Right: 2}, trial(capture))
			evidence := capture.Seal()
			// Assert.
			requests.check(t, tc.follow)
			t.Logf("status=%d closed=%t err=%v", tc.status, observer.closed, err)
			if !observer.closed || evaly.ValidateEvidence(evidence) != nil {
				t.Fatal("missing body close or invalid evidence")
			}
			if tc.follow || tc.status == http.StatusOK {
				if err != nil || result.Output.Sum != 3 || !evaly.CompleteFor(evidence, "tool") {
					t.Fatal("expected success", err)
				}
			} else if !errors.Is(err, evaly.ErrUnsupported) || evaly.CompleteFor(evidence, "tool") {
				t.Fatal("redirect trusted", err)
			}
		})
	}
}

func TestCancelledBeforeDo(t *testing.T) {
	// Arrange.
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	d := new(countingDoer)
	remote := target(server)
	remote.Client = d
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	tr := trial(newCapture(t))
	// Act.
	_, err := remote.Run(ctx, fixtures.Calculation{Left: 1, Right: 2}, tr)
	// Assert.
	if !errors.Is(err, context.Canceled) || d.calls != 0 {
		t.Fatal(err, d.calls)
	}
}

type postLog struct {
	mu     sync.Mutex
	bodies [][]byte
	paths  []string
}

func redirectServer(t *testing.T, status int) (*httptest.Server, *postLog) {
	t.Helper()
	var requests postLog
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || len(body) == 0 {
			t.Error(r.Method, err)
		}
		requests.mu.Lock()
		requests.bodies = append(requests.bodies, body)
		requests.paths = append(requests.paths, r.URL.Path)
		requests.mu.Unlock()
		if r.URL.Path == "/" && status != http.StatusOK {
			w.Header().Set("Location", "/next")
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(
			w,
			`{"version":3,"status":"completed","usage":{"known":true,"units":1},"events":[],"output":{"sum":3},"evidence":{"complete":true,"reason":""}}`,
		)
	}))

	return server, &requests
}

func (l *postLog) check(t *testing.T, follow bool) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	paths, bodies := l.paths, l.bodies
	if len(paths) == 0 || paths[0] != "/" {
		t.Fatal("missing initial request")
	}
	if follow {
		if len(paths) != 2 || paths[1] != "/next" || !bytes.Equal(bodies[0], bodies[1]) {
			t.Fatal("expected identical replay")
		}
	} else if len(paths) != 1 {
		t.Fatal("unexpected additional request")
	}

	t.Log("POST", paths)
}
