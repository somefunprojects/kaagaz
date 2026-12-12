package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// Job B, promise 1: an item not reviewed folds by the item key with the
// caret inside; the caret lands on its head (never in another item); what
// is typed then goes into no code; the key again opens it. Held: several
// presses before a frame toggle as many times.
func TestTabsBUnreviewedItemFoldsCaretToHead(t *testing.T) {
	r := threeItems(t, -1)
	r.caret(1, false)
	text := r.w.Document().Buf.Snapshot().Text().String()
	r.w.Run(r.s.h, CmdFoldItem)
	r.want(1, reviewdoc.Unreviewed, true)
	if it := r.w.caretItem(); it != nil {
		t.Fatalf("the caret is in item %q", it.Decls)
	}
	if it := r.w.targetItem(); it == nil || it.Content != r.content(1) {
		t.Fatal("the head is not the keys' target")
	}
	r.s.driver().Type("zz\n")
	r.w.Event(r.s.h, port.PasteEvent{Text: "pasted"})
	r.frames()
	if r.w.Document().Buf.Snapshot().Text().String() != text {
		t.Fatal("typing with the caret on a folded head edited the file")
	}
	r.want(0, reviewdoc.Unreviewed, false)
	r.want(2, reviewdoc.Unreviewed, false)
	for range 3 { // held: before any frame
		r.w.Run(r.s.h, CmdFoldItem)
	}
	r.frames()
	r.want(1, reviewdoc.Unreviewed, false)
	if r.w.Document().Buf.Snapshot().Text().String() != text {
		t.Fatal("the presses edited the file")
	}
}

// The head's fold cell folds any item, reviewed or not; a press anywhere on
// a folded head opens it; a press on an open head's words folds nothing
// (R80.1: off code, the caret kept).
func TestTabsBFoldCellFoldsAnyItem(t *testing.T) {
	r := threeItems(t, -1)
	r.caret(0, false)
	l := r.w.ReviewList()
	head := r.head(1)
	rc, ok := l.ItemRect(head)
	if !ok {
		t.Fatal("premise: head 1 not painted")
	}
	r.s.driver().Click(reviewPoint(r.w, port.Point{X: rc.Min.X + 60, Y: (rc.Min.Y + rc.Max.Y) / 2}), 1)
	r.frames()
	r.want(1, reviewdoc.Unreviewed, false)
	p, ok := l.ActionPoint(head, reviewcomp.ActFold)
	if !ok {
		t.Fatalf("no fold cell on an open item's head:\n%s", dump(r.w))
	}
	r.s.driver().Click(reviewPoint(r.w, p), 1)
	r.frames()
	r.want(1, reviewdoc.Unreviewed, true)
	if it := r.w.caretItem(); it == nil || it.Content != r.content(0) {
		t.Fatal("a fold of another item moved the caret")
	}
	if !strings.Contains(dump(r.w), " lines") {
		t.Fatalf("the folded head does not say N lines:\n%s", dump(r.w))
	}
	r.s.driver().Click(headPoint(t, r.w, r.head(1)), 1)
	r.frames()
	r.want(1, reviewdoc.Unreviewed, false)
}

// The all key folds every item when any is open (a mix), opens them all
// when every one is folded; with the list scrolled, the caret's head stays
// where it was painted (nothing being read moves) and the caret on it.
func TestTabsBAllKeyMixThenOpen(t *testing.T) {
	r := threeItems(t, 1) // item 1 long: room to scroll
	r.mark(2)             // reviewed and folded by its mark (R69a)
	r.caret(1, true)
	head := r.head(1)
	l := r.w.ReviewList()
	if _, on := r.tops()[head]; on {
		t.Fatal("premise: the head is in view")
	}
	r.w.Run(r.s.h, CmdFoldReviewed)
	r.frames()
	for i, st := range []reviewdoc.State{reviewdoc.Unreviewed, reviewdoc.Unreviewed, reviewdoc.Reviewed} {
		r.want(i, st, true)
	}
	if it := r.w.caretItem(); it != nil {
		t.Fatalf("R69b: the caret is in item %q", it.Decls)
	}
	if y, on := r.tops()[head]; !on || y != pinFoot(r.w) {
		t.Fatalf("the caret's head at %v (on screen %v), want %v: the top, below the pinned file header", y, on, pinFoot(r.w))
	}
	_ = l
	r.w.Run(r.s.h, CmdFoldReviewed)
	r.frames()
	for i, st := range []reviewdoc.State{reviewdoc.Unreviewed, reviewdoc.Unreviewed, reviewdoc.Reviewed} {
		r.want(i, st, false)
	}
}

// An agent's change to a folded item not reviewed opens it (R69a's "gets
// a new row: it opens"), and the item key on it while changed says why it
// stays open.
func TestTabsBAgentChangeOpensAFoldedUnreviewedItem(t *testing.T) {
	r := threeItems(t, -1)
	r.caret(0, false)
	r.w.Run(r.s.h, CmdFoldItem)
	r.frames()
	r.want(0, reviewdoc.Unreviewed, true)
	p := filepath.Join(r.w.cfg.Root, Sample)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(data), "func Zero()", "// an agent's row\nfunc Zero()", 1)
	if err := os.WriteFile(p, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	r.s.until("the write's load", func() bool { return !r.w.Busy() && r.w.Text() == changed })
	r.frames()
	if n := len(foldedItems(r.w.ReviewComposite())); n != 0 {
		t.Fatalf("after an agent's write %d rows are folded:\n%s", n, dump(r.w))
	}
}

// Promise 6: a folded item says what it hides that is not on disk or not
// sent: "unsaved" when its file has unsaved edits, the drafts on its lines.
func TestTabsBFoldedHeadSaysUnsavedAndDrafts(t *testing.T) {
	r := threeItems(t, -1)
	r.caret(1, false)
	r.w.Run(r.s.h, CmdFoldItem)
	r.frames()
	headText := func() string {
		snap := r.w.ReviewComposite()
		h := snap.Item(headIndex(snap, r.head(1))).Head
		var ws []string
		for _, c := range h.Cells {
			ws = append(ws, c.Text)
		}
		return strings.Join(ws, " ")
	}
	if s := headText(); strings.Contains(s, "unsaved") || strings.Contains(s, "draft") {
		t.Fatalf("premise: %q", s)
	}
	// a draft on a line of the folded item
	snap := r.w.ReviewComposite()
	it := snap.Item(headIndex(snap, snap.Texts(r.content(1))[0]))
	win, _ := it.Text.Window(it.Text.Doc.Buf.Snapshot())
	addLineDraft(t, r.l, win.First, "hidden by the fold")
	r.frames()
	if s := headText(); !strings.Contains(s, "1 draft") {
		t.Fatalf("the folded head does not count the draft: %q", s)
	}
	// an unsaved edit elsewhere in the file
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.s.driver().GoTo("package"); err != nil {
		t.Fatal(err)
	}
	r.s.driver().Type("// x\n")
	r.frames()
	if s := headText(); !strings.Contains(s, "unsaved") || !strings.Contains(s, "1 draft") {
		t.Fatalf("the folded head does not say unsaved: %q", s)
	}
	r.s.driver().Chord('S', 0)
	r.s.until("saved", func() bool { return !r.w.Document().Modified() && !r.w.Busy() })
	r.frames()
	if s := headText(); strings.Contains(s, "unsaved") {
		t.Fatalf("still unsaved after the save: %q", s)
	}
}

// R86: the presets' one-way keys on a review item; cmd-alt-F folds nothing
// in VS Code's.
func TestTabsBPresetKeysOnAReviewItem(t *testing.T) {
	for _, c := range []struct {
		p                                Preset
		fold, open, foldAll, openAll, ff string
	}{
		{PresetVSCode, "cmd-alt-[", "cmd-alt-]", "cmd-alt-shift-[", "cmd-alt-shift-]", "cmd-alt-F"},
		{PresetJetBrains, "cmd-minus", "cmd-=", "cmd-shift-minus", "cmd-shift-=", "cmd-alt-F"},
	} {
		t.Run(c.p.String(), func(t *testing.T) {
			r := threeItems(t, -1)
			km := PresetKeymap(c.p)
			r.w.cfg.Keys = &km
			press := func(spec string) {
				t.Helper()
				s, ok := ParseKey(spec)
				if !ok {
					t.Fatalf("bad key %s", spec)
				}
				r.w.Event(r.s.h, s)
				r.frames()
			}
			r.caret(1, false)
			press(c.ff)
			r.want(1, reviewdoc.Unreviewed, false)
			press(c.fold)
			press(c.fold) // one way: still folded, the caret on its head
			r.want(1, reviewdoc.Unreviewed, true)
			press(c.open)
			press(c.open)
			r.want(1, reviewdoc.Unreviewed, false)
			press(c.foldAll)
			press(c.foldAll)
			for i := range 3 {
				r.want(i, reviewdoc.Unreviewed, true)
			}
			press(c.openAll)
			for i := range 3 {
				r.want(i, reviewdoc.Unreviewed, false)
			}
			if hs := strings.Join(r.w.Hints(), " | "); !strings.Contains(hs, c.foldAll+" fold all") {
				t.Errorf("the key line does not name the preset's key: %s", hs)
			}
		})
	}
}

var _ = view.HeadItem
