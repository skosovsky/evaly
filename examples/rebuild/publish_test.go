package rebuild_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/skosovsky/evaly"
)

const (
	ledgerName = "ledger.json"
	planName   = "plan.sha256"
)

// A torn control file stays untrusted. Never truncate or replace it.
func writeOnce(dir, name string, data []byte) error {
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func (b *batch) checkRow(ctx context.Context, s *evaly.FileStore, dir string, i int) error {
	ref := b.Rows[i].New
	env, err := verifyFile(ctx, s, dir, "comparison", ref)
	if err != nil {
		return err
	}
	c, err := evaly.DecodeWire[evaly.Comparison](env.Data)
	if err != nil {
		return err
	}
	if c.Version != evaly.ComparisonVersion || c.Revision != ref.Revision || c.Revision != env.ID {
		return evaly.ErrConflict
	}
	x := b.items[i]
	return c.ValidateExperiments(x.baseline, x.candidate)
}

// Only an exact prefix may be resumed. Reject gaps, foreign files and a
// premature ledger before attempting any additional writes.
func (b *batch) inspect(ctx context.Context, s *evaly.FileStore, dir string) (int, bool, error) {
	plan, err := regular(filepath.Join(dir, planName))
	if err != nil || string(plan) != digest(b.data) {
		return 0, false, evaly.ErrConflict
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return 0, false, err
	}
	names := map[string]bool{}
	for _, file := range files {
		names[file.Name()] = true
	}
	n := 0
	for n < len(b.Rows) && names[b.Rows[n].New.ID+".json"] {
		if err = b.checkRow(ctx, s, dir, n); err != nil {
			return 0, false, err
		}
		n++
	}
	count := n + 1
	done := names[ledgerName]
	if done {
		count++
		data, err := regular(filepath.Join(dir, ledgerName))
		if err != nil || n != len(b.Rows) || !bytes.Equal(data, b.data) {
			return 0, false, evaly.ErrCorrupt
		}
	}
	if len(names) != count {
		return 0, false, evaly.ErrConflict
	}
	return n, done, ctx.Err()
}

func (m migration) rebuild(ctx context.Context) (ledger, error) {
	b, err := m.plan(ctx)
	if err != nil {
		return ledger{}, err
	}
	dir := filepath.Join(m.root, "rebuilt")
	if err = ctx.Err(); err != nil {
		return ledger{}, err
	}
	if err = os.Mkdir(dir, 0700); err == nil {
		if err = writeOnce(dir, planName, []byte(digest(b.data))); err != nil {
			return ledger{}, err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return ledger{}, err
	}
	store, err := directory(dir)
	if err != nil {
		return ledger{}, err
	}
	store.Fault = m.fault
	n, done, err := b.inspect(ctx, store, dir)
	if err != nil {
		return ledger{}, err
	}
	if !done {
		if err = m.publish(ctx, b, store, dir, n); err != nil {
			return ledger{}, err
		}
	}
	return b.complete(ctx, store, dir)
}

func (m migration) publish(ctx context.Context, b *batch, s *evaly.FileStore, dir string, n int) error {
	for i := n; i < len(b.items); i++ {
		if err := s.Put(ctx, b.items[i].envelope); err != nil {
			return err
		}
		if err := b.checkRow(ctx, s, dir, i); err != nil {
			return err
		}
		if m.afterRow != nil {
			m.afterRow(i)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeOnce(dir, ledgerName, b.data)
}

func (b *batch) complete(ctx context.Context, s *evaly.FileStore, dir string) (ledger, error) {
	_, done, err := b.inspect(ctx, s, dir)
	if err != nil {
		return ledger{}, err
	}
	if !done {
		return ledger{}, evaly.ErrIncomplete
	}
	return b.ledger, nil
}

// The application supplies the digest selected by an independent review.
// This read-only check never resumes a job or changes an application pointer.
func (m migration) openReviewed(ctx context.Context, approved string) (ledger, error) {
	b, err := m.plan(ctx)
	if err != nil {
		return ledger{}, err
	}
	if digest(b.data) != approved {
		return ledger{}, evaly.ErrConflict
	}
	dir := filepath.Join(m.root, "rebuilt")
	store, err := directory(dir)
	if err != nil {
		return ledger{}, err
	}
	return b.complete(ctx, store, dir)
}
