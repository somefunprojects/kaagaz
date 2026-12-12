package view

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// h8 fix round: the saved pair (revision, hash) moves together at every
// step of Reload and merge, whatever keystroke lands between; saves in
// doubt confirmed in every order; a close asks while any is in doubt.

// h8Keystroke types s at the end, from inside a buffer subscriber or not.
func h8Keystroke(b *buffer.Buffer, base *buffer.Snapshot, s string) error {
	n := base.Text().Len()
	cs, err := change.New(n, change.Replace{Start: n, End: n, Text: s})
	if err != nil {
		return err
	}
	_, err = b.Apply(buffer.Tx{Actor: Human, Base: base.Rev(), Changes: cs, Group: buffer.GroupNew})
	return err
}

// h8TypeAfter types "x" right after the first entry for which match is
// true is committed: inside its Apply, before the caller records anything.
func h8TypeAfter(t *testing.T, x *harness, match func(buffer.Event) bool) *atomic.Bool {
	var done atomic.Bool
	cancel := x.doc.Buf.Subscribe(func(ev buffer.Event) {
		if done.Load() || !match(ev) {
			return
		}
		done.Store(true)
		if err := h8Keystroke(x.doc.Buf, ev.After, "x"); err != nil {
			t.Errorf("keystroke: %v", err)
		}
	})
	t.Cleanup(cancel)
	return &done
}

// readHookStore runs hook in every Read before reading.
type readHookStore struct {
	*h8Store
	hook func()
}

func (r *readHookStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if r.hook != nil {
		r.hook()
	}
	return r.h8Store.Read(ctx, name)
}

func TestZZH8bKeystrokeAfterReloadCommit(t *testing.T) {
	x, _, p := h8Open(t)
	h8Set(t, x, "mine\n")
	writeFile(t, p, "agent\n", 0o644)
	typed := h8TypeAfter(t, x, func(ev buffer.Event) bool { return ev.After.Text().String() == "agent\n" })
	x.doc.Reload()
	x.doc.WaitSave()
	if !typed.Load() {
		t.Fatal("no keystroke after the reload's commit")
	}
	h8Check(t, x, p, "keystroke after reload", false)
	h8Undo(t, x)
	h8Check(t, x, p, "keystroke undone", true)
	h8Undo(t, x)
	h8Check(t, x, p, "reload undone", false)
	h8Undo(t, x)
	h8Check(t, x, p, "back to the opened text", false)
	h8Redo(t, x)
	h8Redo(t, x)
	h8Check(t, x, p, "reload redone", true)
}

func TestZZH8bKeystrokeDuringReloadRead(t *testing.T) {
	p, s := h8OpenStore(t)
	var x *harness
	var once atomic.Bool
	rs := &readHookStore{h8Store: s}
	x = openFile(t, rs, p)
	writeFile(t, p, "agent\n", 0o644)
	rs.hook = func() {
		if once.CompareAndSwap(false, true) {
			h8Keystroke(x.doc.Buf, x.doc.Buf.Snapshot(), "x")
		}
	}
	x.doc.Reload()
	x.doc.WaitSave()
	h8Check(t, x, p, "keystroke during the reload's read", true)
	h8Undo(t, x)
	h8Check(t, x, p, "reload undone", false)
}

func TestZZH8bKeystrokeAfterMergeCommit(t *testing.T) {
	for _, dirty := range []bool{false, true} {
		t.Run(fmt.Sprint("dirty=", dirty), func(t *testing.T) {
			x, _, p := h8Open(t)
			writeFile(t, p, "v0\nmore\n", 0o644)
			x.doc.CheckDisk() // the open read "v0\n": re-read before typing
			if x.doc.MergeDisk(Agent) {
				x.doc.WaitSave()
			}
			if dirty {
				h8Keystroke(x.doc.Buf, x.doc.Buf.Snapshot(), "mine\n")
			}
			writeFile(t, p, "AGENT\nmore\n", 0o644)
			typed := h8TypeAfter(t, x, func(ev buffer.Event) bool { return ev.Entry.Actor == Agent })
			x.doc.CheckDisk()
			if !x.doc.MergeDisk(Agent) {
				t.Fatal("merge did not start")
			}
			x.doc.WaitSave()
			if !typed.Load() {
				t.Fatal("no keystroke after the merge's commit")
			}
			h8Check(t, x, p, "keystroke after merge", false)
			h8Undo(t, x)
			h8Check(t, x, p, "keystroke undone", !dirty)
			if _, err := x.doc.Hist.Undo(Human); err == nil { // the person's typing, if any
				h8Check(t, x, p, "typing undone")
			}
		})
	}
}

func TestZZH8bKeystrokeDuringMergeRead(t *testing.T) {
	p, s := h8OpenStore(t)
	var arm atomic.Bool
	var x *harness
	rs := &readHookStore{h8Store: s}
	x = openFile(t, rs, p)
	rs.hook = func() {
		if arm.CompareAndSwap(true, false) {
			h8Keystroke(x.doc.Buf, x.doc.Buf.Snapshot(), "x")
		}
	}
	writeFile(t, p, "v0\nagent\n", 0o644)
	x.doc.CheckDisk()
	arm.Store(true)
	if !x.doc.MergeDisk(Agent) {
		t.Fatal("merge did not start")
	}
	x.doc.WaitSave()
	h8Check(t, x, p, "keystroke during the merge's read", false)
	h8Undo(t, x)
	h8Check(t, x, p, "keystroke undone")
}

// h8OpenStore makes the file and a script-less store for a wrapper.
func h8OpenStore(t *testing.T) (string, *h8Store) {
	_, s, p := h8Open(t)
	return p, s
}

// Three saves in doubt, confirmed in each of the six orders; after each
// confirmation (and the merge a stale one brings), "saved" and a quiet
// close only for the disk's text, and a close asks while any is in doubt.
func TestZZH8bThreeDoubtsEveryOrder(t *testing.T) {
	for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		for _, undoTo := range []int{-1, 0, 1} {
			t.Run(fmt.Sprintf("%v/undo%d", order, undoTo), func(t *testing.T) {
				x, s, p := h8Open(t, "defer", "defer", "defer")
				for _, v := range []string{"v1\n", "v2\n", "v3\n"} {
					h8Set(t, x, v)
					h8Save(x)
				}
				for range 1 - undoTo + map[bool]int{true: -1, false: 0}[undoTo < 0] {
					h8Undo(t, x)
				}
				for k, i := range order {
					s.land(t, i)
					x.doc.CheckDisk()
					if x.doc.MergeDisk(Agent) {
						x.doc.WaitSave()
					}
					where := fmt.Sprintf("landed %d (step %d)", i, k)
					h8Check(t, x, p, where)
					if x.doc.InDoubt() && !x.doc.Unwritten() {
						t.Fatalf("%s: a save is in doubt, yet a close would ask nothing", where)
					}
					if st, _ := x.doc.Status(); x.doc.InDoubt() && st == SaveSaved {
						t.Fatalf("%s: a save is in doubt, yet the status is saved", where)
					}
				}
			})
		}
	}
}

// A save in doubt keeps the close asking through undo, a reload and a
// confirmation of other bytes; a save that succeeds settles it.
func TestZZH8bCloseAsksWhileInDoubt(t *testing.T) {
	x, _, p := h8Open(t, "lost", "ok")
	h8Set(t, x, "v1\n")
	h8Save(x)
	for _, step := range []string{"undo", "check", "reload", "redo"} {
		switch step {
		case "undo":
			h8Undo(t, x)
		case "check":
			x.doc.CheckDisk()
		case "reload":
			x.doc.Reload()
			x.doc.WaitSave()
		case "redo":
			h8Redo(t, x) // "v1\n" again: the lost save's text, not the file's
		}
		// R106 (6), front ruling 2026-11-26: a reload from disk retires
		// the save in doubt (its late landing is an outside change); before
		// it, the doubt is current and the close asks, as ever
		if retired := step == "reload" || step == "redo"; retired {
			if x.doc.InDoubt() {
				t.Fatalf("after %s: the reload did not retire the save in doubt", step)
			}
		} else if !x.doc.InDoubt() || !x.doc.Unwritten() || !x.doc.SaveOwed() {
			t.Fatalf("after %s: InDoubt=%v Unwritten=%v SaveOwed=%v", step, x.doc.InDoubt(), x.doc.Unwritten(), x.doc.SaveOwed())
		}
		h8Check(t, x, p, step)
	}
	h8Save(x)
	if x.doc.InDoubt() || x.doc.Unwritten() {
		t.Fatalf("after a save that succeeded: InDoubt=%v Unwritten=%v", x.doc.InDoubt(), x.doc.Unwritten())
	}
	h8Check(t, x, p, "saved", true)
}
