package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZNeonOlderStateFlashesBackAfterBuildFinishes:
// While a full build of doc0 is under way (e.g. after a theme change), the user
// marks an item and sees the check mark on the very next frame. If the build's
// end cannot patch directly to w.rv.shown in one call (e.g. the user clicked
// More/Less during the build, or marked enough live files to exceed PatchBudget),
// Source.commit overwrites s.cur with the older pre-mark doc0 and starts a new
// multi-frame build, flashing the already-shown check mark back to unmarked.
func TestZZNeonOlderStateFlashesBackAfterBuildFinishes(t *testing.T) {
	t.Run("more_toggled_during_build", func(t *testing.T) {
		g, _ := inplaceRig(t, 150)
		defer func(n int) { codeStep = n }(codeStep)
		codeStep = 64 * 40 // multi-frame build

		k := 3
		if err := g.w.CodeReveal(k); err != nil {
			t.Fatal(err)
		}
		g.rest()

		// Start a full build of the current document (as a theme change does).
		g.w.rv.code.words = ""
		g.w.refreshCode()
		if !g.w.codeBuilding() {
			t.Fatal("premise: a build is under way")
		}
		g.frame()
		if !g.w.codeBuilding() {
			t.Fatal("premise: build spans multiple frames")
		}

		// User marks item k during the build -> patched onto s.cur immediately.
		hd := g.w.codeHeads()[k-1]
		it := g.w.ReviewComposite().ItemOf(hd)
		g.w.codeAction(g.h, hd, reviewcomp.ActMark)
		g.frame()

		l := g.w.ReviewList()
		checkMarked := func(where string) {
			t.Helper()
			p, _ := l.Painted().(*reviewcomp.Snapshot)
			hd2, ok := p.Head(it.Content)
			if !ok {
				t.Fatalf("%s: item missing from painted composite", where)
			}
			i, _ := p.Index(hd2)
			for _, c := range p.Item(i).Head.Cells {
				if c.Role == view.CellMark && c.Mark == view.MarkOpen {
					t.Fatalf("%s: older unmarked state flashed back after mark was already shown", where)
				}
			}
		}
		checkMarked("frame after mark")
		if !g.w.codeBuilding() {
			t.Fatal("premise: build still running after mark frame")
		}

		// User toggles More (ActClaim) while the build is still running.
		g.w.codeAction(g.h, hd, reviewcomp.ActClaim)

		// Advance frames until all builds finish; no frame may flash back unmarked.
		for frame := 1; frame <= 500; frame++ {
			g.frame()
			checkMarked(fmt.Sprintf("frame %d after More toggle (building=%v)", frame, g.w.codeBuilding()))
			if !g.w.codeBuilding() {
				break
			}
		}
	})

	t.Run("marks_over_patch_budget_during_build", func(t *testing.T) {
		g, _ := inplaceRig(t, 150)
		defer func(n int) { codeStep = n }(codeStep)
		codeStep = 64 * 40 // PatchBudget = 2560 ticks (< 2 live files at tickFile=2048 each)

		// Reveal item 1 and start a multi-frame build.
		if err := g.w.CodeReveal(1); err != nil {
			t.Fatal(err)
		}
		g.rest()
		g.w.rv.code.words = ""
		g.w.refreshCode()
		g.frame()
		if !g.w.codeBuilding() {
			t.Fatal("premise: build spans multiple frames")
		}

		// Mark 3 different live files on consecutive frames during the build.
		// Each single mark patches s.cur (1 file fits because a row is never cut),
		// so all 3 marks are painted on screen.
		heads := g.w.codeHeads()
		var marked []*reviewdoc.Item
		seenFile := map[string]bool{}
		for _, hd := range heads {
			it := g.w.ReviewComposite().ItemOf(hd)
			if it == nil || it.NewPath == "" || seenFile[it.NewPath] {
				continue
			}
			// Only pick live files (first 64).
			if len(g.w.ReviewComposite().Texts(it.Content)) == 0 {
				continue
			}
			seenFile[it.NewPath] = true
			marked = append(marked, it)
			g.w.codeAction(g.h, hd, reviewcomp.ActMark)
			g.frame()
			if len(marked) == 3 {
				break
			}
		}
		if len(marked) < 3 {
			t.Fatal("premise: need 3 marked items in distinct live files")
		}
		if !g.w.codeBuilding() {
			t.Fatal("premise: build still running after 3 marks")
		}

		// Verify all 3 are shown marked right now.
		l := g.w.ReviewList()
		checkAllMarked := func(where string) {
			t.Helper()
			p, _ := l.Painted().(*reviewcomp.Snapshot)
			for idx, it := range marked {
				hd2, ok := p.Head(it.Content)
				if !ok {
					t.Fatalf("%s: item %d missing from painted composite", where, idx)
				}
				i, _ := p.Index(hd2)
				for _, c := range p.Item(i).Head.Cells {
					if c.Role == view.CellMark && c.Mark == view.MarkOpen {
						t.Fatalf("%s: item %d flashed back to unmarked after already being shown marked", where, idx)
					}
				}
			}
		}
		checkAllMarked("before build commits")

		for frame := 1; frame <= 500; frame++ {
			g.frame()
			checkAllMarked(fmt.Sprintf("frame %d (building=%v)", frame, g.w.codeBuilding()))
			if !g.w.codeBuilding() {
				break
			}
		}
	})
}

// TestZZNeonMarkFrameScansAllItemHeadsWhenReviewFocused:
// When the review pane has focus (the normal case when pressing the mark key),
// paintHint() calls foldHints() and itemHints(), both of which call
// snap.ItemHeads() instead of snap.Heads(). Every mark creates a new Snapshot
// with itemHeadsOK=false, forcing an O(total items) scan and O(total items)
// slice allocation on every single mark frame.
func TestZZNeonMarkFrameScansAllItemHeadsWhenReviewFocused(t *testing.T) {
	sizes := []int{150, 1200}
	hintBytes := make([]uint64, len(sizes))
	for si, n := range sizes {
		g, _ := inplaceRig(t, n)
		k := n / 2
		if err := g.w.CodeReveal(k); err != nil {
			t.Fatal(err)
		}
		// Focus the review pane (so paintHint renders foldHints & itemHints).
		g.w.setFocus(g.h, paneRight)
		g.rest()

		hd := g.w.codeHeads()[k-1]
		// Mark item k (creating a new patched Snapshot with itemHeadsOK == false)
		// without calling CodeMarkPoint/codeHeads afterward.
		g.w.codeAction(g.h, hd, reviewcomp.ActMark)
		if g.w.codeBuilding() {
			t.Fatalf("%d files: mark began a build", n)
		}

		// Measure the hint computation that Frame() runs in paintHint() on the
		// fresh patched Snapshot: foldHints() and itemHints() should be O(1)
		// via snap.Heads(), not O(N) via snap.ItemHeads().
		// Least of three: gmeasure counts process-wide allocations, so a
		// background goroutine allocating during one run inflates it; the
		// hint computation's own cost is in every run.
		var cost gcost
		for i := 0; i < 3; i++ {
			c := gmeasure(func() {
				_ = g.w.foldHints()
				_ = g.w.itemHints()
			})
			if i == 0 || c.bytes < cost.bytes {
				cost = c
			}
		}
		hintBytes[si] = cost.bytes
		t.Logf("%d files: foldHints+itemHints on fresh patched snapshot allocated %d bytes (%d allocs, %v)", n, cost.bytes, cost.allocs, cost.d)
	}
	lo, hi := hintBytes[0], hintBytes[1]
	if hi > lo*2+1024 {
		t.Fatalf("foldHints+itemHints on a fresh mark snapshot grew linearly with review size: %d bytes at %d files vs %d bytes at %d files (calling snap.ItemHeads() instead of snap.Heads())",
			lo, sizes[0], hi, sizes[1])
	}
}

// TestZZNeonMarkInMultiItemFileReasksAllScrollbarTicks:
// Segments are cut every 4 items (segItems=4) so marking one item in a big file
// rebuilds at most 4 items. However, Workspace.listLaneKey() includes the whole
// *reviewcomp.Snapshot pointer (k.rv = cv.src.Current()), so every mark changes
// the List's LaneKey and invalidates every live item in listLane.marked, causing
// view.List.laneTicks to re-ask all live items in one frame without any budget.
func TestZZNeonMarkInMultiItemFileReasksAllScrollbarTicks(t *testing.T) {
	run := func(funcsPerFile int) work.Counts {
		// 10 files (well under MaxFiles=64 so all items are live), varying items per file.
		base := map[string]string{"main.go": "package main\n\nfunc main() {}\n"}
		workFiles := map[string]string{"main.go": "package main\n\nfunc main() {}\n"}
		for i := 0; i < 10; i++ {
			rel := fmt.Sprintf("p/f%02d.go", i)
			base[rel] = gfile("p", rel, funcsPerFile, 4, 0)
			workFiles[rel] = gfile("p", rel, funcsPerFile, 4, 1)
		}
		root := grepo(t, base, workFiles)
		sc := gscene{root: root, open: "main.go"}
		g := gopen(t, sc, reviewdoc.NewMemStore())
		g.frame()
		g.land()
		g.rest()
		for i := 0; i < 2000 && g.w.codeBuilding(); i++ {
			g.frame()
		}
		// Let scrollbar ticks settle across all items.
		for i := 0; i < 100; i++ {
			g.frame()
		}
		if g.w.reviewCode() == nil || g.w.codeBuilding() {
			t.Fatal("premise: review built and at rest")
		}
		k := len(g.w.codeHeads()) / 2
		if err := g.w.CodeReveal(k); err != nil {
			t.Fatal(err)
		}
		g.rest()
		for i := 0; i < 20; i++ {
			g.frame()
		}
		work.Start()
		g.pressMark(k)
		g.frame()
		return work.Stop()
	}

	lo := run(4)  // 40 live items
	hi := run(40) // 400 live items (10x more items, still 10 live files)
	t.Logf("Items work: %d at 40 items, %d at 400 items", lo[work.Items], hi[work.Items])
	if hi[work.Items] > lo[work.Items]+lo[work.Items]/2+64 {
		t.Fatalf("marking 1 item in a 10-file review grew per-frame work with total live items: %d Items at 40 items vs %d Items at 400 items (listLaneKey changes on every snapshot, re-asking every marked item)",
			lo[work.Items], hi[work.Items])
	}
}

// TestZZNeonMarkRefusedOnUnsavedFileWhenAgentEditsOtherFile:
// The user is reading file B (which has an unsaved edit in a non-overlapping
// line, already painted on screen). While an agent edits a different file A,
// the reload runs PatchReload. Because seg.docsSame checks doc.Buf.Rev() != d.rev,
// PatchReload rebuilds file B's segment into a new *seg even though only file A
// changed on disk. As a result, the user's mark press on file B is refused on
// the first try ("Review changed — check the updated diff and try again").
func TestZZNeonMarkRefusedOnUnsavedFileWhenAgentEditsOtherFile(t *testing.T) {
	base := map[string]string{
		"main.go": "package main\n\nfunc main() {}\n",
		"a.go":    "package main\n\nfunc Alpha() int {\n\treturn 1\n}\n",
		"b.go":    "package main\n\nfunc UnchangedTop() int {\n\treturn 0\n}\n\n" + strings.Repeat("\n", 20) + "func Beta() int {\n\treturn 1\n}\n",
	}
	workFiles := map[string]string{
		"main.go": base["main.go"],
		"a.go":    "package main\n\nfunc Alpha() int {\n\treturn 2\n}\n",
		"b.go":    "package main\n\nfunc UnchangedTop() int {\n\treturn 0\n}\n\n" + strings.Repeat("\n", 20) + "func Beta() int {\n\treturn 2\n}\n",
	}
	root := grepo(t, base, workFiles)
	g := gopen(t, gscene{root: root, open: "main.go"}, reviewdoc.NewMemStore())
	g.frame()
	g.land()
	g.rest()
	for i := 0; i < 500 && g.w.codeBuilding(); i++ {
		g.frame()
	}
	g.rest()

	// Find item for b.go.
	var itB *reviewdoc.Item
	var numB int
	for i, hd := range g.w.codeHeads() {
		it := g.w.ReviewComposite().ItemOf(hd)
		if it != nil && it.NewPath == "b.go" {
			itB = it
			numB = i + 1
			break
		}
	}
	if itB == nil {
		t.Fatal("premise: b.go item not found")
	}
	if err := g.w.CodeReveal(numB); err != nil {
		t.Fatal(err)
	}
	g.rest()

	// User makes an unsaved edit at the top of b.go (outside Beta's lines),
	// then a frame paints the review pane with b.go's live excerpt up to date.
	bName, err := g.w.reviewed("b.go")
	if err != nil {
		t.Fatal(err)
	}
	tb := g.w.tabs[bName]
	if tb == nil {
		t.Fatal("premise: b.go is live and open in tabs")
	}
	snap := tb.doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// note\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	g.frame()
	g.frame()

	// Now an agent edits file a.go (a completely different file) on disk.
	newA := "package main\n\nfunc Alpha() int {\n\treturn 3\n}\n"
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(newA), 0o644); err != nil {
		t.Fatal(err)
	}
	g.w.reviewDirty.Store(true)
	g.frame() // starts reload
	g.awaitLoad()

	// Poll takes in the reload of a.go between frames (e.g. pointer move),
	// then the user clicks the mark control of b.go on the first try.
	at, ok := g.w.CodeMarkPoint(numB)
	if !ok {
		t.Fatal("premise: b.go mark control was painted")
	}
	g.w.Event(g.h, port.PointerEvent{Kind: port.PointerMove, Pos: at})
	g.pressMark(numB)

	after, _ := g.w.rv.shown.Item(itB.Content)
	if after == nil || !(after.State == reviewdoc.Reviewed) {
		t.Fatalf("mark press on b.go was refused on first try when agent edited unrelated a.go while b.go had an unsaved edit: msg=%q", g.w.Message())
	}
}
