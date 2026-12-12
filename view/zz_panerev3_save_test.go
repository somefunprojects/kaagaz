package view

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Pane review 3: "under extreme load cmd-S in pane-mark-receipt never saved".
//
// A save is "in flight" from cmd-S until the look at the file that follows
// the write has ended (Document.write: d.look runs before d.inFlight = nil).
// But the write's success is published before that look: the buffer is
// marked saved and the state is SaveSaved, so the strip says the file is
// saved and Modified() is false while Stat and Leftovers still run. A cmd-S
// in that window (Document.save, case d.inFlight != nil) starts nothing,
// queues nothing (unlike a save asked during a reload: d.asked) and says
// nothing: the strip never showed "saving…" for it and no message follows.
// On a slow medium, or a loaded machine, the window is as long as the
// store's listing takes.

// lookGateStore lets Replace through and holds the listing that follows it.
type lookGateStore struct {
	filestore.Local
	hold    chan struct{} // closed: Leftovers no longer waits
	entered chan struct{} // a Leftovers call is waiting
	armed   chan struct{} // closed once the test wants listings held
}

// Changed (R43): the look after a save no longer lists leftovers; the gate
// holds its first call to the store, Stat, instead.
func (g *lookGateStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	select {
	case <-g.armed:
		select {
		case g.entered <- struct{}{}:
		default:
		}
		<-g.hold
	default:
	}
	return g.Local.Stat(ctx, name)
}

func (g *lookGateStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return func() {}, nil
}

func TestZZPanerev3SaveAskedAfterTheWriteIsNotLost(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeFile(t, p, "text\n", 0o644)
	g := &lookGateStore{hold: make(chan struct{}), entered: make(chan struct{}, 1), armed: make(chan struct{})}
	x := openFile(t, g, p)
	close(g.armed)

	x.typ("a")
	x.do("file.save")
	select {
	case <-g.entered: // written; the look after the save is listing
	case <-time.After(10 * time.Second):
		t.Fatal("the save did not reach its look")
	}
	if got := readFile(t, p); got != "atext\n" {
		t.Fatalf("file %q: the first save is not on disk", got)
	}
	if x.doc.Modified() {
		t.Fatal("the first save is on disk but the document says modified: not the window under test")
	}

	// the reader sees a saved file, types and saves again
	x.typ("b")
	during := x.status()
	x.do("file.save")
	x.frame()
	asked := x.status()
	msg := x.ed.Message()

	close(g.hold)
	x.doc.WaitSave()
	x.frame()
	if got := readFile(t, p); got == "abtext\n" {
		return // the save asked for was made once the first had ended
	}
	told := strings.Contains(asked, "saving") || strings.Contains(strings.ToLower(msg), "sav")
	if !told {
		t.Errorf("cmd-S pressed while the strip said %q did nothing and said nothing: strip after it %q, message %q, file %q, strip now %q",
			during, asked, msg, readFile(t, p), x.status())
	}
}
