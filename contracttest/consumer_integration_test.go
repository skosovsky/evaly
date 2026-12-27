//go:build integration

package contracttest

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	corePath   = "github.com/skosovsky/evaly"
	recipePath = corePath + "/integrations/recipes"
	baseline   = "v0.4.3"
	published  = "v0.5.0"
	rc         = "v0.5.0-rc.1"
)

func TestIntegrationConsumerMatrix(t *testing.T) {
	t.Run("published", func(t *testing.T) {
		// Arrange: always use the complete historical archives, including their own tests.
		env := []string{
			"GOWORK=off",
			"GOPROXY=https://proxy.golang.org",
			"GONOPROXY=none",
			"GONOSUMDB=",
			"GOSUMDB=sum.golang.org",
			"GOFLAGS=",
		}
		// Act / Assert.
		verifyExternal(t, env, baseline, "")
	})
	t.Run("candidate", checkCandidateConsumer)
	for _, mode := range []string{"source", "unsupported"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange.
			work, env := prepareConsumer(t, mode)
			// Act.
			missing := missingConsumerCapabilities(t, work, env)
			// Assert.
			if mode == "unsupported" {
				if len(missing) != 1 || missing[0] != "github.com/skosovsky/prompty.Stream" {
					t.Fatalf("expected missing Stream, got %v", missing)
				}
				t.Log("missing prompty.Stream before semantic tests")
				return
			}
			if len(missing) != 0 {
				t.Fatalf("missing capabilities: %v", missing)
			}
			version := published
			if os.Getenv("EVALY_CANDIDATE") == repoRoot(t) {
				version = os.Getenv("EVALY_RELEASE_VERSION")
			}
			want := consumerVersions(version)
			delete(want, recipePath)
			before := checkGraph(t, work, env, want, true)
			runRecipes(t, work, env, "./...", true)
			if before != checkGraph(t, work, env, want, true) {
				t.Fatal("source graph changed")
			}
		})
	}
}

func checkCandidateConsumer(t *testing.T) {
	t.Helper()
	// Arrange: release checks the actual staged ZIPs. Local CI creates a prerelease.
	if os.Getenv("EVALY_CANDIDATE") == repoRoot(t) {
		first, _, _ := strings.Cut(os.Getenv("GOPROXY"), ",")
		proxy, err := url.Parse(first)
		version := os.Getenv("EVALY_RELEASE_VERSION")
		if err != nil || proxy.Scheme != "file" || !filepath.IsAbs(proxy.Path) || version == "" {
			t.Fatal("missing candidate proxy")
		}
		verifyExternal(t, []string{"GOWORK=off"}, version, proxy.Path)
		return
	}
	_, env, proxy := preparedArtifacts(t)
	// Act / Assert.
	verifyExternal(t, env, rc, proxy)
}

// Copy tracked bytes, including subpackages and their testdata. A foreign file
// or an unstaged edit must not affect the isolated consumer.
func copyConsumer(t *testing.T, source, destination string) {
	t.Helper()
	entries := command(t, source, nil, "git", "ls-files", "--stage", "-z", "--", ".")
	for entry := range strings.SplitSeq(entries, "\x00") {
		if entry == "" {
			continue
		}
		meta, name, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !ok || !filepath.IsLocal(name) || len(fields) != 3 || fields[2] != "0" ||
			(fields[0] != "100644" && fields[0] != "100755") {
			t.Fatal("invalid index entry")
		}
		blob := exec.CommandContext(
			t.Context(),
			"git",
			"-c",
			"commit.gpgSign=false",
			"-c",
			"tag.gpgSign=false",
			"-c",
			"push.gpgSign=false",
			"cat-file",
			"blob",
			fields[1],
		)
		blob.Dir = source
		blob.Env = append(os.Environ(), "GIT_ALLOW_PROTOCOL=https:file")
		data, err := blob.Output()
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(destination, name), data)
	}
}

func missingConsumerCapabilities(t *testing.T, dir string, env []string) []string {
	t.Helper()
	// Resolve all tagged dependencies before the first capability can be rejected.
	command(t, dir, env, "go", "list", "-deps", "-test", "-race", tags, "./...")
	command(t, dir, env, "go", "list", "-deps", promptyPath, metryPath, metryPath+"/genai")
	var missing []string
	for _, capability := range []string{
		"github.com/skosovsky/prompty.Stream", "github.com/skosovsky/prompty.CaptureReport",
		"github.com/skosovsky/metry/genai.EvaluationRecorder", "github.com/skosovsky/metry/genai.EvaluationSkipped",
	} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		cmd := exec.CommandContext(ctx, "go", "doc", capability)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		ctxErr := ctx.Err()
		cancel()
		if err != nil {
			if ctxErr != nil || !strings.Contains(string(out), "no symbol") {
				t.Fatalf("capability lookup infrastructure failure: %v\n%s", err, out)
			}
			missing = append(missing, capability)
			return missing
		}
	}
	return missing
}

func prepareConsumer(t *testing.T, mode string) (string, []string) {
	t.Helper()
	// Arrange: copy the current recipes and use an isolated module graph.
	work := t.TempDir()
	copyConsumer(t, filepath.Join(repoRoot(t), "integrations", "recipes"), work)
	env := []string{
		"GOWORK=off", "GOFLAGS=",
		"GOPROXY=https://proxy.golang.org",
		"GONOPROXY=none",
		"GONOSUMDB=",
		"GOSUMDB=sum.golang.org",
	}
	core := filepath.Join(t.TempDir(), "core")
	copyConsumer(t, repoRoot(t), core)
	command(t, work, env, "go", "mod", "edit", "-replace="+corePath+"="+core)
	for _, sdk := range []struct{ name, supported, unsupported string }{
		{"prompty", "4773765a67a1f259d3998615f51b481185a2a20a", "860146dd6e74154abbaad415d9a44e112a05c16d"},
		{"metry", "9e6f2dedd799d4e6b7594388767ac20f055451ef", "bd61e299a084880437fc79639c2ea14ad75b54a5"},
	} {
		ref := sdk.supported
		if mode == "unsupported" {
			ref = sdk.unsupported
		}
		dir := t.TempDir()
		command(t, dir, nil, "git", "init", "--quiet")
		command(
			t,
			dir,
			nil,
			"git",
			"fetch",
			"--quiet",
			"--depth=1",
			"https://github.com/skosovsky/"+sdk.name+".git",
			ref,
		)
		command(t, dir, nil, "git", "checkout", "--quiet", "--detach", "FETCH_HEAD")
		if actual := command(t, dir, nil, "git", "rev-parse", "HEAD"); actual != ref {
			t.Fatalf("SDK identity %s, want %s", actual, ref)
		}
		t.Logf("%s source: %s", sdk.name, ref)
		command(t, work, env, "go", "mod", "edit", "-replace=github.com/skosovsky/"+sdk.name+"="+dir)
	}
	if mode == "unsupported" {
		// Capability rejection must precede preparation of an unsupported consumer.
		// Module resolution remains mandatory; unrelated SDK test dependencies do not.
		env = append(env, "GOFLAGS=-mod=mod")
	} else {
		command(t, work, env, "go", "mod", "tidy")
	}
	t.Log(command(t, work, env, "go", "list", "-m", "all"))
	return work, env
}

func TestIntegrationConsumerCopy(t *testing.T) {
	// Arrange.
	source, dest := t.TempDir(), t.TempDir()
	command(t, source, nil, "git", "init", "-q")
	write(t, filepath.Join(source, "go.mod"), []byte("module example.invalid/copy\n\ngo 1.27.5\n"))
	write(t, filepath.Join(source, "sub", "sub_test.go"), []byte(`package sub
import ("testing";"os")
func TestData(t *testing.T){ b,e:=os.ReadFile("testdata/x"); if e!=nil||string(b)!="owned"{t.Fatal(e)} }
`))
	write(t, filepath.Join(source, "sub", "testdata", "x"), []byte("owned"))
	command(t, source, nil, "git", "add", ".")
	write(t, filepath.Join(source, "sub", "testdata", "x"), []byte("dirty"))
	write(t, filepath.Join(source, "private.go"), []byte("untracked"))
	// Act.
	copyConsumer(t, source, dest)
	// Assert.
	if _, err := os.Lstat(filepath.Join(dest, "private.go")); !os.IsNotExist(err) {
		t.Fatal("foreign file copied")
	}
	if command(t, dest, nil, "go", "list", "./...") != "example.invalid/copy/sub" {
		t.Fatal("lost package")
	}
	if !strings.Contains(command(t, dest, nil, "go", "test", "-count=1", "-v", "./..."), "--- PASS: TestData ") {
		t.Fatal("lost test")
	}
}
