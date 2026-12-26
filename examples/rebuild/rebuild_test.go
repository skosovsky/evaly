package rebuild_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/skosovsky/evaly"
)

// Independent approval of the old reader's export, outside the working copy.
const approvedInventory = "d6cb2df9ba6ebb114218a56bd8144a56014dd7e8cc26a35367dbda83d18896e1"

// Pinned after reviewing both rows of this synthetic batch.
const approvedLedger = "b49a8af4b6a27aa106be8335c2715830186f8483a02a41f4fe98490cdbc01874"

func workspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func read(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func checkArchive(t *testing.T, root string) {
	t.Helper()
	if err := filepath.WalkDir("testdata", func(name string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel("testdata", name)
		if err != nil {
			return err
		}
		if !bytes.Equal(read(t, name), read(t, filepath.Join(root, rel))) {
			return fmt.Errorf("changed %s", rel)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRebuild(t *testing.T) {
	// Arrange.
	root := workspace(t)
	defer checkArchive(t, root)
	job := migration{root: root, approved: approvedInventory, resolve: evaly.ComparisonPolicy.Resolve}
	// Act.
	report, err := job.rebuild(t.Context())
	// Assert.
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Rows) != 2 {
		t.Fatal(report)
	}
	gap, hidden := report.Rows[0], report.Rows[1]
	for _, r := range report.Rows {
		if r.Before.Verdict != evaly.GatePass || r.Before.Matched != 2 || r.Before.Eligible != 3 ||
			r.Before.Coverage != 2.0/3 || r.New.ID == r.Old.ID || r.New.Revision == r.Old.Revision || r.Policy.Gate.Seed != 42 {
			t.Fatal(r)
		}
	}
	if gap.After.Verdict != evaly.GatePass || gap.After.Matched != 2 || gap.After.Eligible != 3 ||
		gap.After.Coverage != 2.0/3 ||
		gap.CoverageChange != 0 ||
		len(gap.After.Candidate.Excluded) != 1 ||
		gap.After.Candidate.Excluded[0].Reason != "metric_missing" {
		t.Fatal(gap)
	}
	if hidden.After.Verdict != evaly.GateInvalid || hidden.After.Diagnostic == nil ||
		hidden.After.Diagnostic.CaseID != "b" ||
		hidden.After.Diagnostic.Repeat != 1 ||
		len(hidden.After.Reasons) == 0 ||
		hidden.After.Eligible != 0 ||
		hidden.CoverageAvailable {
		t.Fatal(hidden)
	}
	checkApproval(t, job)
	t.Logf("verified ledger %s\n%s", approvedLedger, read(t, filepath.Join(root, "rebuilt", "ledger.json")))
}

func checkApproval(t *testing.T, job migration) {
	t.Helper()
	var err error
	approved := approvedLedger
	if _, err = job.openReviewed(t.Context(), ""); err == nil {
		t.Fatal("implicit approval")
	}
	if _, err = job.openReviewed(t.Context(), approvedInventory); err == nil {
		t.Fatal("wrong approval")
	}
	for range 2 {
		verified, openErr := job.openReviewed(t.Context(), approved)
		if openErr != nil || verified.Inventory != approvedInventory || len(verified.Rows) != 2 {
			t.Fatal(openErr)
		}
		if _, err = job.rebuild(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}
