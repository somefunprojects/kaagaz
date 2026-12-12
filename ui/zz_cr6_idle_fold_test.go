package ui

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// cr6Host counts the frames a Frame asks the host for soon: Invalidate, or
// InvalidateAt within cr6Soon (a note's timer seconds away is no frame that
// opens a fold); the rest is testHost's.
type cr6Host struct {
	*testHost
	inv atomic.Int64
}

const cr6Soon = 250 * time.Millisecond

func (h *cr6Host) Invalidate() { h.inv.Add(1) }
func (h *cr6Host) InvalidateAt(t time.Time) {
	if time.Until(t) < cr6Soon {
		h.inv.Add(1)
	}
}

// TestZZCR6CommitPaintsGuardedFoldAndAsksNoFrame checks R115's "or stays so"
// at idle. dropDriftedFolds runs in poll, at the top of Frame; stepCode
// commits a build later in the same Frame and, when the build is done and
// nothing landed meanwhile (cv.dirty false), asks for no further frame.
// A read-only copy folded while the reload built (autoFold of a foldLoad,
// judged on the painted doc, where the item is not yet) is in the committed
// composite folded while changedFolded now names it (its tab has unsaved
// edits). That frame paints it folded; if neither a wake nor an Invalidate
// was asked, no frame comes to unfold it until the person's next input: a
// copy shown folded over unsaved edits for as long as the window is idle
// (here a note's timer some 6 s later was the only frame asked for).
func TestZZCR6CommitPaintsGuardedFoldAndAsksNoFrame(t *testing.T) {
	l, s, root := cr4Surface(t, true, false, false, true)
	w := l.W

	var delItem *reviewdoc.Item
	for _, it := range w.rv.shown.Items {
		if it.OldPath == "z_del.go" {
			delItem = it
			break
		}
	}
	if delItem == nil {
		t.Fatal("premise: missing deleted z_del.go item in initial review")
	}
	cidDel := delItem.Content
	if !w.ReviewComposite().IsCopy(cidDel) {
		t.Fatal("premise: z_del.go should be a read-only copy")
	}
	w.markItem(delItem)
	for range 3 {
		s.frame()
	}
	if cur, ok := w.rv.shown.Item(cidDel); !ok || cur.State != reviewdoc.Reviewed {
		t.Fatalf("premise: z_del.go not marked Reviewed (msg=%q)", w.Message())
	}

	// z_del.go back as in HEAD: the painted load has no cidDel.
	const headBody = "package p\n\nfunc DeletedFunc() int { return 7 }\n"
	if err := os.WriteFile(filepath.Join(root, "z_del.go"), []byte(headBody), 0o644); err != nil {
		t.Fatal(err)
	}
	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdReviewReload)
	s.until("doc1 without cidDel settled", func() bool {
		if w.Busy() || w.rv.loading || w.codeBuilding() || w.rv.shown == nil {
			return false
		}
		snap := w.ReviewComposite()
		if snap.Doc != w.rv.shown {
			return false
		}
		_, hasDel := snap.Doc.Item(cidDel)
		return !hasDel
	})
	for range 3 {
		s.frame()
	}

	// Unsaved edit in z_del.go, then delete it on disk: the next load has cidDel (ticked).
	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "z_del.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("z_del.go open", func() bool { return w.cur != nil && w.cur.path == "z_del.go" })
	s.driver().Type("// unsaved edit\n")
	for range 3 {
		s.frame()
	}
	if !w.tabs["z_del.go"].doc.Modified() {
		t.Fatal("premise: z_del.go tab should be modified")
	}
	if err := os.Remove(filepath.Join(root, "z_del.go")); err != nil {
		t.Fatal(err)
	}

	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 128
	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdReviewReload)
	s.until("doc2 with cidDel landed mid-build", func() bool {
		if w.rv.shown == nil || w.ReviewComposite().Doc == nil {
			return false
		}
		_, inNew := w.rv.shown.Item(cidDel)
		_, inOld := w.ReviewComposite().Doc.Item(cidDel)
		return inNew && !inOld && w.codeBuilding()
	})
	if !w.rv.code.fold[cidDel] {
		t.Skip("premise: cidDel not folded while doc2 builds (autoFold judged it changed): nothing to check")
	}

	// Step frames by hand, counting what each asks for, until the commit.
	codeStep = 512 * 64
	var wakes atomic.Int64
	w.SetWake(func() { wakes.Add(1) })
	h := &cr6Host{testHost: s.h}
	committed := false
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		wakes.Store(0)
		h.inv.Store(0)
		s.c.texts = s.c.texts[:0]
		w.Frame(h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, s.c, testShaper{W: 8})
		if !w.codeBuilding() && w.ReviewComposite().Doc == w.rv.shown {
			committed = true
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !committed {
		t.Fatal("premise: doc2 never committed")
	}
	time.Sleep(50 * time.Millisecond) // any wake from off the UI goroutine
	snap := w.ReviewComposite()
	if !w.changedFolded()[cidDel] || !snap.IsCopy(cidDel) {
		t.Fatalf("premise: changedFolded=%v isCopy=%v", w.changedFolded()[cidDel], snap.IsCopy(cidDel))
	}
	hd := coItemHead(t, w, cidDel)
	if hd.Head.Folded && wakes.Load() == 0 && h.inv.Load() == 0 {
		t.Fatalf("the commit frame painted copy cidDel folded over unsaved edits and asked for no next frame (wakes=%d invalidates=%d cv.fold=%v Head.Reviewed=%v): it stays folded until the next input",
			wakes.Load(), h.inv.Load(), w.rv.code.fold[cidDel], hd.Head.Reviewed)
	}
}
