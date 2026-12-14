package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func TestZZDsd2DriftedItemsDedup(t *testing.T) {
	// One Go function with two separated hunks -> 1 item with 2 live excerpts.
	bigBody := func(v1, v2 string) string {
		var b strings.Builder
		b.WriteString("package a\n\nfunc Big(x int) int {\n")
		b.WriteString("\tif x == 1 {\n\t\treturn " + v1 + "\n\t}\n")
		for i := range 25 {
			fmt.Fprintf(&b, "\tx += %d\n", i)
		}
		b.WriteString("\tif x == 2 {\n\t\treturn " + v2 + "\n\t}\n")
		b.WriteString("\treturn x\n}\n")
		return b.String()
	}

	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{
		"open.txt": "open\n",
		"a/a.go":   bigBody("10", "20"),
		"gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n\nfunc g1() int {\n\treturn 1\n}\n",
	}); err != nil {
		t.Fatal(err)
	}
	fcWrite(t, root, "a/a.go", bigBody("11", "21"))
	fcWrite(t, root, "gen/g.go", hstGen+"func g0() int {\n\treturn 2\n}\n\nfunc g1() int {\n\treturn 2\n}\n")

	l, err := OpenLoop(LoopOptions{
		Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "a/a.go",
		Font: testFont(), ManualAgent: true, Strict: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	w := l.W
	s := newSurface(t, w)
	s.until("loaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["a/a.go"] != nil
	})
	hstPress(t, w, s, false) // tick Generated

	a := hstItems(w, "a/a.go")
	if len(a) != 1 || len(a[0].Excerpts) < 2 {
		t.Fatalf("premise: expected 1 item with >=2 excerpts in a/a.go, got %d items (excerpts=%d)", len(a), len(a[0].Excerpts))
	}

	// Fold and reopen a/a.go so a[0] is also in foldedUnseen (changedFoldedList will include it too!).
	ffFold(t, w, s, "a/a.go", true)
	ffFold(t, w, s, "a/a.go", false)

	// Start a sliced show build of Generated, toggle back so patch refuses, then tick a[0] mid-build.
	prev := codeStep
	codeStep = 40
	defer func() { codeStep = prev }()
	w.hideSection(reviewdoc.SectionGenerated, false)
	if !w.codeBuilding() {
		t.Fatal("premise: show build finished in one slice")
	}
	w.hideSection(reviewdoc.SectionGenerated, true)
	w.markItem(a[0])
	dsd1MidBuild(t, w)

	// Edit BOTH excerpts of a[0] so DriftedItems() repeats a[0].Content AND changedFoldedList() also includes it.
	dsd1EditTab(t, w, "a/a.go", "return 11", "return 111")
	dsd1EditTab(t, w, "a/a.go", "return 21", "return 222")
	dsd1MidBuild(t, w)

	di := w.ReviewComposite().DriftedItems()
	countInDI := 0
	for _, c := range di {
		if c == a[0].Content {
			countInDI++
		}
	}
	if countInDI < 2 {
		t.Fatalf("premise: expected DriftedItems() to repeat a[0] >=2 times, got %d (di=%d)", countInDI, len(di))
	}
	if !w.changedFolded()[a[0].Content] {
		t.Fatalf("premise: expected changedFolded() to also include opened-from-fold a[0]")
	}

	p := w.progressNow()
	shown := w.rv.shown.Progress()
	if p.LapsedItems != 1 || p.Lapsed != 1 || p.Reviewed != shown.Reviewed-1 {
		t.Errorf("double/triple count on repeated DriftedItems + changedFoldedList: progressNow=%+v shown=%+v", p, shown)
	}
}

func TestZZDsd2DriftedExcerptNotInShownOrNilStateOf(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	if err := w.Open(s.h, "a/a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("a/a.go open", func() bool { return w.tabs["a/a.go"] != nil })
	hstTickA(w, s)

	// Drift a/a.go in the painted snapshot.
	dsd1EditTab(t, w, "a/a.go", "return 2", "return 999")
	a := hstItems(w, "a/a.go")
	if !w.ReviewComposite().Drifted(a[0].Content) {
		t.Fatal("premise: a0 did not drift")
	}

	origShown := w.rv.shown
	t.Run("not_in_shown", func(t *testing.T) {
		trimmed, err := reviewdoc.Build(origShown.Ledger, origShown.Marks, reviewdoc.Options{
			Lens: func(items []*reviewdoc.Item) []*reviewdoc.Item {
				var out []*reviewdoc.Item
				for _, it := range items {
					if it.Content != a[0].Content {
						out = append(out, it)
					}
				}
				return out
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		w.rv.shown = trimmed
		defer func() { w.rv.shown = origShown }()

		p := w.progressNow()
		if p.LapsedItems != 0 || p.Reviewed != trimmed.Progress().Reviewed {
			t.Errorf("removed item still counted lapsed: progressNow=%+v trimmed=%+v", p, trimmed.Progress())
		}
	})

	// Also verify stateOf == nil path in DriftedItems when a folded file removes its live item.
	cur := w.ReviewComposite()
	if len(cur.DriftedItems()) == 0 {
		t.Fatal("premise: DriftedItems empty")
	}
	ffFold(t, w, s, "a/a.go", true)
	// After folding a/a.go, DriftedItems must not contain a[0].
	for _, c := range w.ReviewComposite().DriftedItems() {
		if c == a[0].Content {
			t.Errorf("folded a[0] still returned by DriftedItems")
		}
	}
}

func TestZZDsd2ShownItemMoveLinesAndRevert(t *testing.T) {
	filler := func(tag string) string {
		var b strings.Builder
		for i := range 40 {
			fmt.Fprintf(&b, "// %s filler %d\n", tag, i)
		}
		return b.String()
	}
	body := func(v string) string {
		return "package a\n\nfunc a0() int {\n\treturn " + v + "\n}\n\n" + filler("p") +
			"\nfunc a1() int {\n\treturn " + v + "\n}\n\n" + filler("q") +
			"\nfunc a2() int {\n\treturn " + v + "\n}\n"
	}

	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{
		"open.txt": "open\n",
		"a/a.go":   body("1"),
		"gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n",
	}); err != nil {
		t.Fatal(err)
	}
	fcWrite(t, root, "a/a.go", body("2"))
	fcWrite(t, root, "gen/g.go", hstGen+"func g0() int {\n\treturn 2\n}\n")

	l, err := OpenLoop(LoopOptions{
		Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "a/a.go",
		Font: testFont(), ManualAgent: true, Strict: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	w := l.W
	s := newSurface(t, w)
	s.until("loaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["a/a.go"] != nil
	})
	hstPress(t, w, s, false) // tick Generated
	a := hstItems(w, "a/a.go")
	w.markItem(a[0])
	w.markItem(a[1])
	hstSettle(w, s)

	prev := codeStep
	codeStep = 50
	defer func() { codeStep = prev }()
	w.hideSection(reviewdoc.SectionGenerated, false)
	if !w.codeBuilding() {
		t.Fatal("premise: show build finished in one slice")
	}
	w.hideSection(reviewdoc.SectionGenerated, true)
	w.markItem(a[2]) // ticked mid-build (patch refused)
	dsd1MidBuild(t, w)

	// 1. Insert lines above a2 without changing a2's own lines/context -> moves a2's lines, must NOT lapse.
	dsd1EditTab(t, w, "a/a.go", "// q filler 10\n", "// q filler 10\n// moved line 1\n// moved line 2\n// moved line 3\n")
	dsd1MidBuild(t, w)
	if p := w.progressNow(); !p.Done() || p.LapsedItems != 0 {
		t.Errorf("moving lines above shown item a2 falsely lapsed it: %+v", p)
	}

	// 2. Edit a2's own lines -> must lapse.
	dsd1EditTab(t, w, "a/a.go", "func a2() int {\n\treturn 2", "func a2() int {\n\treturn 777")
	dsd1MidBuild(t, w)
	if p := w.progressNow(); p.Done() || p.LapsedItems != 1 {
		t.Errorf("editing a2's own lines mid-build did not lapse it: %+v", p)
	}

	// 3. Revert a2's edit back -> must un-lapse back to Done.
	dsd1EditTab(t, w, "a/a.go", "func a2() int {\n\treturn 777", "func a2() int {\n\treturn 2")
	dsd1MidBuild(t, w)
	if p := w.progressNow(); !p.Done() || p.LapsedItems != 0 {
		t.Errorf("reverting a2's edit mid-build left it lapsed: %+v", p)
	}
}

func TestZZDsd2StandDownEdges(t *testing.T) {
	t.Run("nil_ledger_one_side_only", func(t *testing.T) {
		l, s := hstRig(t)
		w := l.W
		dsd1OpenG(t, w, s)
		hstTickA(w, s)

		// Tick gen/g.go in shown only (mid-build), then test one-sided nil ledger stand-down.
		dsd1ShowMidBuild(t, w)
		dsd1PressGenerated(t, w, s)
		dsd1EditG(t, w)
		dsd1MidBuild(t, w)

		cur := w.ReviewComposite()
		origCurDoc := cur.Doc
		origShown := w.rv.shown
		defer func() {
			cur.Doc = origCurDoc
			w.rv.shown = origShown
		}()

		// Case A: cur.Doc.Ledger == nil, shown.Ledger != nil -> stands down to cur.ReviewedDrifted().
		dNilCur := *origCurDoc
		dNilCur.Ledger = nil
		cur.Doc = &dNilCur
		w.rv.shown = origShown
		want := cur.ReviewedDrifted()
		if p := w.progressNow(); p.LapsedItems != want || p.Reviewed != origShown.Progress().Reviewed-want {
			t.Errorf("cur.Doc.Ledger==nil: got LapsedItems=%d Reviewed=%d, want %d and %d",
				p.LapsedItems, p.Reviewed, want, origShown.Progress().Reviewed-want)
		}

		// Case B: cur.Doc.Ledger != nil, shown.Ledger == nil -> stands down to cur.ReviewedDrifted().
		cur.Doc = origCurDoc
		dNilShown := *origShown
		dNilShown.Ledger = nil
		w.rv.shown = &dNilShown
		want = cur.ReviewedDrifted()
		if p := w.progressNow(); p.LapsedItems != want || p.Reviewed != dNilShown.Progress().Reviewed-want {
			t.Errorf("shown.Ledger==nil: got LapsedItems=%d Reviewed=%d, want %d and %d",
				p.LapsedItems, p.Reviewed, want, dNilShown.Progress().Reviewed-want)
		}
	})

	t.Run("rv_shown_nil_callers_safe", func(t *testing.T) {
		l, _ := hstRig(t)
		w := l.W
		origShown := w.rv.shown
		w.rv.shown = nil
		defer func() { w.rv.shown = origShown }()

		_, _ = w.Coverage()
		_, _ = w.coverage()
		_, _ = w.coverageCounts()
		_ = w.Summary()
	})

	t.Run("frame_reload_lands_patch_and_slice", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
			"a/a.go":   "package a\n\nfunc a0() int {\n\treturn 1\n}\n",
			"gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n",
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 2\n}\n")
		fcWrite(t, root, "gen/g.go", hstGen+"func g0() int {\n\treturn 2\n}\n")

		l, err := OpenLoop(LoopOptions{
			Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "a/a.go",
			Font: testFont(), ManualAgent: true, Strict: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		w := l.W
		s := newSurface(t, w)
		s.until("loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["a/a.go"] != nil
		})
		hstPress(t, w, s, false)
		hstTickA(w, s)

		// Reload that lands via PatchReload.
		oldDoc := w.rv.shown
		fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 3\n}\n")
		w.CheckDisk("a/a.go")
		loads := w.ReviewLoads()
		s.until("reload landed", func() bool {
			s.frame()
			return w.ReviewLoads() > loads && !w.rv.loading && !w.codeBuilding() && w.rv.shown != oldDoc
		})
		p := w.progressNow()
		// a0 lapsed in new load (return 3 != return 2), g0 still reviewed (tab not open).
		if p.Reviewed < 0 || p.Reviewed+p.Unreviewed+p.LapsedItems != p.Total {
			t.Errorf("after reload landed: invalid progressNow %+v", p)
		}
	})

	t.Run("remote_workspace_midbuild", func(t *testing.T) {
		virtualRoot := "/remote/dsd2-test"
		m := newMemStore(map[string]string{
			filepath.Join(virtualRoot, "main.go"): "package main\n\nfunc Main() {\n\tprintln(\"new\")\n}\n",
			filepath.Join(virtualRoot, "gen.go"):  hstGen + "func G0() int {\n\treturn 2\n}\n",
		})
		book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer book.Close()

		cfg := Config{
			Root:   virtualRoot,
			Remote: true,
			Store:  m,
			Font:   testFont(),
			Book:   book,
			Marks:  reviewdoc.NewMemStore(),
			Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
			Strict: true,
			ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
				oldMain := []byte("package main\n\nfunc Main() {\n\tprintln(\"old\")\n}\n")
				newMain := []byte("package main\n\nfunc Main() {\n\tprintln(\"new\")\n}\n")
				oldGen := []byte(hstGen + "func G0() int {\n\treturn 1\n}\n")
				newGen := []byte(hstGen + "func G0() int {\n\treturn 2\n}\n")
				fcOf := func(path string, oldB, newB []byte) *changeset.FileChange {
					res, _ := diffcore.Diff(context.Background(), bytetext.New(oldB), bytetext.New(newB), diffcore.Options{})
					var chs []changeset.Change
					for _, h := range res.Hunks {
						chs = append(chs, changeset.Change{Kind: changeset.KindHunk, Path: path, Hunks: []diffcore.Hunk{h}})
					}
					return &changeset.FileChange{
						Status:  changeset.Modified,
						OldPath: path,
						NewPath: path,
						Old:     changeset.Entry{Mode: changeset.ModeFile, Data: oldB, Size: int64(len(oldB)), Sum: changeset.SumOf(oldB)},
						New:     changeset.Entry{Mode: changeset.ModeFile, Data: newB, Size: int64(len(newB)), Sum: changeset.SumOf(newB)},
						Content: changeset.Text,
						Changes: chs,
					}
				}
				cs := &changeset.ChangeSet{
					Dir: virtualRoot,
					Base: changeset.Rev{
						Spec: "HEAD", ID: strings.Repeat("a", 40), Tree: strings.Repeat("b", 40),
						ByName: true, Source: changeset.SourceRepository, Manifest: strings.Repeat("c", 64), ReadByHost: true,
					},
					Files: []*changeset.FileChange{
						fcOf("main.go", oldMain, newMain),
						fcOf("gen.go", oldGen, newGen),
					},
				}
				facts := &wsfacts.Facts{
					Branch: "main", Head: strings.Repeat("a", 40),
					UncommittedKnown: true, Uncommitted: []string{"main.go", "gen.go"},
				}
				facts.SetTracked("main.go")
				facts.SetTracked("gen.go")
				return cs, facts, nil
			},
			ReviewMoved: func(context.Context, *changeset.ChangeSet) (string, error) { return "", nil },
		}

		w, err := New(cfg, "main.go")
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		s := newSurface(t, w)
		s.until("remote loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["main.go"] != nil
		})
		if err := w.Open(s.h, "gen.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("gen.go open", func() bool { return w.tabs["gen.go"] != nil })

		// Tick main.go, then start sliced build and tick gen.go mid-build, then edit gen.go.
		var c tickCount
		if err := w.tickSome(hstItems(w, "main.go"), true, &c); err != nil {
			t.Fatal(err)
		}
		hstSettle(w, s)

		prev := codeStep
		codeStep = 20
		defer func() { codeStep = prev }()
		w.hideSection(reviewdoc.SectionGenerated, false)
		if !w.codeBuilding() {
			t.Fatal("premise: remote show build finished in one slice")
		}
		w.hideSection(reviewdoc.SectionGenerated, true)
		w.markItem(hstItems(w, "gen.go")[0])
		dsd1MidBuild(t, w)

		tb := w.tabs["gen.go"]
		bs := tb.doc.Buf.Snapshot()
		cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// unsaved\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}

		p := w.progressNow()
		if p.Done() || p.LapsedItems != 1 || p.Reviewed != 1 {
			t.Errorf("remote workspace mid-build: got %+v, want Reviewed=1 LapsedItems=1 Done=false", p)
		}
	})
}
