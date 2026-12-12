package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
	"github.com/somefunprojects/kaagaz/view/merge3"
)

func tintTheme() view.Theme {
	th := view.DefaultTheme(true)
	th.Code = port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}
	return th.Resolve()
}

func tintOpts(th view.Theme) Options {
	return Options{
		Added: decor.Span{LineBg: th.Tints.AddedTint, Bar: th.Added, Tick: decor.TickChange},
	}
}

func buildReviewDocSplit(t *testing.T, name, oldText, newText string, splitGo bool) (*reviewdoc.Doc, *view.Document, *memBuffers) {
	t.Helper()
	root := t.TempDir()
	p := filepath.Join(root, name)
	if err := os.WriteFile(p, []byte(oldText), 0o644); err != nil {
		t.Fatal(err)
	}
	baseID := gitCommitBase(t, root)
	if err := os.WriteFile(p, []byte(newText), 0o644); err != nil {
		t.Fatal(err)
	}
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	if splitGo {
		cs = gounits.Split(cs)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := reviewdoc.Build(l, nil, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	vd := view.NewDocument(newText, buffer.Options{})
	t.Cleanup(vd.Close)
	return doc, vd, &memBuffers{docs: map[string]*view.Document{name: vd}}
}

type tintRig struct {
	t   *testing.T
	th  view.Theme
	src *Source
	l   *view.List
	sf  *textsurface.Surface
	now time.Time
}

func newTintRig(t *testing.T, src *Source, rows int) *tintRig {
	t.Helper()
	th := tintTheme()
	l := view.NewList(src, th.Code)
	l.SetTheme(th)
	l.Wrap = true
	t.Cleanup(l.Close)
	sf := textsurface.New(l, textsurface.Options{Cols: 100, Rows: rows})
	r := &tintRig{t: t, th: th, src: src, l: l, sf: sf, now: time.Unix(1_000_000, 0)}
	r.frame()
	return r
}

func (r *tintRig) frame() *textsurface.Grid {
	r.now = r.now.Add(16 * time.Millisecond)
	r.sf.Frame(r.now)
	return r.sf.Grid()
}

func rowHasBG(g *textsurface.Grid, row int, want port.Color) bool {
	for c := 0; c < g.Cols; c++ {
		if g.At(row, c).BG == want {
			return true
		}
	}
	return false
}

func rowHasBar(g *textsurface.Grid, row int, want port.Color) bool {
	for c := 0; c < g.Cols; c++ {
		for _, m := range g.At(row, c).Marks {
			if m.Color == want {
				return true
			}
		}
	}
	return false
}

// findNearRow finds the first row containing needle after startRow (inclusive).
func findRowFrom(g *textsurface.Grid, startRow int, needle string) int {
	for r := startRow; r < g.Rows; r++ {
		if strings.Contains(g.RowText(r), needle) {
			return r
		}
	}
	return -1
}

// assertRemovedRedAddedGreen asserts that removedNeedle is painted with RemovedTint
// and addedNeedle right below it in the same excerpt is painted with AddedTint and Added bar.
func (r *tintRig) assertRemovedRedAddedGreen(g *textsurface.Grid, removedNeedle, addedNeedle string) {
	r.t.Helper()
	rr := findRowFrom(g, 0, removedNeedle)
	if rr < 0 {
		r.t.Fatalf("premise: removed row %q not painted", removedNeedle)
	}
	if !rowHasBG(g, rr, r.th.Tints.RemovedTint) {
		r.t.Fatalf("premise: removed row %q at row %d lacks RemovedTint", removedNeedle, rr)
	}
	ar := findRowFrom(g, rr+1, addedNeedle)
	if ar < 0 {
		r.t.Fatalf("premise: added row %q not painted below removed row %d", addedNeedle, rr)
	}
	gotBG := rowHasBG(g, ar, r.th.Tints.AddedTint)
	gotBar := rowHasBar(g, ar, r.th.Added)
	if !gotBG || !gotBar {
		r.t.Errorf("red removed row %q (row %d) is tinted, but added row %q (row %d) beside it has AddedTint=%v AddedBar=%v",
			removedNeedle, rr, addedNeedle, ar, gotBG, gotBar)
	}
}

// State 1a: gounits.cut splits a Go declaration replacement (OldName -> NewName) into a
// deletion item whose live excerpt anchors its red RowBlock directly above NewName;
// NewName's lines appear as untinted context because lv.Decor only marks lv's own empty focus.
func TestZZTintGoRenameSplitContext(t *testing.T) {
	oldSrc := "package p\n\nfunc keep() {}\n\nfunc OldName() int {\n\treturn 1\n}\n\nfunc tail() {}\n"
	newSrc := "package p\n\nfunc keep() {}\n\nfunc NewName() int {\n\treturn 2\n}\n\nfunc tail() {}\n"
	doc, _, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc, tintOpts(th))
	rig := newTintRig(t, src, 40)

	// Scroll to the OldName item's head so its excerpt is at the top.
	var oldHead view.ItemID
	for _, it := range doc.Items {
		if strings.Contains(strings.Join(it.Decls, ","), "OldName") {
			oldHead, _ = src.Current().Head(it.Content)
			break
		}
	}
	if oldHead == 0 {
		t.Fatal("premise: OldName item not found")
	}
	rig.l.ScrollToItem(oldHead)
	g := rig.frame()
	rig.assertRemovedRedAddedGreen(g, "func OldName() int {", "func NewName() int {")
}

// State 1b: In non-Go (or >8 MiB / unparsed Go) files, ledger.Build makes one item per hunk.
// When an addition hunk lies within Context (3) lines of a deletion hunk, the deletion item's
// excerpt paints the neighbour hunk's added lines untinted right beside its red removed rows.
func TestZZTintAdjacentHunkContext(t *testing.T) {
	oldSrc := "ctx0\nctx1\nremoved_line\nunchanged_mid\nctx2\nctx3\n"
	newSrc := "ctx0\nctx1\nunchanged_mid\nadded_line\nctx2\nctx3\n"
	doc, _, bufs := buildReviewDocSplit(t, "notes.txt", oldSrc, newSrc, false)
	if len(doc.Items) < 2 {
		t.Fatalf("premise: want 2 hunk items, got %d", len(doc.Items))
	}
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc, tintOpts(th))
	rig := newTintRig(t, src, 30)
	rig.assertRemovedRedAddedGreen(rig.frame(), "removed_line", "added_line")
}

// State 1c: Within one Go item, Part 0 (deletion) binds live while Part 1 (addition within
// Context lines) has a hidden character so causesOf excludes it from live binding; Part 0's
// live excerpt paints Part 1's live buffer line untinted beside Part 0's red removed row.
func TestZZTintSiblingUnboundPart(t *testing.T) {
	oldSrc := "package p\n\nfunc F() {\n\toldCall()\n\tmid()\n}\n"
	newSrc := "package p\n\nfunc F() {\n\tmid()\n\taddedHidden(\"\u200b\")\n}\n"
	doc, _, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc, tintOpts(th))
	rig := newTintRig(t, src, 30)
	rig.assertRemovedRedAddedGreen(rig.frame(), "oldCall()", "addedHidden(")
}

// State 2 & State 3 (small file): Replacing the bytes covering a live focus collapses its
// OnDelete:Collapse marker to empty (red RowBlock stays, green Decor vanishes). Even after
// the text returns to the same bytes (non-undo edit) and the review reloads, bind hits
// same==true (project.go:2287) and reuses the collapsed excerpt forever.
func TestZZTintCollapsedFocusAndReloadReuse(t *testing.T) {
	oldSrc := "a\nold_line\nb\n"
	newSrc := "a\nadded_line\nb\n"
	doc, vd, bufs := buildReviewDocSplit(t, "f.txt", oldSrc, newSrc, false)
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc, tintOpts(th))
	rig := newTintRig(t, src, 20)

	// Collapse focus marker by replacing "added_line\nb" -> "edited_line\nB" (so Trim keeps the
	// entire focus [off, off+len("added_line\n")) covered by one replacement).
	s0 := vd.Buf.Snapshot()
	off := strings.Index(newSrc, "added_line\n")
	cs1, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len("added_line\nb"), Text: "edited_line\nB"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs1}); err != nil {
		t.Fatal(err)
	}
	t.Run("collapsed_live", func(t *testing.T) {
		r2 := *rig
		r2.t = t
		r2.assertRemovedRedAddedGreen(rig.frame(), "old_line", "edited_line")
	})

	// Replace back to "added_line\nb" (fresh edit, not undo) and reload the review with a fresh Doc
	// having identical ContentID: bind reuses collapsed lv because same==true.
	s1 := vd.Buf.Snapshot()
	cs2, err := change.New(s1.Text().Len(), change.Replace{Start: off, End: off + len("edited_line\nB"), Text: "added_line\nb"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s1.Rev(), Changes: cs2}); err != nil {
		t.Fatal(err)
	}
	doc2, _, _ := buildReviewDocSplit(t, "f.txt", oldSrc, newSrc, false)
	src.Update(doc2, tintOpts(th))
	t.Run("reused_after_reload", func(t *testing.T) {
		r2 := *rig
		r2.t = t
		r2.assertRemovedRedAddedGreen(rig.frame(), "old_line", "added_line")
	})
}

// State 3 (big file): When external edits in a >2048-line file exceed BOTH merge3.maxCells
// (4<<20, view/merge3/merge3.go:267) and buffer.maxRefineEdits (512, text/buffer/refine.go:17),
// merge3.Keep + buffer.Apply apply one coarse replacement across the untouched middle, collapsing
// every middle item's focus marker. Reloading the review reuses the collapsed lv (same==true,
// project.go:2287) because the middle item's ContentID did not change.
func TestZZTintBigFileMerge3MaxCellsCollapse(t *testing.T) {
	const total = 2400
	const mid = 1200
	makeLines := func(repl map[int]string) string {
		var b strings.Builder
		for i := range total {
			if s, ok := repl[i]; ok {
				b.WriteString(s)
			} else {
				fmt.Fprintf(&b, "line_%04d", i)
			}
			b.WriteByte('\n')
		}
		return b.String()
	}
	base := makeLines(map[int]string{mid: "old_middle_line"})
	v1 := makeLines(map[int]string{mid: "added_middle_line"})
	v2Repl := map[int]string{mid: "added_middle_line", total - 5: "ext_bot_edit"}
	for i := 5; i < 270; i++ { // 265 replaced lines (>256 -> >512 Myers line edits > maxRefineEdits)
		v2Repl[i] = fmt.Sprintf("ext_top_%04d", i)
	}
	v2 := makeLines(v2Repl)

	doc1, vd, bufs := buildReviewDocSplit(t, "big.txt", base, v1, false)
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc1, tintOpts(th))
	rig := newTintRig(t, src, 25)

	// Simulate Document.merge (view/external.go:309) bringing in v2 via merge3.Keep.
	edits, _ := merge3.Keep(v1, vd.Buf.Snapshot().Text().String(), v2)
	if len(edits) != 1 {
		t.Fatalf("premise: expected 1 coarse merge3 edit (>maxCells), got %d", len(edits))
	}
	s0 := vd.Buf.Snapshot()
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: edits[0].Start, End: edits[0].End, Text: edits[0].Text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	// Reload review against v2: middle item has identical ContentID, so bind reuses collapsed lv.
	doc2, _, _ := buildReviewDocSplit(t, "big.txt", base, v2, false)
	src.Update(doc2, tintOpts(th))
	var midHead view.ItemID
	for _, it := range doc2.Items {
		if strings.Contains(string(it.Excerpts[0].Parts[0].New), "added_middle_line") {
			midHead, _ = src.Current().Head(it.Content)
			break
		}
	}
	if midHead == 0 {
		t.Fatal("premise: middle item not found after reload")
	}
	rig.l.ScrollToItem(midHead)
	rig.assertRemovedRedAddedGreen(rig.frame(), "old_middle_line", "added_middle_line")
}

// State 4: During a multi-frame sliced build (Step), mbuf.Builder.File caches f.Now on frame 1.
// If a replacement edit lands on a later item's bytes in the same file before frame 2 binds it,
// composite.addFocus resolves Start (Right) > End (Left) -> empty focus [a, a), which checkBound
// accepts because it checks removed RowBlocks only.
func TestZZTintMidSlicedBuildEditEmptyFocus(t *testing.T) {
	oldSrc := "l0\nold1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nold2\nl11\n"
	newSrc := "l0\nadded1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nadded2\nl11\n"
	doc, vd, bufs := buildReviewDocSplit(t, "f.txt", oldSrc, newSrc, false)
	if len(doc.Items) != 2 {
		t.Fatalf("premise: want 2 items, got %d", len(doc.Items))
	}
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Begin(doc, tintOpts(th))

	// Step until f.txt has been cached in mbuf.Builder.files (item 1 bound), before item 2 binds.
	edited := false
	for !src.Step(1, 0) {
		if !edited && len(src.bd.b.prepared) > 0 {
			s0 := vd.Buf.Snapshot()
			off := strings.Index(newSrc, "added2\n")
			cs, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len("added2\nl11"), Text: "ZZZ\nL11"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s0.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
			edited = true
		}
	}
	if !edited {
		t.Fatal("premise: never hit mid-build window between item 1 and item 2")
	}
	rig := newTintRig(t, src, 30)
	g := rig.frame()
	rr := findRowFrom(g, 0, "old2")
	if rr < 0 || !rowHasBG(g, rr, th.Tints.RemovedTint) {
		t.Fatalf("premise: removed row old2 not painted with RemovedTint (row=%d)", rr)
	}
	ar := findRowFrom(g, 0, "ZZZ")
	if ar < 0 {
		t.Fatal("premise: ZZZ not painted")
	}
	if !rowHasBG(g, ar, th.Tints.AddedTint) || !rowHasBar(g, ar, th.Added) {
		t.Errorf("red removed row \"old2\" (row %d) is tinted, but added row \"ZZZ\" (row %d) beside it has AddedTint=%v AddedBar=%v",
			rr, ar, rowHasBG(g, ar, th.Tints.AddedTint), rowHasBar(g, ar, th.Added))
	}
}

// State 5: If an excerpt is released (e.g. Source.Close leaves s.cur unchanged) and its editor
// paints, Window(snap) returns ok==false so view/window.go:186 preserves e.win (including red
// RowBlocks), while Excerpt.Decor returns nil (no AddedTint and no Added gutter bar).
func TestZZTintReleasedExcerptKeptWindow(t *testing.T) {
	oldSrc := "a\nold_line\nb\n"
	newSrc := "a\nadded_line\nb\n"
	doc, _, bufs := buildReviewDocSplit(t, "f.txt", oldSrc, newSrc, false)
	th := tintTheme()
	src := New(bufs)
	src.Update(doc, tintOpts(th))
	rig := newTintRig(t, src, 20)
	// First frame establishes e.winOK = true with red RowBlock and green AddedTint.
	rig.assertRemovedRedAddedGreen(rig.frame(), "old_line", "added_line")
	if t.Failed() {
		t.Fatal("premise: initial frame failed")
	}
	// Release excerpts while List still paints the same Snapshot.
	src.Close()
	rig.assertRemovedRedAddedGreen(rig.frame(), "old_line", "added_line")
}
