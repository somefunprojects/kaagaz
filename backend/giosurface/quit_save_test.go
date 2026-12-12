package giosurface

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// slowSaveStore is the real store on a slow disk.
type slowSaveStore struct{ filestore.Local }

func (s slowSaveStore) Replace(ctx context.Context, name string, e filestore.Expect, h filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	time.Sleep(300 * time.Millisecond)
	return s.Local.Replace(ctx, name, e, h, b, o)
}

func (slowSaveStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, filestore.ErrNoWatch
}

// quitSave is Main's surface on Gio's own router, over a file on disk: what
// a quit finds, without the window.
type quitSave struct {
	path   string
	s      *surface
	doc    *view.Document
	router input.Router
	ops    op.Ops
	now    time.Time
	close  *closer
}

func newQuitSave(dir string) (*quitSave, error) {
	q := &quitSave{path: filepath.Join(dir, "f.txt"), now: time.Unix(1_700_000_000, 0)}
	if err := os.WriteFile(q.path, []byte("old\n"), 0o600); err != nil {
		return nil, err
	}
	doc, err := view.OpenDocument(context.Background(), slowSaveStore{}, q.path, buffer.Options{})
	if err != nil {
		return nil, err
	}
	ed := view.NewEditor(doc, testFont)
	q.doc = doc
	q.s = &surface{ofMain: true, client: ed, renderer: newRenderer(false)}
	q.close = newCloser(func() { // as bareOptions in cmd/dt
		doc.WaitSave()
		ed.Close()
		doc.Close()
	})
	q.frame()
	q.frame() // focused now
	return q, nil
}

func (q *quitSave) frame() {
	q.ops.Reset()
	q.s.build(layout.Context{
		Ops: &q.ops, Now: q.now, Source: q.router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rigSize),
	}, q.now, rigSize)
	q.router.Frame(&q.ops)
}

// typeSaveType is typing, cmd-S, and typing again, as Gio queues them: the
// client hears none of it before the next frame.
func (q *quitSave) typeSaveType() {
	q.router.Queue(
		key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: "new "},
		key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Press},
		key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: "unsaved "},
	)
}

// R73.1: the save the person asked for before the quit is on disk when the
// close path has returned, with the text typed before it; what was typed
// after it is not saved for them.
func TestASaveAskedBeforeTheQuitIsFinished(t *testing.T) {
	for _, route := range []struct {
		name    string
		started bool
		quit    func(*closer)
	}{
		{"termination", false, func(*closer) { willTerminate(); eventMu.Unlock() }},
		{"the window closed", false, func(c *closer) { c.run() }}, // what Main's goroutine does
		{"termination, the save already started", true, func(*closer) { willTerminate(); eventMu.Unlock() }},
		{"the window closed, the save already started", true, func(c *closer) { c.run() }},
	} {
		t.Run(route.name, func(t *testing.T) {
			q, err := newQuitSave(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			mainCloser.Store(q.close)
			defer mainCloser.Store(nil)
			q.typeSaveType()
			if route.started {
				q.frame()
				if !q.doc.Busy() {
					t.Fatal("the rig's save did not start")
				}
			}
			route.quit(q.close)
			if got, err := os.ReadFile(q.path); err != nil || string(got) != "new old\n" {
				t.Errorf("after the quit the file holds %q (%v), want %q", got, err, "new old\n")
			}
		})
	}
}
