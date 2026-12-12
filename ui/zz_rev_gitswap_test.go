// not run: no Go toolchain (reviewer's machine, 2026-11-27). Written against
// origin/wip/review/stage1 2a21525a; expected to fail where each test says.

package ui

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/view"
)

// zzReqHost is a host that records what a frame asks of it: a real host
// draws only when asked (Invalidate, InvalidateAt, or the workspace's wake).
type zzReqHost struct {
	testHost
	inv int
	at  []time.Time
}

func (h *zzReqHost) Invalidate()              { h.inv++ }
func (h *zzReqHost) InvalidateAt(t time.Time) { h.at = append(h.at, t) }
func (h *zzReqHost) reset()                   { h.inv, h.at = 0, h.at[:0] }

// askedSoon: the frame asked for another one within d of now.
func (h *zzReqHost) askedSoon(now time.Time, d time.Duration) bool {
	if h.inv > 0 {
		return true
	}
	for _, t := range h.at {
		if !t.After(now.Add(d)) {
			return true
		}
	}
	return false
}

// zzHostFrames drives r's workspace as a host does, one frame at a time,
// and fails the first frame after which the composite is built, git's list
// still shows, and nothing asked for a next frame: the host would then
// draw nothing more, and the pane stays git's list until the person moves.
// before runs ahead of each frame (a press, a key).
func zzHostFrames(t *testing.T, r *gitRig, before func()) {
	t.Helper()
	w := r.w
	var wakes atomic.Int64
	w.SetWake(func() { wakes.Add(1) })
	h := &zzReqHost{}
	built := func() bool { return w.rv.code.doc != nil && !w.firstBuild() }
	end := time.Now().Add(60 * time.Second)
	for w.gitUp() {
		if time.Now().After(end) {
			t.Fatalf("no swap in 60 s: built %v, message %q", built(), w.Message())
		}
		if before != nil {
			before()
		}
		h.reset()
		w0 := wakes.Load()
		now := time.Now()
		r.s.c.texts = r.s.c.texts[:0]
		w.Frame(h, port.FrameInfo{Now: now, Size: r.s.size, Scale: 2}, r.s.c, testShaper{W: 8})
		if built() && w.gitUp() && !h.askedSoon(now, 250*time.Millisecond) && wakes.Load() == w0 {
			t.Fatalf("the composite is built and the pane still shows git's list, but the frame asked for no next frame " +
				"(no Invalidate, no InvalidateAt within 250 ms, no wake): a host draws on request only, so the review does not come until the person moves")
		}
		time.Sleep(time.Millisecond)
	}
}

// BIG (promise 2, "when the first review document is built the pane swaps"):
// a composite built over several frames (a big review: the very case git's
// list is for) finishes in the frame's stepCode, which runs after gitSwap;
// that last slice asks for no frame (stepCode's done path), and the frame
// painted git's list. gitSwap (frame.go:106) is not reached again until
// something else wakes the host.
func TestZZRevGitSwapLastSliceAsksForAFrame(t *testing.T) {
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 128 * 64 // slices: the build spans frames, as a 10k-file review at the default
	const n = 600
	files := map[string]string{}
	for i := 0; i < n; i++ {
		files[fmt.Sprintf("p%02d/f%04d.go", i/50, i)] = fmt.Sprintf("package p\n\nfunc F%d() int {\n\treturn %d\n}\n", i, i)
	}
	r := newGitRig(t, files, func(root string) {
		for i := 0; i < n; i++ {
			writeFile(t, root, fmt.Sprintf("p%02d/f%04d.go", i/50, i), fmt.Sprintf("package p\n\nfunc F%d() int {\n\treturn %d + 1\n}\n// more\n", i, i))
		}
	})
	w, s := r.w, r.s
	s.until("git's list", func() bool { return w.GitListShown() >= 0 })
	w.Run(s.h, CmdReviewPane) // the keys on git's list: no caret blinks to wake the host by chance
	s.frame()
	r.release()
	spanned := false
	zzHostFrames(t, r, func() {
		if _, _, building := w.ReviewProgress(); building {
			spanned = true
		}
	})
	if !spanned {
		t.Fatal("premise: the build did not span frames (lower codeStep or add files)")
	}
}

// BIG (promise 2): a press in the frame the composite is built holds the
// swap (gitSwap, gitlistpane.go: "pressed" returns early) and asks for no
// next frame either: the swap waits for the person's next event. The press
// here is a key stroke on git's list (a refused mark key, as a person
// trying the list does).
func TestZZRevGitSwapAfterAPressAsksForAFrame(t *testing.T) {
	r := newGitRig(t, nil, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	w, s := r.w, r.s
	s.until("git's list", func() bool { return w.GitListShown() >= 0 })
	w.Run(s.h, CmdReviewPane)
	s.frame()
	if !w.gitFocused() {
		t.Fatalf("premise: keys not on git's list (%v)", w.keysRole())
	}
	r.release()
	after := 0
	zzHostFrames(t, r, func() {
		// a press before every frame until two frames after the composite
		// is built: the frame that takes the document asks for the next
		// (poll), the one after has a press and asks for nothing
		built := w.rv.code.doc != nil && !w.firstBuild()
		if !built || after < 2 {
			if built {
				after++
			}
			w.rv.git.pressed = true // as Event sets it for a press or a stroke (frame.go)
		}
	})
}

// SMALL (promise 2): the person types in the file opened from git's list.
// Every stroke, in any pane, holds the swap (frame.go Event: port.Stroke
// sets git.pressed whatever has the keys), so while they keep typing (a
// frame after each key) the review never comes, though no key is aimed at
// the review pane. 300 frames each after one key: the swap should have
// come.
func TestZZRevGitSwapNotStarvedByTypingInTheFile(t *testing.T) {
	r := newGitRig(t, nil, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	w, s := r.w, r.s
	s.until("git's list", func() bool { return w.GitListShown() >= 0 })
	w.gitPress(s.h, view.ItemID(r.rowID(Sample)))
	s.until("the file opens", func() bool { return w.focusIs(kindFile) && w.cur.path == Sample })
	r.release()
	right := true
	for i := 0; i < 2000 && w.gitUp(); i++ {
		k := port.KeyRight
		if !right {
			k = port.KeyLeft
		}
		right = !right
		w.Event(s.h, port.Stroke{Key: k}) // a caret move in the file: no edit
		s.frame()
		if i > 300 && w.rv.code.doc != nil && !w.firstBuild() {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if w.rv.code.doc == nil || w.firstBuild() {
		t.Fatal("premise: the review was not built")
	}
	if w.gitUp() {
		t.Fatal("the review is built but still behind git's list: keys typed in the file pane hold the swap forever")
	}
	if !w.focusIs(kindFile) || w.cur.path != Sample {
		t.Fatalf("the file lost the keys: %v %q", w.keysRole(), w.cur.path)
	}
}

// zzSwapThenReviewKeys runs r to the swap with plain frames, gives the
// review the keys, and returns the path(s) of the item whose head has the
// caret ("" when none).
func zzSwapThenReviewKeys(t *testing.T, r *gitRig) (oldPath, newPath string, inView bool) {
	t.Helper()
	w, s := r.w, r.s
	r.release()
	s.until("the swap", func() bool { return !w.gitUp() && w.rv.code.doc != nil && !w.firstBuild() })
	w.Run(s.h, CmdReviewPane)
	s.frame()
	s.frame()
	hd, ok := w.headWithCaret()
	if !ok {
		return "", "", false
	}
	it := w.rv.code.src.Current().ItemOf(hd)
	if it == nil {
		return "", "", false
	}
	_, on := w.aimHead()
	return it.OldPath, it.NewPath, on
}

// SMALL (promise 2, "the file picked in the list is in view, and the
// caret lands on its header"): a deleted file picked in git's list. The
// press records the pick (gitPress sets picked before it says "is
// deleted"), but gitSwap matches the review's items by NewPath ==
// row.path, or OldPath == row.old only when the row is a rename
// (gitlistpane.go gitSwap: `it.NewPath == row.path || row.old != "" &&
// it.OldPath == row.old`). A deletion's item has NewPath "" and OldPath the
// path: never matched, so no scroll and no caret.
func TestZZRevGitPickedDeletedFileLands(t *testing.T) {
	r := newGitRig(t, map[string]string{"gone/old.go": "package gone\n\nfunc G() {}\n"}, func(root string) {
		runGit(t, root, "rm", "-q", "gone/old.go")
		writeFile(t, root, Sample, SampleText+"// agent\n")
	})
	w, s := r.w, r.s
	s.until("git's list", func() bool { return w.GitListShown() >= 0 })
	w.Run(s.h, CmdReviewPane)
	s.frame()
	w.gitPress(s.h, view.ItemID(r.rowID("gone/old.go")))
	if !strings.Contains(w.Message(), "is deleted") {
		t.Fatalf("premise: the deleted row says %q", w.Message())
	}
	o, n, on := zzSwapThenReviewKeys(t, r)
	if o != "gone/old.go" || !on {
		t.Fatalf("the picked deleted file does not have the caret on its head in view: caret on %q → %q (in view %v)", o, n, on)
	}
}

// SMALL (promise 2): git listed the file as modified, and by the time the
// document is read it was renamed (git mv): the review has it as old →
// new (or as a deletion, if it does not pair them); either way its
// OldPath is the picked path. gitSwap looks at OldPath only for rows that
// were renames in git's list (row.old != ""), so the pick is lost. The
// rename is on disk before the workspace opens and git's list is put back
// to what git said a moment before it (gitItems over a one-row result, as
// TestGitListFrameWorkIsFlat makes its lists); picked is set as gitPress
// records it.
func TestZZRevGitPickedFileRenamedBeforeTheDocument(t *testing.T) {
	body := "package ren\n\n"
	for i := 0; i < 30; i++ {
		body += fmt.Sprintf("func R%d() int { return %d }\n", i, i)
	}
	r := newGitRig(t, map[string]string{"ren/a.go": body}, func(root string) {
		runGit(t, root, "mv", "ren/a.go", "ren/b.go")
		writeFile(t, root, "ren/b.go", body+"// agent\n")
	})
	w, s := r.w, r.s
	s.until("git's list", func() bool { return w.GitListShown() >= 0 })
	res := &gitlist.Result{Rows: []gitlist.Row{{Path: "ren/a.go", Status: gitlist.Modified, Counted: true, Added: 1}}}
	w.rv.git.list.Close()
	w.showGitList(gitItems(res, func(p string) (string, string) { return p, "" }))
	s.frame()
	w.rv.git.picked = view.ItemID(r.rowID("ren/a.go"))
	o, n, on := zzSwapThenReviewKeys(t, r)
	if o != "ren/a.go" && n != "ren/a.go" || !on {
		t.Fatalf("the picked file, renamed since, does not have the caret on its head in view: caret on %q → %q (in view %v)", o, n, on)
	}
}
