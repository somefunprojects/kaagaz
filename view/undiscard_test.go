package view

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Review N1 and N2: Undiscard with no discard standing (a multibuffer
// taking an open tab calls it: a search, a review, a lookup list) leaves
// the person's saves alone. N1: a cmd-S under way still lands as saved.
// N2: a cmd-S queued behind it still runs and lands; its ticket never
// answers "running" for ever.
func TestUndiscardWithNoDiscardLeavesSavesAlone(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\ntwo\n")
	st := &replaceHoldStore{reached: make(chan struct{}), release: make(chan struct{})}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	r39Type(t, d, "two", "first ")
	t1, ok := d.SaveTicket(false)
	if !ok {
		t.Fatal("premise: no save")
	}
	select {
	case <-st.reached:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: the save never reached the store")
	}
	r39Type(t, d, "one", "second ")
	t2, ok := d.SaveTicket(false) // queued behind the first
	if !ok {
		t.Fatal("premise: no queued save")
	}
	if o, _ := d.Outcome(t2); o != SaveQueued {
		t.Fatalf("premise: the second save is %v, not queued", o)
	}

	d.Undiscard() // no discard stands: a results tab took the open document

	if o, _ := d.Outcome(t1); o != SaveRunning {
		t.Fatalf("N1: the save under way became %v", o)
	}
	if st, _ := d.Status(); st != SaveSaving {
		t.Fatalf("N1: status %v, want saving", st)
	}
	close(st.release)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if o, why := d.WaitTicket(ctx, t1); o != SaveLanded {
		t.Fatalf("N1: the first save ended %v (%q), want landed", o, why)
	}
	if o, why := d.WaitTicket(ctx, t2); o != SaveLanded {
		t.Fatalf("N2: the queued save ended %v (%q), want landed", o, why)
	}
	d.WaitSave()
	if got := readFile(t, p); got != "second one\nfirst two\n" {
		t.Fatalf("the file holds %q", got)
	}
	if st, why := d.Status(); st != SaveSaved || d.Modified() {
		t.Fatalf("status %v %q, Modified %v: want saved", st, why, d.Modified())
	}
}
