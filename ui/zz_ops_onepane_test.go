package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// R113 review attacks: one-pane strip across sides.

func (s *surface) hasTabNamed(name string) bool {
	sl := &s.w.lay.strips[s.w.kside]
	for _, p := range sl.tabStrip.Tabs {
		if sl.tabSpecs[p.Of].Name == name {
			return true
		}
	}
	return false
}

// 1. Press each tab (file, Review, Results, Keys) and close each tab, including
// an unsaved file (must refuse) and closing Results/Review while shown.
func TestZZOpsOnePanePressAndCloseEveryTab(t *testing.T) {
	w, s := onePaneTabs(t, "a.go", "b.go")
	s.open("b.go")
	w.Run(s.h, CmdReviewPane)
	s.settle()
	if err := w.OpenMultibuffer(s.h, []string{"a.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.Run(s.h, CmdKeysList)
	s.settle()

	if got := s.stripNames(); got != "a.go b.go Review Results Keys" {
		t.Fatalf("merged strip = %q, want %q", got, "a.go b.go Review Results Keys")
	}

	// Press each tab and verify it is shown and marked active.
	s.pressStrip("a.go", false)
	if w.Focus() != "file" || w.cur.path != "a.go" || w.sides[w.kside].cur.kind != kindFile {
		t.Fatalf("press a.go: focus=%q cur=%v", w.Focus(), w.cur.path)
	}
	s.pressStrip("b.go", false)
	if w.Focus() != "file" || w.cur.path != "b.go" {
		t.Fatalf("press b.go: focus=%q cur=%v", w.Focus(), w.cur.path)
	}
	s.pressStrip("Review", false)
	if !w.reviewShown() || w.Focus() != "review" {
		t.Fatalf("press Review: shown=%v focus=%q", w.reviewShown(), w.Focus())
	}
	s.pressStrip("Results", false)
	if w.Focus() != "results" || w.listResults() == nil {
		t.Fatalf("press Excerpts: focus=%q results=%v", w.Focus(), w.listResults())
	}
	s.pressStrip("Keys", false)
	if w.keysFocused() == nil {
		t.Fatal("press Keys: Keys tab did not focus")
	}

	// Make b.go unsaved (outside review), switch to Review, close b.go from strip -> must refuse via modal.
	s.pressStrip("b.go", false)
	s.typeText("unsaved")
	s.settle()
	s.pressStrip("Review", false)
	s.pressStrip("b.go", true)
	if w.tabs["b.go"] == nil {
		t.Fatal("unsaved b.go closed from one-pane strip")
	}
	if w.modal == nil {
		t.Fatal("closing unsaved b.go from one-pane strip did not ask modal")
	}
	// Cancel modal.
	s.press(port.KeyEscape, 0)
	s.settle()
	if w.modal != nil || w.tabs["b.go"] == nil {
		t.Fatalf("after esc modal=%v b.go=%v", w.modal != nil, w.tabs["b.go"] != nil)
	}

	// Close Keys from strip.
	s.pressStrip("Keys", true)
	if w.keysTab() != nil {
		t.Fatal("Keys tab did not close from strip")
	}

	// Close Results (Excerpts) while shown.
	s.pressStrip("Results", false)
	if w.Focus() != "results" {
		t.Fatalf("expected results focus before close, got %q", w.Focus())
	}
	s.pressStrip("Results", true)
	if len(w.results()) != 0 {
		t.Fatalf("Excerpts still open after close: %d", len(w.results()))
	}
	if !w.reviewShown() {
		t.Fatalf("after closing Excerpts while shown, expected Review neighbour, got %q", w.Focus())
	}

	// Close Review while shown.
	s.pressStrip("Review", true)
	if w.reviewTab() != nil || w.reviewShown() {
		t.Fatal("Review tab did not close while shown")
	}
	if w.Focus() != "file" {
		t.Fatalf("after closing Review, focus=%q want file", w.Focus())
	}

	// Re-open Review, switch to a.go, close Review from strip (cross-side close).
	w.Run(s.h, CmdReviewPane)
	s.settle()
	s.pressStrip("a.go", false)
	s.settle()
	// Make clean close of b.go first? No, Review is open and a.go+b.go are open so strip is visible.
	s.pressStrip("Review", true)
	if w.reviewTab() != nil || w.Focus() != "file" || w.cur.path != "a.go" {
		t.Fatalf("cross-side close Review: rev=%v focus=%q cur=%v", w.reviewTab(), w.Focus(), w.cur.path)
	}

	// Close clean a.go from strip, leaving only b.go.
	s.pressStrip("a.go", true)
	if w.tabs["a.go"] != nil || w.cur.path != "b.go" {
		t.Fatalf("closing clean a.go: a=%v cur=%v", w.tabs["a.go"], w.cur.path)
	}

	// With only unsaved b.go + Review, closing the last file from strip asks the close modal; discarding closes it and shows Review.
	w.Run(s.h, CmdReviewPane)
	s.settle()
	s.pressStrip("b.go", true)
	if w.modal == nil || !w.HasFile() {
		t.Fatalf("closing unsaved last file with Review open: modal=%v hasFile=%v", w.modal != nil, w.HasFile())
	}
	s.discardPrompt()
	s.settle()
	if w.HasFile() || !w.reviewShown() {
		t.Fatalf("after discarding last file with Review open: hasFile=%v reviewShown=%v", w.HasFile(), w.reviewShown())
	}
}

// 2. cmd-shift-[ and cmd-shift-] walk the merged order across sides and wrap around.
func TestZZOpsOnePaneStepWrapAround(t *testing.T) {
	w, s := onePaneTabs(t, "a.go", "b.go")
	s.open("b.go")
	w.Run(s.h, CmdReviewPane)
	s.settle()
	if err := w.OpenMultibuffer(s.h, []string{"a.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()

	s.pressStrip("a.go", false)
	want := []string{"file:a.go", "file:b.go", "review", "results:Results"}
	curLabel := func() string {
		if w.Focus() == "file" {
			return "file:" + w.cur.path
		}
		if w.Focus() == "results" {
			return "results:" + w.listResults().title
		}
		return w.Focus()
	}
	for i := range want {
		if got := curLabel(); got != want[i] {
			t.Fatalf("forward step %d: got %q want %q", i, got, want[i])
		}
		s.key("cmd-shift-]")
		s.settle()
	}
	// Wrapped back to a.go.
	if got := curLabel(); got != want[0] {
		t.Fatalf("forward wrap: got %q want %q", got, want[0])
	}
	// Step backward wraps to Excerpts, then walks back to a.go.
	for i := len(want) - 1; i >= 0; i-- {
		s.key("cmd-shift-[")
		s.settle()
		if got := curLabel(); got != want[i] {
			t.Fatalf("backward step to %d: got %q want %q", i, got, want[i])
		}
	}
}

// 3. A late Show arriving while the review is shown lands in the strip without
// stealing the pane from the review, and pressing its tab shows it.
func TestZZOpsOnePaneLateShowWhileReviewShown(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{
		"a.go": "package a\n",
		"b.go": "package b\nfunc B() {}\n",
	})
	w.cfg.Layout = LayoutFile
	s.settle()

	ctl := NewControl(w, wire.NewHub(nil))
	gb := g.gate(w.cfg.Root + "/b.go")
	infos, errs := make(chan wire.ViewInfo, 1), make(chan error, 1)
	go func() {
		info, err := ctl.Show(context.Background(), wire.ShowRequest{
			Kind: wire.ShowFile,
			Ref:  wire.Ref{Path: "b.go", Lines: &wire.LineRange{From: 2, To: 2}},
		})
		infos <- info
		errs <- err
	}()
	g.waitEntered(t, w.cfg.Root+"/b.go")
	s.until("opening note", func() bool { s.frame(); return strings.Contains(w.Message(), "opening b.go") })

	// User opens Review and interacts with it while b.go is in flight.
	w.Run(s.h, CmdReviewPane)
	s.frame()
	s.frame()
	if !w.reviewShown() {
		t.Fatal("precondition: review not shown")
	}

	close(gb)
	if err := s.pumpUntil(errs); err != nil {
		t.Fatalf("late Show err: %v", err)
	}
	info := <-infos
	s.settle()
	if !info.Background {
		t.Fatalf("expected late Show to land in Background, got %+v", info)
	}
	if !w.reviewShown() {
		t.Fatal("late Show stole the pane from Review")
	}
	if got := s.stripNames(); got != "a.go b.go Review" {
		t.Fatalf("strip after late Show = %q, want %q", got, "a.go b.go Review")
	}
	s.pressStrip("b.go", false)
	if w.Focus() != "file" || w.cur.path != "b.go" {
		t.Fatalf("press b.go after late Show: focus=%q path=%q", w.Focus(), w.cur.path)
	}
}

// 4. Empty state placeholder is never listed; and when Review + Results are open
// with no file open yet, both are real tabs and the strip must appear.
func TestZZOpsOnePaneEmptyStateAndTwoListTabs(t *testing.T) {
	w, s := emptySurface(t, onePane)
	w.Run(s.h, CmdReviewPane)
	s.settle()
	for _, v := range w.paneTabs() {
		if v == w.noFile {
			t.Fatal("placeholder listed in paneTabs")
		}
	}
	if got := s.stripNames(); got != "" {
		t.Fatalf("only Review open: strip = %q, want empty", got)
	}

	// Open Results (Excerpts) while no file is open: now Review and Excerpts are both open.
	if err := w.OpenMultibuffer(s.h, []string{"a.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if got := len(w.paneTabs()); got != 2 {
		t.Fatalf("paneTabs len = %d, want 2", got)
	}
	if got := s.stripNames(); got != "Review Results" {
		t.Fatalf("with Review and Excerpts open (Excerpts shown, no file), strip = %q, want %q", got, "Review Results")
	}
}

// 5. With two files open in one pane and Review closed, the file header must still
// keep its Review cap (the strip does not list Review).
func TestZZOpsOnePaneReviewCapWhenReviewClosed(t *testing.T) {
	w, s := onePaneTabs(t, "a.go", "b.go")
	s.open("b.go")
	if v := w.reviewTab(); v != nil {
		w.closeReview(s.h, w.whereIs(v), v)
		s.settle()
	}
	if w.reviewTab() != nil {
		t.Fatal("precondition: expected review tab to be closed")
	}
	if got := s.stripNames(); got != "a.go b.go" {
		t.Fatalf("strip = %q, want %q", got, "a.go b.go")
	}
	if got := w.lay.fileHeads[w.kside].Button.Text; got == "" {
		t.Fatal("Review cap hidden on file header even though Review tab is closed and not in the strip")
	}
}

// 6. Narrow widths with many tabs: elide/scroll without overflow or broken runes.
func TestZZOpsOnePaneNarrowManyTabsNoOverflow(t *testing.T) {
	names := []string{"a.go", "very_long_file_name_one.go", "日本語のファイル.go", "d/e/f/g.go", "h.go", "i.go"}
	w, s := onePaneTabs(t, names...)
	for _, n := range names[1:] {
		s.open(n)
	}
	w.Run(s.h, CmdReviewPane)
	s.settle()
	if err := w.OpenMultibuffer(s.h, []string{"a.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()

	for _, size := range []float32{14, 24, 32} {
		w.codeSize = size
		for _, width := range []float32{320, 220, 140} {
			s.size.X = width
			for _, target := range []string{"a.go", "日本語のファイル.go", "Review", "Results"} {
				switch target {
				case "Review":
					w.Run(s.h, CmdReviewPane)
				case "Results":
					if err := w.OpenMultibuffer(s.h, []string{"a.go:1-1"}); err != nil {
						t.Fatal(err)
					}
				default:
					w.Open(s.h, target, nil)
				}
				s.settle()
				sl := &w.lay.strips[w.kside]
				if sl.tabs.Dx() <= 0 || sl.tabs.Dy() <= 0 {
					t.Fatalf("size %v width %v target %s: empty strip rect %v", size, width, target, sl.tabs)
				}
				if sl.tabs.Max.Y > w.lay.head[w.kside].Min.Y || w.lay.head[w.kside].Max.Y > w.lay.body[w.kside].Min.Y {
					t.Fatalf("size %v width %v: overlap strip=%v head=%v body=%v", size, width, sl.tabs, w.lay.head[w.kside], w.lay.body[w.kside])
				}
				for _, tp := range sl.tabStrip.Tabs {
					if tp.Box.X < -0.5 || tp.Box.X+tp.Box.W > sl.tabs.Dx()+0.5 {
						t.Fatalf("size %v width %v: tab %q box %v overflows strip width %v", size, width, sl.tabSpecs[tp.Of].Name, tp.Box, sl.tabs.Dx())
					}
					for _, r := range tp.Name.Text {
						if r == '\uFFFD' {
							t.Fatalf("broken rune in cut tab name %q", tp.Name.Text)
						}
					}
				}
				if sl.tabStrip.Prev.W > 0 {
					if sl.tabStrip.Prev.X < 0 || sl.tabStrip.Next.X+sl.tabStrip.Next.W > sl.tabs.Dx()+0.5 {
						t.Fatalf("size %v width %v: arrows overflow strip width %v: prev=%+v next=%+v", size, width, sl.tabs.Dx(), sl.tabStrip.Prev, sl.tabStrip.Next)
					}
				}
				if !s.hasTabNamed("Review") && target == "Review" {
					t.Fatalf("size %v width %v: current Review tab missing from strip", size, width)
				}
				if !s.hasTabNamed("Results") && target == "Results" {
					t.Fatalf("size %v width %v: current Excerpts tab missing from strip", size, width)
				}
			}
		}
	}
}

// 7. Switching from one pane to two sides and back preserves tabs and strips.
func TestZZOpsOnePaneSwitchTwoSidesAndBack(t *testing.T) {
	w, s := onePaneTabs(t, "a.go", "b.go")
	s.open("b.go")
	w.Run(s.h, CmdReviewPane)
	s.settle()
	if err := w.OpenMultibuffer(s.h, []string{"a.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if got := s.stripNames(); got != "a.go b.go Review Results" {
		t.Fatalf("one-pane before switch: %q", got)
	}

	// Switch to two sides.
	w.cfg.Layout = LayoutSplit
	s.size = port.Point{X: 1200, Y: 800}
	s.settle()
	if w.lay.onePane {
		t.Fatal("expected two sides at 1200px in LayoutSplit")
	}
	if len(w.lay.strips[paneLeft].tabsOf) != 2 || len(w.lay.strips[paneRight].tabsOf) != 2 {
		t.Fatalf("two sides strips: left=%d right=%d", len(w.lay.strips[paneLeft].tabsOf), len(w.lay.strips[paneRight].tabsOf))
	}

	// Narrow back to one pane via width, then via LayoutFile.
	s.size = port.Point{X: 200, Y: 800}
	s.settle()
	if !w.lay.onePane {
		t.Fatal("expected onePane at 200px width")
	}
	if got := s.stripNames(); got != "a.go b.go Review Results" {
		t.Fatalf("narrow one-pane strip: %q", got)
	}

	s.size = port.Point{X: 1100, Y: 900}
	w.cfg.Layout = LayoutFile
	s.settle()
	s.pressStrip("Review", false)
	if !w.reviewShown() {
		t.Fatal("pressing Review after switching back to LayoutFile failed")
	}
}
