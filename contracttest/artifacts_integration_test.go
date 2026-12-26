//go:build integration

package contracttest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	modzip "golang.org/x/mod/zip"
)

func artifactProxy(t *testing.T, source, version, proxy string) []string {
	t.Helper()
	dirs := strings.Fields(command(t, source, nil, "make", "--no-print-directory", "-s", "modules"))
	paths := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		base := filepath.Join(source, dir)
		data := read(t, filepath.Join(base, "go.mod"))
		manifest, err := modfile.Parse("go.mod", data, nil)
		if err != nil {
			t.Fatal(err)
		}
		path := manifest.Module.Mod.Path
		paths = append(paths, path)
		for _, r := range manifest.Replace {
			if strings.HasPrefix(r.Old.Path, "github.com/skosovsky/evaly") {
				t.Fatalf("development replacement in %s", path)
			}
		}
		for _, r := range manifest.Require {
			if strings.HasPrefix(r.Mod.Path, "github.com/skosovsky/evaly") && r.Mod.Version != version {
				t.Fatalf("wrong candidate dependency %s", r.Mod)
			}
		}
		archiveModule(t, base, path, version, proxy)
	}
	return paths
}

func archiveModule(t *testing.T, base, path, version, proxy string) {
	t.Helper()
	data := read(t, filepath.Join(base, "go.mod"))
	escaped, err := module.EscapePath(path)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(proxy, escaped, "@v")
	var archive bytes.Buffer
	if err := modzip.CreateFromDir(&archive, module.Version{Path: path, Version: version}, base); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(target, version+".zip"), archive.Bytes())
	write(t, filepath.Join(target, version+".mod"), data)
	write(
		t,
		filepath.Join(target, version+".info"),
		fmt.Appendf(nil, `{"Version":%q,"Time":"2026-01-01T00:00:00Z"}`, version),
	)
	write(t, filepath.Join(target, "list"), []byte(version+"\n"))
}

func consume(t *testing.T, version string, env []string, paths []string) {
	t.Helper()
	dir := t.TempDir()
	command(t, dir, env, "go", "mod", "init", "example.invalid/releaseconsumer")
	for _, path := range paths {
		command(t, dir, env, "go", "mod", "edit", "-require="+path+"@"+version)
	}
	imports := map[string]bool{}
	for _, path := range paths {
		// Compile library, executable and test-only modules without running repository tests.
		command(t, dir, env, "go", "test", "-mod=mod", "-run=^$", path+"/...")
		packages := strings.FieldsSeq(
			command(
				t,
				dir,
				env,
				"go",
				"list",
				"-mod=mod",
				"-f",
				`{{if and (ne .Name "main") (or .GoFiles .CgoFiles)}}{{.ImportPath}}{{end}}`,
				path+"/...",
			),
		)
		for p := range packages {
			if !strings.Contains(p, "/internal/") {
				imports[p] = true
			}
		}
	}
	var code strings.Builder
	code.WriteString("package consumer\nimport (\n")
	for path := range imports {
		fmt.Fprintf(&code, "_ %q\n", path)
	}
	code.WriteString(")\n")
	write(t, filepath.Join(dir, "consumer.go"), []byte(code.String()))
	command(t, dir, env, "go", "mod", "tidy")
	// Tidy removes modules containing only commands/tests; still verify their exact versions.
	for _, path := range paths {
		command(t, dir, env, "go", "mod", "edit", "-require="+path+"@"+version)
	}
	command(t, dir, env, "go", "mod", "download")
	checkResolvedModules(t, dir, env, paths, version)
	command(t, dir, env, "go", "test", "-race", "-count=1", "./...")
	command(t, dir, env, "go", "build", "./...")
	// Execute onboarding from module artifacts, with no source replacements.
	command(t, dir, env, "go", "run", "github.com/skosovsky/evaly/examples/calculation")
}

func checkResolvedModules(t *testing.T, dir string, env []string, paths []string, version string) {
	t.Helper()
	listed := command(t, dir, env, "go", "list", "-m", "-json", "all")
	decoder := json.NewDecoder(strings.NewReader(listed))
	seen := map[string]bool{}
	for decoder.More() {
		var m struct {
			Path    string `json:"Path"`
			Version string `json:"Version"`
			Replace any    `json:"Replace"`
		}
		if err := decoder.Decode(&m); err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			if m.Path == path {
				if m.Version != version || m.Replace != nil {
					t.Fatalf("wrong resolved dependency %+v", m)
				}
				seen[path] = true
			}
		}
	}
	if len(seen) != len(paths) {
		t.Fatal("missing published modules")
	}
}

func TestIntegrationReleaseArtifacts(t *testing.T) {
	// Arrange: export the current source and prepare only internal manifests.
	paths, env, _ := preparedArtifacts(t)
	// Act / Assert: external Go resolves, compiles and executes prepared artifacts.
	consume(t, rc, env, paths)
}

func preparedArtifacts(t *testing.T) ([]string, []string, string) {
	t.Helper()
	version := rc
	source := sourceCandidate(t, repoRoot(t), version)
	proxy := filepath.Join(t.TempDir(), "proxy")
	paths := artifactProxy(t, source, version, proxy)
	uri := (&url.URL{Scheme: "file", Path: filepath.ToSlash(proxy)}).String()
	// Reuse checksum-verified external download archives while installing our
	// candidate into a fresh cache.
	cache := command(t, repoRoot(t), nil, "go", "env", "GOMODCACHE")
	cachedProxy := (&url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(cache, "cache", "download"))}).String()
	env := []string{
		"GOENV=off", "GOFLAGS=-modcacherw", "GOWORK=off",
		"GOPROXY=" + uri + "," + cachedProxy + ",https://proxy.golang.org", "GONOPROXY=none",
		"GONOSUMDB=github.com/skosovsky/evaly,github.com/skosovsky/evaly/*",
		"GOSUMDB=sum.golang.org", "GOMODCACHE=" + filepath.Join(t.TempDir(), "modcache"),
	}
	return paths, env, proxy
}

func sourceCandidate(t *testing.T, root, version string) string {
	t.Helper()
	target := filepath.Join(t.TempDir(), "source")
	// Export the index into an empty directory. Local files and unstaged
	// edits must never become part of a module archive.
	entries := command(t, root, nil, "git", "ls-files", "--stage", "-z")
	for entry := range strings.SplitSeq(entries, "\x00") {
		if entry == "" {
			continue
		}
		meta, _, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 || fields[2] != "0" || (fields[0] != "100644" && fields[0] != "100755") {
			t.Fatal("artifact requires regular files in a resolved index")
		}
	}
	command(t, root, nil, "git", "checkout-index", "--all", "--prefix="+filepath.ToSlash(target)+"/")
	for dir := range strings.FieldsSeq(command(t, target, nil, "make", "--no-print-directory", "-s", "modules")) {
		rewriteCandidateManifest(t, filepath.Join(target, dir), version)
	}
	return target
}

func rewriteCandidateManifest(t *testing.T, base, version string) {
	t.Helper()
	path := filepath.Join(base, "go.mod")
	m, err := modfile.Parse(path, read(t, path), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range m.Require {
		if r.Mod.Path == "github.com/skosovsky/evaly" ||
			strings.HasPrefix(r.Mod.Path, "github.com/skosovsky/evaly/") {
			if err = m.AddRequire(r.Mod.Path, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, r := range append([]*modfile.Replace(nil), m.Replace...) {
		if r.Old.Path == "github.com/skosovsky/evaly" ||
			strings.HasPrefix(r.Old.Path, "github.com/skosovsky/evaly/") {
			if err = m.DropReplace(r.Old.Path, r.Old.Version); err != nil {
				t.Fatal(err)
			}
		}
	}
	data, err := m.Format()
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, data)
}

func TestIntegrationArtifactUsesIndexedSources(t *testing.T) {
	// Arrange.
	root := t.TempDir()
	command(t, root, nil, "git", "init", "--quiet")
	write(t, filepath.Join(root, "go.mod"), []byte("module example.invalid/fixture\n"))
	write(t, filepath.Join(root, "Makefile"), []byte("modules:\n\t@echo .\n"))
	write(t, filepath.Join(root, "record.txt"), []byte("indexed"))
	command(t, root, nil, "git", "add", ".")
	write(t, filepath.Join(root, "private.txt"), []byte("untracked marker"))
	write(t, filepath.Join(root, "record.txt"), []byte("local marker"))

	// Act.
	source := sourceCandidate(t, root, "v0.5.0")

	// Assert.
	if _, err := os.Lstat(filepath.Join(source, "private.txt")); !os.IsNotExist(err) {
		t.Fatal("copied untracked file")
	}
	if string(read(t, filepath.Join(source, "record.txt"))) != "indexed" {
		t.Fatal("copied worktree-only change")
	}
}
