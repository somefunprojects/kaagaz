package ui

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZSGFixDeletedCopyOpenTabEditedOrRecreatedBeforeReload checks promise #2
// ("A past-cap copy (a file past MaxFiles=64, or a deleted file) with an open
// tab whose text differs from the copy stays unticked and not done, including
// when it was saved, or an agent's disk edit merged into a clean tab, before
// the reload lands"):
//   - reviewcomp sets itemState.pastCap = false for deleted files (case copied(it)),
//     so Snapshot.IsPastCapCopy returns false even for past-cap deferred deleted files.
//   - changedFolded's itemAt also returns false whenever it.NewPath == "".
//
// As a result, an unfolded deleted file with an open tab containing unsaved text
// or saved (recreated-on-disk) text before reload lands is omitted from
// changedFolded(): markItem ticks it and a ticked one stays MarkDone.
func TestZZSGFixDeletedCopyOpenTabEditedOrRecreatedBeforeReload(t *testing.T) {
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

	t.Run("UnsavedEditsInOpenTabOfDeletedCopy", func(t *testing.T) {
		r := newCLLateRig(t)

		// Open the past-cap deferred deleted file in a tab and type unsaved text.
		r.w.setFocus(r.s.h, paneLeft)
		if err := r.w.Open(r.s.h, r.delPath, nil); err != nil {
			t.Fatal(err)
		}
		r.s.until("delPath tab open", func() bool { return r.w.cur != nil && r.w.cur.path == r.delPath })
		r.s.driver().Type("recreated unsaved line\n")
		r.s.frame()
		if !r.w.cur.doc.Modified() {
			t.Fatal("premise: deleted file tab is not modified")
		}

		// Tick must be refused while the open tab holds text differing from the deleted copy.
		it, ok := r.w.rv.shown.Item(r.delContent)
		if !ok {
			t.Fatal("premise: deleted item missing from shown doc")
		}
		r.w.markItem(it)
		r.s.frame()
		if cur, _ := r.w.rv.shown.Item(r.delContent); cur.State == reviewdoc.Reviewed {
			t.Errorf("markItem ticked deleted copy %q despite unsaved text in open tab (IsPastCapCopy=%v, msg=%q)",
				r.delPath, r.w.ReviewComposite().IsPastCapCopy(r.delContent), r.w.Message())
		}
	})

	t.Run("TickedDeletedCopyRecreatedAndSavedBeforeReload", func(t *testing.T) {
		r := newCLLateRig(t)

		// Tick the deleted file while clean (no open tab).
		it, ok := r.w.rv.shown.Item(r.delContent)
		if !ok {
			t.Fatal("premise: deleted item missing")
		}
		r.w.markItem(it)
		r.s.frame()
		if cur, _ := r.w.rv.shown.Item(r.delContent); cur.State != reviewdoc.Reviewed {
			t.Fatalf("premise: clean tick of deleted copy failed (state=%v msg=%q)", cur.State, r.w.Message())
		}

		// Open the deleted path, type new content, and save it back to disk while
		// the review reload is held in flight.
		r.w.setFocus(r.s.h, paneLeft)
		if err := r.w.Open(r.s.h, r.delPath, nil); err != nil {
			t.Fatal(err)
		}
		r.s.until("delPath tab open", func() bool { return r.w.cur != nil && r.w.cur.path == r.delPath })
		r.s.driver().Type("recreated and saved before reload\n")
		r.s.frame()

		entered := holdNextReload(t)
		r.w.Document().Save(false)
		r.w.Document().WaitSave()
		if _, err := os.Stat(filepath.Join(r.root, r.delPath)); err != nil {
			t.Fatalf("premise: saved file not on disk: %v", err)
		}
		r.s.until("reload started", func() bool {
			select {
			case <-entered:
				return true
			default:
				return false
			}
		})
		r.s.frame()

		if m := sgItemMark(t, r.w, r.delContent); m == view.MarkDone {
			t.Errorf("after saving recreated deleted copy %q (before reload lands): item head stayed MarkDone", r.delPath)
		}
		if d := r.w.ReviewComposite().ReviewedDrifted(); d == 0 {
			t.Errorf("after saving recreated deleted copy %q (before reload lands): ReviewedDrifted() == 0", r.delPath)
		}
	})
}
