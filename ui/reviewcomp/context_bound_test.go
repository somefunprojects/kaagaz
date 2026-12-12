package reviewcomp

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// itemWindowLines returns the 0-based inclusive line range shown by each live
// excerpt of the item matching pred.
func itemWindowLines(t *testing.T, doc *reviewdoc.Doc, snap *Snapshot, vd *view.Document, pred func(*reviewdoc.Item) bool) (view.ItemID, [][2]int) {
	t.Helper()
	bufSnap := vd.Buf.Snapshot()
	for _, it := range doc.Items {
		if !pred(it) {
			continue
		}
		var out [][2]int
		var firstID view.ItemID
		for i := range snap.Len() {
			vi := snap.Item(i)
			if vi.Kind != view.TextWindow || vi.Text == nil || vi.Text.Window == nil {
				continue
			}
			if got := snap.ItemOf(vi.ID); got == nil || got.Content != it.Content {
				continue
			}
			win, ok := vi.Text.Window(bufSnap)
			if !ok {
				t.Fatalf("item %v: window not ok", it.Decls)
			}
			if firstID == 0 {
				firstID = vi.ID
			}
			out = append(out, [2]int{win.First, win.Last})
		}
		if len(out) == 0 {
			t.Fatalf("premise: item %v has no live window", it.Decls)
		}
		return firstID, out
	}
	t.Fatalf("premise: no item matched predicate")
	return 0, nil
}

// Owner's exact case: two adjacent new Go types (`type chgState` and
// `type chgResult`) abut with no gap. Neither item's context includes any line
// of the other, unchanged lines outside both still show as context, Show-more
// still grows into the neighbour, and editing the neighbour does not drift
// the first item.
func TestContextStopsAtAbuttingNeighbourItems(t *testing.T) {
	oldSrc := strings.Join([]string{
		"package p",
		"",
		"func keep0() {}",
		"func keep1() {}",
		"func keep2() {}",
		"func keep3() {}",
		"func tail0() {}",
		"func tail1() {}",
		"func tail2() {}",
		"func tail3() {}",
		"",
	}, "\n")
	newSrc := strings.Join([]string{
		"package p",
		"",
		"func keep0() {}",         // 2
		"func keep1() {}",         // 3
		"func keep2() {}",         // 4
		"func keep3() {}",         // 5
		"type chgState struct {",  // 6
		"\ta int",                 // 7
		"\tb int",                 // 8
		"}",                       // 9
		"",                        // 10 (gounits places trailing blank in chgState's region)
		"type chgResult struct {", // 11
		"\tx int",                 // 12
		"\ty int",                 // 13
		"}",                       // 14
		"func tail0() {}",         // 15
		"func tail1() {}",         // 16
		"func tail2() {}",         // 17
		"func tail3() {}",         // 18
		"",
	}, "\n")
	doc, vd, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
	src := New(bufs)
	t.Cleanup(src.Close)
	snap := src.Update(doc, Options{Context: 3})

	stateID, stateWins := itemWindowLines(t, doc, snap, vd, func(it *reviewdoc.Item) bool {
		return strings.Contains(strings.Join(it.Decls, ","), "chgState")
	})
	_, resWins := itemWindowLines(t, doc, snap, vd, func(it *reviewdoc.Item) bool {
		return strings.Contains(strings.Join(it.Decls, ","), "chgResult")
	})
	if len(stateWins) != 1 || len(resWins) != 1 {
		t.Fatalf("expected 1 window each, got chgState=%v chgResult=%v", stateWins, resWins)
	}
	// chgState: 3 unchanged context lines above (3..5), own lines 6..10, 0 lines of chgResult.
	if got, want := stateWins[0], [2]int{3, 10}; got != want {
		t.Errorf("chgState window = %v, want %v (must keep unchanged context above and stop before chgResult)", got, want)
	}
	// chgResult: 0 lines of chgState above, own lines 11..14, 3 unchanged context lines below (15..17).
	if got, want := resWins[0], [2]int{11, 17}; got != want {
		t.Errorf("chgResult window = %v, want %v (must stop after chgState and keep unchanged context below)", got, want)
	}

	// Show-more works within a session as on editor: More still reports lines
	// below chgState, and Grow expands into chgResult.
	idx, ok := snap.Index(stateID)
	if !ok {
		t.Fatalf("premise: stateID %d not in snapshot", stateID)
	}
	above, below := snap.Item(idx).Text.More(vd.Buf.Snapshot())
	if above == 0 || below == 0 {
		t.Fatalf("chgState More = (%d, %d), want both > 0", above, below)
	}
	if !src.Grow(stateID, 0, 4) {
		t.Fatal("Grow(chgState, 0, 4) = false, want true")
	}
	win, ok := snap.Item(idx).Text.Window(vd.Buf.Snapshot())
	if !ok || win.Last != 14 {
		t.Errorf("after Grow(0, 4): window = %+v (ok=%v), want Last=14", win, ok)
	}
}

// Unchanged lines that belong to no item still show as context, while context
// stops at a neighbouring item wholly inside the default context window.
func TestContextStopsAtItemWhollyInsideContext(t *testing.T) {
	oldLines := make([]string, 20)
	for i := range oldLines {
		oldLines[i] = "line" + string(rune('A'+i))
	}
	newLines := append([]string(nil), oldLines...)
	// Item 1 at line 6; unchanged line 7; Item 2 (1-line item wholly inside
	// Item 1's 3-line context 7..9) at line 8; unchanged lines 9..19.
	newLines[6] = "changedA"
	newLines[8] = "changedB"
	oldSrc := strings.Join(oldLines, "\n") + "\n"
	newSrc := strings.Join(newLines, "\n") + "\n"

	doc, vd, bufs := buildReviewDocSplit(t, "notes.txt", oldSrc, newSrc, false)
	if len(doc.Items) != 2 {
		t.Fatalf("premise: want 2 items, got %d", len(doc.Items))
	}
	src := New(bufs)
	t.Cleanup(src.Close)
	snap := src.Update(doc, Options{Context: 3})

	_, winA := itemWindowLines(t, doc, snap, vd, func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), "changedA")
	})
	_, winB := itemWindowLines(t, doc, snap, vd, func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), "changedB")
	})
	// Item A: lines 3..5 above (3 context), own line 6, unchanged line 7 below (stops before Item B at line 8).
	if got, want := winA[0], [2]int{3, 7}; got != want {
		t.Errorf("Item A window = %v, want %v (must include unchanged line 7 and stop before Item B at line 8)", got, want)
	}
	// Item B: unchanged line 7 above (stops after Item A at line 6), own line 8, unchanged lines 9..11 below.
	if got, want := winB[0], [2]int{7, 11}; got != want {
		t.Errorf("Item B window = %v, want %v (must stop after Item A at line 6 and keep unchanged context below)", got, want)
	}
}

// Reload: when a neighbouring item appears on reload, an untouched side bounds
// its painted context; a reader-grown side survives reload while the item is
// unchanged, and Zoom survives a reload as on editor.
func TestContextReloadBoundsAndKeepsZoom(t *testing.T) {
	base := strings.Join([]string{
		"line0", "line1", "line2", "line3",
		"first_old",
		"mid0", "mid1",
		"second_old",
		"tail0", "tail1", "tail2", "tail3",
		"",
	}, "\n")
	// Version 1: only first changed (no neighbour below).
	v1 := strings.Replace(base, "first_old", "first_new", 1)
	doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
	src := New(bufs)
	t.Cleanup(src.Close)
	snap1 := src.Update(doc1, Options{Context: 3})
	firstID, w1 := itemWindowLines(t, doc1, snap1, vd, func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), "first_new")
	})
	if got, want := w1[0], [2]int{1, 7}; got != want {
		t.Fatalf("v1 window = %v, want %v", got, want)
	}

	// Version 2: second_old -> second_new appears at line 7 (inside first's old 3-line context).
	v2 := strings.Replace(v1, "second_old", "second_new", 1)
	s0 := vd.Buf.Snapshot()
	cs, err := change.New(s0.Text().Len(), change.Replace{Start: 0, End: s0.Text().Len(), Text: v2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s0.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	doc2, _, _ := buildReviewDocSplit(t, "f.txt", base, v2, false)
	snap2 := src.Update(doc2, Options{Context: 3})
	firstID2, w2 := itemWindowLines(t, doc2, snap2, vd, func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), "first_new")
	})
	if firstID2 != firstID {
		t.Fatalf("item ID changed: %d -> %d", firstID, firstID2)
	}
	if got, want := w2[0], [2]int{1, 6}; got != want {
		t.Errorf("v2 un-grown window = %v, want %v (must shrink to stop before new neighbour at line 7)", got, want)
	}

	// Reader expands first downward by 3 lines: survives a review reload while
	// the item is unchanged, while Zoom also survives reload as on editor.
	if !src.Grow(firstID2, 0, 3) {
		t.Fatal("Grow failed")
	}
	if _, wGrown := itemWindowLines(t, doc2, src.Current(), vd, func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), "first_new")
	}); wGrown[0] != [2]int{1, 9} {
		t.Errorf("in-session grown window = %v, want [1 9]", wGrown[0])
	}
	snap3 := src.Update(doc2, Options{Context: 3})
	firstID3, w3 := itemWindowLines(t, doc2, snap3, vd, func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), "first_new")
	})
	if got, want := w3[0], [2]int{1, 9}; got != want {
		t.Errorf("v3 after reload = %v, want %v (grown side must survive reload)", got, want)
	}

	// Zoom survives a reload as on editor.
	if !src.Zoom(firstID3) {
		t.Fatal("Zoom failed")
	}
	snap4 := src.Update(doc2, Options{Context: 3})
	_, w4 := itemWindowLines(t, doc2, snap4, vd, func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), "first_new")
	})
	if w4[0][0] != 0 || w4[0][1] < 11 {
		t.Errorf("v4 zoomed after reload = %v, want whole file [0 12]", w4[0])
	}
}

// When the review did not keep the file's text (!known, e.g. > HugeBytes) and
// the file shifted on disk before reload (!held), neighbour context bounding
// must neither scan the whole file for every neighbour part nor spike Step's
// tick budget, while still capping context at neighbouring items.
func TestContextBoundUnknownShiftedNoFullFileScanAndChargesTicks(t *testing.T) {
	const (
		items    = 400
		stride   = 3
		codeStep = 512 * 64
	)
	var oldB, newB strings.Builder
	for i := range items * stride {
		if i%stride == 1 {
			fmt.Fprintf(&oldB, "old_item_%04d\n", i/stride)
			fmt.Fprintf(&newB, "new_item_%04d\n", i/stride)
		} else {
			fmt.Fprintf(&oldB, "ctx_line_%04d\n", i)
			fmt.Fprintf(&newB, "ctx_line_%04d\n", i)
		}
	}
	oldSrc, newSrc := oldB.String(), newB.String()
	doc, _, _ := buildReviewDocSplit(t, "big.txt", oldSrc, newSrc, false)
	if len(doc.Items) != items {
		t.Fatalf("premise: %d items, want %d", len(doc.Items), items)
	}
	// Simulate !known: change set recorded only the file size, not its bytes.
	fc := doc.Ledger.ChangeSet.Files[0]
	fc.New.Data = nil
	fc.New.Size = int64(len(newSrc))

	// Prepend one line on disk so every part's TargetOff misses (!held).
	shifted := "prepended\n" + newSrc
	vd := view.NewDocument(shifted, buffer.Options{})
	t.Cleanup(vd.Close)
	bufs := &memBuffers{docs: map[string]*view.Document{"big.txt": vd}}

	src := New(bufs)
	t.Cleanup(src.Close)
	src.Begin(doc, Options{Context: 3})
	maxTicks := 0
	var maxStep time.Duration
	for {
		t0 := time.Now()
		done := src.Step(codeStep, 0)
		dt := time.Since(t0)
		if tk := src.Ticks(); tk > maxTicks {
			maxTicks = tk
		}
		if dt > maxStep {
			maxStep = dt
		}
		if done {
			break
		}
	}
	if maxTicks > 2*codeStep {
		t.Errorf("step tick spike on !known shifted file: maxTicks=%d, budget=%d", maxTicks, codeStep)
	}
	if maxStep > 100*time.Millisecond {
		t.Errorf("step took %v on !known shifted file (want <100ms)", maxStep)
	}
	// Item 10 is at shifted line 1 + 10*3 + 1 = 32; neighbours are at 29 and 35
	// (2 unchanged lines between), so Context=3 must clip to [30, 34].
	snap := src.Current()
	_, w := itemWindowLines(t, doc, snap, vd, func(it *reviewdoc.Item) bool {
		return strings.Contains(string(it.Excerpts[0].Parts[0].New), "new_item_0010")
	})
	if len(w) != 1 || w[0] != [2]int{30, 34} {
		t.Errorf("item 10 window = %v, want [[30 34]]", w)
	}
}

// Restates TestZZICLBaseHomePrefersOwnCopyItemOverGrownLiveNeighbour under the
// paint-only copies ruling (copies start deferred with Doc==nil, EnsureDoc!=nil):
// when a live item is grown via Show-more into a neighbouring read-only copy
// item, BaseHome must prefer the own copy item both before EnsureDoc (deferred)
// and after EnsureDoc (materialized).
func TestBaseHomePrefersOwnCopyItemOverGrownLiveNeighbour(t *testing.T) {
	base := "l1\nl2\nl3\nl4\nold5\nl6\nold7\nl8\n"
	diffNew := "l1\nl2\nl3\nl4\nnew5\nl6\nnew7\nl8\n"
	diskNow := "l1\nl2\nl3\nl4\nnew5\nl6\ndisk7\nl8\n" // item 2 changed on disk -> bindCopy
	doc, _, _ := buildReviewDocSplit(t, "f.txt", base, diffNew, false)
	if len(doc.Items) != 2 {
		t.Fatalf("premise: want 2 items, got %d", len(doc.Items))
	}
	vd := view.NewDocument(diskNow, buffer.Options{})
	t.Cleanup(vd.Close)
	bufs := &memBuffers{docs: map[string]*view.Document{"f.txt": vd}}

	src := New(bufs)
	t.Cleanup(src.Close)
	snap := src.Update(doc, tintOpts(tintTheme()))

	var liveID, copyID view.ItemID
	var copyText *view.TextItem
	for i := range snap.Len() {
		vi := snap.Item(i)
		if vi.Kind != view.TextWindow || vi.Text == nil {
			continue
		}
		if vi.Text.Path != "" {
			liveID = vi.ID
		} else if vi.Text.Window != nil || vi.Text.EnsureDoc != nil {
			copyID = vi.ID
			copyText = vi.Text
		}
	}
	if liveID == 0 || copyID == 0 {
		t.Fatalf("premise: want 1 live item and 1 copy item, got live=%d copy=%d", liveID, copyID)
	}
	if !src.Grow(liveID, 0, 2) {
		t.Fatal("premise: Grow(liveID, 0, 2) refused")
	}
	off := strings.Index(base, "old7")

	// Before EnsureDoc (deferred paint-only copy): live paints old7 in neighbour context,
	// BaseHome must already prefer copyID without materializing it.
	var livePaints bool
	for _, b := range snap.BaseBlocks(liveID, vd.Buf.Snapshot()) {
		if _, ok := b.RowOf(off); ok && b.Key >= keyRemoved {
			livePaints = true
		}
	}
	if !livePaints {
		t.Fatal("premise: grown live neighbour did not paint old7")
	}
	if got, ok := snap.BaseHome("f.txt", off); !ok || got != copyID {
		t.Errorf("before EnsureDoc: BaseHome(old7) = (%d, %v), want own copy item %d (live neighbour %d)", got, ok, copyID, liveID)
	}

	// After EnsureDoc (materialized copy): both paint old7, BaseHome still prefers copyID.
	if copyText.Doc == nil && copyText.EnsureDoc != nil {
		if copyText.EnsureDoc() == nil {
			t.Fatal("premise: EnsureDoc returned nil")
		}
	}
	var copyOwns bool
	for _, b := range snap.BaseBlocks(copyID, copyText.Doc.Buf.Snapshot()) {
		if _, ok := b.RowOf(off); ok && b.Key < keyRemoved {
			copyOwns = true
		}
	}
	if !copyOwns {
		t.Fatal("premise: materialized copy item did not own old7")
	}
	if got, ok := snap.BaseHome("f.txt", off); !ok || got != copyID {
		t.Errorf("after EnsureDoc: BaseHome(old7) = (%d, %v), want own copy item %d (live neighbour %d)", got, ok, copyID, liveID)
	}
}

// Parity with editor: LiveSig hashes the union of painted lines and the
// unbounded shown range, so a drifted item grown past default context and then
// folded still reopens when an edit lands on a grown line.
func TestLiveSigGrownFoldedItemReopensOnGrownLineEdit(t *testing.T) {
	lines := make([]string, 20)
	for i := range lines {
		lines[i] = "line" + string(rune('A'+i))
	}
	newLines := append([]string(nil), lines...)
	newLines[4] = "changedA"
	oldSrc := strings.Join(lines, "\n") + "\n"
	newSrc := strings.Join(newLines, "\n") + "\n"
	doc, vd, bufs := buildReviewDocSplit(t, "notes.txt", oldSrc, newSrc, false)
	if len(doc.Items) != 1 {
		t.Fatalf("premise: want 1 item, got %d", len(doc.Items))
	}
	a := doc.Items[0].Content
	src := New(bufs)
	t.Cleanup(src.Close)
	o := Options{Context: 3}
	aID, w1 := itemWindowLines(t, doc, src.Update(doc, o), vd, func(it *reviewdoc.Item) bool { return it.Content == a })
	if w1[0] != [2]int{1, 7} {
		t.Fatalf("premise: A shows %v, want [1 7]", w1[0])
	}
	// Grow A downward by 3 lines to [1 10] and drift A via an edit on line 4.
	if !src.Grow(aID, 0, 3) {
		t.Fatal("premise: Grow(0, 3) refused")
	}
	applyWord := func(oldWord, newWord string) {
		t.Helper()
		s0 := vd.Buf.Snapshot()
		off := strings.Index(s0.Text().String(), oldWord)
		if off < 0 {
			t.Fatalf("premise: %q not found", oldWord)
		}
		cs, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len(oldWord), Text: newWord})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
	}
	applyWord("changedA", "changedA1")
	if !src.Current().Drifted(a) {
		t.Fatal("premise: A not drifted")
	}
	// Fold A while already drifted and grown (without reloading).
	o.Fold = map[reviewdoc.ContentID]bool{a: true}
	o.FoldSig = map[reviewdoc.ContentID][32]byte{a: src.Current().LiveSig(a)}
	src.Refold(o)
	folded := func() bool {
		s := src.Current()
		id, ok := s.Head(a)
		if !ok {
			t.Fatal("premise: no head")
		}
		i, ok := s.Index(id)
		if !ok {
			t.Fatal("premise: head not indexed")
		}
		return s.Item(i).Head != nil && s.Item(i).Head.Folded
	}
	if !folded() {
		t.Fatal("premise: A not folded after Refold")
	}
	// Edit grown line 9 (outside default [1 7], inside grown [1 10]): A must reopen.
	applyWord("lineJ", "editedJ")
	if folded() {
		t.Error("grown folded item stayed folded after an edit on its grown line 9")
	}
}

// Reader-grown and shrunk sides survive reload, file fold/open, PatchReload,
// and read-only copy rebuilds while the item is unchanged; untouched sides
// still stop at neighbours; Zoom does not write readerCtx; gone items and
// Close free readerCtx entries.
func TestGrownReloadNeighboursAndLifecycle(t *testing.T) {
	makeLines := func(changed ...int) string {
		ls := make([]string, 20)
		for i := range ls {
			ls[i] = "line" + string(rune('A'+i))
		}
		for _, c := range changed {
			ls[c] = "changed" + ls[c]
		}
		return strings.Join(ls, "\n") + "\n"
	}
	isAt := func(n int) func(*reviewdoc.Item) bool {
		want := "changedline" + string(rune('A'+n))
		return func(it *reviewdoc.Item) bool {
			return strings.Contains(string(it.Excerpts[0].Parts[0].New), want)
		}
	}
	replaceBuf := func(vd *view.Document, text string) {
		t.Helper()
		s0 := vd.Buf.Snapshot()
		cs, err := change.New(s0.Text().Len(), change.Replace{Start: 0, End: s0.Text().Len(), Text: text})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: s0.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("grow_below_bounds_new_neighbour_above_and_file_fold_open_and_patch_reload", func(t *testing.T) {
		base := makeLines()
		v1 := makeLines(4, 6) // A at 4, B at 6: A shows [1 5]
		doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
		src := New(bufs)
		t.Cleanup(src.Close)
		o := Options{Context: 3}
		aID, w1 := itemWindowLines(t, doc1, src.Update(doc1, o), vd, isAt(4))
		if w1[0] != [2]int{1, 5} {
			t.Fatalf("premise: A shows %v, want [1 5]", w1[0])
		}
		// Grow A below by 2 into B; top remains untouched.
		if !src.Grow(aID, 0, 2) {
			t.Fatal("Grow(0, 2) failed")
		}
		// Reload with new neighbour C above at line 2: untouched top stops at line 3, grown below keeps line 7.
		v2 := makeLines(2, 4, 6)
		replaceBuf(vd, v2)
		doc2, _, _ := buildReviewDocSplit(t, "f.txt", base, v2, false)
		snap2 := src.Update(doc2, o)
		_, w2 := itemWindowLines(t, doc2, snap2, vd, isAt(4))
		if w2[0] != [2]int{3, 7} {
			t.Fatalf("after C at line 2: A shows %v, want [3 7]", w2[0])
		}

		// File fold then reopen preserves A's grown below side and bounded top side.
		oFold := Options{Context: 3, FoldFiles: map[string]bool{"f.txt": true}}
		src.Update(doc2, oFold)
		snapReopen := src.Update(doc2, o)
		_, wReopen := itemWindowLines(t, doc2, snapReopen, vd, isAt(4))
		if wReopen[0] != [2]int{3, 7} {
			t.Fatalf("after file fold/reopen: A shows %v, want [3 7]", wReopen[0])
		}

		// PatchReload dropping C keeps A's grown below and restores untouched top to [1 7].
		v3 := makeLines(4, 6)
		replaceBuf(vd, v3)
		doc3, _, _ := buildReviewDocSplit(t, "f.txt", base, v3, false)
		if _, ok := src.PatchReload(o, PlanReload(doc2, doc3)); !ok {
			t.Fatal("PatchReload(doc2->doc3) refused")
		}
		_, w3 := itemWindowLines(t, doc3, src.Current(), vd, isAt(4))
		if w3[0] != [2]int{1, 7} {
			t.Fatalf("after PatchReload dropping C: A shows %v, want [1 7]", w3[0])
		}

		// Dropping A from the review via PatchReload prunes its entry from readerCtx.
		v4 := makeLines(6)
		replaceBuf(vd, v4)
		doc4, _, _ := buildReviewDocSplit(t, "f.txt", base, v4, false)
		if _, ok := src.PatchReload(o, PlanReload(doc3, doc4)); !ok {
			t.Fatal("PatchReload(doc3->doc4) refused")
		}
		src.mu.Lock()
		nCtx := len(src.readerCtx)
		src.mu.Unlock()
		if nCtx != 0 {
			t.Errorf("after A left review: len(readerCtx) = %d, want 0", nCtx)
		}
	})

	t.Run("zoom_does_not_record_readerCtx_and_close_frees_map", func(t *testing.T) {
		base := makeLines()
		v1 := makeLines(4)
		doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
		src := New(bufs)
		o := Options{Context: 3}
		aID, _ := itemWindowLines(t, doc1, src.Update(doc1, o), vd, isAt(4))
		if !src.Zoom(aID) {
			t.Fatal("Zoom failed")
		}
		src.mu.Lock()
		nAfterZoom := len(src.readerCtx)
		src.mu.Unlock()
		if nAfterZoom != 0 {
			t.Errorf("Zoom recorded readerCtx (%d entries), want 0", nAfterZoom)
		}
		if !src.Zoom(aID) { // unzoom
			t.Fatal("unzoom failed")
		}
		if !src.Grow(aID, 0, 2) {
			t.Fatal("Grow failed")
		}
		src.Close()
		src.mu.Lock()
		nAfterClose := len(src.readerCtx)
		src.mu.Unlock()
		if nAfterClose != 0 {
			t.Errorf("Close did not free readerCtx (%d entries left)", nAfterClose)
		}
	})

	t.Run("bof_grow_more_does_not_record_false_shrink", func(t *testing.T) {
		base := makeLines()
		v1 := makeLines(0) // line 0 (BOF): f=0 < Context=3
		doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
		src := New(bufs)
		t.Cleanup(src.Close)
		o := Options{Context: 3}
		aID, _ := itemWindowLines(t, doc1, src.Update(doc1, o), vd, isAt(0))
		// Show more above at BOF clamps composite's before 3->0; must NOT record a shrink.
		src.Grow(aID, 3, 0)
		src.mu.Lock()
		nCtx := len(src.readerCtx)
		src.mu.Unlock()
		if nCtx != 0 {
			t.Errorf("Grow(+3, 0) at BOF recorded readerCtx (%d entries), want 0", nCtx)
		}
	})

	t.Run("readonly_copy_grow_survives_rebuild", func(t *testing.T) {
		base := makeLines()
		v1 := makeLines(10)
		doc1 := buildReviewDocWithDeletes(t,
			map[string]string{"a_cap.txt": "1\n", "z_copy.txt": base},
			map[string]string{"a_cap.txt": "2\n", "z_copy.txt": v1},
		)
		dCap := view.NewDocument("2\n", buffer.Options{})
		t.Cleanup(dCap.Close)
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.txt": dCap}})
		t.Cleanup(src.Close)
		opts := tintOpts(tintTheme())
		opts.MaxFiles = 1
		src.Update(doc1, opts)

		items := findFileTextItems(src.Current(), "z_copy.txt")
		if len(items) != 1 || items[0].Text.EnsureDoc == nil {
			t.Fatalf("premise: expected 1 deferred copy, got %d", len(items))
		}
		d1 := items[0].Text.EnsureDoc()
		if d1 == nil {
			t.Fatal("premise: EnsureDoc returned nil")
		}
		if !src.Grow(items[0].ID, 2, 3) {
			t.Fatal("Grow on copy failed")
		}
		w1, _ := items[0].Text.Window(d1.Buf.Snapshot())
		if w1.First != 8 || w1.Last != 13 {
			t.Fatalf("premise: grown copy window = [%d %d], want [8 13]", w1.First, w1.Last)
		}

		// File fold then reopen forces a fresh copy excerpt & EnsureDoc: grown counts survive.
		optsFold := opts
		optsFold.FoldFiles = map[string]bool{"z_copy.txt": true}
		src.Update(doc1, optsFold)
		src.Update(doc1, opts)
		items2 := findFileTextItems(src.Current(), "z_copy.txt")
		if len(items2) != 1 {
			t.Fatalf("premise: expected 1 reopened copy, got %d", len(items2))
		}
		d2 := items2[0].Text.Doc
		if d2 == nil && items2[0].Text.EnsureDoc != nil {
			d2 = items2[0].Text.EnsureDoc()
		}
		if d2 == nil {
			t.Fatal("premise: reopened copy Doc is nil")
		}
		w2, _ := items2[0].Text.Window(d2.Buf.Snapshot())
		if w2.First != 8 || w2.Last != 13 {
			t.Errorf("after fold/reopen on copy: window = [%d %d], want [8 13]", w2.First, w2.Last)
		}
	})

	t.Run("sliced_build_mid_build_grow_survives_commit", func(t *testing.T) {
		base := makeLines()
		v1 := makeLines(4) // A alone: [1 7]
		doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
		src := New(bufs)
		t.Cleanup(src.Close)
		o := Options{Context: 3}
		aID, w1 := itemWindowLines(t, doc1, src.Update(doc1, o), vd, isAt(4))
		if w1[0] != [2]int{1, 7} {
			t.Fatalf("premise: A shows %v, want [1 7]", w1[0])
		}
		// Start a sliced build of v2 (new neighbour B at line 6, so A's new excerpt is freshly built).
		v2 := makeLines(4, 6)
		replaceBuf(vd, v2)
		doc2, _, _ := buildReviewDocSplit(t, "f.txt", base, v2, false)
		src.Begin(doc2, o)
		// Advance until A's new excerpt is built in b.live, before commit.
		grew := false
		for !src.Step(1, 0) {
			if !grew && src.bd != nil && len(src.bd.b.live) > 0 {
				if !src.Grow(aID, 0, 2) {
					t.Fatal("mid-build Grow failed")
				}
				grew = true
			}
		}
		if !grew {
			t.Fatal("premise: build finished before mid-build Grow could run")
		}
		_, w2 := itemWindowLines(t, doc2, src.Current(), vd, isAt(4))
		if w2[0] != [2]int{1, 9} {
			t.Errorf("after mid-build Grow(+2) + sliced commit: A shows %v, want [1 9]", w2[0])
		}
	})

	t.Run("sliced_build_mid_build_shrink_on_reused_excerpt_applies_via_setcontext", func(t *testing.T) {
		base := makeLines()
		v1 := makeLines(4) // A alone: [1 7] (defAfter=3)
		doc1, vd, bufs := buildReviewDocSplit(t, "f.txt", base, v1, false)
		src := New(bufs)
		t.Cleanup(src.Close)
		o := Options{Context: 3}
		aID, w1 := itemWindowLines(t, doc1, src.Update(doc1, o), vd, isAt(4))
		if w1[0] != [2]int{1, 7} {
			t.Fatalf("premise: A shows %v, want [1 7]", w1[0])
		}
		// Start a sliced build of v2 with an unrelated far item so A is reused (defAfter=3).
		v2 := makeLines(4, 16)
		replaceBuf(vd, v2)
		doc2, _, _ := buildReviewDocSplit(t, "f.txt", base, v2, false)
		src.Begin(doc2, o)
		shrank := false
		for !src.Step(1, 0) {
			if !shrank && src.bd != nil && len(src.bd.b.later) > 0 {
				if !src.Grow(aID, 0, -1) {
					t.Fatal("mid-build Grow(0, -1) failed")
				}
				shrank = true
			}
		}
		if !shrank {
			t.Fatal("premise: sliced build finished before reused excerpt entered b.later")
		}
		_, w2 := itemWindowLines(t, doc2, src.Current(), vd, isAt(4))
		if w2[0] != [2]int{1, 6} {
			t.Fatalf("after commit: A shows %v, want [1 6]", w2[0])
		}
		// Next reload keeps [1 6] (ctxShrunk(2)).
		_, w3 := itemWindowLines(t, doc2, src.Update(doc2, o), vd, isAt(4))
		if w3[0] != [2]int{1, 6} {
			t.Errorf("after follow-up reload: A shows %v, want [1 6]", w3[0])
		}
	})

	t.Run("merge_then_split_restores_part_edge_choice", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString("package p\n\nfunc H() {\n\ta := 1\n\tb := 2\n\tc := 3\n\td := 4\n\t_, _, _, _ = a, b, c, d\n}\n")
		for i := range 20 {
			sb.WriteString("// filler " + string(rune('a'+i)) + "\n")
		}
		base := sb.String()
		v1 := strings.Replace(base, "a := 1", "a := 10", 1)
		v1 = strings.Replace(v1, "d := 4", "d := 40", 1)
		doc, vd, bufs := buildReviewDocSplit(t, "f.go", base, v1, true)
		isH := func(it *reviewdoc.Item) bool { return slicesHasDecl(it, "func H") }
		src := New(bufs)
		t.Cleanup(src.Close)
		o := Options{Context: 3}
		src.Update(doc, o)
		// Insert 10 lines between parts so H splits into two groups.
		s0 := vd.Buf.Snapshot()
		at := strings.Index(s0.Text().String(), "\tc := 3")
		ins := strings.Repeat("\t// typed\n", 10)
		cs, err := change.New(s0.Text().Len(), change.Replace{Start: at, End: at, Text: ins})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		g0ID, wSplit := itemWindowLines(t, doc, src.Update(doc, o), vd, isH)
		if len(wSplit) != 2 || wSplit[0] != [2]int{0, 6} {
			t.Fatalf("premise: expected 2 groups with group 0 = [0 6], got %v", wSplit)
		}
		// Grow the bottom of group 0 (part 0's after edge) by +2 -> [0 8].
		if !src.Grow(g0ID, 0, 2) {
			t.Fatal("Grow on group 0 failed")
		}
		// Delete the 10 lines back so H merges into 1 group again (default bottom [0 9]).
		s1 := vd.Buf.Snapshot()
		cs2, err := change.New(s1.Text().Len(), change.Replace{Start: at, End: at + len(ins)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s1.Rev(), Changes: cs2}); err != nil {
			t.Fatal(err)
		}
		_, wMerged := itemWindowLines(t, doc, src.Update(doc, o), vd, isH)
		if len(wMerged) != 1 || wMerged[0] != [2]int{0, 9} {
			t.Fatalf("merged H shows %v, want 1 group [0 9]", wMerged)
		}
		// Re-split H: part 0's bottom restores the reader's own +2 choice ([0 8]).
		s2 := vd.Buf.Snapshot()
		cs3, err := change.New(s2.Text().Len(), change.Replace{Start: at, End: at, Text: ins})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := vd.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s2.Rev(), Changes: cs3}); err != nil {
			t.Fatal(err)
		}
		_, wResplit := itemWindowLines(t, doc, src.Update(doc, o), vd, isH)
		if len(wResplit) != 2 || wResplit[0] != [2]int{0, 8} {
			t.Errorf("after merge then re-split: group 0 shows %v, want [0 8] (reader's choice on part 0 restored)", wResplit)
		}
	})
}
