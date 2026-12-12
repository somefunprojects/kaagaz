package view

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// R106's general rule (the file holding exactly the buffer's text makes the
// tab clean) decided on one snapshot of the buffer and marked another
// saved: a keystroke between the two was called saved, never written. No
// folder link here: an outside write of the buffer's very bytes (an agent
// writing what the person typed) is the trigger. The seam holdsDecided
// lands the keystroke between the decision and its commit, every run.
//
// After it, the keystroke must be unsaved (Modified), not on disk, and
// survive the next outside change (a clean tab would take that file whole).
func holdsDecidedCase(t *testing.T, find func(d *Document)) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\n")
	s := &seStore{}
	d, err := OpenDocument(context.Background(), s, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	r39Type(t, d, "one", "x")
	writeAside(t, p, "xone\n") // another program writes exactly the buffer's text
	var once sync.Once
	holdsDecided = func(x *Document) {
		if x == d {
			once.Do(func() { r39Type(t, d, "xone", "y") })
		}
	}
	t.Cleanup(func() { holdsDecided = nil })
	find(d)
	holdsDecided = nil
	if got := r39Text(d); got != "yxone\n" {
		t.Fatalf("premise: the keystroke did not land at the seam: %q", got)
	}
	if !d.Modified() {
		t.Fatal(`the keystroke "y", never written, is marked saved`)
	}
	if got := readFile(t, p); got != "xone\n" {
		t.Fatalf("the file changed: %q", got)
	}
	writeAside(t, p, "three\n") // the next outside change
	for range 3 {
		d.CheckDisk()
		if d.MergeDisk(Agent) {
			d.WaitSave()
		}
	}
	if got := r39Text(d); !strings.Contains(got, "y") {
		t.Fatalf("the keystroke was lost to the next outside change: %q", got)
	}
}

// The look's branch (lookLanded's holds-buffer case).
func TestZZHoldsDecidedKeystrokeInLook(t *testing.T) {
	holdsDecidedCase(t, func(d *Document) { d.CheckDisk() })
}

// The merge's branch (merge's holds-buffer branch), as the
// reviewer's TestZZR109HoldsBufferKeystrokeMarkedSaved hits it by chance.
func TestZZHoldsDecidedKeystrokeInMerge(t *testing.T) {
	holdsDecidedCase(t, func(d *Document) { d.merge(context.Background(), Agent) })
}
