package rebuild_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/skosovsky/evaly"
)

func overwrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRefuseInputs(t *testing.T) {
	for _, mode := range []string{"seed", "checksum", "unavailable", "foreign", "missing_objective", "wrong_objective", "inventory", "wrong_revision", "occupied", "cancelled", "search"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange.
			root := workspace(t)
			job := migration{root: root, approved: approvedInventory, resolve: evaly.ComparisonPolicy.Resolve}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			prepareFailure(t, mode, &job, cancel)
			// Act.
			_, err := job.rebuild(ctx)
			// Assert.
			if err == nil {
				t.Fatal("accepted invalid input")
			}
			out := filepath.Join(root, "rebuilt")
			if mode == "occupied" {
				if string(read(t, out)) != "taken" {
					t.Fatal("overwritten")
				}
			} else if _, err = os.Stat(out); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("published before preflight", err)
			}
		})
	}
}

func TestFailedWrite(t *testing.T) {
	for _, stage := range []string{"staged", "committed"} {
		t.Run(stage, func(t *testing.T) {
			// Arrange.
			root := workspace(t)
			defer checkArchive(t, root)
			failed := errors.New("injected write failure")
			job := migration{root: root, approved: approvedInventory, resolve: evaly.ComparisonPolicy.Resolve,
				fault: func(at string) error {
					if at == stage {
						return failed
					}
					return nil
				}}
			// Act.
			_, err := job.rebuild(t.Context())
			// Assert.
			if !errors.Is(err, failed) {
				t.Fatal(err)
			}
			if _, err = job.openReviewed(t.Context(), approvedLedger); err == nil {
				t.Fatal("partial approval")
			}
			job.fault = nil
			if _, err = job.rebuild(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err = job.openReviewed(t.Context(), approvedLedger); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInterrupted(t *testing.T) {
	if dir := os.Getenv("EVALY_REBUILD_CHILD"); dir != "" {
		job := migration{root: dir, approved: approvedInventory, resolve: evaly.ComparisonPolicy.Resolve}
		job.afterRow = func(i int) {
			if i == 0 {
				fmt.Println("first row verified")
				var b [1]byte
				_, _ = os.Stdin.Read(b[:])
				t.Fatal("barrier released")
			}
		}
		_, err := job.rebuild(t.Context())
		t.Fatal(err)
	}
	// Arrange.
	root := workspace(t)
	defer checkArchive(t, root)
	job := migration{root: root, approved: approvedInventory, resolve: evaly.ComparisonPolicy.Resolve}
	// Act.
	stopChild(t, root)
	// Assert.
	checkPartial(t, job)
	if _, err := job.rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := job.openReviewed(t.Context(), approvedLedger); err != nil {
		t.Fatal(err)
	}
}

func stopChild(t *testing.T, root string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInterrupted$")
	cmd.Env = append(os.Environ(), "EVALY_REBUILD_CHILD="+root)
	pipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, readErr := bufio.NewReader(out).ReadString('\n')
	killed := cmd.Process.Kill()
	waited := cmd.Wait()
	if readErr != nil || line != "first row verified\n" || killed != nil || waited == nil || ctx.Err() != nil {
		t.Fatal(readErr, line, killed, waited, ctx.Err())
	}
}

func checkPartial(t *testing.T, job migration) {
	t.Helper()
	ctx := t.Context()
	b, err := job.plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(job.root, "rebuilt")
	store, err := directory(dir)
	if err != nil {
		t.Fatal(err)
	}
	n, done, err := b.inspect(ctx, store, dir)
	if err != nil || n != 1 || done {
		t.Fatal(n, done, err)
	}
	if _, err = job.openReviewed(ctx, approvedLedger); !errors.Is(err, evaly.ErrIncomplete) {
		t.Fatal(err)
	}
	first := filepath.Join(dir, b.Rows[0].New.ID+".json")
	second := filepath.Join(dir, b.Rows[1].New.ID+".json")
	for _, path := range []string{first, filepath.Join(dir, planName), filepath.Join(job.root, "input", "hiddenCandidate.json")} {
		original := read(t, path)
		overwrite(t, path, []byte("{}"))
		_, err = job.rebuild(ctx)
		if err == nil {
			t.Fatal("continued with changed data")
		}
		if _, err = os.Stat(second); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("wrote next row")
		}
		overwrite(t, path, original)
	}
	overwrite(t, filepath.Join(dir, ledgerName), b.data)
	if _, err = job.openReviewed(ctx, approvedLedger); err == nil {
		t.Fatal("premature ledger accepted")
	}
	if _, err = job.rebuild(ctx); err == nil {
		t.Fatal("continued with inconsistent ledger")
	}
	if err = os.Remove(filepath.Join(dir, ledgerName)); err != nil {
		t.Fatal(err)
	}
}

func prepareFailure(t *testing.T, mode string, job *migration, cancel context.CancelFunc) {
	t.Helper()
	root := job.root
	dir := filepath.Join(root, "input")
	path := filepath.Join(dir, "hiddenBase.json")

	switch mode {
	case "seed":
		name := filepath.Join(root, "inventory.json")
		raw := bytes.Replace(read(t, name), []byte(",\n          \"seed\": 42"), nil, 1)
		if !json.Valid(raw) || digest(raw) == job.approved {
			t.Fatal("missing seed fixture")
		}
		overwrite(t, name, raw)
		job.approved = digest(raw)
	case "checksum":
		var env evaly.Envelope
		if err := json.Unmarshal(read(t, path), &env); err != nil {
			t.Fatal(err)
		}
		env.Checksum = approvedInventory
		data, err := json.Marshal(env)
		if err != nil {
			t.Fatal(err)
		}
		overwrite(t, path, data)
	case "unavailable":
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	case "foreign":
		overwrite(t, path, read(t, filepath.Join(dir, "gapBase.json")))
	case "missing_objective":
		job.resolve = func(evaly.ComparisonPolicy) (evaly.Objective, error) { return nil, evaly.ErrUnsupported }
	case "wrong_objective":
		job.resolve = func(p evaly.ComparisonPolicy) (evaly.Objective, error) {
			p.Objective.Revision = "other"
			return p.Resolve()
		}
	case "inventory":
		overwrite(t, filepath.Join(root, "inventory.json"), []byte("{}"))
	case "wrong_revision":
		name := filepath.Join(root, "inventory.json")
		var in inventory
		if err := json.Unmarshal(read(t, name), &in); err != nil {
			t.Fatal(err)
		}
		in.Jobs[1].Baseline.Revision = in.Jobs[1].Candidate.Revision
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		overwrite(t, name, raw)
		job.approved = digest(raw)
	case "occupied":
		overwrite(t, filepath.Join(root, "rebuilt"), []byte("taken"))
	case "cancelled":
		cancel()
	case "search":
		overwrite(t, filepath.Join(dir, "archive.json"), []byte("{}"))
	}
}

func TestRecheckBeforeSwitch(t *testing.T) {
	// Arrange.
	root := workspace(t)
	defer checkArchive(t, root)
	job := migration{root: root, approved: approvedInventory, resolve: evaly.ComparisonPolicy.Resolve}
	report, err := job.rebuild(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "rebuilt")
	first := filepath.Join(dir, report.Rows[0].New.ID+".json")
	second := filepath.Join(dir, report.Rows[1].New.ID+".json")
	for _, mode := range []string{"foreign_id", "ledger", "missing", "extra", "occupied_directory"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange.
			copyRoot := t.TempDir()
			if copyErr := os.CopyFS(copyRoot, os.DirFS(root)); copyErr != nil {
				t.Fatal(copyErr)
			}
			attempt := job
			attempt.root = copyRoot
			target := filepath.Join(copyRoot, "rebuilt")
			row := filepath.Join(target, filepath.Base(first))
			switch mode {
			case "foreign_id":
				overwrite(t, row, read(t, second))
			case "ledger":
				overwrite(t, filepath.Join(target, ledgerName), []byte("{}"))
			case "missing":
				if removeErr := os.Remove(row); removeErr != nil {
					t.Fatal(removeErr)
				}
			case "extra":
				overwrite(t, filepath.Join(target, "unknown.json"), read(t, first))
			case "occupied_directory":
				if removeErr := os.Remove(filepath.Join(target, planName)); removeErr != nil {
					t.Fatal(removeErr)
				}
			}
			// Act.
			_, reviewErr := attempt.openReviewed(t.Context(), approvedLedger)
			_, retryErr := attempt.rebuild(t.Context())
			// Assert.
			if reviewErr == nil || retryErr == nil {
				t.Fatal("accepted altered reviewed output", reviewErr, retryErr)
			}
		})
	}
}
