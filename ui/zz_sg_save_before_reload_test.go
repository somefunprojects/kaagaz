package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

func sgItemHead(t *testing.T, w *Workspace, c reviewdoc.ContentID) view.Item {
	t.Helper()
	snap := w.ReviewComposite()
	hd, ok := snap.Head(c)
	if !ok {
		t.Fatalf("no head for content %x", c)
	}
	hi, ok := snap.Index(hd)
	if !ok {
		t.Fatalf("head id %v not in snapshot", hd)
	}
	return snap.Item(hi)
}

func sgItemMark(t *testing.T, w *Workspace, c reviewdoc.ContentID) view.MarkState {
	t.Helper()
	h := sgItemHead(t, w, c)
	for _, cell := range h.Head.Cells {
		if cell.Role == view.CellMark {
			return cell.Mark
		}
	}
	t.Fatalf("no mark cell on item head for %x", c)
	return 0
}

func sgFileMark(t *testing.T, w *Workspace, path string) view.MarkState {
	t.Helper()
	snap := w.ReviewComposite()
	for i := range snap.Len() {
		x := snap.Item(i)
		if x.Kind == view.Header && x.Head != nil && x.Head.Kind == view.HeadFile {
			if ri := snap.ItemOf(x.ID); ri != nil && ri.NewPath == path {
				for _, cell := range x.Head.Cells {
					if cell.Role == view.CellMark {
						return cell.Mark
					}
				}
			}
		}
	}
	t.Fatalf("no file head mark for %q", path)
	return 0
}

func sgOpenAndType(t *testing.T, r *clLateRig, path, text string) {
	t.Helper()
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.w.Open(r.s.h, path, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("tab open "+path, func() bool { return r.w.cur != nil && r.w.cur.path == path })
	r.s.driver().Type(text)
	r.s.frame()
}

// TestZZSGSavePastCapCopyBeforeReloadFlipsDoneAndAllowsTick checks that gating
// changedFolded() on t.doc.Modified() for past-cap copies drops the file as
// soon as Save completes (or an agent disk edit merges into a clean open tab)
// while the review reload is still in flight: ticked item/file/section boxes
// flip back to MarkDone, ReviewedDrifted() drops to 0, and markItem ticks the
// stale pre-save snapshot.
func TestZZSGSavePastCapCopyBeforeReloadFlipsDoneAndAllowsTick(t *testing.T) {
	holdNextReload := func(t *testing.T) chan struct{} {
		t.Helper()
		entered := make(chan struct{}, 4)
		release := make(chan struct{})
		var calls atomic.Int32
		was := testHookTreeRead
		testHookTreeRead = func() {
			if calls.Add(1) == 1 {
				entered <- struct{}{}
				<-release
			}
		}
		t.Cleanup(func() {
			testHookTreeRead = was
			select {
			case <-release:
			default:
				close(release)
			}
		})
		return entered
	}

	t.Run("TickedSaveBeforeReload", func(t *testing.T) {
		r := newCLLateRig(t)
		it, _ := r.w.rv.shown.Item(r.modContent)
		r.w.markItem(it)
		r.s.frame()
		if cur, _ := r.w.rv.shown.Item(r.modContent); cur.State != reviewdoc.Reviewed {
			t.Fatalf("premise: clean tick failed (state=%v msg=%q)", cur.State, r.w.Message())
		}
		sgOpenAndType(t, r, r.modPath, "/*saved-before-reload*/ ")
		if m := sgItemMark(t, r.w, r.modContent); m == view.MarkDone {
			t.Fatalf("premise: item mark stayed MarkDone while unsaved")
		}
		if r.w.ReviewComposite().ReviewedDrifted() == 0 {
			t.Fatalf("premise: ReviewedDrifted() == 0 while unsaved")
		}

		entered := holdNextReload(t)
		r.w.Document().Save(false)
		r.w.Document().WaitSave()
		r.s.until("reload started", func() bool {
			select {
			case <-entered:
				return true
			default:
				return false
			}
		})
		r.s.frame()

		if m := sgItemMark(t, r.w, r.modContent); m == view.MarkDone {
			t.Errorf("after save (before reload lands): item head for %q flipped back to MarkDone", r.modPath)
		}
		if m := sgFileMark(t, r.w, r.modPath); m == view.MarkDone {
			t.Errorf("after save (before reload lands): file head for %q flipped back to MarkDone", r.modPath)
		}
		if d := r.w.ReviewComposite().ReviewedDrifted(); d == 0 {
			t.Errorf("after save (before reload lands): ReviewedDrifted() dropped to 0")
		}
	})

	t.Run("UntickedSaveBeforeReloadThenTick", func(t *testing.T) {
		r := newCLLateRig(t)
		sgOpenAndType(t, r, r.modPath, "/*saved-unticked*/ ")

		entered := holdNextReload(t)
		r.w.Document().Save(false)
		r.w.Document().WaitSave()
		r.s.until("reload started", func() bool {
			select {
			case <-entered:
				return true
			default:
				return false
			}
		})
		r.s.frame()

		it, _ := r.w.rv.shown.Item(r.modContent)
		r.w.markItem(it)
		r.s.frame()
		if cur, _ := r.w.rv.shown.Item(r.modContent); cur.State == reviewdoc.Reviewed {
			t.Errorf("after save (before reload lands): markItem ticked stale past-cap copy %q over newly saved bytes (msg=%q)", r.modPath, r.w.Message())
		}
	})

	t.Run("AgentDiskEditMergedBeforeReload", func(t *testing.T) {
		r := newCLLateRig(t)
		it, _ := r.w.rv.shown.Item(r.modContent)
		r.w.markItem(it)
		r.s.frame()
		r.w.setFocus(r.s.h, paneLeft)
		if err := r.w.Open(r.s.h, r.modPath, nil); err != nil {
			t.Fatal(err)
		}
		r.s.until("modPath open", func() bool { return r.w.cur != nil && r.w.cur.path == r.modPath })
		r.s.frame()
		if r.w.cur.doc.Modified() {
			t.Fatal("premise: tab modified")
		}

		_ = holdNextReload(t)
		newBody := "package p\n\nfunc M_agent() int {\n\t// agent edit\n\treturn 999\n}\n"
		if err := os.WriteFile(filepath.Join(r.root, r.modPath), []byte(newBody), 0o644); err != nil {
			t.Fatal(err)
		}
		r.w.CheckDisk(r.modPath)
		r.s.until("tab merged agent disk edit", func() bool {
			tb := r.w.tabs[r.modPath]
			return tb != nil && !tb.doc.Modified() && strings.Contains(tb.doc.Buf.Snapshot().Text().String(), "return 999")
		})
		r.s.frame()

		if m := sgItemMark(t, r.w, r.modContent); m == view.MarkDone {
			t.Errorf("after agent disk edit merged into clean tab (before reload lands): item head for %q stayed MarkDone", r.modPath)
		}
		if d := r.w.ReviewComposite().ReviewedDrifted(); d == 0 {
			t.Errorf("after agent disk edit merged into clean tab (before reload lands): ReviewedDrifted() == 0")
		}
	})
}
