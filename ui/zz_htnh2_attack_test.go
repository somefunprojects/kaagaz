package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// Attack 4A: mid-build tick refusal during both Show and Hide sliced builds.
// The promise says: mid-build the tick REFUSAL still holds.
//   - Show mid-build (Generated hidden -> shown): gen/g.go still has no Head;
//     both a clean merged write and an unsaved edit must refuse ticking gen/g.go.
//   - Hide mid-build (Generated shown -> hidden): gen/g.go still has Head in
//     the painted snapshot while the hide build is in flight; a clean merged
//     write must refuse ticking gen/g.go (Wait: for a shown live item, Drifted
//     sees line changes, and for a zero-text/copy or folded file changedFolded
//     sees it). Here gen/g.go is edited inside g0's body and g1's body.
func TestZZHtnh2MidBuildTickRefusalShowAndHide(t *testing.T) {
	t.Run("show_midbuild_clean_merged_write_refuses_tick", func(t *testing.T) {
		l, s := hstRig(t)
		w := l.W
		if err := w.Open(s.h, "gen/g.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("gen/g.go open", func() bool { return w.tabs["gen/g.go"] != nil })
		hstTickA(w, s)

		prevStep := codeStep
		codeStep = 50
		defer func() { codeStep = prevStep }()

		w.hideSection(reviewdoc.SectionGenerated, false)
		if !w.codeBuilding() {
			t.Fatal("premise: show build finished in one slice")
		}

		_, release := p10finHoldReloads(t)
		defer release()
		nhMergeWrite(t, w, hstGen+"func g0() int {\n\treturn 77\n}\n\nfunc g1() int {\n\treturn 77\n}\n")

		secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))

		for _, it := range hstItems(w, "gen/g.go") {
			if it.State == reviewdoc.Reviewed {
				t.Errorf("FALSE TICK: show mid-build ticked %s (%v) over clean merged write in gen/g.go (msg=%q)",
					it.Head, it.Content, w.Message())
			}
		}
		if w.rv.shown.Progress().Done() {
			t.Errorf("FALSE DONE: shown Progress().Done() true over changed gen/g.go")
		}
	})

	t.Run("show_midbuild_unsaved_edit_refuses_tick", func(t *testing.T) {
		l, s := hstRig(t)
		w := l.W
		if err := w.Open(s.h, "gen/g.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("gen/g.go open", func() bool { return w.tabs["gen/g.go"] != nil })
		hstTickA(w, s)

		prevStep := codeStep
		codeStep = 50
		defer func() { codeStep = prevStep }()

		w.hideSection(reviewdoc.SectionGenerated, false)
		if !w.codeBuilding() {
			t.Fatal("premise: show build finished in one slice")
		}

		tb := w.tabs["gen/g.go"]
		bs := tb.doc.Buf.Snapshot()
		edited := strings.ReplaceAll(bs.Text().String(), "return 2", "return 999")
		cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: bs.Text().Len(), Text: edited})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}

		secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))

		for _, it := range hstItems(w, "gen/g.go") {
			if it.State == reviewdoc.Reviewed {
				t.Errorf("FALSE TICK: show mid-build ticked %s (%v) over unsaved edit in gen/g.go (msg=%q)",
					it.Head, it.Content, w.Message())
			}
		}
		if w.rv.shown.Progress().Done() {
			t.Errorf("FALSE DONE: shown Progress().Done() true over unsaved edit in gen/g.go")
		}
	})

	t.Run("hide_midbuild_clean_merged_write_refuses_tick", func(t *testing.T) {
		l, s := hstRig(t)
		w := l.W
		hstShow(t, w, s, true)
		if err := w.Open(s.h, "gen/g.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("gen/g.go open", func() bool { return w.tabs["gen/g.go"] != nil })
		hstTickA(w, s)

		prevStep := codeStep
		codeStep = 50
		defer func() { codeStep = prevStep }()

		w.hideSection(reviewdoc.SectionGenerated, true)
		if !w.codeBuilding() {
			t.Fatal("premise: hide build finished in one slice")
		}

		_, release := p10finHoldReloads(t)
		defer release()
		nhMergeWrite(t, w, hstGen+"func g0() int {\n\treturn 77\n}\n\nfunc g1() int {\n\treturn 77\n}\n")

		secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))

		for _, it := range hstItems(w, "gen/g.go") {
			if it.State == reviewdoc.Reviewed {
				t.Errorf("FALSE TICK: hide mid-build ticked %s (%v) over clean merged write in gen/g.go (msg=%q)",
					it.Head, it.Content, w.Message())
			}
		}
		if w.rv.shown.Progress().Done() {
			t.Errorf("FALSE DONE: shown Progress().Done() true over changed gen/g.go")
		}
	})
}

// Attack 4B: hidden zero-text and mode-only files in a hidden section.
// Clean open tabs matching the load tick cleanly; a clean merged write (reload
// held) refuses tick when open, and lapses / clears Done / opens section box
// when ticked.
func TestZZHtnh2HiddenZeroTextAndModeOnlyTabs(t *testing.T) {
	setup := func(t *testing.T) (*Loop, *surface, string, string) {
		t.Helper()
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		modeText := hstGen + "func m0() int {\n\treturn 1\n}\n"
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt":    "open\n",
			"a/a.go":      "package a\n\nfunc a0() int {\n\treturn 1\n}\n",
			"gen/mode.go": modeText,
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 2\n}\n")
		if err := os.Chmod(filepath.Join(root, "gen", "mode.go"), 0o755); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "gen/empty.pb.go", "")

		l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "open.txt",
			Font: testFont(), ManualAgent: true, Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		w := l.W
		s := newSurface(t, w)
		s.until("loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown
		})
		if !w.rv.hide.Has(reviewdoc.SectionGenerated) {
			t.Fatal("premise: Generated not hidden")
		}
		for _, p := range []string{"gen/mode.go", "gen/empty.pb.go"} {
			its := hstItems(w, p)
			if len(its) == 0 || its[0].Section() != reviewdoc.SectionGenerated {
				t.Fatalf("premise: %s not in SectionGenerated (items=%d)", p, len(its))
			}
			if err := w.Open(s.h, p, nil); err != nil {
				t.Fatal(err)
			}
		}
		s.until("tabs open", func() bool { return w.tabs["gen/mode.go"] != nil && w.tabs["gen/empty.pb.go"] != nil })
		for range 2 {
			s.frame()
		}
		hstTickA(w, s)
		return l, s, root, modeText
	}

	t.Run("zero_text_clean_merged_write_refuses_tick", func(t *testing.T) {
		l, s, root, _ := setup(t)
		w := l.W

		_, release := p10finHoldReloads(t)
		defer release()
		if err := os.WriteFile(filepath.Join(root, "gen", "empty.pb.go"), []byte("package gen\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		s.until("gen/empty.pb.go merged", func() bool {
			tb := w.tabs["gen/empty.pb.go"]
			_, _, mod, _, sure := tb.doc.StampSure()
			tb.doc.CheckDisk()
			tb.doc.MergeDisk(view.Agent)
			return sure && !mod && tb.doc.Buf.Snapshot().Text().String() == "package gen\n"
		})
		for range 2 {
			s.frame()
		}

		hstPress(t, w, s, false)
		for _, it := range hstItems(w, "gen/empty.pb.go") {
			if it.State == reviewdoc.Reviewed {
				t.Errorf("FALSE TICK: hidden zero-text gen/empty.pb.go ticked over clean merged write (msg=%q)", w.Message())
			}
		}
		for _, it := range hstItems(w, "gen/mode.go") {
			if it.State != reviewdoc.Reviewed {
				t.Errorf("FALSE REFUSAL: clean hidden mode-only gen/mode.go not ticked (msg=%q)", w.Message())
			}
		}
		if w.progressNow().Done() {
			t.Errorf("FALSE DONE over changed gen/empty.pb.go")
		}
	})

	t.Run("mode_only_clean_merged_write_lapses", func(t *testing.T) {
		l, s, root, modeText := setup(t)
		w := l.W

		hstPress(t, w, s, false)
		if !w.progressNow().Done() {
			t.Fatalf("premise: not Done after ticking clean mode-only and zero-text tabs (open=%v)", hstOpen(w))
		}

		_, release := p10finHoldReloads(t)
		defer release()
		newMode := modeText + "// changed\n"
		if err := os.WriteFile(filepath.Join(root, "gen", "mode.go"), []byte(newMode), 0o755); err != nil {
			t.Fatal(err)
		}
		s.until("gen/mode.go merged", func() bool {
			tb := w.tabs["gen/mode.go"]
			_, _, mod, _, sure := tb.doc.StampSure()
			tb.doc.CheckDisk()
			tb.doc.MergeDisk(view.Agent)
			return sure && !mod && tb.doc.Buf.Snapshot().Text().String() == newMode
		})
		for range 2 {
			s.frame()
		}
		if w.progressNow().Done() {
			t.Errorf("FALSE DONE over clean merged write in ticked hidden mode-only gen/mode.go")
		}
		if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box == view.MarkDone {
			t.Errorf("FALSE MarkDone over clean merged write in ticked hidden mode-only gen/mode.go")
		}
		if n := w.ReviewComposite().ReviewedDrifted(); n != 1 {
			t.Errorf("ReviewedDrifted = %d, want 1", n)
		}
	})

	t.Run("zero_text_clean_merged_write_lapses", func(t *testing.T) {
		l, s, root, _ := setup(t)
		w := l.W

		hstPress(t, w, s, false)
		if !w.progressNow().Done() {
			t.Fatalf("premise: not Done after ticking clean mode-only and zero-text tabs (open=%v)", hstOpen(w))
		}

		_, release := p10finHoldReloads(t)
		defer release()
		if err := os.WriteFile(filepath.Join(root, "gen", "empty.pb.go"), []byte("package gen\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		s.until("gen/empty.pb.go merged", func() bool {
			tb := w.tabs["gen/empty.pb.go"]
			_, _, mod, _, sure := tb.doc.StampSure()
			tb.doc.CheckDisk()
			tb.doc.MergeDisk(view.Agent)
			return sure && !mod && tb.doc.Buf.Snapshot().Text().String() == "package gen\n"
		})
		for range 2 {
			s.frame()
		}
		if w.progressNow().Done() {
			t.Errorf("FALSE DONE over clean merged write in ticked hidden zero-text gen/empty.pb.go")
		}
		if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box == view.MarkDone {
			t.Errorf("FALSE MarkDone over clean merged write in ticked hidden zero-text gen/empty.pb.go")
		}
		if n := w.ReviewComposite().ReviewedDrifted(); n != 1 {
			t.Errorf("ReviewedDrifted = %d, want 1", n)
		}
	})
}
