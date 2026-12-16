package ui

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Review round 2 failing tests for t3/results-changed-sign (head 2e68d7bf9).
// Helpers reuse the rc* / zzRunSearch helpers in ui/results_changed_test.go
// and ui/zz_rev_results_changed_test.go.

// User sees "changed" on the key line while viewing a file tab or an unchanged
// search tab when a different search results tab on the hidden side (LayoutFile
// or narrow single-pane mode) holds a file that changed on disk.
// ui/frame.go paintHeaders calls mbCounterOf and appends to w.lay.carry even
// when r.Dx() <= 0 (the results tab's side is not shown).
func TestZZRev2ResultsChangedHiddenSideKeyLineLeak(t *testing.T) {
	t.Run("over_file_tab", func(t *testing.T) {
		w, s := rcSearch(t)
		w.msgAt = time.Now().Add(-msgFor - time.Hour)
		// Switch to one-pane layout focused on the file tab a.go; the search tab on paneRight is hidden.
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneLeft)
		s.frame()
		if visible(w.lay.body[paneRight]) || w.lay.head[paneRight].Dx() > 0 {
			t.Fatalf("premise: results side should be hidden in LayoutFile (head=%v body=%v)", w.lay.head[paneRight], w.lay.body[paneRight])
		}
		if rcSignPainted(s) {
			t.Fatalf("premise: unchanged hidden results leaked sign:\n%s", rcHead(s))
		}

		// Agent modifies b.go (held only by the hidden search results tab on paneRight).
		d := rcDoc(t, w, "b.go")
		was := rcHash(d)
		rcWrite(t, w, "b.go", "beta changed behind file tab\n")
		rcAsked(t, w, s, rcMoved(d, was))
		s.frame()

		if rcSignPainted(s) {
			t.Fatalf("hidden results tab on inactive side leaked %q onto file tab's key line:\n%s", "changed", rcHead(s))
		}
	})

	t.Run("over_unchanged_search_tab", func(t *testing.T) {
		w, s, f := newSearchIn(t, map[string]string{
			"a1.go": "alpha one\n",
			"a2.go": "alpha two\n",
			"b1.go": "beta one\n",
			"b2.go": "beta two\n",
		})
		if err := w.Open(s.h, "a1.go", nil); err != nil {
			t.Fatal(err)
		}
		s.settle()
		s.size = port.Point{X: 1100, Y: 900}
		// Search "alpha" -> results tab on paneRight; move it to paneLeft.
		zzRunSearch(t, w, s, f, "alpha", hits(false, false, "a1.go:1", "a2.go:1"))
		w.moveTab(s.h, paneLeft)
		s.frame()
		// Focus a1.go on paneLeft and search "beta" -> goes to paneRight.
		w.focusSide(s.h, paneLeft)
		w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a1.go"]))
		zzRunSearch(t, w, s, f, "beta", hits(false, false, "b1.go:1", "b2.go:1"))
		// Switch paneLeft to the unchanged "alpha" results tab, and enable LayoutFile focused on paneLeft.
		for _, p := range w.results() {
			if p.title == "alpha" {
				w.switchTo(s.h, paneLeft, w.resultsTab(p))
			}
		}
		w.msgAt = time.Now().Add(-msgFor - time.Hour)
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneLeft)
		s.frame()
		if v := w.sides[paneLeft].cur; v == nil || v.kind != kindResults || v.res.title != "alpha" {
			t.Fatalf("premise: expected unchanged search tab 'alpha' shown on paneLeft, got %+v", v)
		}

		// Modify b1.go (held only by hidden "beta" tab on paneRight).
		db := rcDoc(t, w, "b1.go")
		was := rcHash(db)
		rcWrite(t, w, "b1.go", "beta one\nbeta changed while hidden\n")
		rcAsked(t, w, s, rcMoved(db, was))
		s.frame()

		if rcSignPainted(s) {
			t.Fatalf("hidden 'beta' results tab leaked 'changed' onto unchanged 'alpha' results tab:\n%s", rcHead(s))
		}
	})

	t.Run("narrow_one_pane_over_file_tab", func(t *testing.T) {
		w, s := rcSearch(t)
		w.msgAt = time.Now().Add(-msgFor - time.Hour)
		// Default LayoutSplit, narrowed so only the focused pane (paneLeft = a.go) fits.
		w.focusSide(s.h, paneLeft)
		s.size = port.Point{X: 200, Y: 900}
		s.frame()
		if visible(w.lay.body[paneRight]) || w.lay.head[paneRight].Dx() > 0 {
			t.Fatalf("premise: expected paneRight hidden at 200px, head=%v body=%v", w.lay.head[paneRight], w.lay.body[paneRight])
		}
		d := rcDoc(t, w, "b.go")
		was := rcHash(d)
		rcWrite(t, w, "b.go", "beta changed in narrow one-pane\n")
		rcAsked(t, w, s, rcMoved(d, was))
		s.frame()
		if rcSignPainted(s) {
			t.Fatalf("hidden results tab on narrow collapsed side leaked 'changed' onto file tab:\n%s", rcHead(s))
		}
	})
}

type rcGateStore struct {
	filestore.Store
	mu     sync.Mutex
	skip   map[string]int
	gate   map[string]chan struct{}
	onRead map[string]func()
}

func (g *rcGateStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	key := filepath.Base(name)
	g.mu.Lock()
	if g.skip[key] > 0 {
		g.skip[key]--
		g.mu.Unlock()
		return g.Store.Read(ctx, name)
	}
	ch := g.gate[key]
	cb := g.onRead[key]
	if ch != nil {
		delete(g.gate, key)
	}
	if cb != nil {
		delete(g.onRead, key)
	}
	g.mu.Unlock()
	if cb != nil {
		cb()
	}
	if ch != nil {
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		}
	}
	return g.Store.Read(ctx, name)
}

// TestZZRev2ResultsChangedDeletedWhileLoading stays unmerged on
// wip/review/rev2-results-changed-sign 14cfa59ce: a file deleted while the tab's
// first read is in flight is the accepted window (ui/DECISIONS.md).
