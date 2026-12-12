package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZCRSaidBadgeResetWithGhostCausesInfiniteRebuildLoop checks that
// resetting t.saidBadge = "" on every owned copy tint in commit() causes an
// infinite full-rebuild loop whenever Patch is refused (here: a ghost is
// standing on screen while even ONE painted copy has a non-empty badge).
//
// Sequence each frame:
//  1. commit() clears t.saidBadge = "" on the painted badged copy.
//  2. patchTinted() calls SettleTints(), which sees t.badge() != "" and asks
//     Patch for that file; Patch refuses ("nothing shown, or a ghost") and
//     patchTinted sets cv.dirty = true.
//  3. Next frame: cv.dirty -> patchLanded() refuses again -> refreshCode()
//     starts a new full build -> commit() clears t.saidBadge = "" again -> loop.
func TestZZCRSaidBadgeResetWithGhostCausesInfiniteRebuildLoop(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := map[string]string{
		"open.txt": "open\n",
	}
	// 65 modified files so z_crlf.go is past MaxFiles=64.
	for i := range 65 {
		p := fmt.Sprintf("m%02d.go", i)
		files[p] = fmt.Sprintf("package p\n\nfunc M%02d() int { return 1 }\n", i)
	}
	// CRLF on untouched package line so the hunk is ShownAsIs (canTintCopy=true,
	// EnsureDoc!=nil) while diffFile emits the "line endings changed" badge.
	files["z_crlf.go"] = "package p\r\n\nfunc ZCrlf() int {\n\treturn 1\n}\n"

	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	for i := range 65 {
		p := fmt.Sprintf("m%02d.go", i)
		// Put m00..m64 in Decisions (before z_crlf.go) so z_crlf.go is past MaxFiles=64.
		body := fmt.Sprintf("package p\n\nfunc M%02d() int { return 2 } //nolint\n", i)
		if err := os.WriteFile(filepath.Join(root, p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// z_crlf.go flips CRLF -> LF + edit so its owned copy tint has badge "line endings changed".
	if err := os.WriteFile(filepath.Join(root, "z_crlf.go"), []byte("package p\n\nfunc ZCrlf() int {\n\treturn 2\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	l, err := OpenLoop(LoopOptions{
		Root:        root,
		Base:        "HEAD",
		StateDir:    filepath.Join(dir, "state"),
		Open:        "open.txt",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.size = port.Point{X: 1100, Y: 500}
	s.settle()
	s.until("review loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 66
	})
	for range 3 {
		s.frame()
	}

	// Paint the past-cap copy z_crlf.go so its owned tint is created and settled.
	snap := w.ReviewComposite()
	ensured := false
	for _, it := range w.rv.shown.Items {
		if it.NewPath != "z_crlf.go" {
			continue
		}
		for _, tid := range snap.Texts(it.Content) {
			idx, ok := snap.Index(tid)
			if !ok {
				continue
			}
			ti := snap.Item(idx).Text
			if ti != nil && ti.EnsureDoc != nil {
				if ti.EnsureDoc() == nil {
					t.Fatal("premise: z_crlf.go EnsureDoc returned nil")
				}
				ensured = true
			}
		}
	}
	if !ensured {
		t.Fatal("premise: z_crlf.go had no deferred copy text item with EnsureDoc")
	}
	for range 5 {
		s.frame()
	}
	if w.Busy() || w.codeBuilding() {
		t.Fatalf("premise: workspace not idle after painting z_crlf.go (busy=%v building=%v)", w.Busy(), w.codeBuilding())
	}

	// Put the reader on m00.go, then revert m00.go on disk and reload so a ghost stands.
	var m00 reviewdoc.ContentID
	for _, it := range w.rv.shown.Items {
		if it.NewPath == "m00.go" {
			m00 = it.Content
			break
		}
	}
	if m00 == (reviewdoc.ContentID{}) {
		t.Fatal("premise: missing m00.go")
	}
	hd, ok := w.ReviewComposite().Head(m00)
	if !ok {
		t.Fatal("premise: missing m00.go head")
	}
	w.setFocus(s.h, paneRight)
	w.reviewCode().ScrollToItem(hd)
	for range 3 {
		s.frame()
	}

	// Revert m00.go back to HEAD and reload review -> creates a ghost for m00.go.
	if err := os.WriteFile(filepath.Join(root, "m00.go"), []byte(files["m00.go"]), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)

	// Wait for the reload itself to land, then step 25 frames and count snapshot transitions.
	s.until("reload doc without m00.go", func() bool {
		if w.rv.shown == nil {
			return false
		}
		_, hasM00 := w.rv.shown.Item(m00)
		return !hasM00 && !w.rv.loading
	})
	// (edited, R117 B 3b) the look at the tree after the load runs git's
	// list again, off the UI goroutine and Busy while it does: wait for it
	s.until("the look at the tree", func() bool { return !w.rv.looking })

	// Give the first build plenty of frames to finish; if there is no infinite loop,
	// w.Busy() and w.codeBuilding() settle to false and snapshots stop changing.
	// (edited, flake pair) at least 25 frames, then frames until it settles:
	// work off the UI goroutine (tints, git's look) takes wall time, not frames.
	rebuilds := 0
	prevSnap := w.ReviewComposite()
	settled := func() bool { return !w.Busy() && !w.codeBuilding() && !w.rv.code.dirty }
	for i, end := 0, time.Now().Add(20*time.Second); i < 25 || !settled(); i++ {
		if rebuilds > 5 || time.Now().After(end) {
			t.Fatalf("infinite rebuild loop with ghost + 1 painted badged copy: after %d frames busy=%v building=%v dirty=%v rebuilds=%d refusal=%q",
				i, w.Busy(), w.codeBuilding(), w.rv.code.dirty, rebuilds, w.rv.code.src.Refusal())
		}
		if i >= 25 {
			time.Sleep(time.Millisecond)
		}
		s.frame()
		curSnap := w.ReviewComposite()
		if curSnap != prevSnap {
			rebuilds++
			prevSnap = curSnap
		}
	}
	// settled stays so: a re-trigger one frame late is a loop too
	for range 2 {
		s.frame()
		if w.ReviewComposite() != prevSnap {
			rebuilds++
			prevSnap = w.ReviewComposite()
		}
	}
	if !settled() || rebuilds > 5 {
		t.Fatalf("infinite rebuild loop with ghost + 1 painted badged copy: settled=%v two frames on, rebuilds=%d refusal=%q", settled(), rebuilds, w.rv.code.src.Refusal())
	}
}
