package view

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Reviewer (save-entry-race review 2): the discard's reload decides "the
// discard still stands" in one d.mu section and replaces the buffer
// (Buf.Apply) after it, outside the lock. HeadOnly stops a keystroke in
// between, but Undiscard (the close prompt's Cancel, a tab shown again:
// ui closemodal.go, buffers.go) changes no revision: the reload goes on,
// the person's text is replaced by the file's and the tab is marked clean
// although the discard was taken back.
//
// No seam sits between the check and the Apply. The order is forced by
// waiting until the reload goroutine is inside Buf.Apply (a whole-text
// replace of a large file is slow) and taking the discard back there; the
// test checks that the reload had not committed when Undiscard returned
// (else the try does not count and is run again).
func TestZZDtcUndiscardDuringDiscardReload(t *testing.T) {
	for try := range 5 {
		if undiscardTry(t) {
			return
		}
		t.Logf("try %d: the order was not forced; again", try)
	}
	t.Fatal("premise: Undiscard never landed between the discard's check and its Apply")
}

func undiscardTry(t *testing.T) (forced bool) {
	p := filepath.Join(t.TempDir(), "f.txt")
	var b strings.Builder
	long := strings.Repeat("x", 4096)
	for range 2000 {
		b.WriteString(long + "\n")
	}
	writeAside(t, p, b.String())
	d, err := OpenDocument(context.Background(), &seStore{}, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	r39Type(t, d, "xxxx", "mine ")
	before := d.Buf.Snapshot().Rev()

	d.Discard()
	if !waitStack(").Apply(", 10*time.Second, "reloadFn") {
		t.Fatal("premise: the discard's reload never reached Buf.Apply")
	}
	d.Undiscard() // Cancel: the text is the person's again
	if d.Buf.Snapshot().Rev() != before {
		d.WaitSave()
		return false // the reload committed before Undiscard: not the order wanted
	}
	d.WaitSave()
	if got := r39Text(d); !strings.HasPrefix(got, "mine ") {
		t.Fatalf("the discard was taken back (Undiscard) before the reload committed, yet the file's text replaced the person's (text starts %q; modified %v; kept %d)", got[:8], d.Modified(), d.CloseState().Kept)
	}
	return true
}
