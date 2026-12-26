//go:build integration

package contracttest

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIntegrationEffectAudit(t *testing.T) {
	// Arrange. Consume the actual release ZIP when staging, an isolated RC otherwise.
	var env []string
	var proxy string
	version := rc
	if os.Getenv("EVALY_CANDIDATE") == repoRoot(t) {
		first, _, _ := strings.Cut(os.Getenv("GOPROXY"), ",")
		u, err := url.Parse(first)
		version = os.Getenv("EVALY_RELEASE_VERSION")
		if err != nil || u.Scheme != "file" || !filepath.IsAbs(u.Path) || version == "" {
			t.Fatal("missing candidate archive")
		}
		proxy = u.Path
	} else {
		_, env, proxy = preparedArtifacts(t)
	}
	dir := t.TempDir()
	for _, file := range []string{"admission.go", "hosts.go", "journals.go", "effects_test.go"} {
		write(t, filepath.Join(dir, file), read(t, filepath.Join("../examples/integration", file)))
	}
	command(t, dir, env, "go", "mod", "init", "example.invalid/audit")
	command(t, dir, env, "go", "mod", "edit", "-require="+corePath+"@"+version)
	verifyArchive(t, dir, env, corePath, version, proxy, "")
	// Act.
	selected := command(t, dir, env, "go", "list", "-mod=readonly", "-m", corePath)
	// Assert. runNamed also enforces a non-skipped result for each case.
	if selected != corePath+" "+version {
		t.Fatal(selected)
	}
	runNamed(
		t,
		dir,
		env,
		"example.invalid/audit",
		[]string{
			"TestDuplicateIngress",
			"TestAuditPathAndPartialCoverage",
			"TestHostGate",
			"TestJournalRead",
			"TestSetupAndReadFailure",
			"TestAuditCancellation",
			"TestInvalidFindings",
			"TestRequiredSources",
			"TestCancelAfterDelivery",
			"TestCancelBeforePair",
			"TestBothJournals",
			"TestHostFindings",
		},
	)
}
