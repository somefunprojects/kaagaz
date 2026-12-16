package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// A search results tab's header says "changed since search" exactly while
// a file it holds is on disk not as it was when its excerpts were made, or
// is gone (the owner's floor: coming back, the first frame says truly
// whether the results are out of date). No refresh: a sign only.

const rcSign = "changed since search"

// rcSearch is a workspace (a.go open) with the search for "beta" shown:
// excerpts of a.go and b.go.
func rcSearch(t *testing.T) (*Workspace, *surface) {
	t.Helper()
	w, s, f := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1400} // room for the whole header
	f.res["beta"] = hits(false, false, "a.go:1", "b.go:1")
	s.search()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	s.settle()
	mb := w.listResults()
	if mb == nil || mb.by != byShow+"search" {
		t.Fatalf("premise: no search results tab: %q", w.Message())
	}
	if h := rcHead(s); !strings.Contains(h, "files live") || strings.Contains(h, rcSign) {
		t.Fatalf("premise: header after the search:\n%s", h)
	}
	rcWakes(t, w)
	return w, s
}

// rcWoken counts the editor's asks for a frame (its wake), from rcWakes on.
var rcWoken atomic.Int64

// rcWakes counts w's wakes from now, before anything the test changes.
func rcWakes(t *testing.T, w *Workspace) {
	rcWoken.Store(0)
	w.SetWake(func() { rcWoken.Add(1) })
	t.Cleanup(func() { w.SetWake(func() {}) })
}

// rcHead is every string the last frame painted.
func rcHead(s *surface) string { return strings.Join(s.c.texts, "\n") }

// rcDoc is the document the workspace holds for name.
func rcDoc(t *testing.T, w *Workspace, name string) *view.Document {
	t.Helper()
	tb := w.tabs[name]
	if tb == nil {
		t.Fatalf("premise: %s not held", name)
	}
	return tb.doc
}

// rcWrite writes name on disk (an agent's write) and has its document look.
func rcWrite(t *testing.T, w *Workspace, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(w.cfg.Root, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	rcDoc(t, w, name).CheckDisk()
}

// rcHash is d's SeenHash.
func rcHash(d *view.Document) filestore.Hash { h, _ := d.SeenHash(); return h }

// rcAsked frames only as the editor asks (its wake), as a window left on
// screen with no input does, until done holds and a quiet 300 ms passes.
func rcAsked(t *testing.T, w *Workspace, s *surface, done func() bool) {
	t.Helper()
	seen := int64(0)
	var at time.Time
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if n := rcWoken.Load(); n != seen {
			seen = n
			s.frame()
		}
		switch {
		case !done():
			at = time.Time{}
		case at.IsZero():
			at = time.Now()
		case time.Since(at) > 300*time.Millisecond:
			return
		}
	}
	t.Fatal("the documents never came to the state waited for")
}

// rcStill waits with no frames at all (hidden) until done holds.
func rcStill(t *testing.T, done func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if done() {
			time.Sleep(100 * time.Millisecond)
			return
		}
	}
	t.Fatal("the documents never came to the state waited for, with no frames")
}

func rcMoved(d *view.Document, was filestore.Hash) func() bool {
	return func() bool {
		st, _ := d.Status()
		return rcHash(d) != was || st == view.SaveDiskChanged
	}
}

func rcEdit(t *testing.T, d *view.Document, at int, text string) {
	t.Helper()
	bs := d.Buf.Snapshot()
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: at, End: at, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
}

// Left on screen, no input: an agent writes a held file (one read for
// the results only, and one open as a tab); the frames the editor asks
// for say so.
func TestResultsChangedOnScreen(t *testing.T) {
	for _, name := range []string{"b.go", "a.go"} {
		t.Run(name, func(t *testing.T) {
			w, s := rcSearch(t)
			d := rcDoc(t, w, name)
			was := rcHash(d)
			rcWrite(t, w, name, "beta changed by an agent\n")
			rcAsked(t, w, s, rcMoved(d, was))
			if h := rcHead(s); !strings.Contains(h, rcSign) {
				t.Fatalf("%s written: the header does not say %q:\n%s", name, rcSign, h)
			}
		})
	}
}

// Hidden while the agent writes (no frames), then shown: the one frame
// before he sees it says so.
func TestResultsChangedHiddenThenShown(t *testing.T) {
	w, s := rcSearch(t)
	d := rcDoc(t, w, "b.go")
	was := rcHash(d)
	w.SetFrameLive(false)
	rcWrite(t, w, "b.go", "beta changed while hidden\n")
	rcStill(t, rcMoved(d, was))
	w.SetFrameLive(true)
	s.frame()
	if h := rcHead(s); !strings.Contains(h, rcSign) {
		t.Fatalf("shown again: the first frame does not say %q:\n%s", rcSign, h)
	}
}

// Changed, then changed back to the bytes searched: no sign (not sticky).
func TestResultsChangedBack(t *testing.T) {
	w, s := rcSearch(t)
	d := rcDoc(t, w, "b.go")
	was := rcHash(d)
	rcWrite(t, w, "b.go", "beta for a while\n")
	rcAsked(t, w, s, rcMoved(d, was))
	if h := rcHead(s); !strings.Contains(h, rcSign) {
		t.Fatalf("changed: no sign:\n%s", h)
	}
	rcWrite(t, w, "b.go", "beta one\nbeta two\n")
	rcAsked(t, w, s, func() bool { st, _ := d.Status(); return rcHash(d) == was && st != view.SaveDiskChanged })
	if h := rcHead(s); strings.Contains(h, rcSign) {
		t.Fatalf("back to the bytes searched: the sign stays:\n%s", h)
	}
}

// His unsaved edits are the buffer, not the disk: no sign. The disk
// changed under them: the sign.
func TestResultsChangedUnderHisEdits(t *testing.T) {
	w, s := rcSearch(t)
	d := rcDoc(t, w, "a.go")
	was := rcHash(d)
	rcEdit(t, d, d.Buf.Snapshot().Text().Len(), "mine\n")
	rcAsked(t, w, s, d.Modified)
	if h := rcHead(s); strings.Contains(h, rcSign) || !d.Modified() {
		t.Fatalf("his unsaved edit, the disk as searched: the sign shows:\n%s", h)
	}
	rcWrite(t, w, "a.go", "agent\n"+searchA)
	rcAsked(t, w, s, rcMoved(d, was))
	if h := rcHead(s); !strings.Contains(h, rcSign) {
		t.Fatalf("the disk changed under his edit: no sign:\n%s", h)
	}
}

// His own save changed the disk: that is true, and said.
func TestResultsChangedHisSave(t *testing.T) {
	w, s := rcSearch(t)
	d := rcDoc(t, w, "b.go")
	was := rcHash(d)
	rcEdit(t, d, 0, "mine ")
	if !d.Save(false) {
		t.Fatal("premise: the save not begun")
	}
	rcAsked(t, w, s, func() bool { return rcHash(d) != was && !d.Modified() })
	if h := rcHead(s); !strings.Contains(h, rcSign) {
		t.Fatalf("saved: no sign:\n%s", h)
	}
}

// A held file deleted: the sign.
func TestResultsChangedDeleted(t *testing.T) {
	w, s := rcSearch(t)
	d := rcDoc(t, w, "b.go")
	if err := os.Remove(filepath.Join(w.cfg.Root, "b.go")); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	rcAsked(t, w, s, rcMoved(d, rcHash(d)))
	if h := rcHead(s); !strings.Contains(h, rcSign) {
		t.Fatalf("deleted: no sign:\n%s", h)
	}
}

// The file tab of a held document closed, the results left open: still
// true, no panic.
func TestResultsChangedFileTabClosed(t *testing.T) {
	w, s := rcSearch(t)
	d := rcDoc(t, w, "a.go")
	was := rcHash(d)
	if err := w.CloseFile(s.h, "a.go"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	rcWakes(t, w) // anew: the close settled with frames
	if w.listResults() == nil {
		t.Fatal("premise: the results closed with the file tab")
	}
	if h := rcHead(s); strings.Contains(h, rcSign) {
		t.Fatalf("closed, nothing changed: the sign shows:\n%s", h)
	}
	rcWrite(t, w, "a.go", "beta, after the close\n")
	rcAsked(t, w, s, rcMoved(d, was))
	if h := rcHead(s); !strings.Contains(h, rcSign) {
		t.Fatalf("file tab closed, then written: no sign:\n%s", h)
	}
}

// Not a search's results (a list opened by code, as a lookup's): never
// the words, whatever changes.
func TestResultsChangedNotForOtherLists(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1400}
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if h := rcHead(s); !strings.Contains(h, "files live") {
		t.Fatalf("premise: no results header:\n%s", h)
	}
	rcWakes(t, w)
	d := rcDoc(t, w, "b.go")
	was := rcHash(d)
	rcWrite(t, w, "b.go", "beta changed by an agent\n")
	rcAsked(t, w, s, rcMoved(d, was))
	if h := rcHead(s); strings.Contains(h, rcSign) {
		t.Fatalf("a list not a search's says %q:\n%s", rcSign, h)
	}
}
