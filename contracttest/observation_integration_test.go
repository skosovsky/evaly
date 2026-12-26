//go:build integration

package contracttest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIntegrationObservation(t *testing.T) {
	// Arrange. Exercise the published module layout with all extensions present.
	version := rc
	env := []string{"GOWORK=off"}
	if os.Getenv("EVALY_CANDIDATE") == repoRoot(t) {
		version = os.Getenv("EVALY_RELEASE_VERSION")
	} else {
		_, env, _ = preparedArtifacts(t)
	}
	dir := t.TempDir()
	for _, name := range []string{"consumer/provider_test.go", "observation/compat_test.go", "observation/eval_run_test.go"} {
		write(t, filepath.Join(dir, filepath.Base(name)), read(t, "testdata/"+name))
	}
	want := consumerVersions(version)
	command(t, dir, env, "go", "mod", "init", "example.invalid/observation")
	for path, v := range map[string]string{
		corePath: version, recipePath: version,
		"github.com/skosovsky/flowy":            "v0.16.1",
		"github.com/skosovsky/routery":          "v0.8.1",
		"github.com/skosovsky/routery/ext/otel": "v0.8.1",
		promptyPath + "/ext/otelprompty":        "v0.18.3",
	} {
		want[path] = v
		command(t, dir, env, "go", "mod", "edit", "-require="+path+"@"+v)
	}
	// Act.
	command(t, dir, env, "go", "mod", "tidy")
	graph := checkGraph(t, dir, env, want, false)
	runRecipes(t, dir, env, recipePath+"/...", true)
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
			"TestPresenceMappingAndOutcomePolicy",
			"TestSharedSDKTraceComposition",
			"TestEvalBudgetUnknownRetention",
			"TestJudgePortSeparatesTrustedInstructions",
			"TestSamplingOff",
			"Example_evalyPromptyRun", "Example_usageReport",
		},
	)
	// Assert.
	if graph != checkGraph(t, dir, env, want, false) {
		t.Fatal("consumer graph changed")
	}
}
