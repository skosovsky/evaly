//go:build integration

package contracttest

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/module"
	modzip "golang.org/x/mod/zip"
)

const (
	flowy     = "github.com/skosovsky/flowy"
	flowyBase = "v0.14.3"
	flowyNext = "v0.14.4-rc.1"
)

const flowySum = "h1:2j1+hQaZSsJ/IcADdsG1QJo/7zzdWJeCVAceyBm43RI="

func flowyFixture(t *testing.T) ([]string, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "flowy")
	proxy := filepath.Join(root, "proxy")
	var data struct {
		Zip string `json:"Zip"`
		Sum string `json:"Sum"`
	}
	out := command(
		t,
		root,
		[]string{"GOFLAGS=", "GOWORK=off", "GONOSUMDB=", "GOPROXY=https://proxy.golang.org", "GONOPROXY=none"},
		"go",
		"mod",
		"download",
		"-json",
		flowy+"@"+flowyBase,
	)
	if err := json.Unmarshal(
		[]byte(out),
		&data,
	); err != nil ||
		data.Sum != flowySum {
		t.Fatalf("unexpected flowy archive: %v %s", err, out)
	}
	if err := modzip.Unzip(dir, module.Version{Path: flowy, Version: flowyBase}, data.Zip); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"go.mod", "go.sum"} {
		if err := os.Chmod(filepath.Join(dir, file), 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"go", "mod", "edit"}
	for _, suffix := range []string{"", "/metric", "/trace", "/sdk", "/sdk/metric", "/log"} {
		args = append(args, "-require="+otel+suffix+"@v1.48.0")
	}
	command(t, dir, nil, append(args, "-require="+autoSDK+"@v1.2.2")...)
	command(t, dir, nil, "go", "mod", "tidy")
	archiveModule(t, dir, flowy, flowyNext, proxy)
	uri := (&url.URL{Scheme: "file", Path: filepath.ToSlash(proxy)}).String()
	cache := command(t, root, nil, "go", "env", "GOMODCACHE")
	cached := (&url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(cache, "cache", "download"))}).String()
	return []string{
		"GOWORK=off",
		"GOFLAGS=-modcacherw",
		"GOPROXY=" + uri + "," + cached + ",https://proxy.golang.org",
		"GONOPROXY=none",
		"GOSUMDB=sum.golang.org",
		"GONOSUMDB=" + flowy,
		"GOMODCACHE=" + filepath.Join(root, "cache"),
	}, proxy
}

func TestIntegrationFlowyMVS(t *testing.T) {
	// Arrange: explicit imports in an application independent of the checkout.
	dir := t.TempDir()
	env, proxy := flowyFixture(t)
	write(t, filepath.Join(dir, "provider_test.go"), read(t, "testdata/consumer/provider_test.go"))
	write(
		t,
		filepath.Join(dir, "flow.go"),
		[]byte("package consumer\nimport _ \"github.com/skosovsky/flowy/ext/otel\"\n"),
	)
	command(t, dir, env, "go", "mod", "init", "example.invalid/flow")
	want := consumerVersions(baseline)
	want[flowy], want[metryPath], want[promptyPath] = flowyBase, "v0.10.2", "v0.17.3"
	for _, path := range []string{recipePath, metryPath, promptyPath, flowy} {
		command(t, dir, env, "go", "mod", "edit", "-require="+path+"@"+want[path])
	}
	command(t, dir, env, "go", "mod", "tidy")
	verifyZIPs(t, dir, env, baseline, "")
	verifyArchive(t, dir, env, flowy, flowyBase, "", flowySum)
	before := checkGraph(t, dir, env, want, false)
	runRecipes(t, dir, env, recipePath+"/...", false)
	runNamed(
		t,
		dir,
		env,
		".",
		[]string{"TestTelemetryOracle", "TestUpstreamResource", "TestUpstreamQuery/New", "TestUpstreamQuery/FromSDK"},
	)
	if before != checkGraph(t, dir, env, want, false) {
		t.Fatal("baseline drift")
	}

	// Act: raise only the root flowy archive, leaving otelhttp at 0.72.
	command(t, dir, env, "go", "mod", "edit", "-require="+flowy+"@"+flowyNext)
	command(t, dir, env, "go", "mod", "tidy")
	raised := consumerVersions(rc)
	for _, path := range []string{corePath, recipePath, metryPath, promptyPath, contrib} {
		raised[path] = want[path]
	}
	raised[flowy] = flowyNext
	verifyArchive(t, dir, env, flowy, flowyNext, proxy, "")
	graph := checkGraph(t, dir, env, raised, false)
	out, err := fixtureCommand(
		t,
		dir,
		env,
		"go",
		"test",
		"-mod=readonly",
		"-race",
		"-count=1",
		tags,
		"-v",
		"-run=^TestUpstreamResource$",
		".",
	)

	// Assert: the phase and cause are both required.
	t.Log(out)
	if !strings.Contains(graph, flowy+"@"+flowyNext+" "+otel+"/sdk@v1.48.0\n") || err == nil ||
		!strings.Contains(out, "before export: metry: merge resource: conflicting Schema URL:") ||
		!strings.Contains(out, "/schemas/1.45.0") || !strings.Contains(out, "/schemas/1.43.0") ||
		!strings.Contains(out, "--- FAIL: TestUpstreamResource ") {
		t.Fatalf("missing resource conflict: %v", err)
	}
	if graph != checkGraph(t, dir, env, raised, false) {
		t.Fatal("raised graph drift")
	}
}
