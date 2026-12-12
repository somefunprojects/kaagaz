package ui

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// rev2f5Gate is the local disk, with reads of one name held while armed.
type rev2f5Gate struct {
	filestore.Local
	armed   *atomic.Bool
	suffix  string
	entered chan struct{}
	release chan struct{}
}

func (g rev2f5Gate) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if g.armed.Load() && strings.HasSuffix(name, g.suffix) {
		select {
		case g.entered <- struct{}{}:
		default:
		}
		<-g.release
	}
	return g.Local.Read(ctx, name)
}

// Unwrap: the store under it is the local disk (reviewOff).
func (g rev2f5Gate) Unwrap() filestore.Store { return g.Local }

func rev2f5OpenWith(r *fabRig, first string, store filestore.Store) {
	r.t.Helper()
	l, err := OpenLoop(LoopOptions{Root: r.root, StateDir: r.state, Open: first, Font: testFont(), ManualAgent: true, Store: store})
	if err != nil {
		r.t.Fatal(err)
	}
	r.l = l
	r.s = newSurface(r.t, l.W)
	r.s.settle()
	if l.W.rv.shown == nil {
		r.t.Fatalf("review did not load: msg=%q", l.W.Message())
	}
}

// Q2: goneSure is the last committed look's. The file is re-created by an
// agent and the look that will see it is held (it has not committed). The
// person ticks the deletion item: the tick is taken on a file that has
// content on disk. Once the look lands, the tick must not stand on a file
// that is there.
func TestZZRev2F5StaleGoneTick(t *testing.T) {
	r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "d.txt": "d1\nd2\nd3\n"})
	r.write("d.txt", "d1\nD2\nd3\n")
	var armed atomic.Bool
	g := rev2f5Gate{Local: filestore.Local{Poll: time.Hour}, armed: &armed, suffix: string(filepath.Separator) + "d.txt", entered: make(chan struct{}, 1), release: make(chan struct{})}
	rev2f5OpenWith(r, "n.txt", g)
	defer r.close()
	w := r.l.W
	r.rm("d.txt")
	tb := w.tabs["d.txt"]
	if tb == nil || !tb.doc.Gone(tb.doc.Buf.Snapshot().Rev()) {
		t.Fatalf("premise: d.txt's tab is not Gone after the delete: %s", r.summary())
	}
	_, releaseReloads := p10finHoldReloads(t)
	armed.Store(true)
	r.write("d.txt", "an agent's new text\n")
	go tb.doc.CheckDisk() // the look the watcher's event would start
	select {
	case <-g.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: the look did not reach the read")
	}
	st, msg := r.press("d.txt", "")
	windowTick := st == reviewdoc.Reviewed
	armed.Store(false)
	close(g.release)
	for i := 0; i < 100; i++ {
		r.s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	r.s.settle()
	// reloads still held: the deletion item stands over a file that is there
	for _, it := range r.items("d.txt") {
		if it.NewPath == "" && it.State == reviewdoc.Reviewed && !w.changedFolded()[it.Content] {
			t.Errorf("after the look landed (reload held): the deletion item stays ticked and unchanged over a file on disk (window tick %v, strip %q): %s", windowTick, msg, r.summary())
		}
	}
	releaseReloads()
	r.rest()
	t.Logf("after: %s", r.summary())
	for _, it := range r.items("d.txt") {
		if it.State == reviewdoc.Reviewed && !w.changedFolded()[it.Content] {
			t.Errorf("after the look and a settle: an item of d.txt is ticked over the agent's re-created file (window tick %v): %s", windowTick, r.summary())
		}
	}
	// Passed checks above: the tick shows lapsed once the look lands (self-
	// correcting). What fails is the window: Gone is the last committed
	// look's, so a held or not-yet-run look lets the tick through.
	if windowTick {
		t.Errorf("MINOR: a deletion item ticked while the file was on disk again and its look was held (strip %q)", msg)
	}
}
