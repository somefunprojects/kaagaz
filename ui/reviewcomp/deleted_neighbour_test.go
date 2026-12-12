package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func dnItemIDs(doc *reviewdoc.Doc, snap *Snapshot, vd *view.Document) map[reviewdoc.ContentID]view.ItemID {
	out := map[reviewdoc.ContentID]view.ItemID{}
	for i := range snap.Len() {
		vi := snap.Item(i)
		if vi.Kind != view.TextWindow || vi.Text == nil || vi.Text.Doc != vd {
			continue
		}
		if ri := snap.ItemOf(vi.ID); ri != nil {
			out[ri.Content] = vi.ID
		}
	}
	return out
}

func dnRemovedLinesIn(t *testing.T, snap *Snapshot, vd *view.Document, id view.ItemID) []string {
	t.Helper()
	idx, ok := snap.Index(id)
	if !ok {
		t.Fatalf("item %d not in snapshot", id)
	}
	win, ok := snap.Item(idx).Text.Window(vd.Buf.Snapshot())
	if !ok {
		t.Fatalf("item %d has no window", id)
	}
	var lines []string
	for _, b := range win.Blocks {
		lines = append(lines, b.Lines...)
	}
	return lines
}

func dnCountNeedle(lines []string, needle string) int {
	n := 0
	for _, l := range lines {
		if strings.Contains(l, needle) {
			n++
		}
	}
	return n
}

func TestDeletedNeighbourAboveAndBelow(t *testing.T) {
	oldSrc := strings.Join([]string{
		"package p",
		"",
		"func keep0() {}",
		"func keep1() {}",
		"func goneAbove() {",
		"\tprintln(\"above body\")",
		"}",
		"func chg() int {",
		"\tx := 1",
		"\treturn x",
		"}",
		"func goneBelow() {",
		"\tprintln(\"below body\")",
		"}",
		"func tail0() {}",
		"func tail1() {}",
		"",
	}, "\n")
	newSrc := strings.Join([]string{
		"package p",
		"",
		"func keep0() {}",
		"func keep1() {}",
		"func chg() int {",
		"\tx := 2",
		"\treturn x",
		"}",
		"func tail0() {}",
		"func tail1() {}",
		"",
	}, "\n")
	doc, vd, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
	if len(doc.Items) != 3 {
		t.Fatalf("premise: want 3 items (goneAbove, chg, goneBelow), got %d", len(doc.Items))
	}
	src := New(bufs)
	t.Cleanup(src.Close)
	o := tintOpts(tintTheme())
	o.Context = 3
	snap := src.Update(doc, o)
	ids := dnItemIDs(doc, snap, vd)

	var aboveIt, chgIt, belowIt *reviewdoc.Item
	for _, it := range doc.Items {
		s := string(it.Excerpts[0].Parts[0].Old)
		switch {
		case strings.Contains(s, "above body"):
			aboveIt = it
		case strings.Contains(s, "below body"):
			belowIt = it
		default:
			chgIt = it
		}
	}
	if aboveIt == nil || chgIt == nil || belowIt == nil {
		t.Fatalf("premise: failed to classify items (above=%v chg=%v below=%v)", aboveIt != nil, chgIt != nil, belowIt != nil)
	}

	// chg keeps both anchor lines in its context (lines 2..9), while painting neither deletion's removed rows.
	idx, _ := snap.Index(ids[chgIt.Content])
	win, ok := snap.Item(idx).Text.Window(vd.Buf.Snapshot())
	if !ok {
		t.Fatal("premise: chg has no window")
	}
	if win.First > 2 || win.Last < 8 {
		t.Errorf("chg window = [%d, %d], expected context to include lines across both pure-deletion anchors", win.First, win.Last)
	}
	chgRem := dnRemovedLinesIn(t, snap, vd, ids[chgIt.Content])
	if n := dnCountNeedle(chgRem, "above body"); n != 0 {
		t.Errorf("chg painted goneAbove's removed row %d times: %v", n, chgRem)
	}
	if n := dnCountNeedle(chgRem, "below body"); n != 0 {
		t.Errorf("chg painted goneBelow's removed row %d times: %v", n, chgRem)
	}
	if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[aboveIt.Content]), "above body"); n != 1 {
		t.Errorf("goneAbove painted its own removed row %d times, want 1", n)
	}
	if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[belowIt.Content]), "below body"); n != 1 {
		t.Errorf("goneBelow painted its own removed row %d times, want 1", n)
	}

	// BaseHome still homes comments on removed rows to each deletion's own item.
	if got, ok := snap.BaseHome("a.go", strings.Index(oldSrc, "above body")); !ok || got != ids[aboveIt.Content] {
		t.Errorf("BaseHome(above body) = (%d, %v), want (%d, true)", got, ok, ids[aboveIt.Content])
	}
	if got, ok := snap.BaseHome("a.go", strings.Index(oldSrc, "below body")); !ok || got != ids[belowIt.Content] {
		t.Errorf("BaseHome(below body) = (%d, %v), want (%d, true)", got, ok, ids[belowIt.Content])
	}
}

func TestDeletedNeighbourTwoDeletionsInARow(t *testing.T) {
	t.Run("Contiguous", func(t *testing.T) {
		oldSrc := strings.Join([]string{
			"package p",
			"",
			"func keep0() {}",
			"func gone1() {",
			"\tprintln(\"gone1 body\")",
			"}",
			"func gone2() {",
			"\tprintln(\"gone2 body\")",
			"}",
			"func chg() int {",
			"\tx := 1",
			"\treturn x",
			"}",
			"func tail0() {}",
			"",
		}, "\n")
		newSrc := strings.Join([]string{
			"package p",
			"",
			"func keep0() {}",
			"func chg() int {",
			"\tx := 2",
			"\treturn x",
			"}",
			"func tail0() {}",
			"",
		}, "\n")
		doc, vd, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
		if len(doc.Items) != 3 {
			t.Fatalf("premise: want 3 items (gone1, gone2, chg), got %d", len(doc.Items))
		}
		src := New(bufs)
		t.Cleanup(src.Close)
		o := tintOpts(tintTheme())
		o.Context = 3
		snap := src.Update(doc, o)
		ids := dnItemIDs(doc, snap, vd)

		var g1, g2, chg *reviewdoc.Item
		for _, it := range doc.Items {
			s := string(it.Excerpts[0].Parts[0].Old)
			switch {
			case strings.Contains(s, "gone1 body"):
				g1 = it
			case strings.Contains(s, "gone2 body"):
				g2 = it
			default:
				chg = it
			}
		}
		if g1 == nil || g2 == nil || chg == nil {
			t.Fatalf("premise: missing items (g1=%v g2=%v chg=%v)", g1 != nil, g2 != nil, chg != nil)
		}

		r1 := dnRemovedLinesIn(t, snap, vd, ids[g1.Content])
		r2 := dnRemovedLinesIn(t, snap, vd, ids[g2.Content])
		rc := dnRemovedLinesIn(t, snap, vd, ids[chg.Content])
		if dnCountNeedle(r1, "gone1 body") != 1 || dnCountNeedle(r1, "gone2 body") != 0 {
			t.Errorf("gone1 removed rows = %v, want only gone1", r1)
		}
		if dnCountNeedle(r2, "gone2 body") != 1 || dnCountNeedle(r2, "gone1 body") != 0 {
			t.Errorf("gone2 removed rows = %v, want only gone2", r2)
		}
		if dnCountNeedle(rc, "gone1 body") != 0 || dnCountNeedle(rc, "gone2 body") != 0 {
			t.Errorf("chg removed rows = %v, want neither gone1 nor gone2", rc)
		}
		if got, ok := snap.BaseHome("a.go", strings.Index(oldSrc, "gone1 body")); !ok || got != ids[g1.Content] {
			t.Errorf("BaseHome(gone1) = (%d, %v), want (%d, true)", got, ok, ids[g1.Content])
		}
		if got, ok := snap.BaseHome("a.go", strings.Index(oldSrc, "gone2 body")); !ok || got != ids[g2.Content] {
			t.Errorf("BaseHome(gone2) = (%d, %v), want (%d, true)", got, ok, ids[g2.Content])
		}
	})

	t.Run("ContiguousAboveChangedHeader", func(t *testing.T) {
		oldSrc := strings.Join([]string{
			"package p",
			"",
			"func keep0() {}",
			"func gone() {",
			"\tprintln(\"gone hdr\")",
			"}",
			"func chg() int {",
			"\treturn 1",
			"}",
			"func tail0() {}",
			"",
		}, "\n")
		newSrc := strings.Join([]string{
			"package p",
			"",
			"func keep0() {}",
			"func chg() string {",
			"\treturn \"1\"",
			"}",
			"func tail0() {}",
			"",
		}, "\n")
		doc, vd, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
		if len(doc.Items) != 2 {
			t.Fatalf("premise: want 2 items (gone, chg), got %d", len(doc.Items))
		}
		src := New(bufs)
		t.Cleanup(src.Close)
		o := tintOpts(tintTheme())
		o.Context = 3
		snap := src.Update(doc, o)
		ids := dnItemIDs(doc, snap, vd)

		var gone, chg *reviewdoc.Item
		for _, it := range doc.Items {
			if strings.Contains(string(it.Excerpts[0].Parts[0].Old), "gone hdr") {
				gone = it
			} else {
				chg = it
			}
		}
		rg := dnRemovedLinesIn(t, snap, vd, ids[gone.Content])
		rc := dnRemovedLinesIn(t, snap, vd, ids[chg.Content])
		if dnCountNeedle(rg, "gone hdr") != 1 || dnCountNeedle(rg, "func chg() int") != 0 {
			t.Errorf("gone removed rows = %v, want only gone", rg)
		}
		if dnCountNeedle(rc, "gone hdr") != 0 || dnCountNeedle(rc, "func chg() int") != 1 {
			t.Errorf("chg removed rows = %v, want only chg", rc)
		}
	})

	t.Run("ContiguousBelowChangedFooter", func(t *testing.T) {
		oldSrc := strings.Join([]string{
			"package p",
			"",
			"func keep0() {}",
			"func chg() int {",
			"\treturn 1",
			"}",
			"func goneBelow() {",
			"\tprintln(\"gone ftr\")",
			"}",
			"func tail0() {}",
			"",
		}, "\n")
		newSrc := strings.Join([]string{
			"package p",
			"",
			"func keep0() {}",
			"func chg() int {",
			"\treturn 2",
			"} // end",
			"func tail0() {}",
			"",
		}, "\n")
		doc, vd, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
		if len(doc.Items) != 2 {
			t.Fatalf("premise: want 2 items (chg, goneBelow), got %d", len(doc.Items))
		}
		src := New(bufs)
		t.Cleanup(src.Close)
		o := tintOpts(tintTheme())
		o.Context = 3
		snap := src.Update(doc, o)
		ids := dnItemIDs(doc, snap, vd)

		var gone, chg *reviewdoc.Item
		for _, it := range doc.Items {
			if strings.Contains(string(it.Excerpts[0].Parts[0].Old), "gone ftr") {
				gone = it
			} else {
				chg = it
			}
		}
		rg := dnRemovedLinesIn(t, snap, vd, ids[gone.Content])
		rc := dnRemovedLinesIn(t, snap, vd, ids[chg.Content])
		if dnCountNeedle(rg, "gone ftr") != 1 || dnCountNeedle(rg, "return 1") != 0 {
			t.Errorf("goneBelow removed rows = %v, want only goneBelow", rg)
		}
		if dnCountNeedle(rc, "gone ftr") != 0 || dnCountNeedle(rc, "return 1") != 1 {
			t.Errorf("chg removed rows = %v, want only chg", rc)
		}
	})

	t.Run("SeparatedByContextLine", func(t *testing.T) {
		oldSrc := strings.Join([]string{
			"package p",
			"",
			"func keep0() {}",
			"func gone1() {",
			"\tprintln(\"sep1\")",
			"}",
			"func mid() {}",
			"func gone2() {",
			"\tprintln(\"sep2\")",
			"}",
			"func chg() int {",
			"\tx := 1",
			"\treturn x",
			"}",
			"",
		}, "\n")
		newSrc := strings.Join([]string{
			"package p",
			"",
			"func keep0() {}",
			"func mid() {}",
			"func chg() int {",
			"\tx := 2",
			"\treturn x",
			"}",
			"",
		}, "\n")
		doc, _, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
		if len(doc.Items) != 3 {
			t.Fatalf("premise: want 3 items, got %d", len(doc.Items))
		}
		src := New(bufs)
		t.Cleanup(src.Close)
		o := tintOpts(tintTheme())
		o.Context = 3
		src.Update(doc, o)
		rig := newTintRig(t, src, 80)
		g := rig.frame()
		c1, c2 := 0, 0
		for r := range g.Rows {
			txt := g.RowText(r)
			if strings.Contains(txt, "sep1") {
				c1++
			}
			if strings.Contains(txt, "sep2") {
				c2++
			}
		}
		if c1 != 1 || c2 != 1 {
			t.Errorf("expected sep1=1 and sep2=1 painted rows, got sep1=%d sep2=%d", c1, c2)
		}
	})
}

func TestDeletedNeighbourTopAndBottomOfFile(t *testing.T) {
	t.Run("TopOfFile", func(t *testing.T) {
		oldSrc := "top_gone_0\ntop_gone_1\nkeep0\nold_chg\nkeep1\nkeep2\n"
		newSrc := "keep0\nnew_chg\nkeep1\nkeep2\n"
		doc, vd, bufs := buildReviewDocSplit(t, "notes.txt", oldSrc, newSrc, false)
		if len(doc.Items) != 2 {
			t.Fatalf("premise: want 2 items, got %d", len(doc.Items))
		}
		src := New(bufs)
		t.Cleanup(src.Close)
		o := tintOpts(tintTheme())
		o.Context = 3
		snap := src.Update(doc, o)
		ids := dnItemIDs(doc, snap, vd)
		var delIt, chgIt *reviewdoc.Item
		for _, it := range doc.Items {
			if len(it.Excerpts[0].Parts[0].New) == 0 {
				delIt = it
			} else {
				chgIt = it
			}
		}
		if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[chgIt.Content]), "top_gone_0"); n != 0 {
			t.Errorf("chg painted top deletion %d times", n)
		}
		if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[delIt.Content]), "top_gone_0"); n != 1 {
			t.Errorf("delIt painted top deletion %d times, want 1", n)
		}
		if got, ok := snap.BaseHome("notes.txt", strings.Index(oldSrc, "top_gone_1")); !ok || got != ids[delIt.Content] {
			t.Errorf("BaseHome(top_gone_1) = (%d, %v), want (%d, true)", got, ok, ids[delIt.Content])
		}
	})

	t.Run("TopOfFileBOM", func(t *testing.T) {
		oldSrc := "\xef\xbb\xbfkeep0\ntop_bom_gone\nkeep1\nold_chg\nkeep2\n"
		newSrc := "\xef\xbb\xbfkeep0\nkeep1\nnew_chg\nkeep2\n"
		root := t.TempDir()
		p := filepath.Join(root, "bom.txt")
		if err := os.WriteFile(p, []byte(oldSrc), 0o644); err != nil {
			t.Fatal(err)
		}
		baseID := gitCommitBase(t, root)
		if err := os.WriteFile(p, []byte(newSrc), 0o644); err != nil {
			t.Fatal(err)
		}
		cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
		if err != nil {
			t.Fatal(err)
		}
		l, err := ledger.Build(cs)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := reviewdoc.Build(l, nil, reviewdoc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		vd, err := view.OpenDocument(context.Background(), filestore.Local{}, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(vd.Close)
		bufs := &memBuffers{docs: map[string]*view.Document{"bom.txt": vd}}
		if len(doc.Items) != 2 {
			t.Fatalf("premise: want 2 items, got %d", len(doc.Items))
		}
		src := New(bufs)
		t.Cleanup(src.Close)
		o := tintOpts(tintTheme())
		o.Context = 3
		snap := src.Update(doc, o)
		ids := dnItemIDs(doc, snap, vd)
		var delIt, chgIt *reviewdoc.Item
		for _, it := range doc.Items {
			if len(it.Excerpts[0].Parts[0].New) == 0 {
				delIt = it
			} else {
				chgIt = it
			}
		}
		if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[chgIt.Content]), "top_bom_gone"); n != 0 {
			t.Errorf("BOM chg painted top deletion %d times", n)
		}
		if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[delIt.Content]), "top_bom_gone"); n != 1 {
			t.Errorf("BOM delIt painted top deletion %d times, want 1", n)
		}
		if got, ok := snap.BaseHome("bom.txt", strings.Index(oldSrc, "top_bom_gone")); !ok || got != ids[delIt.Content] {
			t.Errorf("BOM BaseHome = (%d, %v), want (%d, true)", got, ok, ids[delIt.Content])
		}
	})

	t.Run("BottomOfFile", func(t *testing.T) {
		oldSrc := strings.Join([]string{
			"package p",
			"",
			"func keep0() {}",
			"func chg() int {",
			"\tx := 1",
			"\treturn x",
			"}",
			"func goneEOF() {",
			"\tprintln(\"eof body\")",
			"}",
			"",
		}, "\n")
		newSrc := strings.Join([]string{
			"package p",
			"",
			"func keep0() {}",
			"func chg() int {",
			"\tx := 2",
			"\treturn x",
			"}",
			"",
		}, "\n")
		doc, vd, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
		if len(doc.Items) != 2 {
			t.Fatalf("premise: want 2 items, got %d", len(doc.Items))
		}
		src := New(bufs)
		t.Cleanup(src.Close)
		o := tintOpts(tintTheme())
		o.Context = 3
		snap := src.Update(doc, o)
		ids := dnItemIDs(doc, snap, vd)
		var delIt, chgIt *reviewdoc.Item
		for _, it := range doc.Items {
			if len(it.Excerpts[0].Parts[0].New) == 0 {
				delIt = it
			} else {
				chgIt = it
			}
		}
		if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[chgIt.Content]), "eof body"); n != 0 {
			t.Errorf("chg painted EOF deletion %d times", n)
		}
		if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[delIt.Content]), "eof body"); n != 1 {
			t.Errorf("delIt painted EOF deletion %d times, want 1", n)
		}
		if got, ok := snap.BaseHome("a.go", strings.Index(oldSrc, "eof body")); !ok || got != ids[delIt.Content] {
			t.Errorf("BaseHome(eof body) = (%d, %v), want (%d, true)", got, ok, ids[delIt.Content])
		}
	})

	t.Run("BottomOfFileNoTrailingNewline", func(t *testing.T) {
		oldSrc := "keep0\nold_chg\nkeep1\nkeep2\neof_gone\n"
		newSrc := "keep0\nnew_chg\nkeep1\nkeep2\n"
		doc, vd, bufs := buildReviewDocSplit(t, "eof.txt", oldSrc, newSrc, false)
		if len(doc.Items) != 2 {
			t.Fatalf("premise: want 2 items, got %d", len(doc.Items))
		}
		src := New(bufs)
		t.Cleanup(src.Close)
		o := tintOpts(tintTheme())
		o.Context = 3
		snap := src.Update(doc, o)
		ids := dnItemIDs(doc, snap, vd)
		var delIt, chgIt *reviewdoc.Item
		for _, it := range doc.Items {
			if len(it.Excerpts[0].Parts[0].New) == 0 {
				delIt = it
			} else {
				chgIt = it
			}
		}
		if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[chgIt.Content]), "eof_gone"); n != 0 {
			t.Errorf("EOF chg painted eof_gone %d times", n)
		}
		if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[delIt.Content]), "eof_gone"); n != 1 {
			t.Errorf("EOF delIt painted eof_gone %d times, want 1", n)
		}
	})
}

func TestDeletedNeighbourGrownContextAndReload(t *testing.T) {
	oldSrc := strings.Join([]string{
		"package p",
		"",
		"func gone() {",
		"\tprintln(\"grown gone\")",
		"}",
		"func gap0() {}",
		"func gap1() {}",
		"func gap2() {}",
		"func gap3() {}",
		"func gap4() {}",
		"func chg() int {",
		"\tx := 1",
		"\treturn x",
		"}",
		"",
	}, "\n")
	newSrc := strings.Join([]string{
		"package p",
		"",
		"func gap0() {}",
		"func gap1() {}",
		"func gap2() {}",
		"func gap3() {}",
		"func gap4() {}",
		"func chg() int {",
		"\tx := 2",
		"\treturn x",
		"}",
		"",
	}, "\n")
	doc1, vd, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
	if len(doc1.Items) != 2 {
		t.Fatalf("premise: want 2 items, got %d", len(doc1.Items))
	}
	src := New(bufs)
	t.Cleanup(src.Close)
	o := tintOpts(tintTheme())
	o.Context = 3
	snap := src.Update(doc1, o)
	ids := dnItemIDs(doc1, snap, vd)
	var chgIt *reviewdoc.Item
	for _, it := range doc1.Items {
		if len(it.Excerpts[0].Parts[0].New) > 0 {
			chgIt = it
		}
	}
	// Grow chg upward by 6 lines so its context crosses gone's anchor (func gap0() {}).
	if !src.Grow(ids[chgIt.Content], 6, 0) {
		t.Fatal("premise: Grow refused")
	}
	idx, _ := snap.Index(ids[chgIt.Content])
	win, _ := snap.Item(idx).Text.Window(vd.Buf.Snapshot())
	if win.First > 2 {
		t.Fatalf("premise: grown chg window [%d, %d] did not cross gone's anchor line 2", win.First, win.Last)
	}
	if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[chgIt.Content]), "grown gone"); n != 0 {
		t.Errorf("grown chg painted gone's removed row %d times", n)
	}

	// Reload (Update): grown context survives AND gone's removed row still stays suppressed in chg.
	doc2, _, _ := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
	snap2 := src.Update(doc2, o)
	ids2 := dnItemIDs(doc2, snap2, vd)
	var chgIt2 *reviewdoc.Item
	for _, it := range doc2.Items {
		if len(it.Excerpts[0].Parts[0].New) > 0 {
			chgIt2 = it
		}
	}
	if n := dnCountNeedle(dnRemovedLinesIn(t, snap2, vd, ids2[chgIt2.Content]), "grown gone"); n != 0 {
		t.Errorf("after reload: grown chg painted gone's removed row %d times", n)
	}

	// PatchReload introducing a brand-new deletion next to an already-built unchanged chg item.
	midSrc := strings.Join([]string{
		"package p",
		"",
		"func gone() {",
		"\tprintln(\"grown gone\")",
		"}",
		"func gap0() {}",
		"func chg() int {",
		"\tx := 2",
		"\treturn x",
		"}",
		"",
	}, "\n")
	baseForPatch := strings.Replace(midSrc, "x := 2", "x := 1", 1)
	rootP := t.TempDir()
	pathP := filepath.Join(rootP, "a.go")
	if err := os.WriteFile(pathP, []byte(baseForPatch), 0o644); err != nil {
		t.Fatal(err)
	}
	baseID := gitCommitBase(t, rootP)
	makeDoc := func(cur string) *reviewdoc.Doc {
		if err := os.WriteFile(pathP, []byte(cur), 0o644); err != nil {
			t.Fatal(err)
		}
		cs, err := changeset.Load(context.Background(), rootP, baseID, "", changeset.Options{Git: diskGit})
		if err != nil {
			t.Fatal(err)
		}
		l, err := ledger.Build(gounits.Split(cs))
		if err != nil {
			t.Fatal(err)
		}
		d, err := reviewdoc.Build(l, nil, reviewdoc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	vdPatch := view.NewDocument(midSrc, buffer.Options{})
	t.Cleanup(vdPatch.Close)
	bufsPatch := &memBuffers{docs: map[string]*view.Document{"a.go": vdPatch}}
	srcPatch := New(bufsPatch)
	t.Cleanup(srcPatch.Close)

	dBefore := makeDoc(midSrc)
	srcPatch.Update(dBefore, o)
	if len(dBefore.Items) != 1 {
		t.Fatalf("premise: want 1 item before deletion, got %d", len(dBefore.Items))
	}
	afterSrc := strings.Replace(midSrc, "func gone() {\n\tprintln(\"grown gone\")\n}\n", "", 1)
	vdPatch2 := view.NewDocument(afterSrc, buffer.Options{})
	t.Cleanup(vdPatch2.Close)
	bufsPatch.docs["a.go"] = vdPatch2
	dAfter := makeDoc(afterSrc)
	if len(dAfter.Items) != 2 {
		t.Fatalf("premise: want 2 items after deletion, got %d", len(dAfter.Items))
	}
	plan := PlanReload(dBefore, dAfter)
	if _, ok := srcPatch.PatchReload(o, plan); !ok {
		srcPatch.Update(dAfter, o)
	}
	snapAfter := srcPatch.Current()
	idsAfter := dnItemIDs(dAfter, snapAfter, vdPatch2)
	for _, it := range dAfter.Items {
		if len(it.Excerpts[0].Parts[0].New) > 0 {
			if n := dnCountNeedle(dnRemovedLinesIn(t, snapAfter, vdPatch2, idsAfter[it.Content]), "grown gone"); n != 0 {
				t.Errorf("after PatchReload introducing deletion: reused chg painted gone's removed row %d times", n)
			}
		}
	}
}

func TestDeletedNeighbourTickedOrFolded(t *testing.T) {
	oldSrc := strings.Join([]string{
		"package p",
		"",
		"func keep0() {}",
		"func gone() {",
		"\tprintln(\"folded gone\")",
		"}",
		"func chg() int {",
		"\tx := 1",
		"\treturn x",
		"}",
		"",
	}, "\n")
	newSrc := strings.Join([]string{
		"package p",
		"",
		"func keep0() {}",
		"func chg() int {",
		"\tx := 2",
		"\treturn x",
		"}",
		"",
	}, "\n")
	d0, vd, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
	var goneIt, chgIt *reviewdoc.Item
	for _, it := range d0.Items {
		if len(it.Excerpts[0].Parts[0].New) == 0 {
			goneIt = it
		} else {
			chgIt = it
		}
	}
	// Mark goneIt reviewed AND fold it.
	doc, err := reviewdoc.Build(d0.Ledger, []reviewdoc.Mark{{Content: goneIt.Content}}, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	src := New(bufs)
	t.Cleanup(src.Close)
	o := tintOpts(tintTheme())
	o.Context = 3
	o.Fold = map[reviewdoc.ContentID]bool{goneIt.Content: true}
	snap := src.Update(doc, o)
	ids := dnItemIDs(doc, snap, vd)
	if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[chgIt.Content]), "folded gone"); n != 0 {
		t.Errorf("chg painted ticked+folded gone's removed row %d times", n)
	}
}

func TestDeletedNeighbourCRLFAndNonGo(t *testing.T) {
	t.Run("CRLF", func(t *testing.T) {
		oldSrc := strings.Join([]string{
			"package p",
			"",
			"func keep0() {}",
			"func gone() {",
			"\tprintln(\"crlf gone\")",
			"}",
			"func chg() int {",
			"\tx := 1",
			"\treturn x",
			"}",
			"",
		}, "\r\n")
		newSrc := strings.Join([]string{
			"package p",
			"",
			"func keep0() {}",
			"func chg() int {",
			"\tx := 2",
			"\treturn x",
			"}",
			"",
		}, "\r\n")
		doc, vd, bufs := buildReviewDocSplit(t, "a.go", oldSrc, newSrc, true)
		if len(doc.Items) != 2 {
			t.Fatalf("premise: want 2 items, got %d", len(doc.Items))
		}
		src := New(bufs)
		t.Cleanup(src.Close)
		o := tintOpts(tintTheme())
		o.Context = 3
		snap := src.Update(doc, o)
		ids := dnItemIDs(doc, snap, vd)
		var goneIt, chgIt *reviewdoc.Item
		for _, it := range doc.Items {
			if len(it.Excerpts[0].Parts[0].New) == 0 {
				goneIt = it
			} else {
				chgIt = it
			}
		}
		if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[chgIt.Content]), "crlf gone"); n != 0 {
			t.Errorf("CRLF chg painted gone's removed row %d times", n)
		}
		if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[goneIt.Content]), "crlf gone"); n != 1 {
			t.Errorf("CRLF gone painted its own removed row %d times, want 1", n)
		}
		if got, ok := snap.BaseHome("a.go", strings.Index(oldSrc, "crlf gone")); !ok || got != ids[goneIt.Content] {
			t.Errorf("CRLF BaseHome = (%d, %v), want (%d, true)", got, ok, ids[goneIt.Content])
		}
	})

	t.Run("NonGoSplitItems", func(t *testing.T) {
		oldSrc := "l0\nl1\nremoved_a\nremoved_b\nanchor\nold_val\nl6\nl7\n"
		newSrc := "l0\nl1\nanchor\nnew_val\nl6\nl7\n"
		doc, vd, bufs := buildReviewDocSplit(t, "notes.txt", oldSrc, newSrc, false)
		if len(doc.Items) != 2 {
			t.Fatalf("premise: want 2 items in notes.txt, got %d", len(doc.Items))
		}
		src := New(bufs)
		t.Cleanup(src.Close)
		o := tintOpts(tintTheme())
		o.Context = 3
		snap := src.Update(doc, o)
		ids := dnItemIDs(doc, snap, vd)
		var delIt, chgIt *reviewdoc.Item
		for _, it := range doc.Items {
			if len(it.Excerpts[0].Parts[0].New) == 0 {
				delIt = it
			} else {
				chgIt = it
			}
		}
		if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[chgIt.Content]), "removed_a"); n != 0 {
			t.Errorf("non-Go chg painted deletion's removed row %d times", n)
		}
		if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[delIt.Content]), "removed_a"); n != 1 {
			t.Errorf("non-Go deletion painted its own row %d times, want 1", n)
		}
		if got, ok := snap.BaseHome("notes.txt", strings.Index(oldSrc, "removed_b")); !ok || got != ids[delIt.Content] {
			t.Errorf("non-Go BaseHome = (%d, %v), want (%d, true)", got, ok, ids[delIt.Content])
		}
	})
}

func TestDeletedNeighbourR102Cost2000Items(t *testing.T) {
	// 2000 live items across 10 files (100 pure deletions + 100 changes per file):
	// OtherRemovedCovers must allocate 0 times per call and stay O(log K).
	const (
		nFiles = 10
		nPairs = 100 // 200 items/file -> 2000 total live items
	)
	root := t.TempDir()
	newTexts := make(map[string]string, nFiles)
	for f := range nFiles {
		name := fmt.Sprintf("f%02d.go", f)
		var oldB, newB strings.Builder
		oldB.WriteString("package p\n\n")
		newB.WriteString("package p\n\n")
		for i := range nPairs {
			fmt.Fprintf(&oldB, "func k%02d_%03d() {}\nfunc g%02d_%03d() { _ = %d }\nfunc c%02d_%03d() int {\n\treturn %d\n}\n",
				f, i, f, i, i, f, i, i)
			fmt.Fprintf(&newB, "func k%02d_%03d() {}\nfunc c%02d_%03d() int {\n\treturn %d\n}\n",
				f, i, f, i, i+10000)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(oldB.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		newTexts[name] = newB.String()
	}
	baseID := gitCommitBase(t, root)
	docs := make(map[string]*view.Document, nFiles)
	for name, body := range newTexts {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		vd := view.NewDocument(body, buffer.Options{})
		t.Cleanup(vd.Close)
		docs[name] = vd
	}
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := reviewdoc.Build(l, nil, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Items) != nFiles*nPairs*2 {
		t.Fatalf("premise: want %d items, got %d", nFiles*nPairs*2, len(doc.Items))
	}
	src := New(&memBuffers{docs: docs})
	t.Cleanup(src.Close)
	o := tintOpts(tintTheme())
	o.Context = 3
	snap := src.Update(doc, o)

	// Pick a middle changed item and its adjacent deletion in f05.go.
	var midDel, midChg *reviewdoc.Item
	for _, it := range doc.Items {
		if it.NewPath != "f05.go" {
			continue
		}
		if strings.Contains(string(it.Excerpts[0].Parts[0].Old), "func g05_050()") {
			midDel = it
		}
		if strings.Contains(string(it.Excerpts[0].Parts[0].New), "return 10050") {
			midChg = it
		}
	}
	if midDel == nil || midChg == nil {
		t.Fatalf("premise: missing middle items (del=%v chg=%v)", midDel != nil, midChg != nil)
	}
	pt := midDel.Excerpts[0].Parts[0]
	allocs := testing.AllocsPerRun(100, func() {
		if !doc.OtherRemovedCovers("f05.go", pt.BaseOff, pt.BaseOff+len(pt.Old), midChg.Content, true) {
			t.Fatal("OtherRemovedCovers returned false for adjacent pure deletion")
		}
	})
	if allocs > 0 {
		t.Errorf("OtherRemovedCovers allocated %.1f times/call at 2000 items, want 0", allocs)
	}

	vd := docs["f05.go"]
	ids := dnItemIDs(doc, snap, vd)
	if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[midChg.Content]), "func g05_050()"); n != 0 {
		t.Errorf("2000-item review: midChg painted adjacent deletion %d times", n)
	}
	if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, ids[midDel.Content]), "func g05_050()"); n != 1 {
		t.Errorf("2000-item review: midDel painted its own deletion %d times, want 1", n)
	}
}

func TestDeletedNeighbourZoomShowsAndUnzoomHides(t *testing.T) {
	cases := []struct {
		name     string
		oldSrc   string
		newSrc   string
		goneLine string
		chgLine  string // optional: changed item's own removed line
	}{
		{
			name: "SeparateDeletion",
			oldSrc: strings.Join([]string{
				"package p",
				"",
				"func keep0() {}",
				"func gone() {",
				"\tprintln(\"gone body\")",
				"}",
				"func chg() int {",
				"\tx := 1",
				"\treturn x",
				"}",
				"func tail0() {}",
				"",
			}, "\n"),
			newSrc: strings.Join([]string{
				"package p",
				"",
				"func keep0() {}",
				"func chg() int {",
				"\tx := 2",
				"\treturn x",
				"}",
				"func tail0() {}",
				"",
			}, "\n"),
			goneLine: "gone body",
		},
		{
			name: "MergedAboveChangedHeader",
			oldSrc: strings.Join([]string{
				"package p",
				"",
				"func keep0() {}",
				"func gone() {",
				"\tprintln(\"gone merged\")",
				"}",
				"func chg() int {",
				"\treturn 1",
				"}",
				"func tail0() {}",
				"",
			}, "\n"),
			newSrc: strings.Join([]string{
				"package p",
				"",
				"func keep0() {}",
				"func chg() string {",
				"\treturn \"1\"",
				"}",
				"func tail0() {}",
				"",
			}, "\n"),
			goneLine: "gone merged",
			chgLine:  "func chg() int",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, vd, bufs := buildReviewDocSplit(t, "a.go", tc.oldSrc, tc.newSrc, true)
			if len(doc.Items) != 2 {
				t.Fatalf("premise: want 2 items (gone, chg), got %d", len(doc.Items))
			}
			src := New(bufs)
			t.Cleanup(src.Close)
			o := tintOpts(tintTheme())
			o.Context = 3
			snap := src.Update(doc, o)
			ids := dnItemIDs(doc, snap, vd)

			var gone, chg *reviewdoc.Item
			for _, it := range doc.Items {
				if strings.Contains(string(it.Excerpts[0].Parts[0].Old), tc.goneLine) {
					gone = it
				} else {
					chg = it
				}
			}
			if gone == nil || chg == nil {
				t.Fatalf("premise: missing items (gone=%v chg=%v)", gone != nil, chg != nil)
			}
			goneID, chgID := ids[gone.Content], ids[chg.Content]

			// Unzoomed: chg suppresses/splits gone's body row; gone paints it.
			if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, chgID), tc.goneLine); n != 0 {
				t.Fatalf("before zoom: chg painted %q %d times, want 0", tc.goneLine, n)
			}
			if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, goneID), tc.goneLine); n != 1 {
				t.Fatalf("before zoom: gone painted %q %d times, want 1", tc.goneLine, n)
			}

			// Zoom chg: whole-file view paints every removed row in place
			// (neither suppressed nor split), while gone still paints its own.
			if !src.Zoom(chgID) {
				t.Fatal("Zoom(chg) returned false")
			}
			zoomRem := dnRemovedLinesIn(t, snap, vd, chgID)
			if n := dnCountNeedle(zoomRem, tc.goneLine); n != 1 {
				t.Errorf("zoomed chg painted %q %d times, want 1; rows=%v", tc.goneLine, n, zoomRem)
			}
			if tc.chgLine != "" {
				if n := dnCountNeedle(zoomRem, tc.chgLine); n != 1 {
					t.Errorf("zoomed chg painted own %q %d times, want 1; rows=%v", tc.chgLine, n, zoomRem)
				}
			}
			if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, goneID), tc.goneLine); n != 1 {
				t.Errorf("while chg zoomed: gone painted %q %d times, want 1", tc.goneLine, n)
			}

			// Unzoom chg: deletion's body row is gone from chg again.
			if !src.Zoom(chgID) {
				t.Fatal("unzoom Zoom(chg) returned false")
			}
			unzoomRem := dnRemovedLinesIn(t, snap, vd, chgID)
			if n := dnCountNeedle(unzoomRem, tc.goneLine); n != 0 {
				t.Errorf("after unzoom: chg painted %q %d times, want 0; rows=%v", tc.goneLine, n, unzoomRem)
			}
			if tc.chgLine != "" {
				if n := dnCountNeedle(unzoomRem, tc.chgLine); n != 1 {
					t.Errorf("after unzoom: chg painted own %q %d times, want 1; rows=%v", tc.chgLine, n, unzoomRem)
				}
			}
			if n := dnCountNeedle(dnRemovedLinesIn(t, snap, vd, goneID), tc.goneLine); n != 1 {
				t.Errorf("after unzoom: gone painted %q %d times, want 1", tc.goneLine, n)
			}
		})
	}
}
