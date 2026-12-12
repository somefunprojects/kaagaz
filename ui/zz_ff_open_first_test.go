package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/wire"
)

// BIG (open-first / stale row): every path that opens a folded file first
// (itemStep, callStep/landItem, agentStep/landPlace) calls l.EditorOf(x.ID)
// immediately after FoldFile (or inside stepCode/landPending), before view.List
// has painted/synced the new snapshot. List.EditorOf looks up x.ID in l.snap
// (the last painted snapshot, where the file was still folded) and returns nil,
// so landItem never focuses the excerpt and landPlace never lands on the stop's
// line or sets w.rv.here.
func TestZZFFOpenFirstStaleListSnapFailsToLandExcerpt(t *testing.T) {
	t.Run("item_step_into_folded_file_leaves_caret_out_of_excerpt", func(t *testing.T) {
		l, s := fcSurface(t, 4)
		defer l.Close()
		w := l.W
		// setup: fcSurface's tabs take in its writes and the review loads again after; a
		// step while that is under way met it (4 land tries, 2026-12-04..05), as the
		// siblings did before 990c75b93
		fcTabsCaughtUp(t, l, s, 4)

		// Ensure a/a.go has live excerpts before folding so opening it restores live excerpts.
		s.until("a/a.go live", func() bool { return w.CodeGoTo(s.h, "return 222") == nil })
		s.frame()
		ffFold(t, w, s, "a/a.go", true)

		w.ReviewList().Unfocus(paneHost{s.h})
		w.dropAim()
		// First item in the review is a/a.go (One() with //nolint).
		// One CmdItemNext must open a/a.go AND place the caret inside its live excerpt.
		w.Run(s.h, CmdItemNext)
		s.until("built", func() bool { return !w.codeBuilding() })
		s.frame()

		if w.fileFoldedNow("a/a.go") {
			t.Fatal("premise: CmdItemNext did not open a/a.go")
		}
		if it := w.caretItem(); it == nil || it.Header.Title != "a/a.go" {
			t.Fatalf("after one CmdItemNext into folded a/a.go: caretItem() = %v (want caret inside a/a.go's live excerpt, not stuck on head); message %q, loading %v, dirty %v", it, w.Message(), w.rv.loading, w.reviewDirty.Load())
		}
	})

	t.Run("landItem_into_folded_file_leaves_caret_out_of_excerpt", func(t *testing.T) {
		l, s := fcSurface(t, 4)
		defer l.Close()
		w := l.W
		fcTabsCaughtUp(t, l, s, 4) // setup, as in the subtest above

		s.until("b/b.go live", func() bool { return w.CodeGoTo(s.h, "//nolint") == nil })
		s.frame()
		ffFold(t, w, s, "b/b.go", true)

		var target reviewdoc.ContentID
		for _, it := range w.rv.shown.Items {
			if it.Header.Title == "b/b.go" {
				target = it.Content
				break
			}
		}
		if !w.landItem(s.h, target) {
			t.Fatal("premise: landItem returned false")
		}
		s.until("built", func() bool { return !w.codeBuilding() })
		s.frame()

		if it := w.caretItem(); it == nil || it.Content != target {
			t.Fatalf("after landItem into folded b/b.go: caretItem() = %v (want caret in b/b.go's live excerpt); message %q, loading %v, dirty %v", it, w.Message(), w.rv.loading, w.reviewDirty.Load())
		}
	})

	t.Run("agent_walk_stop_in_folded_file_misses_line_and_highlight", func(t *testing.T) {
		r := newOrderRig(t)
		if _, err := r.order("# Walk\nnotes.txt:21-26\n"); err != nil {
			t.Fatal(err)
		}
		ffFold(t, r.w, r.s, "notes.txt", true)

		msg, line := r.step(CmdCallNext)
		if r.w.fileFoldedNow("notes.txt") {
			t.Fatal("premise: agent step did not open notes.txt")
		}
		if line != 21 || r.w.rv.here == nil {
			t.Fatalf("agent step into folded notes.txt:21-26 landed on line %d, here=%v (msg=%q); want line 21 with highlight", line, r.w.rv.here, msg)
		}
	})
}

// BIG (open-first during multi-frame build): once foldFile(false, F) starts a
// whole build, F is immediately removed from cv.foldFiles while the shown
// snapshot still has F folded. Subsequent steps call openFileOf(c), which sees
// !cv.foldFiles[F] and falsely returns true. As a result:
//   - agentStep sees snap.Head(c)==false and skips stops in the opening Code
//     file as "skipped (hidden section)";
//   - callStep skips items in the opening file, lands on a later file, and
//     never cancels landAfter — so landPending yanks the caret back when the
//     build finishes.
func TestZZFFOpenFirstMidBuildSecondStepSkipsAndYanks(t *testing.T) {
	t.Run("agent_walk_second_step_reports_hidden_section_for_opening_code_file", func(t *testing.T) {
		r := newOrderRig(t)
		if _, err := r.order("# Walk\nnotes.txt:5-6\nnotes.txt:21-26\n"); err != nil {
			t.Fatal(err)
		}
		ffFold(t, r.w, r.s, "notes.txt", true)

		// Force open to take a multi-frame whole build (budget < one open).
		savedStep := codeStep
		codeStep = 16
		defer func() { codeStep = savedStep }()

		// Press 1 starts opening notes.txt via whole build (does not finish in 1 slice).
		r.w.Run(r.s.h, CmdCallNext)
		if !r.w.codeBuilding() {
			t.Fatal("premise: expected multi-frame whole build to open notes.txt")
		}
		// Press 2 while build is still running targets stop 2 (notes.txt:21-26).
		r.w.Run(r.s.h, CmdCallNext)
		if strings.Contains(r.w.Message(), "hidden section") {
			t.Fatalf("second agent step while opening folded Code file falsely reported %q", r.w.Message())
		}
	})

	t.Run("call_step_skips_opening_file_and_stale_landAfter_yanks_caret_back", func(t *testing.T) {
		l, s := fcSurface(t, 12)
		defer l.Close()
		w := l.W

		// Fold gen/g.go (12 items, middle/end of call order).
		ffFold(t, w, s, "gen/g.go", true)

		// Find an item in gen/g.go and an open item in another file (b/b.go).
		var genItem, bItem reviewdoc.ContentID
		for _, it := range w.rv.shown.Items {
			if it.Header.Title == "gen/g.go" && genItem == (reviewdoc.ContentID{}) {
				genItem = it.Content
			}
			if it.Header.Title == "b/b.go" && bItem == (reviewdoc.ContentID{}) {
				bItem = it.Content
			}
		}

		savedStep := codeStep
		codeStep = 16
		defer func() { codeStep = savedStep }()

		// Step 1: landItem on folded gen/g.go starts a multi-frame whole build and sets landAfter=genItem.
		w.landItem(s.h, genItem)
		if !w.codeBuilding() {
			t.Fatal("premise: expected multi-frame whole build for gen/g.go")
		}
		// User moves on to b/b.go before the build finishes.
		if !w.landItem(s.h, bItem) {
			t.Fatal("premise: landing on open b/b.go failed")
		}
		// Now let the build finish.
		codeStep = savedStep
		s.until("build finished", func() bool { return !w.codeBuilding() })
		s.frame()

		// Caret must stay on b/b.go; stale landAfter must NOT yank it back to gen/g.go.
		at := w.caretItem()
		if at == nil {
			if hd, ok := w.headWithCaret(); ok {
				at = w.ReviewComposite().ItemOf(hd)
			}
		}
		if at == nil || at.Header.Title != "b/b.go" {
			t.Fatalf("stale landAfter yanked caret away from b/b.go to %v after build finished", at)
		}
	})
}

// BIG (fold/open during build in Workspace): when a folded file is opened via
// jumpToComment while a multi-frame build is already running, foldFile deletes
// from cv.foldFiles in place — mutating the in-flight build's aliased
// b.o.FoldFiles map. The build commits with the file still folded while
// Snapshot.FoldsFiles claims it is open, so no rebuild runs and jumpPending
// falsely reports "(no longer removed)" with the file stuck folded.
func TestZZFFMidBuildOpenSticksFoldedInWorkspace(t *testing.T) {
	l, s, d := hsSurface(t, 20)
	defer l.Close()
	w := l.W

	at, ok := w.CodeRemovedPoint("x := 1")
	if !ok {
		t.Fatalf("premise: no removed row in a/a_test.go")
	}
	d.Click(at, 1)
	d.Type("check removed line")
	d.Key(port.KeyEnter, 0)
	s.frame()
	vs := l.Book.ListBase("")
	if len(vs) != 1 {
		t.Fatalf("premise: expected 1 base comment, got %d", len(vs))
	}

	// Keep gen/g.go open in a file tab so showing Generated needs no async disk read
	// (otherwise an async read landing later masks the bug with a second full build).
	openedGen := false
	w.openThen(s.h, "gen/g.go", func(_ port.Host, tab *tab, err error) {
		if err != nil {
			t.Fatal(err)
		}
		w.show(tab)
		openedGen = true
	})
	s.until("gen/g.go tab opened", func() bool { return openedGen })
	w.setFocus(s.h, paneRight)
	s.frame()

	// Fold a/a_test.go (so cv.foldFiles is non-nil: {"a/a_test.go": true}).
	ffFold(t, w, s, "a/a_test.go", true)

	// Start a multi-frame whole build (showing Generated section with 20 items).
	// Step until Code + Tests (including folded a/a_test.go) have been built,
	// while Generated is still being built.
	savedStep := codeStep
	codeStep = 256
	defer func() { codeStep = savedStep }()

	w.Run(s.h, CmdShowGenerated)
	if !w.codeBuilding() {
		t.Fatal("premise: expected multi-frame build after CmdShowGenerated")
	}
	reached := false
	for range 200 {
		s.frame()
		if !w.codeBuilding() {
			t.Fatal("premise: build finished before reaching a/a_test.go mid-build")
		}
		if done, total, ok := w.ReviewProgress(); ok && total > 0 && done == total {
			reached = true
			break
		}
	}
	if !reached {
		t.Fatal("premise: build never progressed past all files")
	}

	// Mid-build, user clicks the base comment in the tray to jump to a/a_test.go.
	w.jumpToComment(s.h, vs[0].ID)

	// Finish building.
	codeStep = savedStep
	s.until("build settled", func() bool { return !w.codeBuilding() })
	s.frame()

	if w.fileFoldedNow("a/a_test.go") {
		t.Fatal("a/a_test.go is still in foldFiles after jumpToComment")
	}
	if len(ffItemsOf(w, "a/a_test.go")) == 0 {
		t.Fatalf("a/a_test.go stayed stuck folded after mid-build jumpToComment (msg=%q)", w.Message())
	}
	if _, ok := w.ReviewComposite().BaseHome(vs[0].Path, vs[0].Start); !ok {
		t.Fatalf("base comment has no BaseHome after mid-build jumpToComment (msg=%q)", w.Message())
	}
}

// BIG (hidden section + folded file in agent walk): when a file in Tests is
// folded and Tests is subsequently hidden, landPlace calls openFileOf(c) BEFORE
// checking whether c is hidden. Under a multi-frame build, openFileOf deletes
// the file from cv.foldFiles, triggers a whole build, and returns false — so
// landPlace returns true and agentStep falsely claims to have landed on the
// hidden stop (and silently unfolds the hidden file).
func TestZZFFAgentWalkHiddenFoldedFileFalselyLands(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{
		"a/a.go":      "package a\n\nfunc A() int {\n\treturn 1\n}\n",
		"a/a_test.go": "package a\n\nfunc TestA() int {\n\treturn 1\n}\n",
		"gen/g.go":    "// Code generated by gen. DO NOT EDIT.\n\npackage gen\n\n" + fcFuncs("G", 10, 1),
	}); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a/a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
	})
	w := l.W
	s := newSurface(t, w)
	ctl := NewControl(w, wire.NewHub(nil))
	s.settle()

	fcWrite(t, root, "a/a.go", "package a\n\nfunc A() int {\n\treturn 2\n}\n")
	fcWrite(t, root, "a/a_test.go", "package a\n\nfunc TestA() int {\n\treturn 2\n}\n")
	fcWrite(t, root, "gen/g.go", "// Code generated by gen. DO NOT EDIT.\n\npackage gen\n\n"+fcFuncs("G", 10, 2))
	w.Run(s.h, CmdReviewPane)
	w.Run(s.h, CmdReviewReload)
	s.until("loaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.order != nil && len(ffItemsOf(w, "a/a_test.go")) >= 1
	})
	w.setFocus(s.h, paneRight)
	s.frame()

	// Set an agent order: stop 1 in a/a_test.go, stop 2 in a/a.go.
	title, parts, ps := wire.ParseOrder("# Walk\na/a_test.go:4\na/a.go:4\n")
	if len(ps) > 0 {
		t.Fatalf("parse: %v", ps)
	}
	for i := range parts {
		parts[i].Stop.Path = filepath.Join(root, parts[i].Stop.Path)
	}
	done := make(chan error, 1)
	go func() {
		_, err := ctl.Show(t.Context(), wire.ShowRequest{Kind: wire.ShowReviewOrder, Title: title, Tour: parts})
		done <- err
	}()
	s.until("order set", func() bool {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return true
		default:
			return false
		}
	})
	s.frame()

	// Fold a/a_test.go, then hide Tests section.
	ffFold(t, w, s, "a/a_test.go", true)
	w.Run(s.h, CmdHideTests)
	s.until("tests hidden", func() bool { return !w.codeBuilding() && w.rv.code.hide == w.rv.hide })
	s.frame()

	// With a small codeStep so a whole build does not complete in 1 slice:
	savedStep := codeStep
	codeStep = 16
	defer func() { codeStep = savedStep }()

	w.Run(s.h, CmdCallNext)
	msg := w.Message()
	// Stop 1 (a/a_test.go) is in a hidden section: agentStep must skip it and land on stop 2 (a/a.go),
	// NOT falsely claim to have landed on stop 1 ("1/2 a/a_test.go:4") and unfold it!
	if strings.Contains(msg, "a_test.go") {
		t.Fatalf("agentStep falsely landed on hidden folded stop in Tests: msg=%q, fileFoldedNow=%v", msg, w.fileFoldedNow("a/a_test.go"))
	}
	if !w.fileFoldedNow("a/a_test.go") {
		t.Fatalf("agentStep silently cleared fold on hidden file a/a_test.go (msg=%q)", msg)
	}
}

// SMALL (call-order skip counts): when the caret is inside item #2 of a
// multi-item file and the user folds the file (CmdFoldFile), cv.lastFold holds
// item #2. Pressing CmdCallNext calls headWithCaret() -> snap.ItemOf(hd), which
// returns the run's FIRST item (item #1) instead of cv.lastFold. If a hidden
// section item lies between item #1 and item #2 in call order, callStep jumps
// backwards to item #2 and falsely reports "1 hidden item skipped".
func TestZZFFCallOrderFromFoldedHeadWrongStartAndSkipCount(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	// Call order puts a/a.go's Helper (called by Caller in a/a.go, and by TestMid in a_test.go)
	// or we inspect co.seq and pick the exact ordering with a hidden test item between two items of a/a.go.
	if _, err := NewScratchWorkspace(root, map[string]string{
		"a/a.go":      "package a\n\nfunc First() int {\n\treturn 1\n}\n\nfunc Second() int {\n\treturn 2\n}\n",
		"a/a_test.go": "package a\n\nfunc TestBetween() int {\n\treturn First()\n}\n",
		"b/b.go":      "package b\n\nfunc Last() int {\n\treturn 3\n}\n",
	}); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a/a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
	})
	w := l.W
	s := newSurface(t, w)
	s.settle()

	// Modify First, Second, TestBetween, and Last; Second calls TestBetween? No, TestBetween calls First,
	// and Second is independent (sorted by file/name). Wait: let's construct a clean call chain:
	// First() <- Mid() (in a_test.go? No, package a can't call _test.go, so put a_test.go's item between
	// two items of a/a.go by making a/a.go's Second() have an item in a_test.go between them, OR check co.seq).
	// Even simpler: First() and Second() in a/a.go (one run!), b/b.go's Last(), and a_test.go's TestBetween().
	// Wait: in callOrder, callers come before callees or callees before callers; let's check order directly!
	fcWrite(t, root, "a/a.go", "package a\n\nfunc First() int {\n\treturn 11\n}\n\nfunc Second() int {\n\treturn 22\n}\n")
	fcWrite(t, root, "a/a_test.go", "package a\n\nfunc TestBetween() int {\n\treturn First() + 1\n}\n")
	fcWrite(t, root, "b/b.go", "package b\n\nfunc Last() int {\n\treturn 33\n}\n")
	w.Run(s.h, CmdReviewPane)
	w.Run(s.h, CmdReviewReload)
	s.until("loaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.order != nil && len(ffItemsOf(w, "a/a.go")) == 2
	})
	w.setFocus(s.h, paneRight)
	s.frame()

	// Verify a/a.go is one run of 2 items (First, Second) and check call order.
	co := w.rv.order
	var firstIt, secondIt *reviewdoc.Item
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "a/a.go" {
			if strings.Contains(strings.Join(it.Decls, ","), "First") {
				firstIt = it
			}
			if strings.Contains(strings.Join(it.Decls, ","), "Second") {
				secondIt = it
			}
		}
	}
	if firstIt == nil || secondIt == nil {
		t.Fatal("premise: missing First/Second items")
	}
	// Put caret in the LATER item of a/a.go in call order!
	iFirst, iSecond := co.at[firstIt.Content], co.at[secondIt.Content]
	later, needle := secondIt, "return 22"
	if iFirst > iSecond {
		later, needle = firstIt, "return 11"
	}
	s.until("a/a.go live", func() bool { return w.CodeGoTo(s.h, needle) == nil })
	s.frame()
	if cur := w.caretItem(); cur == nil || cur.Content != later.Content {
		t.Fatalf("premise: caret not in later item (%v)", cur)
	}

	// Hide Tests (so TestBetween is hidden between First and Second if it falls between, or check order).
	w.Run(s.h, CmdHideTests)
	s.until("tests hidden", func() bool { return !w.codeBuilding() && w.rv.code.hide == w.rv.hide })
	s.frame()
	// Re-focus the later item after hideSection rebuilt.
	s.until("a/a.go live after hide", func() bool { return w.CodeGoTo(s.h, needle) == nil })
	s.frame()

	// Fold a/a.go while caret is in the later item (cv.lastFold = later.Content).
	w.Run(s.h, CmdFoldFile)
	s.frame()
	if !w.fileFoldedNow("a/a.go") {
		t.Fatal("premise: a/a.go not folded")
	}
	laterIdx := co.at[later.Content]

	// Press CmdCallNext: we were at laterIdx, so the next call-order stop MUST be > laterIdx
	// (or "No more items in call order"), NEVER jumping back to <= laterIdx!
	w.Run(s.h, CmdCallNext)
	s.until("built", func() bool { return !w.codeBuilding() })
	s.frame()

	msg := w.Message()
	wantAt := fmt.Sprintf("call order %d/%d", laterIdx+1, len(co.seq))
	if strings.HasPrefix(msg, wantAt) {
		t.Fatalf("CmdCallNext from folded head jumped back onto the same item %d/%d instead of advancing past it (msg=%q, co.seq len=%d)", laterIdx+1, len(co.seq), msg, len(co.seq))
	}
	// Also verify it did not jump backwards to an earlier index than laterIdx.
	if w.rv.callAt != "" {
		if gotIdx, ok := co.atKey[w.rv.callAt]; ok && gotIdx <= laterIdx {
			t.Fatalf("CmdCallNext from folded head (was at %d) moved backwards/stayed at %d (msg=%q)", laterIdx, gotIdx, msg)
		}
	}
	_ = reviewcomp.ActFoldFile
}
