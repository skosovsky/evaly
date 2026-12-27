//go:build integration

package contracttest

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIntegrationFirstExample(t *testing.T) {
	t.Run("published", func(t *testing.T) {
		// Arrange.
		env := []string{
			"GOWORK=off",
			"GOFLAGS=",
			"GOPROXY=https://proxy.golang.org",
			"GONOPROXY=none",
			"GONOSUMDB=",
			"GOSUMDB=sum.golang.org",
		}
		// Act / Assert.
		checkFirstExample(t, env, published, "", "h1:pLaF1DN1w8obfZJSU+IJ+PWfpZAGB96gE1aIdtVJMmQ=")
		checkFirstExample(t, env, baseline, "", "h1:328EjAU5+4ruee7uCG6Glu3O0SHDR3ePr2djm8Ht7RU=")
	})
	t.Run("candidate", func(t *testing.T) {
		// Arrange.
		if os.Getenv("EVALY_CANDIDATE") == repoRoot(t) {
			first, _, _ := strings.Cut(os.Getenv("GOPROXY"), ",")
			proxy, err := url.Parse(first)
			version := os.Getenv("EVALY_RELEASE_VERSION")
			if err != nil || proxy.Scheme != "file" || !filepath.IsAbs(proxy.Path) || version == "" {
				t.Fatal("missing local artifact")
			}
			// Act / Assert.
			checkFirstExample(t, []string{"GOWORK=off"}, version, proxy.Path, "")
			return
		}
		_, env, proxy := preparedArtifacts(t)
		// Act / Assert.
		checkFirstExample(t, env, rc, proxy, "")
	})
}

func checkFirstExample(t *testing.T, env []string, version, proxy, sum string) {
	t.Helper()
	// Arrange. Copy the public example without edits into an unrelated namespace.
	dir := t.TempDir()
	write(t, filepath.Join(dir, "quickstart_test.go"), read(t, "../quickstart_test.go"))
	command(t, dir, env, "go", "mod", "init", "example.invalid/first")
	command(t, dir, env, "go", "mod", "edit", "-require="+corePath+"@"+version)
	verifyArchive(t, dir, env, corePath, version, proxy, sum)
	// Act.
	selected := command(t, dir, env, "go", "list", "-mod=readonly", "-m", corePath)
	output := command(t, dir, env, "go", "test", "-mod=readonly", "-count=1", "-v", "-run", "^ExampleRun$", ".")
	// Assert.
	if selected != corePath+" "+version || !strings.Contains(output, "--- PASS: ExampleRun (") {
		t.Fatal(selected, output)
	}
	t.Log(selected, output)
	for _, name := range []string{"gate_test.go", "ticket_test.go"} {
		write(t, filepath.Join(dir, name), read(t, filepath.Join("testdata/first", name)))
	}
	runNamed(
		t,
		dir,
		env,
		".",
		[]string{
			"ExampleRun",
			"TestMissingOperation", "TestIncompleteOperation",
			"TestDenominator",
			"TestDenominator/missing",
			"TestDenominator/retry",
		},
	)
}
