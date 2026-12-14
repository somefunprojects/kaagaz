package ui

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// Attack 1: marks restored from marks.json at load over a default-hidden
// Generated file whose open tab differs from what the load read must show
// lapsed, box open, and Done false once the snapshot is painted.
func TestZZHtnh1MarksRestoredOverHiddenChangedTab(t *testing.T) {
	setupWithMarks := func(t *testing.T) (root, stateDir string) {
		t.Helper()
		dir := t.TempDir()
		root = filepath.Join(dir, "ws")
		stateDir = filepath.Join(dir, "state")
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
			"gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n\nfunc g1() int {\n\treturn 1\n}\n",
			"gen/h.go": hstGen + "func h0() int {\n\treturn 1\n}\n",
			"a/a.go":   "package a\n\nfunc a0() int {\n\treturn 1\n}\n",
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "gen/g.go", hstGen+"func g0() int {\n\treturn 2\n}\n\nfunc g1() int {\n\treturn 2\n}\n")
		fcWrite(t, root, "gen/h.go", hstGen+"func h0() int {\n\treturn 2\n}\n")
		fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 2\n}\n")

		// Session 1: tick everything so marks.json records ticks for a/a.go, gen/g.go, gen/h.go.
		l1, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: stateDir, Open: "open.txt",
			Font: testFont(), ManualAgent: true, Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		w1 := l1.W
		s1 := newSurface(t, w1)
		s1.until("session 1 loaded", func() bool {
			return !w1.Busy() && !w1.rv.loading && !w1.codeBuilding() && w1.rv.shown != nil && len(w1.rv.shown.Items) >= 4 &&
				w1.rv.code.doc == w1.rv.shown
		})
		hstTickA(w1, s1)
		hstPress(t, w1, s1, false)
		if !w1.progressNow().Done() {
			l1.Close()
			t.Fatalf("premise: session 1 not Done (open=%v)", hstOpen(w1))
		}
		l1.Close()
		return root, stateDir
	}

	t.Run("clean_tab_differs_when_first_snapshot_paints", func(t *testing.T) {
		root, stateDir := setupWithMarks(t)

		// Hold the first load right after changeset.Load read gen/g.go (return 2)
		// and before reviewdoc.Open finishes, so we can update gen/g.go on disk
		// and merge it into the open clean tab before the first snapshot paints.
		entered, release := p10finHoldReloads(t)

		l2, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: stateDir, Open: "gen/g.go",
			Font: testFont(), ManualAgent: true, Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l2.Close() })
		w2 := l2.W
		s2 := newSurface(t, w2)
		s2.until("gen/g.go tab open", func() bool { return w2.tabs["gen/g.go"] != nil })

		// Kick frames until the initial review load hits testHookTreeRead.
		loadHit := false
		for end := time.Now().Add(15 * time.Second); !loadHit; {
			select {
			case <-entered:
				loadHit = true
			default:
				if time.Now().After(end) {
					t.Fatal("premise: initial load never hit testHookTreeRead")
				}
				s2.frame()
				time.Sleep(5 * time.Millisecond)
			}
		}

		// Merge a disk write into clean gen/g.go while the first load is paused after reading return 2.
		// Also hold any subsequent reload triggered by the merge.
		nhMergeWrite(t, w2, hstGen+"func g0() int {\n\treturn 44\n}\n\nfunc g1() int {\n\treturn 44\n}\n")

		// Hold the second reload (triggered by the merge) while releasing the first load.
		hold2 := make(chan struct{})
		defer close(hold2)
		prevHook := testHookTreeRead
		testHookTreeRead = func() { <-hold2 }
		defer func() { testHookTreeRead = prevHook }()

		release()

		s2.until("first snapshot painted with restored marks", func() bool {
			return w2.rv.shown != nil && !w2.codeBuilding() && w2.ReviewComposite().Doc == w2.rv.shown
		})
		for range 2 {
			s2.frame()
		}

		if !w2.rv.hide.Has(reviewdoc.SectionGenerated) {
			t.Fatal("premise: Generated is not default-hidden")
		}
		for _, it := range hstItems(w2, "gen/g.go") {
			if it.State != reviewdoc.Reviewed {
				t.Fatalf("premise: gen/g.go item not restored as Reviewed from marks.json (state=%v)", it.State)
			}
			if _, shown := w2.ReviewComposite().Head(it.Content); shown {
				t.Fatal("premise: gen/g.go has a Head; expected hidden")
			}
		}

		if n := w2.ReviewComposite().ReviewedDrifted(); n != 2 {
			t.Errorf("ReviewedDrifted = %d, want 2 over restored marks on changed hidden gen/g.go", n)
		}
		if p := w2.progressNow(); p.Done() || p.Lapsed != 2 {
			t.Errorf("progressNow: Done=%v Lapsed=%d, want Done=false Lapsed=2", p.Done(), p.Lapsed)
		}
		if box := sectionBoxOf(t, w2, reviewdoc.SectionGenerated); box == view.MarkDone {
			t.Errorf("FALSE MarkDone: Generated box stayed MarkDone over restored marks on changed hidden gen/g.go")
		}
	})

	t.Run("unsaved_edit_over_restored_hidden_marks_mid_build", func(t *testing.T) {
		root, stateDir := setupWithMarks(t)

		l2, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: stateDir, Open: "gen/g.go",
			Font: testFont(), ManualAgent: true, Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l2.Close() })
		w2 := l2.W
		s2 := newSurface(t, w2)
		s2.until("session 2 painted", func() bool {
			return !w2.Busy() && !w2.rv.loading && !w2.codeBuilding() && w2.rv.shown != nil && w2.ReviewComposite().Doc == w2.rv.shown
		})
		if !w2.progressNow().Done() {
			t.Fatalf("premise: restored marks not Done")
		}

		prevStep := codeStep
		codeStep = 1
		defer func() { codeStep = prevStep }()

		tb := w2.tabs["gen/g.go"]
		bs := tb.doc.Buf.Snapshot()
		cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// unsaved\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		s2.frame()
		if !w2.codeBuilding() {
			t.Fatal("premise: unsavedHidden build finished in one slice")
		}
		if _, shown := w2.ReviewComposite().Head(hstItems(w2, "gen/g.go")[0].Content); shown {
			t.Fatal("premise: gen/g.go already painted with a Head")
		}

		if n := w2.ReviewComposite().ReviewedDrifted(); n != 2 {
			t.Errorf("ReviewedDrifted = %d, want 2 over unsaved edit in restored hidden gen/g.go", n)
		}
		if p := w2.progressNow(); p.Done() || p.Lapsed != 2 {
			t.Errorf("progressNow: Done=%v Lapsed=%d, want Done=false Lapsed=2", p.Done(), p.Lapsed)
		}
		if box := sectionBoxOf(t, w2, reviewdoc.SectionGenerated); box == view.MarkDone {
			t.Errorf("FALSE MarkDone: Generated box stayed MarkDone over unsaved edit in restored hidden gen/g.go")
		}
	})
}

// Attack 2: a hidden item entering or leaving Unsaved between slices of a
// bulk tick job (tickJob/stepTicks).
func TestZZHtnh1BulkTickSlicesHiddenUnsavedTransitions(t *testing.T) {
	makeBigGenRig := func(t *testing.T) (*Loop, *surface, string) {
		t.Helper()
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		// Build > tickSlice (512) items in Generated so tickSection runs in slices.
		var baseGen, modGen strings.Builder
		baseGen.WriteString(hstGen)
		modGen.WriteString(hstGen)
		for i := range 520 {
			fmt.Fprintf(&baseGen, "func f%03d() int {\n\treturn 1\n}\n\n", i)
			fmt.Fprintf(&modGen, "func f%03d() int {\n\treturn 2\n}\n\n", i)
		}
		tailBase := hstGen + "func z0() int {\n\treturn 1\n}\n\nfunc z1() int {\n\treturn 1\n}\n"
		tailMod := hstGen + "func z0() int {\n\treturn 2\n}\n\nfunc z1() int {\n\treturn 2\n}\n"
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt":      "open\n",
			"a/a.go":        "package a\n\nfunc a0() int {\n\treturn 1\n}\n",
			"gen/a_many.go": baseGen.String(),
			"gen/z_tail.go": tailBase,
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 2\n}\n")
		fcWrite(t, root, "gen/a_many.go", modGen.String())
		fcWrite(t, root, "gen/z_tail.go", tailMod)

		l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "open.txt",
			Font: testFont(), ManualAgent: true, Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		w := l.W
		s := newSurface(t, w)
		s.until("big gen review loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && len(w.rv.shown.Items) > tickSlice &&
				w.rv.code.doc == w.rv.shown
		})
		if !w.rv.hide.Has(reviewdoc.SectionGenerated) {
			t.Fatal("premise: Generated not hidden")
		}
		if err := w.Open(s.h, "gen/z_tail.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("z_tail open", func() bool { return w.tabs["gen/z_tail.go"] != nil })
		hstTickA(w, s)
		return l, s, tailMod
	}

	t.Run("enters_unsaved_between_slices", func(t *testing.T) {
		l, s, _ := makeBigGenRig(t)
		w := l.W

		secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
		if len(w.rv.code.ticks) == 0 {
			t.Fatal("premise: tickJob finished in one slice")
		}
		for _, it := range hstItems(w, "gen/z_tail.go") {
			if it.State == reviewdoc.Reviewed {
				t.Fatal("premise: z_tail was already ticked in slice 1")
			}
		}

		// Edit gen/z_tail.go between slice 1 and slice 2, keeping unsavedHidden rebuild mid-build.
		prevStep := codeStep
		codeStep = 1
		defer func() { codeStep = prevStep }()

		tb := w.tabs["gen/z_tail.go"]
		bs := tb.doc.Buf.Snapshot()
		cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// unsaved between slices\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		if !tb.doc.Modified() {
			t.Fatal("premise: z_tail not modified")
		}

		// Step frames until the tickJob finishes while the unsaved build is still in flight.
		s.until("tickJob done", func() bool { return len(w.rv.code.ticks) == 0 })

		for _, it := range hstItems(w, "gen/z_tail.go") {
			if it.State == reviewdoc.Reviewed {
				t.Errorf("FALSE TICK: slice 2 ticked hidden z_tail item over unsaved edit (msg=%q)", w.Message())
			}
		}
		if w.progressNow().Done() {
			t.Errorf("FALSE DONE: progressNow().Done() over unsaved z_tail")
		}
		if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box == view.MarkDone {
			t.Errorf("FALSE MarkDone: Generated box MarkDone over unsaved z_tail")
		}
	})

	t.Run("leaves_unsaved_via_save_between_slices_reload_held", func(t *testing.T) {
		l, s, tailMod := makeBigGenRig(t)
		w := l.W

		// Start with z_tail unsaved so it is shown via Unsaved (Head == true).
		tb := w.tabs["gen/z_tail.go"]
		bs := tb.doc.Buf.Snapshot()
		edited := strings.Replace(tailMod, "return 2", "return 99", 1) // edits z0; z1 untouched
		cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: bs.Text().Len(), Text: edited})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		s.until("z_tail shown via Unsaved", func() bool {
			if w.codeBuilding() {
				return false
			}
			_, ok := w.ReviewComposite().Head(hstItems(w, "gen/z_tail.go")[0].Content)
			return ok
		})

		_, release := p10finHoldReloads(t)
		defer release()

		// Start sliced tickJob on Generated.
		secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
		if len(w.rv.code.ticks) == 0 {
			t.Fatal("premise: tickJob finished in one slice")
		}

		// Save z_tail between slices: Modified becomes false, so z_tail leaves Unsaved
		// and its clean tab holds the saved bytes (differing from the load) while reload is held.
		tb.doc.Save(false)
		want := sha256.Sum256([]byte(edited))
		s.until("z_tail save finished", func() bool {
			h, _, ok := tb.doc.SeenAs()
			_, _, mod, _, sure := tb.doc.StampSure()
			return ok && h == want && !mod && sure
		})

		// Let the hide build and the rest of tickJob finish.
		hstSettle(w, s)

		// z_tail is hidden again (no Head) and its clean tab differs from the load:
		// neither z0 nor z1 may stand ticked, nor Done, nor MarkDone.
		if _, shown := w.ReviewComposite().Head(hstItems(w, "gen/z_tail.go")[0].Content); shown {
			t.Fatal("premise: z_tail still has Head after leaving Unsaved")
		}
		if w.progressNow().Done() {
			t.Errorf("FALSE DONE: progressNow().Done() after z_tail left Unsaved via save (reload held)")
		}
		if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box == view.MarkDone {
			t.Errorf("FALSE MarkDone: Generated box MarkDone after z_tail left Unsaved via save (reload held)")
		}
		// z0 (whose lines changed) must never have been ticked at all.
		for _, it := range hstItems(w, "gen/z_tail.go") {
			if strings.Contains(it.Head, "z0") && it.State == reviewdoc.Reviewed {
				t.Errorf("FALSE TICK: z0 ticked despite saved edits differing from load")
			}
		}
	})

	t.Run("leaves_unsaved_via_undo_between_slices_no_false_refusal", func(t *testing.T) {
		l, s, tailMod := makeBigGenRig(t)
		w := l.W

		tb := w.tabs["gen/z_tail.go"]
		bs := tb.doc.Buf.Snapshot()
		cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// temp\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		s.until("z_tail shown via Unsaved", func() bool {
			if w.codeBuilding() {
				return false
			}
			_, ok := w.ReviewComposite().Head(hstItems(w, "gen/z_tail.go")[0].Content)
			return ok
		})

		secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
		if len(w.rv.code.ticks) == 0 {
			t.Fatal("premise: tickJob finished in one slice")
		}

		// Revert buffer text back to exact loaded bytes (leaving Unsaved cleanly).
		bs2 := tb.doc.Buf.Snapshot()
		cs2, err := change.New(bs2.Text().Len(), change.Replace{Start: 0, End: bs2.Text().Len(), Text: tailMod})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs2.Rev(), Changes: cs2}); err != nil {
			t.Fatal(err)
		}
		hstSettle(w, s)

		for _, it := range hstItems(w, "gen/z_tail.go") {
			if it.State != reviewdoc.Reviewed {
				t.Errorf("FALSE REFUSAL: clean z_tail equal to load was not ticked after leaving Unsaved (msg=%q)", w.Message())
			}
		}
		if !w.progressNow().Done() {
			t.Errorf("FALSE NOT-DONE: review not Done when clean z_tail matches load")
		}
	})
}
