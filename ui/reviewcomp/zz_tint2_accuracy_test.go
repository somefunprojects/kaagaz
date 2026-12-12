package reviewcomp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/merge3"
)

// TestZZTint2UndoUnchangedLineOvertints: typing on an unchanged context line
// and undoing it (or deleting an unchanged context line and undoing it)
// returns the buffer to byte-for-byte identity with both base and disk, yet
// fileTint.follow leaves the unchanged line painted with AddedTint and the
// Added gutter bar forever.
func TestZZTint2UndoUnchangedLineOvertints(t *testing.T) {
	oldSrc := "ctx_before\nold_line\nctx_after\n"
	newSrc := "ctx_before\nadded_line\nctx_after\n"

	t.Run("edit_then_undo", func(t *testing.T) {
		doc, vd, bufs := buildReviewDocSplit(t, "f.txt", oldSrc, newSrc, false)
		th := tintTheme()
		src := New(bufs)
		t.Cleanup(src.Close)
		src.Update(doc, tintOpts(th))
		rig := newTintRig(t, src, 20)

		// Premise: ctx_before starts untinted.
		g0 := rig.frame()
		if r := findRowFrom(g0, 0, "ctx_before"); r < 0 || rowHasBG(g0, r, th.Tints.AddedTint) || rowHasBar(g0, r, th.Added) {
			t.Fatalf("premise: ctx_before row=%d should start untinted", r)
		}

		// Type "X" at end of ctx_before, then undo (apply inverse).
		s0 := vd.Buf.Snapshot()
		cs1, err := change.New(s0.Text().Len(), change.Replace{Start: len("ctx_before"), End: len("ctx_before"), Text: "X"})
		if err != nil {
			t.Fatal(err)
		}
		e1, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs1})
		if err != nil {
			t.Fatal(err)
		}
		rig.frame()

		en1, ok := vd.Buf.Snapshot().Entry(e1.Rev)
		if !ok {
			t.Fatal("premise: missing entry")
		}
		if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: e1.Rev, Changes: en1.Inverse}); err != nil {
			t.Fatal(err)
		}
		if vd.Buf.Snapshot().Text().String() != newSrc {
			t.Fatal("premise: undo did not restore exact text")
		}
		g := rig.frame()
		r := findRowFrom(g, 0, "ctx_before")
		if r < 0 {
			t.Fatal("premise: ctx_before not painted")
		}
		if rowHasBG(g, r, th.Tints.AddedTint) || rowHasBar(g, r, th.Added) {
			t.Errorf("unchanged line ctx_before over-tinted after edit+undo: AddedTint=%v AddedBar=%v",
				rowHasBG(g, r, th.Tints.AddedTint), rowHasBar(g, r, th.Added))
		}
	})

	t.Run("delete_line_then_undo", func(t *testing.T) {
		doc, vd, bufs := buildReviewDocSplit(t, "f.txt", oldSrc, newSrc, false)
		th := tintTheme()
		src := New(bufs)
		t.Cleanup(src.Close)
		src.Update(doc, tintOpts(th))
		rig := newTintRig(t, src, 20)

		// Delete whole unchanged line "ctx_after\n", then undo.
		s0 := vd.Buf.Snapshot()
		off := strings.Index(newSrc, "ctx_after\n")
		cs1, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len("ctx_after\n"), Text: ""})
		if err != nil {
			t.Fatal(err)
		}
		e1, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs1})
		if err != nil {
			t.Fatal(err)
		}
		rig.frame()

		en1, ok := vd.Buf.Snapshot().Entry(e1.Rev)
		if !ok {
			t.Fatal("premise: missing entry")
		}
		if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: e1.Rev, Changes: en1.Inverse}); err != nil {
			t.Fatal(err)
		}
		g := rig.frame()
		r := findRowFrom(g, 0, "ctx_after")
		if r < 0 {
			t.Fatal("premise: ctx_after not painted")
		}
		if rowHasBG(g, r, th.Tints.AddedTint) || rowHasBar(g, r, th.Added) {
			t.Errorf("unchanged line ctx_after over-tinted after delete+undo: AddedTint=%v AddedBar=%v",
				rowHasBG(g, r, th.Tints.AddedTint), rowHasBar(g, r, th.Added))
		}
	})
}

// TestZZTint2RevertedHunkMergeOvertintsBaseLine: an agent reverts hunk 1 on
// disk (added1 -> old1) while hunk 2 (added2) remains. If the review reloads
// doc2 from disk before the buffer merges v2, doc2 binds item 2 live to the v1
// buffer, and when the buffer then merges v2 (replacing added1 with old1),
// fileTint.follow tints the reverted base line old1 green beside item 2 even
// though buffer == disk == doc2 and old1 is unchanged from base.
func TestZZTint2RevertedHunkMergeOvertintsBaseLine(t *testing.T) {
	base := "top\nold1\nmid\nold2\nbot\n"
	v1 := "top\nadded1\nmid\nadded2\nbot\n"
	v2 := "top\nold1\nmid\nadded2\nbot\n"

	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc1, tintOpts(th))
	rig := newTintRig(t, src, 25)
	rig.frame()

	// Review reloads from v2 on disk before vd merges v2.
	doc2 := reviewOf(t, "f.txt", base, v2)
	src.Update(doc2, tintOpts(th))
	rig.frame()

	// Now vd merges v2 (reverts added1 -> old1).
	s0 := vd.Buf.Snapshot()
	off := strings.Index(v1, "added1\n")
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len("added1\n"), Text: "old1\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if vd.Buf.Snapshot().Text().String() != v2 {
		t.Fatal("premise: buffer did not reach v2")
	}

	g := rig.frame()
	r := findRowFrom(g, 0, "old1")
	if r < 0 {
		t.Fatal("premise: reverted base line old1 not painted in item 2's context")
	}
	if rowHasBG(g, r, th.Tints.AddedTint) || rowHasBar(g, r, th.Added) {
		t.Errorf("reverted unchanged base line old1 over-tinted green: AddedTint=%v AddedBar=%v",
			rowHasBG(g, r, th.Tints.AddedTint), rowHasBar(g, r, th.Added))
	}
}

// TestZZTint2CoarseMergeOvertintsUnchangedMiddle: in a >2048-line file where an
// agent edits >256 lines at top and 1 line at bottom, merge3.Keep + buffer.Apply
// produce a single coarse replacement across the untouched middle. Before the
// review reloads, fileTint.follow passes the coarse replacement to written()
// and tints every untouched middle context line green.
func TestZZTint2CoarseMergeOvertintsUnchangedMiddle(t *testing.T) {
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
	for i := 5; i < 270; i++ {
		v2Repl[i] = fmt.Sprintf("ext_top_%04d", i)
	}
	v2 := makeLines(v2Repl)

	doc1, vd, bufs := buildReviewDocSplit(t, "big.txt", base, v1, false)
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc1, tintOpts(th))
	rig := newTintRig(t, src, 25)
	rig.frame()

	edits, _ := merge3.Keep(v1, vd.Buf.Snapshot().Text().String(), v2)
	if len(edits) != 1 {
		t.Fatalf("premise: expected 1 coarse merge3 edit, got %d", len(edits))
	}
	s0 := vd.Buf.Snapshot()
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: edits[0].Start, End: edits[0].End, Text: edits[0].Text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	// Check spans directly on the untouched middle line 1199 (before reload).
	snap := vd.Buf.Snapshot()
	text := snap.Text()
	l1199Start, l1199End := text.LineStart(1199), text.LineEnd(1199)
	if got := text.Slice(l1199Start, l1199End).String(); got != "line_1199" {
		t.Fatalf("premise: line 1199 is %q", got)
	}
	ft := src.tints[vd]
	if ft == nil {
		t.Fatal("premise: no fileTint for vd")
	}
	for _, sp := range ft.at(snap) {
		if sp[0] <= l1199End && sp[1] > l1199Start {
			t.Errorf("untouched middle line 1199 (%q, [%d,%d)) over-tinted by span [%d,%d) after coarse merge",
				"line_1199", l1199Start, l1199End, sp[0], sp[1])
			break
		}
	}
}

// TestZZTint2SplitLineFromStartLeavesTailUntinted: replacing a line's prefix
// with text ending in "\n" ("foo_bar\n" -> "baz\n_bar\n") turns one unchanged
// line into two new lines. written() sees b == LineStart(lb) && atStart and
// decrements lb even though del ("foo") did not end with "\n", leaving the
// mutated second line "_bar" painted with no AddedTint and no Added bar.
func TestZZTint2SplitLineFromStartLeavesTailUntinted(t *testing.T) {
	oldSrc := "a\nold_line\nfoo_bar\nz\n"
	newSrc := "a\nadded_line\nfoo_bar\nz\n"
	doc, vd, bufs := buildReviewDocSplit(t, "f.txt", oldSrc, newSrc, false)
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc, tintOpts(th))
	rig := newTintRig(t, src, 20)
	rig.frame()

	// Edit "foo_bar\n" -> "baz\n_bar\n" (trimmed edit: Start=LineStart, del="foo", ins="baz\n").
	s0 := vd.Buf.Snapshot()
	off := strings.Index(newSrc, "foo_bar\n")
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len("foo_bar\n"), Text: "baz\n_bar\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	g := rig.frame()
	// edited (R117 A builder): from the added "baz" row on; the removed
	// row "foo_bar" above it, which the whole-file diff now shows, holds
	// "_bar" too
	r := findRowFrom(g, max(0, findRowFrom(g, 0, "baz")), "_bar")
	if r < 0 {
		t.Fatal("premise: split tail line _bar not painted")
	}
	if !rowHasBG(g, r, th.Tints.AddedTint) || !rowHasBar(g, r, th.Added) {
		t.Errorf("mutated split line _bar (row %d) is untinted: AddedTint=%v AddedBar=%v",
			r, rowHasBG(g, r, th.Tints.AddedTint), rowHasBar(g, r, th.Added))
	}
}

// TestZZTint2CRLFEnterOvertintsLineAbove: in a CRLF file, pressing Enter at the
// end of an unchanged line inserts "\r\n" at LineEnd. written() checks
// strings.HasPrefix(ins, "\n"), which is false for "\r\n", so it over-tints the
// unchanged line above green.
func TestZZTint2CRLFEnterOvertintsLineAbove(t *testing.T) {
	oldSrc := "ctx_above\r\nold_line\r\nctx_below\r\n"
	newSrc := "ctx_above\r\nadded_line\r\nctx_below\r\n"
	doc, vd, bufs := buildReviewDocSplit(t, "crlf.txt", oldSrc, newSrc, false)
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc, tintOpts(th))
	rig := newTintRig(t, src, 20)
	rig.frame()

	// Insert "\r\n" at LineEnd(0) (just before "\r\n" of "ctx_above\r\n").
	s0 := vd.Buf.Snapshot()
	at := s0.Text().LineEnd(0)
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: at, End: at, Text: "\r\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	g := rig.frame()
	r := findRowFrom(g, 0, "ctx_above")
	if r < 0 {
		t.Fatal("premise: ctx_above not painted")
	}
	if rowHasBG(g, r, th.Tints.AddedTint) || rowHasBar(g, r, th.Added) {
		t.Errorf("CRLF Enter at end of unchanged ctx_above over-tinted ctx_above: AddedTint=%v AddedBar=%v",
			rowHasBG(g, r, th.Tints.AddedTint), rowHasBar(g, r, th.Added))
	}
}

// TestZZTint2PureDeletionDisplacedByCoarseMergeReload: a pure-deletion part
// (len(pt.New) == 0) at line 1200 in a >2048-line file has its empty focus
// marker collapsed to line 5 (with Deleted == false) by a coarse merge. On
// reload against v2, focusesHold skips checking Start for len(pt.New) == 0,
// reusing the displaced excerpt so the red removed row stays painted at line 5
// (beside ext_top_0005) instead of line 1200.
func TestZZTint2PureDeletionDisplacedByCoarseMergeReload(t *testing.T) {
	const total = 2400
	const mid = 1200
	makeLines := func(repl map[int]string, omit int) string {
		var b strings.Builder
		for i := range total {
			if i == omit {
				continue
			}
			if s, ok := repl[i]; ok {
				b.WriteString(s)
			} else {
				fmt.Fprintf(&b, "line_%04d", i)
			}
			b.WriteByte('\n')
		}
		return b.String()
	}
	base := makeLines(map[int]string{mid: "old_deleted_middle"}, -1)
	v1 := makeLines(nil, mid) // pure deletion at line 1200
	v2Repl := map[int]string{total - 5: "ext_bot_edit"}
	for i := 5; i < 270; i++ {
		v2Repl[i] = fmt.Sprintf("ext_top_%04d", i)
	}
	v2 := makeLines(v2Repl, mid)

	doc1, vd, bufs := buildReviewDocSplit(t, "bigdel.txt", base, v1, false)
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc1, tintOpts(th))

	// Coarse external merge v1 -> v2.
	edits, _ := merge3.Keep(v1, vd.Buf.Snapshot().Text().String(), v2)
	if len(edits) != 1 {
		t.Fatalf("premise: expected 1 coarse merge3 edit, got %d", len(edits))
	}
	s0 := vd.Buf.Snapshot()
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: edits[0].Start, End: edits[0].End, Text: edits[0].Text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	// Reload against v2: the middle pure-deletion item must show line ~1200, not line 5.
	doc2 := reviewOf(t, "bigdel.txt", base, v2)
	src.Update(doc2, tintOpts(th))

	snap := src.Current()
	var midTexts []view.ItemID
	for _, it := range doc2.Items {
		if strings.Contains(string(it.Excerpts[0].Parts[0].Old), "old_deleted_middle") {
			midTexts = snap.Texts(it.Content)
			break
		}
	}
	if len(midTexts) == 0 {
		t.Fatal("premise: middle deletion item not found after reload")
	}
	idx, ok := snap.Index(midTexts[0])
	if !ok {
		t.Fatal("premise: middle deletion text item missing")
	}
	w, ok := snap.Item(idx).Text.Window(vd.Buf.Snapshot())
	if !ok {
		t.Fatal("premise: middle deletion excerpt has no window")
	}
	if len(w.Blocks) != 1 {
		t.Fatalf("premise: expected 1 removed RowBlock, got %d", len(w.Blocks))
	}
	if w.Blocks[0].Line < 1100 {
		t.Errorf("pure-deletion removed row displaced to line %d (window %d..%d) after coarse merge + reload, want ~1200",
			w.Blocks[0].Line, w.First, w.Last)
	}
}

// TestZZTint2GhostLosesFileTint: when a reload leaves a pure-deletion item
// (OldName right above NewName) as a ghost and its file has no live items in
// doc2 (e.g. NewName became a hidden-char copy), commit sets s.tints = b.tints
// without that file's document. tintDecor then falls back to lv.Decor (empty
// focus) and paints NewName untinted beside red OldName.
func TestZZTint2GhostLosesFileTint(t *testing.T) {
	oldSrc := "package p\n\nfunc keep() {}\n\nfunc OldName() int {\n\treturn 1\n}\n\nfunc tail() {}\n"
	v1 := "package p\n\nfunc keep() {}\n\nfunc NewName() int {\n\treturn 2\n}\n\nfunc tail() {}\n"
	v2 := "package p\n\nfunc keep() {}\n\nfunc NewName() string {\n\treturn \"\u200b\"\n}\n\nfunc tail() {}\n"

	doc1, _, bufs := buildReviewDocSplit(t, "a.go", oldSrc, v1, true)
	th := tintTheme()
	src := New(bufs)
	t.Cleanup(src.Close)
	src.Update(doc1, tintOpts(th))

	var oldHead view.ItemID
	for _, it := range doc1.Items {
		if strings.Contains(strings.Join(it.Decls, ","), "OldName") {
			oldHead, _ = src.Current().Head(it.Content)
			break
		}
	}
	if oldHead == 0 {
		t.Fatal("premise: OldName not found")
	}

	base2 := "package p\n\nfunc keep() {}\n\nfunc tail() {}\n"
	doc2, _, _ := buildReviewDocSplit(t, "a.go", base2, v2, true)
	opts2 := tintOpts(th)
	opts2.Reader = oldHead
	src.Update(doc2, opts2)

	rig := newTintRig(t, src, 30)
	g := rig.frame()
	// R117 A, the front's ruling 12-04: a ghost paints no red (OldName is
	// the old load's base; diff(base, buffer now) does not remove it); its
	// file's added lines are still green
	text := func() string {
		var b strings.Builder
		for r := range g.Rows {
			b.WriteString(g.RowText(r) + "\n")
		}
		return b.String()
	}
	if findRowFrom(g, 0, "func OldName() int {") >= 0 {
		t.Fatalf("the ghost paints OldName, which the file's diff does not remove:\n%s", text())
	}
	ar := findRowFrom(g, 0, "func NewName() int {")
	if ar < 0 {
		t.Fatalf("premise: the ghost's NewName not painted:\n%s", text())
	}
	if !rowHasBG(g, ar, th.Tints.AddedTint) || !rowHasBar(g, ar, th.Added) {
		t.Errorf("the ghost's added row NewName (row %d) is not green:\n%s", ar, text())
	}
}
