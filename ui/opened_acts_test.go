package ui

// R124, second form (the front's ruling): SetOpened is told only at the
// person's open acts (opened): quick open, a drop row, a result entered, a
// definition landing, a followed reference, reopen, a pointer press on a
// tab. Nothing a show does tells: keys that show a tab already open,
// back/forward, focus moves, closes, the host's shows.

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/wire"
)

// pressTabIn presses name's tab on side's strip with the pointer.
func (s *surface) pressTabIn(side paneID, name string) {
	s.t.Helper()
	s.frame()
	sl := &s.w.lay.strips[side]
	for _, p := range sl.tabStrip.Tabs {
		if v := sl.tabsOf[p.Of]; v.kind == kindFile && v.file.path == name {
			s.click(port.Point{X: sl.tabs.Min.X + p.Name.X + p.Name.W/2, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}, 1)
			s.settle()
			return
		}
	}
	s.t.Fatalf("no tab %s on side %v", name, side)
}

// A row of the breadcrumb's drop-down (the folder browser) tells once for a
// .go file and nothing for another file.
func TestOpenedDropRowTellsOnce(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "pkg/a.go", "pkg/a.go", "pkg/b.go", "zz.txt")
	var got []string
	NewControl(w, wire.NewHub(nil)).SetOpened(func(p string) { got = append(got, p) })
	s.frame()
	s.pressCrumb(filepath.Base(top))
	s.click(s.rowAt("pkg/"), 1)
	s.settle()
	s.click(s.rowAt("b.go"), 1)
	s.settle()
	if f := w.Summary().File; f != "pkg/b.go" {
		t.Fatalf("shown %q", f)
	}
	wantTold(t, w, &got, "a drop row b.go", "pkg/b.go")
	s.pressCrumb(filepath.Base(top))
	s.click(s.rowAt("zz.txt"), 1)
	s.settle()
	wantTold(t, w, &got, "a drop row zz.txt")
}

// A result entered (its head's Open) tells once.
func TestOpenedResultEnteredTellsOnce(t *testing.T) {
	w, s, _, got := openedRig(t)
	xs := []mbExcerpt{{path: "b.go", ranges: []mbuf.Lines{{First: 1, Last: 1}}}}
	if err := w.openResultsFrom(s.h, "search", "search", xs, false, false); err != nil {
		t.Fatal(err)
	}
	s.settle()
	var res *mbPane
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			if v.kind == kindResults {
				res = v.res
			}
		}
	}
	if res == nil {
		t.Fatal("no results tab")
	}
	*got = nil
	w.mbActionOn(s.h, res, 0, mbuf.ActOpen+"b.go")
	s.until("b.go shown", func() bool { s.frame(); return w.cur != nil && w.cur.path == "b.go" })
	s.settle()
	wantTold(t, w, got, "a result entered", "b.go")
}

// A pointer press on a Go tab tells once in either side; on a tab that is
// not Go, nothing; while a Go-relevant document is unsaved, nothing; the
// tab keys, back/forward, a focus move, a close and the host's show of the
// same tab tell nothing.
func TestOpenedPointerPressOnlyActs(t *testing.T) {
	w, s, _, got := openedRig(t)
	s.open("b.go") // the host's
	s.open("n.md")
	s.open("c.go")
	wantTold(t, w, got, "the host's opens")
	s.pressTab("b.go", false)
	wantTold(t, w, got, "a pointer press on b.go", "b.go")
	s.pressTab("n.md", false)
	wantTold(t, w, got, "a pointer press on n.md")
	for _, id := range []string{CmdTabNext, CmdTabPrevious, CmdNavBack, CmdNavForward} {
		w.Run(s.h, id)
		s.settle()
		wantTold(t, w, got, id)
	}
	s.open("a.go")
	wantTold(t, w, got, "the host's show of a.go's tab")
	w.Run(s.h, CmdTabToSecond) // a.go to the second side
	s.settle()
	if !w.twoSides() {
		t.Fatal("no second side")
	}
	w.Run(s.h, CmdOtherSide)
	s.settle()
	wantTold(t, w, got, "a move to the other side and back")
	s.pressTabIn(paneRight, "a.go")
	wantTold(t, w, got, "a pointer press on a.go in the second side", "a.go")
	s.pressTabIn(paneLeft, "c.go")
	wantTold(t, w, got, "a pointer press on c.go in the first side", "c.go")
	s.typeText("// x\n") // c.go unsaved
	s.pressTabIn(paneLeft, "b.go")
	wantTold(t, w, got, "a pointer press while c.go is unsaved")
	w.Run(s.h, CmdTabClose) // b.go closes: c.go is revealed
	s.settle()
	wantTold(t, w, got, "a close")
}

// A host running definition, follow or reopen through the command path
// (Workspace.Run) tells, as the person's key would: the host acts for the
// person there (the lead's ruling).
func TestOpenedHostRunActsTell(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{
		"a.go": "package a\n\nvar X = Helper() // see c.go:1\n",
		"b.go": "package a\n\nfunc Helper() int { return 1 }\n",
		"c.go": "package a\n",
	})
	var got []string
	NewControl(w, wire.NewHub(nil)).SetOpened(func(p string) { got = append(got, p) })
	w.SetDef(func(ctx context.Context, r DefRequest) (wire.LookupResult, error) {
		return wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Group: "code", Count: 1,
			Hits: []wire.LookupHit{{Path: "b.go", Line: 3, Col: 6, Text: "func Helper() int { return 1 }"}}}}}, nil
	})
	s.settle()
	text := w.Text()
	w.FileEditor().SelectRange(s.h, strings.Index(text, "Helper")+2, strings.Index(text, "Helper")+2)
	if !w.Run(s.h, CmdDefinition) {
		t.Fatal("no definition")
	}
	s.until("b.go shown", func() bool { s.frame(); return w.cur.path == "b.go" })
	s.settle()
	wantTold(t, w, &got, "the host's Run of definition", "b.go")
	w.Run(s.h, CmdTabClose)
	s.settle()
	wantTold(t, w, &got, "a close")
	w.Run(s.h, CmdTabReopen)
	s.until("b.go reopened", func() bool { s.frame(); return w.cur.path == "b.go" })
	s.settle()
	wantTold(t, w, &got, "the host's Run of reopen", "b.go")
	w.Run(s.h, CmdTabClose)
	s.settle()
	text = w.Text()
	w.FileEditor().SelectRange(s.h, strings.Index(text, "c.go:1")+2, strings.Index(text, "c.go:1")+2)
	if !w.Run(s.h, CmdFollow) {
		t.Fatal("no follow")
	}
	s.settle()
	wantTold(t, w, &got, "the host's Run of follow", "c.go")
}
