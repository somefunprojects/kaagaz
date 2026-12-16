package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// Review failing tests for t3/results-changed-sign.
// Helpers reuse the rc* helpers in ui/results_changed_test.go.

func zzRunSearch(t *testing.T, w *Workspace, s *surface, f *fakeSearch, q string, res wire.LookupResult) {
	t.Helper()
	f.mu.Lock()
	f.res[q] = res
	f.mu.Unlock()
	s.search()
	s.typ(q)
	s.press(port.KeyEnter, 0)
	s.settle()
}

// User sees "+1" instead of "changed since search" in the search results header at normal split width.
// mbTitleOf appends " · changed since search" to one plain non-Warn counter with no shorter form
// (ui/frame.go:1919), so at the default 1100x1400 split-pane width (~550px per pane) with a normal
// identifier query, LayoutHeader collapses the whole counter to "+1".
func TestZZRevResultsChangedDefaultWidthSignHidden(t *testing.T) {
	q := "searchChangedSince"
	w, s, f := newSearchIn(t, map[string]string{
		"a.go": "func " + q + "() {}\n",
		"b.go": "var _ = " + q + "\n",
	})
	// Default surface size: 1100x1400 (two ~550px panes).
	zzRunSearch(t, w, s, f, q, hits(false, false, "a.go:1", "b.go:1"))
	rcWakes(t, w)
	d := rcDoc(t, w, "b.go")
	was := rcHash(d)
	rcWrite(t, w, "b.go", "var _ = "+q+" // changed by agent\n")
	rcAsked(t, w, s, rcMoved(d, was))
	if h := rcHead(s); !strings.Contains(h, rcSign) {
		t.Fatalf("at default 1100px split width with query %q, header hides %q:\n%s", q, rcSign, h)
	}
}

// User sees "changed since search" stay stuck on forever after re-running the search while a held
// file's disk change is waiting to merge (EndsEarly's 2s settleCut wait, or settleRead).
// fill() resets p.searched and calls searchMoved(), which records the stale pre-merge SeenHash;
// once the merge finishes, SeenHash != recorded hash forever even though nothing changed since re-search.
func TestZZRevResultsChangedRerunDuringTruncateWaitSticks(t *testing.T) {
	w, s, f := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1400}
	zzRunSearch(t, w, s, f, "beta", hits(false, false, "a.go:1", "b.go:1"))
	rcWakes(t, w)
	d := rcDoc(t, w, "b.go")
	was := rcHash(d)

	// Delete line 2 of b.go ("beta one\nbeta two\n" -> "beta one\n"): EndsEarly waits settleCut (2s).
	rcWrite(t, w, "b.go", "beta one\n")
	rcAsked(t, w, s, rcMoved(d, was))
	if h := rcHead(s); !strings.Contains(h, rcSign) {
		t.Fatalf("premise: truncated b.go missing %q:\n%s", rcSign, h)
	}

	// User sees the sign and re-runs the search during the merge wait.
	s.search()
	s.press(port.KeyEnter, 0)
	s.settle()
	// Wait for the merge to settle completely.
	rcAsked(t, w, s, func() bool {
		st, _ := d.Status()
		return rcHash(d) != was && st != view.SaveDiskChanged && !d.Busy()
	})
	if h := rcHead(s); strings.Contains(h, rcSign) {
		t.Fatalf("re-ran search while truncated file waited to merge; after merge settled header still says %q:\n%s", rcSign, h)
	}
}

// User sees "changed since search" stuck on forever on a brand-new search tab when an already-open
// file tab had a pending disk write (waiting in EndsEarly's 2s settleCut) before the search ran.
func TestZZRevResultsChangedFirstSearchWhilePendingSticks(t *testing.T) {
	w, s, f := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1400}
	da := rcDoc(t, w, "a.go")
	was := rcHash(da)

	// Agent deletes trailing lines of open tab a.go BEFORE the search runs.
	rcWrite(t, w, "a.go", "alpha beta\n")
	rcWakes(t, w)
	rcAsked(t, w, s, rcMoved(da, was))

	// Now user runs a brand-new search for "beta" (after the disk write).
	zzRunSearch(t, w, s, f, "beta", hits(false, false, "a.go:1", "b.go:1"))
	// Wait for a.go's merge to settle completely.
	rcAsked(t, w, s, func() bool {
		st, _ := da.Status()
		return rcHash(da) != was && st != view.SaveDiskChanged && !da.Busy()
	})
	if h := rcHead(s); strings.Contains(h, rcSign) {
		t.Fatalf("brand-new search after disk write settled with false %q:\n%s", rcSign, h)
	}
}

// User sees no "changed since search" sign when a held file whose last save failed (Status() == SaveFailed)
// is written on disk by an agent. Document.Status() returns SaveFailed instead of SaveDiskChanged while
// ext.pending is true, so searchMoved() misses it on frame 1 (and poll() never starts MergeDisk either).
func TestZZRevResultsChangedMaskedBySaveFailed(t *testing.T) {
	w, s, f := newSearchIn(t, map[string]string{
		"a.go":     searchA,
		"sub/c.go": "beta sub one\nbeta sub two\n",
	})
	s.size = port.Point{X: 1800, Y: 1400}

	// Open sub/c.go, make an edit, and fail a save by making sub/ read-only.
	if err := w.Open(s.h, "sub/c.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	subDir := filepath.Join(w.cfg.Root, "sub")
	if err := os.Chmod(subDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(subDir, 0o755) })
	d := rcDoc(t, w, "sub/c.go")
	rcEdit(t, d, d.Buf.Snapshot().Text().Len(), "unsaved\n")
	if !d.Save(false) {
		t.Fatal("premise: save did not start")
	}
	s.settle()
	if st, _ := d.Status(); st != view.SaveFailed {
		t.Fatalf("premise: expected SaveFailed, got %v", st)
	}
	if err := os.Chmod(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Run search holding a.go and sub/c.go.
	zzRunSearch(t, w, s, f, "beta", hits(false, false, "a.go:1", "sub/c.go:1"))
	rcWakes(t, w)

	// Agent writes sub/c.go while hidden, then editor is shown.
	w.SetFrameLive(false)
	rcWrite(t, w, "sub/c.go", "beta sub changed by agent\n")
	rcStill(t, d.CanMergeDisk)
	w.SetFrameLive(true)
	s.frame()
	if h := rcHead(s); !strings.Contains(h, rcSign) {
		st, _ := d.Status()
		t.Fatalf("file with prior SaveFailed changed on disk (CanMergeDisk=%v, Status=%v): first frame missing %q:\n%s",
			d.CanMergeDisk(), st, rcSign, h)
	}
}
