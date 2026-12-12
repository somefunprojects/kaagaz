package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// oldRevCanvas wraps testCanvas and records Fill rects in window coordinates.
type oldRevCanvas struct {
	testCanvas
	tx, ty float32
	stack  [][2]float32
	recs   []struct {
		r   port.Rect
		col port.Color
	}
}

func (c *oldRevCanvas) Fill(r port.Rect, col port.Color) {
	c.fills++
	c.recs = append(c.recs, struct {
		r   port.Rect
		col port.Color
	}{
		r:   port.R(r.Min.X+c.tx, r.Min.Y+c.ty, r.Max.X+c.tx, r.Max.Y+c.ty),
		col: col,
	})
}

func (c *oldRevCanvas) PushTransform(a port.Affine) {
	c.depth++
	c.stack = append(c.stack, [2]float32{c.tx, c.ty})
	c.tx += a.C
	c.ty += a.F
}

func (c *oldRevCanvas) PushClip(port.Rect) {
	c.depth++
	c.stack = append(c.stack, [2]float32{c.tx, c.ty})
}

func (c *oldRevCanvas) Pop() {
	c.depth--
	top := c.stack[len(c.stack)-1]
	c.stack = c.stack[:len(c.stack)-1]
	c.tx, c.ty = top[0], top[1]
}

// newMiniOldRig builds a small scratch workspace with the given base and
// working-tree files (nil value in work deletes the file).
func newMiniOldRig(t *testing.T, baseFiles map[string]string, workFiles map[string]*string) *oldRig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	commit, err := NewScratchWorkspace(root, baseFiles)
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range workFiles {
		p := filepath.Join(root, name)
		if text == nil {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(p, []byte(*text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Base: commit, Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	r := &oldRig{t: t, l: l, w: l.W, root: root, dir: dir, base: commit}
	r.s = newSurface(t, l.W)
	r.w.Event(r.s.h, port.FocusEvent{Focused: true})
	r.s.settle()
	r.s.until("review loaded", func() bool {
		return r.w.CodeView() && r.w.rv.shown != nil && len(r.w.rv.shown.Items) >= 1 && !r.w.Busy()
	})
	return r
}

func oldStrPtr(s string) *string { return &s }

// BIG: review/bytetext treats a lone '\r' as a line break (so Part.BaseLine
// counts it), whereas view.NewDocumentBytes (text/buffer) does not. Any removed
// line after a lone '\r' is washed on the wrong line (washing a line that still
// exists and leaving the removed line unwashed), and the caret lands on the
// wrong line.
func TestZZOpenOldLoneCRShiftsWashAndCaret(t *testing.T) {
	base := "keep1\rlone\nkeep2\nold\nkeep3\n"
	work := "keep1\rlone\nkeep2\nkeep3\n"
	r := newMiniOldRig(t,
		map[string]string{"a.go": "package a\n", "cr.txt": base},
		map[string]*string{"cr.txt": oldStrPtr(work)},
	)
	r.open(r.item("cr.txt", -1))
	p := r.only()
	// In the displayed document (lines split on '\n'):
	// line 0: "keep1\rlone", line 1: "keep2", line 2: "old", line 3: "keep3".
	if got := r.caretLine(p); got != 2 {
		t.Errorf("caret on line %d, want 2 (the removed line \"old\", not \"keep3\")", got)
	}
	if got, want := oldWashed(p), []int{2}; !slices.Equal(got, want) {
		t.Errorf("washed lines %v, want %v (\"old\" must be washed, never \"keep3\")", got, want)
	}
}

// BIG: When a text file at the base is replaced by a binary file (or symlink /
// huge file), changeset emits KindReplace with Part.Lines == false. oldText.wash
// skips !pt.Lines, so the old-version tab opens with zero lines washed red even
// though every line of the base file was removed/replaced.
func TestZZOpenOldWholeContentReplaceUnwashed(t *testing.T) {
	r := newMiniOldRig(t,
		map[string]string{"a.go": "package a\n", "flip.dat": "old line 0\nold line 1\n"},
		map[string]*string{"flip.dat": oldStrPtr("bin\x00now\n")},
	)
	r.open(r.item("flip.dat", -1))
	p := r.only()
	if got, want := oldWashed(p), []int{0, 1}; !slices.Equal(got, want) {
		t.Errorf("whole-content text->binary replace washed %v, want %v (all removed base lines)", got, want)
	}
}

// BIG: oldText.decor ends its span at text.LineEnd(last) (excluding '\n'). When
// a multi-line removal ends on a blank line (e.g. removing a function plus the
// separating blank line), LineEnd(last) == LineStart(last) == ls, so with a < b
// view/decor.go's meets(d, ls, le) (d.To > ls) is false and the blank removed
// line is painted with neither red wash nor red gutter bar.
func TestZZOpenOldTrailingBlankLineNotPaintedRed(t *testing.T) {
	base := "func old() {}\n\nfunc keep() {}\n"
	work := "func keep() {}\n"
	r := newMiniOldRig(t,
		map[string]string{"a.go": "package a\n", "fn.go": base},
		map[string]*string{"fn.go": oldStrPtr(work)},
	)
	r.open(r.item("fn.go", -1))
	p := r.only()
	id, _ := p.m.ID(byOld)
	rc := &oldRevCanvas{}
	r.w.Frame(r.s.h, port.FrameInfo{Now: time.Now(), Size: r.s.size, Scale: 2}, rc, testShaper{W: 8})

	ed := p.list.EditorOf(id)
	if ed == nil {
		t.Fatal("premise: old tab item has no editor")
	}
	oldSide := r.w.whereIs(r.w.resultsTab(p))
	body := r.w.bodyOf(oldSide)
	vt, ok := p.list.TextOrigin(id)
	if !ok {
		t.Fatal("premise: old tab item has no TextOrigin")
	}
	_, rows := ed.PaintedRows()
	rowPaintedRed := func(line int) (float32, float32, bool) {
		var y, bot float32
		found := false
		for _, pl := range rows {
			if pl.Line == line {
				y = body.Min.Y + vt + pl.Y
				bot = y + pl.RowH
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("premise: line %d was not painted", line)
		}
		for _, f := range rc.recs {
			if f.col == r.w.th.Tints.RemovedTint && f.r.Min.Y <= y+1 && f.r.Max.Y >= bot-1 && f.r.Min.X >= body.Min.X && f.r.Max.X <= body.Max.X+1 {
				return y, bot, true
			}
		}
		return y, bot, false
	}
	if y0, bot0, ok := rowPaintedRed(0); !ok {
		t.Fatalf("premise: removed non-blank line 0 (Y %.1f..%.1f) had no RemovedTint fill", y0, bot0)
	}
	if y1, bot1, ok := rowPaintedRed(1); !ok {
		t.Errorf("removed blank line 1 (Y %.1f..%.1f) received no RemovedTint fill on canvas", y1, bot1)
	}
}

// BIG: In Workspace.poll (ui/review.go:722), w.oldPoll(h) runs BEFORE res != nil
// updates w.rv.shown via w.refreshReview() (line 836). On the frame that lands
// a moved base, the review switches to the new base while the stale old-version
// tab remains open and is painted in that same frame.
func TestZZOpenOldStaleFrameWhenBaseMoves(t *testing.T) {
	r := newOldRig(t)
	r.open(r.item("big.txt", 2500))
	p := r.only()
	oldTab := r.w.resultsTab(p)

	gitBlameExec(t, r.root, nil, "add", "big.txt")
	gitBlameExec(t, r.root, nil, "commit", "-q", "-m", "moved")
	r.w.rv.baseGone = "missing"
	r.w.UseHeadAsBase(r.s.h)

	deadline := time.Now().Add(10 * time.Second)
	sawMoved := false
	for time.Now().Before(deadline) {
		r.s.frame()
		if r.w.rv.shown != nil && !p.old.still(r.w.rv.shown) {
			sawMoved = true
			paintedStale := r.w.lay.tab[paneLeft] == oldTab || r.w.lay.tab[paneRight] == oldTab
			if len(r.olds()) != 0 || paintedStale {
				t.Fatalf("stale frame painted after base moved: olds=%d paintedStale=%v", len(r.olds()), paintedStale)
			}
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !sawMoved {
		t.Fatal("premise: review never reloaded onto new base")
	}
}

// BIG: oldPoll calls w.closeResults(h, v, true), which returns early without
// closing when w.modal != nil (e.g. an unsaved-file close prompt is open), yet
// oldPoll still announces "<tab> closed: base changed". The stale old-version
// tab stays open showing text that is no longer the base.
func TestZZOpenOldModalBlocksBaseChangedClose(t *testing.T) {
	r := newOldRig(t)
	// Make a.go dirty so CmdTabClose opens the close modal.
	r.w.setFocus(r.s.h, paneLeft)
	r.frames()
	r.s.driver().Type("// dirty\n")
	r.frames()

	r.open(r.item("big.txt", 2500))
	p := r.only()

	// Switch back to a.go and trigger the close modal.
	r.w.switchTab(r.s.h, r.w.tabs["a.go"])
	r.frames()
	r.w.Run(r.s.h, CmdTabClose)
	r.frames()
	if r.w.modal == nil {
		t.Fatal("premise: close modal did not open for dirty a.go")
	}

	// Move the base while the modal is open.
	gitBlameExec(t, r.root, nil, "add", "big.txt")
	gitBlameExec(t, r.root, nil, "commit", "-q", "-m", "moved")
	r.w.rv.baseGone = "missing"
	r.w.UseHeadAsBase(r.s.h)

	r.s.until("review reloaded onto new base", func() bool {
		return r.w.rv.shown != nil && !p.old.still(r.w.rv.shown) && !r.w.Busy()
	})
	r.frames()
	if len(r.olds()) != 0 {
		t.Fatalf("stale old-version tab stayed open while close modal was up (olds=%d, msg=%q)", len(r.olds()), r.w.Message())
	}
}

// BIG: oldText keys still/wash on Header.Title (doc.FileContents(o.title)). If
// a modified file is renamed in the working tree against the same base commit
// and identical base bytes, Header.Title changes from "a" to "a → b" and
// oldPoll falsely closes the tab saying "base changed".
func TestZZOpenOldRenameWorkingFileKeepsTab(t *testing.T) {
	r := newMiniOldRig(t,
		map[string]string{"a.go": "package a\n", "ren_keep.txt": oldRen},
		map[string]*string{"ren_keep.txt": oldStrPtr(strings.Replace(oldRen, "rename eight", "rename EIGHT", 1))},
	)
	r.open(r.item("ren_keep.txt", -1))
	p := r.only()
	prevDoc := r.w.rv.shown

	// Rename the working-tree file against the same base commit.
	if err := os.Rename(filepath.Join(r.root, "ren_keep.txt"), filepath.Join(r.root, "ren_moved.txt")); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdReviewReload)
	r.s.until("review reloaded with rename", func() bool {
		if r.w.rv.shown == nil || r.w.rv.shown == prevDoc || r.w.Busy() {
			return false
		}
		for _, it := range r.w.rv.shown.Items {
			if it.OldPath == "ren_keep.txt" && it.NewPath == "ren_moved.txt" {
				return true
			}
		}
		return false
	})
	r.frames()
	if len(r.olds()) != 1 || r.olds()[0] != p {
		t.Fatalf("renaming working-tree file with identical base bytes closed old-version tab (olds=%d, msg=%q)", len(r.olds()), r.w.Message())
	}
}

// SMALL: Pressing CmdComment in an old-version tab calls copyNoCommentFor(id)
// which looks up the results list's ItemID in the review list's snapshot
// (wrong ID namespace) and refuses with "Comment: read-only copy — open the
// file" (or "Comment: deleted file") instead of naming the old version.
func TestZZOpenOldCommentRefusal(t *testing.T) {
	r := newOldRig(t)
	r.open(r.item("big.txt", 2500))
	r.w.Run(r.s.h, CmdComment)
	r.frames()
	msg := r.w.Message()
	if strings.Contains(msg, "read-only copy") || strings.Contains(msg, "deleted file") {
		t.Errorf("CmdComment in old-version tab gave misleading refusal %q", msg)
	}
}
