package view

import (
	"context"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// small (rule S late commit de707e6ed, (1)): lookPanicked now marks
// lookOwed. A look that panicked earlier (a host store's Read, here every
// read made by a look) leaves a look owed; the next save lands, its own look
// is vouched for by the store (Stat, no read), and end() drains the owed
// look, whose read panics inside the save's flight. flightPanicked then
// says "Not saved: internal error ... save again" and SaveOwed is true for a
// save whose bytes are on disk and whose ticket landed: a close path is told
// the person's save is still owed.
//
// On de707e6ed^ nothing is owed after the first panic, end() runs no look,
// and the landed save reports nothing owed.
//
// Promise attacked: flightPanicked ends a flight "as one that failed would"
// - but this flight's save did not fail; only the owed look after it did.
func TestZZRSLOwedLookPanicAfterLandedSaveSaysNotSaved(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.go")
	writeAside(t, p, "base\n")
	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	var panics atomic.Int32
	d.SetOnPanic(func(string, any, []byte) { panics.Add(1) })
	st.mu.Lock()
	st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) {
		if strings.Contains(string(debug.Stack()), "lookOnce") {
			panic("rsl: a look's read panics")
		}
	}
	st.mu.Unlock()

	// An event look panics (a host's store): a look is owed from now.
	func() {
		defer func() { _ = recover() }()
		d.CheckDisk()
	}()

	s := d.Buf.Snapshot()
	cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: s.Text().Len(), Text: "mine\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	tk, ok := d.SaveTicket(false)
	if !ok {
		t.Fatal("premise: the save started")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, _ := d.WaitTicket(ctx, tk)
	deadline := time.Now().Add(2 * time.Second)
	for d.Busy() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // flightPanicked's late look, if any
	if data, _ := os.ReadFile(p); string(data) != "mine\n" || out != SaveLanded {
		t.Fatalf("premise: the save landed (outcome %v, disk %q)", out, data)
	}
	if f := d.SaveFailure(); f != "" || d.SaveOwed() {
		t.Fatalf("the save landed (ticket %v, disk holds its text) but the document says %q, SaveOwed=%v (panics=%d)", out, f, d.SaveOwed(), panics.Load())
	}
}
