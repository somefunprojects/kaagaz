package view

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// h8: "saved" is shown, and a close asks nothing, only when the buffer's
// text is what the store last confirmed it holds. Attacks on a save in
// doubt followed by undo, redo, typing, saves, reloads, agent writes and
// confirmations early, late, twice and out of order.

// h8Store answers each Replace by the next outcome of its script:
// "ok" (written), "landed" (written, answer lost), "lost" (not written,
// answer lost), "defer" (not written yet, answer lost; land writes it
// later, as a host store that confirms out of order), "fail" (refused).
type h8Store struct {
	filestore.Local
	mu       sync.Mutex
	script   []string
	deferred [][]byte
	path     string
}

func (s *h8Store) Watch(string, func(filestore.Identity)) (func(), error) {
	return func() {}, nil
}

func (s *h8Store) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	how := "ok"
	if len(s.script) > 0 {
		how, s.script = s.script[0], s.script[1:]
	}
	if how == "defer" {
		s.deferred = append(s.deferred, append([]byte(nil), content...))
	}
	s.mu.Unlock()
	switch how {
	case "ok":
		return s.Local.Replace(ctx, name, expect, h, content, opt)
	case "landed":
		if _, err := s.Local.Replace(ctx, name, expect, h, content, opt); err != nil {
			return filestore.Result{}, err
		}
		return filestore.Result{}, filestore.ErrUnknownOutcome
	case "fail":
		return filestore.Result{}, errors.New("refused by the host")
	}
	return filestore.Result{}, filestore.ErrUnknownOutcome // lost, defer
}

func (s *h8Store) land(t *testing.T, i int) {
	t.Helper()
	s.mu.Lock()
	b := s.deferred[i]
	s.mu.Unlock()
	if err := os.WriteFile(s.path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func h8Open(t *testing.T, script ...string) (*harness, *h8Store, string) {
	p := filepath.Join(t.TempDir(), "f.go")
	writeFile(t, p, "v0\n", 0o644)
	s := &h8Store{script: script, path: p}
	return openFile(t, s, p), s, p
}

// h8Set replaces the whole text, as one undo group of the person's.
func h8Set(t *testing.T, x *harness, text string) {
	t.Helper()
	cur := x.doc.Buf.Snapshot()
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: 0, End: cur.Text().Len(), Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := x.doc.Buf.Apply(buffer.Tx{Actor: Human, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("set %q: %v %+v", text, err, res)
	}
}

func h8Undo(t *testing.T, x *harness) {
	t.Helper()
	if _, err := x.doc.Hist.Undo(Human); err != nil {
		t.Fatal(err)
	}
}

func h8Redo(t *testing.T, x *harness) {
	t.Helper()
	if _, err := x.doc.Hist.Redo(Human); err != nil {
		t.Fatal(err)
	}
}

func h8Save(x *harness) {
	x.doc.Save(false)
	x.doc.WaitSave()
}

// h8Check: "saved" shown, or a close that asks nothing (not Unwritten),
// only when the buffer holds the disk's text; clean (not Modified) too,
// unless a change on disk is being brought in or asked about.
// wantClean, when given, also says which it must be.
func h8Check(t *testing.T, x *harness, p, where string, wantClean ...bool) {
	t.Helper()
	x.doc.WaitSave()
	text, disk := x.ed.Text(), readFile(t, p)
	notes, _ := x.ed.Notes()
	mod, unw := x.doc.Modified(), x.doc.Unwritten()
	st, _ := x.doc.Status()
	// Not Modified beside a different disk is only a change on disk being
	// brought in or asked about: the file moved, not the person's text.
	if text != disk && (!mod && st != SaveDiskChanged || !unw || notes == "saved") {
		t.Fatalf("%s: buffer %q, disk %q, yet Modified=%v Unwritten=%v notes=%q", where, text, disk, mod, unw, notes)
	}
	if len(wantClean) > 0 && mod == wantClean[0] {
		t.Fatalf("%s: buffer %q, disk %q: Modified=%v, want %v", where, text, disk, mod, !wantClean[0])
	}
}

func TestZZH8DoubtThenUndoRedo(t *testing.T) {
	x, _, p := h8Open(t, "landed")
	h8Set(t, x, "v1\n")
	h8Save(x) // lands; the look after the save confirms it at once (early)
	h8Check(t, x, p, "confirmed early", true)
	h8Set(t, x, "v2\n")
	h8Check(t, x, p, "typed after")
	h8Undo(t, x)
	h8Check(t, x, p, "undo to the landed text", true)
	h8Undo(t, x)
	h8Check(t, x, p, "undo before the save", false)
	h8Redo(t, x)
	h8Check(t, x, p, "redo to the landed text", true)
	h8Redo(t, x)
	h8Check(t, x, p, "redo past it", false)
}

func TestZZH8DoubtConfirmedLateAndTwice(t *testing.T) {
	x, s, p := h8Open(t, "defer")
	h8Set(t, x, "v1\n")
	h8Save(x)
	h8Check(t, x, p, "in doubt, not landed", false)
	h8Set(t, x, "v2\n")
	s.land(t, 0) // lands late, after more typing
	x.doc.CheckDisk()
	h8Check(t, x, p, "late confirmation", false)
	x.doc.CheckDisk()
	h8Check(t, x, p, "confirmed twice", false)
	h8Undo(t, x)
	h8Check(t, x, p, "undo to the landed text", true)
	h8Undo(t, x)
	h8Check(t, x, p, "undo before the save", false)
}

func TestZZH8DoubtLost(t *testing.T) {
	x, _, p := h8Open(t, "lost")
	h8Set(t, x, "v1\n")
	h8Save(x)
	x.doc.CheckDisk()
	h8Check(t, x, p, "lost save", false)
	if st, _ := x.doc.Status(); st != SaveFailed || x.doc.SaveFailure() == "" {
		t.Fatalf("lost save: status %v, failure %q", st, x.doc.SaveFailure())
	}
	h8Undo(t, x)
	h8Check(t, x, p, "undo to the file's text", true)
}

func TestZZH8DoubtThenSecondSave(t *testing.T) {
	x, _, p := h8Open(t, "defer", "ok")
	h8Set(t, x, "v1\n")
	h8Save(x)
	h8Set(t, x, "v2\n")
	h8Save(x)
	h8Check(t, x, p, "second save written", true)
	h8Undo(t, x)
	h8Check(t, x, p, "undo after the second save", false)
}

func TestZZH8DoubtThenFailedSave(t *testing.T) {
	x, s, p := h8Open(t, "defer", "fail")
	h8Set(t, x, "v1\n")
	h8Save(x)
	h8Set(t, x, "v2\n")
	h8Save(x) // refused
	s.land(t, 0)
	x.doc.CheckDisk()
	h8Check(t, x, p, "first lands after the second failed", false)
	if x.doc.SaveFailure() == "" {
		t.Fatal("the later save's failure was cleared by the earlier save's landing")
	}
	if st, _ := x.doc.Status(); st != SaveFailed {
		t.Fatalf("status %v, want SaveFailed", st)
	}
	h8Undo(t, x)
	h8Check(t, x, p, "undo to the landed text", true)
}

func TestZZH8DoubtOutOfOrder(t *testing.T) {
	// B (the later save) lands first, then A: A's landing is a change on
	// disk, brought in; never "saved" for B's text over A's bytes.
	x, s, p := h8Open(t, "defer", "defer")
	h8Set(t, x, "v1\n")
	h8Save(x)
	h8Set(t, x, "v2\n")
	h8Save(x)
	s.land(t, 1)
	x.doc.CheckDisk()
	h8Check(t, x, p, "B lands", true)
	h8Undo(t, x)
	h8Check(t, x, p, "undo after B", false)
	h8Redo(t, x)
	s.land(t, 0)
	x.doc.CheckDisk()
	if x.doc.MergeDisk(Agent) {
		x.doc.WaitSave()
	}
	h8Check(t, x, p, "A lands after B")

	// In order: A then B, each confirmed by a look.
	x, s, p = h8Open(t, "defer", "defer")
	h8Set(t, x, "v1\n")
	h8Save(x)
	h8Set(t, x, "v2\n")
	h8Save(x)
	s.land(t, 0)
	x.doc.CheckDisk()
	h8Check(t, x, p, "A lands first", false)
	h8Undo(t, x)
	h8Check(t, x, p, "undo to A", true)
	h8Redo(t, x)
	s.land(t, 1)
	x.doc.CheckDisk()
	h8Check(t, x, p, "then B", true)
	h8Undo(t, x)
	h8Check(t, x, p, "undo after B", false)
}

func TestZZH8DoubtThenReload(t *testing.T) {
	x, s, p := h8Open(t, "defer")
	h8Set(t, x, "v1\n")
	h8Save(x)
	h8Set(t, x, "v2\n")
	s.land(t, 0)
	x.doc.Reload()
	x.doc.WaitSave()
	h8Check(t, x, p, "reloaded", true)
	h8Undo(t, x)
	h8Check(t, x, p, "reload undone", false)
	h8Undo(t, x)
	h8Check(t, x, p, "undo to the landed text", true)
	h8Undo(t, x)
	h8Check(t, x, p, "undo before the save", false)
}

func TestZZH8DoubtThenAgentWrite(t *testing.T) {
	x, _, p := h8Open(t, "lost")
	h8Set(t, x, "v1\n")
	h8Save(x)
	h8Set(t, x, "v2\n")
	writeFile(t, p, "agent\n", 0o644)
	x.doc.CheckDisk()
	h8Check(t, x, p, "agent wrote over a save in doubt")
	h8Undo(t, x)
	h8Undo(t, x)
	h8Check(t, x, p, "undone to the opened text")
	if st, _ := x.doc.Status(); st == SaveSaved {
		t.Fatal("saved shown while the file holds the agent's text")
	}
}

func TestZZH8DoubtOlderThanConfirmed(t *testing.T) {
	// A and B in doubt; the person undoes to A's text; A lands and is
	// confirmed at the newer revision; B (older than it) lands late, over
	// the person's confirmed text: the person's text is unsaved again.
	x, s, p := h8Open(t, "defer", "defer")
	h8Set(t, x, "v1\n")
	h8Save(x)
	h8Set(t, x, "v2\n")
	h8Save(x)
	h8Undo(t, x)
	s.land(t, 0)
	x.doc.CheckDisk()
	h8Check(t, x, p, "A lands at the undone revision", true)
	if x.doc.Buf.Saved() != x.doc.Buf.Snapshot().Rev() {
		t.Fatalf("buffer's saved mark %d, head %d", x.doc.Buf.Saved(), x.doc.Buf.Snapshot().Rev())
	}
	s.land(t, 1)
	x.doc.CheckDisk()
	h8Check(t, x, p, "B lands late", false)
	h8Redo(t, x)
	h8Check(t, x, p, "redo to B's text", true)
	h8Undo(t, x)
	h8Check(t, x, p, "undo again", false)
	h8Save(x)
	h8Check(t, x, p, "saved again", true)
}
