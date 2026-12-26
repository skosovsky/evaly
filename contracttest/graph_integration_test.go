//go:build integration

package contracttest

import (
	"bytes"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	metryPath   = "github.com/skosovsky/metry"
	promptyPath = "github.com/skosovsky/prompty"
	otel        = "go.opentelemetry.io/otel"
	contrib     = "go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	autoSDK     = "go.opentelemetry.io/auto/sdk"
	tags        = "-tags=integration,e2e"
)

func consumerVersions(version string) map[string]string {
	want := map[string]string{
		corePath: version, recipePath: version, metryPath: "v0.11.1", promptyPath: "v0.18.3",
		contrib: "v0.73.0", autoSDK: "v1.2.2", otel + "/metric/x": "v0.70.0",
	}
	sdk := "v1.48.0"
	if version == baseline {
		want[metryPath], want[promptyPath] = "v0.9.0", "v0.15.0"
		sdk, want[contrib], want[autoSDK], want[otel+"/metric/x"] = "v1.47.0", "v0.72.0", "v1.2.1", "v0.69.0"
	} else {
		want[otel+"/log/global"] = sdk
	}
	for _, sub := range []string{"", "/metric", "/sdk", "/sdk/metric", "/trace", "/log"} {
		want[otel+sub] = sdk
	}
	return want
}

func checkGraph(t *testing.T, dir string, env []string, want map[string]string, source bool) string {
	t.Helper()
	listed := command(t, dir, env, "go", "list", "-m", "-json", "all")
	graph := command(t, dir, env, "go", "mod", "graph")
	deps := command(t, dir, env, "go", "list", "-deps", "-test", tags, "./...")
	t.Logf("selected modules\n%s\ngraph\n%s\ndeps\n%s", listed, graph, deps)
	dec := json.NewDecoder(strings.NewReader(listed))
	missing := maps.Clone(want)
	for dec.More() {
		var m struct {
			Path    string `json:"Path"`
			Version string `json:"Version"`
			Replace *struct {
				Path string `json:"Path"`
			} `json:"Replace"`
			Main bool `json:"Main"`
		}
		if err := dec.Decode(&m); err != nil {
			t.Fatal(err)
		}
		replaced := source && (m.Path == corePath || m.Path == promptyPath || m.Path == metryPath)
		if replaced != (m.Replace != nil) || (replaced && !filepath.IsAbs(m.Replace.Path)) {
			t.Fatalf("unexpected replacement for %s", m.Path)
		}
		if v, ok := want[m.Path]; ok {
			if v != m.Version {
				t.Fatalf("%s selected %s want %s", m.Path, m.Version, v)
			}
			delete(missing, m.Path)
		} else if !m.Main && (strings.HasPrefix(m.Path, "go.opentelemetry.io/") || strings.HasPrefix(m.Path, corePath+"/")) {
			t.Fatalf("unverified dependency %s", m.Path)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("missing modules %v", missing)
	}
	return graph
}

func verifyExternal(t *testing.T, env []string, version, proxy string) {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "provider_test.go"), read(t, "testdata/consumer/provider_test.go"))
	command(t, dir, env, "go", "mod", "init", "example.invalid/consumer")
	command(t, dir, env, "go", "mod", "edit", "-require="+recipePath+"@"+version, "-require="+corePath+"@"+version)
	command(t, dir, env, "go", "mod", "tidy")
	verifyZIPs(t, dir, env, version, proxy)
	want := consumerVersions(version)
	before := checkGraph(t, dir, env, want, false)
	runRecipes(t, dir, env, recipePath+"/...", version != baseline)
	runNamed(
		t,
		dir,
		env,
		".",
		[]string{
			"TestTelemetryOracle",
			"TestUpstreamResource",
			"TestUpstreamQuery",
			"TestUpstreamQuery/New",
			"TestUpstreamQuery/FromSDK",
		},
	)
	if before != checkGraph(t, dir, env, want, false) {
		t.Fatal("consumer graph changed")
	}
}

func runRecipes(t *testing.T, dir string, env []string, pattern string, current bool) {
	t.Helper()
	packages := command(t, dir, env, "go", "list", "-mod=readonly", "-race", tags, pattern)
	var reference string
	if current {
		root := t.TempDir()
		copyConsumer(t, repoRoot(t), root)
		reference = filepath.Join(root, "integrations", "recipes")
		local := command(t, reference, nil, "go", "list", "-race", tags, "./...")
		if local != packages {
			t.Fatalf("package mismatch %s vs %s", local, packages)
		}
	}
	expected := map[string][]string{}
	for pkg := range strings.FieldsSeq(packages) {
		names := testNames(t, dir, env, pkg)
		if current {
			local := testNames(t, reference, nil, pkg)
			if strings.Join(names, "\n") != strings.Join(local, "\n") {
				t.Fatalf("test inventory mismatch: %v vs %v", names, local)
			}
		}
		expected[pkg] = names
	}
	required := strings.Fields(string(read(t, "testdata/consumer/required.txt")))
	if len(required) != 15 {
		t.Fatal("lost baseline test inventory")
	}
	for _, name := range required {
		if !slices.Contains(expected[recipePath], name) {
			t.Fatalf("missing baseline test %s", name)
		}
	}
	checkResults(t, dir, env, pattern, expected)
}

func verifyZIPs(t *testing.T, dir string, env []string, version, proxy string) {
	t.Helper()
	for path, sum := range map[string]string{
		corePath:                   "h1:328EjAU5+4ruee7uCG6Glu3O0SHDR3ePr2djm8Ht7RU=",
		recipePath:                 "h1:MmvtV1aqKARoHj+PZqty4D8mY72jlG5uvZg0diP1AsQ=",
		corePath + "/contracttest": "h1:2FsWst8qT2NV0NQKiHVntVX+wgj1UvPp3B6t0nSfZBI=",
	} {
		if proxy != "" {
			sum = ""
		}
		verifyArchive(t, dir, env, path, version, proxy, sum)
	}
}

func verifyArchive(t *testing.T, dir string, env []string, path, version, proxy, sum string) {
	t.Helper()
	var m struct {
		Path    string `json:"Path"`
		Zip     string `json:"Zip"`
		Sum     string `json:"Sum"`
		Version string `json:"Version"`
	}
	out := command(t, dir, env, "go", "mod", "download", "-json", path+"@"+version)
	if err := json.Unmarshal([]byte(out), &m); err != nil || m.Path != path || m.Version != version || m.Sum == "" {
		t.Fatal("archive resolution mismatch", out)
	}
	if sum != "" {
		if m.Sum != sum {
			t.Fatalf("historical archive drift %s", path)
		}
	} else if !bytes.Equal(read(t, m.Zip), read(t, filepath.Join(proxy, path, "@v", version+".zip"))) {
		t.Fatalf("wrong local archive %s", path)
	}
	t.Log(path, version, m.Sum)
}

func testNames(t *testing.T, dir string, env []string, pkg string) []string {
	t.Helper()
	out := command(t, dir, env, "go", "test", "-race", "-mod=readonly", tags, "-list=^(Test|Example|Fuzz)", pkg)
	var names []string
	for line := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(line, "Test") || strings.HasPrefix(line, "Example") || strings.HasPrefix(line, "Fuzz") {
			names = append(names, line)
		}
	}
	return names
}

func runNamed(t *testing.T, dir string, env []string, pkg string, names []string) {
	t.Helper()
	pkgName := command(t, dir, env, "go", "list", pkg)
	checkResults(t, dir, env, pkg, map[string][]string{pkgName: names})
}

func checkResults(t *testing.T, dir string, env []string, pattern string, expected map[string][]string) {
	t.Helper()
	out := command(t, dir, env, "go", "test", "-json", "-mod=readonly", "-race", "-count=1", tags, "-v", pattern)
	passed := map[string]int{}
	dec := json.NewDecoder(strings.NewReader(out))
	for dec.More() {
		var event struct {
			Action  string `json:"Action"`
			Package string `json:"Package"`
			Test    string `json:"Test"`
		}
		if err := dec.Decode(&event); err != nil {
			t.Fatal(err)
		}
		if event.Action == "fail" || (event.Action == "skip" && event.Test != "") {
			t.Fatalf("missing consumer result %+v", event)
		}
		if event.Action == "pass" {
			key := event.Package + " " + event.Test
			passed[key]++
			t.Log("passed", key)
		}
	}
	for pkg, names := range expected {
		for _, name := range names {
			if passed[pkg+" "+name] != 1 {
				t.Fatalf("expected one result for %s %s", pkg, name)
			}
		}
	}
}
