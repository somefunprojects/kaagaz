package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// nb-review attacks on promises 1 and 2.

type nbTwo struct {
	l    *Loop
	s    *surface
	w    *Workspace
	a, b *reviewdoc.Item
}

func nbTwoItems(t *testing.T, aText, bText string) *nbTwo {
	t.Helper()
	l, _ := newLoop(t)
	s := newSurface(t, l.W)
	s.settle()
	w := l.W
	for name, text := range map[string]string{"nb_first.txt": aText, "nb_second.txt": bText} {
		if err := os.WriteFile(filepath.Join(w.cfg.Root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.driver().Press("ctrl-alt-L")
	s.settle()
	n := &nbTwo{l: l, s: s, w: w}
	n.a = n.itemAt(t, strings.SplitN(aText, "\n", 2)[0])
	n.b = n.itemAt(t, strings.SplitN(bText, "\n", 2)[0])
	return n
}

func (n *nbTwo) itemAt(t *testing.T, needle string) *reviewdoc.Item {
	t.Helper()
	if err := n.w.CodeGoTo(n.s.h, needle); err != nil {
		t.Fatal(err)
	}
	n.s.frame()
	id, _ := n.w.ReviewList().Focused()
	it := n.w.ReviewComposite().ItemOf(id)
	if it == nil {
		t.Fatalf("caret not in an item at %q", needle)
	}
	return it
}

// selectInB puts the caret in b with [0,4] selected and returns its row.
func (n *nbTwo) selectInB(t *testing.T, needle string) view.ItemID {
	t.Helper()
	n.itemAt(t, needle)
	id, ed := n.w.ReviewList().Focused()
	ed.SelectRange(paneHost{n.s.h}, 0, 4)
	n.s.frame()
	return id
}

func (n *nbTwo) keptInB(t *testing.T, what string, id view.ItemID) {
	t.Helper()
	got, ed := n.w.ReviewList().Focused()
	if got != id || ed == nil {
		t.Fatalf("%s: keys moved from item %v to %v", what, id, got)
	}
	if sel := ed.Selections().Main(); sel.Anchor != 0 || sel.Head != 4 {
		t.Fatalf("%s: selection is [%d,%d], want [0,4]", what, sel.Anchor, sel.Head)
	}
}

func (n *nbTwo) headPoint(t *testing.T, c reviewdoc.ContentID, action string) port.Point {
	t.Helper()
	hd, ok := n.w.ReviewComposite().Head(c)
	if !ok {
		t.Fatal("head missing")
	}
	n.w.ReviewList().ScrollToItem(hd)
	n.s.frame()
	if action != "" {
		p, ok := n.w.ReviewList().ActionPoint(hd, action)
		if !ok {
			t.Fatalf("no %s cell painted", action)
		}
		return port.Point{X: n.w.reviewRect().Min.X + p.X, Y: n.w.reviewRect().Min.Y + p.Y}
	}
	rc, ok := n.w.ReviewList().ItemRect(hd)
	if !ok {
		t.Fatal("head not painted")
	}
	return port.Point{X: n.w.reviewRect().Min.X + (rc.Min.X+rc.Max.X)/2, Y: n.w.reviewRect().Min.Y + (rc.Min.Y+rc.Max.Y)/2}
}

// Caret and selection in B; A folds and opens by every route the pointer
// and the host have; B's caret and selection never move, and A's head
// press opens A.
func TestZZNBReviewFoldRoutesKeepOtherItemsCaret(t *testing.T) {
	n := nbTwoItems(t, "alpha_one\nalpha_two\n", "beta_one\nbeta_two\n")
	defer n.l.Close()
	w, s := n.w, n.s
	idB := n.selectInB(t, "beta_one")

	w.setFolds(true, n.a.Content)
	s.frame()
	n.keptInB(t, "host fold of A", idB)
	s.click(n.headPoint(t, n.a.Content, ""), 1)
	s.frame()
	if w.rv.code.fold[n.a.Content] {
		t.Fatal("press on A's folded head did not open it")
	}
	n.keptInB(t, "press on A's folded head", idB)

	s.click(n.headPoint(t, n.a.Content, reviewcomp.ActFold), 1)
	s.frame()
	if !w.rv.code.fold[n.a.Content] {
		t.Fatal("chevron did not fold A")
	}
	n.keptInB(t, "chevron fold of A", idB)
	s.click(n.headPoint(t, n.a.Content, reviewcomp.ActFold), 1)
	s.frame()
	if w.rv.code.fold[n.a.Content] {
		t.Fatal("chevron did not open A")
	}
	n.keptInB(t, "chevron open of A", idB)

	// a press on A's open head (not its chevron) folds nothing
	s.click(n.headPoint(t, n.a.Content, ""), 1)
	s.frame()
	if w.rv.code.fold[n.a.Content] {
		t.Fatal("plain press on an open head folded it")
	}
	n.keptInB(t, "press on A's open head", idB)
}

// Back and forward to a folded item (folded by hand, by itself when
// reviewed, scrolled off screen), then caret in B and a press on A's head:
// B keeps its caret and selection; typing then changes no file text.
func TestZZNBReviewNavToFoldedThenPress(t *testing.T) {
	for _, how := range []string{"hand", "auto", "offscreen", "forward"} {
		t.Run(how, func(t *testing.T) {
			var sb strings.Builder
			for i := range 80 {
				fmt.Fprintf(&sb, "pad_%02d\n", i)
			}
			n := nbTwoItems(t, "alpha_one\nalpha_two\n", "beta_one\nbeta_two\n"+sb.String())
			defer n.l.Close()
			w, s := n.w, n.s
			n.itemAt(t, "alpha_one")
			w.itemToFile(s.h)
			s.settle()
			switch how {
			case "auto":
				hd, _ := w.ReviewComposite().Head(n.a.Content)
				w.ReviewList().ScrollToItem(hd)
				for range 3 {
					s.frame()
				}
				w.codeAction(s.h, hd, reviewcomp.ActMark)
				s.frame()
				if !w.rv.code.fold[n.a.Content] {
					w.setFolds(true, n.a.Content) // premise only: a mark's fold
				}
			default:
				w.setFolds(true, n.a.Content)
			}
			s.frame()
			if !w.navStep(s.h, false) {
				t.Fatal("back")
			}
			s.frame()
			if how == "forward" {
				w.navStep(s.h, true)
				s.frame()
				w.navStep(s.h, false)
				s.frame()
			}
			if how == "offscreen" {
				idB0 := n.selectInB(t, "pad_79")
				_ = idB0
			}
			idB := n.selectInB(t, "beta_one")
			s.click(n.headPoint(t, n.a.Content, ""), 1)
			s.frame()
			s.frame()
			n.keptInB(t, "press on A's head after back", idB)
			before := map[string]string{}
			for name, tab := range w.tabs {
				before[name] = tab.doc.Buf.Snapshot().Text().String()
			}
			s.driver().Type("Z")
			s.frame()
			for name, tab := range w.tabs {
				if got := tab.doc.Buf.Snapshot().Text().String(); got != before[name] && strings.Contains(got, "Z") {
					t.Fatalf("typing after a head press changed %s", name)
				}
			}
		})
	}
}

// The folded head's "N lines" follows the rows under it as they show
// now, through edits in the file's own tab, undo, redo and an edit by
// another (the disk), with nothing else happening in between.
func TestZZNBReviewFoldedCountFollowsEveryEdit(t *testing.T) {
	n := nbTwoItems(t, "alpha_one\nalpha_two\n", "beta_one\nbeta_two\n")
	defer n.l.Close()
	w, s := n.w, n.s
	d := s.driver()
	n.itemAt(t, "alpha_one")
	w.itemToFile(s.h)
	s.settle()
	tab := w.cur
	if tab == nil || !strings.HasSuffix(tab.path, "nb_first.txt") {
		t.Fatalf("premise: tab %v", tab)
	}
	// an unsaved edit elsewhere is not possible here (two lines); type at line 1's end
	tab.ed.SelectRange(paneHost{s.h}, len("alpha_one"), len("alpha_one"))
	d.Type("\nin1\nin2")
	s.frame()
	w.setFolds(true, n.a.Content, n.b.Content)
	s.frame()
	check := func(what string) {
		t.Helper()
		snap := w.ReviewComposite()
		for _, c := range []reviewdoc.ContentID{n.a.Content, n.b.Content} {
			if !w.rv.code.fold[c] {
				continue
			}
			got := foldedHeaderLinesCell(w, c)
			hd, _ := snap.Head(c)
			var rows []view.Item
			in := false
			for i := 0; i < snap.Len(); i++ {
				x := snap.Item(i)
				if x.ID == hd {
					in = true
					continue
				}
				if in && x.Kind == view.Header && x.Head != nil && x.Head.Kind != view.HeadNotice {
					break
				}
				if in {
					rows = append(rows, x)
				}
			}
			if want := fmt.Sprintf("%d lines", reviewcomp.FoldedLines(rows)); got != want {
				t.Fatalf("%s: head says %q, rows hold %q", what, got, want)
			}
		}
	}
	check("folded after edit")
	w.setFocus(s.h, paneLeft)
	for _, k := range []string{"cmd-Z", "cmd-shift-Z", "cmd-Z", "cmd-Z", "cmd-shift-Z"} {
		d.Press(k)
		check("after " + k + " before a frame")
		s.frame()
		check("after " + k)
	}
}

// Two items of one committed file, an unsaved edit between them (so the
// head's "unsaved" note never changes), lines added in both, both folded;
// then undo and redo in the file's tab, by one group, by all, before a
// frame and after: each head says what its rows hold now.
func TestZZNBReviewFoldedCountTwoItemsOneFile(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	var sb strings.Builder
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&sb, "line_%02d\n", i)
	}
	orig := sb.String()
	files := ScratchFiles("")
	files["tall.txt"] = orig
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "tall.txt")
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	w := l.W
	mod := strings.Replace(strings.Replace(orig, "line_05\n", "first_hit\n", 1), "line_55\n", "second_hit\n", 1)
	if err := os.WriteFile(p, []byte(mod), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Press("ctrl-alt-L")
	s.settle()
	n := &nbTwo{l: l, s: s, w: w}
	n.a = n.itemAt(t, "first_hit")
	n.b = n.itemAt(t, "second_hit")
	if n.a.Content == n.b.Content {
		t.Fatal("premise: one item")
	}
	w.itemToFile(s.h)
	s.settle()
	tab := w.cur
	text := func() string { return tab.doc.Buf.Snapshot().Text().String() }
	at := func(needle string) int { return strings.Index(text(), needle) }
	tab.ed.SelectRange(paneHost{s.h}, at("line_30"), at("line_30"))
	d.Type("mid_")
	s.frame()
	tab.ed.SelectRange(paneHost{s.h}, at("second_hit")+3, at("second_hit")+3)
	d.Type("b1\nb2\nb3\n")
	s.frame()
	tab.ed.SelectRange(paneHost{s.h}, at("first_hit")+3, at("first_hit")+3)
	d.Type("a1\na2\n")
	s.frame()
	w.setFolds(true, n.a.Content, n.b.Content)
	s.frame()
	check := func(what string) {
		t.Helper()
		snap := w.ReviewComposite()
		for _, c := range []reviewdoc.ContentID{n.a.Content, n.b.Content} {
			if !w.rv.code.fold[c] {
				continue
			}
			hd, _ := snap.Head(c)
			var rows []view.Item // the item's rows after its head
			after := false
			for i := 0; i < snap.Len(); i++ {
				x := snap.Item(i)
				after = after || x.ID == hd
				if after && x.ID != hd {
					if it := snap.ItemOf(x.ID); it != nil && it.Content == c {
						rows = append(rows, x)
					}
				}
			}
			got := foldedHeaderLinesCell(w, c)
			if want := fmt.Sprintf("%d lines", reviewcomp.FoldedLines(rows)); got != want {
				t.Fatalf("%s: head says %q, rows hold %q", what, got, want)
			}
		}
	}
	check("folded")
	sawFold := false
	w.setFocus(s.h, paneLeft)
	for _, k := range []string{"cmd-Z", "cmd-shift-Z", "cmd-Z", "cmd-Z", "cmd-shift-Z", "cmd-shift-Z", "cmd-Z", "cmd-Z"} {
		d.Press(k)
		check("after " + k + ", before a frame")
		s.frame()
		check("after " + k)
		sawFold = sawFold || w.rv.code.fold[n.a.Content] || w.rv.code.fold[n.b.Content]
	}
	if !sawFold {
		t.Fatal("premise: every fold opened, nothing was counted")
	}
}
